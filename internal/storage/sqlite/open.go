// Package sqlite persists the harness in SQLite through modernc.org/sqlite.
//
// The driver is pure Go (no cgo). FTS5 is compiled in. A cgo driver such as
// mattn/go-sqlite3 is faster and tracks the system SQLite build, but it needs
// a C toolchain and makes cross-compilation the caller's problem. The pure-Go
// build is the M0 choice so `go test` and cross-builds do not depend on libsqlite.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"sync"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/migrations"
	_ "modernc.org/sqlite"
)

// DB implements the persisted source of truth.
var _ storage.Store = (*DB)(nil)

// DB is the SQLite store. One connection keeps writers serialized.
type DB struct {
	sql  *sql.DB
	path string
	now  func() time.Time

	toolImageMu   sync.Mutex
	toolImageRoot string
	toolImageErr  error

	hookMu     sync.RWMutex
	eventHooks []func(runID string, seq int64)
}

// OnEvent registers fn to be called after each commit that appends a
// persistent event, with the event's run id and sequence number. Hooks cannot
// be removed. Writes made by other processes do not reach them.
func (db *DB) OnEvent(fn func(runID string, seq int64)) {
	db.hookMu.Lock()
	defer db.hookMu.Unlock()
	db.eventHooks = append(db.eventHooks, fn)
}

func (db *DB) eventCommitted(runID string, seq int64) {
	db.hookMu.RLock()
	hooks := db.eventHooks
	db.hookMu.RUnlock()
	for _, fn := range hooks {
		fn(runID, seq)
	}
}

// Open creates the file, enables WAL and foreign keys, and migrates.
func Open(ctx context.Context, path string) (*DB, error) {
	// Reserve the writer before reading a budget, lease or sequence. This
	// lets SQLite's busy handler wait on competing writers without a stale
	// snapshot upgrade. Explicitly read-only transactions remain deferred.
	query := url.Values{
		"_txlock": {"immediate"},
		"_pragma": {"busy_timeout(5000)", "journal_mode(WAL)", "foreign_keys(ON)", "synchronous(NORMAL)"},
	}
	displayPath := path
	dsn := "file:" + path + "?" + query.Encode()
	if path != "" && path != ":memory:" {
		abs, err := filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		displayPath = abs
		dsn = sqliteFileURI(abs, query)
	}
	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	sqlDB.SetMaxOpenConns(1)
	imageRoot, imageErr := defaultToolImageRoot()
	db := &DB{sql: sqlDB, path: displayPath, now: time.Now, toolImageRoot: imageRoot, toolImageErr: imageErr}
	if err := db.configure(ctx); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}
	if err := db.Migrate(ctx); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}
	db.cleanupImages(ctx)
	return db, nil
}

func (db *DB) Close() error { return db.sql.Close() }

func (db *DB) configure(ctx context.Context) error {
	if _, err := db.sql.ExecContext(ctx, `PRAGMA foreign_keys = ON`); err != nil {
		return err
	}
	if _, err := db.sql.ExecContext(ctx, `PRAGMA journal_mode = WAL`); err != nil {
		return err
	}
	return nil
}

// Migrate applies embedded scripts that are not yet in schema_migrations.
// Each script runs in one transaction and can be reopened safely.
func (db *DB) Migrate(ctx context.Context) error {
	var migrationTable int
	if err := db.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'schema_migrations'`).Scan(&migrationTable); err != nil {
		return err
	}
	if migrationTable == 0 {
		if _, err := db.sql.ExecContext(ctx, `
			CREATE TABLE IF NOT EXISTS schema_migrations (
				version INTEGER PRIMARY KEY,
				name TEXT NOT NULL,
				applied_at TEXT NOT NULL
			)`); err != nil {
			return err
		}
	}
	files, err := migrations.Files()
	if err != nil {
		return err
	}
	for _, f := range files {
		var n int
		if err := db.sql.QueryRowContext(ctx, `SELECT COUNT(1) FROM schema_migrations WHERE version = ?`, f.Version).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			continue
		}
		if err := db.apply(ctx, f.Version, f.Name, f.SQL); err != nil {
			return fmt.Errorf("migration %s: %w", f.Name, err)
		}
	}
	return nil
}
func (db *DB) apply(ctx context.Context, version int, name, script string) error {
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// A different process may have applied this migration while we waited
	// for the immediate transaction to acquire the writer lock.
	var applied bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version=?)", version).Scan(&applied); err != nil || applied {
		return err
	}
	// Let SQLite parse the embedded script, including trigger bodies.
	if _, err := tx.ExecContext(ctx, script); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, name, applied_at) VALUES(?, ?, ?)`, version, name, formatTime(db.now())); err != nil {
		return err
	}
	return tx.Commit()
}

// SchemaVersion is the highest applied migration.
func (db *DB) SchemaVersion(ctx context.Context) (int, error) {
	var v int
	err := db.sql.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&v)
	return v, err
}

// JournalMode returns the SQLite journal mode.
func (db *DB) JournalMode(ctx context.Context) (string, error) {
	var mode string
	err := db.sql.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&mode)
	return mode, err
}

// ForeignKeys reports whether foreign_keys is on.
func (db *DB) ForeignKeys(ctx context.Context) (bool, error) {
	var v int
	err := db.sql.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&v)
	return v == 1, err
}

// ForeignKeyCheck runs PRAGMA foreign_key_check and returns any violations found.
func (db *DB) ForeignKeyCheck(ctx context.Context) ([]string, error) {
	rows, err := db.sql.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var violations []string
	for rows.Next() {
		var table, parent string
		var rowid sql.NullInt64
		var fkid int
		if err := rows.Scan(&table, &rowid, &parent, &fkid); err != nil {
			return nil, err
		}
		violations = append(violations, fmt.Sprintf("table=%s rowid=%v parent=%s fkid=%d", table, rowid, parent, fkid))
	}
	return violations, rows.Err()
}

// formatTime uses a fixed-width UTC timestamp so SQLite text comparisons
// match chronological order. RFC3339Nano drops trailing zeros and does not sort.
func formatTime(t time.Time) string {
	if t.IsZero() {
		t = time.Now()
	}
	return t.UTC().Format("2006-01-02T15:04:05.000000000Z")
}

func parseTime(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	return time.Parse(time.RFC3339Nano, s)
}

func mapErr(err error, id string, path ...string) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		base := domain.E(domain.CodeNotFound, "record not found").WithRef(id)
		if len(path) > 0 && path[0] != "" {
			return &notFoundError{err: base, path: path[0]}
		}
		return base
	}
	return err
}

type notFoundError struct {
	err  error
	path string
}

func (e *notFoundError) Error() string { return e.err.Error() }
func (e *notFoundError) Unwrap() error { return e.err }

// DatabasePath returns the database path carried by a SQLite not-found error.
// The path is metadata for CLI operators rather than part of Error(): storage
// errors can be returned to model providers as tool results, where local paths
// must not be exposed.
func DatabasePath(err error) string {
	var nf *notFoundError
	if errors.As(err, &nf) {
		return nf.path
	}
	return ""
}
