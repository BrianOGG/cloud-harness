package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

// SearchBotTopics only exposes published content matching words supplied by
// the user this turn. Tool outputs, hidden deliberation and summaries stay local.
func (db *DB) SearchBotTopics(ctx context.Context, runID, query string) ([]storage.Hit, error) {
	var current, input string
	err := db.sql.QueryRowContext(ctx, `SELECT r.session_id, t.user_input FROM runs r
 JOIN turns t ON t.id=r.turn_id WHERE r.id=? AND r.session_id GLOB 'ses_bot_*'`, runID).Scan(&current, &input)
	if err != nil {
		return nil, err
	}
	query = strings.TrimSpace(query)
	if query == "" || !strings.Contains(strings.ToLower(input), strings.ToLower(query)) {
		return nil, domain.E(domain.CodeAuthDenied, "跨话题引用需要使用本轮用户提到的原文关键词")
	}
	rows, err := db.sql.QueryContext(ctx, `WITH topics AS (
  SELECT r.id, r.session_id, r.turn_id, r.final_answer, r.created_at FROM runs r
  WHERE r.session_id GLOB 'ses_bot_*' AND r.session_id<>? AND r.parent_run_id=''
 ), published AS (
  SELECT t.id AS source, r.session_id, t.user_input AS content, t.created_at FROM topics r JOIN turns t ON r.turn_id=t.id
  UNION ALL SELECT id, session_id, final_answer, created_at FROM topics
  UNION ALL SELECT f.id, r.session_id, json_extract(CAST(f.body AS TEXT),'$.text'), f.created_at
    FROM topics r JOIN bot_feed f ON r.id=f.run_id
 ) SELECT source, session_id, content FROM published WHERE instr(lower(content), lower(?))>0
 ORDER BY created_at DESC LIMIT 10`, current, query)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var hits []storage.Hit
	for rows.Next() {
		hit := storage.Hit{MatchKind: "topic"}
		if err := rows.Scan(&hit.SourceID, &hit.SessionID, &hit.RawText); err != nil {
			return nil, err
		}
		hit.RawText = snippet(redactHistoryText(hit.RawText))
		hits = append(hits, hit)
	}
	return hits, rows.Err()
}

func (db *DB) BotSetting(ctx context.Context, id string) ([]byte, error) {
	var data []byte
	err := db.sql.QueryRowContext(ctx, "SELECT value FROM bot_settings WHERE id=?", id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return data, err
}

func (db *DB) SaveBotSetting(ctx context.Context, id string, data []byte) error {
	if data == nil {
		_, err := db.sql.ExecContext(ctx, "DELETE FROM bot_settings WHERE id=?", id)
		return err
	}
	_, err := db.sql.ExecContext(ctx, "INSERT INTO bot_settings(id,value) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET value=excluded.value", id, data)
	return err
}

func (db *DB) BotEntry(ctx context.Context, id string) (storage.BotEntry, error) {
	var item storage.BotEntry
	var raw []byte
	err := db.sql.QueryRowContext(ctx, "SELECT body FROM bot_feed WHERE id=?", id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return item, domain.E(domain.CodeNotFound, "找不到消息")
	}
	if err != nil {
		return item, err
	}
	err = json.Unmarshal(raw, &item)
	return item, err
}

func (db *DB) SaveBotEntry(ctx context.Context, item storage.BotEntry) error {
	if item.CreatedAt.IsZero() {
		item.CreatedAt = time.Now().UTC()
	}
	raw, err := json.Marshal(item)
	if err != nil {
		return err
	}
	pending := item.Job != nil && (item.File == nil || item.File.State == "transferring")
	result, err := db.sql.ExecContext(ctx, `INSERT INTO bot_feed(id,run_id,created_at,body,pending) VALUES(?,?,?,?,?)
 ON CONFLICT(id) DO UPDATE SET body=excluded.body,pending=excluded.pending
 WHERE bot_feed.run_id=excluded.run_id AND bot_feed.created_at=excluded.created_at`,
		item.ID, item.RunID, formatTime(item.CreatedAt), raw, pending)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return domain.E(domain.CodeConflict, "消息已存在")
	}
	return nil
}

// CompleteBotTask closes the outbox item and appends a separate reply in one
// commit. The original card keeps its position even after further conversation.
func (db *DB) CompleteBotTask(ctx context.Context, item storage.BotEntry, answer string) error {
	item.Job = nil
	raw, err := json.Marshal(item)
	if err != nil {
		return err
	}
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx, "UPDATE bot_feed SET body=?,pending=0 WHERE id=? AND run_id=? AND pending=1", raw, item.ID, item.RunID)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return domain.E(domain.CodeConflict, "任务已结束")
	}
	if strings.TrimSpace(answer) != "" {
		msg := storage.BotMessage{ID: "reply_" + item.ID, RunID: item.RunID, ReplyTo: item.ID, CreatedAt: time.Now().UTC(), Text: answer}
		body, err := json.Marshal(msg)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO bot_feed(id,run_id,created_at,body,pending) VALUES(?,?,?,?,0)", msg.ID, msg.RunID, formatTime(msg.CreatedAt), body); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (db *DB) BotFeed(ctx context.Context, session string) ([]storage.BotEntry, error) {
	return db.readBotFeed(ctx, `SELECT f.body FROM bot_feed f JOIN runs r ON f.run_id=r.id
 WHERE r.session_id=? ORDER BY f.created_at,f.id`, session)
}

func (db *DB) BotRunEntries(ctx context.Context, runID string) ([]storage.BotEntry, error) {
	return db.readBotFeed(ctx, "SELECT body FROM bot_feed WHERE run_id=? ORDER BY created_at,id", runID)
}

func (db *DB) PendingBotEntries(ctx context.Context) ([]storage.BotEntry, error) {
	return db.readBotFeed(ctx, "SELECT body FROM bot_feed WHERE pending=1 ORDER BY created_at,id")
}

func (db *DB) readBotFeed(ctx context.Context, query string, args ...any) ([]storage.BotEntry, error) {
	rows, err := db.sql.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var items []storage.BotEntry
	for rows.Next() {
		var raw []byte
		var item storage.BotEntry
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &item); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
