package transport

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"html"
	"io"
	"mime"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/pathutil"
)

// ListeningPort describes a local loopback/wildcard TCP service currently
// accepting connections on the Cloud Harness host.
type ListeningPort struct {
	Port    int    `json:"port"`
	Process string `json:"process,omitempty"`
	Address string `json:"address"`
}

// PreviewStatus is returned by GET /v1/preview/ports and PUT /v1/preview/target.
type PreviewStatus struct {
	Enabled        bool            `json:"enabled"`
	PublicURL      string          `json:"public_url,omitempty"`
	PreviewURL     string          `json:"preview_url,omitempty"`
	ActivePort     int             `json:"active_port"`
	ActivePath     string          `json:"active_path,omitempty"`
	ListeningPorts []ListeningPort `json:"listening_ports"`
}

// PreviewProxy forwards an isolated HTTP/WebSocket listener directly to one
// user-selected loopback port on the host (127.0.0.1:<port>). Running on a
// distinct origin keeps previewed app JS/cookies isolated from the Cloud
// Harness UI origin while preserving root-relative paths and HMR WebSockets.
type PreviewProxy struct {
	mu               sync.RWMutex
	activePort       int
	activeHost       string
	activePath       string
	publicURL        string
	listenPort       int
	excludedPorts    map[int]bool
	workspaceMounts  map[string]string
	dirToMountToken  map[string]string
	discoverPorts    func(excluded map[int]bool, workspaceRoot string) []ListeningPort
	dialCheck        func(ctx context.Context, port int) (string, error)
	reverseTransport http.RoundTripper

	// Status is polled every few seconds per open browser panel while port
	// discovery scans /proc or spawns lsof, so results are reused briefly.
	portCacheMu   sync.Mutex
	portCacheRoot string
	portCacheAt   time.Time
	portCache     []ListeningPort
}

const previewPortCacheTTL = 2 * time.Second

func (p *PreviewProxy) listeningPorts(discover func(map[int]bool, string) []ListeningPort, excluded map[int]bool, root string) []ListeningPort {
	p.portCacheMu.Lock()
	defer p.portCacheMu.Unlock()
	if p.portCache == nil || p.portCacheRoot != root || time.Since(p.portCacheAt) >= previewPortCacheTTL {
		p.portCache = append([]ListeningPort{}, discover(excluded, root)...)
		p.portCacheRoot, p.portCacheAt = root, time.Now()
	}
	return append([]ListeningPort{}, p.portCache...)
}

// PreviewProxyOptions configures PreviewProxy.
type PreviewProxyOptions struct {
	ListenAddr    string
	PublicURL     string
	ExcludedPorts []int
}

// NewPreviewProxy creates a loopback-only local dev-server preview gateway.
func NewPreviewProxy(opts PreviewProxyOptions) *PreviewProxy {
	excluded := map[int]bool{22: true}
	for _, p := range opts.ExcludedPorts {
		if p > 0 {
			excluded[p] = true
		}
	}
	listenPort := portFromAddr(opts.ListenAddr)
	if listenPort > 0 {
		excluded[listenPort] = true
	}
	return &PreviewProxy{
		publicURL:       strings.TrimRight(strings.TrimSpace(opts.PublicURL), "/"),
		listenPort:      listenPort,
		excludedPorts:   excluded,
		workspaceMounts: map[string]string{},
		dirToMountToken: map[string]string{},
		discoverPorts:   discoverLocalListeningPorts,
		dialCheck:       defaultLoopbackDialCheck,
		reverseTransport: &http.Transport{
			Proxy:                 nil, // Never route loopback preview through an external HTTP proxy.
			DialContext:           (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			MaxIdleConns:          32,
			IdleConnTimeout:       60 * time.Second,
			ResponseHeaderTimeout: 30 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
		},
	}
}

func portFromAddr(addr string) int {
	_, portStr, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return 0
	}
	p, err := strconv.Atoi(portStr)
	if err != nil || p <= 0 || p > 65535 {
		return 0
	}
	return p
}

func defaultLoopbackDialCheck(ctx context.Context, port int) (string, error) {
	dialer := &net.Dialer{Timeout: 1200 * time.Millisecond}
	var lastErr error
	for _, host := range []string{"127.0.0.1", "::1"} {
		conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
		if err == nil {
			_ = conn.Close()
			return host, nil
		}
		lastErr = err
	}
	return "", lastErr
}

// SetListenAddr records the actual bound address when listening on :0.
func (p *PreviewProxy) SetListenAddr(addr string) {
	if p == nil {
		return
	}
	port := portFromAddr(addr)
	if port <= 0 {
		return
	}
	p.mu.Lock()
	p.listenPort = port
	p.excludedPorts[port] = true
	p.mu.Unlock()
	p.portCacheMu.Lock()
	p.portCache = nil
	p.portCacheMu.Unlock()
}

// Status builds a snapshot of the preview gateway state and currently listening
// workspace dev-server ports. reqHost is used to derive a local fallback public
// URL when PublicURL was not explicitly configured. When workspaceRoot is
// non-empty, auto-discovered ports are scoped strictly to processes running
// inside workspaceRoot.
func (p *PreviewProxy) Status(reqHost, reqScheme, workspaceRoot string) PreviewStatus {
	if p == nil {
		return PreviewStatus{Enabled: false, ListeningPorts: []ListeningPort{}}
	}
	p.mu.RLock()
	port := p.activePort
	path := p.activePath
	pub := p.effectivePublicURL(reqHost, reqScheme)
	excluded := make(map[int]bool, len(p.excludedPorts))
	for k, v := range p.excludedPorts {
		excluded[k] = v
	}
	discover := p.discoverPorts
	p.mu.RUnlock()

	ports := []ListeningPort{}
	if discover != nil {
		ports = p.listeningPorts(discover, excluded, canonicalWorkspacePath(workspaceRoot))
	}
	if path == "" {
		path = "/"
	}
	previewURL := ""
	if pub != "" && port > 0 {
		previewURL = pub + path
	}
	return PreviewStatus{
		Enabled:        true,
		PublicURL:      pub,
		PreviewURL:     previewURL,
		ActivePort:     port,
		ActivePath:     path,
		ListeningPorts: ports,
	}
}

func (p *PreviewProxy) effectivePublicURL(reqHost, reqScheme string) string {
	if p.publicURL != "" {
		return p.publicURL
	}
	if p.listenPort <= 0 {
		return ""
	}
	host := "127.0.0.1"
	if h, _, err := net.SplitHostPort(strings.TrimSpace(reqHost)); err == nil && h != "" {
		host = h
	} else if trimmed := strings.TrimSpace(reqHost); trimmed != "" && !strings.Contains(trimmed, "/") {
		host = trimmed
	}
	scheme := "http"
	if strings.EqualFold(reqScheme, "https") {
		scheme = "https"
	}
	return fmt.Sprintf("%s://%s", scheme, net.JoinHostPort(host, strconv.Itoa(p.listenPort)))
}

// SetTarget updates the active loopback port forwarded by the gateway.
// Passing port == 0 clears the active target.
func (p *PreviewProxy) SetTarget(ctx context.Context, port int, rawPath string) error {
	if p == nil {
		return domain.E("unavailable", "preview proxy is not enabled")
	}
	if port == 0 {
		p.mu.Lock()
		p.activePort = 0
		p.activeHost = ""
		p.activePath = "/"
		p.mu.Unlock()
		return nil
	}
	if port < 1 || port > 65535 {
		return domain.E(domain.CodeInvalidArgument, "端口必须在 1 到 65535 之间")
	}
	p.mu.RLock()
	excluded := p.excludedPorts[port]
	check := p.dialCheck
	p.mu.RUnlock()
	if excluded {
		return domain.E(domain.CodeInvalidArgument, fmt.Sprintf("端口 %d 属于系统或 Cloud Harness 服务端口，不能用于页面预览", port))
	}
	normPath, err := normalizePreviewPath(rawPath)
	if err != nil {
		return domain.E(domain.CodeInvalidArgument, err.Error())
	}
	activeHost := "127.0.0.1"
	if check != nil {
		host, err := check(ctx, port)
		if err != nil {
			return domain.E(domain.CodeConflict, fmt.Sprintf("主机 127.0.0.1:%d 当前没有服务在监听，请先启动开发服务器", port))
		}
		if host != "" {
			activeHost = host
		}
	}
	p.mu.Lock()
	p.activePort = port
	p.activeHost = activeHost
	p.activePath = normPath
	p.mu.Unlock()
	return nil
}

func normalizePreviewPath(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "/", nil
	}
	if strings.ContainsAny(trimmed, "\r\n") {
		return "", fmt.Errorf("预览路径包含非法字符")
	}
	if strings.Contains(trimmed, "://") || strings.HasPrefix(trimmed, "//") {
		return "", fmt.Errorf("预览路径只能是相对路径，不能包含协议或域名")
	}
	if !strings.HasPrefix(trimmed, "/") {
		trimmed = "/" + trimmed
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme != "" || u.Host != "" {
		return "", fmt.Errorf("预览路径格式无效")
	}
	return trimmed, nil
}

const workspaceMountPrefix = "/__ch_workspace/"

// WorkspaceFileURL mounts a canonical workspace root under a random unguessable
// token on the isolated preview origin and returns the full preview URL for
// relPath. Relative CSS/JS/image/fetch references inside HTML files resolve
// naturally on the isolated origin without touching the Cloud Harness UI origin.
func (p *PreviewProxy) WorkspaceFileURL(rootDir, relPath, reqHost, reqScheme string) string {
	if p == nil || strings.TrimSpace(rootDir) == "" {
		return ""
	}
	canonical := canonicalWorkspacePath(rootDir)
	p.mu.Lock()
	pub := p.effectivePublicURL(reqHost, reqScheme)
	if pub == "" {
		p.mu.Unlock()
		return ""
	}
	if p.workspaceMounts == nil {
		p.workspaceMounts = map[string]string{}
		p.dirToMountToken = map[string]string{}
	}
	token := p.dirToMountToken[canonical]
	if token == "" {
		var raw [16]byte
		_, _ = rand.Read(raw[:])
		token = hex.EncodeToString(raw[:])
		p.dirToMountToken[canonical] = token
		p.workspaceMounts[token] = canonical
	}
	p.mu.Unlock()
	clean := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(relPath)), "/")
	if clean == "" {
		return pub + workspaceMountPrefix + token + "/"
	}
	parts := strings.Split(clean, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return pub + workspaceMountPrefix + token + "/" + strings.Join(parts, "/")
}

func (p *PreviewProxy) serveWorkspaceMount(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, workspaceMountPrefix)
	token, relPath, ok := strings.Cut(rest, "/")
	if !ok || token == "" {
		http.NotFound(w, r)
		return
	}
	p.mu.RLock()
	rootDir := p.workspaceMounts[token]
	p.mu.RUnlock()
	if rootDir == "" {
		http.NotFound(w, r)
		return
	}
	if strings.ContainsRune(relPath, 0) {
		http.NotFound(w, r)
		return
	}
	cleaned := filepath.Clean(filepath.FromSlash(relPath))
	if cleaned == "." || cleaned == string(filepath.Separator) || strings.HasPrefix(cleaned, "..") {
		http.NotFound(w, r)
		return
	}
	candidate := filepath.Join(rootDir, cleaned)
	resolved, err := pathutil.EvalPath(candidate)
	if err != nil || !pathutil.Inside(rootDir, resolved) {
		http.NotFound(w, r)
		return
	}
	info, err := os.Stat(resolved)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if info.IsDir() {
		indexCandidate := filepath.Join(resolved, "index.html")
		indexResolved, ierr := pathutil.EvalPath(indexCandidate)
		if ierr != nil || !pathutil.Inside(rootDir, indexResolved) {
			http.NotFound(w, r)
			return
		}
		indexInfo, serr := os.Stat(indexResolved)
		if serr != nil || indexInfo.IsDir() {
			http.NotFound(w, r)
			return
		}
		resolved, info = indexResolved, indexInfo
	}
	f, err := os.Open(resolved)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer func() { _ = f.Close() }()
	if ct := workspaceContentType(resolved); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

func workspaceContentType(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".html", ".htm":
		return "text/html; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".js", ".mjs", ".cjs":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".json", ".map":
		return "application/json; charset=utf-8"
	case ".md", ".mdx", ".txt", ".log", ".yaml", ".yml", ".toml", ".env", ".csv", ".ts", ".tsx", ".jsx", ".go", ".py", ".rs", ".java", ".c", ".h", ".cpp", ".sh":
		return "text/plain; charset=utf-8"
	case ".wasm":
		return "application/wasm"
	case ".webp":
		return "image/webp"
	case ".avif":
		return "image/avif"
	case ".ico":
		return "image/x-icon"
	}
	return mime.TypeByExtension(filepath.Ext(path))
}

// Handler returns the HTTP/WebSocket reverse proxy handler for the isolated
// preview port listener.
func (p *PreviewProxy) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, workspaceMountPrefix) {
			p.serveWorkspaceMount(w, r)
			return
		}
		p.mu.RLock()
		port := p.activePort
		host := p.activeHost
		rt := p.reverseTransport
		p.mu.RUnlock()

		if port <= 0 {
			writePreviewPlaceholder(w, http.StatusOK, "尚未选择预览端口", "请在 Cloud Harness 右侧预览栏中选择或输入本地开发服务器端口（如 8000、5173、3000）。")
			return
		}
		if host == "" {
			host = "127.0.0.1"
		}
		target := &url.URL{
			Scheme: "http",
			Host:   net.JoinHostPort(host, strconv.Itoa(port)),
		}
		proxy := &httputil.ReverseProxy{
			Transport: rt,
			Rewrite: func(pr *httputil.ProxyRequest) {
				pr.SetURL(target)
				// Preserve the target loopback Host so Vite/Next/Webpack host checks pass.
				pr.Out.Host = target.Host
				// Prevent conditional 304 reuse across port switches on the shared preview origin.
				pr.Out.Header.Del("If-None-Match")
				pr.Out.Header.Del("If-Modified-Since")
				// Rewrite Origin header when present so local dev-server WebSocket/CORS checks accept the isolated preview origin.
				if pr.In.Header.Get("Origin") != "" {
					pr.Out.Header.Set("Origin", target.String())
				}
			},
			ModifyResponse: func(resp *http.Response) error {
				// Disable browser HTTP caching across dynamic port targets on the shared preview origin.
				resp.Header.Set("Cache-Control", "no-store, no-cache, must-revalidate")
				resp.Header.Set("Pragma", "no-cache")
				resp.Header.Del("ETag")
				resp.Header.Del("Last-Modified")
				// Allow framing inside Cloud Harness's preview sidebar across origins.
				resp.Header.Del("X-Frame-Options")
				if csp := resp.Header.Get("Content-Security-Policy"); csp != "" {
					if cleaned := stripFrameAncestorsCSP(csp); cleaned != "" {
						resp.Header.Set("Content-Security-Policy", cleaned)
					} else {
						resp.Header.Del("Content-Security-Policy")
					}
				}
				if loc := resp.Header.Get("Location"); loc != "" {
					if rewritten := rewriteLoopbackRedirect(loc, port); rewritten != "" {
						resp.Header.Set("Location", rewritten)
					}
				}
				return nil
			},
			ErrorHandler: func(rw http.ResponseWriter, _ *http.Request, err error) {
				writePreviewPlaceholder(rw, http.StatusBadGateway,
					fmt.Sprintf("无法连接到 %s", target.Host),
					"本地服务可能尚未启动或已退出（"+err.Error()+"）。请确认服务运行后点击刷新。")
			},
		}
		proxy.ServeHTTP(w, r)
	})
}

func rewriteLoopbackRedirect(location string, port int) string {
	u, err := url.Parse(location)
	if err != nil || u.Scheme != "http" || u.Host == "" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return ""
	}
	locPort := u.Port()
	if locPort == "" {
		locPort = "80"
	}
	if locPort != strconv.Itoa(port) {
		return ""
	}
	uri := u.RequestURI()
	if uri == "" {
		uri = "/"
	}
	if u.Fragment != "" {
		uri += "#" + u.Fragment
	}
	return uri
}

func stripFrameAncestorsCSP(csp string) string {
	parts := strings.Split(csp, ";")
	kept := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		lower := strings.ToLower(trimmed)
		if lower == "frame-ancestors" || strings.HasPrefix(lower, "frame-ancestors ") {
			continue
		}
		kept = append(kept, trimmed)
	}
	return strings.Join(kept, "; ")
}

func writePreviewPlaceholder(w http.ResponseWriter, status int, title, detail string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>%s</title>
<style>
  :root { color-scheme: light dark; }
  body { margin: 0; min-height: 100vh; display: grid; place-items: center; padding: 24px;
    font-family: -apple-system, BlinkMacSystemFont, "PingFang SC", sans-serif;
    background: #f6f6f8; color: #111114; }
  @media (prefers-color-scheme: dark) { body { background: #131316; color: #f4f4f6; } .card { background: #1a1a1f; border-color: rgba(255,255,255,.1); } p { color: #a4a4ae; } }
  .card { max-width: 420px; padding: 20px 22px; border-radius: 14px; background: #fff; border: 1px solid rgba(17,17,20,.08); }
  h1 { margin: 0 0 8px; font-size: 15px; font-weight: 600; }
  p { margin: 0; font-size: 13px; line-height: 1.6; color: #52525b; }
</style></head>
<body><div class="card"><h1>%s</h1><p>%s</p></div></body></html>`,
		html.EscapeString(title), html.EscapeString(title), html.EscapeString(detail))
}

// NewHTTPServer builds the isolated preview HTTP server with long streaming
// timeouts suitable for WebSocket HMR and SSE dev endpoints.
func (p *PreviewProxy) NewHTTPServer(addr string) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           p.Handler(),
		ReadHeaderTimeout: DefaultReadHeaderTimeout,
		IdleTimeout:       120 * time.Second,
	}
}

// Server route handlers mounted on the authenticated Cloud Harness API server.

func (s *Server) previewWorkspaceRoot(r *http.Request, sessionID string) string {
	root, err := s.resolveWorkspaceRoot(r.Context(), sessionID)
	if err != nil {
		return s.defaultWorkspace()
	}
	return root
}

func (s *Server) previewPorts(w http.ResponseWriter, r *http.Request) {
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	wsRoot := s.previewWorkspaceRoot(r, r.URL.Query().Get("session_id"))
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, s.Preview.Status(r.Host, scheme, wsRoot))
}

func (s *Server) previewSetTarget(w http.ResponseWriter, r *http.Request) {
	if s.Preview == nil {
		writeErr(w, domain.E("unavailable", "预览端口转发未启用"))
		return
	}
	var body struct {
		SessionID string `json:"session_id"`
		Port      int    `json:"port"`
		Path      string `json:"path"`
	}
	if err := decode(r, &body); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.Preview.SetTarget(r.Context(), body.Port, body.Path); err != nil {
		writeErr(w, err)
		return
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	sessionID := body.SessionID
	if sessionID == "" {
		sessionID = r.URL.Query().Get("session_id")
	}
	wsRoot := s.previewWorkspaceRoot(r, sessionID)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, s.Preview.Status(r.Host, scheme, wsRoot))
}

type procSocketInfo struct {
	Name string
	Cwd  string
}

const (
	previewLsofPath         = "/usr/sbin/lsof"
	previewLsofTimeout      = 2 * time.Second
	previewLsofMaxOutput    = 1 << 20
	previewLsofCWDBatchSize = 64
)

type previewLsofRunner func(ctx context.Context, args ...string) ([]byte, error)

type previewBoundedBuffer struct {
	data     []byte
	limit    int
	exceeded bool
}

func (b *previewBoundedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if b.exceeded {
		return n, nil
	}
	remaining := b.limit - len(b.data)
	if remaining < 0 {
		remaining = 0
	}
	if len(p) > remaining {
		b.data = append(b.data, p[:remaining]...)
		b.exceeded = true
		return n, nil
	}
	b.data = append(b.data, p...)
	return n, nil
}

type lsofListener struct {
	pid     int
	process string
	port    int
	address string
}

// discoverLocalListeningPorts scans Linux /proc/net/tcp{,6} for local TCP
// listeners (state 0A = TCP_LISTEN) on loopback or wildcard addresses. macOS
// uses lsof because it does not expose Linux's /proc socket tables. When
// workspaceRoot is non-empty, only processes whose current working directory
// lies inside workspaceRoot are returned so unrelated host daemons never
// clutter the preview port list.
func discoverLocalListeningPorts(excluded map[int]bool, workspaceRoot string) []ListeningPort {
	switch runtime.GOOS {
	case "linux":
	case "darwin":
		return discoverDarwinListeningPorts(excluded, workspaceRoot, runPreviewLsof)
	default:
		return nil
	}
	inodeToProc := mapSocketInodesToProcess()
	found := map[int]ListeningPort{}
	for _, spec := range []struct {
		file string
		ipv6 bool
	}{
		{"/proc/net/tcp", false},
		{"/proc/net/tcp6", true},
	} {
		parseProcNetTCP(spec.file, spec.ipv6, excluded, workspaceRoot, inodeToProc, found)
	}
	out := make([]ListeningPort, 0, len(found))
	for _, item := range found {
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Port < out[j].Port })
	return out
}

func discoverDarwinListeningPorts(excluded map[int]bool, workspaceRoot string, run previewLsofRunner) []ListeningPort {
	if run == nil {
		return []ListeningPort{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), previewLsofTimeout)
	defer cancel()

	output, err := run(ctx, "-nP", "-iTCP", "-sTCP:LISTEN", "-Fpcn")
	if err != nil {
		return []ListeningPort{}
	}
	listeners := parseLsofListeners(output, excluded)
	if workspaceRoot != "" {
		listeners = filterLsofListenersByWorkspace(ctx, listeners, canonicalWorkspacePath(workspaceRoot), run)
	}
	return collectLsofListeningPorts(listeners)
}

// runPreviewLsof invokes lsof directly (never through a shell), discards
// diagnostics, caps captured stdout, and relies on the caller's context plus a
// short wait delay so a stuck command cannot hold up preview status requests.
func runPreviewLsof(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, previewLsofPath, args...)
	output := &previewBoundedBuffer{limit: previewLsofMaxOutput}
	cmd.Stdout = output
	cmd.Stderr = io.Discard
	cmd.WaitDelay = 250 * time.Millisecond
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	if output.exceeded {
		return nil, fmt.Errorf("lsof output exceeded %d bytes", previewLsofMaxOutput)
	}
	return output.data, nil
}

func parseLsofListeners(output []byte, excluded map[int]bool) []lsofListener {
	listeners := []lsofListener{}
	seen := map[string]bool{}
	pid := 0
	process := ""
	scanner := bufio.NewScanner(bytes.NewReader(output))
	scanner.Buffer(make([]byte, 4096), previewLsofMaxOutput)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		switch line[0] {
		case 'p':
			process = ""
			pid = 0
			if parsed, err := strconv.Atoi(strings.TrimSpace(line[1:])); err == nil && parsed > 0 {
				pid = parsed
			}
		case 'c':
			process = strings.TrimSpace(line[1:])
		case 'n':
			address, port, ok := parseLsofListenerAddress(line[1:])
			if !ok || port < 1024 || port >= 32768 || excluded[port] {
				continue
			}
			key := strconv.Itoa(pid) + "\x00" + address
			if seen[key] {
				continue
			}
			seen[key] = true
			listeners = append(listeners, lsofListener{
				pid:     pid,
				process: process,
				port:    port,
				address: address,
			})
		}
	}
	if err := scanner.Err(); err != nil {
		return []lsofListener{}
	}
	return listeners
}

func parseLsofListenerAddress(name string) (string, int, bool) {
	host, portText, err := net.SplitHostPort(strings.TrimSpace(name))
	if err != nil {
		return "", 0, false
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return "", 0, false
	}
	switch strings.ToLower(host) {
	case "*", "0.0.0.0":
		host = "0.0.0.0"
	case "::", "[::]":
		host = "::"
	case "::1", "[::1]":
		host = "::1"
	case "127.0.0.1":
	case "::ffff:127.0.0.1", "::ffff:7f00:1":
		host = "127.0.0.1"
	default:
		return "", 0, false
	}
	return net.JoinHostPort(host, strconv.Itoa(port)), port, true
}

func filterLsofListenersByWorkspace(ctx context.Context, listeners []lsofListener, workspaceRoot string, run previewLsofRunner) []lsofListener {
	pidSet := map[int]bool{}
	for _, listener := range listeners {
		if listener.pid > 0 {
			pidSet[listener.pid] = true
		}
	}
	if len(pidSet) == 0 {
		return []lsofListener{}
	}
	pids := make([]int, 0, len(pidSet))
	for pid := range pidSet {
		pids = append(pids, pid)
	}
	sort.Ints(pids)
	pidStrings := make([]string, len(pids))
	for i, pid := range pids {
		pidStrings[i] = strconv.Itoa(pid)
	}

	cwdByPID := map[int]string{}
	for start := 0; start < len(pidStrings); start += previewLsofCWDBatchSize {
		if ctx.Err() != nil {
			return []lsofListener{}
		}
		end := start + previewLsofCWDBatchSize
		if end > len(pidStrings) {
			end = len(pidStrings)
		}
		output, err := run(ctx, "-a", "-p", strings.Join(pidStrings[start:end], ","), "-d", "cwd", "-Fpn")
		if err != nil {
			return []lsofListener{}
		}
		for pid, cwd := range parseLsofProcessCWDs(output) {
			cwdByPID[pid] = cwd
		}
	}

	filtered := make([]lsofListener, 0, len(listeners))
	for _, listener := range listeners {
		if listener.pid <= 0 {
			continue
		}
		cwd, ok := cwdByPID[listener.pid]
		if ok && cwd != "" && pathutil.Inside(workspaceRoot, cwd) {
			filtered = append(filtered, listener)
		}
	}
	return filtered
}

func parseLsofProcessCWDs(output []byte) map[int]string {
	cwds := map[int]string{}
	pid := 0
	cwd := ""
	inCWD := false
	commit := func() {
		if pid > 0 && cwd != "" {
			cwds[pid] = cwd
		}
		pid = 0
		cwd = ""
		inCWD = false
	}
	scanner := bufio.NewScanner(bytes.NewReader(output))
	scanner.Buffer(make([]byte, 4096), previewLsofMaxOutput)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		switch line[0] {
		case 'p':
			commit()
			if parsed, err := strconv.Atoi(strings.TrimSpace(line[1:])); err == nil && parsed > 0 {
				pid = parsed
			}
		case 'f':
			inCWD = line == "fcwd"
		case 'n':
			if pid > 0 && (inCWD || cwd == "") {
				cwd = canonicalWorkspacePath(strings.TrimSpace(line[1:]))
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return map[int]string{}
	}
	commit()
	return cwds
}

func collectLsofListeningPorts(listeners []lsofListener) []ListeningPort {
	byPort := map[int]ListeningPort{}
	for _, listener := range listeners {
		existing, exists := byPort[listener.port]
		if !exists || (existing.Process == "" && listener.process != "") {
			byPort[listener.port] = ListeningPort{
				Port:    listener.port,
				Process: listener.process,
				Address: listener.address,
			}
		}
	}
	out := make([]ListeningPort, 0, len(byPort))
	for _, item := range byPort {
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Port < out[j].Port })
	return out
}

func parseProcNetTCP(path string, ipv6 bool, excluded map[int]bool, workspaceRoot string, inodeToProc map[string]procSocketInfo, out map[int]ListeningPort) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	scanner := bufio.NewScanner(f)
	first := true
	for scanner.Scan() {
		if first {
			first = false
			continue
		}
		fields := strings.Fields(scanner.Text())
		if len(fields) < 10 || fields[3] != "0A" { // 0A == TCP_LISTEN
			continue
		}
		hostHex, portHex, ok := strings.Cut(fields[1], ":")
		if !ok {
			continue
		}
		port64, err := strconv.ParseInt(portHex, 16, 32)
		if err != nil {
			continue
		}
		port := int(port64)
		// Skip privileged ports, Linux ephemeral ports (>=32768), and excluded system/harness ports.
		// Users can still manually target any valid port (1..65535) via PUT /v1/preview/target.
		if port < 1024 || port >= 32768 || excluded[port] {
			continue
		}
		addr, ok := parseLocalBindHex(hostHex, ipv6)
		if !ok {
			continue
		}
		procInfo, hasProc := inodeToProc[fields[9]]
		if workspaceRoot != "" {
			if !hasProc || procInfo.Cwd == "" || !pathutil.Inside(workspaceRoot, procInfo.Cwd) {
				continue
			}
		}
		if existing, exists := out[port]; !exists || (existing.Process == "" && procInfo.Name != "") {
			out[port] = ListeningPort{
				Port:    port,
				Process: procInfo.Name,
				Address: fmt.Sprintf("%s:%d", addr, port),
			}
		}
	}
}

func parseLocalBindHex(hostHex string, ipv6 bool) (string, bool) {
	if !ipv6 {
		switch strings.ToUpper(hostHex) {
		case "00000000":
			return "0.0.0.0", true
		case "0100007F":
			return "127.0.0.1", true
		default:
			return "", false
		}
	}
	switch strings.ToUpper(hostHex) {
	case "00000000000000000000000000000000":
		return "[::]", true
	case "00000000000000000000000001000000":
		return "[::1]", true
	case "0000000000000000FFFF00000100007F":
		return "127.0.0.1", true
	default:
		return "", false
	}
}

func mapSocketInodesToProcess() map[string]procSocketInfo {
	out := map[string]procSocketInfo{}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return out
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid := entry.Name()
		if _, err := strconv.Atoi(pid); err != nil {
			continue
		}
		fdDir := filepath.Join("/proc", pid, "fd")
		fds, err := os.ReadDir(fdDir)
		if err != nil {
			continue
		}
		var (
			loaded bool
			info   procSocketInfo
		)
		for _, fd := range fds {
			target, err := os.Readlink(filepath.Join(fdDir, fd.Name()))
			if err != nil {
				continue
			}
			if strings.HasPrefix(target, "socket:[") && strings.HasSuffix(target, "]") {
				inode := target[len("socket:[") : len(target)-1]
				if !loaded {
					loaded = true
					if raw, err := os.ReadFile(filepath.Join("/proc", pid, "comm")); err == nil {
						info.Name = strings.TrimSpace(string(raw))
					}
					if cwd, err := os.Readlink(filepath.Join("/proc", pid, "cwd")); err == nil {
						info.Cwd = canonicalWorkspacePath(cwd)
					}
				}
				if info.Name != "" || info.Cwd != "" {
					out[inode] = info
				}
			}
		}
	}
	return out
}
