package agent

import (
	"os"
	"path/filepath"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/pathutil"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/internal/tools"
)

// canonicalWorkspacePath is the identity used for workspace comparisons. The
// manager keeps its historical lexical path for execution unless a session
// actually selects another directory.
func canonicalWorkspacePath(path string) string {
	if path == "" {
		return ""
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	if resolved, err := pathutil.EvalPath(abs); err == nil {
		return resolved
	}
	return filepath.Clean(abs)
}

func sameWorkspacePath(a, b string) bool {
	return canonicalWorkspacePath(a) == canonicalWorkspacePath(b)
}

func (m *Manager) defaultWorkspacePath() string {
	return canonicalWorkspacePath(m.Workspace)
}

// sessionWorkspacePath is the durable session root, with the pre-migration
// NULL fallback required for old rows.
func (m *Manager) sessionWorkspacePath(session storage.Session) string {
	if session.WorkspacePath != "" {
		return session.WorkspacePath
	}
	return m.defaultWorkspacePath()
}

func workspaceMissingError(path string) *domain.Error {
	return domain.E(domain.CodeConflict, "工作区目录不存在："+path)
}

func requireWorkspaceDirectory(path string) error {
	if path == "" {
		return nil
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return workspaceMissingError(path)
	}
	return nil
}

// bindSessionWorkspace copies the session's immutable execution root onto a
// new root run. Per-run worktrees remain tied to the server's Git root, so a
// non-default session directory is incompatible with that mode.
func (m *Manager) bindSessionWorkspace(run *storage.Run, session storage.Session) error {
	if session.Worktree != nil {
		return nil
	}
	root := session.WorkspacePath
	unboundSession := root == ""
	if unboundSession {
		// An unbound session can still be used from another directory, but
		// each new run must capture the directory it actually executes in so a
		// later resume does not silently inherit the resuming process directory.
		root = m.defaultWorkspacePath()
		if root == "" {
			return nil
		}
		if info, err := os.Stat(root); err != nil || !info.IsDir() {
			// Preserve the historical behavior of tests and text-only embedders
			// that use a not-yet-created or otherwise unavailable default root.
			return nil
		}
	} else if err := requireWorkspaceDirectory(root); err != nil {
		return err
	}
	run.WorkspacePath = root
	if m.Worktree && !sameWorkspacePath(root, m.Workspace) {
		return domain.E(domain.CodeConflict, "每次运行独立工作树模式与服务 Git 根绑定，不能选择其他工作区目录")
	}
	return nil
}

// scopedWorkspaceManager copies process configuration while binding local
// tools, policy, hooks, project instructions, memories and snapshots to root.
// control is non-empty only for isolated session worktrees, whose approved
// control files intentionally remain in the original project.
func (m *Manager) scopedWorkspaceManager(root, control string) (*Manager, error) {
	if root == "" || sameWorkspacePath(root, m.Workspace) {
		return m, nil
	}
	scoped := &Manager{
		Bot:   m.Bot,
		Store: m.Store, Provider: m.Provider, ProviderResolver: m.ProviderResolver, OwnerID: m.OwnerID, Now: m.Now,
		Notifier: m.Notifier, ApprovalBaseURL: m.ApprovalBaseURL,
		LeaseFor: m.LeaseFor, InitialBudget: m.InitialBudget, UseBudget: m.UseBudget,
		MaxRunTokens: m.MaxRunTokens, MaxRunCostUSD: m.MaxRunCostUSD, RuntimeLimits: m.RuntimeLimits,
		System: m.System, Model: m.Model, ModelPrices: m.ModelPrices, ToolDigest: m.ToolDigest,
		Browser: m.Browser, Workspace: root, controlWorkspace: control,
		DisableRepoMap: m.DisableRepoMap, DisableSnapshots: m.DisableSnapshots,
		Grants: append([]domain.Grant(nil), m.Grants...), CrashOnTool: m.CrashOnTool,
		SkipPlanner: m.SkipPlanner, ForcePlanner: m.ForcePlanner, ContextTokenLimit: m.ContextTokenLimit,
		AutoCompactTurns: m.AutoCompactTurns, AutoCompactTokens: m.AutoCompactTokens, DisableAutoCompact: m.DisableAutoCompact,
		Summarizer: m.Summarizer, Reflector: m.Reflector, EnableAutoMemory: m.EnableAutoMemory,
		Depth: m.Depth, AllowedTools: append([]string(nil), m.AllowedTools...),
		definitionToolLimit: m.definitionToolLimit, failOnToolBudget: m.failOnToolBudget,
		childModelOverride: m.childModelOverride,
		cancelOwner:        m, Stream: m.Stream,
	}
	if m.Broker != nil {
		broker, err := m.Broker.ForkWorkspace(root, "retrieve_resource", "retrieve_history", domain.ToolSaveMemory,
			domain.ToolPoll, domain.ToolExecuteProgram, domain.ToolDelegateTask, tools.LoadSkillName, GoalToolGet, GoalToolUpdate)
		if err != nil {
			return nil, err
		}
		scoped.Broker = broker
	}
	return scoped, nil
}

// workspaceManagerForRun reapplies the durable execution root after an
// approval wait or process restart. A worktree binding has precedence because
// it is more specific than the session directory copied onto the run.
func (m *Manager) workspaceManagerForRun(run storage.Run) (*Manager, error) {
	if run.WorktreePath != "" {
		return m.worktreeManager(run)
	}
	root := run.WorkspacePath
	if root == "" {
		return m, nil
	}
	if err := requireWorkspaceDirectory(root); err != nil {
		return nil, err
	}
	return m.scopedWorkspaceManager(root, "")
}
