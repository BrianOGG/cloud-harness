package agent

import (
	"context"
	"errors"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/internal/trace"
	"github.com/BrianOGG/cloud-harness/internal/worktree"
)

func (m *Manager) prepareWorktree(ctx context.Context, run *storage.Run, session storage.Session) (*Manager, error) {
	if w := session.Worktree; w != nil {
		info, err := m.SessionBinding(session)
		if err != nil {
			return nil, err
		}
		if err := worktree.CheckRetained(ctx, m.Workspace, info); err != nil {
			return nil, domain.E(domain.CodeConflict, "会话工作树已移除或绑定已改变")
		}
		run.WorktreePath, run.WorktreeBranch, run.WorktreeBaseSHA = w.Path, w.Branch, w.BaseSHA
		return m.worktreeManager(*run)
	}
	if !m.Worktree {
		return m.scopedWorkspaceManager(run.WorkspacePath, "")
	}
	info, err := worktree.Create(ctx, m.Workspace, run.ID)
	if err != nil {
		return nil, err
	}
	run.WorktreeBaseSHA, run.WorktreeBranch, run.WorktreePath = info.BaseSHA, info.Branch, info.Path
	return m.worktreeManager(*run)
}

// A run's persisted workspace binding also applies after an approval or a
// process restart. The manager and broker are scoped, while Store is shared.
// Copy configuration explicitly: Manager contains mutexes that must not copy.
func (m *Manager) worktreeManager(run storage.Run) (*Manager, error) {
	if run.WorktreePath == "" {
		return m, nil
	}
	control := ""
	if run.WorktreeOwner() == run.SessionID {
		control = m.Workspace
	}
	return m.scopedWorkspaceManager(run.WorktreePath, control)
}

func (m *Manager) finishWorktreeExecution(ctx context.Context, run storage.Run, result *storage.Run, runErr *error) {
	if run.WorktreePath == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	current, err := m.Store.GetRun(ctx, run.ID)
	if err != nil {
		*runErr = errors.Join(*runErr, err)
		return
	}
	if *runErr != nil && !domain.IsCode(*runErr, domain.CodeLease) && current.Status == domain.RunRunning {
		event := domain.EventFatal
		if errors.Is(*runErr, context.Canceled) || errors.Is(*runErr, context.DeadlineExceeded) {
			event = domain.EventCancel
		}
		current, err = m.finish(ctx, current, event, "", asDomain(*runErr))
		if err != nil {
			*runErr = errors.Join(*runErr, err)
			return
		}
		*result = current
	}
	if domain.TerminalRun(current.Status) {
		*runErr = errors.Join(*runErr, m.summarizeWorktree(ctx, current))
	}
}

func (m *Manager) summarizeWorktree(ctx context.Context, run storage.Run) error {
	if run.WorktreePath == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	events, err := m.Store.ListEvents(ctx, run.ID, 0)
	if err != nil {
		return err
	}
	for _, event := range events {
		if event.Type == "worktree.summary" {
			return nil
		}
	}
	if err := m.recordTerminalTests(ctx, run); err != nil {
		return err
	}
	summary, diffErr := worktree.Summarize(ctx, worktree.Info{
		RunID: run.ID, BaseSHA: run.WorktreeBaseSHA, Branch: run.WorktreeBranch, Path: run.WorktreePath,
	})
	if diffErr != nil {
		summary.Error = diffErr.Error()
	}
	event, err := trace.Persistent(run.ID, "worktree.summary", summary, m.now())
	if err != nil {
		return err
	}
	// The stable event id also deduplicates a cancellation racing a resumed
	// execution, without a process-local lock or a second persistence surface.
	event.ID = "evt_worktree_summary_" + run.ID
	if _, err = m.Store.AppendEvent(ctx, event); err != nil {
		if events, readErr := m.Store.ListEvents(ctx, run.ID, 0); readErr == nil {
			for _, existing := range events {
				if existing.ID == event.ID {
					return nil
				}
			}
		}
	}
	return errors.Join(diffErr, err)
}
