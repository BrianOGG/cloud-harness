package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func taskSession(ctx context.Context, tx *sql.Tx, now time.Time) (string, error) {
	id := domain.NewID("ses_")
	_, err := tx.ExecContext(ctx, "INSERT INTO sessions(id,created_at,updated_at) VALUES(?,?,?)", id, formatTime(now), formatTime(now))
	return id, err
}

func (db *DB) CreateSchedule(ctx context.Context, workspace, skill, prompt string, minutes int, now time.Time) (s storage.SkillSchedule, err error) {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return s, err
	}
	defer func() { _ = tx.Rollback() }()
	s = storage.SkillSchedule{ID: domain.NewID("sched_"), Skill: skill, Prompt: prompt, Minutes: minutes, NextAt: now.Add(time.Duration(minutes) * time.Minute).UnixMilli()}
	s.SessionID, err = taskSession(ctx, tx, now)
	if err != nil {
		return s, err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO skill_schedules(id,workspace,session_id,skill,prompt,minutes,next_at) VALUES(?,?,?,?,?,?,?)", s.ID, workspace, s.SessionID, skill, prompt, minutes, s.NextAt)
	if err != nil {
		return s, err
	}
	return s, tx.Commit()
}

const scheduleFields = "id,session_id,skill,prompt,minutes,paused,last_at,next_at"

func scanSchedule(row interface{ Scan(...any) error }) (s storage.SkillSchedule, err error) {
	err = row.Scan(&s.ID, &s.SessionID, &s.Skill, &s.Prompt, &s.Minutes, &s.Paused, &s.LastAt, &s.NextAt)
	return
}

func (db *DB) ListSchedules(ctx context.Context, workspace string) ([]storage.SkillSchedule, error) {
	rows, err := db.sql.QueryContext(ctx, "SELECT "+scheduleFields+" FROM skill_schedules WHERE workspace=? ORDER BY rowid DESC", workspace)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []storage.SkillSchedule{}
	for rows.Next() {
		s, err := scanSchedule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func taskAffected(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return domain.E(domain.CodeNotFound, "任务不存在")
	}
	return err
}

func (db *DB) SetSchedulePaused(ctx context.Context, workspace, id string, paused bool, now time.Time) error {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	err = taskAffected(tx.ExecContext(ctx, `UPDATE skill_schedules SET
      next_at=CASE WHEN paused=1 AND ?=0 THEN MAX(? + minutes*60000,last_at+1) ELSE next_at END,
      paused=? WHERE workspace=? AND id=?`, paused, now.UnixMilli(), paused, workspace, id))
	if err != nil {
		return err
	}
	if paused {
		// Retire uncertain pre-run claims before an explicit resume. A run
		// already recorded for the ID remains authoritative in the inbox.
		if _, err = tx.ExecContext(ctx, `UPDATE skill_occurrences SET state='INTERRUPTED'
            WHERE schedule_id=? AND state='RESERVED' AND NOT EXISTS (
            SELECT 1 FROM runs r WHERE r.id=skill_occurrences.run_id)`, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (db *DB) UpdateSchedule(ctx context.Context, workspace, id, skill, prompt string, minutes int, now time.Time) error {
	return taskAffected(db.sql.ExecContext(ctx, `UPDATE skill_schedules SET skill=?, prompt=?, minutes=?,
        next_at=CASE WHEN minutes=? THEN next_at ELSE MAX(?+?*60000,last_at+1) END WHERE workspace=? AND id=?`,
		skill, prompt, minutes, minutes, now.UnixMilli(), minutes, workspace, id))
}

func (db *DB) DeleteSchedule(ctx context.Context, workspace, id string) error {
	return taskAffected(db.sql.ExecContext(ctx, "DELETE FROM skill_schedules WHERE workspace=? AND id=?", workspace, id))
}

// The first statement takes SQLite's write lock and advances one due slot.
// Missed intervals coalesce. A busy or waiting session holds its next slot.
func (db *DB) ClaimSchedule(ctx context.Context, workspace string, now time.Time) (*storage.SkillSchedule, string, error) {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = tx.Rollback() }()
	n := now.UnixMilli()
	s, err := scanSchedule(tx.QueryRowContext(ctx, `UPDATE skill_schedules SET last_at=next_at,
      next_at=next_at+((?-next_at)/(minutes*60000)+1)*(minutes*60000)
      WHERE id=(SELECT s.id FROM skill_schedules s WHERE s.workspace=? AND s.paused=0 AND s.next_at<=?
      AND NOT EXISTS (SELECT 1 FROM runs r WHERE r.session_id=s.session_id AND r.status IN ('RUNNING','WAITING'))
      AND NOT EXISTS (SELECT 1 FROM skill_occurrences o WHERE o.schedule_id=s.id AND o.state='RESERVED'
          AND NOT EXISTS (SELECT 1 FROM runs r WHERE r.id=o.run_id))
      ORDER BY s.next_at,s.id LIMIT 1) RETURNING `+scheduleFields, n, workspace, n))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	id := domain.NewID("run_")
	_, err = tx.ExecContext(ctx, "INSERT INTO skill_occurrences(run_id,schedule_id,skill,due_at,started_at,state) VALUES(?,?,?,?,?,?)", id, s.ID, s.Skill, s.LastAt, n, "RESERVED")
	if err != nil {
		return nil, "", err
	}
	// last_at is the actual dispatch instant, including coalesced late slots.
	if _, err = tx.ExecContext(ctx, "UPDATE skill_schedules SET last_at=? WHERE id=?", n, s.ID); err != nil {
		return nil, "", err
	}
	s.LastAt = n
	// Failed or interrupted starts have no run for normal retention to prune.
	_, err = tx.ExecContext(ctx, `DELETE FROM skill_occurrences WHERE run_id IN (
      SELECT o.run_id FROM skill_occurrences o WHERE schedule_id=? AND NOT EXISTS (SELECT 1 FROM runs r WHERE r.id=o.run_id)
      ORDER BY started_at DESC LIMIT -1 OFFSET 50)`, s.ID)
	if err != nil {
		return nil, "", err
	}
	return &s, id, tx.Commit()
}

func (db *DB) SetOccurrenceState(ctx context.Context, id, state string) error {
	_, err := db.sql.ExecContext(ctx, "UPDATE skill_occurrences SET state=? WHERE run_id=?", state, id)
	return err
}

func (db *DB) ListOccurrences(ctx context.Context, workspace string) ([]storage.SkillOccurrence, error) {
	rows, err := db.sql.QueryContext(ctx, `SELECT s.id,o.skill,o.started_at,COALESCE(r.status,o.state),COALESCE(r.id,'')
        FROM skill_occurrences o JOIN skill_schedules s ON s.id=o.schedule_id LEFT JOIN runs r ON r.id=o.run_id
        WHERE s.workspace=? ORDER BY o.started_at DESC,o.rowid DESC LIMIT 100`, workspace)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []storage.SkillOccurrence{}
	for rows.Next() {
		var o storage.SkillOccurrence
		if err := rows.Scan(&o.ScheduleID, &o.Skill, &o.StartedAt, &o.Status, &o.RunID); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}
