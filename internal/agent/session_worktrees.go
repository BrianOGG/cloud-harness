package agent

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/hooks"
	"github.com/BrianOGG/cloud-harness/internal/security"
	workspacesnapshot "github.com/BrianOGG/cloud-harness/internal/snapshot"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/internal/worktree"
)

func (m *Manager) CreateIsolatedSession(ctx context.Context) (storage.Session, error) {
	if m.Workspace == "" {
		return storage.Session{}, domain.E(domain.CodeConflict, "服务未绑定工作区")
	}
	unlock, err := worktree.LockCheckout(m.Workspace, false)
	if err != nil {
		return storage.Session{}, err
	}
	defer unlock()
	now := m.now()
	s := storage.Session{ID: domain.NewID("ses_"), CreatedAt: now, UpdatedAt: now}
	info, err := worktree.Create(ctx, m.Workspace, s.ID)
	if err != nil {
		return storage.Session{}, domain.E(domain.CodeConflict, "无法创建隔离工作树："+err.Error())
	}
	s.Worktree = &storage.SessionWorktree{BaseSHA: info.BaseSHA, Branch: info.Branch, Path: info.Path, State: "ready"}
	if err := m.Store.CreateSession(ctx, s); err != nil {
		// Only reclaim the checkout we just allocated when the transaction is
		// known not to have committed.
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if _, readErr := m.Store.GetSession(cleanup, s.ID); domain.IsCode(readErr, domain.CodeNotFound) {
			err = errors.Join(err, worktree.Remove(cleanup, m.Workspace, info))
		}
		return storage.Session{}, err
	}
	return s, nil
}

// IsolateTaskSession binds the claimed GitHub work session before its first run.
func (m *Manager) IsolateTaskSession(ctx context.Context, id string) error {
	unlock, err := worktree.LockCheckout(m.Workspace, true)
	if err != nil {
		return err
	}
	defer unlock()
	session, err := m.Store.GetSession(ctx, id)
	if err != nil {
		return err
	}
	if session.Worktree != nil {
		info, err := m.SessionBinding(session)
		if err != nil {
			return err
		}
		if session.Worktree.Closed() {
			return domain.E(domain.CodeConflict, "此工作树已结束")
		}
		return worktree.CheckRetained(ctx, m.Workspace, info)
	}
	info, exists, err := worktree.Lookup(ctx, m.Workspace, id)
	if err != nil {
		return err
	}
	if !exists {
		info, err = worktree.Create(ctx, m.Workspace, id)
		if err != nil {
			return domain.E(domain.CodeConflict, "无法为 Issue 创建隔离工作树："+err.Error())
		}
	}
	if err := worktree.CheckRetained(ctx, m.Workspace, info); err != nil {
		return err
	}
	return m.Store.BindNewSessionWorktree(ctx, id, storage.SessionWorktree{Path: info.Path, BaseSHA: info.BaseSHA, Branch: info.Branch, State: "ready"})
}

// SessionBinding validates even closed records against the server workspace
// before a status read or cleanup may disclose or access their paths.
func (m *Manager) SessionBinding(s storage.Session) (worktree.Info, error) {
	w := s.Worktree
	root, err := filepath.Abs(m.Workspace)
	if err != nil {
		return worktree.Info{}, err
	}
	if w == nil || m.Workspace == "" || w.Path != filepath.Join(root, ".cloud-harness", "worktrees", s.ID) || w.Branch != "cloud-harness/"+s.ID {
		return worktree.Info{}, domain.E(domain.CodeConflict, "会话未绑定当前工作区")
	}
	return worktree.Info{RunID: s.ID, BaseSHA: w.BaseSHA, Branch: w.Branch, Path: w.Path}, nil
}

func (m *Manager) WorkspaceIdle(ctx context.Context, path string) error {
	id, err := workspacesnapshot.WorkspaceIDForPath(path)
	if err != nil {
		return err
	}
	active, err := m.Store.WorkspaceActive(ctx, id)
	if err != nil {
		return err
	}
	if active {
		return domain.E(domain.CodeConflict, "工作区有进行中或等待中的运行")
	}
	return nil
}

func (m *Manager) lockSessionTurn(ctx context.Context, s storage.Session) (func(), error) {
	if s.Worktree == nil {
		// The bounded conflict resolver executes under the merge coordinator’s lock.
		if m.Depth > 0 {
			return func() {}, nil
		}
		root := m.sessionWorkspacePath(s)
		if s.WorkspacePath != "" {
			if err := requireWorkspaceDirectory(root); err != nil {
				return nil, err
			}
		}
		return worktree.LockCheckout(root, false)
	}
	info, err := m.SessionBinding(s)
	if err != nil {
		return nil, err
	}
	unlock, err := worktree.LockCheckout(info.Path, true)
	if err != nil {
		return nil, err
	}
	current, err := m.Store.GetSession(ctx, s.ID)
	if err == nil && (current.Worktree == nil || current.Worktree.Closed()) {
		err = domain.E(domain.CodeConflict, "此工作树已结束，请新建对话")
	}
	if err == nil {
		err = m.WorkspaceIdle(ctx, info.Path)
	}
	if err != nil {
		unlock()
		return nil, err
	}
	return unlock, nil
}

func (m *Manager) resumeWorkspace(ctx context.Context, run storage.Run) (func(), error) {
	if run.WorktreeOwner() != run.SessionID {
		if run.WorktreePath != "" {
			return worktree.LockCheckout(m.Workspace, false)
		}
		root := run.WorkspacePath
		if root == "" {
			root = m.defaultWorkspacePath()
		} else if err := requireWorkspaceDirectory(root); err != nil {
			return nil, err
		}
		return worktree.LockCheckout(root, false)
	}
	info, err := m.SessionRunBinding(ctx, run)
	if err != nil {
		return nil, err
	}
	unlock, err := worktree.LockCheckout(info.Path, true)
	if err != nil {
		return nil, err
	}
	if err := worktree.CheckRetained(ctx, m.Workspace, info); err != nil {
		unlock()
		return nil, domain.E(domain.CodeConflict, "运行工作树已移除或绑定已改变")
	}
	return unlock, nil
}

// SessionRunBinding verifies the run references its session's current checkout.
func (m *Manager) SessionRunBinding(ctx context.Context, run storage.Run) (worktree.Info, error) {
	s, err := m.Store.GetSession(ctx, run.SessionID)
	if err != nil {
		return worktree.Info{}, err
	}
	info, err := m.SessionBinding(s)
	if err != nil {
		return worktree.Info{}, err
	}
	if s.Worktree.Closed() || run.WorktreePath != info.Path || run.WorktreeBaseSHA != info.BaseSHA || run.WorktreeBranch != info.Branch {
		return worktree.Info{}, domain.E(domain.CodeConflict, "运行工作树绑定已改变")
	}
	return info, nil
}

// Isolation moves execution and relative resources into the checkout; the
// approved policy/hooks still come from the configured project's control files.
func (m *Manager) loadPolicy() (*security.Policy, error) {
	if m.controlWorkspace == "" {
		return security.LoadPolicy(m.Workspace)
	}
	return security.LoadCheckoutPolicy(m.controlWorkspace, m.Workspace)
}
func (m *Manager) loadHooks() (*hooks.Config, error) {
	if m.controlWorkspace == "" {
		return hooks.Load(m.Workspace)
	}
	h, err := hooks.Load(m.controlWorkspace)
	if err == nil {
		h.Workspace = m.Workspace
	}
	return h, err
}

var testCommand = regexp.MustCompile(`^(go test|cargo test|npm test|npm run test|pnpm test|yarn test|pytest|python -m pytest)( [a-zA-Z0-9_./:=@-]+)*$`)

// Report an actual process exit code only. Shell pipelines, cancelled calls
// and model-authored summaries are not evidence that a test suite passed.
func (m *Manager) recordTerminalTests(ctx context.Context, run storage.Run) error {
	if run.WorktreeOwner() != run.SessionID {
		return nil
	}
	batches, err := m.Store.LoadBatches(ctx, run.ID)
	if err != nil {
		return err
	}
	result := ""
	for _, batch := range batches {
		for _, inv := range batch.Invocations {
			if inv.Name != "run_command" || !inv.Dispatched || inv.Result == nil {
				continue
			}
			cmd := strings.TrimSpace(jsonString(inv.Arguments, "command"))
			if !testCommand.MatchString(cmd) {
				continue
			}
			var data struct {
				ExitCode *int `json:"exit_code"`
			}
			if json.Unmarshal(inv.Result.Data, &data) != nil || data.ExitCode == nil || *data.ExitCode < 0 {
				continue
			}
			if *data.ExitCode == 0 {
				result = "上次测试通过"
			} else {
				result = "上次测试失败"
			}
		}
	}
	if result == "" {
		return nil
	}
	return m.Store.SetSessionWorktreeTest(ctx, run.SessionID, result)
}
