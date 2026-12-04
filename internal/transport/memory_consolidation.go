package transport

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/BrianOGG/cloud-harness/internal/agent"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

// previewMemoryConsolidation starts a durable, asynchronous preview. The normal
// /v1 guard supplies bearer, Host, Origin, JSON, and body-size checks.
func (s *Server) previewMemoryConsolidation(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Scope string `json:"scope"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := decode(r, &body); err != nil {
			writeErr(w, err)
			return
		}
	}
	projectID, projectErr := s.Manager.MemoryProjectID(r.Context())
	if projectErr != nil {
		projectID = ""
	}
	scope := strings.ToLower(strings.TrimSpace(body.Scope))
	if scope == "" {
		if projectID != "" {
			scope = storage.MemoryScopeProject
		} else {
			scope = storage.MemoryScopeGlobal
		}
	}
	if scope == storage.MemoryScopeProject && projectErr != nil {
		writeErr(w, projectErr)
		return
	}
	job, err := s.Manager.StartMemoryConsolidation(r.Context(), scope, projectID)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) getMemoryJob(w http.ResponseWriter, r *http.Request) {
	job, err := s.Manager.Store.GetMemoryJob(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	if job.Kind != storage.MemoryJobKindPreview {
		writeErr(w, domain.E(domain.CodeNotFound, "memory consolidation not found").WithRef(job.ID))
		return
	}
	if err := s.checkMemoryJobScope(r.Context(), job); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) checkMemoryJobScope(ctx context.Context, job storage.MemoryJob) error {
	if job.Scope != storage.MemoryScopeProject {
		return nil
	}
	projectID, err := s.Manager.MemoryProjectID(ctx)
	if err != nil || projectID != job.ProjectID {
		return domain.E(domain.CodeNotFound, "memory consolidation not found").WithRef(job.ID)
	}
	return nil
}

func (s *Server) listMemoryJobs(w http.ResponseWriter, r *http.Request) {
	scope := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("scope")))
	if scope == "" {
		scope = storage.MemoryScopeAll
	}
	if scope != storage.MemoryScopeAll && scope != storage.MemoryScopeGlobal && scope != storage.MemoryScopeProject {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "记忆作用域必须是 all、global 或 project"))
		return
	}
	projectID := ""
	if scope == storage.MemoryScopeProject {
		var err error
		projectID, err = s.Manager.MemoryProjectID(r.Context())
		if err != nil {
			writeErr(w, err)
			return
		}
	}
	limit := 50
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 || n > 200 {
			writeErr(w, domain.E(domain.CodeInvalidArgument, "limit must be an integer between 1 and 200"))
			return
		}
		limit = n
	}
	jobs, err := s.Manager.Store.ListMemoryJobs(r.Context(), scope, projectID, limit)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, jobs)
}

func (s *Server) retryMemoryJob(w http.ResponseWriter, r *http.Request) {
	current, err := s.Manager.Store.GetMemoryJob(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	if current.Kind != storage.MemoryJobKindPreview {
		writeErr(w, domain.E(domain.CodeNotFound, "memory consolidation not found").WithRef(current.ID))
		return
	}
	if err := s.checkMemoryJobScope(r.Context(), current); err != nil {
		writeErr(w, err)
		return
	}
	job, err := s.Manager.RetryMemoryJob(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) applyMemoryConsolidation(w http.ResponseWriter, r *http.Request) {
	var body struct {
		OperationIDs []string `json:"operation_ids"`
	}
	if err := decode(r, &body); err != nil {
		writeErr(w, err)
		return
	}
	current, err := s.Manager.Store.GetMemoryJob(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	if current.Kind != storage.MemoryJobKindPreview {
		writeErr(w, domain.E(domain.CodeNotFound, "memory consolidation not found").WithRef(current.ID))
		return
	}
	if err := s.checkMemoryJobScope(r.Context(), current); err != nil {
		writeErr(w, err)
		return
	}
	job, err := s.Manager.ApplyMemoryConsolidation(r.Context(), r.PathValue("id"), body.OperationIDs)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) restoreProjectMemory(w http.ResponseWriter, r *http.Request) {
	projectID, _ := s.Manager.MemoryProjectID(r.Context())
	memory, err := s.Manager.Store.RestoreMemory(r.Context(), projectID, r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, memory)
}

func (s *Server) getRunMemoryRecall(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	runID := r.PathValue("id")
	if _, err := s.Manager.Store.GetRun(ctx, runID); err != nil {
		writeErr(w, err)
		return
	}
	items := []agent.MemoryRecallItem{}
	events, err := s.Manager.Store.ListEvents(ctx, runID, 0)
	if err != nil {
		writeErr(w, err)
		return
	}
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Type != "memory.recall" {
			continue
		}
		var payload struct {
			Memories []agent.MemoryRecallItem `json:"memories"`
		}
		if err := json.Unmarshal(events[i].Payload, &payload); err != nil {
			writeErr(w, domain.E(domain.CodeCorrupt, "stored memory recall is invalid").WithRef(runID))
			return
		}
		if payload.Memories != nil {
			items = payload.Memories
		}
		break
	}
	writeJSON(w, http.StatusOK, items)
}
