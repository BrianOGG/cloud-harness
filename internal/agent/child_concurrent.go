package agent

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/runtime"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

// driveDelegates preserves the historical serial Drive for every mixed,
// approval-gated, malformed, or otherwise ineligible batch. Only a batch made
// exclusively of independent, auto-authorized delegate_task calls may fan out.
func (m *Manager) driveDelegates(ctx context.Context, run storage.Run, batch *domain.Batch, st *loopState) error {
	if err := m.requireRunDuration(ctx, run.ID); err != nil {
		return err
	}
	if !m.concurrentDelegatesEligible(ctx, run, batch, st) {
		return m.driveBatch(ctx, run, batch, st)
	}
	return m.driveConcurrentDelegates(ctx, run, batch, st)
}

func (m *Manager) concurrentDelegatesEligible(ctx context.Context, run storage.Run, batch *domain.Batch, st *loopState) bool {
	// A limited parent's ledger settles tokens and cost after responses.
	// Use the serial delegation path, including when one child has to pause.
	current, err := m.Store.GetRun(ctx, run.ID)
	if err != nil || current.Budget.MaxTokens > 0 || current.Budget.MaxCostUSD > 0 {
		return false
	}
	if m.Depth != 0 || st == nil || st.planTools != nil || batch == nil || len(batch.Invocations) < 2 || !batch.Accepted() {
		return false
	}
	// Goal children spend from one ledger. Serialize their calls so each
	// preflight sees the previous child's actual charges.
	if _, linked, err := m.Store.GoalRunForRun(ctx, run.ID); err != nil || linked {
		return false
	}
	parent, err := m.Store.GetRun(ctx, run.ID)
	if err != nil || parent.Status != domain.RunRunning || parent.Budget.SpendErr() != nil {
		return false
	}
	if parent.Budget.MaxChildRuns > 0 && parent.Budget.UsedChildRuns+len(batch.Invocations) > parent.Budget.MaxChildRuns {
		return false
	}
	for _, inv := range batch.Invocations {
		if inv.Name != domain.ToolDelegateTask || inv.Status != domain.InvPending {
			return false
		}
		if _, err := m.parseDelegate(inv.Arguments); err != nil {
			return false
		}
	}
	gate := m.gate(ctx, parent, st)
	for _, inv := range batch.Invocations {
		if gate(inv) != domain.GateAllow {
			return false
		}
		if err := m.preToolHooks(ctx, parent, st, inv); err != nil {
			return false
		}
	}
	return st.policyErr == nil && st.hookErr == nil
}

func (m *Manager) driveConcurrentDelegates(ctx context.Context, run storage.Run, batch *domain.Batch, st *loopState) error {
	parent, err := m.Store.GetRun(ctx, run.ID)
	if err != nil {
		return err
	}
	limit := parent.Budget.MaxChildConcurrency
	if limit <= 0 {
		limit = m.budget().MaxChildConcurrency
	}
	if limit <= 0 {
		limit = domain.DefaultMaxChildConcurrency
	}
	limit = min(limit, len(batch.Invocations))
	if _, err := m.setStatus(ctx, parent.ID, domain.EventWaitChild); err != nil {
		return err
	}

	callCtx := context.WithValue(ctx, concurrentDelegateKey{}, true)
	expectedVersions := make([]int, len(batch.Invocations))
	for index := range batch.Invocations {
		expectedVersions[index] = st.version(batch.Invocations[index].ID)
	}
	jobs := make(chan int)
	var wg sync.WaitGroup
	workerErrs := make([]error, len(batch.Invocations))
	for worker := 0; worker < limit; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for index := range jobs {
				workerErrs[index] = m.executeConcurrentDelegate(callCtx, parent, st, batch, index, expectedVersions[index])
			}
		}()
	}
	for index := range batch.Invocations {
		jobs <- index
	}
	close(jobs)
	wg.Wait()

	waiting, unknown, fatal := false, false, false
	var fatalErr error
	var durationErr error
	for index, inv := range batch.Invocations {
		err := workerErrs[index]
		if isDurationBudgetErr(err) {
			durationErr = errors.Join(durationErr, err)
			continue
		}
		if errors.Is(err, domain.ErrChildWaiting) {
			waiting = true
			continue
		}
		if errors.Is(err, domain.ErrUnknownOutcome) || errors.Is(err, domain.ErrUncertainOutcome) || inv.Status == domain.InvUnknown {
			unknown = true
			continue
		}
		if err != nil {
			fatal = true
			fatalErr = errors.Join(fatalErr, err)
		}
	}
	if durationErr != nil {
		// The concurrent scheduler parks the parent in WAITING(CHILD) before
		// workers start. Return it to RUNNING so the duration boundary can
		// atomically replace that wait with WAITING(BUDGET).
		if err := m.resumeInlineParent(ctx, parent.ID); err != nil {
			return errors.Join(durationErr, err)
		}
		return durationErr
	}
	if fatal {
		return fatalErr
	}
	switch {
	case unknown:
		batch.Status = domain.BatchNeedsReconciliation
	case waiting:
		batch.Status = domain.BatchOpen
	default:
		batch.Status = domain.BatchComplete
	}
	if !waiting && !unknown {
		if err := m.resumeInlineParent(ctx, parent.ID); err != nil {
			return err
		}
	}
	if unknown {
		return domain.ErrUnknownOutcome
	}
	if waiting {
		return domain.ErrChildWaiting
	}
	return nil
}

func (m *Manager) executeConcurrentDelegate(ctx context.Context, parent storage.Run, st *loopState, batch *domain.Batch, index int, expectedVersion int) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("concurrent delegate panic: %v", recovered)
		}
	}()
	inv := batch.Invocations[index]
	if err := m.requireRunDuration(ctx, parent.ID); err != nil {
		return err
	}
	local := cloneDelegateLoopState(st)
	running := inv
	running.Status = domain.InvRunning
	running.Dispatched = true
	running.Result = nil
	nextVersion, err := m.commitInv(ctx, parent.ID, running, expectedVersion)
	if err != nil {
		return err
	}
	local.setVersion(inv.ID, nextVersion)
	batch.Invocations[index] = running
	if m.CrashOnTool != "" && m.CrashOnTool == inv.Name {
		return domain.ErrUnknownOutcome
	}
	if err := m.checkToolExecution(ctx, parent, local, inv); err != nil {
		return m.recordConcurrentFailure(ctx, parent, local, &batch.Invocations[index], err)
	}
	data, err := m.executeStarted(ctx, parent, local, inv)
	if err == nil {
		batch.Invocations[index].Status = domain.InvSucceeded
		batch.Invocations[index].Result = &domain.CallResult{OK: true, Data: data}
		batch.Invocations[index].Version = local.version(inv.ID)
		return nil
	}
	if errors.Is(err, domain.ErrChildWaiting) || errors.Is(err, domain.ErrUnknownOutcome) {
		batch.Invocations[index].Version = local.version(inv.ID)
		return err
	}
	if errors.Is(err, domain.ErrUncertainOutcome) {
		next, nextErr := domain.TransitionInvocation(domain.InvRunning, domain.InvMarkUnknown)
		if nextErr != nil {
			return nextErr
		}
		unknown := batch.Invocations[index]
		unknown.Status = next
		version, commitErr := m.commitInv(ctx, parent.ID, unknown, local.version(inv.ID))
		if commitErr != nil {
			return commitErr
		}
		local.setVersion(inv.ID, version)
		batch.Invocations[index] = unknown
		return err
	}
	return m.recordConcurrentFailure(ctx, parent, local, &batch.Invocations[index], err)
}

func (m *Manager) recordConcurrentFailure(ctx context.Context, run storage.Run, st *loopState, inv *domain.Invocation, cause error) error {
	de := asDomain(cause)
	if de == nil {
		de = domain.E(domain.CodeToolError, "tool failed")
	}
	inv.Status = domain.InvFailed
	inv.Result = &domain.CallResult{OK: false, Error: de.WithRef(inv.ProviderCallID)}
	version, err := m.commitInv(ctx, run.ID, *inv, st.version(inv.ID))
	if err != nil {
		return err
	}
	st.setVersion(inv.ID, version)
	inv.Version = version
	return nil
}

func cloneDelegateLoopState(st *loopState) *loopState {
	if st == nil {
		return &loopState{}
	}
	cp := *st
	cp.obs = append([]runtime.Observation(nil), st.obs...)
	cp.versions = cloneStringIntMap(st.versions)
	cp.toolRefs = cloneStringMap(st.toolRefs)
	cp.policyRecorded = cloneStringBoolMap(st.policyRecorded)
	cp.policyDenials = cloneStringMap(st.policyDenials)
	cp.approvalReasons = cloneStringMap(st.approvalReasons)
	cp.hookPre = cloneStringBoolMap(st.hookPre)
	cp.hookDenials = cloneErrorMap(st.hookDenials)
	cp.mcpSelected = append([]string(nil), st.mcpSelected...)
	return &cp
}

func cloneStringMap(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneStringIntMap(in map[string]int) map[string]int {
	if in == nil {
		return nil
	}
	out := make(map[string]int, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneStringBoolMap(in map[string]bool) map[string]bool {
	if in == nil {
		return nil
	}
	out := make(map[string]bool, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneErrorMap(in map[string]*domain.Error) map[string]*domain.Error {
	if in == nil {
		return nil
	}
	out := make(map[string]*domain.Error, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
