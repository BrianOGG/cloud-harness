package transport

import (
	"errors"
	"net"
	"net/http"
	"regexp"
	"strings"

	"github.com/BrianOGG/cloud-harness/internal/config"
	"github.com/BrianOGG/cloud-harness/internal/domain"
)

// Only public remote settings can cross the HTTP boundary. Existing stdio
// commands/arguments and token-env destinations stay in operator control.
type mcpForm struct {
	Name     string                 `json:"name"`
	URL      string                 `json:"url,omitempty"`
	Readonly bool                   `json:"readonly"`
	OAuth    *config.MCPOAuthConfig `json:"oauth,omitempty"`
}

var connectorName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func operatorBound(c config.MCPServerConfig) bool {
	return c.TransportName() == "stdio" || c.Command != "" || len(c.Args) != 0 || c.TokenEnv != ""
}

// The outer guard validates Host, Origin, JSON and any configured bearer.
// Without a bearer, admit remote settings only for a direct loopback user.
func (s *Server) canManageMCP(r *http.Request) bool {
	if s.MCP == nil || s.MCPFile.Path == "" || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return false
	}
	if t := s.token(); t != "" {
		return checkBearerToken(r.Header.Get("Authorization"), t)
	}
	h := hostName(strings.ToLower(r.Host))
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	return s.LoopbackBind && err == nil && net.ParseIP(peer).IsLoopback() && (h == "localhost" || net.ParseIP(h).IsLoopback())
}

func (s *Server) mcpManagementRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/mcp/management", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		ok := s.canManageMCP(r)
		writeJSON(w, http.StatusOK, map[string]bool{"can_edit": ok, "can_edit_operator": ok && s.token() != ""})
	})
	mux.HandleFunc("GET /v1/mcp/servers/{name}", s.manageMCP)
	mux.HandleFunc("POST /v1/mcp/servers", s.manageMCP)
	mux.HandleFunc("PUT /v1/mcp/servers/{name}", s.manageMCP)
	mux.HandleFunc("DELETE /v1/mcp/servers/{name}", s.manageMCP)
}

func (s *Server) manageMCP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.canManageMCP(r) {
		writeErr(w, domain.E(domain.CodeAuthDenied, "请从本机回环地址打开，或启用 HTTP 令牌后管理服务。"))
		return
	}
	name := r.PathValue("name")
	if r.Method == http.MethodGet {
		cfg, ok := s.MCP.Configuration(name)
		if !ok {
			writeErr(w, domain.E(domain.CodeNotFound, "找不到服务。"))
			return
		}
		form := mcpForm{Name: cfg.Name, Readonly: cfg.Readonly}
		if !operatorBound(cfg) && cfg.Validate() == nil {
			form.URL, form.OAuth = cfg.URL, cfg.OAuth
		}
		writeJSON(w, http.StatusOK, form)
		return
	}
	var input mcpForm
	if r.Method != http.MethodDelete {
		if err := decode(r, &input); err != nil {
			writeErr(w, domain.E(domain.CodeInvalidArgument, "无效的 MCP 配置字段。"))
			return
		}
		if r.Method == http.MethodPost {
			name = input.Name
		}
		if name != input.Name || name == "" || (r.Method == http.MethodPost && !connectorName.MatchString(name)) {
			writeErr(w, domain.E(domain.CodeInvalidArgument, "名称须为 1–64 个字母、数字、下划线或短横线，保存后不可更名。"))
			return
		}
	}
	err := s.MCP.Change(name, func(old *config.MCPServerConfig) (*config.MCPServerConfig, error) {
		switch {
		case old != nil && r.Method == http.MethodPost:
			return nil, domain.E(domain.CodeConflict, "该名称已被使用。")
		case old == nil && r.Method != http.MethodPost:
			return nil, domain.E(domain.CodeNotFound, "找不到服务。")
		case old != nil && operatorBound(*old) && s.token() == "":
			return nil, domain.E(domain.CodeAuthDenied, "本地命令及环境令牌服务仅允许经 HTTP 令牌认证后修改。")
		}
		var next *config.MCPServerConfig
		if r.Method != http.MethodDelete {
			cfg := config.MCPServerConfig{Name: name, Transport: "streamable_http", URL: input.URL, OAuth: input.OAuth, Readonly: input.Readonly}
			if old != nil && operatorBound(*old) {
				if input.URL != "" || input.OAuth != nil {
					return nil, domain.E(domain.CodeAuthDenied, "命令及令牌绑定地址仅可在本地配置中修改。")
				}
				cfg = *old
				cfg.Readonly = input.Readonly
			}
			if err := cfg.Validate(); err != nil {
				return nil, domain.E(domain.CodeInvalidArgument, "请检查服务 URL 和认证设置。地址须为 HTTPS 或回环 HTTP，且不能含凭据、查询参数或片段。")
			}
			// Editing from another host may retain this record's registered
			// callback. A new or replaced URI must belong to the settings host.
			if cfg.OAuth != nil && !sameOrigin(cfg.OAuth.RedirectURI, r.Host) &&
				(old == nil || old.OAuth == nil || old.OAuth.RedirectURI != cfg.OAuth.RedirectURI || old.Validate() != nil) {
				return nil, domain.E(domain.CodeInvalidArgument, "OAuth 回调地址必须位于当前设置页面的域名及端口。")
			}
			next = &cfg
		}
		if err := s.MCPFile.Change(name, old, next); err != nil {
			var de *domain.Error
			if errors.As(err, &de) {
				return nil, de
			}
			return nil, domain.E("internal", "无法保存配置，请检查文件权限和可用磁盘空间。")
		}
		return next, nil
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
