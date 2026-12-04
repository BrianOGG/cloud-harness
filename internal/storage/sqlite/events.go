package sqlite

import (
	"context"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/security"
)

func normalizeEventClassification(class security.Classification) (security.Classification, error) {
	normalized, err := security.NormalizeClassification(string(class))
	if err != nil {
		return "", domain.E(domain.CodeInvalidArgument, err.Error())
	}
	return normalized, nil
}

// PruneEventsByClassification deletes events of one class created strictly
// before the cutoff. A zero cutoff is a no-op. The count is the number of event
// rows removed; runs and their other records stay intact.
func (db *DB) PruneEventsByClassification(ctx context.Context, class security.Classification, before time.Time) (int, error) {
	class, err := normalizeEventClassification(class)
	if err != nil {
		return 0, err
	}
	if before.IsZero() {
		return 0, nil
	}
	result, err := db.sql.ExecContext(ctx, `DELETE FROM events WHERE classification = ? AND created_at < ?`, string(class), formatTime(before))
	if err != nil {
		return 0, err
	}
	n, err := result.RowsAffected()
	return int(n), err
}

// PreviewPruneEventsByClassification reports the same strict cutoff count
// without changing the database.
func (db *DB) PreviewPruneEventsByClassification(ctx context.Context, class security.Classification, before time.Time) (int, error) {
	class, err := normalizeEventClassification(class)
	if err != nil {
		return 0, err
	}
	if before.IsZero() {
		return 0, nil
	}
	var n int
	err = db.sql.QueryRowContext(ctx, `SELECT COUNT(1) FROM events WHERE classification = ? AND created_at < ?`, string(class), formatTime(before)).Scan(&n)
	return n, err
}
