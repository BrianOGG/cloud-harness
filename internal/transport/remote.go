package transport

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

// A remote connection shares the primary workspace's handlers, never its
// desktop credential or the routes that administer remote access.
type remoteAccess struct {
	mu      sync.Mutex
	active  *remoteSession
	closed  bool
	failure string
}

type remoteConfig struct {
	Action  string `json:"action"`
	Mode    string `json:"mode"`
	Port    int    `json:"port"`
	Address string `json:"address"`
}

type remoteStatus struct {
	Enabled   bool   `json:"enabled"`
	Mode      string `json:"mode,omitempty"`
	Port      int    `json:"port,omitempty"`
	Address   string `json:"address,omitempty"`
	Tailscale string `json:"tailscale,omitempty"`
	Message   string `json:"message,omitempty"`
	Token     string `json:"token,omitempty"`
}

type remoteSession struct {
	status    remoteStatus
	server    *http.Server
	stopServe context.CancelFunc
	token     string
	access    context.Context
	revoke    context.CancelFunc
}

func (session *remoteSession) rotate() {
	if session.revoke != nil {
		session.revoke()
	}
	session.access, session.revoke = context.WithCancel(context.Background())
	var key [32]byte
	_, _ = rand.Read(key[:])
	session.token = hex.EncodeToString(key[:])
}

func (a *remoteAccess) stopLocked() {
	if session := a.active; session != nil {
		a.active = nil
		session.revoke()
		session.stopServe()
		_ = session.server.Close()
	}
}

func (s *Server) CloseRemote() {
	a := &s.remote
	a.mu.Lock()
	defer a.mu.Unlock()
	a.closed = true
	a.stopLocked()
}

func (s *Server) remoteSettings(w http.ResponseWriter, r *http.Request, api http.Handler) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" || (s.token() == "" && !s.directLocal(r)) {
		writeErr(w, domain.E(domain.CodeAuthDenied, "请在本机打开设置，或使用已设置 HTTP 令牌的管理服务。"))
		return
	}
	var input remoteConfig
	switch r.Method {
	case http.MethodGet:
		input.Action = "status"
	case http.MethodPost:
		if err := decode(r, &input); err != nil {
			writeErr(w, err)
			return
		}
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	status, err := s.configureRemote(r.Context(), api, input)
	if err != nil {
		writeErr(w, domain.E(domain.CodeInvalidArgument, err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) directLocal(r *http.Request) bool {
	for _, key := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-IP"} {
		if r.Header.Get(key) != "" {
			return false
		}
	}
	h := hostName(strings.ToLower(r.Host))
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	return s.LoopbackBind && err == nil && net.ParseIP(peer).IsLoopback() && (h == "localhost" || net.ParseIP(h).IsLoopback())
}

func (s *Server) configureRemote(ctx context.Context, api http.Handler, input remoteConfig) (remoteStatus, error) {
	a := &s.remote
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return remoteStatus{}, errors.New("工作区正在关闭。")
	}
	switch input.Action {
	case "status":
	case "start":
		if a.active != nil {
			return remoteStatus{}, errors.New("远程连接已开启，请刷新状态。")
		}
		return s.startRemote(ctx, api, input)
	case "stop":
		a.stopLocked()
		a.failure = ""
	case "rotate", "token":
		if a.active == nil {
			return remoteStatus{}, errors.New("远程连接已关闭，请刷新状态。")
		}
		if input.Action == "rotate" {
			a.active.rotate()
			return a.active.status, nil
		}
		result := a.active.status
		result.Token = a.active.token
		return result, nil
	default:
		return remoteStatus{}, errors.New("未知的远程连接操作。")
	}
	if a.active != nil {
		return a.active.status, nil
	}
	ts := detectTailscale(ctx)
	return remoteStatus{Tailscale: ts.state, Message: a.failure}, nil
}

func (s *Server) startRemote(ctx context.Context, api http.Handler, input remoteConfig) (remoteStatus, error) {
	if input.Port < 1 || input.Port > 65535 {
		return remoteStatus{}, errors.New("端口范围为 1–65535。")
	}
	status := remoteStatus{Enabled: true, Mode: input.Mode, Port: input.Port}
	var ts tailscaleInfo
	port := strconv.Itoa(input.Port)
	switch input.Mode {
	case "tailscale":
		ts = detectTailscale(ctx)
		if ts.state != "ready" {
			return remoteStatus{}, errors.New("请先在主机上启动并登录 Tailscale，再刷新。")
		}
		status.Address = "https://" + ts.host
		if input.Port != 443 {
			status.Address += ":" + port
		}
		status.Tailscale = ts.state
		port = "0" // Serve owns the HTTPS port. Its private upstream is ephemeral.
	case "proxy":
		u, err := url.Parse(strings.TrimSpace(input.Address))
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
			return remoteStatus{}, errors.New("请填写 HTTPS 根地址，例如 https://chat.example.com。")
		}
		if p := u.Port(); p != "" {
			if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
				return remoteStatus{}, errors.New("HTTPS 地址端口无效。")
			}
		}
		status.Address = "https://" + u.Host
	default:
		return remoteStatus{}, errors.New("请选择连接方式。")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:"+port)
	if err != nil {
		return remoteStatus{}, errors.New("无法监听本机端口，请换一个可用端口。")
	}
	life, stop := context.WithCancel(context.Background())
	session := &remoteSession{status: status, stopServe: stop}
	session.rotate()
	session.server = s.httpServer(listener.Addr().String(), s.remoteHandler(session, api))
	session.server.BaseContext = func(net.Listener) context.Context { return life }
	var exited <-chan struct{}
	if input.Mode == "tailscale" {
		exited, err = ts.serve(ctx, life, input.Port, status.Address, listener.Addr().String())
		if err != nil {
			stop()
			session.revoke()
			_ = listener.Close()
			return remoteStatus{}, err
		}
	}
	s.remote.active = session
	s.remote.failure = ""
	go func() {
		if err := session.server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			s.remote.disconnected(session)
		}
	}()
	if exited != nil {
		go func() {
			<-exited
			s.remote.disconnected(session)
		}()
	}
	return status, nil
}

type remoteRequestKey struct{}

func (s *Server) remoteHandler(session *remoteSession, api http.Handler) http.Handler {
	host := strings.TrimPrefix(session.status.Address, "https://")
	guard := Server{LoopbackBind: true, AllowedHosts: []string{host}}
	return guard.guard(withUI(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.remote.mu.Lock()
		active := s.remote.active == session
		legacy := len(r.Header.Values("Authorization")) == 1 && checkBearerToken(r.Header.Get("Authorization"), session.token)
		access := session.access
		s.remote.mu.Unlock()
		if active && !legacy && s.serveDevice(api, w, r) {
			return
		}
		if !active || !legacy {
			writeJSON(w, http.StatusUnauthorized, map[string]*domain.Error{"error": domain.E(domain.CodeAuthDenied, "远程令牌无效或已重置。")})
			return
		}
		// Rotation cancels legacy requests only. The listener's BaseContext
		// also cancels paired requests when remote access is stopped.
		request, cancel := context.WithCancel(r.Context())
		defer cancel()
		detach := context.AfterFunc(access, cancel)
		defer detach()
		s.serveAPI(api, w, withDevice(r.WithContext(request), deviceInfo{Scope: "client"}))
	})))
}

func (a *remoteAccess) disconnected(session *remoteSession) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.active == session {
		a.stopLocked()
		a.failure = "远程服务已中断，请检查网络与端口后重新开启。"
	}
}
