package transport

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/workspaceroot"
)

type workspaceRootView struct {
	Path  string `json:"path"`
	Label string `json:"label"`
}

type workspaceRootsResponse struct {
	Roots   []workspaceRootView   `json:"roots"`
	Default string                `json:"default"`
	Recent  []recentWorkspaceView `json:"recent"`
}

func (s *Server) workspaceRoots(w http.ResponseWriter, r *http.Request) {
	if s.WorkspaceRoots == nil {
		writeErr(w, domain.E(domain.CodeNotImplemented, "workspace roots are not configured"))
		return
	}
	roots := make([]workspaceRootView, 0, len(s.WorkspaceRoots.Allowed))
	for _, path := range s.WorkspaceRoots.Allowed {
		roots = append(roots, workspaceRootView{Path: path, Label: filepath.Base(path)})
	}
	recent, err := s.recentWorkspaces(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, workspaceRootsResponse{
		Roots:   roots,
		Default: s.WorkspaceRoots.Default,
		Recent:  recent,
	})
}

func (s *Server) workspaceDirs(w http.ResponseWriter, r *http.Request) {
	if s.WorkspaceRoots == nil {
		writeErr(w, domain.E(domain.CodeNotImplemented, "workspace roots are not configured"))
		return
	}
	values, present := r.URL.Query()["path"]
	target := s.WorkspaceRoots.Default
	if present && len(values) > 0 {
		target = values[0]
	}
	ctx, cancel := context.WithTimeout(r.Context(), workspaceroot.ListTimeout)
	defer cancel()
	listing, err := s.WorkspaceRoots.List(ctx, target)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			err = domain.E(domain.CodeResourceLimit, "workspace directory listing timed out")
		}
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, listing)
}

func (s *Server) workspaceDirCreate(w http.ResponseWriter, r *http.Request) {
	if s.WorkspaceRoots == nil {
		writeErr(w, domain.E(domain.CodeNotImplemented, "workspace roots are not configured"))
		return
	}
	var body struct {
		Parent string `json:"parent"`
		Name   string `json:"name"`
	}
	if err := decode(r, &body); err != nil {
		writeErr(w, err)
		return
	}
	parent := body.Parent
	if parent == "" {
		parent = s.WorkspaceRoots.Default
	}
	created, err := s.WorkspaceRoots.Create(parent, body.Name)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, workspaceRootView{
		Path:  created,
		Label: filepath.Base(created),
	})
}
