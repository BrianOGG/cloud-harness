package transport

import (
	"net/http"
	"strings"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/tools"
	"github.com/BrianOGG/cloud-harness/internal/worktree"
)

func (s *Server) projectFiles(w http.ResponseWriter, r *http.Request) {
	q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	if len(q) > 512 {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "文件名过长"))
		return
	}
	root := s.Manager.Workspace
	if id := r.URL.Query().Get("session_id"); id != "" {
		session, err := s.Manager.Store.GetSession(r.Context(), id)
		if err != nil {
			writeErr(w, err)
			return
		}
		if session.Worktree != nil {
			info, err := s.Manager.SessionBinding(session)
			if err != nil {
				writeErr(w, err)
				return
			}
			if session.Worktree.Closed() || worktree.CheckRetained(r.Context(), root, info) != nil {
				writeErr(w, domain.E(domain.CodeConflict, "此工作树已结束或绑定已改变"))
				return
			}
			root = info.Path
		}
	}
	files, err := tools.FindProjectFiles(r.Context(), s.Manager.Workspace, root, q)
	if err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, files)
}
