package transport

import (
	"net/http"
	"strings"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/tools"
)

func (s *Server) projectFiles(w http.ResponseWriter, r *http.Request) {
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	if len(q) > 512 {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "文件名过长"))
		return
	}
	root, err := s.workspaceRequestRoot(r, r.URL.Query().Get("session_id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	project := root
	if id := r.URL.Query().Get("session_id"); id != "" {
		session, err := s.Manager.Store.GetSession(r.Context(), id)
		if err != nil {
			writeErr(w, err)
			return
		}
		if session.Worktree != nil {
			project = s.defaultWorkspace()
			if session.WorkspacePath != "" {
				project = session.WorkspacePath
			}
		}
	}
	files, err := tools.FindProjectFiles(r.Context(), project, root, q)
	if err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, files)
}
