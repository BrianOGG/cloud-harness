package agent

import (
	"context"
	"sync"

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
	if check, ok := ctx.Value(runDurationCheckerKey{}).(runDurationChecker); ok && check.runID == runID {
		return check.check()
	}
	return m.requireRunDurationUncached(ctx, runID)
}

func (m *Manager) requireRunDurationUncached(ctx context.Context, runID string) error {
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
	if err := run.Budget.DurationErr(run.CreatedAt, m.now()); err != nil {
		return asDomain(err).WithRef(run.ID)
	}
	return nil
}

type runDurationCheckerKey struct{}

type runDurationChecker struct {
	runID string
	check func() error
}

// withRunDurationGuard binds the duration check to every broker dispatch in
// this execution, including nested poll and program tool calls. CreatedAt and
// the configured limit are immutable while the run is executing; duration can
// only be extended before a waiting run resumes, which creates a fresh
// execution context. Caching those two fields keeps the hard boundary exact
// without adding one serialized SQLite read to every tool invocation.
func (m *Manager) withRunDurationGuard(ctx context.Context, runID string) context.Context {
	if m == nil || m.Store == nil || runID == "" {
		return ctx
	}
	// The checker can outlive its execution when a terminal run schedules a
	// background summary: context.WithoutCancel keeps values, including this
	// checker, while the original execution context is cancelled. Duration
	// preflight reads are not the cancellation mechanism, so use a detached
	// read context and let the model/tool call itself observe cancellation.
	readCtx := context.WithoutCancel(ctx)
	var mu sync.Mutex
	loaded := false
	var createdAt = m.now()
	maxDurationSec := 0
	check := func() error {
		mu.Lock()
		if !loaded {
			run, err := m.Store.GetRun(readCtx, runID)
			if err != nil {
				mu.Unlock()
				if domain.IsCode(err, domain.CodeNotFound) {
					return nil
				}
				return err
			}
			createdAt = run.CreatedAt
			maxDurationSec = run.Budget.MaxDurationSec
			loaded = true
		}
		created, limit := createdAt, maxDurationSec
		mu.Unlock()
		if err := (domain.Budget{MaxDurationSec: limit}).DurationErr(created, m.now()); err != nil {
			// At the boundary, re-read the row so a concurrent terminal transition
			// or a resume-time extension keeps the exact persisted semantics.
			return m.requireRunDurationUncached(readCtx, runID)
		}
		return nil
	}
	ctx = context.WithValue(ctx, runDurationCheckerKey{}, runDurationChecker{runID: runID, check: check})
	return tools.WithExecutionGuard(ctx, check)
}

// completeRunModel is the single preflight for run-scoped provider calls. An
// already-started call may return after the deadline; the next boundary waits.
func (m *Manager) completeRunModel(ctx context.Context, runID string, model provider.Provider, req provider.Request) (domain.ModelResponse, error) {
	if err := m.requireRunDuration(ctx, runID); err != nil {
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
	return m.finishWithCheckpoint(context.WithoutCancel(ctx), run, domain.EventBudgetExhausted, "", asDomain(cause).WithRef(run.ID), messages, continuation, contProvider, st)
}
