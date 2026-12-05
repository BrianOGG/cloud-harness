package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

// RunPublicChoices contains only the runtime choices exposed by run views.
type RunPublicChoices struct {
	ApprovalMode    string
	ReasoningEffort string
	Workspace       string
}

const checkpointChoicesJSON = `CASE WHEN json_valid(snapshot_json) THEN snapshot_json ELSE '{}' END`

func (db *DB) RunPublicChoices(ctx context.Context, runID string) (RunPublicChoices, error) {
	var choices RunPublicChoices
	err := db.sql.QueryRowContext(ctx, `SELECT
		COALESCE(json_extract(`+checkpointChoicesJSON+`, '$.approval_mode'), ''),
		COALESCE(json_extract(`+checkpointChoicesJSON+`, '$.reasoning_effort'), ''),
		COALESCE(json_extract(`+checkpointChoicesJSON+`, '$.policy.workspace'), '')
		FROM checkpoints WHERE run_id = ?
		ORDER BY version DESC, created_at DESC, rowid DESC LIMIT 1`, runID).
		Scan(&choices.ApprovalMode, &choices.ReasoningEffort, &choices.Workspace)
	if err == sql.ErrNoRows {
		return choices, nil
	}
	return choices, err
}

func (db *DB) RunPublicChoicesBatch(ctx context.Context, runIDs []string) (map[string]RunPublicChoices, error) {
	out := make(map[string]RunPublicChoices, len(runIDs))
	for _, id := range runIDs {
		out[id] = RunPublicChoices{}
	}
	// Stay below SQLite's bound-parameter limit even for very large sessions.
	for start := 0; start < len(runIDs); start += 500 {
		end := min(start+500, len(runIDs))
		chunk, err := db.runPublicChoicesBatchChunk(ctx, runIDs[start:end])
		if err != nil {
			return nil, err
		}
		for id, choices := range chunk {
			out[id] = choices
		}
	}
	return out, nil
}

func (db *DB) runPublicChoicesBatchChunk(ctx context.Context, runIDs []string) (map[string]RunPublicChoices, error) {
	out := make(map[string]RunPublicChoices, len(runIDs))
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(runIDs)), ",")
	args := make([]any, len(runIDs))
	for i, id := range runIDs {
		args[i] = id
	}
	rows, err := db.sql.QueryContext(ctx, `SELECT run_id,
		COALESCE(json_extract(`+checkpointChoicesJSON+`, '$.approval_mode'), ''),
		COALESCE(json_extract(`+checkpointChoicesJSON+`, '$.reasoning_effort'), ''),
		COALESCE(json_extract(`+checkpointChoicesJSON+`, '$.policy.workspace'), '')
		FROM checkpoints c WHERE c.run_id IN (`+placeholders+`)
		AND c.rowid = (SELECT c2.rowid FROM checkpoints c2 WHERE c2.run_id = c.run_id
			ORDER BY c2.version DESC, c2.created_at DESC, c2.rowid DESC LIMIT 1)`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id string
		var choices RunPublicChoices
		if err := rows.Scan(&id, &choices.ApprovalMode, &choices.ReasoningEffort, &choices.Workspace); err != nil {
			return nil, err
		}
		out[id] = choices
	}
	return out, rows.Err()
}

// EventsByType reads only one event type for a run, ordered by sequence.
func (db *DB) EventsByType(ctx context.Context, runID, eventType string) ([]storage.Event, error) {
	rows, err := db.sql.QueryContext(ctx, `SELECT event_id, run_id, seq, batch_id, invocation_id, type, payload_json, classification, created_at
		FROM events WHERE run_id = ? AND type = ? ORDER BY seq ASC`, runID, eventType)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []storage.Event
	for rows.Next() {
		var ev storage.Event
		var payload, created string
		if err := rows.Scan(&ev.ID, &ev.RunID, &ev.Seq, &ev.BatchID, &ev.InvocationID, &ev.Type, &payload, &ev.Classification, &created); err != nil {
			return nil, err
		}
		ev.Payload = json.RawMessage(payload)
		if ev.Classification == "" {
			ev.Classification = "internal"
		}
		ev.CreatedAt, _ = parseTime(created)
		ev.Persistent = true
		out = append(out, ev)
	}
	return out, rows.Err()
}

// SessionTurn is the joined projection needed to build recent history.
type SessionTurn struct {
	TurnID    string
	User      string
	Answer    string
	CreatedAt string
	Status    domain.RunStatus
}

// RecentSessionTurns returns at most limit distinct root turns newest-first.
func (db *DB) RecentSessionTurns(ctx context.Context, sessionID, excludeTurn string, limit int) ([]SessionTurn, error) {
	if limit <= 0 {
		return nil, nil
	}
	rows, err := db.sql.QueryContext(ctx, `WITH ranked AS (
		SELECT r.turn_id, r.created_at, r.status, r.final_answer, h.raw_text AS user_input,
			COALESCE(a.raw_text, '') AS answer,
			ROW_NUMBER() OVER (PARTITION BY r.turn_id ORDER BY r.created_at, r.id) AS position
		FROM runs r
		JOIN history_docs h ON h.source_id = r.turn_id AND h.session_id = r.session_id
		LEFT JOIN history_docs a ON a.source_id = 'ans_' || r.turn_id AND a.session_id = r.session_id
		WHERE r.session_id = ? AND r.parent_run_id = '' AND r.turn_id <> ? AND trim(h.raw_text) <> ''
	)
	SELECT turn_id, user_input, COALESCE(NULLIF(final_answer, ''), answer), created_at, status
	FROM ranked WHERE position = 1 ORDER BY created_at DESC, turn_id DESC LIMIT ?`, sessionID, excludeTurn, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []SessionTurn
	for rows.Next() {
		var turn SessionTurn
		if err := rows.Scan(&turn.TurnID, &turn.User, &turn.Answer, &turn.CreatedAt, &turn.Status); err != nil {
			return nil, err
		}
		turn.User = redactHistoryText(turn.User)
		turn.Answer = redactHistoryText(turn.Answer)
		out = append(out, turn)
	}
	return out, rows.Err()
}
