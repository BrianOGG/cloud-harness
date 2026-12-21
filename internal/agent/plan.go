package agent

import (
	"context"
	"strings"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

// planToolRegistry is the run's model-facing registry in plan mode. A nil
// registry selects the normal tool catalog. The shared broker stays untouched.
type planToolRegistry map[string]bool

func (m *Manager) registerPlanTools() planToolRegistry {
	registry := make(planToolRegistry)
	if m.Broker == nil {
		return registry
	}
	for _, spec := range m.Broker.Descriptors() {
		if isBotTool(spec.Name) {
			continue
		}
		switch spec.Name {
		// Existing permission metadata treats these as readonly. They can
		// still execute commands, start runs, or replace a run's plan.
		case "run_command", domain.ToolExecuteProgram, domain.ToolDelegateTask, domain.ToolUpdatePlan, GoalToolGet, GoalToolUpdate:
			continue
		}
		if fact, ok := m.Broker.Lookup(spec.Name); ok && !sideEffectTool(fact) {
			registry[spec.Name] = true
		}
	}
	return registry
}

func (r planToolRegistry) unknown(name string) *domain.Error {
	if r != nil && !r[name] {
		return domain.E(domain.CodeToolError, "unknown tool "+name)
	}
	return nil
}

// Pair the registry's unknown-tool error with a call rejected before dispatch.
func (r planToolRegistry) markUnknownTools(batch *domain.Batch) {
	for i := range batch.Invocations {
		inv := &batch.Invocations[i]
		if inv.Status == domain.InvDenied {
			if err := r.unknown(inv.Name); err != nil {
				inv.Result = &domain.CallResult{Error: err.WithRef(inv.ProviderCallID)}
			}
		}
	}
}

type approvedPlan struct {
	text      string
	sensitive bool
}

func (m *Manager) approvedPlan(ctx context.Context, session storage.Session, id string) (approvedPlan, error) {
	run, err := m.Store.GetRun(ctx, id)
	if err != nil {
		return approvedPlan{}, err
	}
	if run.SessionID != session.ID || run.ParentRunID != "" || !run.PlanMode || run.Status != domain.RunCompleted || strings.TrimSpace(run.FinalAnswer) == "" {
		return approvedPlan{}, domain.E(domain.CodeInvalidArgument, "请选择本对话中已完成的只读计划")
	}
	if run.ProjectID != "" {
		root := m.sessionWorkspacePath(session)
		if session.Worktree != nil || m.Worktree {
			root = m.Workspace
		}
		if root == "" {
			return approvedPlan{}, domain.E(domain.CodeConflict, "此计划所属的工作区已改变")
		}
		project, err := memoryProjectID(ctx, root)
		if err != nil || project != run.ProjectID {
			return approvedPlan{}, domain.E(domain.CodeConflict, "此计划所属的工作区已改变")
		}
	}
	snap, err := m.loadCheckpoint(ctx, run.ID)
	if err != nil && !domain.IsCode(err, domain.CodeNotFound) {
		return approvedPlan{}, err
	}
	// Older plans without a checkpoint cannot establish that their content
	// is safe for egress. Keep the normal sensitive-read tool restrictions.
	return approvedPlan{text: run.FinalAnswer, sensitive: snap.SensitiveRead || err != nil}, nil
}
