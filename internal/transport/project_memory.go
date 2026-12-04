package transport

import (
	"net/http"
	"strings"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/security"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func (s *Server) projectMemories(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	projectID, projectErr := s.Manager.MemoryProjectID(ctx)
	store := s.Manager.Store
	switch r.Method {
	case http.MethodGet:
		scope := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("scope")))
		if scope == "" {
			scope = "all"
		}
		if scope != "all" && scope != storage.MemoryScopeGlobal && scope != storage.MemoryScopeProject {
			writeErr(w, domain.E(domain.CodeInvalidArgument, "记忆作用域必须是 all、global 或 project"))
			return
		}
		if scope == storage.MemoryScopeProject && projectErr != nil {
			writeErr(w, projectErr)
			return
		}
		includeArchived := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("include_archived")), "true") || strings.TrimSpace(r.URL.Query().Get("include_archived")) == "1"
		items, err := store.ListScopedMemoriesWithOptions(ctx, scope, projectID, 0, storage.MemoryListOptions{IncludeArchived: includeArchived})
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, items)
	case http.MethodPost:
		var body struct {
			Scope     string `json:"scope"`
			Kind      string `json:"kind"`
			Content   string `json:"content"`
			Pinned    bool   `json:"pinned"`
			Origin    string `json:"origin"`
			SessionID string `json:"source_session_id"`
			RunID     string `json:"source_run_id"`
		}
		if err := decode(r, &body); err != nil {
			writeErr(w, err)
			return
		}
		body.Content = security.Redact(strings.TrimSpace(body.Content))
		scope := strings.ToLower(strings.TrimSpace(body.Scope))
		// Legacy / source-linked confirmation preserves strict project source verification.
		if body.SessionID != "" || body.RunID != "" {
			if body.SessionID == "" || body.RunID == "" {
				writeErr(w, domain.E(domain.CodeInvalidArgument, "请选择来源对话和运行"))
				return
			}
			if projectErr != nil {
				writeErr(w, projectErr)
				return
			}
			item, err := s.Manager.ConfirmProjectMemory(ctx, projectID, body.SessionID, body.RunID, body.Kind, body.Content)
			if err != nil {
				writeErr(w, err)
				return
			}
			if scope == storage.MemoryScopeGlobal || body.Pinned {
				pinned := body.Pinned
				updated, uerr := store.UpdateScopedMemory(ctx, projectID, item.ID, storage.UpdateMemoryPatch{
					Kind:    item.Kind,
					Content: item.Content,
					Scope:   scope,
					Pinned:  &pinned,
				})
				if uerr == nil {
					item = updated
				}
			}
			writeJSON(w, http.StatusCreated, item)
			return
		}
		if scope == "" {
			if projectErr == nil && projectID != "" {
				scope = storage.MemoryScopeProject
			} else {
				scope = storage.MemoryScopeGlobal
			}
		}
		if scope == storage.MemoryScopeProject && projectErr != nil {
			writeErr(w, projectErr)
			return
		}
		item, err := store.SaveScopedMemory(ctx, storage.SaveMemoryInput{
			Scope:     scope,
			ProjectID: projectID,
			Kind:      body.Kind,
			Content:   body.Content,
			Origin:    storage.MemoryOriginManual,
			Pinned:    body.Pinned,
		})
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, item)
	case http.MethodPut:
		var body struct {
			Kind    string `json:"kind"`
			Content string `json:"content"`
			Scope   string `json:"scope"`
			Pinned  *bool  `json:"pinned"`
		}
		if err := decode(r, &body); err != nil {
			writeErr(w, err)
			return
		}
		body.Content = security.Redact(strings.TrimSpace(body.Content))
		if _, err := store.UpdateScopedMemory(ctx, projectID, r.PathValue("id"), storage.UpdateMemoryPatch{
			Kind:    body.Kind,
			Content: body.Content,
			Scope:   body.Scope,
			Pinned:  body.Pinned,
		}); err != nil {
			writeErr(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case http.MethodDelete:
		if err := store.DeleteScopedMemory(ctx, projectID, r.PathValue("id")); err != nil {
			writeErr(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
