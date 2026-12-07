package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func (db *DB) PreviewSessionRewind(ctx context.Context, sessionID, runID string) (storage.SessionRewindPlan, error) {
	tx, err := db.sql.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return storage.SessionRewindPlan{}, err
	}
	defer func() { _ = tx.Rollback() }()
	return db.computeSessionRewindPlan(ctx, tx, sessionID, runID)
}

func (db *DB) computeSessionRewindPlan(ctx context.Context, tx *sql.Tx, sessionID, runID string) (storage.SessionRewindPlan, error) {
	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM sessions WHERE id = ?`, sessionID).Scan(&exists); err != nil {
		return storage.SessionRewindPlan{}, mapErr(err, sessionID, db.path)
	}

	targetRun, err := loadRunTx(ctx, tx, runID, db.path)
	if err != nil {
		return storage.SessionRewindPlan{}, err
	}
	if targetRun.SessionID != sessionID {
		return storage.SessionRewindPlan{}, domain.E(domain.CodeNotFound, "run not found in session").WithRef(runID)
	}
	// Resolve child runs up to their root run so rewind boundaries always align on whole user turns.
	for targetRun.ParentRunID != "" {
		parent, pErr := loadRunTx(ctx, tx, targetRun.ParentRunID, db.path)
		if pErr != nil {
			break
		}
		targetRun = parent
	}

	var activeCount int
	if err := tx.QueryRowContext(ctx, `
		SELECT COUNT(1) FROM runs
		WHERE session_id = ? AND status NOT IN (?, ?, ?)`,
		sessionID, domain.RunCompleted, domain.RunFailed, domain.RunCancelled).Scan(&activeCount); err != nil {
		return storage.SessionRewindPlan{}, err
	}

	var turnID, turnInput, turnCreated string
	if targetRun.TurnID != "" {
		err := tx.QueryRowContext(ctx, `SELECT id, user_input, created_at FROM turns WHERE id = ? AND session_id = ?`, targetRun.TurnID, sessionID).
			Scan(&turnID, &turnInput, &turnCreated)
		if err != nil && err != sql.ErrNoRows {
			return storage.SessionRewindPlan{}, err
		}
	}
	prompt := turnInput
	if prompt == "" {
		_ = tx.QueryRowContext(ctx, `
			SELECT content FROM messages
			WHERE session_id = ? AND kind = 'input' AND (run_id = ? OR (turn_id <> '' AND turn_id = ?))
			ORDER BY created_at ASC, id ASC LIMIT 1`,
			sessionID, targetRun.ID, targetRun.TurnID).Scan(&prompt)
	}

	cutoffCreated := formatTime(targetRun.CreatedAt)
	if turnCreated != "" && turnCreated < cutoffCreated {
		cutoffCreated = turnCreated
	}

	// Collect all turns at or after the target turn.
	dropTurnIDs := []string{}
	dropTurnSet := map[string]bool{}
	var turnRows *sql.Rows
	if turnID != "" {
		turnRows, err = tx.QueryContext(ctx, `
			SELECT id FROM turns
			WHERE session_id = ? AND (created_at > ? OR (created_at = ? AND id >= ?))
			ORDER BY created_at ASC, id ASC`, sessionID, turnCreated, turnCreated, turnID)
	} else {
		turnRows, err = tx.QueryContext(ctx, `
			SELECT id FROM turns
			WHERE session_id = ? AND created_at >= ?
			ORDER BY created_at ASC, id ASC`, sessionID, cutoffCreated)
	}
	if err != nil {
		return storage.SessionRewindPlan{}, err
	}
	for turnRows.Next() {
		var id string
		if err := turnRows.Scan(&id); err != nil {
			_ = turnRows.Close()
			return storage.SessionRewindPlan{}, err
		}
		dropTurnIDs = append(dropTurnIDs, id)
		dropTurnSet[id] = true
	}
	if err := turnRows.Err(); err != nil {
		_ = turnRows.Close()
		return storage.SessionRewindPlan{}, err
	}
	_ = turnRows.Close()

	// Collect all runs in the session at or after targetRun (or belonging to dropped turns or child of dropped runs).
	type runRef struct {
		id, parentID, turnID, created string
	}
	runRows, err := tx.QueryContext(ctx, `
		SELECT id, parent_run_id, turn_id, created_at
		FROM runs WHERE session_id = ?
		ORDER BY created_at ASC, id ASC`, sessionID)
	if err != nil {
		return storage.SessionRewindPlan{}, err
	}
	var allRuns []runRef
	for runRows.Next() {
		var r runRef
		if err := runRows.Scan(&r.id, &r.parentID, &r.turnID, &r.created); err != nil {
			_ = runRows.Close()
			return storage.SessionRewindPlan{}, err
		}
		allRuns = append(allRuns, r)
	}
	if err := runRows.Err(); err != nil {
		_ = runRows.Close()
		return storage.SessionRewindPlan{}, err
	}
	_ = runRows.Close()

	targetCreatedStr := formatTime(targetRun.CreatedAt)
	dropRunSet := map[string]bool{targetRun.ID: true}
	changed := true
	for changed {
		changed = false
		for _, r := range allRuns {
			if dropRunSet[r.id] {
				continue
			}
			if (r.turnID != "" && dropTurnSet[r.turnID]) ||
				(r.parentID != "" && dropRunSet[r.parentID]) ||
				r.created > targetCreatedStr ||
				(r.created == targetCreatedStr && r.id >= targetRun.ID) {
				dropRunSet[r.id] = true
				changed = true
			}
		}
	}
	dropRunIDs := make([]string, 0, len(dropRunSet))
	dropRootCount := 0
	for _, r := range allRuns {
		if dropRunSet[r.id] {
			dropRunIDs = append(dropRunIDs, r.id)
			if r.parentID == "" {
				dropRootCount++
			}
		}
	}

	truncatedTurns := len(dropTurnIDs)
	if truncatedTurns == 0 {
		truncatedTurns = dropRootCount
	}

	// Find the earliest pre-change workspace snapshot among dropped runs for this workspace.
	var targetSnap *storage.WorkspaceSnapshot
	if targetRun.WorkspaceID != "" && len(dropRunIDs) > 0 {
		snapRows, sErr := tx.QueryContext(ctx, `
			SELECT id, run_id, workspace_id, workspace_path, tree_oid, label, event_seq, file_count, total_bytes, created_at, capture_started_at, restore_finished_at
			FROM workspace_snapshots
			WHERE workspace_id = ?
			ORDER BY created_at ASC, id ASC`, targetRun.WorkspaceID)
		if sErr != nil {
			return storage.SessionRewindPlan{}, sErr
		}
		for snapRows.Next() {
			rec, scanErr := scanWorkspaceSnapshot(snapRows)
			if scanErr != nil {
				_ = snapRows.Close()
				return storage.SessionRewindPlan{}, scanErr
			}
			runOwner := snapshotRunOwner(rec)
			if !dropRunSet[runOwner] {
				continue
			}
			if strings.HasSuffix(rec.Label, "/pre") || strings.HasSuffix(rec.Label, "/exec_before") {
				cp := rec
				targetSnap = &cp
				break
			}
		}
		if err := snapRows.Err(); err != nil {
			_ = snapRows.Close()
			return storage.SessionRewindPlan{}, err
		}
		_ = snapRows.Close()
	}

	return storage.SessionRewindPlan{
		SessionID:      sessionID,
		TargetRun:      targetRun,
		TargetTurnID:   turnID,
		Prompt:         prompt,
		DropTurnIDs:    dropTurnIDs,
		DropRunIDs:     dropRunIDs,
		TruncatedTurns: truncatedTurns,
		TruncatedRuns:  len(dropRunIDs),
		IsLatestTurn:   dropRootCount == 1 && truncatedTurns <= 1,
		ActiveRuns:     activeCount > 0,
		TargetSnapshot: targetSnap,
	}, nil
}

func snapshotRunOwner(rec storage.WorkspaceSnapshot) string {
	if strings.HasPrefix(rec.Label, "rewind-safety/") {
		return ""
	}
	if rec.RunID != "" {
		return rec.RunID
	}
	if idx := strings.IndexByte(rec.Label, '/'); idx > 0 {
		return rec.Label[:idx]
	}
	return ""
}

func loadRunTx(ctx context.Context, tx *sql.Tx, id string, path ...string) (storage.Run, error) {
	var r storage.Run
	var budgetJSON, errJSON, created, updated string
	var status, waitReason string
	var planMode int
	var workspacePath sql.NullString
	err := tx.QueryRowContext(ctx, `
		SELECT id, parent_run_id, parent_invocation_id, session_id, turn_id, workspace_id, workspace_path, project_id,
		       worktree_base_sha, worktree_branch, worktree_path, worktree_state,
		       plan_mode, plan_source_run_id, status, wait_reason, budget_json, version, final_answer, error_json, created_at, updated_at
		FROM runs WHERE id = ?`, id).Scan(
		&r.ID, &r.ParentRunID, &r.ParentInvocationID, &r.SessionID, &r.TurnID, &r.WorkspaceID, &workspacePath, &r.ProjectID,
		&r.WorktreeBaseSHA, &r.WorktreeBranch, &r.WorktreePath, &r.WorktreeState,
		&planMode, &r.PlanSourceRunID, &status, &waitReason, &budgetJSON, &r.Version, &r.FinalAnswer, &errJSON, &created, &updated,
	)
	if err != nil {
		return storage.Run{}, mapErr(err, id, path...)
	}
	if workspacePath.Valid {
		r.WorkspacePath = workspacePath.String
	}
	r.PlanMode = planMode != 0
	r.Status = domain.RunStatus(status)
	r.WaitReason = domain.WaitReason(waitReason)
	r.CreatedAt, _ = parseTime(created)
	r.UpdatedAt, _ = parseTime(updated)
	return r, nil
}

func (db *DB) RewindSessionToRun(ctx context.Context, sessionID, runID string) (res storage.SessionRewindResult, err error) {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return storage.SessionRewindResult{}, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	plan, err := db.computeSessionRewindPlan(ctx, tx, sessionID, runID)
	if err != nil {
		return storage.SessionRewindResult{}, err
	}
	if plan.ActiveRuns {
		err = domain.E(domain.CodeConflict, "会话正在运行中，请先停止后再回滚").WithRef(sessionID)
		return storage.SessionRewindResult{}, err
	}

	if _, err = tx.ExecContext(ctx, `CREATE TEMP TABLE IF NOT EXISTS _rewind_runs (id TEXT PRIMARY KEY)`); err != nil {
		return storage.SessionRewindResult{}, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM _rewind_runs`); err != nil {
		return storage.SessionRewindResult{}, err
	}
	defer func() { _, _ = tx.ExecContext(ctx, `DROP TABLE IF EXISTS _rewind_runs`) }()

	if _, err = tx.ExecContext(ctx, `CREATE TEMP TABLE IF NOT EXISTS _rewind_turns (id TEXT PRIMARY KEY)`); err != nil {
		return storage.SessionRewindResult{}, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM _rewind_turns`); err != nil {
		return storage.SessionRewindResult{}, err
	}
	defer func() { _, _ = tx.ExecContext(ctx, `DROP TABLE IF EXISTS _rewind_turns`) }()

	for _, id := range plan.DropRunIDs {
		if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO _rewind_runs(id) VALUES(?)`, id); err != nil {
			return storage.SessionRewindResult{}, err
		}
	}
	for _, id := range plan.DropTurnIDs {
		if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO _rewind_turns(id) VALUES(?)`, id); err != nil {
			return storage.SessionRewindResult{}, err
		}
	}

	// Collect tool image artifacts to remove from disk after commit.
	var imageKeys []string
	var imageTable int
	if err = tx.QueryRowContext(ctx, `SELECT COUNT(1) FROM sqlite_master WHERE type='table' AND name='tool_image_artifacts'`).Scan(&imageTable); err != nil {
		return storage.SessionRewindResult{}, err
	}
	if imageTable == 1 {
		imgRows, qErr := tx.QueryContext(ctx, `SELECT storage_key FROM tool_image_artifacts WHERE run_id IN (SELECT id FROM _rewind_runs)`)
		if qErr != nil {
			err = qErr
			return storage.SessionRewindResult{}, err
		}
		for imgRows.Next() {
			var key string
			if err = imgRows.Scan(&key); err != nil {
				_ = imgRows.Close()
				return storage.SessionRewindResult{}, err
			}
			imageKeys = append(imageKeys, key)
		}
		if err = imgRows.Err(); err != nil {
			_ = imgRows.Close()
			return storage.SessionRewindResult{}, err
		}
		_ = imgRows.Close()
		if _, err = tx.ExecContext(ctx, `DELETE FROM tool_image_artifacts WHERE run_id IN (SELECT id FROM _rewind_runs)`); err != nil {
			return storage.SessionRewindResult{}, err
		}
	}

	// Remove history docs/index entries created by dropped turns, responses, and invocations.
	historySourceSQL := `
		SELECT id FROM _rewind_turns
		UNION SELECT 'ans_' || id FROM _rewind_turns
		UNION SELECT 'sum_' || id FROM _rewind_turns
		UNION SELECT id FROM model_responses WHERE run_id IN (SELECT id FROM _rewind_runs)
		UNION SELECT id FROM tool_invocations WHERE run_id IN (SELECT id FROM _rewind_runs)`
	if _, err = tx.ExecContext(ctx, `DELETE FROM history_exact WHERE source_id IN (`+historySourceSQL+`)`); err != nil {
		return storage.SessionRewindResult{}, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM history_fts WHERE session_id = ? AND source_id IN (`+historySourceSQL+`)`, sessionID); err != nil {
		return storage.SessionRewindResult{}, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM history_docs WHERE session_id = ? AND source_id IN (`+historySourceSQL+`)`, sessionID); err != nil {
		return storage.SessionRewindResult{}, err
	}

	// Drop run-scoped snapshots except rewind-safety markers so code undo points remain available.
	if _, err = tx.ExecContext(ctx, `
		DELETE FROM workspace_snapshots
		WHERE label NOT LIKE 'rewind-safety/%'
		  AND CASE
			WHEN run_id <> '' THEN run_id
			WHEN label LIKE 'run_%/%' THEN substr(label, 1, instr(label, '/') - 1)
			ELSE ''
		  END IN (SELECT id FROM _rewind_runs)`); err != nil {
		return storage.SessionRewindResult{}, err
	}

	// Roll back any session_memories snapshots written from dropped turns/runs.
	memRows, mErr := tx.QueryContext(ctx, `SELECT version, source_refs, state_json FROM session_memories WHERE session_id = ? ORDER BY version ASC`, sessionID)
	if mErr != nil {
		err = mErr
		return storage.SessionRewindResult{}, err
	}
	var dropMemFrom int64 = -1
	for memRows.Next() {
		var ver int64
		var refs, stateJSON string
		if err = memRows.Scan(&ver, &refs, &stateJSON); err != nil {
			_ = memRows.Close()
			return storage.SessionRewindResult{}, err
		}
		matched := false
		for _, tid := range plan.DropTurnIDs {
			if strings.Contains(refs, tid) || strings.Contains(stateJSON, tid) {
				matched = true
				break
			}
		}
		if !matched {
			for _, rid := range plan.DropRunIDs {
				if strings.Contains(refs, rid) || strings.Contains(stateJSON, rid) {
					matched = true
					break
				}
			}
		}
		if matched {
			dropMemFrom = ver
			break
		}
	}
	if err = memRows.Err(); err != nil {
		_ = memRows.Close()
		return storage.SessionRewindResult{}, err
	}
	_ = memRows.Close()
	if dropMemFrom >= 0 {
		if _, err = tx.ExecContext(ctx, `DELETE FROM session_memories WHERE session_id = ? AND version >= ?`, sessionID, dropMemFrom); err != nil {
			return storage.SessionRewindResult{}, err
		}
	}

	// Delete run- and turn-scoped child rows in strict FK order.
	// Deleting from messages triggers message_sync_delete to advance the session generation.
	deleteQueries := []struct {
		sql  string
		args []any
	}{
		{`DELETE FROM provider_continuations WHERE response_id IN (SELECT id FROM model_responses WHERE run_id IN (SELECT id FROM _rewind_runs))`, nil},
		{`DELETE FROM model_response_items WHERE response_id IN (SELECT id FROM model_responses WHERE run_id IN (SELECT id FROM _rewind_runs))`, nil},
		{`DELETE FROM model_responses WHERE run_id IN (SELECT id FROM _rewind_runs)`, nil},
		{`DELETE FROM tool_invocations WHERE run_id IN (SELECT id FROM _rewind_runs)`, nil},
		{`DELETE FROM tool_batches WHERE run_id IN (SELECT id FROM _rewind_runs)`, nil},
		{`DELETE FROM steps WHERE run_id IN (SELECT id FROM _rewind_runs)`, nil},
		{`DELETE FROM events WHERE run_id IN (SELECT id FROM _rewind_runs)`, nil},
		{`DELETE FROM checkpoints WHERE run_id IN (SELECT id FROM _rewind_runs)`, nil},
		{`DELETE FROM run_leases WHERE run_id IN (SELECT id FROM _rewind_runs)`, nil},
		{`DELETE FROM approvals WHERE run_id IN (SELECT id FROM _rewind_runs)`, nil},
		{`DELETE FROM idempotency_keys WHERE run_id IN (SELECT id FROM _rewind_runs)`, nil},
		{`DELETE FROM run_images WHERE run_id IN (SELECT id FROM _rewind_runs)`, nil},
		{`DELETE FROM scoped_grants WHERE run_id IN (SELECT id FROM _rewind_runs)`, nil},
		{`DELETE FROM summary_jobs WHERE run_id IN (SELECT id FROM _rewind_runs) OR turn_id IN (SELECT id FROM _rewind_turns)`, nil},
		{`DELETE FROM follow_ups WHERE run_id IN (SELECT id FROM _rewind_runs)`, nil},
		{`DELETE FROM goal_runs WHERE run_id IN (SELECT id FROM _rewind_runs)`, nil},
		{`DELETE FROM messages WHERE session_id = ? AND (run_id IN (SELECT id FROM _rewind_runs) OR turn_id IN (SELECT id FROM _rewind_turns))`, []any{sessionID}},
		{`DELETE FROM turn_summaries WHERE turn_id IN (SELECT id FROM _rewind_turns)`, nil},
		{`DELETE FROM runs WHERE id IN (SELECT id FROM _rewind_runs)`, nil},
		{`DELETE FROM turns WHERE id IN (SELECT id FROM _rewind_turns)`, nil},
		{`DELETE FROM session_memories WHERE session_id = ? AND NOT EXISTS (SELECT 1 FROM runs WHERE session_id = ?)`, []any{sessionID, sessionID}},
		{`UPDATE sessions SET updated_at = COALESCE((SELECT MAX(updated_at) FROM runs WHERE session_id = ?), created_at) WHERE id = ?`, []any{sessionID, sessionID}},
	}
	for _, q := range deleteQueries {
		if _, err = tx.ExecContext(ctx, q.sql, q.args...); err != nil {
			return storage.SessionRewindResult{}, err
		}
	}

	if _, err = tx.ExecContext(ctx, `DROP TABLE IF EXISTS _rewind_runs`); err != nil {
		return storage.SessionRewindResult{}, err
	}
	if _, err = tx.ExecContext(ctx, `DROP TABLE IF EXISTS _rewind_turns`); err != nil {
		return storage.SessionRewindResult{}, err
	}

	fkRows, fkErr := tx.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if fkErr != nil {
		err = fkErr
		return storage.SessionRewindResult{}, err
	}
	var violations []string
	for fkRows.Next() {
		var table, parent string
		var rowid sql.NullInt64
		var fkid int
		if err = fkRows.Scan(&table, &rowid, &parent, &fkid); err != nil {
			_ = fkRows.Close()
			return storage.SessionRewindResult{}, err
		}
		violations = append(violations, fmt.Sprintf("table=%s rowid=%v parent=%s fkid=%d", table, rowid, parent, fkid))
	}
	if err = fkRows.Err(); err != nil {
		_ = fkRows.Close()
		return storage.SessionRewindResult{}, err
	}
	_ = fkRows.Close()
	if len(violations) > 0 {
		err = fmt.Errorf("foreign key check failed: %s", strings.Join(violations, "; "))
		return storage.SessionRewindResult{}, err
	}

	if err = tx.Commit(); err != nil {
		return storage.SessionRewindResult{}, err
	}
	for _, key := range imageKeys {
		if full, pathErr := db.artifactPath(key); pathErr == nil {
			_ = os.Remove(full)
		}
	}

	return storage.SessionRewindResult{
		SessionID:    sessionID,
		TargetRunID:  plan.TargetRun.ID,
		TargetTurnID: plan.TargetTurnID,
		Prompt:       plan.Prompt,
		DeletedRuns:  len(plan.DropRunIDs),
		DeletedTurns: len(plan.DropTurnIDs),
	}, nil
}
