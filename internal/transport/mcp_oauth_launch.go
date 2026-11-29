package transport

import (
	"net/http"
	"net/url"
)

const mcpLaunchPath = "/v1/mcp/oauth/launch"

// This cookie prefix selects the completion instructions. Only the opaque
// state, checked against the callback and the pending flow, authenticates it.
const desktopCookiePrefix = "desktop."

func requestScheme(r *http.Request) string {
	if r.TLS != nil {
		return "https"
	}
	return "http"
}

func setOAuthStateCookie(w http.ResponseWriter, state string, secure bool) {
	http.SetCookie(w, &http.Cookie{Name: mcpCookie, Value: state, Path: mcpCallbackPath, HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode, MaxAge: 300})
}

func (s *Server) mcpAuthorize(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var input struct {
		Desktop bool `json:"desktop"`
	}
	if r.ContentLength != 0 && decode(r, &input) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "授权请求无效。"})
		return
	}
	name := r.PathValue("name")
	if input.Desktop {
		// The ordinary web UI also supports a tokenless loopback server.
		// Desktop launch tickets may only be issued by a bearer-protected helper.
		if s.token() == "" {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "桌面授权需要本地助手令牌。"})
			return
		}
		ticket, err := s.MCP.BeginDesktopOAuth(r.Context(), name, r.Host, requestScheme(r), s.DesktopAddr)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"url": mcpLaunchPath + "?ticket=" + url.QueryEscape(ticket)})
		return
	}
	location, state, secure, err := s.MCP.BeginOAuth(r.Context(), name, r.Host)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	setOAuthStateCookie(w, state, secure || r.TLS != nil)
	writeJSON(w, http.StatusOK, map[string]string{"url": location})
}

func (s *Server) mcpLaunch(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err == nil && len(query) == 1 && len(query["ticket"]) == 1 {
		location, state, ok := s.MCP.ConsumeOAuthLaunch(query.Get("ticket"), r.Host, requestScheme(r))
		if ok {
			setOAuthStateCookie(w, desktopCookiePrefix+state, r.TLS != nil)
			w.Header().Set("Location", location)
			w.WriteHeader(http.StatusFound)
			return
		}
	}
	http.Error(w, "授权链接无效或已过期。请切回 Cloud Harness 桌面窗口，在扩展 → MCP 服务中重新授权。", http.StatusBadRequest)
}
