package sqlite

import (
	"context"
	"database/sql"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/history"
	"github.com/BrianOGG/cloud-harness/internal/security"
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
		&m.Origin, &pinnedInt, &m.HitCount, &m.LastHitAt, &m.Status,
		&m.ArchiveReason, &m.SourceSessionID, &m.SourceRunID, &m.UpdatedAt, &m.SourceAvailable,
	); err != nil {
		return storage.ProjectMemory{}, err
	}
	m.Pinned = pinnedInt != 0
	return m, nil
}

const memorySelectCols = `m.id, m.scope, m.project_id, m.kind, m.content,
	m.origin, m.pinned, m.hit_count, m.last_hit_at, m.status, m.archive_reason,
	m.source_session_id, m.source_run_id, m.updated_at,
	(m.source_run_id <> '' AND EXISTS(SELECT 1 FROM runs r WHERE r.id = m.source_run_id AND r.session_id = m.source_session_id))`

func memoryScopeWhere(scope, projectID string) (string, []any) {
	scope = strings.ToLower(strings.TrimSpace(scope))
	projectID = strings.TrimSpace(projectID)
	switch scope {
	case storage.MemoryScopeGlobal:
		return `m.scope = 'global'`, nil
	case storage.MemoryScopeProject:
		if projectID == "" {
			return `0 = 1`, nil
		}
		return `m.scope = 'project' AND m.project_id = ?`, []any{projectID}
	default:
		if projectID == "" {
			return `m.scope = 'global'`, nil
		}
		return `(m.scope = 'global' OR (m.scope = 'project' AND m.project_id = ?))`, []any{projectID}
	}
}

func (db *DB) ListProjectMemories(ctx context.Context, projectID string, limit int) ([]storage.ProjectMemory, error) {
	return db.ListScopedMemories(ctx, storage.MemoryScopeProject, projectID, limit)
}

func (db *DB) ListScopedMemories(ctx context.Context, scope, projectID string, limit int) ([]storage.ProjectMemory, error) {
	return db.ListScopedMemoriesWithOptions(ctx, scope, projectID, limit, storage.MemoryListOptions{})
}

func (db *DB) ListScopedMemoriesIncludingArchived(ctx context.Context, scope, projectID string, limit int) ([]storage.ProjectMemory, error) {
	return db.ListScopedMemoriesWithOptions(ctx, scope, projectID, limit, storage.MemoryListOptions{IncludeArchived: true})
}

func (db *DB) ListScopedMemoriesWithOptions(ctx context.Context, scope, projectID string, limit int, opts storage.MemoryListOptions) ([]storage.ProjectMemory, error) {
	if limit <= 0 {
		limit = -1
	}
	where, args := memoryScopeWhere(scope, projectID)
	if !opts.IncludeArchived {
		where += ` AND m.status = 'active'`
	}
	rows, err := db.sql.QueryContext(ctx, `SELECT `+memorySelectCols+`
		FROM project_memories m
		WHERE `+where+`
		ORDER BY m.pinned DESC, m.updated_at DESC, m.id DESC LIMIT ?`, append(args, limit)...)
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
	normKind, content, err := memoryContent(kind, security.Redact(strings.TrimSpace(content)))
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
		Status:          storage.MemoryStatusActive,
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
	return db.getMemoryByID(ctx, m.ID)
}

func (db *DB) SaveScopedMemory(ctx context.Context, input storage.SaveMemoryInput) (storage.ProjectMemory, error) {
	scope, err := normalizeMemoryScope(input.Scope)
	if err != nil {
		return storage.ProjectMemory{}, err
	}
	normKind, content, err := memoryContent(input.Kind, security.Redact(strings.TrimSpace(input.Content)))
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
		ORDER BY status = 'active' DESC, updated_at DESC, id DESC LIMIT 1`, scope, projectID, content).Scan(&existingID)
	if err == nil && existingID != "" {
		_, err = db.sql.ExecContext(ctx, `
			UPDATE project_memories
			SET kind = ?, content = ?, pinned = CASE WHEN ? = 1 THEN 1 ELSE pinned END,
				status = 'active', archive_reason = '', updated_at = ?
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
		return storage.ProjectMemory{}, mapErr(err, id, db.path)
	}
	return m, nil
}

func (db *DB) UpdateProjectMemory(ctx context.Context, projectID, id, kind, content string) error {
	_, err := db.UpdateScopedMemory(ctx, projectID, id, storage.UpdateMemoryPatch{Kind: kind, Content: content})
	return err
}

func (db *DB) UpdateScopedMemory(ctx context.Context, projectID, id string, patch storage.UpdateMemoryPatch) (storage.ProjectMemory, error) {
	normKind, content, err := memoryContent(patch.Kind, security.Redact(strings.TrimSpace(patch.Content)))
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

// ArchiveMemory performs a reversible soft archive. Archived rows disappear from
// default listings and recall but remain available for audit and restoration.
func (db *DB) ArchiveMemory(ctx context.Context, projectID, id, reason string) (storage.ProjectMemory, error) {
	projectID = strings.TrimSpace(projectID)
	current, err := db.getMemoryByID(ctx, id)
	if err != nil {
		return storage.ProjectMemory{}, err
	}
	if current.Scope == storage.MemoryScopeProject && current.ProjectID != projectID {
		return storage.ProjectMemory{}, domain.E(domain.CodeNotFound, "未找到此项目中的记忆或来源").WithRef(id)
	}
	if current.Status == storage.MemoryStatusArchived {
		return current, nil
	}
	reason = strings.TrimSpace(security.Redact(reason))
	if reason == "" {
		reason = "archived"
	}
	if utf8.RuneCountInString(reason) > 500 {
		reason = string([]rune(reason)[:500])
	}
	res, err := db.sql.ExecContext(ctx, `
		UPDATE project_memories
		SET status = 'archived', archive_reason = ?, updated_at = ?
		WHERE id = ? AND status = 'active'
			AND (scope = 'global' OR (scope = 'project' AND project_id = ?))`,
		reason, formatTime(db.now()), id, projectID)
	if err = memoryAffected(res, err); err != nil {
		return storage.ProjectMemory{}, err
	}
	return db.getMemoryByID(ctx, id)
}

func (db *DB) RestoreMemory(ctx context.Context, projectID, id string) (storage.ProjectMemory, error) {
	projectID = strings.TrimSpace(projectID)
	current, err := db.getMemoryByID(ctx, id)
	if err != nil {
		return storage.ProjectMemory{}, err
	}
	if current.Scope == storage.MemoryScopeProject && current.ProjectID != projectID {
		return storage.ProjectMemory{}, domain.E(domain.CodeNotFound, "未找到此项目中的记忆或来源").WithRef(id)
	}
	if current.Status == storage.MemoryStatusActive {
		return current, nil
	}
	res, err := db.sql.ExecContext(ctx, `
		UPDATE project_memories
		SET status = 'active', archive_reason = '', updated_at = ?
		WHERE id = ? AND status = 'archived'
			AND (scope = 'global' OR (scope = 'project' AND project_id = ?))`,
		formatTime(db.now()), id, projectID)
	if err = memoryAffected(res, err); err != nil {
		return storage.ProjectMemory{}, err
	}
	return db.getMemoryByID(ctx, id)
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
	stmt, err := tx.PrepareContext(ctx, `UPDATE project_memories SET hit_count = hit_count + 1, last_hit_at = ? WHERE id = ? AND status = 'active'`)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	nowStr := formatTime(db.now())
	for _, id := range ids {
		if strings.TrimSpace(id) == "" {
			continue
		}
		if _, err := stmt.ExecContext(ctx, nowStr, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func scanMemoryRecall(scanner interface{ Scan(...any) error }) (storage.MemoryRecall, error) {
	var hit storage.MemoryRecall
	var pinned int
	if err := scanner.Scan(
		&hit.ID, &hit.Scope, &hit.ProjectID, &hit.Kind, &hit.Content,
		&hit.Origin, &pinned, &hit.HitCount, &hit.LastHitAt, &hit.Status,
		&hit.ArchiveReason, &hit.SourceSessionID, &hit.SourceRunID, &hit.UpdatedAt,
		&hit.SourceAvailable, &hit.Score, &hit.Reason,
	); err != nil {
		return storage.MemoryRecall{}, err
	}
	hit.Pinned = pinned != 0
	return hit, nil
}

var memoryRecallStopWords = map[string]bool{
	"the": true, "a": true, "an": true, "and": true, "or": true, "to": true, "of": true, "in": true,
	"on": true, "for": true, "with": true, "is": true, "are": true, "was": true, "were": true, "be": true,
	"what": true, "when": true, "where": true, "which": true, "who": true, "how": true, "why": true,
	"did": true, "do": true, "does": true, "we": true, "i": true, "you": true, "it": true, "this": true,
	"that": true, "these": true, "those": true, "from": true, "about": true, "请": true, "问": true,
}

func memoryRecallTerms(query string) []string {
	analysis := history.Analyze(query)
	terms := make([]string, 0, len(analysis.FTSTokens))
	seen := map[string]struct{}{}
	add := func(term string) {
		term = strings.ToLower(strings.TrimSpace(term))
		if utf8.RuneCountInString(term) < 2 || memoryRecallStopWords[term] {
			return
		}
		if _, ok := seen[term]; ok {
			return
		}
		seen[term] = struct{}{}
		terms = append(terms, term)
	}
	// Preserve longer Han runs as phrases, then add shared bigrams for recall.
	var han []rune
	flushHan := func() {
		if len(han) >= 3 {
			add(string(han))
		}
		han = nil
	}
	for _, r := range query {
		if unicode.Is(unicode.Han, r) {
			han = append(han, r)
		} else {
			flushHan()
		}
	}
	flushHan()
	for _, term := range analysis.FTSTokens {
		add(term)
	}
	if len(terms) > 24 {
		terms = terms[:24]
	}
	return terms
}

// RecallProjectMemories returns pinned active constraints first, then active FTS
// matches ranked by SQLite bm25. Short Chinese terms use a bounded substring
// fallback because FTS5 trigram tokens are three characters long.
func (db *DB) RecallProjectMemories(ctx context.Context, scope, projectID, query string, limit int) ([]storage.MemoryRecall, error) {
	if limit <= 0 {
		limit = 20
	}
	scope = strings.ToLower(strings.TrimSpace(scope))
	if scope != storage.MemoryScopeGlobal && scope != storage.MemoryScopeProject && scope != storage.MemoryScopeAll && scope != "" {
		return nil, domain.E(domain.CodeInvalidArgument, "记忆作用域必须是 all、global 或 project")
	}
	where, scopeArgs := memoryScopeWhere(scope, projectID)
	pinnedArgs := append(append([]any(nil), scopeArgs...), limit)
	rows, err := db.sql.QueryContext(ctx, `SELECT `+memorySelectCols+`, 1.0, 'pinned'
		FROM project_memories m
		WHERE `+where+` AND m.status = 'active' AND m.pinned = 1 AND m.kind = 'constraint'
		ORDER BY m.updated_at DESC, m.id DESC
		LIMIT ?`, pinnedArgs...)
	if err != nil {
		return nil, err
	}
	pinned := []storage.MemoryRecall{}
	for rows.Next() {
		hit, err := scanMemoryRecall(rows)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		pinned = append(pinned, hit)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()
	if len(pinned) >= limit {
		return pinned[:limit], nil
	}

	terms := memoryRecallTerms(query)
	if len(terms) == 0 {
		return pinned, nil
	}
	seen := map[string]struct{}{}
	for _, hit := range pinned {
		seen[hit.ID] = struct{}{}
	}
	dynamic := []storage.MemoryRecall{}
	add := func(hit storage.MemoryRecall) {
		if _, ok := seen[hit.ID]; ok {
			return
		}
		seen[hit.ID] = struct{}{}
		dynamic = append(dynamic, hit)
	}

	ftsTerms := make([]string, 0, len(terms))
	shortTerms := make([]string, 0, len(terms))
	for _, term := range terms {
		if utf8.RuneCountInString(term) >= 3 {
			ftsTerms = append(ftsTerms, term)
		} else {
			shortTerms = append(shortTerms, term)
		}
	}
	if len(ftsTerms) > 0 {
		parts := make([]string, len(ftsTerms))
		for i, term := range ftsTerms {
			parts[i] = `"` + strings.ReplaceAll(term, `"`, `""`) + `"`
		}
		match := strings.Join(parts, " OR ")
		ftsArgs := append(append([]any(nil), scopeArgs...), limit*3)
		rows, err = db.sql.QueryContext(ctx, `SELECT `+memorySelectCols+`, 0.0, 'fts'
			FROM project_memories_fts
			JOIN project_memories m ON m.id = project_memories_fts.id
			WHERE project_memories_fts MATCH ? AND `+where+` AND m.status = 'active'
			ORDER BY bm25(project_memories_fts), m.pinned DESC, m.updated_at DESC, m.id DESC
			LIMIT ?`, append([]any{match}, ftsArgs...)...)
		if err != nil {
			return nil, err
		}
		rank := 0
		for rows.Next() {
			hit, scanErr := scanMemoryRecall(rows)
			if scanErr != nil {
				_ = rows.Close()
				return nil, scanErr
			}
			hit.Score = 0.9 / float64(rank+1)
			rank++
			add(hit)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	if len(shortTerms) > 0 {
		conditions := make([]string, len(shortTerms))
		shortArgs := append([]any(nil), scopeArgs...)
		for i, term := range shortTerms {
			conditions[i] = `instr(lower(m.content), lower(?)) > 0`
			shortArgs = append(shortArgs, term)
		}
		shortArgs = append(shortArgs, limit*3)
		rows, err = db.sql.QueryContext(ctx, `SELECT `+memorySelectCols+`, 0.5, 'substring'
			FROM project_memories m
			WHERE `+where+` AND m.status = 'active' AND (`+strings.Join(conditions, " OR ")+`)
			ORDER BY m.pinned DESC, m.updated_at DESC, m.id DESC
			LIMIT ?`, shortArgs...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			hit, scanErr := scanMemoryRecall(rows)
			if scanErr != nil {
				_ = rows.Close()
				return nil, scanErr
			}
			add(hit)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()
	}
	sort.SliceStable(dynamic, func(i, j int) bool {
		if dynamic[i].Score != dynamic[j].Score {
			return dynamic[i].Score > dynamic[j].Score
		}
		if dynamic[i].UpdatedAt != dynamic[j].UpdatedAt {
			return dynamic[i].UpdatedAt > dynamic[j].UpdatedAt
		}
		return dynamic[i].ID > dynamic[j].ID
	})
	remaining := limit - len(pinned)
	if len(dynamic) > remaining {
		dynamic = dynamic[:remaining]
	}
	return append(pinned, dynamic...), nil
}

// ListAllMemoriesForConsolidation returns every active memory across scopes. It
// is deliberately separate from workspace-isolated listing so a global preview
// can discover cross-project commonality without exposing it to ordinary runs.
func (db *DB) ListAllMemoriesForConsolidation(ctx context.Context) ([]storage.ProjectMemory, error) {
	rows, err := db.sql.QueryContext(ctx, `SELECT `+memorySelectCols+`
		FROM project_memories m
		WHERE m.status = 'active'
		ORDER BY m.scope, m.project_id, m.pinned DESC, m.updated_at DESC, m.id DESC`)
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
