package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/provider"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/internal/trace"
)

// completeChildParent links a terminal child back to the exact delegate
// invocation that created it. The storage commit is idempotent, so a child
// cancellation racing its own completion cannot wake the parent twice.
func (m *Manager) completeChildParent(ctx context.Context, child storage.Run, runErr error) error {
	if child.ParentRunID == "" || child.ParentInvocationID == "" {
		return domain.E(domain.CodeConflict, "child run has no parent invocation").WithRef(child.ID)
	}
	batches, err := m.Store.LoadBatches(ctx, child.ParentRunID)
	if err != nil {
		return err
	}
	var parentInv domain.Invocation
	for _, batch := range batches {
		for _, inv := range batch.Invocations {
			if inv.ID == child.ParentInvocationID {
				parentInv = inv
				break
			}
		}
	}
	if parentInv.ID == "" {
		return domain.E(domain.CodeNotFound, "parent delegate invocation not found").WithRef(child.ParentInvocationID)
	}
	if domain.TerminalInvocation(parentInv.Status) {
		return nil
	}
	if parentInv.Status != domain.InvRunning {
		return domain.E(domain.CodeConflict, "parent delegate invocation is not running").WithRef(parentInv.ID)
	}
	result := m.buildDelegateResult(child, parentInv.Arguments, runErr)
	data, err := json.Marshal(result)
	if err != nil {
		return err
	}
	parentInv.Status = domain.InvSucceeded
	parentInv.Dispatched = true
	parentInv.Result = &domain.CallResult{OK: true, Data: data}
	ev, err := trace.Persistent(child.ParentRunID, "child.done", map[string]any{
		"child_run_id": child.ID, "status": result.Status,
		"success": result.Success, "unmet": result.Unmet,
	}, m.now())
	if err != nil {
		return err
	}
	return m.Store.CompleteChildInvocation(ctx, child.ID, parentInv, ev)
}

// syncChildCompletions fills any missing parent results after a restart or a
// cancellation race. It never changes a child and never replays a tool.
func (m *Manager) syncChildCompletions(ctx context.Context, parentID string) error {
	parent, err := m.Store.GetRun(ctx, parentID)
	if err != nil {
		return err
	}
	runs, err := m.Store.ListRuns(ctx, parent.SessionID)
	if err != nil {
		return err
	}
	for _, child := range runs {
		if child.ParentRunID != parentID || child.ParentInvocationID == "" || !domain.TerminalRun(child.Status) {
			continue
		}
		if err := m.completeChildParent(ctx, child, nil); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) childWaitReady(ctx context.Context, parentID string) (bool, error) {
	parent, err := m.Store.GetRun(ctx, parentID)
	if err != nil {
		return false, err
	}
	runs, err := m.Store.ListRuns(ctx, parent.SessionID)
	if err != nil {
		return false, err
	}
	children := map[string]storage.Run{}
	for _, child := range runs {
		if child.ParentRunID == parentID && child.ParentInvocationID != "" {
			children[child.ParentInvocationID] = child
		}
	}
	batches, err := m.Store.LoadBatches(ctx, parentID)
	if err != nil {
		return false, err
	}
	// Legacy WaitForChild callers have no child rows or delegate batch.
	if len(children) == 0 {
		for _, batch := range batches {
			for _, inv := range batch.Invocations {
				if inv.Name == domain.ToolDelegateTask && !domain.TerminalInvocation(inv.Status) {
					return false, nil
				}
			}
		}
		return true, nil
	}
	for _, batch := range batches {
		for _, inv := range batch.Invocations {
			if inv.Name != domain.ToolDelegateTask {
				continue
			}
			child, linked := children[inv.ID]
			if !linked {
				continue
			}
			if !domain.TerminalRun(child.Status) || !domain.TerminalInvocation(inv.Status) {
				return false, nil
			}
		}
	}
	for invID := range children {
		found := false
		for _, batch := range batches {
			for _, inv := range batch.Invocations {
				if inv.ID == invID && domain.TerminalInvocation(inv.Status) {
					found = true
					break
				}
			}
		}
		if !found {
			return false, nil
		}
	}
	return true, nil
}

// maybeWakeParent starts the normal child_done resume only after every child
// in the suspended batch is terminal. An executing parent observes the results
// in its own loop instead, avoiding a second lease holder.
func (m *Manager) maybeWakeParent(ctx context.Context, parentID string) error {
	return m.wakeParent(ctx, parentID, false)
}

func (m *Manager) maybeWakeParentAndWait(ctx context.Context, parentID string) error {
	return m.wakeParent(ctx, parentID, true)
}

func (m *Manager) wakeParent(ctx context.Context, parentID string, wait bool) error {
	if parentID == "" || m.Executing(parentID) {
		return nil
	}
	parent, err := m.Store.GetRun(ctx, parentID)
	if err != nil {
		return err
	}
	if parent.Status != domain.RunWaiting || parent.WaitReason != domain.WaitChild {
		return nil
	}
	// A completion newer than the current wait is the durable wake token.
	// Without it, a resume that immediately waits again must wait for its own
	// child instead of recursively waking on the previous child's event.
	events, err := m.Store.ListEvents(ctx, parentID, 0)
	if err != nil {
		return err
	}
	var lastWait, lastChildDone int64
	for _, event := range events {
		switch event.Type {
		case "run.WAITING":
			lastWait = event.Seq
		case "child.done":
			lastChildDone = event.Seq
		}
	}
	if lastChildDone == 0 || lastChildDone < lastWait {
		return nil
	}
	ready, err := m.childWaitReady(ctx, parentID)
	if err != nil || !ready {
		return err
	}
	execution, err := m.summaryOwner().StartResume(context.WithoutCancel(ctx), parentID, ResumeInput{Decision: "child_done"})
	if err != nil {
		if domain.IsCode(err, domain.CodeNotWaiting) || domain.IsCode(err, domain.CodeLease) {
			return nil
		}
		// The child is already terminal. Keep its successful result even if
		// the parent cannot be scheduled now; RecoverExpired retries the wake.
		_ = m.event(context.WithoutCancel(ctx), parentID, "child.wake_failed", map[string]string{"error": asDomain(err).Error()})
		return nil
	}
	if wait && execution != nil {
		<-execution.Done()
	}
	return nil
}

// recoverChildWaits is deliberately separate from expired RUNNING recovery.
// WAITING(CHILD) parents have no lease to expire; their durable parent link is
// the retry point when a child completed just before a process restart.
func (m *Manager) recoverChildWaits(ctx context.Context, includeLegacy bool, root, scope string) ([]storage.Run, error) {
	var waiting []storage.Run
	var err error
	if finder, ok := m.Store.(recoveryFinder); ok && !includeLegacy {
		waiting, err = finder.ListRecoveryCandidates(ctx, domain.RunWaiting, m.now())
	} else {
		waiting, err = m.Store.ListRunsByStatus(ctx, domain.RunWaiting)
	}
	if err != nil {
		return nil, err
	}
	var recovered []storage.Run
	for _, parent := range waiting {
		if parent.WaitReason != domain.WaitChild {
			continue
		}
		_, owned, err := m.expiredRunBinding(ctx, parent, root, scope, includeLegacy)
		if err != nil {
			if deferRunRecovery(ctx, includeLegacy, parent.ID, err) {
				continue
			}
			return recovered, err
		}
		if !owned {
			continue
		}
		if err := m.syncChildCompletions(ctx, parent.ID); err != nil {
			if deferRunRecovery(ctx, includeLegacy, parent.ID, err) {
				continue
			}
			return recovered, fmt.Errorf("recover child results for %s: %w", parent.ID, err)
		}
		ready, err := m.childWaitReady(ctx, parent.ID)
		if err != nil {
			if deferRunRecovery(ctx, includeLegacy, parent.ID, err) {
				continue
			}
			return recovered, err
		}
		if !ready {
			continue
		}
		if err := m.maybeWakeParent(ctx, parent.ID); err != nil {
			if deferRunRecovery(ctx, includeLegacy, parent.ID, err) {
				continue
			}
			return recovered, err
		}
		current, err := m.Store.GetRun(ctx, parent.ID)
		if err != nil {
			if deferRunRecovery(ctx, includeLegacy, parent.ID, err) {
				continue
			}
			return recovered, err
		}
		recovered = append(recovered, current)
	}
	return recovered, nil
}

func (m *Manager) cancelChildRuns(ctx context.Context, parent storage.Run) error {
	if parent.ParentRunID != "" && parent.ParentInvocationID != "" {
		if err := m.completeChildParent(ctx, parent, nil); err != nil {
			return err
		}
		_ = m.maybeWakeParent(ctx, parent.ParentRunID)
		return nil
	}
	if err := m.cancelParentDelegations(ctx, parent); err != nil {
		return err
	}
	runs, err := m.Store.ListRuns(ctx, parent.SessionID)
	if err != nil {
		return err
	}
	for _, child := range runs {
		if child.ParentRunID != parent.ID || domain.TerminalRun(child.Status) {
			continue
		}
		if _, err := m.Cancel(ctx, child.ID); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) cancelParentDelegations(ctx context.Context, parent storage.Run) error {
	batches, err := m.Store.LoadBatches(ctx, parent.ID)
	if err != nil {
		return err
	}
	for _, stored := range batches {
		changed := false
		batch := domain.Batch{ID: stored.ID, RunID: stored.RunID, Action: stored.Action, Status: stored.Status, Invocations: stored.Invocations}
		for index := range batch.Invocations {
			inv := &batch.Invocations[index]
			if inv.Name != domain.ToolDelegateTask || domain.TerminalInvocation(inv.Status) || inv.Status == domain.InvUnknown {
				continue
			}
			cancelled := *inv
			cancelled.Status = domain.InvCancelled
			cancelled.Result = &domain.CallResult{OK: false, Error: domain.E(domain.CodeCancelled, "parent cancelled").WithRef(inv.ProviderCallID)}
			if _, err := m.commitInv(ctx, parent.ID, cancelled, inv.Version); err != nil {
				if domain.IsCode(err, domain.CodeConflict) {
					continue
				}
				return err
			}
			*inv = cancelled
			inv.Version++
			changed = true
		}
		if !changed {
			continue
		}
		batch.Status = domain.BatchOpen
		allTerminal := len(batch.Invocations) > 0
		for _, inv := range batch.Invocations {
			if !domain.TerminalInvocation(inv.Status) {
				allTerminal = false
			}
		}
		if allTerminal {
			batch.Status = domain.BatchComplete
		}
		if err := m.Store.UpdateBatch(ctx, storage.StoredBatch{
			ID: batch.ID, ModelResponseID: stored.ModelResponseID, RunID: parent.ID,
			Status: batch.Status, Action: batch.Action, Invocations: batch.Invocations,
		}); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) waitForChildCheckpoint(ctx context.Context, run storage.Run, messages []provider.Message, continuation []domain.ResponseItem, contProvider string, st *loopState) (storage.Run, error) {
	current, err := m.Store.GetRun(ctx, run.ID)
	if err != nil {
		return storage.Run{}, err
	}
	if current.Status == domain.RunWaiting && current.WaitReason == domain.WaitChild {
		if err := m.saveCheckpoint(ctx, current, messages, continuation, contProvider, st); err != nil {
			return storage.Run{}, err
		}
		return m.Store.GetRun(ctx, current.ID)
	}
	if current.Status != domain.RunRunning {
		return current, nil
	}
	return m.finishWithCheckpoint(ctx, current, domain.EventWaitChild, "", nil, messages, continuation, contProvider, st)
}

func childCompletionError(childID string, err error) error {
	if err == nil {
		return nil
	}
	return errors.Join(domain.E(domain.CodeToolError, "could not complete parent invocation").WithRef(childID), err)
}
