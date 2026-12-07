package sqlite

import (
	"context"
	"encoding/json"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

// CompleteChildInvocation records a child's terminal tool result on the parent
// delegate invocation in the same transaction as the child_done event. The
// parent run stays WAITING(CHILD); Resume performs the normal run CAS and starts
// the next model step. This leaves a durable retry point if the process stops
// between completing the invocation and waking the parent.
func (db *DB) CompleteChildInvocation(ctx context.Context, childRunID string, inv domain.Invocation, ev storage.Event) error {
	if childRunID == "" || inv.ID == "" {
		return domain.E(domain.CodeInvalidArgument, "child completion requires child run and invocation ids")
	}
	if inv.Result == nil || !domain.TerminalInvocation(inv.Status) {
		return domain.E(domain.CodeInvalidArgument, "child completion requires a terminal invocation result")
	}
	result, err := json.Marshal(inv.Result)
	if err != nil {
		return err
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var parentID, parentInvocationID, childStatus string
	if err := tx.QueryRowContext(ctx, `SELECT parent_run_id, parent_invocation_id, status FROM runs WHERE id = ?`, childRunID).
		Scan(&parentID, &parentInvocationID, &childStatus); err != nil {
		return mapErr(err, childRunID, db.path)
	}
	if parentID == "" || parentInvocationID == "" || parentInvocationID != inv.ID {
		return domain.E(domain.CodeConflict, "child completion does not match its parent invocation").WithRef(childRunID)
	}
	if !domain.TerminalRun(domain.RunStatus(childStatus)) {
		return domain.E(domain.CodeConflict, "cannot complete a parent invocation before its child is terminal").WithRef(childRunID)
	}

	var currentStatus, batchID string
	var version int64
	if err := tx.QueryRowContext(ctx, `SELECT status, version, batch_id FROM tool_invocations WHERE id = ? AND run_id = ?`, inv.ID, parentID).
		Scan(&currentStatus, &version, &batchID); err != nil {
		return mapErr(err, inv.ID, db.path)
	}
	if domain.TerminalInvocation(domain.InvStatus(currentStatus)) {
		return nil
	}
	if domain.InvStatus(currentStatus) != domain.InvRunning {
		return domain.E(domain.CodeConflict, "parent delegate invocation is not running").WithRef(inv.ID)
	}
	res, err := tx.ExecContext(ctx, `UPDATE tool_invocations SET status = ?, result_json = ?, version = ? WHERE id = ? AND run_id = ? AND version = ? AND status = ?`,
		inv.Status, string(result), version+1, inv.ID, parentID, version, domain.InvRunning)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return domain.E(domain.CodeConflict, "parent delegate invocation changed during completion").WithRef(inv.ID)
	}

	var unresolved, unknown int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(1), COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) FROM tool_invocations WHERE batch_id = ? AND status NOT IN (?, ?, ?, ?, ?)`,
		domain.InvUnknown, batchID, domain.InvSucceeded, domain.InvFailed, domain.InvDenied, domain.InvSkipped, domain.InvCancelled).Scan(&unresolved, &unknown); err != nil {
		return err
	}
	batchStatus := domain.BatchOpen
	if unresolved == 0 {
		batchStatus = domain.BatchComplete
	} else if unknown > 0 {
		batchStatus = domain.BatchNeedsReconciliation
	}
	if _, err := tx.ExecContext(ctx, `UPDATE tool_batches SET status = ? WHERE batch_id = ?`, batchStatus, batchID); err != nil {
		return err
	}

	payload := map[string]any{}
	if len(ev.Payload) > 0 && json.Unmarshal(ev.Payload, &payload) != nil {
		return domain.E(domain.CodeInvalidArgument, "child completion event payload must be a JSON object")
	}
	if payload == nil {
		payload = map[string]any{}
	}
	payload["decision"] = "child_done"
	payload["child_run_id"] = childRunID
	payload["status"] = childStatus
	ev.Payload, err = json.Marshal(payload)
	if err != nil {
		return err
	}
	ev.ID = "evt_child_done_" + childRunID
	ev.RunID = parentID
	ev.InvocationID = inv.ID
	ev.Type = "child.done"
	ev.Persistent = true
	if ev.CreatedAt.IsZero() {
		ev.CreatedAt = db.now()
	}
	seq, err := insertEvent(ctx, tx, ev)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	db.eventCommitted(parentID, seq)
	return nil
}
