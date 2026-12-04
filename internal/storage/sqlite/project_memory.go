package sqlite

import (
	"context"
	"database/sql"
	"strings"
	"unicode/utf8"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func normalizeMemoryKind(kind string) (string, error) {
	k := strings.ToLower(strings.TrimSpace(kind))
	switch k {
	case storage.MemoryKindPreference, storage.MemoryKindConstraint, storage.MemoryKindFact, storage.MemoryKindDecision, storage.MemoryKindLesson:
		return k, nil
	default:
		return "", domain.E(domain.CodeInvalidArgument, "记忆类型必须是 preference、constraint、fact、decision 或 lesson")
	}
}

func normalizeMemoryScope(scope string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(scope))
	if s == "" {
		return storage.MemoryScopeProject, nil
	}
	switch s {
	case storage.MemoryScopeGlobal, storage.MemoryScopeProject:
		return s, nil
	default:
		return "", domain.E(domain.CodeInvalidArgument, "记忆作用域必须是 global 或 project")
	}
}

func normalizeMemoryOrigin(origin string) string {
	if strings.EqualFold(strings.TrimSpace(origin), storage.MemoryOriginAuto) {
		return storage.MemoryOriginAuto
	}
	return storage.MemoryOriginManual
}

func memoryContent(kind, content string) (string, string, error) {
	normKind, err := normalizeMemoryKind(kind)
	if err != nil {
		return "", "", err
	}
	content = strings.TrimSpace(content)
	if content == "" || utf8.RuneCountInString(content) > 500 || strings.ContainsRune(content, 0) {
		return "", "", domain.E(domain.CodeInvalidArgument, "请输入 1 到 500 字的记忆")
	}
	return normKind, content, nil
}

func scanProjectMemory(scanner interface{ Scan(...any) error }) (storage.ProjectMemory, error) {
	var m storage.ProjectMemory
	var pinnedInt int
	if err := scanner.Scan(
		&m.ID, &m.Scope, &m.ProjectID, &m.Kind, &m.Content,
		&m.Origin, &pinnedInt, &m.HitCount,
		&m.SourceSessionID, &m.SourceRunID, &m.UpdatedAt, &m.SourceAvailable,
	); err != nil {
		return storage.ProjectMemory{}, err
	}
	m.Pinned = pinnedInt != 0
	return m, nil
}

const memorySelectCols = `m.id, m.scope, m.project_id, m.kind, m.content,
	m.origin, m.pinned, m.hit_count,
	m.source_session_id, m.source_run_id, m.updated_at,
	(m.source_run_id <> '' AND EXISTS(SELECT 1 FROM runs r WHERE r.id = m.source_run_id AND r.session_id = m.source_session_id))`

func (db *DB) ListProjectMemories(ctx context.Context, projectID string, limit int) ([]storage.ProjectMemory, error) {
	return db.ListScopedMemories(ctx, storage.MemoryScopeProject, projectID, limit)
}

func (db *DB) ListScopedMemories(ctx context.Context, scope, projectID string, limit int) ([]storage.ProjectMemory, error) {
	if limit <= 0 {
		limit = -1
	}
	var (
		rows *sql.Rows
		err  error
	)
	switch strings.ToLower(strings.TrimSpace(scope)) {
	case storage.MemoryScopeGlobal:
		rows, err = db.sql.QueryContext(ctx, `SELECT `+memorySelectCols+`
			FROM project_memories m
			WHERE m.scope = 'global'
			ORDER BY m.pinned DESC, m.updated_at DESC, m.id DESC LIMIT ?`, limit)
	case storage.MemoryScopeProject:
		if strings.TrimSpace(projectID) == "" {
			return []storage.ProjectMemory{}, nil
		}
		rows, err = db.sql.QueryContext(ctx, `SELECT `+memorySelectCols+`
			FROM project_memories m
			WHERE m.scope = 'project' AND m.project_id = ?
			ORDER BY m.pinned DESC, m.updated_at DESC, m.id DESC LIMIT ?`, projectID, limit)
	default:
		// Combined view: global memories + current project memories.
		if strings.TrimSpace(projectID) == "" {
			rows, err = db.sql.QueryContext(ctx, `SELECT `+memorySelectCols+`
				FROM project_memories m
				WHERE m.scope = 'global'
				ORDER BY m.pinned DESC, m.updated_at DESC, m.id DESC LIMIT ?`, limit)
		} else {
			rows, err = db.sql.QueryContext(ctx, `SELECT `+memorySelectCols+`
				FROM project_memories m
				WHERE m.scope = 'global' OR (m.scope = 'project' AND m.project_id = ?)
				ORDER BY m.pinned DESC, m.updated_at DESC, m.id DESC LIMIT ?`, projectID, limit)
		}
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	items := []storage.ProjectMemory{}
	for rows.Next() {
		m, err := scanProjectMemory(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, m)
	}
	return items, rows.Err()
}

// CreateProjectMemory keeps the legacy run-confirmed insert contract.
func (db *DB) CreateProjectMemory(ctx context.Context, projectID string, source storage.Run, kind, content string) (storage.ProjectMemory, error) {
	normKind, content, err := memoryContent(kind, content)
	if err != nil {
		return storage.ProjectMemory{}, err
	}
	m := storage.ProjectMemory{
		ID:              domain.NewID("mem_"),
		Scope:           storage.MemoryScopeProject,
		ProjectID:       projectID,
		Kind:            normKind,
		Content:         content,
		Origin:          storage.MemoryOriginManual,
		SourceSessionID: source.SessionID,
		SourceRunID:     source.ID,
		SourceAvailable: true,
		UpdatedAt:       formatTime(db.now()),
	}
	result, err := db.sql.ExecContext(ctx, `INSERT INTO project_memories(
		id, scope, project_id, kind, content, origin, pinned, hit_count, source_session_id, source_run_id, updated_at)
		SELECT ?, 'project', ?, ?, ?, 'manual', 0, 0, session_id, id, ? FROM runs WHERE id = ? AND session_id = ? AND
		(project_id = ? OR (project_id = '' AND workspace_id = ? AND workspace_id <> ''))`,
		m.ID, projectID, normKind, content, m.UpdatedAt, source.ID, source.SessionID, projectID, source.WorkspaceID)
	if err = memoryAffected(result, err); err != nil {
		return storage.ProjectMemory{}, err
	}
	return m, nil
}

func (db *DB) SaveScopedMemory(ctx context.Context, input storage.SaveMemoryInput) (storage.ProjectMemory, error) {
	scope, err := normalizeMemoryScope(input.Scope)
	if err != nil {
		return storage.ProjectMemory{}, err
	}
	normKind, content, err := memoryContent(input.Kind, input.Content)
	if err != nil {
		return storage.ProjectMemory{}, err
	}
	projectID := strings.TrimSpace(input.ProjectID)
	if scope == storage.MemoryScopeGlobal {
		projectID = ""
	} else if projectID == "" {
		return storage.ProjectMemory{}, domain.E(domain.CodeConflict, "当前没有可用的项目工作区，无法保存项目记忆")
	}
	origin := normalizeMemoryOrigin(input.Origin)
	pinnedInt := 0
	if input.Pinned {
		pinnedInt = 1
	}
	nowStr := formatTime(db.now())
	id := domain.NewID("mem_")

	// Deduplicate exact same scope + project + content so repeated auto-reflection is idempotent.
	var existingID string
	err = db.sql.QueryRowContext(ctx, `
		SELECT id FROM project_memories
		WHERE scope = ? AND project_id = ? AND lower(trim(content)) = lower(trim(?))
		LIMIT 1`, scope, projectID, content).Scan(&existingID)
	if err == nil && existingID != "" {
		_, err = db.sql.ExecContext(ctx, `
			UPDATE project_memories
			SET kind = ?, content = ?, pinned = CASE WHEN ? = 1 THEN 1 ELSE pinned END, updated_at = ?
			WHERE id = ?`, normKind, content, pinnedInt, nowStr, existingID)
		if err != nil {
			return storage.ProjectMemory{}, err
		}
		return db.getMemoryByID(ctx, existingID)
	}

	_, err = db.sql.ExecContext(ctx, `INSERT INTO project_memories(
		id, scope, project_id, kind, content, origin, pinned, hit_count, source_session_id, source_run_id, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?)`,
		id, scope, projectID, normKind, content, origin, pinnedInt,
		strings.TrimSpace(input.SourceSessionID), strings.TrimSpace(input.SourceRunID), nowStr)
	if err != nil {
		return storage.ProjectMemory{}, err
	}
	return db.getMemoryByID(ctx, id)
}

func (db *DB) getMemoryByID(ctx context.Context, id string) (storage.ProjectMemory, error) {
	row := db.sql.QueryRowContext(ctx, `SELECT `+memorySelectCols+` FROM project_memories m WHERE m.id = ?`, id)
	m, err := scanProjectMemory(row)
	if err != nil {
		return storage.ProjectMemory{}, mapErr(err, id)
	}
	return m, nil
}

func (db *DB) UpdateProjectMemory(ctx context.Context, projectID, id, kind, content string) error {
	_, err := db.UpdateScopedMemory(ctx, projectID, id, storage.UpdateMemoryPatch{Kind: kind, Content: content})
	return err
}

func (db *DB) UpdateScopedMemory(ctx context.Context, projectID, id string, patch storage.UpdateMemoryPatch) (storage.ProjectMemory, error) {
	normKind, content, err := memoryContent(patch.Kind, patch.Content)
	if err != nil {
		return storage.ProjectMemory{}, err
	}
	current, err := db.getMemoryByID(ctx, id)
	if err != nil {
		return storage.ProjectMemory{}, domain.E(domain.CodeNotFound, "未找到此项目中的记忆或来源")
	}
	if current.Scope == storage.MemoryScopeProject && current.ProjectID != projectID {
		return storage.ProjectMemory{}, domain.E(domain.CodeNotFound, "未找到此项目中的记忆或来源")
	}
	nextScope := current.Scope
	nextProjectID := current.ProjectID
	if strings.TrimSpace(patch.Scope) != "" {
		ns, serr := normalizeMemoryScope(patch.Scope)
		if serr != nil {
			return storage.ProjectMemory{}, serr
		}
		nextScope = ns
		if nextScope == storage.MemoryScopeGlobal {
			nextProjectID = ""
		} else {
			if strings.TrimSpace(projectID) == "" {
				return storage.ProjectMemory{}, domain.E(domain.CodeConflict, "当前没有可用的项目工作区")
			}
			nextProjectID = projectID
		}
	}
	pinnedInt := 0
	if patch.Pinned != nil {
		if *patch.Pinned {
			pinnedInt = 1
		}
	} else if current.Pinned {
		pinnedInt = 1
	}
	res, err := db.sql.ExecContext(ctx, `
		UPDATE project_memories
		SET scope = ?, project_id = ?, kind = ?, content = ?, pinned = ?, updated_at = ?
		WHERE id = ?`,
		nextScope, nextProjectID, normKind, content, pinnedInt, formatTime(db.now()), id)
	if err = memoryAffected(res, err); err != nil {
		return storage.ProjectMemory{}, err
	}
	return db.getMemoryByID(ctx, id)
}

func (db *DB) DeleteProjectMemory(ctx context.Context, projectID, id string) error {
	return db.DeleteScopedMemory(ctx, projectID, id)
}

func (db *DB) DeleteScopedMemory(ctx context.Context, projectID, id string) error {
	res, err := db.sql.ExecContext(ctx, `
		DELETE FROM project_memories
		WHERE id = ? AND (scope = 'global' OR (scope = 'project' AND project_id = ?))`,
		id, projectID)
	return memoryAffected(res, err)
}

func (db *DB) RecordMemoryHits(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stmt, err := tx.PrepareContext(ctx, `UPDATE project_memories SET hit_count = hit_count + 1 WHERE id = ?`)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	for _, id := range ids {
		if strings.TrimSpace(id) == "" {
			continue
		}
		if _, err := stmt.ExecContext(ctx, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func memoryAffected(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return domain.E(domain.CodeNotFound, "未找到此项目中的记忆或来源")
	}
	return err
}
