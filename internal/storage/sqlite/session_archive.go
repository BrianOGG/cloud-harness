package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

// ArchiveSessionIfIdle checks activity at the archive write. A run arriving
// after the cancellation pass must not be hidden. A confirmed stop may also
// cancel pending follow-ups in the same transaction, which invalidates even
// a claim made before the archive.
func (db *DB) ArchiveSessionIfIdle(ctx context.Context, id string, cancelQueued bool) (time.Time, error) {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return time.Time{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var stamp string
	err = tx.QueryRowContext(ctx, `
UPDATE sessions SET archived_at = COALESCE(archived_at, ?) WHERE id = ?
AND NOT EXISTS (
  SELECT 1 FROM runs WHERE session_id = sessions.id AND status NOT IN (?, ?, ?)
)
AND (? OR NOT EXISTS (
  SELECT 1 FROM follow_ups WHERE session_id = sessions.id AND status IN ('pending', 'starting')
))
RETURNING archived_at`,
		formatTime(db.now()), id, domain.RunCompleted, domain.RunFailed, domain.RunCancelled, cancelQueued).Scan(&stamp)
	if errors.Is(err, sql.ErrNoRows) {
		var exists int
		if err := tx.QueryRowContext(ctx, "SELECT 1 FROM sessions WHERE id = ?", id).Scan(&exists); err != nil {
			return time.Time{}, mapErr(err, id, db.path)
		}
		return time.Time{}, domain.E(domain.CodeConflict, "对话仍有进行中或排队的任务，请确认停止后再归档").WithRef(id)
	}
	if err != nil {
		return time.Time{}, err
	}
	at, err := parseTime(stamp)
	if err != nil {
		return time.Time{}, err
	}
	if cancelQueued {
		_, err := tx.ExecContext(ctx, `
UPDATE follow_ups SET status = 'cancelled', revision = revision + 1, claim = '', claim_until = '', detail = ''
WHERE session_id = ? AND status IN ('pending', 'starting')`, id)
		if err != nil {
			return time.Time{}, err
		}
	}
	return at, tx.Commit()
}
