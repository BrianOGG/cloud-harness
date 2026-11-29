package browser

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/security"
)

const defaultIdleTimeout = 3 * time.Minute

// Options configure the session browser supervisor. BaseDir must be outside
// the workspace; production passes the cloud-harness configuration directory's
// browser subdirectory.
type Options struct {
	BinaryPath      string
	BaseDir         string
	Disabled        bool
	IdleTimeout     time.Duration
	JanitorInterval time.Duration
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
}

// NewManager builds a Chromium-backed supervisor.
func NewManager(opts Options) *Manager {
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

type sessionEntry struct {
	ready chan struct{}

	mu          sync.Mutex
	rt          Runtime
	startErr    error
	closed      bool
	lastActive  time.Time
	subscribers int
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

func (e *sessionEntry) finishStart(rt Runtime, err error) {
	e.mu.Lock()
	e.rt = rt
	e.startErr = err
	e.lastActive = time.Now()
	close(e.ready)
	e.mu.Unlock()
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

func (e *sessionEntry) subscriberCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.subscribers
}

func (e *sessionEntry) close(ctx context.Context) {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.closed = true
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
			st, err := rt.Status(ctx)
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
		m.mu.Unlock()

		baseDir := m.opts.BaseDir
		if baseDir == "" {
			var err error
			baseDir, err = DefaultBaseDir()
			if err != nil {
				e.finishStart(nil, fmt.Errorf("browser runtime directory: %w", err))
				m.removeSession(id, e)
				return nil, e.startErr
			}
		}
		rt, err := m.factory(ctx, id, SessionOptions{BinaryPath: m.opts.BinaryPath, BaseDir: baseDir})
		e.finishStart(rt, err)
		if err != nil {
			m.removeSession(id, e)
			return nil, err
		}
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

// Navigate drives the session browser. Concurrent user and agent operations
// are serialized by the session entry.
func (m *Manager) Navigate(ctx context.Context, sessionID, url string) (Page, error) {
	e, err := m.session(ctx, sessionID, true)
	if err != nil {
		return Page{}, err
	}
	var page Page
	err = e.use(ctx, func(rt Runtime) error {
		var err error
		page, err = rt.Navigate(ctx, url)
		return err
	})
	return page, err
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

// SubscribeFrames starts the session browser on demand and returns a live,
// lossy frame channel. Slow consumers drop frames rather than accumulating
// pixels in memory.
func (m *Manager) SubscribeFrames(ctx context.Context, sessionID string) (<-chan Frame, error) {
	e, err := m.session(ctx, sessionID, true)
	if err != nil {
		return nil, err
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
	out := Status{Enabled: !m.opts.Disabled}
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
			e.close(ctx)
		}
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
