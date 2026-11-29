package tools

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/config"
	"github.com/BrianOGG/cloud-harness/internal/domain"
)

// DefaultMCPStartTimeout bounds one server's start, initialize, and tools/list.
const DefaultMCPStartTimeout = 30 * time.Second

const (
	// MCPStateRunning means discovery succeeded and the transport is connected.
	MCPStateRunning = "running"
	// MCPStateFailed means the server did not start, failed discovery, or exited later.
	MCPStateFailed = "failed"
)

var (
	mcpServerNameRE = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	mcpToolNameRE   = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
)

// MCPServerStatus is the observed state of one configured MCP server.
type MCPServerStatus struct {
	Name      string   `json:"name"`
	Transport string   `json:"transport"`
	Auth      string   `json:"auth"`
	Readonly  bool     `json:"readonly"`
	State     string   `json:"state"`
	Resources bool     `json:"resources,omitempty"`
	Prompts   bool     `json:"prompts,omitempty"`
	Tools     []string `json:"tools,omitempty"`
	Warnings  []string `json:"warnings,omitempty"`
	Error     string   `json:"error,omitempty"`
}

var ErrMCPAuthorization = errors.New("MCP authorization required; authorize in Settings")

// RemoteMCPServer binds one trusted config to its transport and optional OAuth client.
type RemoteMCPServer struct {
	Open  func() MCPConnection
	OAuth MCPAuthorization
}
type MCPAuthorization interface {
	Begin(ctx context.Context, redirectURI string) (location, state string, err error)
	Finish(ctx context.Context, state, code, issuer, host string) (matched bool, err error)
	Forget()
}

type MCPConnection interface {
	ContextRPC() (MCPCapabilities, ContextRPC)
	Discover(context.Context) ([]Spec, error)
	Alive() bool
	Err() error
	Close() error
}

type mcpRegistry struct {
	mu    sync.RWMutex
	specs map[string]registeredMCPTool
}

// A registration belongs to exactly one discovery generation. Stdio can
// restart on dispatch; remote tools need the session that discovered them.
type registeredMCPTool struct {
	Spec
	remote *remoteInventory
}
type remoteInventory struct{ connection MCPConnection }

func (r *remoteInventory) available() bool {
	return r == nil || r.connection.Alive()
}

type mcpServer struct {
	mu              sync.Mutex
	launch          atomic.Pointer[oauthLaunch]
	cfg             config.MCPServerConfig
	remote          RemoteMCPServer
	adapter         MCPConnection
	status          MCPServerStatus
	invalid, closed bool
}

// MCPSet owns connections and their broker registrations for the process.
type MCPSet struct {
	mu      sync.RWMutex // protects membership and shutdown
	closed  bool
	remote  func(config.MCPServerConfig) RemoteMCPServer
	broker  *Broker
	timeout time.Duration
	servers []*mcpServer
}

func StartMCPServers(ctx context.Context, broker *Broker, cfgs []StdioMCPConfig, timeout time.Duration) *MCPSet {
	return StartMCPConnections(ctx, broker, cfgs, timeout, nil)
}

// StartMCPConnections starts independent connections in parallel. Only their
// descriptors and broker-owned executors enter the tools package.
func StartMCPConnections(ctx context.Context, broker *Broker, cfgs []config.MCPServerConfig, timeout time.Duration, remote func(config.MCPServerConfig) RemoteMCPServer) *MCPSet {
	if ctx == nil {
		ctx = context.Background()
	}
	if timeout <= 0 {
		timeout = DefaultMCPStartTimeout
	}
	set := &MCPSet{broker: broker, timeout: timeout, remote: remote}
	seen := map[string]bool{}
	var wg sync.WaitGroup
	for _, cfg := range cfgs {
		srv := set.newServer(cfg, seen[cfg.Name])
		seen[cfg.Name] = true
		set.servers = append(set.servers, srv)
		if srv.invalid {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = set.connect(ctx, srv)
		}()
	}
	wg.Wait()
	return set
}

func (s *MCPSet) newServer(cfg config.MCPServerConfig, duplicate bool) *mcpServer {
	st := MCPServerStatus{Name: cfg.Name, Readonly: cfg.Readonly, State: MCPStateFailed, Transport: cfg.TransportName(), Auth: "none"}
	srv := &mcpServer{cfg: cfg, status: st}
	switch {
	case !mcpServerNameRE.MatchString(cfg.Name):
		srv.status.Error = "server name must contain only letters, digits, underscore, or dash"
	case duplicate:
		srv.status.Error = "duplicate server name"
	default:
		if err := cfg.Validate(); err != nil {
			srv.status.Error = err.Error()
		} else if st.Transport != "stdio" {
			if s.remote == nil {
				srv.status.Error = "HTTP MCP transport unavailable"
			} else {
				srv.remote = s.remote(cfg)
			}
		}
	}
	if cfg.TokenEnv != "" {
		srv.status.Auth = "token_env"
	}
	if cfg.OAuth != nil {
		srv.status.Auth = "oauth"
	}
	srv.invalid = srv.status.Error != ""
	return srv
}

func (s *MCPSet) snapshot() []*mcpServer {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Clone(s.servers)
}

// Configuration is for the settings adapter. Its private command and auth
// fields must never be serialized to an HTTP response.
func (s *MCPSet) Configuration(name string) (config.MCPServerConfig, bool) {
	for _, server := range s.snapshot() {
		if server.cfg.Name == name {
			return server.cfg, true
		}
	}
	return config.MCPServerConfig{}, false
}

// Change serializes a durable edit with registry replacement. edit validates
// and persists the desired configuration before any live tools are removed.
// A new record starts disconnected until the user connects or the process restarts.
func (s *MCPSet) Change(name string, edit func(*config.MCPServerConfig) (*config.MCPServerConfig, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("MCP manager is closed")
	}
	index := -1
	var old *config.MCPServerConfig
	for i, srv := range s.servers {
		if srv.cfg.Name != name {
			continue
		}
		if old != nil {
			return domain.E(domain.CodeConflict, "配置中存在重名服务，请先在配置文件中修复。")
		}
		index = i
		c := srv.cfg
		old = &c
	}
	next, err := edit(old)
	if err != nil {
		return err
	}
	if index >= 0 {
		s.stopServer(s.servers[index])
	}
	if next == nil {
		if index >= 0 {
			s.servers = slices.Delete(s.servers, index, index+1)
		}
		return nil
	}
	fresh := s.newServer(*next, false)
	if !fresh.invalid {
		fresh.status.State = "disconnected"
	}
	if index >= 0 {
		s.servers[index] = fresh
	} else {
		s.servers = append(s.servers, fresh)
	}
	return nil
}

// unregister first so an approval resumed while disconnected finds no tool.
func (s *MCPSet) disconnect(srv *mcpServer) {
	if b := s.broker; b != nil {
		b.mcp.mu.Lock()
		for _, name := range srv.status.Tools {
			delete(b.mcp.specs, name)
		}
		b.mcp.mu.Unlock()
	}
	if srv.adapter != nil {
		_ = srv.adapter.Close()
		srv.adapter = nil
	}
	srv.status.Tools = nil
	srv.status.Warnings = nil
	srv.status.Error = ""
	srv.status.State = "disconnected"
}
func (s *MCPSet) connect(ctx context.Context, srv *mcpServer) error {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	return s.connectLocked(ctx, srv)
}
func (s *MCPSet) connectLocked(ctx context.Context, srv *mcpServer) error {
	if srv.invalid || srv.closed {
		return errors.New("MCP server configuration is unavailable")
	}
	s.disconnect(srv)
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	var a MCPConnection
	var err error
	if srv.status.Transport == "stdio" {
		a, err = NewStdioMCP(context.Background(), srv.cfg)
	} else {
		a = srv.remote.Open()
	}
	var specs []Spec
	if err == nil {
		specs, err = a.Discover(ctx)
		if err != nil {
			_ = a.Close()
		}
	}
	if err != nil {
		srv.status.State = MCPStateFailed
		srv.status.Error = err.Error()
		if errors.Is(err, ErrMCPAuthorization) {
			srv.status.State = "auth_required"
		}
		return err
	}
	srv.adapter = a
	srv.status.State = MCPStateRunning
	if s.broker != nil {
		s.broker.mu.RLock()
		defer s.broker.mu.RUnlock()
		s.broker.mcp.mu.Lock()
		defer s.broker.mcp.mu.Unlock()
	}
	var remote *remoteInventory
	if srv.status.Transport != "stdio" {
		remote = &remoteInventory{connection: a}
	}
	seen := map[string]bool{}
	for _, spec := range specs {
		if spec.Name == "mcp."+srv.cfg.Name+"." || !mcpToolNameRE.MatchString(spec.Name) {
			srv.status.Warnings = append(srv.status.Warnings, "skipped tool: invalid name")
			continue
		}
		if seen[spec.Name] || (s.broker != nil && (s.broker.reg[spec.Name].Name != "" || s.broker.mcp.specs[spec.Name].Name != "")) {
			srv.status.Warnings = append(srv.status.Warnings, fmt.Sprintf("skipped tool %q: name is already registered", spec.Name))
			continue
		}
		seen[spec.Name] = true
		if s.broker != nil {
			s.broker.mcp.specs[spec.Name] = registeredMCPTool{Spec: spec, remote: remote}
		}
		srv.status.Tools = append(srv.status.Tools, spec.Name)
	}
	return nil
}

func (s *MCPSet) Status() []MCPServerStatus {
	out := []MCPServerStatus{}
	if s == nil {
		return out
	}
	for _, srv := range s.snapshot() {
		srv.mu.Lock()
		st := srv.status
		if srv.adapter != nil && srv.adapter.Alive() {
			caps, _ := srv.adapter.ContextRPC()
			st.Resources = caps.Resources != nil
			st.Prompts = caps.Prompts != nil
		}
		st.Tools = append([]string(nil), st.Tools...)
		st.Warnings = append([]string(nil), st.Warnings...)
		if srv.adapter != nil && !srv.adapter.Alive() {
			st.State = MCPStateFailed
			if st.Transport == "stdio" {
				st.Error = "server process exited after startup"
			} else {
				st.Tools = nil
			}
			if err := srv.adapter.Err(); err != nil {
				if st.Error != "" {
					st.Error += ": "
				}
				st.Error += err.Error()
				if errors.Is(err, ErrMCPAuthorization) {
					st.State = "auth_required"
				}
			}
		}
		srv.mu.Unlock()
		out = append(out, st)
	}
	return out
}
func (s *MCPSet) named(name string) (*mcpServer, error) {
	if s != nil {
		for _, srv := range s.snapshot() {
			if srv.cfg.Name == name && !srv.invalid {
				return srv, nil
			}
		}
	}
	return nil, errors.New("unknown or invalid MCP server")
}
func (s *MCPSet) Connect(ctx context.Context, name string) error {
	srv, err := s.named(name)
	if err != nil {
		return err
	}
	return s.connect(ctx, srv)
}
func (s *MCPSet) Disconnect(name string) error {
	srv, err := s.named(name)
	if err != nil {
		return err
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	srv.launch.Store(nil)
	s.disconnect(srv)
	if srv.remote.OAuth != nil {
		srv.remote.OAuth.Forget()
	}
	return nil
}
func (s *MCPSet) BeginOAuth(ctx context.Context, name, host string) (location, state string, secureCookie bool, err error) {
	return s.beginOAuth(ctx, name, host, "", "")
}

func (s *MCPSet) beginOAuth(ctx context.Context, name, host, desktopScheme, desktopAddr string) (location, state string, secureCookie bool, err error) {
	srv, err := s.named(name)
	if err != nil {
		return "", "", false, err
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if srv.closed || srv.remote.OAuth == nil {
		return "", "", false, errors.New("OAuth is unavailable for this server")
	}
	redirectURI, secureCookie, err := oauthRedirectURI(srv.cfg.OAuth.RedirectURI, host, desktopScheme, desktopAddr)
	if err != nil {
		return "", "", false, err
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	srv.launch.Store(nil)
	location, state, err = srv.remote.OAuth.Begin(ctx, redirectURI)
	if err == nil && desktopScheme != "" {
		return srv.issueLaunch(location, state, desktopScheme, host), "", secureCookie, nil
	}
	return location, state, secureCookie, err
}
func (s *MCPSet) FinishOAuth(ctx context.Context, state, code, issuer, host string) error {
	if s != nil && state != "" {
		for _, srv := range s.snapshot() {
			if srv.remote.OAuth == nil {
				continue
			}
			matched, err := s.finishOAuth(ctx, srv, state, code, issuer, host)
			if matched {
				return err
			}
		}
	}
	return errors.New("invalid OAuth state; authorize again")
}
func (s *MCPSet) finishOAuth(ctx context.Context, srv *mcpServer, state, code, issuer, host string) (bool, error) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	if srv.closed {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	matched, err := srv.remote.OAuth.Finish(ctx, state, code, issuer, host)
	if matched {
		srv.launch.Store(nil)
	}
	if matched && err == nil {
		err = s.connectLocked(ctx, srv)
	}
	return matched, err
}
func (s *MCPSet) stopServer(srv *mcpServer) {
	srv.mu.Lock()
	defer srv.mu.Unlock()
	srv.closed = true
	srv.launch.Store(nil)
	s.disconnect(srv)
	if srv.remote.OAuth != nil {
		srv.remote.OAuth.Forget()
	}
}

func (s *MCPSet) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	var wg sync.WaitGroup
	for _, srv := range s.servers {
		wg.Add(1)
		go func() { defer wg.Done(); s.stopServer(srv) }()
	}
	wg.Wait()
	return nil
}
