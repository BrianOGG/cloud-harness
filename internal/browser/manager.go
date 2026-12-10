package browser

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/security"
)

const (
	defaultIdleTimeout     = 3 * time.Minute
	defaultControlLeaseTTL = 12 * time.Second
)

// Options configure the session browser supervisor. BaseDir must be outside
// the workspace; production passes the cloud-harness configuration directory's
// browser subdirectory.
type Options struct {
	BinaryPath      string
	BaseDir         string
	Disabled        bool
	IdleTimeout     time.Duration
	JanitorInterval time.Duration
	// ControlLeaseTTL is the maximum silent period before a human takeover is
	// released. The web UI heartbeats well inside this interval.
	ControlLeaseTTL time.Duration
	// Now is nil in production and replaceable in lease race/timeout tests.
	Now func() time.Time
}

// DefaultBaseDir is the non-workspace runtime directory for profiles, crash
// dumps, downloads, and other Chromium state.
func DefaultBaseDir() (string, error) {
	dir, err := security.ConfigDirectory()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "browser"), nil
}

// Manager owns one on-demand browser per Cloud Harness session. It never
// shares pages across sessions, and idle sessions exit instead of accumulating
// Chromium processes.
type Manager struct {
	opts    Options
	factory RuntimeFactory

	mu       sync.Mutex
	sessions map[string]*sessionEntry
	closed   bool
	stop     chan struct{}
	once     sync.Once
	wg       sync.WaitGroup
	starts   sync.WaitGroup
}

// NewManager builds a Chromium-backed supervisor.
func NewManager(opts Options) *Manager {
	if opts.BaseDir != "" {
		ReapOrphans(opts.BaseDir)
		// Snap Chromium sessions live under the snap's own directory instead.
		if binary, err := FindBinary(opts.BinaryPath); err == nil {
			if _, relocated := resolveRuntimeBaseDir(binary, opts.BaseDir); relocated != "" {
				ReapOrphans(relocated)
			}
		}
	}
	return NewManagerWithFactory(opts, StartChromium)
}

// NewManagerWithFactory builds a supervisor with a test runtime factory.
func NewManagerWithFactory(opts Options, factory RuntimeFactory) *Manager {
	if opts.IdleTimeout <= 0 {
		opts.IdleTimeout = defaultIdleTimeout
	}
	if opts.JanitorInterval <= 0 {
		opts.JanitorInterval = opts.IdleTimeout / 4
		if opts.JanitorInterval > 15*time.Second {
			opts.JanitorInterval = 15 * time.Second
		}
		if opts.JanitorInterval < 10*time.Millisecond {
			opts.JanitorInterval = 10 * time.Millisecond
		}
	}
	if factory == nil {
		factory = StartChromium
	}
	if opts.ControlLeaseTTL <= 0 {
		opts.ControlLeaseTTL = defaultControlLeaseTTL
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	m := &Manager{opts: opts, factory: factory, sessions: map[string]*sessionEntry{}, stop: make(chan struct{})}
	m.wg.Add(1)
	go m.janitor()
	return m
}

func validSessionID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for _, c := range id {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}

func (m *Manager) validate(id string) error {
	if m == nil {
		return fmt.Errorf("browser runtime is unavailable")
	}
	if m.opts.Disabled {
		return fmt.Errorf("the agent browser is disabled in the server configuration")
	}
	if !validSessionID(id) {
		return fmt.Errorf("invalid browser session id")
	}
	return nil
}

func (m *Manager) now() time.Time { return m.opts.Now() }

func controlInactiveError() error {
	return domain.E(domain.CodeConflict, "浏览器尚未启动，暂时不能接管控制")
}

func controlNotReadyError() error {
	return domain.E(domain.CodeConflict, "浏览器尚未准备好，暂时不能接管控制")
}

func controlHeldError() error {
	return domain.E(domain.CodeLease, "另一个预览正在控制浏览器")
}

func controlInvalidError() error {
	return domain.E(domain.CodeLease, "浏览器控制权已失效，请重新接管")
}

func agentPausedError() error {
	return domain.E(domain.CodeLease, "你正在控制，Agent 暂停操作")
}

type controlLease struct {
	tokenHash [32]byte
	expiresAt time.Time
}

func newControlToken() (string, [32]byte, error) {
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", [32]byte{}, fmt.Errorf("generate browser control token: %w", err)
	}
	token := hex.EncodeToString(random[:])
	return token, sha256.Sum256([]byte(token)), nil
}

func (l *controlLease) matches(token string) bool {
	if l == nil {
		return false
	}
	hash := sha256.Sum256([]byte(token))
	return subtle.ConstantTimeCompare(l.tokenHash[:], hash[:]) == 1
}

type sessionEntry struct {
	ready chan struct{}

	mu          sync.Mutex
	rt          Runtime
	startErr    error
	closed      bool
	lastActive  time.Time
	subscribers int
	control     *controlLease
}

func newSessionEntry() *sessionEntry {
	return &sessionEntry{ready: make(chan struct{}), lastActive: time.Now()}
}

func (e *sessionEntry) waitReady(ctx context.Context) error {
	select {
	case <-e.ready:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (e *sessionEntry) finishStart(rt Runtime, err error) bool {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		close(e.ready)
		return false
	}
	e.rt = rt
	e.startErr = err
	e.lastActive = time.Now()
	close(e.ready)
	e.mu.Unlock()
	return true
}

func (e *sessionEntry) use(ctx context.Context, fn func(Runtime) error) error {
	if err := e.waitReady(ctx); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.startErr != nil {
		return e.startErr
	}
	if e.closed || e.rt == nil {
		return fmt.Errorf("browser session is closed")
	}
	e.lastActive = time.Now()
	return fn(e.rt)
}

func (e *sessionEntry) expireControlLocked(now time.Time) {
	if e.control != nil && !now.Before(e.control.expiresAt) {
		e.control = nil
	}
}

func (e *sessionEntry) controlStateLocked(now time.Time) ControlState {
	e.expireControlLocked(now)
	if e.control == nil {
		return ControlState{Owner: ControlOwnerAgent}
	}
	expires := e.control.expiresAt
	return ControlState{Owner: ControlOwnerUser, ExpiresAt: &expires}
}

func (e *sessionEntry) close(ctx context.Context) {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.closed = true
	e.control = nil
	rt := e.rt
	e.mu.Unlock()
	if rt != nil {
		_ = rt.Close(ctx)
	}
}

func (m *Manager) session(ctx context.Context, id string, start bool) (*sessionEntry, error) {
	if err := m.validate(id); err != nil {
		return nil, err
	}
	for {
		m.mu.Lock()
		if m.closed {
			m.mu.Unlock()
			return nil, fmt.Errorf("browser supervisor is closed")
		}
		if e := m.sessions[id]; e != nil {
			m.mu.Unlock()
			if err := e.waitReady(ctx); err != nil {
				return nil, err
			}
			e.mu.Lock()
			startErr := e.startErr
			closed := e.closed
			rt := e.rt
			e.mu.Unlock()
			if startErr != nil {
				m.removeSession(id, e)
				if !start {
					return nil, startErr
				}
				continue
			}
			if closed || rt == nil {
				m.removeSession(id, e)
				if !start {
					return nil, fmt.Errorf("browser session is closed")
				}
				continue
			}
			// A caller-canceled preview resize/input must not look like a crashed
			// Chromium. Liveness is runtime state, so probe it independently of the
			// caller's request cancellation while retaining context values.
			probeCtx, cancelProbe := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			st, err := rt.Status(probeCtx)
			cancelProbe()
			if err == nil && st.Error == "" {
				return e, nil
			}
			// A crashed or disconnected Chromium is replaced on the next demand.
			// Its non-persistent profile is deliberately not carried over.
			m.removeSession(id, e)
			e.close(context.WithoutCancel(ctx))
			if !start {
				if err != nil {
					return nil, err
				}
				return nil, fmt.Errorf("%s", st.Error)
			}
			continue
		}
		if !start {
			m.mu.Unlock()
			return nil, nil
		}
		e := newSessionEntry()
		m.sessions[id] = e
		m.starts.Add(1)
		m.mu.Unlock()

		baseDir := m.opts.BaseDir
		if baseDir == "" {
			var err error
			baseDir, err = DefaultBaseDir()
			if err != nil {
				e.finishStart(nil, fmt.Errorf("browser runtime directory: %w", err))
				m.removeSession(id, e)
				m.starts.Done()
				return nil, e.startErr
			}
		}
		rt, err := m.factory(ctx, id, SessionOptions{BinaryPath: m.opts.BinaryPath, BaseDir: baseDir})
		started := e.finishStart(rt, err)
		if !started {
			if rt != nil {
				_ = rt.Close(context.WithoutCancel(ctx))
			}
			m.removeSession(id, e)
			m.starts.Done()
			return nil, fmt.Errorf("browser supervisor closed during startup")
		}
		if err != nil {
			m.removeSession(id, e)
			m.starts.Done()
			return nil, err
		}
		m.mu.Lock()
		closed := m.closed
		m.mu.Unlock()
		if closed {
			e.close(context.WithoutCancel(ctx))
			m.removeSession(id, e)
			m.starts.Done()
			return nil, fmt.Errorf("browser supervisor closed during startup")
		}
		m.starts.Done()
		return e, nil
	}
}

func (m *Manager) removeSession(id string, expected *sessionEntry) {
	m.mu.Lock()
	if m.sessions[id] == expected {
		delete(m.sessions, id)
	}
	m.mu.Unlock()
}

func (m *Manager) controlSession(ctx context.Context, sessionID string) (*sessionEntry, error) {
	e, err := m.session(ctx, sessionID, false)
	if err != nil {
		return nil, err
	}
	if e == nil {
		return nil, controlInactiveError()
	}
	return e, nil
}

// AcquireControl atomically gives one authenticated preview the human input
// lease. It never starts Chromium: takeover is valid only for an already live
// and ready browser page.
func (m *Manager) AcquireControl(ctx context.Context, sessionID string) (ControlState, error) {
	e, err := m.controlSession(ctx, sessionID)
	if err != nil {
		return ControlState{}, err
	}
	token, hash, err := newControlToken()
	if err != nil {
		return ControlState{}, err
	}
	now := m.now()
	e.mu.Lock()
	defer e.mu.Unlock()
	e.expireControlLocked(now)
	rt, startErr, closed := e.rt, e.startErr, e.closed
	if startErr != nil {
		return ControlState{}, startErr
	}
	if closed || rt == nil {
		return ControlState{}, controlInactiveError()
	}
	st, err := rt.Status(ctx)
	if err != nil || st.Error != "" || !st.Ready || st.URL == "" || st.URL == "about:blank" {
		return ControlState{}, controlNotReadyError()
	}
	if e.control != nil {
		return ControlState{}, controlHeldError()
	}
	e.control = &controlLease{tokenHash: hash, expiresAt: now.Add(m.opts.ControlLeaseTTL)}
	e.lastActive = now
	state := e.controlStateLocked(now)
	state.ControlToken = token
	return state, nil
}

// HeartbeatControl renews a live lease. A wrong token is treated as stale
// control state and fails closed by releasing the lease rather than letting an
// orphaned owner pause the agent until the idle timeout.
func (m *Manager) HeartbeatControl(ctx context.Context, sessionID, token string) (ControlState, error) {
	e, err := m.controlSession(ctx, sessionID)
	if err != nil {
		return ControlState{}, err
	}
	now := m.now()
	e.mu.Lock()
	defer e.mu.Unlock()
	e.expireControlLocked(now)
	if e.control == nil {
		return ControlState{}, controlInvalidError()
	}
	if !e.control.matches(token) {
		e.control = nil
		return ControlState{}, controlInvalidError()
	}
	e.control.expiresAt = now.Add(m.opts.ControlLeaseTTL)
	e.lastActive = now
	return e.controlStateLocked(now), nil
}

// ReleaseControl is intentionally idempotent and fail-closed. Even a stale or
// empty token releases a server-side lease, because the authenticated caller is
// explicitly handing back control and a wrong token must not strand the lease.
func (m *Manager) ReleaseControl(ctx context.Context, sessionID string, _ string) (ControlState, error) {
	e, err := m.controlSession(ctx, sessionID)
	if err != nil {
		return ControlState{}, err
	}
	now := m.now()
	e.mu.Lock()
	e.control = nil
	e.lastActive = now
	state := e.controlStateLocked(now)
	e.mu.Unlock()
	return state, nil
}

// DispatchUserInput validates the caller's lease and injects an ordered,
// already-whitelisted input batch into the same target the preview displays.
func (m *Manager) DispatchUserInput(ctx context.Context, sessionID, token string, events []InputEvent) error {
	if err := ValidateInputEvents(events); err != nil {
		return domain.E(domain.CodeInvalidArgument, err.Error())
	}
	e, err := m.controlSession(ctx, sessionID)
	if err != nil {
		return err
	}
	return e.use(ctx, func(rt Runtime) error {
		now := m.now()
		e.expireControlLocked(now)
		if e.control == nil {
			return controlInvalidError()
		}
		if !e.control.matches(token) {
			e.control = nil
			return controlInvalidError()
		}
		return rt.DispatchInput(ctx, events)
	})
}

// Navigate is the agent-facing browser mutation. It is suspended while a user
// control lease is live; screenshot and frames remain observational.
func (m *Manager) Navigate(ctx context.Context, sessionID, url string) (Page, error) {
	return m.navigate(ctx, sessionID, url, false, "")
}

// NavigateUser is the explicit operator navigation path. It preserves the
// original empty-state behavior of starting Chromium from the address bar, but
// once a control lease exists it requires that lease's token so another preview
// cannot mutate the page underneath the controller.
func (m *Manager) NavigateUser(ctx context.Context, sessionID, url, controlToken string) (Page, error) {
	return m.navigate(ctx, sessionID, url, true, controlToken)
}

func (m *Manager) navigate(ctx context.Context, sessionID, url string, user bool, controlToken string) (Page, error) {
	e, err := m.session(ctx, sessionID, true)
	if err != nil {
		return Page{}, err
	}
	var page Page
	err = e.use(ctx, func(rt Runtime) error {
		now := m.now()
		e.expireControlLocked(now)
		if e.control != nil {
			if !user {
				return agentPausedError()
			}
			if !e.control.matches(controlToken) {
				if controlToken != "" {
					e.control = nil
				}
				return controlInvalidError()
			}
		}
		var err error
		page, err = rt.Navigate(ctx, url)
		return err
	})
	return page, err
}

// AgentClick, AgentType, and AgentScroll are atomic agent-input entries. The
// session lock is held across both the live-lease check and runtime dispatch,
// so AcquireControl/DispatchUserInput cannot slip between them. A user lease
// pauses all agent input; observation remains available.
func (m *Manager) AgentClick(ctx context.Context, sessionID string, opts ClickOptions) (Page, error) {
	var page Page
	err := m.useInteraction(ctx, sessionID, true, func(rt InteractionRuntime) error {
		var err error
		page, err = rt.Click(ctx, opts)
		return err
	})
	return page, err
}

func (m *Manager) AgentType(ctx context.Context, sessionID string, opts TypeOptions) (Page, error) {
	var page Page
	err := m.useInteraction(ctx, sessionID, true, func(rt InteractionRuntime) error {
		var err error
		page, err = rt.Type(ctx, opts)
		return err
	})
	return page, err
}

func (m *Manager) AgentScroll(ctx context.Context, sessionID string, opts ScrollOptions) (Page, error) {
	var page Page
	err := m.useInteraction(ctx, sessionID, true, func(rt InteractionRuntime) error {
		var err error
		page, err = rt.Scroll(ctx, opts)
		return err
	})
	return page, err
}

// AgentReadDOM is observational and therefore remains available during human
// control, like Screenshot and frames. It still shares the session/runtime
// operation lock so it cannot observe a half-dispatched input batch.
func (m *Manager) AgentReadDOM(ctx context.Context, sessionID string, opts DOMOptions) (DOMSnapshot, error) {
	var snapshot DOMSnapshot
	err := m.useInteraction(ctx, sessionID, false, func(rt InteractionRuntime) error {
		var err error
		snapshot, err = rt.ReadDOM(ctx, opts)
		return err
	})
	return snapshot, err
}

func (m *Manager) useInteraction(ctx context.Context, sessionID string, agentInput bool, fn func(InteractionRuntime) error) error {
	e, err := m.session(ctx, sessionID, true)
	if err != nil {
		return err
	}
	return e.use(ctx, func(rt Runtime) error {
		interaction, ok := rt.(InteractionRuntime)
		if !ok {
			return domain.E(domain.CodeToolError, "browser runtime does not support agent interaction")
		}
		if agentInput {
			e.expireControlLocked(m.now())
			if e.control != nil {
				return agentPausedError()
			}
		}
		return fn(interaction)
	})
}

// Screenshot captures the current page as a bounded JPEG artifact.
func (m *Manager) Screenshot(ctx context.Context, sessionID string, fullPage bool) (Screenshot, error) {
	e, err := m.session(ctx, sessionID, true)
	if err != nil {
		return Screenshot{}, err
	}
	var shot Screenshot
	err = e.use(ctx, func(rt Runtime) error {
		var err error
		shot, err = rt.Screenshot(ctx, fullPage)
		return err
	})
	return shot, err
}

// SetViewport applies the visible preview size to a live browser. It is a
// no-op while Chromium is inactive so clients can debounce resize and restore
// calls without accidentally starting a browser or racing navigation startup.
func (m *Manager) SetViewport(ctx context.Context, sessionID string, width, height int) error {
	if err := m.validate(sessionID); err != nil {
		return err
	}
	if !validViewport(width, height) {
		return fmt.Errorf("browser viewport must be %d-%d px wide and %d-%d px high", browserMinViewport, browserMaxViewportWidth, browserMinViewport, browserMaxViewportHeight)
	}
	e, err := m.session(ctx, sessionID, false)
	if err != nil {
		return err
	}
	if e == nil {
		return nil
	}
	return e.use(ctx, func(rt Runtime) error {
		viewport, ok := rt.(ViewportRuntime)
		if !ok {
			return domain.E(domain.CodeToolError, "browser runtime does not support viewport resize")
		}
		return viewport.SetViewport(ctx, width, height)
	})
}

// SubscribeFrames attaches to an already-live session browser and returns a
// lossy frame channel. It deliberately does not start Chromium: opening the
// preview after a service restart must produce an empty state, not a blank
// about:blank browser that merely looks like a page. Slow consumers drop
// frames rather than accumulating pixels in memory.
func (m *Manager) SubscribeFrames(ctx context.Context, sessionID string) (<-chan Frame, error) {
	e, err := m.session(ctx, sessionID, false)
	if err != nil {
		return nil, err
	}
	if e == nil {
		return nil, controlInactiveError()
	}
	if err := e.waitReady(ctx); err != nil {
		return nil, err
	}
	e.mu.Lock()
	if e.startErr != nil {
		err := e.startErr
		e.mu.Unlock()
		return nil, err
	}
	if e.closed || e.rt == nil {
		e.mu.Unlock()
		return nil, fmt.Errorf("browser session is closed")
	}
	rt := e.rt
	e.subscribers++
	e.lastActive = time.Now()
	e.mu.Unlock()

	frames, err := rt.SubscribeFrames(ctx)
	if err != nil {
		e.mu.Lock()
		e.subscribers--
		e.mu.Unlock()
		return nil, err
	}
	out := make(chan Frame, 8)
	go func() {
		defer close(out)
		defer func() {
			e.mu.Lock()
			e.subscribers--
			e.mu.Unlock()
		}()
		for frame := range frames {
			select {
			case out <- frame:
			default:
				// Live previews are lossy; never queue unbounded image bytes.
			}
		}
	}()
	return out, nil
}

// Status reads the existing session state without starting Chromium. The
// availability fields tell the UI whether this host can start one.
func (m *Manager) Status(ctx context.Context, sessionID string) (Status, error) {
	out := Status{Enabled: !m.opts.Disabled, Control: ControlState{Owner: ControlOwnerAgent}}
	if err := m.validate(sessionID); err != nil {
		out.Error = err.Error()
		return out, err
	}
	if !out.Enabled {
		out.Error = "the agent browser is disabled in the server configuration"
		return out, nil
	}
	if _, err := FindBinary(m.opts.BinaryPath); err != nil {
		out.Error = err.Error()
	} else {
		out.Available = true
	}

	m.mu.Lock()
	e := m.sessions[sessionID]
	m.mu.Unlock()
	if e == nil {
		return out, nil
	}
	select {
	case <-e.ready:
	default:
		out.Active = true
		out.Starting = true
		return out, nil
	}
	e.mu.Lock()
	rt, startErr, closed := e.rt, e.startErr, e.closed
	out.Control = e.controlStateLocked(m.now())
	e.mu.Unlock()
	if startErr != nil {
		out.Error = startErr.Error()
		return out, nil
	}
	if closed || rt == nil {
		return out, nil
	}
	st, err := rt.Status(ctx)
	out.Active = true
	out.URL, out.Title = st.URL, st.Title
	if err != nil {
		out.Error = err.Error()
		return out, nil
	}
	out.Ready = st.Error == ""
	if st.Error != "" {
		out.Error = st.Error
	}
	return out, nil
}

// CloseSession idles out one browser explicitly.
func (m *Manager) CloseSession(ctx context.Context, sessionID string) {
	m.mu.Lock()
	e := m.sessions[sessionID]
	delete(m.sessions, sessionID)
	m.mu.Unlock()
	if e != nil {
		e.close(ctx)
	}
}

// Close stops every supervised browser and the idle reaper.
func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.once.Do(func() {
		m.mu.Lock()
		m.closed = true
		entries := make([]*sessionEntry, 0, len(m.sessions))
		for id, e := range m.sessions {
			entries = append(entries, e)
			delete(m.sessions, id)
		}
		close(m.stop)
		m.mu.Unlock()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, e := range entries {
			// Mark starting entries closed before waiting for their factories.
			// finishStart then closes any late runtime instead of admitting it.
			e.close(ctx)
		}

		// A factory that was already starting when Close began must finish its
		// cleanup before the supervisor returns. finishStart closes a runtime
		// that lost the race with Close, so non-Linux children and profiles are
		// not left behind by a serve shutdown during browser startup.
		m.starts.Wait()
	})
	m.wg.Wait()
}

func (m *Manager) janitor() {
	defer m.wg.Done()
	ticker := time.NewTicker(m.opts.JanitorInterval)
	defer ticker.Stop()
	for {
		select {
		case <-m.stop:
			return
		case now := <-ticker.C:
			m.mu.Lock()
			type victim struct {
				id string
				e  *sessionEntry
			}
			var victims []victim
			for id, e := range m.sessions {
				select {
				case <-e.ready:
				default:
					continue
				}
				e.mu.Lock()
				e.expireControlLocked(now)
				idle := !e.closed && e.startErr == nil && e.subscribers == 0 && now.Sub(e.lastActive) >= m.opts.IdleTimeout
				e.mu.Unlock()
				if idle {
					victims = append(victims, victim{id, e})
					delete(m.sessions, id)
				}
			}
			m.mu.Unlock()
			for _, victim := range victims {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				victim.e.close(ctx)
				cancel()
			}
		}
	}
}

// EnsureBaseDir creates the per-session parent directory used by production
// Chromium runtimes. It is separate from process launch so tests can use a
// fake factory without creating state outside their temporary directory.
func EnsureBaseDir(dir string) error {
	if dir == "" {
		return fmt.Errorf("browser runtime directory is empty")
	}
	return os.MkdirAll(dir, 0o700)
}
