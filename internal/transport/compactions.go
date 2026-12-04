package transport

import (
	"net/http"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

// compactSession starts or reuses the session's durable multi-turn compaction.
// The normal /v1 guard supplies bearer, Host, Origin, and body checks.
func (s *Server) compactSession(w http.ResponseWriter, r *http.Request) {
	job, err := s.Manager.StartCompaction(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

func (s *Server) getCompaction(w http.ResponseWriter, r *http.Request) {
	job, err := s.Manager.Store.GetSummaryJob(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	if job.Kind != storage.SummaryJobKindCompact {
		writeErr(w, domain.E(domain.CodeNotFound, "compaction not found").WithRef(job.ID))
		return
	}
	writeJSON(w, http.StatusOK, job)
}

func (s *Server) retryCompaction(w http.ResponseWriter, r *http.Request) {
	job, err := s.Manager.RetryCompaction(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}
