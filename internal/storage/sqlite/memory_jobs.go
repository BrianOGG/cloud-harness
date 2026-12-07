package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/security"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

const memoryJobSelectCols = `id, scope, project_id, kind, status, attempts,
	preview_json, result_json, last_error, created_at, updated_at`

func scanMemoryJob(scanner interface{ Scan(...any) error }) (storage.MemoryJob, error) {
	var job storage.MemoryJob
	var previewJSON, resultJSON, createdAt, updatedAt string
	if err := scanner.Scan(
		&job.ID, &job.Scope, &job.ProjectID, &job.Kind, &job.Status, &job.Attempts,
		&previewJSON, &resultJSON, &job.LastError, &createdAt, &updatedAt,
	); err != nil {
		return storage.MemoryJob{}, err
	}
	if strings.TrimSpace(previewJSON) != "" {
		if err := json.Unmarshal([]byte(previewJSON), &job.Preview); err != nil {
			return storage.MemoryJob{}, err
		}
	}
	if job.Preview.Operations == nil {
		job.Preview.Operations = []storage.MemoryOperation{}
	}
	if strings.TrimSpace(resultJSON) != "" && strings.TrimSpace(resultJSON) != "null" {
		job.Result = json.RawMessage(resultJSON)
	}
	var err error
	if job.CreatedAt, err = parseTime(createdAt); err != nil {
		return storage.MemoryJob{}, err
	}
	if job.UpdatedAt, err = parseTime(updatedAt); err != nil {
		return storage.MemoryJob{}, err
	}
	return job, nil
}

func redactMemoryPreview(preview storage.MemoryPreview) storage.MemoryPreview {
	operations := append([]storage.MemoryOperation(nil), preview.Operations...)
	for i := range operations {
		operations[i].Before = security.Redact(operations[i].Before)
		operations[i].After = security.Redact(operations[i].After)
		operations[i].Reason = security.Redact(operations[i].Reason)
		if operations[i].SourceBefores != nil {
			befores := make(map[string]string, len(operations[i].SourceBefores))
			for id, before := range operations[i].SourceBefores {
				befores[id] = security.Redact(before)
			}
			operations[i].SourceBefores = befores
		}
	}
	return storage.MemoryPreview{Operations: operations}
}

func redactMemoryResult(raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) == 0 || strings.TrimSpace(string(raw)) == "null" {
		return nil, nil
	}
	if !json.Valid(raw) {
		return nil, domain.E(domain.CodeInvalidArgument, "memory job result must be valid JSON")
	}
	var value any
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return nil, domain.E(domain.CodeInvalidArgument, "memory job result must be valid JSON")
	}
	var redact func(any) any
	redact = func(node any) any {
		switch typed := node.(type) {
		case string:
			return security.Redact(typed)
		case []any:
			for i := range typed {
				typed[i] = redact(typed[i])
			}
			return typed
		case map[string]any:
			for key, child := range typed {
				typed[key] = redact(child)
			}
			return typed
		default:
			return node
		}
	}
	encoded, err := json.Marshal(redact(value))
	return json.RawMessage(encoded), err
}

func (db *DB) SaveMemoryJob(ctx context.Context, job storage.MemoryJob) error {
	if job.CreatedAt.IsZero() {
		job.CreatedAt = db.now()
	}
	if job.UpdatedAt.IsZero() {
		job.UpdatedAt = job.CreatedAt
	}
	job.Preview = redactMemoryPreview(job.Preview)
	if job.Preview.Operations == nil {
		job.Preview.Operations = []storage.MemoryOperation{}
	}
	previewJSON, err := json.Marshal(job.Preview)
	if err != nil {
		return err
	}
	result, err := redactMemoryResult(job.Result)
	if err != nil {
		return err
	}
	resultJSON := strings.TrimSpace(string(result))
	if resultJSON == "" {
		resultJSON = "null"
	}
	_, err = db.sql.ExecContext(ctx, `INSERT INTO memory_jobs(
		id, scope, project_id, kind, status, attempts, preview_json, result_json, last_error, created_at, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		job.ID, job.Scope, job.ProjectID, job.Kind, job.Status, job.Attempts,
		string(previewJSON), resultJSON, security.Redact(job.LastError), formatTime(job.CreatedAt), formatTime(job.UpdatedAt))
	return err
}

func (db *DB) GetMemoryJob(ctx context.Context, id string) (storage.MemoryJob, error) {
	job, err := scanMemoryJob(db.sql.QueryRowContext(ctx, `SELECT `+memoryJobSelectCols+` FROM memory_jobs WHERE id = ?`, id))
	if err != nil {
		return storage.MemoryJob{}, mapErr(err, id, db.path)
	}
	return job, nil
}

func (db *DB) ListMemoryJobs(ctx context.Context, scope, projectID string, limit int) ([]storage.MemoryJob, error) {
	if limit <= 0 {
		limit = 50
	}
	where := `1 = 1`
	args := []any{}
	scope = strings.ToLower(strings.TrimSpace(scope))
	projectID = strings.TrimSpace(projectID)
	if scope != "" && scope != storage.MemoryScopeAll {
		where += ` AND scope = ?`
		args = append(args, scope)
	}
	if projectID != "" {
		where += ` AND project_id = ?`
		args = append(args, projectID)
	}
	args = append(args, limit)
	rows, err := db.sql.QueryContext(ctx, `SELECT `+memoryJobSelectCols+`
		FROM memory_jobs WHERE `+where+`
		ORDER BY created_at DESC, id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	jobs := []storage.MemoryJob{}
	for rows.Next() {
		job, err := scanMemoryJob(rows)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, job)
	}
	return jobs, rows.Err()
}

// ListOpenMemoryJobs returns only previews that still need scheduling or retry,
// so recovery/open-job lookup is not hidden behind a page of completed jobs.
func (db *DB) ListOpenMemoryJobs(ctx context.Context, scope, projectID string, limit int) ([]storage.MemoryJob, error) {
	if limit <= 0 {
		limit = 50
	}
	where := `kind = 'preview' AND (status IN ('pending', 'running') OR (status = 'failed' AND attempts < 3))`
	args := []any{}
	scope = strings.ToLower(strings.TrimSpace(scope))
	projectID = strings.TrimSpace(projectID)
	if scope != "" && scope != storage.MemoryScopeAll {
		where += ` AND scope = ?`
		args = append(args, scope)
	}
	if projectID != "" {
		where += ` AND project_id = ?`
		args = append(args, projectID)
	}
	args = append(args, limit)
	rows, err := db.sql.QueryContext(ctx, `SELECT `+memoryJobSelectCols+`
		FROM memory_jobs WHERE `+where+`
		ORDER BY created_at ASC, id ASC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	jobs := []storage.MemoryJob{}
	for rows.Next() {
		job, err := scanMemoryJob(rows)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, job)
	}
	return jobs, rows.Err()
}

func (db *DB) UpdateMemoryJob(ctx context.Context, job storage.MemoryJob) error {
	job.Preview = redactMemoryPreview(job.Preview)
	if job.Preview.Operations == nil {
		job.Preview.Operations = []storage.MemoryOperation{}
	}
	previewJSON, err := json.Marshal(job.Preview)
	if err != nil {
		return err
	}
	result, err := redactMemoryResult(job.Result)
	if err != nil {
		return err
	}
	resultJSON := strings.TrimSpace(string(result))
	if resultJSON == "" {
		resultJSON = "null"
	}
	res, err := db.sql.ExecContext(ctx, `UPDATE memory_jobs SET
		scope = ?, project_id = ?, kind = ?, status = ?, attempts = ?, preview_json = ?,
		result_json = ?, last_error = ?, updated_at = ? WHERE id = ?`,
		job.Scope, job.ProjectID, job.Kind, job.Status, job.Attempts, string(previewJSON),
		resultJSON, security.Redact(job.LastError), formatTime(job.UpdatedAt), job.ID)
	return memoryAffected(res, err)
}

func (db *DB) DeleteMemoryJob(ctx context.Context, id string) error {
	res, err := db.sql.ExecContext(ctx, `DELETE FROM memory_jobs WHERE id = ?`, id)
	return memoryAffected(res, err)
}

type memoryJobState struct {
	content   string
	status    string
	scope     string
	projectID string
	kind      string
	pinned    bool
	sessionID string
	runID     string
}

func readMemoryJobState(ctx context.Context, tx *sql.Tx, id string, path ...string) (memoryJobState, error) {
	var state memoryJobState
	var pinned int
	err := tx.QueryRowContext(ctx, `SELECT content, status, scope, project_id, kind, pinned,
		source_session_id, source_run_id FROM project_memories WHERE id = ?`, id).
		Scan(&state.content, &state.status, &state.scope, &state.projectID, &state.kind, &pinned, &state.sessionID, &state.runID)
	if err != nil {
		return memoryJobState{}, mapErr(err, id, path...)
	}
	state.pinned = pinned != 0
	return state, nil
}

// ApplyMemoryOperations is the single optimistic apply boundary. All selected
// operations commit together or none do. Already-applied operation ids are
// recognized before checking their now-stale before images, making retries
// idempotent even after another editor has changed the memory again.
func (db *DB) ApplyMemoryOperations(ctx context.Context, jobID string, operationIDs []string, now time.Time) (storage.MemoryJob, error) {
	if len(operationIDs) == 0 {
		return storage.MemoryJob{}, domain.E(domain.CodeInvalidArgument, "operation_ids must contain at least one operation id")
	}
	if now.IsZero() {
		now = db.now()
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return storage.MemoryJob{}, err
	}
	defer func() { _ = tx.Rollback() }()

	job, err := scanMemoryJob(tx.QueryRowContext(ctx, `SELECT `+memoryJobSelectCols+` FROM memory_jobs WHERE id = ?`, jobID))
	if err != nil {
		return storage.MemoryJob{}, mapErr(err, jobID, db.path)
	}
	if job.Status != storage.MemoryJobDone && job.Status != storage.MemoryJobApplied {
		return storage.MemoryJob{}, domain.E(domain.CodeConflict, "only a completed consolidation preview can be applied").WithRef(jobID)
	}

	operations := map[string]storage.MemoryOperation{}
	for _, op := range job.Preview.Operations {
		if op.ID == "" {
			return storage.MemoryJob{}, domain.E(domain.CodeCorrupt, "consolidation preview contains an operation without an id").WithRef(jobID)
		}
		if _, exists := operations[op.ID]; exists {
			return storage.MemoryJob{}, domain.E(domain.CodeCorrupt, "consolidation preview contains duplicate operation ids").WithRef(jobID)
		}
		operations[op.ID] = op
	}
	requested := make([]string, 0, len(operationIDs))
	requestedSet := map[string]struct{}{}
	for _, id := range operationIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			return storage.MemoryJob{}, domain.E(domain.CodeInvalidArgument, "operation_ids must not contain blank ids")
		}
		if _, ok := requestedSet[id]; ok {
			continue
		}
		if _, ok := operations[id]; !ok {
			return storage.MemoryJob{}, domain.E(domain.CodeInvalidArgument, "unknown consolidation operation id").WithRef(id)
		}
		requestedSet[id] = struct{}{}
		requested = append(requested, id)
	}

	result := storage.MemoryApplyResult{ConsolidationID: job.ID}
	if len(job.Result) > 0 {
		if err := json.Unmarshal(job.Result, &result); err != nil {
			return storage.MemoryJob{}, domain.E(domain.CodeCorrupt, "stored consolidation result is invalid").WithRef(jobID)
		}
	}
	already := map[string]struct{}{}
	for _, id := range result.AppliedOperationIDs {
		already[id] = struct{}{}
	}
	pending := make([]storage.MemoryOperation, 0, len(requested))
	for _, op := range job.Preview.Operations {
		id := op.ID
		if _, ok := requestedSet[id]; !ok {
			continue
		}
		if _, ok := already[id]; ok {
			continue
		}
		pending = append(pending, op)
	}
	if len(pending) == 0 {
		return job, nil
	}

	nowStr := formatTime(now)
	for _, op := range pending {
		typ := strings.ToLower(strings.TrimSpace(op.Type))
		switch typ {
		case storage.MemoryOperationMerge, storage.MemoryOperationCompress, storage.MemoryOperationUpdate,
			storage.MemoryOperationArchive, storage.MemoryOperationPromote, storage.MemoryOperationRestore:
		default:
			return storage.MemoryJob{}, domain.E(domain.CodeInvalidArgument, "unsupported consolidation operation type").WithRef(op.ID)
		}
		target, err := readMemoryJobState(ctx, tx, op.MemoryID, db.path)
		if err != nil {
			return storage.MemoryJob{}, err
		}
		if typ == storage.MemoryOperationRestore {
			if target.status != storage.MemoryStatusArchived {
				return storage.MemoryJob{}, domain.E(domain.CodeConflict, "memory changed after preview; regenerate the consolidation").WithRef(op.ID)
			}
		} else if target.status != storage.MemoryStatusActive {
			return storage.MemoryJob{}, domain.E(domain.CodeConflict, "memory changed after preview; regenerate the consolidation").WithRef(op.ID)
		}
		if job.Scope == storage.MemoryScopeProject && target.scope == storage.MemoryScopeProject && target.projectID != job.ProjectID {
			return storage.MemoryJob{}, domain.E(domain.CodeConflict, "operation is outside the consolidation project").WithRef(op.ID)
		}
		if security.Redact(target.content) != security.Redact(op.Before) {
			return storage.MemoryJob{}, domain.E(domain.CodeConflict, "memory content changed after preview; regenerate the consolidation").WithRef(op.ID)
		}

		sourceIDs := make([]string, 0, len(op.SourceMemoryIDs))
		sourceStates := map[string]memoryJobState{}
		for _, sourceID := range op.SourceMemoryIDs {
			sourceID = strings.TrimSpace(sourceID)
			if sourceID == "" || sourceID == op.MemoryID {
				continue
			}
			if _, ok := sourceStates[sourceID]; ok {
				continue
			}
			source, err := readMemoryJobState(ctx, tx, sourceID, db.path)
			if err != nil {
				return storage.MemoryJob{}, err
			}
			if source.status != storage.MemoryStatusActive {
				return storage.MemoryJob{}, domain.E(domain.CodeConflict, "merge source changed after preview; regenerate the consolidation").WithRef(op.ID)
			}
			if job.Scope == storage.MemoryScopeProject && source.scope == storage.MemoryScopeProject && source.projectID != job.ProjectID {
				return storage.MemoryJob{}, domain.E(domain.CodeConflict, "merge source is outside the consolidation project").WithRef(op.ID)
			}
			if before, ok := op.SourceBefores[sourceID]; ok && security.Redact(source.content) != security.Redact(before) {
				return storage.MemoryJob{}, domain.E(domain.CodeConflict, "merge source content changed after preview; regenerate the consolidation").WithRef(op.ID)
			}
			sourceIDs = append(sourceIDs, sourceID)
			sourceStates[sourceID] = source
		}

		audit := storage.MemoryAppliedOperation{MemoryOperation: op, AppliedAt: nowStr}
		switch typ {
		case storage.MemoryOperationArchive:
			reason := strings.TrimSpace(op.Reason)
			if reason == "" {
				reason = "consolidation archive"
			}
			if _, err := tx.ExecContext(ctx, `UPDATE project_memories
				SET status = 'archived', archive_reason = ?, updated_at = ? WHERE id = ? AND status = 'active'`,
				security.Redact(reason), nowStr, op.MemoryID); err != nil {
				return storage.MemoryJob{}, err
			}
		case storage.MemoryOperationRestore:
			if _, err := tx.ExecContext(ctx, `UPDATE project_memories
				SET status = 'active', archive_reason = '', updated_at = ? WHERE id = ?`, nowStr, op.MemoryID); err != nil {
				return storage.MemoryJob{}, err
			}
		default:
			after := strings.TrimSpace(op.After)
			if after == "" && typ == storage.MemoryOperationPromote {
				after = target.content
			}
			kind := strings.TrimSpace(op.Kind)
			if kind == "" {
				kind = target.kind
			}
			normKind, content, err := memoryContent(kind, security.Redact(after))
			if err != nil {
				return storage.MemoryJob{}, err
			}
			nextScope, nextProjectID := target.scope, target.projectID
			pinned := target.pinned
			if typ == storage.MemoryOperationPromote {
				nextScope, nextProjectID = storage.MemoryScopeGlobal, ""
				if op.Pinned != nil {
					pinned = *op.Pinned
				}
			}
			pinnedInt := 0
			if pinned {
				pinnedInt = 1
			}
			if _, err := tx.ExecContext(ctx, `UPDATE project_memories SET
				scope = ?, project_id = ?, kind = ?, content = ?, pinned = ?, updated_at = ? WHERE id = ?`,
				nextScope, nextProjectID, normKind, content, pinnedInt, nowStr, op.MemoryID); err != nil {
				return storage.MemoryJob{}, err
			}
			if typ == storage.MemoryOperationMerge || typ == storage.MemoryOperationPromote {
				for _, sourceID := range sourceIDs {
					source := sourceStates[sourceID]
					reason := strings.TrimSpace(op.Reason)
					if reason == "" {
						reason = typ + " into " + op.MemoryID
					}
					if _, err := tx.ExecContext(ctx, `UPDATE project_memories
						SET status = 'archived', archive_reason = ?, updated_at = ? WHERE id = ? AND status = 'active'`,
						security.Redact(reason), nowStr, sourceID); err != nil {
						return storage.MemoryJob{}, err
					}
					audit.ArchivedSources = append(audit.ArchivedSources, storage.MemorySourceRecord{
						ID: sourceID, Scope: source.scope, ProjectID: source.projectID,
						SourceSessionID: source.sessionID, SourceRunID: source.runID,
						Before: security.Redact(source.content),
					})
				}
			}
			audit.After = content
			if audit.Kind == "" {
				audit.Kind = normKind
			}
			if typ == storage.MemoryOperationPromote {
				audit.Scope = storage.MemoryScopeGlobal
				audit.ProjectID = ""
			}
		}
		result.Operations = append(result.Operations, audit)
		result.AppliedOperationIDs = append(result.AppliedOperationIDs, op.ID)
		already[op.ID] = struct{}{}
	}

	result.AppliedAt = nowStr
	resultJSON, err := json.Marshal(result)
	if err != nil {
		return storage.MemoryJob{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE memory_jobs
		SET status = 'applied', result_json = ?, updated_at = ? WHERE id = ?`,
		string(resultJSON), nowStr, jobID); err != nil {
		return storage.MemoryJob{}, err
	}
	if err := tx.Commit(); err != nil {
		return storage.MemoryJob{}, err
	}
	return db.GetMemoryJob(ctx, jobID)
}
