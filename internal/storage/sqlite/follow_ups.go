package sqlite

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

const followUpColumns = `id,session_id,run_id,mode,content,status,revision,
 CASE WHEN status='dispatched' THEN reserved_run_id ELSE '' END,detail`

type followUpScanner interface{ Scan(...any) error }

func scanFollowUp(row followUpScanner, extra ...any) (storage.FollowUp, error) {
	var f storage.FollowUp
	fields := []any{&f.ID, &f.SessionID, &f.RunID, &f.Mode, &f.Content, &f.Status, &f.Revision, &f.DispatchedRunID, &f.Detail}
	err := row.Scan(append(fields, extra...)...)
	return f, err
}

func validateFollowUpText(text string) error {
	if strings.TrimSpace(text) == "" || len(text) > 64*1024 {
		return domain.E(domain.CodeInvalidArgument, "消息不能为空或超过 64 KiB")
	}
	return nil
}

func (db *DB) SubmitFollowUp(ctx context.Context, f storage.FollowUp, workspace string, worktree bool) (storage.FollowUp, error) {
	if f.ID == "" || len(f.ID) > 128 || (f.Mode != "steer" && f.Mode != "next") {
		return f, domain.E(domain.CodeInvalidArgument, "无效的消息标识或发送方式")
	}
	if err := validateFollowUpText(f.Content); err != nil {
		return f, err
	}
	digest := sha256.Sum256([]byte(f.Mode + "\x00" + f.Content))
	fingerprint := hex.EncodeToString(digest[:])
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return f, err
	}
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, `INSERT INTO follow_ups(id,session_id,run_id,mode,content,request_hash,status,workspace,worktree,reserved_run_id)
 SELECT ?,session_id,id,?,?,?,'pending',?,?,? FROM runs
 WHERE session_id=? AND id=? AND parent_run_id='' AND (status='RUNNING' OR (?='next' AND status='WAITING'))
 ON CONFLICT(session_id,run_id,id) DO NOTHING`, f.ID, f.Mode, f.Content, fingerprint, workspace, worktree, domain.NewID("run_"), f.SessionID, f.RunID, f.Mode)
	if err != nil {
		return f, err
	}
	var actual string
	got, err := scanFollowUp(tx.QueryRowContext(ctx, "SELECT "+followUpColumns+",request_hash FROM follow_ups WHERE session_id=? AND run_id=? AND id=?", f.SessionID, f.RunID, f.ID), &actual)
	if errors.Is(err, sql.ErrNoRows) {
		return f, domain.E(domain.CodeConflict, "此运行当前无法接收这条消息，请刷新运行状态")
	}
	if err != nil {
		return f, err
	}
	if actual != fingerprint {
		return f, domain.E(domain.CodeConflict, "消息标识已用于另一条请求")
	}
	return got, tx.Commit()
}

func (db *DB) ListFollowUps(ctx context.Context, sessionID string) ([]storage.FollowUp, error) {
	rows, err := db.sql.QueryContext(ctx, "SELECT "+followUpColumns+` FROM follow_ups WHERE session_id=? AND
 (status IN ('pending','starting') OR seq IN (SELECT seq FROM follow_ups WHERE session_id=? ORDER BY seq DESC LIMIT 50)) ORDER BY seq`, sessionID, sessionID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []storage.FollowUp{}
	for rows.Next() {
		f, err := scanFollowUp(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (db *DB) ChangeFollowUp(ctx context.Context, f storage.FollowUp, cancel bool) (storage.FollowUp, error) {
	if f.Revision < 1 {
		return f, domain.E(domain.CodeInvalidArgument, "缺少消息版本")
	}
	status := "pending"
	if cancel {
		status = "cancelled"
	} else if err := validateFollowUpText(f.Content); err != nil {
		return f, err
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return f, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `UPDATE follow_ups SET status=?,content=CASE WHEN ? THEN content ELSE ? END,detail='',claim='',claim_until='',revision=revision+1
 WHERE session_id=? AND run_id=? AND id=? AND status IN ('pending','starting') AND revision=?`, status, cancel, f.Content, f.SessionID, f.RunID, f.ID, f.Revision)
	if err != nil {
		return f, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return f, err
	}
	got, err := scanFollowUp(tx.QueryRowContext(ctx, "SELECT "+followUpColumns+" FROM follow_ups WHERE session_id=? AND run_id=? AND id=?", f.SessionID, f.RunID, f.ID))
	if err != nil {
		return f, mapErr(err, f.ID)
	}
	if n == 0 && !(got.Revision == f.Revision+1 && got.Status == status && (cancel || got.Content == f.Content)) {
		return got, domain.E(domain.CodeConflict, "消息状态已变化，请刷新后重试")
	}
	return got, tx.Commit()
}

func (db *DB) ConsumeSteering(ctx context.Context, run storage.Run, owner string, lease int64, now time.Time, checkpoint func([]storage.FollowUp) ([]byte, error)) (bool, error) {
	if run.ParentRunID != "" {
		return false, nil
	}
	// Avoid write locks and checkpoint construction on ordinary model calls.
	var available bool
	if err := db.sql.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM follow_ups WHERE run_id=? AND status='pending' AND mode='steer')`, run.ID).Scan(&available); err != nil || !available {
		return false, err
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx, `UPDATE follow_ups SET status='applied',revision=revision+1 WHERE run_id=? AND session_id=? AND status='pending' AND mode='steer'
 AND EXISTS(SELECT 1 FROM runs r JOIN run_leases l ON l.run_id=r.id WHERE r.id=? AND r.status='RUNNING' AND r.parent_run_id='' AND l.owner_id=? AND l.lease_version=? AND l.expires_at>?)
 RETURNING `+followUpColumns+",seq", run.ID, run.SessionID, run.ID, owner, lease, formatTime(now))
	if err != nil {
		return false, err
	}
	type orderedItem struct {
		item storage.FollowUp
		seq  int64
	}
	var applied []orderedItem
	for rows.Next() {
		var row orderedItem
		row.item, err = scanFollowUp(rows, &row.seq)
		if err != nil {
			_ = rows.Close()
			return false, err
		}
		applied = append(applied, row)
	}
	if err := rows.Close(); err != nil {
		return false, err
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	if len(applied) == 0 {
		return false, nil
	}
	// SQLite does not guarantee the order of RETURNING.
	slices.SortFunc(applied, func(a, b orderedItem) int { return cmp.Compare(a.seq, b.seq) })
	items := make([]storage.FollowUp, 0, len(applied))
	ids := make([]string, 0, len(applied))
	for _, row := range applied {
		message := storage.Message{
			ID: fmt.Sprintf("msg_steer_%020d", row.seq), SessionID: run.SessionID, RunID: run.ID, TurnID: run.TurnID,
			Role: "user", Source: "follow_up", Kind: "steer", Status: "recorded", Content: row.item.Content, CreatedAt: now,
		}
		if err := insertMessage(ctx, tx, message); err != nil {
			return false, err
		}
		items = append(items, row.item)
		ids = append(ids, row.item.ID)
	}
	if err := appendSteeringHistory(ctx, tx, run, items); err != nil {
		return false, err
	}
	payload, err := json.Marshal(map[string][]string{"follow_up_ids": ids})
	if err != nil {
		return false, err
	}
	seq, err := insertEvent(ctx, tx, storage.Event{RunID: run.ID, Type: "run.steered", Payload: payload, CreatedAt: now})
	if err != nil {
		return false, err
	}
	raw, err := checkpoint(items)
	if err != nil {
		return false, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO checkpoints(id,run_id,version,snapshot_json,event_seq,created_at)
 SELECT ?,id,version,?,(SELECT COALESCE(MAX(seq),0) FROM events WHERE run_id=?),? FROM runs WHERE id=?`, domain.NewID("ckp_"), string(raw), run.ID, formatTime(now), run.ID)
	if err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	db.eventCommitted(run.ID, seq)
	return true, nil
}

// History retrieval and compaction carry earlier user turns from history_docs.
func appendSteeringHistory(ctx context.Context, tx *sql.Tx, run storage.Run, items []storage.FollowUp) error {
	var prior string
	err := tx.QueryRowContext(ctx, "SELECT raw_text FROM history_docs WHERE source_id=? AND session_id=?", run.TurnID, run.SessionID).Scan(&prior)
	// Retention can remove the original document.
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var text strings.Builder
	text.WriteString(prior)
	for _, item := range items {
		text.WriteString("\n\n")
		text.WriteString(item.Content)
	}
	if _, err := tx.ExecContext(ctx, "UPDATE history_docs SET raw_text=? WHERE source_id=?", text.String(), run.TurnID); err != nil {
		return err
	}
	return replaceIndex(ctx, tx, run.TurnID, run.SessionID, text.String())
}

const sessionApprovalMode = `COALESCE((SELECT approval_mode FROM session_preferences p WHERE p.session_id=follow_ups.session_id),'ask')`

const idleSession = `NOT EXISTS (SELECT 1 FROM runs r WHERE r.session_id=follow_ups.session_id AND r.status IN ('RUNNING','WAITING'))`

func (db *DB) ClaimNextTurn(ctx context.Context, workspace string, worktree bool, now, until time.Time) (*storage.FollowUpClaim, error) {
	token := domain.NewID("claim_")
	var reserved, approvalMode string
	item, err := scanFollowUp(db.sql.QueryRowContext(ctx, `UPDATE follow_ups SET status='starting',detail='',claim=?,claim_until=?,revision=revision+1 WHERE seq=(
 SELECT seq FROM follow_ups WHERE mode='next' AND workspace=? AND worktree=?
 AND status IN ('pending','starting') AND claim_until<=?
 AND `+idleSession+`
 AND NOT EXISTS (SELECT 1 FROM runs r JOIN run_leases l ON l.run_id=r.id
   WHERE r.session_id=follow_ups.session_id AND l.expires_at>?)
 AND NOT EXISTS (SELECT 1 FROM follow_ups earlier WHERE earlier.session_id=follow_ups.session_id AND earlier.mode='next'
   AND earlier.seq<follow_ups.seq AND earlier.status IN ('pending','starting'))
 ORDER BY seq LIMIT 1) RETURNING `+followUpColumns+",reserved_run_id,"+sessionApprovalMode, token, formatTime(until), workspace, worktree, formatTime(now), formatTime(now)), &reserved, &approvalMode)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &storage.FollowUpClaim{FollowUp: item, Token: token, ReservedRunID: reserved, SessionApprovalMode: approvalMode}, nil
}

func (db *DB) CreateQueuedRun(ctx context.Context, claim storage.FollowUpClaim, turn storage.Turn, run storage.Run) error {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `UPDATE follow_ups SET status='dispatched',claim='',claim_until='',revision=revision+1
 WHERE claim=? AND session_id=? AND run_id=? AND id=? AND status='starting' AND reserved_run_id=? AND content=? AND `+sessionApprovalMode+`=? AND `+idleSession, claim.Token, run.SessionID, claim.RunID, claim.ID, run.ID, turn.UserInput, claim.SessionApprovalMode)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return domain.E(domain.CodeConflict, "消息已由其他执行者接手或会话正在运行")
	}
	if err := insertTurn(ctx, tx, turn); err != nil {
		return err
	}
	if err := insertRun(ctx, tx, run); err != nil {
		return err
	}
	return tx.Commit()
}

func (db *DB) ReleaseNextTurn(ctx context.Context, claim storage.FollowUpClaim, status, detail string) error {
	if status != "pending" && status != "failed" {
		return domain.E(domain.CodeInvalidArgument, "invalid release status")
	}
	// Give other sessions a chance to dispatch if this workspace or store
	// is temporarily unavailable. A user edit clears the retry delay.
	retryAt := ""
	if status == "pending" {
		retryAt = formatTime(db.now().Add(5 * time.Second))
		detail = "等待重试"
	}
	_, err := db.sql.ExecContext(ctx, `UPDATE follow_ups SET status=?,detail=?,revision=revision+1,claim='',claim_until=?
 WHERE status='starting' AND session_id=? AND run_id=? AND id=? AND claim=?`, status, detail, retryAt, claim.SessionID, claim.RunID, claim.ID, claim.Token)
	return err
}
