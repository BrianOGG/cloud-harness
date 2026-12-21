package transport

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

const remoteSettingsPath = "/v1/settings/remote"

// remoteService serializes explicit settings changes with automatic retries.
// Only the HTTPS port is persisted. Manual starts (including desktop starts)
// opt into reconnects for this process, never into unattended startup.
type remoteService struct {
	server  *Server
	primary http.Handler
	path    string
	wake    chan struct{}

	mu        sync.Mutex
	port      int
	persisted bool
	token     string // current legacy bearer, retained in memory during outages
	failures  int
}

func (s *Server) StartRemoteService(parent context.Context, srv *http.Server, dir, workspace, db string, stderr io.Writer) func() {
	if !s.LoopbackBind {
		return func() {}
	}
	if abs, err := filepath.Abs(db); err == nil {
		db = abs
	}
	key := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%t", workspace, db, s.DesktopAddr != "")))
	rs := &remoteService{
		server: s, primary: srv.Handler, wake: make(chan struct{}, 1),
		path: filepath.Join(dir, fmt.Sprintf("tailscale-%x.port", key[:16])),
	}
	if data, err := os.ReadFile(rs.path); err == nil {
		port, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 16)
		if s.token() == "" {
			_, _ = fmt.Fprintln(stderr, "本机服务未配置 HTTP 令牌，已跳过 Tailscale 自启动。")
		} else if err != nil || port == 0 {
			_, _ = fmt.Fprintln(stderr, "Tailscale 自启动端口无效，已跳过。")
		} else {
			rs.port, rs.persisted = int(port), true
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		_, _ = fmt.Fprintln(stderr, "无法读取 Tailscale 自启动设置。")
	}
	settings := s.guard(http.HandlerFunc(rs.settings))
	srv.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == remoteSettingsPath+"/service":
			settings.ServeHTTP(w, r)
		case r.URL.Path == remoteSettingsPath && r.Method == http.MethodPost:
			rs.manual(w, r)
		default:
			rs.primary.ServeHTTP(w, r)
		}
	})
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		timer := time.NewTimer(0)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-rs.wake:
			case <-timer.C:
			}
			timer.Reset(rs.reconcile(ctx))
		}
	}()
	return func() { cancel(); <-done }
}

func (rs *remoteService) save(port int) error {
	if port == 0 {
		err := os.Remove(rs.path)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	dir := filepath.Dir(rs.path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".tailscale-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, writeErr := fmt.Fprintln(f, port)
	if err := f.Close(); err != nil {
		return err
	}
	if writeErr != nil {
		return writeErr
	}
	return os.Rename(f.Name(), rs.path)
}

func (rs *remoteService) schedule(port int, persisted bool) {
	rs.port, rs.persisted, rs.failures = port, persisted, 0
	select {
	case rs.wake <- struct{}{}:
	default:
	}
}

func (rs *remoteService) settings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	s := rs.server
	if !s.directLocal(r) || r.Header.Get("Sec-Fetch-Site") == "cross-site" ||
		!checkBearerToken(r.Header.Get("Authorization"), s.token()) {
		writeErr(w, domain.E(domain.CodeAuthDenied, "请从本机管理远程服务。"))
		return
	}
	var input struct {
		Port int `json:"port"`
	}
	switch r.Method {
	case http.MethodGet:
	case http.MethodPut:
		if !requireJSONBody(r) {
			w.WriteHeader(http.StatusUnsupportedMediaType)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1024)
		if err := decode(r, &input); err != nil {
			writeErr(w, err)
			return
		}
		if input.Port < 1 || input.Port > 65535 {
			writeErr(w, domain.E(domain.CodeInvalidArgument, "端口范围为 1–65535。"))
			return
		}
	case http.MethodDelete:
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	status, persisted, err := rs.update(r.Method, input.Port)
	if err != nil {
		writeErr(w, err)
		return
	}
	if r.Method == http.MethodGet && !status.Enabled {
		status.Tailscale = detectTailscale(r.Context()).state
	}
	writeJSON(w, http.StatusOK, struct {
		remoteStatus
		Autostart bool `json:"autostart"`
	}{status, persisted})
}

func (rs *remoteService) update(method string, port int) (remoteStatus, bool, error) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	a := &rs.server.remote
	a.mu.Lock()
	defer a.mu.Unlock()
	if method != http.MethodGet {
		if a.active != nil && a.active.status.Mode != "tailscale" {
			return remoteStatus{}, false, domain.E(domain.CodeConflict, "请先从设置关闭反向代理。")
		}
		if err := rs.save(port); err != nil {
			if port == 0 {
				a.stopLocked()
				rs.token = ""
				rs.schedule(0, rs.persisted)
				a.failure = "本次连接已关闭，但无法删除自启动设置。"
			}
			return remoteStatus{}, false, domain.E(domain.CodeConflict, "无法保存 Tailscale 自启动设置。")
		}
		if port == 0 || port != rs.port {
			a.stopLocked()
			rs.token, a.failure = "", ""
		}
		rs.schedule(port, port != 0)
	}
	status := remoteStatus{Port: rs.port, Message: a.failure}
	if a.active != nil {
		status = a.active.status
	}
	return status, rs.persisted, nil
}

// Observe only successful settings requests handled by the primary mux. Never
// copy the response body (it can contain the pairing credential).
type remoteResponse struct {
	http.ResponseWriter
	code int
}

func (w *remoteResponse) WriteHeader(code int) {
	w.code = code
	if w.ResponseWriter != nil {
		w.ResponseWriter.WriteHeader(code)
	}
}

func (w *remoteResponse) Header() http.Header {
	if w.ResponseWriter == nil {
		return http.Header{}
	}
	return w.ResponseWriter.Header()
}

func (w *remoteResponse) Write(p []byte) (int, error) {
	if w.ResponseWriter == nil {
		return len(p), nil
	}
	return w.ResponseWriter.Write(p)
}

func (rs *remoteService) manual(w http.ResponseWriter, r *http.Request) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	var body bytes.Buffer
	if r.Body != nil {
		r.Body = io.NopCloser(io.TeeReader(r.Body, &body))
	}
	result := &remoteResponse{ResponseWriter: w}
	rs.primary.ServeHTTP(result, r)
	var input remoteConfig
	if result.code != http.StatusOK || json.Unmarshal(body.Bytes(), &input) != nil {
		return
	}
	a := &rs.server.remote
	a.mu.Lock()
	defer a.mu.Unlock()
	if input.Action == "start" || input.Action == "stop" {
		port := 0
		if input.Action == "start" && input.Mode == "tailscale" {
			port = input.Port
		}
		persisted := rs.persisted && port != 0 && port == rs.port
		if rs.persisted && !persisted && rs.save(0) != nil {
			a.failure = "无法删除自启动设置，请检查配置目录权限。"
			persisted = true
		}
		rs.schedule(port, persisted)
		rs.token = ""
	}
	if a.active != nil && a.active.status.Mode == "tailscale" {
		rs.token = a.active.token
	} else if input.Action == "rotate" {
		rs.token = ""
	}
}

func (rs *remoteService) reconcile(ctx context.Context) time.Duration {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if rs.port == 0 || ctx.Err() != nil {
		return time.Hour
	}
	a := &rs.server.remote
	a.mu.Lock()
	active := a.active
	closed := a.closed
	a.mu.Unlock()
	if closed {
		return time.Hour
	}
	if active != nil {
		if active.status.Mode != "tailscale" {
			return time.Hour
		}
		if healthyServe(ctx, active) {
			rs.failures = 0
			return 15 * time.Second
		}
		// A brief loss of connectivity should not evict active clients.
		if rs.failures == 0 {
			rs.failures++
			return 3 * time.Second
		}
		a.disconnected(active)
	}
	// Re-enter the original primary handler in-process so the new remote
	// session gets exactly the same restricted API mux as a manual start.
	body, _ := json.Marshal(remoteConfig{Action: "start", Mode: "tailscale", Port: rs.port})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "http://127.0.0.1"+remoteSettingsPath, bytes.NewReader(body))
	req.RemoteAddr = "127.0.0.1:0"
	req.Header.Set("Content-Type", "application/json")
	if token := rs.server.token(); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	result := &remoteResponse{}
	rs.primary.ServeHTTP(result, req)
	a.mu.Lock()
	defer a.mu.Unlock()
	if result.code == http.StatusOK && a.active != nil {
		if rs.token != "" {
			a.active.token = rs.token
		}
		rs.token = a.active.token
		rs.failures = 0
		return 15 * time.Second
	}
	a.failure = "Tailscale Serve 暂未就绪，将自动重试。请检查登录、HTTPS 证书、端口与 Serve 权限。"
	rs.failures++
	return time.Second << min(rs.failures, 6)
}

// Check the local daemon's effective mapping, including foreground services.
// No bearer is sent across the network, even after a DNS or tailnet change.
func healthyServe(parent context.Context, active *remoteSession) bool {
	ts := detectTailscale(parent)
	if ts.state != "ready" {
		return false
	}
	addr := "https://" + ts.host
	if active.status.Port != 443 {
		addr += ":" + strconv.Itoa(active.status.Port)
	}
	if addr != active.status.Address {
		return false
	}
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	data, err := ts.command(ctx, "serve", "status", "--json").Output()
	var routes serveRoutes
	if err != nil || json.Unmarshal(data, &routes) != nil {
		return false
	}
	host := net.JoinHostPort(ts.host, strconv.Itoa(active.status.Port))
	return routes.hasProxy(host, "http://"+active.server.Addr)
}

type serveRoutes struct {
	Web map[string]struct {
		Handlers map[string]struct{ Proxy string }
	}
	Foreground map[string]serveRoutes
}

func (routes serveRoutes) hasProxy(host, target string) bool {
	if strings.TrimSuffix(routes.Web[host].Handlers["/"].Proxy, "/") == target {
		return true
	}
	for _, child := range routes.Foreground {
		if child.hasProxy(host, target) {
			return true
		}
	}
	return false
}
