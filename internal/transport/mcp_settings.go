package transport

import (
	"crypto/subtle"
	"io"
	"net/http"
	"strings"

	"github.com/BrianOGG/cloud-harness/internal/config"
)

const mcpCallbackPath = config.MCPOAuthCallbackPath
const mcpCookie = "cloud_harness_mcp_state"

func (s *Server) mcpRoutes(mux *http.ServeMux) {
	s.mcpManagementRoutes(mux)
	mux.HandleFunc("GET /v1/mcp/servers/{name}/context/{kind}", s.mcpContext)
	mux.HandleFunc("POST /v1/mcp/servers/{name}/context/{kind}", s.mcpContext)
	mux.HandleFunc("GET /v1/mcp/servers", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		status := s.MCP.Status()
		for i := range status {
			// Stdio initialization errors can include arbitrary subprocess output.
			if status[i].Transport == "stdio" && status[i].Error != "" {
				status[i].Error = "请检查本地命令、参数和启动超时。"
			}
		}
		writeJSON(w, 200, status)
	})
	mux.HandleFunc("POST /v1/mcp/servers/{name}/connect", func(w http.ResponseWriter, r *http.Request) {
		if err := s.MCP.Connect(r.Context(), r.PathValue("name")); err != nil {
			writeJSON(w, 400, map[string]string{"error": "连接失败，请查看服务诊断。"})
			return
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("POST /v1/mcp/servers/{name}/disconnect", func(w http.ResponseWriter, r *http.Request) {
		if err := s.MCP.Disconnect(r.PathValue("name")); err != nil {
			writeJSON(w, 400, map[string]string{"error": "无法断开服务。"})
			return
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("POST /v1/mcp/servers/{name}/authorize", s.mcpAuthorize)
}

func (s *Server) mcpCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'")
	cookie, err := r.Cookie(mcpCookie)
	state := r.URL.Query().Get("state")
	if err != nil {
		http.Error(w, "授权状态不匹配。请回到发起授权的 Cloud Harness，在扩展 → MCP 服务中重新授权。", http.StatusBadRequest)
		return
	}
	cookieState, desktop := strings.CutPrefix(cookie.Value, desktopCookiePrefix)
	retry := "请返回扩展 → MCP 服务检查状态后重新授权。"
	if desktop {
		retry = "请切回 Cloud Harness 桌面窗口，在扩展 → MCP 服务中检查状态后重新授权。"
	}
	if state == "" || subtle.ConstantTimeCompare([]byte(state), []byte(cookieState)) != 1 {
		http.Error(w, "授权状态不匹配。"+retry, http.StatusBadRequest)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: mcpCookie, Path: mcpCallbackPath, HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteLaxMode, MaxAge: -1})
	code := r.URL.Query().Get("code")
	if r.URL.Query().Get("error") != "" {
		code = ""
	}
	if err := s.MCP.FinishOAuth(r.Context(), state, code, r.URL.Query().Get("iss"), r.Host); err != nil {
		if desktop {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, oauthPage("MCP 授权未完成", "授权或连接失败。"+retry, desktopReturnLink, false))
			return
		}
		http.Error(w, "授权或连接失败。"+retry, http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if desktop {
		_, _ = io.WriteString(w, oauthPage("MCP 授权完成", "授权完成，服务已连接。正在返回 Cloud Harness；之后可以关闭此页面。", desktopReturnLink, true))
		return
	}
	_, _ = io.WriteString(w, oauthPage("MCP 授权完成", "授权完成，服务已连接。", `<a href="/ui/#mcp">返回 MCP 服务</a>`, false))
}

// The desktop app registers this scheme; opening it only raises its window.
const desktopReturnURL = "cloudharness://mcp"
const desktopReturnLink = `<a href="` + desktopReturnURL + `">返回 Cloud Harness</a>`

// oauthPage is static markup under a no-script, no-style policy.
func oauthPage(title, message, link string, autoReturn bool) string {
	refresh := ""
	if autoReturn {
		refresh = `<meta http-equiv="refresh" content="0;url=` + desktopReturnURL + `">`
	}
	return `<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">` +
		refresh + `<title>` + title + `</title><h1>` + title + `</h1><p>` + message + `</p><p>` + link + `</p></html>`
}
