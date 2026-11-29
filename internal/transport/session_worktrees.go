package transport

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/snapshot"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/internal/worktree"
)

type sessionWorkspaceView struct {
	*storage.SessionWorktree
	Mode           string `json:"mode"`
	Active         bool   `json:"active"`
	CleanupPending bool   `json:"cleanup_pending,omitempty"`
}

func (s *Server) sessionWorktreeRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/sessions/{id}/worktree", s.sessionWorktree)
	mux.HandleFunc("GET /v1/sessions/{id}/worktree/diff", s.sessionWorktreeDiff)
	mux.HandleFunc("POST /v1/sessions/{id}/worktree", s.changeSessionWorktree)
}

func (s *Server) workspaceView(ctx context.Context, session storage.Session) (sessionWorkspaceView, error) {
	out := sessionWorkspaceView{Mode: "shared"}
	if session.Worktree == nil {
		if s.Manager.Worktree {
			out.Mode = "per_run"
		}
		return out, nil
	}
	info, err := s.Manager.SessionBinding(session)
	if err != nil {
		return out, err
	}
	out.Mode, out.SessionWorktree = "isolated", session.Worktree
	id, err := snapshot.WorkspaceIDForPath(info.Path)
	if err != nil {
		return out, err
	}
	out.Active, err = s.Manager.Store.WorkspaceActive(ctx, id)
	if err != nil {
		return out, err
	}
	if session.Worktree.Closed() {
		out.CleanupPending, err = worktree.CleanupPending(ctx, s.Manager.Workspace, info)
	} else if !out.Active {
		unlock, lockErr := worktree.LockCheckout(info.Path, false)
		if domain.IsCode(lockErr, domain.CodeConflict) {
			out.Active = true
		} else if lockErr != nil {
			return out, lockErr
		} else {
			unlock()
		}
	}
	return out, err
}

func (s *Server) sessionWorktree(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	session, err := s.Manager.Store.GetSession(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	view, err := s.workspaceView(r.Context(), session)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) sessionWorktreeDiff(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	session, err := s.Manager.Store.GetSession(ctx, r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	info, err := s.Manager.SessionBinding(session)
	if err != nil {
		writeErr(w, err)
		return
	}
	unlock, err := worktree.LockCheckout(info.Path, false)
	if err != nil {
		writeErr(w, err)
		return
	}
	defer unlock()
	if session.Worktree.Closed() || worktree.CheckRetained(ctx, s.Manager.Workspace, info) != nil {
		writeErr(w, domain.E(domain.CodeConflict, "工作树已关闭或绑定已改变"))
		return
	}
	diff, err := worktree.Summarize(ctx, info)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, diff)
}

func (s *Server) changeSessionWorktree(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var body struct {
		Action  string `json:"action"`
		Confirm bool   `json:"confirm"`
	}
	if err := decode(r, &body); err != nil {
		writeErr(w, err)
		return
	}
	if body.Action != "retain" && body.Action != "discard" && body.Action != "merge" {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "请选择工作树操作"))
		return
	}
	if body.Action != "retain" && !body.Confirm {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "请明确确认工作树操作"))
		return
	}
	finish, err := s.Manager.BeginWorkspaceOperation()
	if err != nil {
		writeErr(w, err)
		return
	}
	defer finish()
	rearm := s.holdOpen(w)
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Minute)
	defer cancel()
	err = s.applySessionWorktree(ctx, r.PathValue("id"), body.Action)
	rearm()
	if err != nil {
		writeErr(w, err)
		return
	}
	s.sessionWorktree(w, r)
}

func (s *Server) applySessionWorktree(ctx context.Context, id, action string) error {
	m := s.Manager
	session, err := m.Store.GetSession(ctx, id)
	if err != nil {
		return err
	}
	info, err := m.SessionBinding(session)
	if err != nil {
		return err
	}
	unlock, err := worktree.LockCheckout(info.Path, true)
	if err != nil {
		return err
	}
	defer unlock()
	session, err = m.Store.GetSession(ctx, id)
	if err != nil {
		return err
	}
	if err := m.WorkspaceIdle(ctx, info.Path); err != nil {
		return err
	}
	if session.Worktree.Closed() {
		if action == "discard" {
			// A repeated cleanup must not delete a replacement checkout after a
			// completed decision. Verify any surviving physical binding again.
			if actual, exists, err := worktree.Lookup(ctx, m.Workspace, info.RunID); err != nil || (exists && (actual != info || worktree.CheckRetained(ctx, m.Workspace, info) != nil)) {
				return domain.E(domain.CodeConflict, "工作树绑定已改变，无法清理")
			}
			return worktree.Remove(ctx, m.Workspace, info)
		}
		return domain.E(domain.CodeConflict, "此工作树已结束")
	}
	if err := worktree.CheckRetained(ctx, m.Workspace, info); err != nil {
		return domain.E(domain.CodeConflict, "工作树已移除或绑定已改变")
	}
	switch action {
	case "retain":
		return m.Store.SetSessionWorktreeState(ctx, id, "retained")
	case "discard":
		// Record the explicit decision first. A crash during cleanup can then
		// only leave a closed checkout with cleanup pending.
		if err := m.Store.SetSessionWorktreeState(ctx, id, "discarded"); err != nil {
			return err
		}
		return worktree.Remove(ctx, m.Workspace, info)
	}
	rootUnlock, err := worktree.LockCheckout(m.Workspace, true)
	if err != nil {
		return err
	}
	defer rootUnlock()
	if err := m.WorkspaceIdle(ctx, m.Workspace); err != nil {
		return err
	}
	opts := s.WorktreeMerge
	if opts.Test == nil {
		return domain.E(domain.CodeConflict, "合并测试门禁未配置")
	}
	test := opts.Test
	opts.Test = func(ctx context.Context, path string) error {
		err := test(ctx, path)
		result := "合并测试通过"
		if err != nil {
			result = "合并测试失败"
		}
		return errors.Join(err, m.Store.SetSessionWorktreeTest(ctx, id, result))
	}
	opts.Record = func(ctx context.Context) error { return m.Store.SetSessionWorktreeState(ctx, id, "merged") }
	if err := worktree.Merge(ctx, m.Workspace, info, opts); err != nil {
		return domain.E(domain.CodeConflict, "合并未完成："+err.Error())
	}
	return nil
}
