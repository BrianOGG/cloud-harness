package agent

import (
	"context"
	"errors"
	"log"
	"path/filepath"
	"slices"
	"time"

	contextpkg "github.com/BrianOGG/cloud-harness/internal/context"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/hooks"
	"github.com/BrianOGG/cloud-harness/internal/provider"
	workspacesnapshot "github.com/BrianOGG/cloud-harness/internal/snapshot"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/internal/worktree"
)

// The transaction commits the user messages and the checkpoint containing
// them together. A resumed run can never lose or double-inject a consumed item.
func (m *Manager) applySteering(ctx context.Context, run storage.Run, lease int64, messages *[]provider.Message, st *loopState) (bool, error) {
	applied := false
	for {
		item, err := m.Store.NextSteering(ctx, run)
		if err != nil || item == nil {
			return applied, err
		}
		if err := m.Store.RequireLease(ctx, run.ID, m.owner(), lease, m.now()); err != nil {
			return applied, err
		}
		if st == nil || st.hooks == nil || st.hooks.Config == nil {
			return applied, errors.New("missing run hooks for steering")
		}
		// The loop heartbeats during the hook. Run it outside the transaction:
		// the hook recorder writes audit events and the user can still edit.
		var rejection *domain.Error
		if err := m.lifecycleHook(ctx, run, st.hooks, hooks.Input{Point: hooks.UserPromptSubmit, Prompt: item.Content}); err != nil {
			if !domain.IsCode(err, "hook_blocked") {
				return applied, err
			}
			rejection = asDomain(err)
		}
		var next []provider.Message
		committed, err := m.Store.ConsumeSteering(ctx, run, m.owner(), lease, m.now(), *item, rejection, func() ([]byte, error) {
			next = append(slices.Clone(*messages), provider.Message{
				Role:    "user",
				Content: item.Content,
				TimeTag: contextpkg.FormatMessageTimeTag(m.now(), run.CreatedAt),
			})
			return marshalCheckpoint(next, nil, "", st)
		})
		if err != nil {
			return applied, err
		}
		if committed && rejection == nil {
			*messages = next
			applied = true
		}
		// A concurrent edit or cancellation invalidates this decision. Read the
		// current queue head before moving past the model boundary.
	}
}

func (m *Manager) followUpScope() (string, error) {
	if m.Workspace == "" {
		return "", nil
	}
	return workspacesnapshot.WorkspaceIDForPath(m.Workspace)
}

func (m *Manager) followUpScopeForSession(session storage.Session) (string, error) {
	root := m.sessionWorkspacePath(session)
	if root == "" {
		return "", nil
	}
	return workspacesnapshot.WorkspaceIDForPath(root)
}

func (m *Manager) SubmitFollowUp(ctx context.Context, f storage.FollowUp) (storage.FollowUp, error) {
	run, err := m.Store.GetRun(ctx, f.RunID)
	if err != nil {
		return f, err
	}
	if run.SessionID != f.SessionID || run.ParentRunID != "" || m.Depth != 0 {
		return f, domain.E(domain.CodeNotFound, "未找到此会话中的主运行")
	}
	session, err := m.Store.GetSession(ctx, f.SessionID)
	if err != nil {
		return f, err
	}
	scope, err := m.followUpScopeForSession(session)
	if err != nil {
		return f, err
	}
	sourceScope := run.WorkspaceID
	if run.WorktreePath != "" {
		root := filepath.Dir(filepath.Dir(filepath.Dir(run.WorktreePath)))
		if filepath.Join(root, ".cloud-harness", "worktrees", run.WorktreeOwner()) != run.WorktreePath {
			return f, domain.E(domain.CodeConflict, "工作区不匹配")
		}
		sourceScope, err = workspacesnapshot.WorkspaceIDForPath(root)
		if err != nil {
			return f, err
		}
	}
	if sourceScope != scope || (run.WorktreeOwner() != run.SessionID && (run.WorktreePath != "") != m.Worktree) {
		return f, domain.E(domain.CodeConflict, "工作区或隔离模式已变化")
	}
	f, err = m.Store.SubmitFollowUp(ctx, f, scope, m.Worktree)
	if err == nil {
		m.WakeQueues()
	}
	return f, err
}

func (m *Manager) prepareRootWorkspace(ctx context.Context, run *storage.Run, session storage.Session, claim *storage.FollowUpClaim) (*Manager, error) {
	if err := m.bindSessionWorkspace(run, session); err != nil {
		return nil, err
	}
	if claim != nil {
		run.ID = claim.ReservedRunID
		if m.Worktree && session.Worktree == nil {
			// Creating the worktree precedes the database commit. It can already
			// exist after a crash or a competing session run temporarily taking priority.
			info, ok, err := worktree.Lookup(ctx, m.Workspace, run.ID)
			if err != nil {
				return nil, err
			}
			if ok {
				if info.Branch != "cloud-harness/"+run.ID {
					return nil, domain.E(domain.CodeConflict, "排队任务的隔离分支已变化")
				}
				run.WorktreePath, run.WorktreeBranch, run.WorktreeBaseSHA = info.Path, info.Branch, info.BaseSHA
				return m.worktreeManager(*run)
			}
		}
	}
	return m.prepareWorktree(ctx, run, session)
}

// RunFollowUpQueue is owned by the HTTP server lifecycle. No browser or open
// event stream is needed. The claim expires if the process exits before commit.
func (m *Manager) RunFollowUpQueue(ctx context.Context, validateModel func(RunOptions) error) {
	timer := time.NewTicker(queueFallback)
	defer timer.Stop()
	for ctx.Err() == nil {
		if _, err := m.dispatchNext(ctx, validateModel); err != nil && ctx.Err() == nil {
			log.Printf("follow-up queue: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-m.followUpWake.wait():
		case <-timer.C:
		}
	}
}

func (m *Manager) dispatchNext(ctx context.Context, validateModel func(RunOptions) error) (*Execution, error) {
	now := m.now()
	scope, err := m.followUpScope()
	if err != nil {
		return nil, err
	}
	if !m.Worktree {
		// Sessions now carry their own immutable directory. An empty scope is
		// the store's multi-root wildcard for ordinary (non-per-run) rows.
		scope = ""
	}
	claim, err := m.Store.ClaimNextTurn(ctx, scope, m.Worktree, now, now.Add(m.leaseFor()))
	if err != nil || claim == nil {
		return nil, err
	}
	snap, err := m.loadCheckpoint(ctx, claim.RunID)
	var exec *Execution
	if err == nil {
		opts := RunOptions{queued: claim, Plan: snap.PlanMode, ModelID: snap.ModelID, Model: snap.Model, FallbackModel: snap.FallbackModel, ProviderID: snap.ProviderID, ApprovalMode: snap.ApprovalMode, ReasoningEffort: snap.ReasoningEffort}
		// A later reduction in the user's session permissions takes effect on
		// the new turn. A later increase cannot elevate queued work.
		opts.ApprovalMode = lessPermissiveMode(opts.ApprovalMode, claim.SessionApprovalMode)
		if validateModel != nil {
			err = validateModel(opts)
		}
		if err == nil {
			exec, err = m.StartMessage(ctx, claim.SessionID, claim.Content, opts)
		}
	}
	if err == nil {
		return exec, nil
	}
	status, detail := "pending", ""
	if domain.IsCode(err, domain.CodeProviderConfig) || domain.IsCode(err, domain.CodeInvalidArgument) || domain.IsCode(err, domain.CodeNotFound) {
		status, detail = "failed", "无法使用原运行的配置启动此消息"
	}
	return nil, errors.Join(err, m.Store.ReleaseNextTurn(ctx, *claim, status, detail))
}

func lessPermissiveMode(source, current string) string {
	// Missing historical values use the runtime's default ask mode.
	rank := map[string]int{"ask": 0, "safe": 1, "workspace-write": 2, "full-auto": 3}
	if _, ok := rank[source]; !ok {
		source = "ask"
	}
	if _, ok := rank[current]; !ok {
		current = "ask"
	}
	if rank[current] < rank[source] {
		return current
	}
	return source
}
