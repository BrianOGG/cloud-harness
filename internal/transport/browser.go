package transport

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/browser"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/security"
)

func (s *Server) browserAvailable() bool { return s.Manager != nil && s.Manager.Browser != nil }

func writeBrowserErr(w http.ResponseWriter, err error) {
	var nav browser.NavigationError
	if errors.As(err, &nav) {
		message := "网页打开失败，请检查网址和网络连接。"
		switch code := strings.TrimPrefix(string(nav), "net::"); code {
		case "ERR_UNSAFE_PORT":
			message = "浏览器禁止访问此端口，请检查服务地址。"
		case "ERR_CONNECTION_REFUSED":
			message = "无法连接，请确认服务已启动并检查端口。"
		case "ERR_NAME_NOT_RESOLVED":
			message = "无法解析域名，请检查网址。"
		case "ERR_TIMED_OUT", "ERR_CONNECTION_TIMED_OUT":
			message = "连接超时，请稍后重试。"
		case "ERR_CERT_AUTHORITY_INVALID", "ERR_CERT_COMMON_NAME_INVALID", "ERR_CERT_DATE_INVALID":
			message = "网站证书无效，无法建立安全连接。"
		}
		writeErr(w, domain.E(domain.CodeToolError, message))
		return
	}
	var de *domain.Error
	if errors.As(err, &de) {
		writeErr(w, err)
		return
	}
	writeErr(w, domain.E(domain.CodeToolError, err.Error()))
}

func (s *Server) browserSession(w http.ResponseWriter, r *http.Request) (string, bool) {
	sessionID := r.PathValue("id")
	if _, err := s.Manager.Store.GetSession(r.Context(), sessionID); err != nil {
		writeErr(w, err)
		return "", false
	}
	return sessionID, true
}

func (s *Server) browserStatus(w http.ResponseWriter, r *http.Request) {
	if !s.browserAvailable() {
		writeErr(w, domain.E("unavailable", "browser runtime is unavailable"))
		return
	}
	sessionID, ok := s.browserSession(w, r)
	if !ok {
		return
	}
	status, err := s.Manager.Browser.Status(r.Context(), sessionID)
	if err != nil {
		writeErr(w, domain.E(domain.CodeInvalidArgument, err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) browserNavigate(w http.ResponseWriter, r *http.Request) {
	if !s.browserAvailable() {
		writeErr(w, domain.E("unavailable", "browser runtime is unavailable"))
		return
	}
	sessionID, ok := s.browserSession(w, r)
	if !ok {
		return
	}
	var body struct {
		URL          string `json:"url"`
		ControlToken string `json:"control_token"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "invalid browser navigation body"))
		return
	}
	canonical, _, err := security.NormalizeHTTPURL(body.URL)
	if err != nil {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "请输入不含用户名或密码的 HTTP 或 HTTPS 网址，端口范围为 1–65535。"))
		return
	}
	page, err := s.Manager.Browser.NavigateUser(r.Context(), sessionID, canonical, body.ControlToken)
	if err != nil {
		writeBrowserErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func decodeBrowserControlToken(r *http.Request, required bool) (string, error) {
	var body struct {
		ControlToken string `json:"control_token"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		if err == io.EOF && !required {
			return "", nil
		}
		return "", err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return "", io.ErrUnexpectedEOF
	}
	if len(body.ControlToken) > 128 {
		return "", errBrowserControlTokenInvalid
	}
	return body.ControlToken, nil
}

var errBrowserControlTokenInvalid = errors.New("invalid browser control token")

func (s *Server) browserControlAcquire(w http.ResponseWriter, r *http.Request) {
	if !s.browserAvailable() {
		writeErr(w, domain.E("unavailable", "browser runtime is unavailable"))
		return
	}
	sessionID, ok := s.browserSession(w, r)
	if !ok {
		return
	}
	state, err := s.Manager.Browser.AcquireControl(r.Context(), sessionID)
	if err != nil {
		writeBrowserErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, state)
}

func (s *Server) browserControlHeartbeat(w http.ResponseWriter, r *http.Request) {
	if !s.browserAvailable() {
		writeErr(w, domain.E("unavailable", "browser runtime is unavailable"))
		return
	}
	sessionID, ok := s.browserSession(w, r)
	if !ok {
		return
	}
	token, err := decodeBrowserControlToken(r, true)
	if err != nil || token == "" {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "invalid browser control heartbeat body"))
		return
	}
	state, err := s.Manager.Browser.HeartbeatControl(r.Context(), sessionID, token)
	if err != nil {
		writeBrowserErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, state)
}

func (s *Server) browserControlRelease(w http.ResponseWriter, r *http.Request) {
	if !s.browserAvailable() {
		writeErr(w, domain.E("unavailable", "browser runtime is unavailable"))
		return
	}
	sessionID, ok := s.browserSession(w, r)
	if !ok {
		return
	}
	token, err := decodeBrowserControlToken(r, false)
	if err != nil {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "invalid browser control release body"))
		return
	}
	state, err := s.Manager.Browser.ReleaseControl(r.Context(), sessionID, token)
	if err != nil {
		writeBrowserErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, state)
}

func (s *Server) browserInput(w http.ResponseWriter, r *http.Request) {
	if !s.browserAvailable() {
		writeErr(w, domain.E("unavailable", "browser runtime is unavailable"))
		return
	}
	sessionID, ok := s.browserSession(w, r)
	if !ok {
		return
	}
	data, err := io.ReadAll(r.Body)
	if err != nil {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "invalid browser input body"))
		return
	}
	token, events, err := browser.ParseInputBatch(data)
	if err != nil {
		writeErr(w, domain.E(domain.CodeInvalidArgument, err.Error()))
		return
	}
	if err := s.Manager.Browser.DispatchUserInput(r.Context(), sessionID, token, events); err != nil {
		writeBrowserErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"accepted": len(events)})
}

func (s *Server) browserViewport(w http.ResponseWriter, r *http.Request) {
	if !s.browserAvailable() {
		writeErr(w, domain.E("unavailable", "browser runtime is unavailable"))
		return
	}
	sessionID, ok := s.browserSession(w, r)
	if !ok {
		return
	}
	var body struct {
		Width  int `json:"width"`
		Height int `json:"height"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "invalid browser viewport body"))
		return
	}
	if err := s.Manager.Browser.SetViewport(r.Context(), sessionID, body.Width, body.Height); err != nil {
		writeBrowserErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"width": body.Width, "height": body.Height})
}

func (s *Server) browserFrames(w http.ResponseWriter, r *http.Request) {
	if !s.browserAvailable() {
		writeErr(w, domain.E("unavailable", "browser runtime is unavailable"))
		return
	}
	sessionID, ok := s.browserSession(w, r)
	if !ok {
		return
	}
	frames, err := s.Manager.Browser.SubscribeFrames(r.Context(), sessionID)
	if err != nil {
		writeBrowserErr(w, err)
		return
	}
	w = &streamWriter{ResponseWriter: w, rearm: s.holdOpen(w)}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	flushSSE(w)
	writeFrame := func(frame browser.Frame) error {
		payload, err := json.Marshal(map[string]any{
			"data": base64.StdEncoding.EncodeToString(frame.Data), "media_type": frame.MediaType,
			"viewport_width": frame.ViewportWidth, "viewport_height": frame.ViewportHeight,
			"image_width": frame.ImageWidth, "image_height": frame.ImageHeight,
			"at": frame.At.UTC().Format(time.RFC3339Nano),
		})
		if err != nil {
			return err
		}
		// Browser pixels are live-only. There is deliberately no SSE id and
		// no store write; a fresh screenshot seeds reconnecting clients.
		if _, err := io.WriteString(w, "event: browser.frame\ndata: "+string(payload)+"\n\n"); err != nil {
			return err
		}
		flushSSE(w)
		return nil
	}
	if shot, err := s.Manager.Browser.Screenshot(r.Context(), sessionID, false); err == nil && shot.OK && len(shot.Data) > 0 {
		mediaType := shot.MediaType
		if mediaType == "" {
			mediaType = "image/jpeg"
		}
		if shot.ViewportWidth <= 0 || shot.ViewportHeight <= 0 {
			shot.ViewportWidth, shot.ViewportHeight = shot.Width, shot.Height
		}
		_ = writeFrame(browser.Frame{
			Data: shot.Data, MediaType: mediaType,
			ViewportWidth: shot.ViewportWidth, ViewportHeight: shot.ViewportHeight,
			ImageWidth: shot.Width, ImageHeight: shot.Height,
			At: time.Now().UTC(),
		})
	}
	heartbeat := time.NewTicker(s.heartbeatInterval())
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return
			}
			flushSSE(w)
		case frame, ok := <-frames:
			if !ok {
				return
			}
			_ = writeFrame(frame)
		}
	}
}
