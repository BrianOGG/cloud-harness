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
	files, err := tools.FindProjectFiles(r.Context(), s.Manager.Workspace, q)
	if err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, files)
}
