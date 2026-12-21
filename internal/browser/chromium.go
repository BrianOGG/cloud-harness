package browser

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	browserViewportWidth     = 1280
	browserViewportHeight    = 800
	browserMinViewport       = 240
	browserMaxViewportWidth  = 1280
	browserMaxViewportHeight = 1000
	screencastJPEGQuality    = 80
	screencastMaxWidth       = browserMaxViewportWidth
	screencastMaxHeight      = browserMaxViewportHeight
	maxScreenshotBytes       = 10 << 20
	navigationTimeout        = 25 * time.Second
)

var chromiumCandidates = []string{
	"chromium",
	"chromium-browser",
	"google-chrome",
	"google-chrome-stable",
	"chrome",
	"/usr/bin/chromium",
	"/usr/bin/chromium-browser",
	"/usr/bin/google-chrome",
	"/opt/google/chrome/chrome",
	"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
	"/Applications/Chromium.app/Contents/MacOS/Chromium",
}

// FindBinary locates a system Chromium/Chrome executable. CLOUD_HARNESS_CHROMIUM
// or configuration may name an explicit binary; discovery otherwise stays on
// PATH and common Linux/macOS installation paths.
func FindBinary(configured string) (string, error) {
	if configured == "" {
		configured = os.Getenv("CLOUD_HARNESS_CHROMIUM")
	}
	if configured != "" {
		if strings.ContainsRune(configured, os.PathSeparator) {
			if executableFile(configured) {
				return filepath.Abs(configured)
			}
			return "", fmt.Errorf("configured Chromium executable %q does not exist or is not executable", configured)
		}
		if path, err := exec.LookPath(configured); err == nil {
			return path, nil
		}
		return "", fmt.Errorf("configured Chromium executable %q was not found on PATH", configured)
	}
	for _, candidate := range chromiumCandidates {
		if strings.ContainsRune(candidate, os.PathSeparator) {
			if executableFile(candidate) {
				return candidate, nil
			}
			continue
		}
		if path, err := exec.LookPath(candidate); err == nil {
			return path, nil
		}
	}
	return "", fmt.Errorf("chromium or chrome is not installed on the host; install chromium/google-chrome or set CLOUD_HARNESS_CHROMIUM")
}

func executableFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

type tailBuffer struct {
	mu sync.Mutex
	b  []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	t.b = append(t.b, p...)
	if len(t.b) > 8192 {
		copy(t.b, t.b[len(t.b)-8192:])
		t.b = t.b[:8192]
	}
	t.mu.Unlock()
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.b))
}

type chromiumRuntime struct {
	cmd           *exec.Cmd
	conn          cdpConnection
	cdpSession    string
	targetID      string
	dir           string
	relocatedBase string
	stderr        *tailBuffer
	waitCh        <-chan error

	opMu sync.Mutex

	viewportMu     sync.RWMutex
	viewportWidth  int
	viewportHeight int
	pixelRatio     int

	statusMu    sync.Mutex
	fatalErr    error
	intentional bool

	processDone chan struct{}
	done        chan struct{}
	closeOnce   sync.Once

	eventsMu sync.Mutex
	waiters  map[string][]chan struct{}

	frameMu    sync.Mutex
	streamMu   sync.Mutex
	listeners  map[chan Frame]struct{}
	screencast bool
}

// StartChromium launches one non-persistent, headless Chromium session with a
// loopback-only DevTools port. The caller owns Close; the user-data directory
// is removed when that runtime closes.
func StartChromium(ctx context.Context, sessionID string, opts SessionOptions) (Runtime, error) {
	if !validSessionID(sessionID) {
		return nil, fmt.Errorf("invalid browser session id")
	}
	if opts.BaseDir == "" {
		return nil, fmt.Errorf("browser runtime directory is empty")
	}
	binary, err := FindBinary(opts.BinaryPath)
	if err != nil {
		return nil, err
	}
	baseDir, relocatedBase := resolveRuntimeBaseDir(binary, opts.BaseDir)
	sessionDir := filepath.Join(baseDir, sessionID)
	if filepath.Clean(sessionDir) != filepath.Join(filepath.Clean(baseDir), sessionID) {
		return nil, fmt.Errorf("invalid browser session directory")
	}
	cleanupDir := func() {
		_ = os.RemoveAll(sessionDir)
		if relocatedBase != "" {
			_ = os.Remove(relocatedBase)
		}
	}
	// The default profile is non-persistent: cookies and login state die with
	// the process/session instead of being reused from an earlier runtime.
	if err := os.RemoveAll(sessionDir); err != nil {
		return nil, fmt.Errorf("clear browser session state: %w", err)
	}
	if relocatedBase != "" {
		if err := os.MkdirAll(relocatedBase, 0o700); err != nil {
			return nil, fmt.Errorf("create snap browser runtime directory: %w", err)
		}
	}
	for _, dir := range []string{
		filepath.Join(sessionDir, "profile"),
		filepath.Join(sessionDir, "crash-dumps"),
		filepath.Join(sessionDir, "downloads"),
		filepath.Join(sessionDir, "xdg-config"),
		filepath.Join(sessionDir, "xdg-cache"),
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("create browser runtime directory: %w", err)
		}
	}
	profile := filepath.Join(sessionDir, "profile")
	port, err := allocateLoopbackPort()
	if err != nil {
		cleanupDir()
		return nil, err
	}
	// Chromium caps screencasts at the compositor surface size. Both the
	// surface and page metrics must use the same ratio for a sharp preview.
	pixelRatio := 1
	if opts.HighDPI {
		pixelRatio = 2
	}
	args := []string{
		"--headless=new",
		"--remote-debugging-address=127.0.0.1",
		"--remote-debugging-port=" + strconv.Itoa(port),
		"--user-data-dir=" + profile,
		"--crash-dumps-dir=" + filepath.Join(sessionDir, "crash-dumps"),
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-background-networking",
		"--disable-component-update",
		"--disable-default-apps",
		"--disable-dev-shm-usage",
		"--disable-extensions",
		"--disable-gpu",
		"--disable-session-crashed-bubble",
		"--disable-sync",
		"--hide-crash-restore-bubble",
		"--metrics-recording-only",
		"--mute-audio",
		"--password-store=basic",
		"--use-mock-keychain",
		"--force-device-scale-factor=" + strconv.Itoa(pixelRatio),
		"--window-size=" + strconv.Itoa(browserViewportWidth) + "," + strconv.Itoa(browserViewportHeight+160),
	}
	if chromiumNeedsNoSandbox() {
		args = append(args, "--no-sandbox", "--disable-setuid-sandbox")
	}
	args = append(args, "about:blank")
	cmd := exec.Command(binary, args...)
	cmd.SysProcAttr = chromiumSysProcAttr()
	cmd.Env = replaceEnv(chromiumEnv(), map[string]string{
		"XDG_CONFIG_HOME": filepath.Join(sessionDir, "xdg-config"),
		"XDG_CACHE_HOME":  filepath.Join(sessionDir, "xdg-cache"),
	})
	stderr := &tailBuffer{}
	cmd.Stdout = stderr
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		cleanupDir()
		return nil, fmt.Errorf("start Chromium: %w", err)
	}
	// Lets the next harness start reap this browser if this one is killed.
	_ = writePIDFile(sessionDir, cmd.Process.Pid)
	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()

	portFile := filepath.Join(profile, "DevToolsActivePort")
	wsPath, err := waitForDevToolsReady(ctx, port, portFile, waitCh, stderr)
	if err != nil {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			if waitErr := <-waitCh; waitErr != nil {
				err = errors.Join(err, fmt.Errorf("wait for Chromium exit: %w", waitErr))
			}
		}
		cleanupDir()
		return nil, err
	}
	rt := &chromiumRuntime{
		cmd: cmd, targetID: "", dir: sessionDir, relocatedBase: relocatedBase, stderr: stderr, waitCh: waitCh,
		viewportWidth: browserViewportWidth, viewportHeight: browserViewportHeight, pixelRatio: pixelRatio,
		processDone: make(chan struct{}), done: make(chan struct{}), waiters: map[string][]chan struct{}{}, listeners: map[chan Frame]struct{}{},
	}
	wsURL := "ws://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(port)) + wsPath
	conn, err := connectCDP(ctx, wsURL, rt.handleEvent)
	// A cold Chromium on a loaded host can accept the socket long before it
	// answers the upgrade, so one handshake timeout is not yet a failure.
	for attempt := 0; err != nil && attempt < 2 && ctx.Err() == nil; attempt++ {
		conn, err = connectCDP(ctx, wsURL, rt.handleEvent)
	}
	if err != nil {
		_ = cmd.Process.Kill()
		if waitErr := <-waitCh; waitErr != nil {
			err = errors.Join(err, fmt.Errorf("wait for Chromium exit: %w", waitErr))
		}
		cleanupDir()
		return nil, fmt.Errorf("connect Chromium DevTools: %w", err)
	}
	rt.conn = conn
	cleanup := func(err error) (Runtime, error) {
		rt.setIntentional()
		conn.Close()
		_ = cmd.Process.Kill()
		if waitErr := <-waitCh; waitErr != nil {
			err = errors.Join(err, fmt.Errorf("wait for Chromium exit: %w", waitErr))
		}
		cleanupDir()
		return nil, err
	}
	var target struct {
		TargetID string `json:"targetId"`
	}
	if err := conn.call(ctx, "", "Target.createTarget", map[string]any{"url": "about:blank"}, &target); err != nil {
		return cleanup(fmt.Errorf("create browser page: %w", err))
	}
	rt.targetID = target.TargetID
	var attached struct {
		SessionID string `json:"sessionId"`
	}
	if err := conn.call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": rt.targetID, "flatten": true}, &attached); err != nil {
		return cleanup(fmt.Errorf("attach browser page: %w", err))
	}
	rt.cdpSession = attached.SessionID
	if err := conn.call(ctx, rt.cdpSession, "Page.enable", nil, nil); err != nil {
		return cleanup(fmt.Errorf("enable browser page events: %w", err))
	}
	if err := conn.call(ctx, rt.cdpSession, "Emulation.setDeviceMetricsOverride", map[string]any{
		"width": browserViewportWidth, "height": browserViewportHeight, "deviceScaleFactor": pixelRatio, "mobile": false,
	}, nil); err != nil {
		return cleanup(fmt.Errorf("configure browser viewport: %w", err))
	}
	if err := conn.call(ctx, "", "Browser.setDownloadBehavior", map[string]any{
		"behavior": "allow", "downloadPath": filepath.Join(sessionDir, "downloads"),
	}, nil); err != nil {
		return cleanup(fmt.Errorf("isolate browser downloads: %w", err))
	}
	go rt.monitor()
	return rt, nil
}

func replaceEnv(env []string, values map[string]string) []string {
	out := make([]string, 0, len(env)+len(values))
	seen := map[string]bool{}
	for _, row := range env {
		name, _, _ := strings.Cut(row, "=")
		if replacement, ok := values[name]; ok {
			out = append(out, name+"="+replacement)
			seen[name] = true
			continue
		}
		out = append(out, row)
	}
	for name, value := range values {
		if !seen[name] {
			out = append(out, name+"="+value)
		}
	}
	return out
}

func allocateLoopbackPort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, fmt.Errorf("reserve loopback DevTools port: %w", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		return 0, fmt.Errorf("reserve loopback DevTools port: %w", err)
	}
	return port, nil
}

func chromiumEnv() []string {
	var env []string
	for _, name := range []string{"HOME", "USER", "PATH", "LANG", "LC_ALL", "TZ", "TMPDIR", "DISPLAY", "XAUTHORITY", "XDG_RUNTIME_DIR", "WAYLAND_DISPLAY", "SystemRoot", "TEMP", "TMP"} {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	return env
}

func chromiumNeedsNoSandbox() bool {
	return os.Geteuid() == 0
}

func waitForDevToolsReady(ctx context.Context, port int, file string, waitCh <-chan error, stderr *tailBuffer) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	ticks := 0
	for {
		select {
		case err := <-waitCh:
			return "", chromiumStartError(err, stderr)
		case <-ctx.Done():
			return "", fmt.Errorf("chromium did not open its loopback DevTools port: %w%s%s", ctx.Err(), formatChromiumTail(stderr), formatDevToolsPortState(port))
		case <-ticker.C:
			ticks++
			if _, path, ok := readDevToolsActivePort(file); ok {
				return path, nil
			}
			if path, ok := devToolsPathFromListeningLine(stderr, port); ok {
				return path, nil
			}
			if ticks%5 == 0 {
				if path, ok := devToolsPathFromHTTP(ctx, port); ok {
					return path, nil
				}
			}
		}
	}
}

func devToolsPathFromHTTP(ctx context.Context, port int) (string, bool) {
	hostport := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	reqCtx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	conn, err := (&net.Dialer{Timeout: 200 * time.Millisecond}).DialContext(reqCtx, "tcp", hostport)
	if err != nil {
		return "", false
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(250 * time.Millisecond))
	req := "GET /json/version HTTP/1.0\r\nHost: " + hostport + "\r\nConnection: close\r\n\r\n"
	if _, err := io.WriteString(conn, req); err != nil {
		return "", false
	}
	raw, err := io.ReadAll(io.LimitReader(conn, 64<<10))
	if err != nil {
		return "", false
	}
	head, body, ok := bytes.Cut(raw, []byte("\r\n\r\n"))
	if !ok {
		return "", false
	}
	statusLine, _, _ := bytes.Cut(head, []byte("\r\n"))
	if !bytes.HasPrefix(statusLine, []byte("HTTP/1.")) || !bytes.Contains(statusLine, []byte(" 200 ")) {
		return "", false
	}
	var payload struct {
		WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
	}
	if json.Unmarshal(body, &payload) != nil {
		return "", false
	}
	rest, ok := strings.CutPrefix(strings.TrimSpace(payload.WebSocketDebuggerURL), "ws://"+hostport)
	if !ok || rest == "" || !strings.HasPrefix(rest, "/") {
		return "", false
	}
	return rest, true
}

// resolveRuntimeBaseDir returns a writable base directory for the chosen
// Chromium executable. Snap-packaged Chromium on Ubuntu runs under strict
// AppArmor confinement that denies access to hidden dot-directories under $HOME
// (such as ~/.config/cloud-harness/browser) and isolates /tmp; relocating its
// runtime directory into ~/snap/<name>/common keeps profiles isolated,
// non-workspace, and writable by the Snap sandbox.
func resolveRuntimeBaseDir(binary, configuredBaseDir string) (baseDir, relocatedBase string) {
	snapName, isSnap := snapPackageName(binary)
	if !isSnap {
		return configuredBaseDir, ""
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return configuredBaseDir, ""
	}
	snapCommon := filepath.Join(home, "snap", snapName, "common")
	cleanBase := filepath.Clean(configuredBaseDir)
	if cleanBase == snapCommon || strings.HasPrefix(cleanBase, snapCommon+string(os.PathSeparator)) {
		return cleanBase, ""
	}
	sum := sha256.Sum256([]byte(cleanBase))
	relocated := filepath.Join(snapCommon, "cloud-harness-browser-"+hex.EncodeToString(sum[:6]))
	return relocated, relocated
}

func snapPackageName(binary string) (string, bool) {
	clean := filepath.Clean(strings.TrimSpace(binary))
	if clean == "" {
		return "", false
	}
	if name, ok := snapNameFromPath(clean); ok {
		return name, true
	}
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		resolved = filepath.Clean(resolved)
		if name, ok := snapNameFromPath(resolved); ok {
			return name, true
		}
		if resolved == "/usr/bin/snap" {
			return normalizeSnapName(filepath.Base(clean)), true
		}
	}
	if info, err := os.Stat(clean); err == nil && info.Mode().IsRegular() && info.Size() > 2 && info.Size() < 8192 {
		if raw, err := os.ReadFile(clean); err == nil && bytes.HasPrefix(raw, []byte("#!")) {
			text := string(raw)
			if strings.Contains(text, "/snap/bin/") || strings.Contains(text, "snap run ") {
				return normalizeSnapName(filepath.Base(clean)), true
			}
		}
	}
	return "", false
}

func snapNameFromPath(p string) (string, bool) {
	if rest, ok := strings.CutPrefix(p, "/snap/bin/"); ok && rest != "" {
		seg, _, _ := strings.Cut(rest, string(os.PathSeparator))
		return normalizeSnapName(seg), true
	}
	if rest, ok := strings.CutPrefix(p, "/snap/"); ok && rest != "" {
		seg, _, _ := strings.Cut(rest, string(os.PathSeparator))
		if seg != "" && seg != "bin" {
			return normalizeSnapName(seg), true
		}
	}
	return "", false
}

func normalizeSnapName(base string) string {
	name, _, _ := strings.Cut(strings.TrimSpace(base), ".")
	if name == "" || name == "chromium-browser" {
		return "chromium"
	}
	return name
}

func formatChromiumTail(stderr *tailBuffer) string {
	if stderr == nil {
		return ""
	}
	if tail := stderr.String(); tail != "" {
		return ": " + tail
	}
	return ""
}

func formatDevToolsPortState(port int) string {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 200*time.Millisecond)
	if err != nil {
		return ": loopback port not accepting connections"
	}
	_ = conn.Close()
	return ": loopback port is open but DevToolsActivePort was not written"
}

func devToolsPathFromListeningLine(stderr *tailBuffer, port int) (string, bool) {
	if stderr == nil {
		return "", false
	}
	hostport := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	prefix := "DevTools listening on ws://" + hostport
	text := stderr.String()
	start := strings.Index(text, prefix)
	if start < 0 {
		return "", false
	}
	line := text[start+len("DevTools listening on "):]
	if i := strings.IndexAny(line, "\r\n"); i >= 0 {
		line = line[:i]
	}
	line = strings.TrimSpace(line)
	rest, ok := strings.CutPrefix(line, "ws://"+hostport)
	if !ok || rest == "" || !strings.HasPrefix(rest, "/") {
		return "", false
	}
	return rest, true
}

func readDevToolsActivePort(file string) (int, string, bool) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return 0, "", false
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) < 2 {
		return 0, "", false
	}
	port, err := strconv.Atoi(strings.TrimSpace(lines[0]))
	if err != nil || port <= 0 || port > 65535 {
		return 0, "", false
	}
	path := strings.TrimSpace(lines[1])
	if path == "" || !strings.HasPrefix(path, "/") {
		return 0, "", false
	}
	return port, path, true
}

func chromiumStartError(err error, stderr *tailBuffer) error {
	message := "chromium exited during startup"
	if err != nil {
		message += ": " + err.Error()
	}
	if tail := stderr.String(); tail != "" {
		message += ": " + tail
	}
	return errors.New(message)
}

func (r *chromiumRuntime) monitor() {
	err := <-r.waitCh
	r.statusMu.Lock()
	intentional := r.intentional
	if !intentional {
		message := "Chromium exited unexpectedly"
		if err != nil {
			message += ": " + err.Error()
		}
		if tail := r.stderr.String(); tail != "" {
			message += ": " + tail
		}
		r.fatalErr = errors.New(message)
	}
	r.statusMu.Unlock()
	if r.conn != nil {
		r.conn.closeWithError(fmt.Errorf("chromium process exited"))
	}
	r.closeFrames()
	r.closeDone()
	close(r.processDone)
}

func (r *chromiumRuntime) setIntentional() {
	r.statusMu.Lock()
	r.intentional = true
	r.statusMu.Unlock()
}

func (r *chromiumRuntime) failure() error {
	r.statusMu.Lock()
	defer r.statusMu.Unlock()
	if r.fatalErr != nil {
		return r.fatalErr
	}
	return nil
}

func (r *chromiumRuntime) closeDone() {
	select {
	case <-r.done:
	default:
		close(r.done)
	}
}

func (r *chromiumRuntime) Close(ctx context.Context) error {
	r.closeOnce.Do(func() {
		r.setIntentional()
		if r.conn != nil {
			callCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 700*time.Millisecond)
			_ = r.conn.call(callCtx, "", "Browser.close", nil, nil)
			cancel()
			r.conn.Close()
		}
		select {
		case <-r.processDone:
		case <-time.After(1200 * time.Millisecond):
			if r.cmd.Process != nil {
				_ = r.cmd.Process.Kill()
			}
			<-r.processDone
		case <-ctx.Done():
			if r.cmd.Process != nil {
				_ = r.cmd.Process.Kill()
			}
			<-r.processDone
		}
		r.closeFrames()
		r.closeDone()
		// Login state, cache, crash dumps and downloads are session runtime
		// artifacts. Removing the directory is what makes the default profile
		// non-persistent after the supervised process exits.
		_ = os.RemoveAll(r.dir)
		if r.relocatedBase != "" {
			_ = os.Remove(r.relocatedBase)
		}
	})
	return nil
}

func (r *chromiumRuntime) handleEvent(event cdpEvent) {
	if event.Method == "Page.loadEventFired" {
		r.notifyEvent(event.Method)
		return
	}
	if event.Method != "Page.screencastFrame" || event.SessionID != r.cdpSession {
		return
	}
	var payload struct {
		SessionID int    `json:"sessionId"`
		Data      string `json:"data"`
		Metadata  struct {
			DeviceWidth  int `json:"deviceWidth"`
			DeviceHeight int `json:"deviceHeight"`
		} `json:"metadata"`
	}
	if json.Unmarshal(event.Params, &payload) != nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = r.conn.call(ctx, r.cdpSession, "Page.screencastFrameAck", map[string]any{"sessionId": payload.SessionID}, nil)
		cancel()
	}()
	data, err := base64.StdEncoding.DecodeString(payload.Data)
	if err != nil || len(data) == 0 {
		return
	}
	imageConfig, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || format != "jpeg" || imageConfig.Width <= 0 || imageConfig.Height <= 0 {
		return
	}
	frame := Frame{
		Data: data, MediaType: "image/jpeg",
		ViewportWidth: payload.Metadata.DeviceWidth, ViewportHeight: payload.Metadata.DeviceHeight,
		ImageWidth: imageConfig.Width, ImageHeight: imageConfig.Height,
		At: time.Now(),
	}
	r.frameMu.Lock()
	for ch := range r.listeners {
		select {
		case ch <- frame:
		default:
		}
	}
	r.frameMu.Unlock()
}

func (r *chromiumRuntime) notifyEvent(method string) {
	r.eventsMu.Lock()
	for _, ch := range r.waiters[method] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	r.eventsMu.Unlock()
}

func (r *chromiumRuntime) waitForEvent(method string) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	r.eventsMu.Lock()
	r.waiters[method] = append(r.waiters[method], ch)
	r.eventsMu.Unlock()
	return ch, func() {
		r.eventsMu.Lock()
		waiters := r.waiters[method]
		for i, waiter := range waiters {
			if waiter == ch {
				waiters = append(waiters[:i], waiters[i+1:]...)
				break
			}
		}
		if len(waiters) == 0 {
			delete(r.waiters, method)
		} else {
			r.waiters[method] = waiters
		}
		r.eventsMu.Unlock()
	}
}

func (r *chromiumRuntime) info(ctx context.Context) (Page, error) {
	var response struct {
		TargetInfo struct {
			URL   string `json:"url"`
			Title string `json:"title"`
		} `json:"targetInfo"`
	}
	if err := r.conn.call(ctx, "", "Target.getTargetInfo", map[string]any{"targetId": r.targetID}, &response); err != nil {
		return Page{}, err
	}
	return Page{URL: response.TargetInfo.URL, Title: response.TargetInfo.Title, OK: true}, nil
}

func (r *chromiumRuntime) Status(ctx context.Context) (Status, error) {
	if err := r.failure(); err != nil {
		return Status{Error: err.Error()}, nil
	}
	callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	page, err := r.info(callCtx)
	cancel()
	if err != nil {
		return Status{Error: err.Error()}, nil
	}
	return Status{Ready: true, URL: page.URL, Title: page.Title}, nil
}

type NavigationError string

func (e NavigationError) Error() string { return "navigation failed: " + string(e) }

func (r *chromiumRuntime) Navigate(ctx context.Context, url string) (Page, error) {
	r.opMu.Lock()
	defer r.opMu.Unlock()
	if err := r.failure(); err != nil {
		return Page{}, err
	}
	navCtx, cancel := context.WithTimeout(ctx, navigationTimeout)
	defer cancel()
	loaded, unwait := r.waitForEvent("Page.loadEventFired")
	defer unwait()
	var navigation struct {
		ErrorText string `json:"errorText"`
	}
	if err := r.conn.call(navCtx, r.cdpSession, "Page.navigate", map[string]any{"url": url}, &navigation); err != nil {
		return Page{}, fmt.Errorf("navigate browser page: %w", err)
	}
	if navigation.ErrorText != "" {
		return Page{}, NavigationError(navigation.ErrorText)
	}
	select {
	case <-loaded:
	case <-navCtx.Done():
		return Page{}, fmt.Errorf("navigation did not finish loading: %w", navCtx.Err())
	}
	page, err := r.info(navCtx)
	if err != nil {
		return Page{}, err
	}
	// Target title updates are asynchronous on some pages. Poll briefly, but do
	// not treat an empty title as a navigation failure.
	deadline := time.Now().Add(700 * time.Millisecond)
	for page.Title == "" && time.Now().Before(deadline) {
		select {
		case <-time.After(50 * time.Millisecond):
		case <-navCtx.Done():
			return page, nil
		}
		if next, err := r.info(navCtx); err == nil {
			page = next
		}
	}
	page.OK = true
	return page, nil
}

func (r *chromiumRuntime) Screenshot(ctx context.Context, fullPage bool) (Screenshot, error) {
	r.opMu.Lock()
	defer r.opMu.Unlock()
	if err := r.failure(); err != nil {
		return Screenshot{}, err
	}
	page, err := r.info(ctx)
	if err != nil {
		return Screenshot{}, err
	}
	var data []byte
	var width, height int
	vw, vh := r.viewportSize()
	// The live preview uses device pixels. Agent clicks use CSS pixels, so
	// request a CSS-sized JPEG without changing the live device scale.
	var clip map[string]any
	if r.pixelRatio > 1 {
		var metrics struct {
			Viewport struct{ PageX, PageY float64 }  `json:"cssVisualViewport"`
			Content  struct{ Width, Height float64 } `json:"cssContentSize"`
		}
		if err := r.conn.call(ctx, r.cdpSession, "Page.getLayoutMetrics", nil, &metrics); err != nil {
			return Screenshot{}, fmt.Errorf("measure browser screenshot: %w", err)
		}
		clip = map[string]any{"x": metrics.Viewport.PageX, "y": metrics.Viewport.PageY, "width": vw, "height": vh}
		if fullPage {
			clip = map[string]any{"x": 0, "y": 0, "width": metrics.Content.Width, "height": metrics.Content.Height}
		}
	}
	for _, scale := range []float64{1, 0.75, 0.5} {
		var capture struct {
			Data string `json:"data"`
		}
		params := map[string]any{
			"format": "jpeg", "quality": 82, "fromSurface": true, "captureBeyondViewport": fullPage,
		}
		if clip != nil {
			clip["scale"] = scale / float64(r.pixelRatio)
			params["clip"] = clip
		}
		if err := r.conn.call(ctx, r.cdpSession, "Page.captureScreenshot", params, &capture); err != nil {
			return Screenshot{}, fmt.Errorf("capture browser screenshot: %w", err)
		}
		decoded, err := base64.StdEncoding.DecodeString(capture.Data)
		if err != nil || len(decoded) == 0 {
			return Screenshot{}, fmt.Errorf("chromium returned an invalid screenshot")
		}
		if len(decoded) > maxScreenshotBytes {
			continue
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(decoded))
		if err != nil {
			return Screenshot{}, fmt.Errorf("chromium returned an unreadable screenshot: %w", err)
		}
		data, width, height = decoded, cfg.Width, cfg.Height
		break
	}
	if len(data) == 0 {
		return Screenshot{}, fmt.Errorf("screenshot exceeds the 10 MiB image limit")
	}
	return Screenshot{ViewportWidth: vw, ViewportHeight: vh, URL: page.URL, Title: page.Title, OK: true, Data: data, MediaType: "image/jpeg", Width: width, Height: height}, nil
}

func (r *chromiumRuntime) viewportSize() (int, int) {
	r.viewportMu.RLock()
	width, height := r.viewportWidth, r.viewportHeight
	r.viewportMu.RUnlock()
	if width == 0 || height == 0 {
		return browserViewportWidth, browserViewportHeight
	}
	return width, height
}

func validViewport(width, height int) bool {
	return width >= browserMinViewport && width <= browserMaxViewportWidth && height >= browserMinViewport && height <= browserMaxViewportHeight
}

// SetViewport changes the CSS layout viewport for both agent operations and
// the live preview. Chromium keeps the same target; only its emulation metrics
// change, so no profile state or navigation history is lost.
func (r *chromiumRuntime) SetViewport(ctx context.Context, width, height int) error {
	if !validViewport(width, height) {
		return fmt.Errorf("browser viewport must be %d-%d px wide and %d-%d px high", browserMinViewport, browserMaxViewportWidth, browserMinViewport, browserMaxViewportHeight)
	}
	r.opMu.Lock()
	defer r.opMu.Unlock()
	if err := r.failure(); err != nil {
		return err
	}
	if err := r.conn.call(ctx, r.cdpSession, "Emulation.setDeviceMetricsOverride", map[string]any{
		"width": width, "height": height, "deviceScaleFactor": max(1, r.pixelRatio), "mobile": false,
	}, nil); err != nil {
		return fmt.Errorf("resize browser viewport: %w", err)
	}
	r.viewportMu.Lock()
	r.viewportWidth, r.viewportHeight = width, height
	r.viewportMu.Unlock()
	if r.screencastWanted() {
		// Headless Chromium does not reliably emit a screencast frame for a
		// metrics-only change. Restarting the stream makes Chromium publish a
		// fresh frame at the new viewport without navigating or mutating the page.
		r.restartScreencast()
	}
	return nil
}

func (r *chromiumRuntime) screencastParams() map[string]any {
	quality, width, height := screencastJPEGQuality, screencastMaxWidth, screencastMaxHeight
	if r.pixelRatio == 2 {
		quality, width, height = 94, width*2, height*2
	}
	return map[string]any{
		"format": "jpeg", "quality": quality, "maxWidth": width, "maxHeight": height, "everyNthFrame": 1,
	}
}

func (r *chromiumRuntime) screencastWanted() bool {
	r.frameMu.Lock()
	defer r.frameMu.Unlock()
	return r.screencast && len(r.listeners) > 0
}

// ensureScreencast is safe to call for every subscriber: Chromium reports
// "already active" for the common case, which also confirms the stream state.
func (r *chromiumRuntime) ensureScreencast() error {
	r.streamMu.Lock()
	defer r.streamMu.Unlock()
	if !r.screencastWanted() {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := r.conn.call(ctx, r.cdpSession, "Page.startScreencast", r.screencastParams(), nil)
	if err != nil && strings.Contains(err.Error(), "already active") {
		return nil
	}
	return err
}

// restartScreencast invalidates connected viewers if Chromium does not
// complete the restart. Their SSE streams then close, and reconnecting clients
// subscribe through ensureScreencast instead of remaining frozen indefinitely.
func (r *chromiumRuntime) restartScreencast() {
	r.streamMu.Lock()
	defer r.streamMu.Unlock()
	if !r.screencastWanted() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = r.conn.call(ctx, r.cdpSession, "Page.stopScreencast", nil, nil)
	if err := r.conn.call(ctx, r.cdpSession, "Page.startScreencast", r.screencastParams(), nil); err != nil {
		r.invalidateScreencast()
	}
}

func (r *chromiumRuntime) invalidateScreencast() {
	r.frameMu.Lock()
	for ch := range r.listeners {
		delete(r.listeners, ch)
		close(ch)
	}
	r.screencast = false
	r.frameMu.Unlock()
}

func (r *chromiumRuntime) stopScreencastIfUnused() {
	r.streamMu.Lock()
	defer r.streamMu.Unlock()
	if r.screencastWanted() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = r.conn.call(ctx, r.cdpSession, "Page.stopScreencast", nil, nil)
}

func (r *chromiumRuntime) SubscribeFrames(ctx context.Context) (<-chan Frame, error) {
	if err := r.failure(); err != nil {
		return nil, err
	}
	ch := make(chan Frame, 4)
	r.frameMu.Lock()
	r.listeners[ch] = struct{}{}
	r.screencast = true
	r.frameMu.Unlock()
	if err := r.ensureScreencast(); err != nil {
		r.unsubscribeFrames(ch)
		return nil, fmt.Errorf("start browser screencast: %w", err)
	}
	r.frameMu.Lock()
	_, subscribed := r.listeners[ch]
	r.frameMu.Unlock()
	if !subscribed {
		return nil, fmt.Errorf("browser screencast restarted during subscription")
	}
	go func() {
		select {
		case <-ctx.Done():
			r.unsubscribeFrames(ch)
		case <-r.done:
		}
	}()
	return ch, nil
}

func (r *chromiumRuntime) unsubscribeFrames(ch chan Frame) {
	r.frameMu.Lock()
	if _, ok := r.listeners[ch]; !ok {
		r.frameMu.Unlock()
		return
	}
	delete(r.listeners, ch)
	close(ch)
	unused := len(r.listeners) == 0
	if unused {
		r.screencast = false
	}
	r.frameMu.Unlock()
	if unused && r.conn != nil {
		r.stopScreencastIfUnused()
	}
}

func (r *chromiumRuntime) closeFrames() {
	r.frameMu.Lock()
	for ch := range r.listeners {
		delete(r.listeners, ch)
		close(ch)
	}
	r.screencast = false
	r.frameMu.Unlock()
}
