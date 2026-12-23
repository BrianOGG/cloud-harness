package agent

import (
	"context"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/provider"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/internal/tools"
)

// requireRunDuration checks the persisted budget immediately before new work.
// The wall clock starts at Run.CreatedAt and includes WAITING time; extending a
// budget raises the limit but never changes CreatedAt or resets usage. Terminal
// runs are not blocked so post-completion summary jobs can finish.
func (m *Manager) requireRunDuration(ctx context.Context, runID string) error {
	if m == nil || m.Store == nil || runID == "" {
		return nil
	}
	run, err := m.Store.GetRun(ctx, runID)
	if err != nil {
		// Lightweight gate/execute tests and pre-creation probes may not have a
		// persisted run yet. The normal lease/charge path remains authoritative
		// for that condition; it is not evidence of a duration deadline.
		if domain.IsCode(err, domain.CodeNotFound) {
			return nil
		}
		return err
	}
	if domain.TerminalRun(run.Status) {
		return nil
	}
	now := m.now()
	if run.ParentRunID != "" {
		parent, err := m.Store.GetRun(ctx, run.ParentRunID)
		if err != nil {
			return err
		}
		if domain.TerminalRun(parent.Status) {
			return domain.E(domain.CodeCancelled, "parent run is no longer active").WithRef(parent.ID)
		}
		if err := parent.Budget.DurationErr(parent.CreatedAt, now); err != nil {
			return asDomain(err).WithRef(parent.ID)
		}
	}
	if err := run.Budget.DurationErr(run.CreatedAt, now); err != nil {
		return asDomain(err).WithRef(run.ID)
	}
	return nil
}

// withRunDurationGuard binds the persisted duration check to every broker
// dispatch in this execution, including nested poll and program tool calls.
func (m *Manager) withRunDurationGuard(ctx context.Context, runID string) context.Context {
	base := ctx
	return tools.WithExecutionGuard(ctx, func() error {
		return m.requireRunDuration(base, runID)
	})
}

// completeRunModel is the single preflight for run-scoped provider calls. An
// already-started call may return after the deadline; the next boundary waits.
func (m *Manager) completeRunModel(ctx context.Context, runID string, model provider.Provider, req provider.Request) (domain.ModelResponse, error) {
	if model == nil {
		return domain.ModelResponse{}, domain.E(domain.CodeProviderConfig, "no provider configured")
	}
	if err := m.requireRunDuration(ctx, runID); err != nil {
		return domain.ModelResponse{}, err
	}
	if err := m.limitGoalRequest(ctx, runID, model, &req); err != nil {
		return domain.ModelResponse{}, err
	}
	return model.Complete(ctx, req)
}

func isDurationBudgetErr(err error) bool {
	de := asDomain(err)
	return de != nil && de.Code == domain.CodeBudget && de.LimitKind == domain.LimitDuration
}

func batchDurationBudgetError(batch domain.Batch) error {
	for _, inv := range batch.Invocations {
		if inv.Result != nil && isDurationBudgetErr(inv.Result.Error) {
			return inv.Result.Error
		}
	}
	return nil
}

// waitForDurationBudget checkpoints the last self-contained message state. A
// tool-phase wait drops the just-proposed continuation: no tool result exists
// for it yet, and replaying that continuation would leave an unpaired call.
func (m *Manager) waitForDurationBudget(ctx context.Context, run storage.Run, cause error, messages []provider.Message, continuation []domain.ResponseItem, contProvider string, st *loopState) (storage.Run, error) {
	reason := asDomain(cause)
	if run.ParentRunID != "" && reason.Ref == run.ParentRunID {
		// Extending this child cannot move its parent's deadline. Settle
		// the delegation so the parent can present its own budget wait.
		return m.finish(context.WithoutCancel(ctx), run, domain.EventFatal, "", reason)
	}
	return m.finishWithCheckpoint(context.WithoutCancel(ctx), run, domain.EventBudgetExhausted, "", asDomain(cause).WithRef(run.ID), messages, continuation, contProvider, st)
}
