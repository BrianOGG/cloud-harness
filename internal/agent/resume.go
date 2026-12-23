package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"path/filepath"
	"strings"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/hooks"
	"github.com/BrianOGG/cloud-harness/internal/provider"
	"github.com/BrianOGG/cloud-harness/internal/security"
	workspacesnapshot "github.com/BrianOGG/cloud-harness/internal/snapshot"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/internal/tools"
	"github.com/BrianOGG/cloud-harness/internal/worktree"
)

// PendingInvocation summarizes a tool call waiting for approval.
type PendingInvocation struct {
	InvocationID  string          `json:"invocation_id"`
	Tool          string          `json:"tool"`
	ArgsSummary   string          `json:"args_summary"`
	Arguments     json.RawMessage `json:"arguments,omitempty"`
	Resources     []string        `json:"resources,omitempty"`
	ResourceScope string          `json:"resource_scope,omitempty"`
	Reason        string          `json:"reason,omitempty"`
	// Warnings call out effects that outlast this invocation, such as a write
	// to AGENTS.md or .agents/**. Every approval surface must show them.
	Warnings []string `json:"warnings,omitempty"`
}

// WaitInfo describes the pending wait state when a run is in WAITING.
type WaitInfo struct {
	Kind               domain.WaitReason   `json:"kind"`
	Question           string              `json:"question,omitempty"`
	PendingInvocation  *PendingInvocation  `json:"pending_invocation,omitempty"`
	UnknownInvocations []PendingInvocation `json:"unknown_invocations,omitempty"`
}

// Summary returns the same wait summary used by lifecycle notifications.
func (info WaitInfo) Summary() string {
	switch info.Kind {
	case domain.WaitUser:
		return info.Question
	case domain.WaitApproval:
		if inv := info.PendingInvocation; inv != nil {
			if inv.Tool == "run_command" {
				return jsonString(inv.Arguments, "command")
			}
			if len(inv.Warnings) > 0 {
				return "Waiting for approval: " + inv.Tool + "\n" + strings.Join(inv.Warnings, "\n")
			}
			return "Waiting for approval: " + inv.Tool
		}
	}
	return ""
}

// WaitInfo returns the wait kind and pending question or invocation summary for a waiting run.
func (m *Manager) WaitInfo(ctx context.Context, run storage.Run) (WaitInfo, error) {
	if run.Status != domain.RunWaiting {
		return WaitInfo{}, nil
	}
	info := WaitInfo{Kind: run.WaitReason}
	if m == nil || m.Store == nil {
		return info, nil
	}
	if (run.WorktreePath != "" && run.WorktreePath != m.Workspace) || (run.WorkspacePath != "" && !sameWorkspacePath(run.WorkspacePath, m.Workspace)) {
		scoped, err := m.workspaceManagerForRun(run)
		if err != nil {
			return info, err
		}
		if scoped != m {
			return scoped.WaitInfo(ctx, run)
		}
	}
	batches, err := m.Store.LoadBatches(ctx, run.ID)
	if err != nil {
		return info, err
	}
	switch run.WaitReason {
	case domain.WaitReconciliation:
		// resumeReconcile applies the decision to UNKNOWN calls in the last batch.
		if len(batches) > 0 {
			for _, inv := range batches[len(batches)-1].Invocations {
				if inv.Status == domain.InvUnknown {
					info.UnknownInvocations = append(info.UnknownInvocations, PendingInvocation{
						InvocationID: inv.ID, Tool: inv.Name, Arguments: inv.Arguments,
					})
				}
			}
		}
	case domain.WaitUser:
		for i := len(batches) - 1; i >= 0; i-- {
			for _, inv := range batches[i].Invocations {
				if inv.Name == domain.ToolAskUser || batches[i].Action == domain.ActionAskUser {
					if q := jsonString(inv.Arguments, "question"); q != "" {
						info.Question = q
						return info, nil
					}
				}
			}
		}
	case domain.WaitApproval:
		var waiting *domain.Invocation
		for i := len(batches) - 1; i >= 0 && waiting == nil; i-- {
			for j := range batches[i].Invocations {
				if batches[i].Invocations[j].Status == domain.InvWaitingApproval {
					cp := batches[i].Invocations[j]
					waiting = &cp
					break
				}
			}
		}
		approvals, _ := m.Store.ListApprovals(ctx, run.ID)
		if waiting != nil {
			m.ensureTools()
			resources, _ := m.approvalResources(run.SessionID, *waiting)
			scope := strings.Join(resources, ",")
			for _, a := range approvals {
				if a.InvocationID == waiting.ID || a.State == "pending" {
					if scope == "" && a.ResourceScope != "" {
						scope = a.ResourceScope
					}
					if len(resources) == 0 && a.ResourceScope != "" {
						resources = strings.Split(a.ResourceScope, ",")
					}
				}
			}
			if len(resources) == 0 {
				if p := jsonString(waiting.Arguments, "path"); p != "" {
					resources = []string{p}
					scope = p
				} else if cmd := jsonString(waiting.Arguments, "command"); cmd != "" {
					resources = []string{cmd}
					scope = cmd
				}
			}
			reason := ""
			if snap, serr := m.loadCheckpoint(ctx, run.ID); serr == nil {
				reason = snap.ApprovalReasons[waiting.ID]
				if reason == "" {
					reason = m.authorizer().ExplainApproval(run, *waiting, snap.ApprovalMode)
				}
			} else {
				reason = m.authorizer().ExplainApproval(run, *waiting, "")
			}
			info.PendingInvocation = &PendingInvocation{
				InvocationID:  waiting.ID,
				Tool:          waiting.Name,
				ArgsSummary:   SummarizeArgs(waiting.Name, waiting.Arguments),
				Arguments:     waiting.Arguments,
				Resources:     resources,
				ResourceScope: scope,
				Reason:        reason,
				Warnings:      m.approvalWarnings(run, *waiting),
			}
			return info, nil
		}
		for i := len(approvals) - 1; i >= 0; i-- {
			a := approvals[i]
			if a.State == "pending" {
				var res []string
				if a.ResourceScope != "" {
					res = strings.Split(a.ResourceScope, ",")
				}
				info.PendingInvocation = &PendingInvocation{
					InvocationID:  a.InvocationID,
					Tool:          a.Tool,
					ArgsSummary:   "{}",
					Resources:     res,
					ResourceScope: a.ResourceScope,
				}
				return info, nil
			}
		}
	}
	return info, nil
}

// SummarizeArgs formats a concise single-line summary of tool arguments.
func SummarizeArgs(_ string, args json.RawMessage) string {
	if len(args) == 0 {
		return "{}"
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, args); err != nil {
		s := strings.TrimSpace(string(args))
		if len(s) > 160 {
			return s[:160] + "..."
		}
		return s
	}
	s := buf.String()
	if len(s) <= 160 {
		return s
	}
	if p := jsonString(args, "path"); p != "" {
		return "path=" + p + " " + s[:120] + "..."
	}
	if cmd := jsonString(args, "command"); cmd != "" {
		if len(cmd) > 80 {
			cmd = cmd[:80] + "..."
		}
		return "command=" + cmd + " " + s[:120] + "..."
	}
	return s[:160] + "..."
}

// ResumeInput is how a caller continues a waiting run. It never creates a run.
type ResumeInput struct {
	// Forwarded decisions must still address the displayed operation after
	// acquiring the lease. A second client might have advanced the run.
	ExpectedInvocation string
	Decision           string
	Answer             string
	Images             []provider.Image
	ExtraModelCalls    int
	// ExtraTokens and ExtraCostUSD raise a run's token and cost limits when
	// it waits for budget. They have no effect on a run without that limit.
	ExtraTokens  int64
	ExtraCostUSD float64
	// ExtraDurationSec raises a finite run wall-clock limit when it waits for
	// budget. CreatedAt and all used counters are preserved across resume.
	ExtraDurationSec int
}

// Resume continues the same waiting run after a lease is acquired.
// A live lease held by any execution is rejected. An expired lease can be taken.
func (m *Manager) Resume(ctx context.Context, runID string, in ResumeInput) (result storage.Run, err error) {
	run, err := m.Store.GetRun(ctx, runID)
	if err != nil {
		return storage.Run{}, err
	}
	executor, err := m.workspaceManagerForRun(run)
	if err != nil {
		return run, err
	}
	if executor != m {
		return executor.Resume(ctx, runID, in)
	}
	// The execution manager owns the checkout lock for the rest of this
	// resume. Intermediate managers only delegate, so they must not hold a
	// shared lock while a child completion tries to wake its parent.
	unlock, err := m.summaryOwner().resumeWorkspace(ctx, run)
	if err != nil {
		return run, err
	}
	_, backgroundExecution := ctx.Value(startedKey).(func(context.Context, storage.Run))
	defer func() {
		persist := context.WithoutCancel(ctx)
		if run.ParentRunID == "" {
			if result.Status == domain.RunWaiting && result.WaitReason == domain.WaitChild {
				if backgroundExecution {
					_ = m.maybeWakeParent(persist, run.ID)
				} else {
					_ = m.maybeWakeParentAndWait(persist, run.ID)
				}
			}
			return
		}
		if !domain.TerminalRun(result.Status) {
			return
		}
		if completeErr := m.completeChildParent(persist, result, err); completeErr != nil {
			err = errors.Join(err, childCompletionError(run.ID, completeErr))
			return
		}
		if backgroundExecution {
			_ = m.maybeWakeParent(persist, run.ParentRunID)
		} else {
			_ = m.maybeWakeParentAndWait(persist, run.ParentRunID)
		}
	}()
	// Release this run's checkout before completion handling wakes its parent;
	// the parent may need an exclusive lock on the same session worktree.
	defer unlock()
	if run.Status != domain.RunWaiting {
		return run, domain.E(domain.CodeNotWaiting, "run is not waiting").WithRef(runID)
	}
	now := m.now()
	lease, err := m.Store.AcquireLease(ctx, run.ID, m.owner(), now, now.Add(m.leaseFor()))
	if err != nil {
		return run, err
	}
	defer func(releaseCtx context.Context) {
		_ = m.Store.ReleaseLease(context.WithoutCancel(releaseCtx), run.ID, m.owner(), lease.LeaseVersion)
	}(ctx)
	current, err := m.Store.GetRun(ctx, run.ID)
	if err != nil {
		return run, err
	}
	if current.Version != run.Version || current.Status != domain.RunWaiting || current.WaitReason != run.WaitReason {
		return current, domain.E(domain.CodeConflict, "run changed before resume").WithRef(run.ID)
	}
	run = current
	ctx = storage.WithExecutionLease(ctx, lease, m.now)
	checkpoint, err := m.loadCheckpoint(ctx, run.ID)
	if err != nil {
		return run, err
	}
	ctx = context.WithValue(ctx, runModelKey{}, checkpoint.Model)
	ctx = context.WithValue(ctx, runFallbackModelKey{}, checkpoint.FallbackModel)
	if checkpoint.ProviderID != "" {
		if m.ProviderResolver == nil {
			return run, domain.E(domain.CodeProviderConfig, "selected custom provider is unavailable")
		}
		selected, resolveErr := m.ProviderResolver(checkpoint.ProviderID)
		if resolveErr != nil {
			return run, resolveErr
		}
		ctx = context.WithValue(ctx, runProviderKey{}, selected)
	}
	if len(in.Images) > 0 {
		if run.WaitReason != domain.WaitUser {
			return run, domain.E(domain.CodeInvalidArgument, "images may only accompany an ask_user answer")
		}
		if !provider.SupportsModelImages(providerFromContext(ctx, m.Provider), checkpoint.Model) {
			return run, domain.E(domain.CodeProviderConfig, "configured provider/model does not support image input")
		}
		if err := provider.ValidateImages(in.Images); err != nil {
			return run, err
		}
		snap := checkpoint
		var total int
		for _, message := range snap.Messages {
			for _, image := range message.Images {
				total += image.SizeBytes
			}
		}
		for _, image := range in.Images {
			total += len(image.Data)
		}
		if total > provider.MaxImagesTotalBytes {
			return run, domain.E(domain.CodeInvalidArgument, "images exceed the 20 MB per-turn limit")
		}
	}

	defer m.releaseRunSnapshotter(ctx, run.ID)
	ctx, cancel := context.WithCancel(ctx)
	untrack := m.trackCancel(run.ID, cancel)
	defer func() {
		cancel()
		untrack()
	}()
	stopHeartbeat := m.startLeaseHeartbeat(ctx, run.ID, lease.LeaseVersion)
	defer stopHeartbeat()
	defer func() {
		if err != nil && !domain.IsCode(err, domain.CodeLease) && ctx.Err() == nil {
			if failed, ok := m.failStranded(ctx, run.ID, err); ok {
				result = failed
			}
		}
	}()

	m.ensureTools()
	switch run.WaitReason {
	case domain.WaitBudget:
		extension := domain.BudgetExtension{ModelCalls: in.ExtraModelCalls, Tokens: in.ExtraTokens, CostUSD: in.ExtraCostUSD, DurationSec: in.ExtraDurationSec}
		// Check the whole extension first so a refused resume changes nothing.
		extended, err := run.Budget.Extend(extension)
		if err != nil {
			return run, domain.E(domain.CodeBudget, "budget was not extended").WithRef(run.ID)
		}
		if run.Error != nil && isDurationBudgetErr(run.Error) {
			// A duration-only extension is valid. It must move the absolute
			// deadline into the future; elapsed time is never reset or refunded.
			if err := extended.DurationErr(run.CreatedAt, now); err != nil {
				return run, domain.E(domain.CodeBudget, "budget was not extended enough: "+asDomain(err).Message).WithRef(run.ID)
			}
		} else if _, err := extended.Charge(domain.ChargeModel, 1); err != nil {
			return run, domain.E(domain.CodeBudget, "budget was not extended enough: "+asDomain(err).Message).WithRef(run.ID)
		}
		if _, err := m.Store.ExtendBudget(ctx, run.ID, extension); err != nil {
			return storage.Run{}, err
		}
	case domain.WaitApproval:
		if in.ExpectedInvocation != "" {
			info, err := m.WaitInfo(ctx, run)
			if err != nil {
				return run, err
			}
			if info.PendingInvocation == nil || info.PendingInvocation.InvocationID != in.ExpectedInvocation {
				return run, domain.E(domain.CodeConflict, "审批已变更，请刷新")
			}
		}
		if in.Decision != "approve" && in.Decision != "deny" {
			return run, domain.E(domain.CodeInvalidArgument, "approval resume requires decision approve or deny").WithRef(run.ID)
		}
		if in.Decision == "approve" {
			if err := m.approvalToolRegistered(ctx, run.ID); err != nil {
				return run, err
			}
		}
	case domain.WaitUser:
		if in.Answer == "" && len(in.Images) == 0 {
			return run, domain.E(domain.CodeInvalidArgument, "ask_user resume requires an answer").WithRef(run.ID)
		}
	case domain.WaitReconciliation:
		if in.Decision != "reconcile_success" && in.Decision != "reconcile_fail" {
			return run, domain.E(domain.CodeInvalidArgument, "reconciliation requires reconcile_success or reconcile_fail").WithRef(run.ID)
		}
	case domain.WaitChild:
		if in.Decision != "child_done" {
			return run, domain.E(domain.CodeInvalidArgument, "child wait resumes with decision child_done").WithRef(run.ID)
		}
		if err := m.syncChildCompletions(ctx, run.ID); err != nil {
			return run, err
		}
		ready, err := m.childWaitReady(ctx, run.ID)
		if err != nil {
			return run, err
		}
		if !ready {
			return run, domain.E(domain.CodeConflict, "child runs have not all completed").WithRef(run.ID)
		}
	default:
		return run, domain.E(domain.CodeConflict, "unsupported wait reason "+string(run.WaitReason)).WithRef(run.ID)
	}
	hookSnapshot := checkpoint
	if legacyHooks(hookSnapshot.Hooks) {
		hookSnapshot.Hooks, err = m.loadHooks()
		if err != nil {
			return run, err
		}
	}
	engine := hooks.New(hookSnapshot.Hooks)
	ctx = withHooks(ctx, run, engine)
	if run.WaitReason == domain.WaitUser {
		if err := m.replyHook(ctx, run, lease.LeaseVersion, engine, in.Answer); err != nil {
			return run, err
		}
	}
	running, err := m.markRunning(ctx, run)
	if err != nil {
		return storage.Run{}, err
	}
	signalStarted(ctx, running)
	defer m.finishWorktreeExecution(ctx, running, &result, &err)
	snap := hookSnapshot
	if snap.Policy == nil {
		// Checkpoints created before policies existed acquire a snapshot once.
		snap.Policy, err = m.loadPolicy()
		if err != nil {
			return storage.Run{}, err
		}
	}
	st := &loopState{
		responseItems: snap.Continuation,
		ruleScope:     snap.RuleScope,
		modelID:       snap.ModelID, model: snap.Model, fallbackModel: snap.FallbackModel, providerID: snap.ProviderID, approvalMode: snap.ApprovalMode, reasoningEffort: snap.ReasoningEffort,
		sensitive:              snap.SensitiveRead,
		observedClassification: snap.ObservedClassification,
		goalID:                 snap.GoalID,
		reminded:               snap.Reminded,
		obs:                    snap.Observations,
		toolRefs:               snap.ToolRefs,
		prefixN:                snap.PrefixN,
		userAt:                 snap.UserAt,
		repoMapLoaded:          snap.RepoMapLoaded,
		repoMapText:            snap.RepoMapText,
		snapshots:              snap.WorkspaceSnapshots,
		policy:                 snap.Policy,
		approvalReasons:        snap.ApprovalReasons,
		hooks:                  engine,
	}
	st.mcpSelected = snap.MCPSelected
	if snap.PlanMode {
		st.planTools = m.registerPlanTools()
	}
	ctx = withActiveManager(ctx, m)
	ctx = context.WithValue(ctx, sessionKey, running.SessionID)
	ctx = context.WithValue(ctx, runKey, running.ID)
	ctx = m.withRunDurationGuard(ctx, running.ID)
	switch run.WaitReason {
	case domain.WaitApproval:
		return m.resumeApproval(ctx, running, lease.LeaseVersion, snap, st, in.Decision)
	case domain.WaitUser:
		return m.resumeUser(ctx, running, lease.LeaseVersion, snap, st, in.Answer, in.Images)
	case domain.WaitBudget:
		return m.loopFrom(ctx, running, lease.LeaseVersion, snap.Messages, snap.Continuation, snap.ContProvider, st)
	case domain.WaitChild:
		return m.resumeChildWait(ctx, running, lease.LeaseVersion, snap, st)
	case domain.WaitReconciliation:
		return m.resumeReconcile(ctx, running, lease.LeaseVersion, snap, st, in.Decision == "reconcile_success")
	default:
		return running, domain.E(domain.CodeConflict, "resume was not applied")
	}
}

func (m *Manager) resumeUser(ctx context.Context, run storage.Run, leaseVersion int64, snap snapshot, st *loopState, answer string, images []provider.Image) (storage.Run, error) {
	batches, err := m.Store.LoadBatches(ctx, run.ID)
	if err != nil {
		return storage.Run{}, err
	}
	if len(batches) == 0 {
		return storage.Run{}, domain.E(domain.CodeConflict, "ask_user resume has no batch").WithRef(run.ID)
	}
	stored := batches[len(batches)-1]
	batch := domain.Batch{ID: stored.ID, RunID: stored.RunID, Action: stored.Action, Status: stored.Status, Invocations: stored.Invocations}
	if len(batch.Invocations) == 0 {
		return storage.Run{}, domain.E(domain.CodeConflict, "ask_user batch has no invocation").WithRef(run.ID)
	}
	for _, inv := range batch.Invocations {
		st.setVersion(inv.ID, inv.Version)
	}
	replyData, err := json.Marshal(map[string]string{"answer": answer})
	if err != nil {
		return storage.Run{}, err
	}
	if err := batch.CompleteUserWait(batch.Invocations[0].ID, replyData); err != nil {
		return storage.Run{}, err
	}
	if err := m.Store.UpdateBatch(ctx, storage.StoredBatch{
		ID: batch.ID, ModelResponseID: stored.ModelResponseID, RunID: run.ID,
		Status: batch.Status, Action: batch.Action, Invocations: batch.Invocations,
	}); err != nil {
		return storage.Run{}, err
	}
	messages := append([]provider.Message(nil), snap.Messages...)
	messages = append(messages, assistantFromContinuation(batch, snap.Continuation, snap.ContProvider))
	messages = append(messages, toolResultMessages(batch, st, provider.SupportsModelImages(providerFromContext(ctx, m.Provider), st.model))...)
	messages = append(messages, provider.Message{Role: "user", Content: "User reply: " + answer, Images: cloneImages(images)})
	if len(images) > 0 {
		if err := m.saveCheckpoint(ctx, run, messages, snap.Continuation, snap.ContProvider, st); err != nil {
			return storage.Run{}, err
		}
	}
	return m.loopFrom(ctx, run, leaseVersion, messages, snap.Continuation, snap.ContProvider, st)
}

func (m *Manager) resumeChildWait(ctx context.Context, run storage.Run, leaseVersion int64, snap snapshot, st *loopState) (storage.Run, error) {
	batches, err := m.Store.LoadBatches(ctx, run.ID)
	if err != nil {
		return storage.Run{}, err
	}
	if len(batches) == 0 {
		// Compatibility with the public WaitForChild helper and pre-M5 runs.
		return m.loopFrom(ctx, run, leaseVersion, snap.Messages, snap.Continuation, snap.ContProvider, st)
	}
	stored := batches[len(batches)-1]
	batch := domain.Batch{ID: stored.ID, RunID: stored.RunID, Action: stored.Action, Status: stored.Status, Invocations: stored.Invocations}
	for _, inv := range batch.Invocations {
		st.setVersion(inv.ID, inv.Version)
	}
	stopHeartbeat := m.startLeaseHeartbeat(ctx, run.ID, leaseVersion)
	driveErr := m.driveBatch(m.withOracle(ctx, run.ID, leaseVersion, nil), run, &batch, st)
	stopHeartbeat()
	if isDurationBudgetErr(driveErr) {
		return m.waitForDurationBudget(ctx, run, driveErr, snap.Messages, nil, "", st)
	}
	if driveErr != nil && !errors.Is(driveErr, domain.ErrUnknownOutcome) && !errors.Is(driveErr, domain.ErrChildWaiting) {
		return storage.Run{}, driveErr
	}
	if err := m.Store.UpdateBatch(ctx, storage.StoredBatch{
		ID: batch.ID, ModelResponseID: stored.ModelResponseID, RunID: run.ID,
		Status: batch.Status, Action: batch.Action, Invocations: batch.Invocations,
	}); err != nil {
		return storage.Run{}, err
	}
	if err := m.batchEvent(ctx, run.ID, batch); err != nil {
		return storage.Run{}, err
	}
	if durationErr := batchDurationBudgetError(batch); durationErr != nil {
		return m.waitForDurationBudget(ctx, run, durationErr, snap.Messages, nil, "", st)
	}
	if errors.Is(driveErr, domain.ErrChildWaiting) {
		return m.waitForChildCheckpoint(ctx, run, snap.Messages, snap.Continuation, snap.ContProvider, st)
	}
	if errors.Is(driveErr, domain.ErrUnknownOutcome) {
		if err := m.saveCheckpoint(ctx, run, snap.Messages, snap.Continuation, snap.ContProvider, st); err != nil {
			return storage.Run{}, err
		}
		current, err := m.Store.GetRun(ctx, run.ID)
		if err != nil {
			return storage.Run{}, err
		}
		if current.Status == domain.RunRunning {
			return m.finishWithCheckpoint(ctx, current, domain.EventNeedsReconcile, "", domain.E(domain.CodeConflict, "a tool result is unknown and was not replayed"), snap.Messages, snap.Continuation, snap.ContProvider, st)
		}
		return current, nil
	}
	switch batch.Status {
	case domain.BatchWaitingApproval:
		if err := m.recordPendingApproval(ctx, run, batch); err != nil {
			return storage.Run{}, err
		}
		return m.finishWithCheckpoint(ctx, run, domain.EventApproval, "", nil, snap.Messages, snap.Continuation, snap.ContProvider, st)
	case domain.BatchNeedsReconciliation:
		return m.finishWithCheckpoint(ctx, run, domain.EventNeedsReconcile, "", domain.E(domain.CodeConflict, "a tool result is unknown and was not replayed"), snap.Messages, snap.Continuation, snap.ContProvider, st)
	}
	messages := append([]provider.Message(nil), snap.Messages...)
	messages = append(messages, assistantFromContinuation(batch, snap.Continuation, snap.ContProvider))
	messages = append(messages, toolResultMessages(batch, st, provider.SupportsModelImages(providerFromContext(ctx, m.Provider), st.model))...)
	return m.loopFrom(ctx, run, leaseVersion, messages, snap.Continuation, snap.ContProvider, st)
}

func (m *Manager) markRunning(ctx context.Context, run storage.Run) (storage.Run, error) {
	current, err := m.Store.GetRun(ctx, run.ID)
	if err != nil {
		return storage.Run{}, err
	}
	next, err := domain.TransitionRun(domain.RunState{RunID: current.ID, Status: current.Status, Reason: current.WaitReason}, domain.EventResume)
	if err != nil {
		return storage.Run{}, err
	}
	current.Status = next.Status
	current.WaitReason = next.Reason
	current.UpdatedAt = m.now()
	ev := storage.Event{Type: "run.resumed", Payload: []byte(`{"status":"RUNNING"}`), Persistent: true, CreatedAt: m.now()}
	if err := m.Store.CommitRunTransition(ctx, current, current.Version, ev); err != nil {
		return storage.Run{}, err
	}
	return m.Store.GetRun(ctx, run.ID)
}

// approvalToolRegistered rejects an approval whose tool is not registered in
// this process, for example an MCP server that failed to start. It runs before
// the run leaves WAITING so the approval can be repeated once the tool is back.
func (m *Manager) approvalToolRegistered(ctx context.Context, runID string) error {
	if m.Broker == nil || m.Store == nil {
		return nil
	}
	batches, err := m.Store.LoadBatches(ctx, runID)
	if err != nil {
		return err
	}
	if len(batches) == 0 {
		return nil
	}
	for _, inv := range batches[len(batches)-1].Invocations {
		if inv.Status != domain.InvWaitingApproval {
			continue
		}
		if !m.Broker.Has(inv.Name) {
			return domain.E(domain.CodeToolError, "tool "+inv.Name+" is not available in this process; the run is still waiting for approval").WithRef(runID)
		}
		return nil
	}
	return nil
}

func (m *Manager) resumeApproval(ctx context.Context, run storage.Run, leaseVersion int64, snap snapshot, st *loopState, decision string) (storage.Run, error) {
	batches, err := m.Store.LoadBatches(ctx, run.ID)
	if err != nil {
		return storage.Run{}, err
	}
	if len(batches) == 0 {
		return storage.Run{}, domain.E(domain.CodeConflict, "approval resume has no batch").WithRef(run.ID)
	}
	stored := batches[len(batches)-1]
	batch := domain.Batch{ID: stored.ID, RunID: stored.RunID, Action: stored.Action, Status: stored.Status, Invocations: stored.Invocations}
	var driveErr error
	var waiting *domain.Invocation
	for i := range batch.Invocations {
		inv := batch.Invocations[i]
		st.setVersion(inv.ID, inv.Version)
		if inv.Status == domain.InvWaitingApproval && waiting == nil {
			cp := inv
			waiting = &cp
		}
	}
	if waiting == nil {
		return storage.Run{}, domain.E(domain.CodeConflict, "no invocation is waiting for approval").WithRef(run.ID)
	}
	if decision == "deny" || st.planTools.unknown(waiting.Name) != nil {
		if err := batch.Deny(waiting.ID); err != nil {
			return storage.Run{}, err
		}
		st.planTools.markUnknownTools(&batch)
	} else {
		denial, err := m.grantApprovedInvocation(ctx, run, *waiting, st.approvalMode)
		if err != nil {
			return storage.Run{}, err
		}
		if denial != nil {
			// Approval cannot resolve an invalid/control-file resource scope. Pair
			// a tool-level denial and let the model replan instead of failing the run.
			if err := batch.Deny(waiting.ID); err != nil {
				return storage.Run{}, err
			}
			for i := range batch.Invocations {
				if batch.Invocations[i].ID == waiting.ID {
					batch.Invocations[i].Result = &domain.CallResult{Error: denial.WithRef(waiting.ProviderCallID)}
				}
			}
		} else {
			if err := batch.Approve(waiting.ID); err != nil {
				return storage.Run{}, err
			}
			stopHookHeartbeat := m.startLeaseHeartbeat(ctx, run.ID, leaseVersion)
			driveErr = m.driveBatch(m.withOracle(ctx, run.ID, leaseVersion, nil), run, &batch, st)
			stopHookHeartbeat()
			if isDurationBudgetErr(driveErr) {
				return m.waitForDurationBudget(ctx, run, driveErr, snap.Messages, nil, "", st)
			}
			if err := driveErr; err != nil && !errors.Is(err, domain.ErrUnknownOutcome) && !errors.Is(err, domain.ErrChildWaiting) {
				return storage.Run{}, err
			}
		}
	}
	if err := m.Store.UpdateBatch(ctx, storage.StoredBatch{
		ID: batch.ID, ModelResponseID: stored.ModelResponseID, RunID: run.ID,
		Status: batch.Status, Action: batch.Action, Invocations: batch.Invocations,
	}); err != nil {
		return storage.Run{}, err
	}
	if err := m.batchEvent(ctx, run.ID, batch); err != nil {
		return storage.Run{}, err
	}
	if durationErr := batchDurationBudgetError(batch); durationErr != nil {
		return m.waitForDurationBudget(ctx, run, durationErr, snap.Messages, nil, "", st)
	}
	if errors.Is(driveErr, domain.ErrChildWaiting) {
		return m.waitForChildCheckpoint(ctx, run, snap.Messages, snap.Continuation, snap.ContProvider, st)
	}
	messages := append([]provider.Message(nil), snap.Messages...)
	messages = append(messages, assistantFromContinuation(batch, snap.Continuation, snap.ContProvider))
	messages = append(messages, toolResultMessages(batch, st, provider.SupportsModelImages(providerFromContext(ctx, m.Provider), st.model))...)
	if batch.Status == domain.BatchWaitingApproval || batch.Status == domain.BatchNeedsReconciliation {
		if batch.Status == domain.BatchWaitingApproval {
			if err := m.recordPendingApproval(ctx, run, batch); err != nil {
				return storage.Run{}, err
			}
			return m.finishWithCheckpoint(ctx, run, domain.EventApproval, "", nil, snap.Messages, snap.Continuation, snap.ContProvider, st)
		}
		return m.finishWithCheckpoint(ctx, run, domain.EventNeedsReconcile, "", domain.E(domain.CodeConflict, "a tool result is unknown and was not replayed"), snap.Messages, snap.Continuation, snap.ContProvider, st)
	}
	return m.loopFrom(ctx, run, leaseVersion, messages, snap.Continuation, snap.ContProvider, st)
}

func (m *Manager) recordPendingApproval(ctx context.Context, run storage.Run, batch domain.Batch) error {
	if m.Store == nil {
		return nil
	}
	var waiting *domain.Invocation
	for i := range batch.Invocations {
		if batch.Invocations[i].Status == domain.InvWaitingApproval {
			waiting = &batch.Invocations[i]
			break
		}
	}
	if waiting == nil {
		return nil
	}
	resources, _ := m.approvalResources(run.SessionID, *waiting)
	return m.Store.SaveApproval(ctx, domain.Approval{
		ID:            domain.NewID("apr_"),
		RunID:         run.ID,
		InvocationID:  waiting.ID,
		Tool:          waiting.Name,
		ResourceScope: strings.Join(resources, ","),
		State:         "pending",
		CreatedAt:     m.now(),
	})
}

func (m *Manager) grantApprovedInvocation(ctx context.Context, run storage.Run, inv domain.Invocation, mode string) (*domain.Error, error) {
	if m.Store == nil {
		return nil, nil
	}
	now := m.now()
	resources, resourceErr := m.approvalResources(run.SessionID, inv, mode)
	scope := strings.Join(resources, ",")
	approvals, err := m.Store.ListApprovals(ctx, run.ID)
	if err != nil {
		return nil, err
	}
	found := false
	for _, a := range approvals {
		if a.InvocationID == inv.ID {
			found = true
			break
		}
	}
	if found {
		if err := m.Store.UpdateApprovalState(ctx, run.ID, inv.ID, "approved"); err != nil {
			return nil, err
		}
	} else {
		if err := m.Store.SaveApproval(ctx, domain.Approval{
			ID:            domain.NewID("apr_"),
			RunID:         run.ID,
			InvocationID:  inv.ID,
			Tool:          inv.Name,
			ResourceScope: scope,
			State:         "approved",
			CreatedAt:     now,
		}); err != nil {
			return nil, err
		}
	}
	if resourceErr != nil {
		return domain.E(domain.CodeAuthDenied, resourceErr.Error()), nil
	}
	if err := m.grantScriptTools(ctx, run, inv); err != nil {
		return nil, err
	}
	if len(resources) == 0 {
		resources = []string{""}
	}
	for _, r := range resources {
		if tools.IsBrowserTool(inv.Name) && r != "" {
			// Browser approval is origin authorization for this Cloud Harness
			// session. It covers observation after navigation and is not scoped
			// to one invocation or run; child runs exclude browser tools entirely.
			for _, tool := range tools.BrowserToolNames() {
				for _, op := range []string{"call", "egress"} {
					g := domain.Grant{ID: domain.NewID("grd_"), Subject: "approval", SessionID: run.SessionID, Tool: tool, Op: op, ResourceScope: r, State: "active"}
					if err := m.Store.SaveGrant(ctx, g, now); err != nil {
						return nil, err
					}
				}
			}
			continue
		}
		g := domain.Grant{
			ID:            domain.NewID("grd_"),
			Subject:       "approval",
			RunID:         run.ID,
			SessionID:     run.SessionID,
			InvocationID:  inv.ID,
			Tool:          inv.Name,
			Op:            "call",
			ResourceScope: r,
			State:         "active",
		}
		if err := m.Store.SaveGrant(ctx, g, now); err != nil {
			return nil, err
		}
		if isEgressTool(m.Broker, inv.Name, inv.Arguments) {
			g.ID = domain.NewID("grd_")
			g.Op = "egress"
			if err := m.Store.SaveGrant(ctx, g, now); err != nil {
				return nil, err
			}
		}
	}
	return nil, nil
}

func (m *Manager) approvalResources(sessionID string, inv domain.Invocation, mode ...string) ([]string, error) {
	if m.Broker == nil {
		return nil, nil
	}
	req := tools.Request{Tool: inv.Name, Args: inv.Arguments, SessionID: sessionID}
	if len(mode) > 0 {
		req.ApprovalMode = mode[0]
	}
	return m.Broker.ExtractRequestResources(req)
}

func (m *Manager) resumeReconcile(ctx context.Context, run storage.Run, leaseVersion int64, snap snapshot, st *loopState, success bool) (storage.Run, error) {
	batches, err := m.Store.LoadBatches(ctx, run.ID)
	if err != nil {
		return storage.Run{}, err
	}
	if len(batches) == 0 {
		return storage.Run{}, domain.E(domain.CodeConflict, "nothing to reconcile").WithRef(run.ID)
	}
	stored := batches[len(batches)-1]
	batch := domain.Batch{ID: stored.ID, RunID: run.ID, Action: stored.Action, Status: stored.Status, Invocations: stored.Invocations}
	for i := range batch.Invocations {
		if batch.Invocations[i].Status != domain.InvUnknown {
			continue
		}
		ev := domain.InvReconcileFail
		status := domain.InvFailed
		result := &domain.CallResult{OK: false, Error: domain.E(domain.CodeConflict, "reconciled as failed without replay").WithRef(batch.Invocations[i].ProviderCallID)}
		if success {
			ev = domain.InvReconcileSuccess
			status = domain.InvSucceeded
			result = &domain.CallResult{OK: true, Data: json.RawMessage(`{"reconciled":true}`)}
		}
		next, err := domain.TransitionInvocation(domain.InvUnknown, ev)
		if err != nil {
			return storage.Run{}, err
		}
		batch.Invocations[i].Status = next
		batch.Invocations[i].Result = result
		if next != status {
			return storage.Run{}, domain.E(domain.CodeConflict, "reconcile transition mismatch")
		}
	}
	_ = batch.Recover()
	if err := m.Store.UpdateBatch(ctx, storage.StoredBatch{
		ID: batch.ID, ModelResponseID: stored.ModelResponseID, RunID: run.ID,
		Status: batch.Status, Action: batch.Action, Invocations: batch.Invocations,
	}); err != nil {
		return storage.Run{}, err
	}
	if err := m.batchEvent(ctx, run.ID, batch); err != nil {
		return storage.Run{}, err
	}
	if batch.Status == domain.BatchNeedsReconciliation {
		return m.finish(ctx, run, domain.EventNeedsReconcile, "", domain.E(domain.CodeConflict, "still unknown"))
	}
	messages := append([]provider.Message(nil), snap.Messages...)
	messages = append(messages, assistantFromContinuation(batch, snap.Continuation, snap.ContProvider))
	messages = append(messages, toolResultMessages(batch, st, provider.SupportsModelImages(providerFromContext(ctx, m.Provider), st.model))...)
	return m.loopFrom(ctx, run, leaseVersion, messages, snap.Continuation, snap.ContProvider, st)
}

// Recover marks in-flight invocations UNKNOWN and does not execute them again.
// Succeeded calls stay succeeded. The run id does not change.
func (m *Manager) Recover(ctx context.Context, runID string) (storage.Run, error) {
	run, err := m.Store.GetRun(ctx, runID)
	if err != nil {
		return storage.Run{}, err
	}
	return m.recoverBoundRun(ctx, run, run)
}

func (m *Manager) recoverBoundRun(ctx context.Context, run, binding storage.Run) (storage.Run, error) {
	if m.cancelOwner == nil {
		unlock, err := m.resumeWorkspace(ctx, binding)
		if err != nil {
			return run, err
		}
		defer unlock()
	}
	executor, err := m.workspaceManagerForRun(binding)
	if err != nil {
		return run, err
	}
	return executor.recoverBatches(ctx, run)
}

func (m *Manager) recoverBatches(ctx context.Context, run storage.Run) (storage.Run, error) {
	now := m.now()
	lease, err := m.Store.AcquireLease(ctx, run.ID, m.owner(), now, now.Add(m.leaseFor()))
	if err != nil {
		return run, err
	}
	defer func() { _ = m.Store.ReleaseLease(context.WithoutCancel(ctx), run.ID, m.owner(), lease.LeaseVersion) }()
	ctx = storage.WithExecutionLease(ctx, lease, m.now)
	current, err := m.Store.GetRun(ctx, run.ID)
	if err != nil {
		return run, err
	}
	if current.Version != run.Version || (run.Status == domain.RunRunning && current.Status != domain.RunRunning) {
		return current, nil // Another worker finished before we acquired the lease.
	}
	run = current
	batches, err := m.Store.LoadBatches(ctx, run.ID)
	if err != nil {
		return storage.Run{}, err
	}
	for _, stored := range batches {
		batch := domain.Batch{ID: stored.ID, RunID: run.ID, Action: stored.Action, Status: stored.Status, Invocations: stored.Invocations}
		before := map[string]domain.InvStatus{}
		for _, inv := range batch.Invocations {
			before[inv.ID] = inv.Status
		}
		if err := confirmProbedWrites(ctx, m, run, &batch); err != nil {
			return storage.Run{}, err
		}
		if err := batch.Recover(); err != nil {
			return storage.Run{}, err
		}
		for _, inv := range batch.Invocations {
			if before[inv.ID] == domain.InvSucceeded && inv.Status != domain.InvSucceeded {
				return storage.Run{}, domain.E(domain.CodeConflict, "recovery changed a succeeded invocation")
			}
		}
		if err := m.Store.UpdateBatch(ctx, storage.StoredBatch{
			ID: batch.ID, ModelResponseID: stored.ModelResponseID, RunID: run.ID,
			Status: batch.Status, Action: batch.Action, Invocations: batch.Invocations,
		}); err != nil {
			return storage.Run{}, err
		}
		if batch.Status == domain.BatchNeedsReconciliation && run.Status == domain.RunRunning {
			return m.finish(ctx, run, domain.EventNeedsReconcile, "", domain.E(domain.CodeConflict, "in-flight tool is UNKNOWN and was not replayed"))
		}
	}
	current, err = m.Store.GetRun(ctx, run.ID)
	if err != nil {
		return storage.Run{}, err
	}
	if current.Status == domain.RunRunning {
		return m.finish(ctx, current, domain.EventFatal, "", domain.E(domain.CodeConflict, "process exited while the run was running; recovery ended the orphaned run"))
	}
	return current, nil
}

type recoveryFinder interface {
	ListRecoveryCandidates(context.Context, domain.RunStatus, time.Time) ([]storage.Run, error)
}

type expiredRunFinder interface {
	ListExpiredRunningRuns(ctx context.Context, now time.Time) ([]storage.Run, error)
}

// RecoverExpired only probes expired runs owned by the configured checkout.
func (m *Manager) RecoverExpired(ctx context.Context) ([]storage.Run, error) {
	return m.recoverExpired(ctx, false)
}

// RecoverExpiredIncludingLegacy also processes pre-workspace-ID shared runs
// when the operator explicitly requests a CLI sweep of the selected database.
func (m *Manager) RecoverExpiredIncludingLegacy(ctx context.Context) ([]storage.Run, error) {
	return m.recoverExpired(ctx, true)
}

func (m *Manager) recoverExpired(ctx context.Context, includeLegacy bool) ([]storage.Run, error) {
	if m.Store == nil {
		return nil, nil
	}
	now := m.now()
	var runs []storage.Run
	var err error
	if finder, ok := m.Store.(recoveryFinder); ok && !includeLegacy {
		runs, err = finder.ListRecoveryCandidates(ctx, domain.RunRunning, now)
	} else if finder, ok := m.Store.(expiredRunFinder); ok {
		runs, err = finder.ListExpiredRunningRuns(ctx, now)
	} else {
		all, lerr := m.Store.ListRuns(ctx, "")
		if lerr != nil {
			return nil, lerr
		}
		for _, r := range all {
			if r.Status == domain.RunRunning {
				runs = append(runs, r)
			}
		}
	}
	if err != nil {
		return nil, err
	}
	root, scope := "", ""
	if m.Workspace != "" {
		root, err = filepath.Abs(m.Workspace)
		if err != nil {
			return nil, err
		}
		scope, err = workspacesnapshot.WorkspaceIDForPath(root)
		if err != nil {
			return nil, err
		}
	}
	recovered := make([]storage.Run, 0, len(runs))
	for _, r := range runs {
		binding, owned, err := m.expiredRunBinding(ctx, r, root, scope, includeLegacy)
		if err != nil {
			if deferRunRecovery(ctx, includeLegacy, r.ID, err) {
				continue
			}
			return recovered, err
		}
		if !owned {
			continue
		}
		got, err := m.recoverBoundRun(ctx, r, binding)
		if err != nil {
			if domain.IsCode(err, domain.CodeLease) {
				continue
			}
			// Another checkout may be busy or no longer available. Keep the
			// run pending so it can be recovered after its checkout is repaired.
			if !includeLegacy && binding.WorktreePath != "" && domain.IsCode(err, domain.CodeConflict) {
				log.Printf("deferring recovery for unavailable worktree on run %s", r.ID)
				continue
			}
			if deferRunRecovery(ctx, includeLegacy, r.ID, err) {
				continue
			}
			return recovered, err
		}
		recovered = append(recovered, got)
	}
	childWaiting, err := m.recoverChildWaits(ctx, includeLegacy, root, scope)
	if err != nil {
		return recovered, err
	}
	recovered = append(recovered, childWaiting...)
	return recovered, nil
}

// Automatic startup recovery isolates broken runs. Explicit CLI recovery
// and cancellation still report the error to the caller.
func deferRunRecovery(ctx context.Context, explicit bool, id string, err error) bool {
	if explicit || ctx.Err() != nil {
		return false
	}
	log.Printf("deferring recovery of run %s: %s", id, security.Redact(err.Error()))
	return true
}

// A delegated run inherits its parent's checkout without duplicating its
// worktree metadata. Bind its probes to that same checkout after a restart.
func (m *Manager) expiredRunBinding(ctx context.Context, run storage.Run, root, scope string, includeLegacy bool) (storage.Run, bool, error) {
	binding := run
	if run.ParentRunID != "" {
		parent, err := m.Store.GetRun(ctx, run.ParentRunID)
		if domain.IsCode(err, domain.CodeNotFound) {
			return binding, false, nil
		}
		if err != nil {
			return binding, false, err
		}
		if parent.SessionID != run.SessionID || parent.WorkspaceID != run.WorkspaceID {
			return binding, false, nil
		}
		binding = parent
	}
	if binding.WorktreePath == "" {
		if binding.WorkspaceID == "" {
			// A workspace-less manager can recover its own unbound runs.
			return binding, binding.ProjectID == "" && (scope == "" || includeLegacy), nil
		}
		return binding, binding.WorkspaceID == scope, nil
	}
	owner := binding.WorktreeOwner()
	if root == "" || filepath.Join(root, ".cloud-harness", "worktrees", owner) != binding.WorktreePath {
		return binding, false, nil
	}
	id, err := workspacesnapshot.WorkspaceIDForPath(binding.WorktreePath)
	if err != nil || binding.WorkspaceID != id {
		return binding, false, err
	}
	// SessionRunBinding and CheckRetained are applied under the session lock
	// by resumeWorkspace. Verify the physical checkout for legacy runs too.
	if owner != binding.SessionID {
		info := worktree.Info{RunID: owner, Path: binding.WorktreePath, BaseSHA: binding.WorktreeBaseSHA, Branch: binding.WorktreeBranch}
		if err := worktree.CheckRetained(ctx, root, info); err != nil {
			if ctx.Err() != nil {
				return binding, false, ctx.Err()
			}
			if !includeLegacy {
				log.Printf("deferring recovery for unavailable worktree on run %s", run.ID)
				return binding, false, nil
			}
			return binding, false, err
		}
	}
	return binding, true, nil
}

// WaitForChild records WAITING(CHILD) on this run. It does not start a sub-agent.
func (m *Manager) WaitForChild(ctx context.Context, runID string) (storage.Run, error) {
	run, err := m.Store.GetRun(ctx, runID)
	if err != nil {
		return storage.Run{}, err
	}
	if run.Status != domain.RunRunning {
		return run, domain.E(domain.CodeConflict, "only a running run can wait for a child").WithRef(runID)
	}
	snap, _ := m.loadCheckpoint(ctx, runID)
	if len(snap.Messages) == 0 {
		snap.Messages = []provider.Message{{Role: "user", Content: "waiting for child"}}
		return m.finishWithCheckpoint(ctx, run, domain.EventWaitChild, "", nil, snap.Messages, nil, "", nil)
	}
	return m.finish(ctx, run, domain.EventWaitChild, "", nil)
}

func assistantFromBatch(batch domain.Batch) provider.Message {
	return assistantFromInvocations(batch.Invocations)
}

func assistantFromContinuation(batch domain.Batch, continuation []domain.ResponseItem, contProvider string) provider.Message {
	msg := assistantFromBatch(batch)
	if len(continuation) == 0 {
		return msg
	}
	var text strings.Builder
	for _, item := range continuation {
		if item.Kind == domain.ItemText {
			text.WriteString(item.Text)
		}
	}
	msg.Content = text.String()
	msg.ContinuationProvider = contProvider
	msg.Continuation = cloneNonUsageItems(continuation)
	return msg
}

func assistantFromInvocations(inv []domain.Invocation) provider.Message {
	msg := provider.Message{Role: "assistant"}
	for _, item := range inv {
		msg.ToolCalls = append(msg.ToolCalls, domain.ToolCall{
			ProviderCallID: item.ProviderCallID, Name: item.Name, Arguments: item.Arguments,
		})
	}
	return msg
}

func sideEffect(name string) bool {
	return name == "write_file" || name == "edit_file" || name == "run_command"
}

// confirmProbedWrites records a side effect only when the tool's status probe
// proves the bytes are already present. It does not call Execute.
func confirmProbedWrites(ctx context.Context, m *Manager, run storage.Run, batch *domain.Batch) error {
	if m.Broker == nil {
		return nil
	}
	for i := range batch.Invocations {
		inv := batch.Invocations[i]
		if inv.Status != domain.InvRunning || !sideEffect(inv.Name) {
			continue
		}
		probed, err := m.Broker.Probe(ctx, tools.Request{
			RunID: run.ID, SessionID: run.SessionID, Tool: inv.Name, Args: inv.Arguments,
		})
		if err != nil {
			return err
		}
		if !probed.Known || !probed.OK {
			continue
		}
		if err := batch.MarkUnknown(inv.ID); err != nil {
			return err
		}
		next, err := domain.TransitionInvocation(domain.InvUnknown, domain.InvReconcileSuccess)
		if err != nil {
			return err
		}
		batch.Invocations[i].Status = next
		batch.Invocations[i].Result = &domain.CallResult{OK: true, Data: probed.Data}
		if err := m.event(ctx, run.ID, "tool.probed", map[string]any{
			"invocation_id": inv.ID, "tool": inv.Name, "provider_call_id": inv.ProviderCallID,
		}); err != nil {
			return err
		}
	}
	return nil
}
