package transport

import (
	"context"
	"net/http"

	"github.com/BrianOGG/cloud-harness/internal/agent"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

// RunFollowUpQueue applies the same available-model selection as a new HTTP turn.
func (s *Server) RunFollowUpQueue(ctx context.Context) {
	s.Manager.RunFollowUpQueue(ctx, s.validateQueuedModel)
}

func (s *Server) validateQueuedModel(opts agent.RunOptions) error {
	// A CLI run uses the runtime's configured default.
	if opts.ModelID == "" {
		return nil
	}
	selected, ok := s.modelOption(opts.ModelID)
	if !ok || selected.ProviderID != opts.ProviderID || selected.Model != opts.Model || selected.FallbackModel != opts.FallbackModel {
		return domain.E(domain.CodeProviderConfig, "原运行的模型配置已变化")
	}
	return nil
}

func (s *Server) followUpRoutes(mux *http.ServeMux) {
	const base = "/v1/sessions/{id}/runs/{run}/follow-ups"
	mux.HandleFunc("GET /v1/sessions/{id}/follow-ups", s.listFollowUps)
	mux.HandleFunc("POST "+base, s.submitFollowUp)
	mux.HandleFunc("PUT "+base+"/{item}", s.changeFollowUp)
	mux.HandleFunc("DELETE "+base+"/{item}", s.changeFollowUp)
}

func (s *Server) listFollowUps(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.Manager.Store.GetSession(r.Context(), id); err != nil {
		writeErr(w, err)
		return
	}
	items, err := s.Manager.Store.ListFollowUps(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) submitFollowUp(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID      string `json:"id"`
		Mode    string `json:"mode"`
		Content string `json:"content"`
	}
	if err := decode(r, &body); err != nil {
		writeErr(w, err)
		return
	}
	item, err := s.Manager.SubmitFollowUp(r.Context(), storage.FollowUp{SessionID: r.PathValue("id"), RunID: r.PathValue("run"), ID: body.ID, Mode: body.Mode, Content: body.Content})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) changeFollowUp(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodDelete {
		r.Body = http.MaxBytesReader(w, r.Body, s.maxBodyBytes())
	}
	var body struct {
		Revision int64  `json:"revision"`
		Content  string `json:"content"`
	}
	if err := decode(r, &body); err != nil {
		writeErr(w, err)
		return
	}
	item, err := s.Manager.Store.ChangeFollowUp(r.Context(), storage.FollowUp{SessionID: r.PathValue("id"), RunID: r.PathValue("run"), ID: r.PathValue("item"), Revision: body.Revision, Content: body.Content}, r.Method == http.MethodDelete)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}
