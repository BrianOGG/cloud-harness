package transport

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/security"
)

func (s *Server) browserAvailable() bool { return s.Manager != nil && s.Manager.Browser != nil }

func (s *Server) browserStatus(w http.ResponseWriter, r *http.Request) {
	if !s.browserAvailable() {
		writeErr(w, domain.E("unavailable", "browser runtime is unavailable"))
		return
	}
	sessionID := r.PathValue("id")
	if _, err := s.Manager.Store.GetSession(r.Context(), sessionID); err != nil {
		writeErr(w, err)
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
	sessionID := r.PathValue("id")
	if _, err := s.Manager.Store.GetSession(r.Context(), sessionID); err != nil {
		writeErr(w, err)
		return
	}
	var body struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "invalid browser navigation body"))
		return
	}
	canonical, _, err := security.NormalizeHTTPURL(body.URL)
	if err != nil {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "invalid browser URL: "+err.Error()))
		return
	}
	page, err := s.Manager.Browser.Navigate(r.Context(), sessionID, canonical)
	if err != nil {
		writeErr(w, domain.E(domain.CodeToolError, err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) browserFrames(w http.ResponseWriter, r *http.Request) {
	if !s.browserAvailable() {
		writeErr(w, domain.E("unavailable", "browser runtime is unavailable"))
		return
	}
	sessionID := r.PathValue("id")
	if _, err := s.Manager.Store.GetSession(r.Context(), sessionID); err != nil {
		writeErr(w, err)
		return
	}
	frames, err := s.Manager.Browser.SubscribeFrames(r.Context(), sessionID)
	if err != nil {
		writeErr(w, domain.E(domain.CodeToolError, err.Error()))
		return
	}
	w = &streamWriter{ResponseWriter: w, rearm: s.holdOpen(w)}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	flushSSE(w)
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
			payload, err := json.Marshal(map[string]any{
				"data": base64.StdEncoding.EncodeToString(frame.Data), "media_type": frame.MediaType,
				"viewport_width": frame.ViewportWidth, "viewport_height": frame.ViewportHeight,
				"image_width": frame.ImageWidth, "image_height": frame.ImageHeight,
				"at": frame.At.UTC().Format(time.RFC3339Nano),
			})
			if err != nil {
				continue
			}
			// Browser pixels are live-only. There is deliberately no SSE id and
			// no store write; reconnecting clients wait for the next frame.
			if _, err := io.WriteString(w, "event: browser.frame\ndata: "+string(payload)+"\n\n"); err != nil {
				return
			}
			flushSSE(w)
		}
	}
}
