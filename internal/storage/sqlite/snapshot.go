package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/BrianOGG/cloud-harness/migrations"
	sqlitedriver "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// CreateHarnessSnapshot writes sourcePath as one validated, consolidated
// SQLite database file at destinationPath. SQLite resolves source symlinks and
// applies committed WAL contents while producing the snapshot. No Cloud
// Harness schema migrations are run on either database.
func CreateHarnessSnapshot(ctx context.Context, sourcePath, destinationPath string) error {
	sourceAbs, err := filepath.Abs(sourcePath)
	if err != nil {
		return err
	}
	destinationAbs, err := filepath.Abs(destinationPath)
	if err != nil {
		return err
	}
	if sourceAbs == destinationAbs {
		return fmt.Errorf("snapshot source and destination must differ")
	}
	if _, err := os.Lstat(destinationAbs); err == nil {
		return fmt.Errorf("snapshot destination %q already exists", destinationAbs)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := writeSnapshotWithFallbacks(ctx, sourceAbs, destinationAbs); err != nil {
		return err
	}
	if err := os.Chmod(destinationAbs, 0o600); err != nil {
		return fmt.Errorf("protect database snapshot permissions: %w", err)
	}
	return validateHarnessSnapshot(ctx, destinationAbs)
}

func writeSnapshotWithFallbacks(ctx context.Context, sourceAbs, destinationAbs string) error {
	attemptErrors := make([]error, 0, 3)
	canCopySource := false
	for _, mode := range []string{"rw", "ro"} {
		if err := writeConsolidatedSnapshot(ctx, sourceAbs, destinationAbs, mode); err != nil {
			attemptErrors = append(attemptErrors, fmt.Errorf("%s mode: %w", mode, err))
			if mode == "rw" {
				canCopySource = isReadOnlySnapshotOpenError(err)
			}
			_ = os.Remove(destinationAbs)
			continue
		}
		return nil
	}
	if !canCopySource {
		return fmt.Errorf("create consolidated database snapshot: %w", errors.Join(attemptErrors...))
	}

	copyDir, err := os.MkdirTemp(filepath.Dir(destinationAbs), ".cloud-harness-source-")
	if err != nil {
		attemptErrors = append(attemptErrors, fmt.Errorf("create writable source copy directory: %w", err))
		return fmt.Errorf("create consolidated database snapshot: %w", errors.Join(attemptErrors...))
	}
	defer func() { _ = os.RemoveAll(copyDir) }()
	copiedSource, err := copySnapshotSource(sourceAbs, copyDir)
	if err != nil {
		attemptErrors = append(attemptErrors, fmt.Errorf("copy source to writable storage: %w", err))
		return fmt.Errorf("create consolidated database snapshot: %w", errors.Join(attemptErrors...))
	}
	if err := writeConsolidatedSnapshot(ctx, copiedSource, destinationAbs, "rw"); err != nil {
		attemptErrors = append(attemptErrors, fmt.Errorf("writable source copy: %w", err))
		_ = os.Remove(destinationAbs)
		return fmt.Errorf("create consolidated database snapshot: %w", errors.Join(attemptErrors...))
	}
	return nil
}

func isReadOnlySnapshotOpenError(err error) bool {
	var sqliteErr *sqlitedriver.Error
	if !errors.As(err, &sqliteErr) {
		return false
	}
	switch sqliteErr.Code() & 0xff {
	case sqlite3.SQLITE_READONLY, sqlite3.SQLITE_CANTOPEN, sqlite3.SQLITE_PERM:
		return true
	default:
		return false
	}
}

func copySnapshotSource(sourceAbs, copyDir string) (string, error) {
	resolved := sourceAbs
	if evaluated, err := filepath.EvalSymlinks(sourceAbs); err == nil {
		resolved = evaluated
	}
	copyPath := filepath.Join(copyDir, "source.db")
	if err := copySnapshotFile(resolved, copyPath); err != nil {
		return "", err
	}
	for _, suffix := range []string{"-wal", "-journal"} {
		if _, err := os.Lstat(resolved + suffix); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return "", err
		}
		if err := copySnapshotFile(resolved+suffix, copyPath+suffix); err != nil {
			return "", err
		}
	}
	return copyPath, nil
}

func copySnapshotFile(sourcePath, destinationPath string) error {
	info, err := os.Stat(sourcePath)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%q is not a regular file", sourcePath)
	}
	source, err := os.Open(sourcePath)
	if err != nil {
		return err
	}
	destination, err := os.OpenFile(destinationPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		_ = source.Close()
		return err
	}
	_, copyErr := io.Copy(destination, source)
	sourceCloseErr := source.Close()
	destinationCloseErr := destination.Close()
	if copyErr != nil {
		_ = os.Remove(destinationPath)
		return copyErr
	}
	if sourceCloseErr != nil {
		_ = os.Remove(destinationPath)
		return sourceCloseErr
	}
	if destinationCloseErr != nil {
		_ = os.Remove(destinationPath)
		return destinationCloseErr
	}
	return nil
}

func writeConsolidatedSnapshot(ctx context.Context, sourceAbs, destinationAbs, mode string) error {
	query := url.Values{}
	query.Set("mode", mode)
	query.Add("_pragma", "busy_timeout(5000)")
	db, err := sql.Open("sqlite", sqliteFileURI(sourceAbs, query))
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return fmt.Errorf("open source database: %w", err)
	}
	if _, err := db.ExecContext(ctx, `VACUUM INTO `+sqliteSQLString(destinationAbs)); err != nil {
		_ = db.Close()
		return fmt.Errorf("vacuum source database: %w", err)
	}
	if err := db.Close(); err != nil {
		return fmt.Errorf("close source database: %w", err)
	}
	return nil
}

func sqliteFileURI(path string, query url.Values) string {
	slash := filepath.ToSlash(path)
	host := ""
	if runtime.GOOS == "windows" && strings.HasPrefix(slash, "//") {
		remainder := strings.TrimPrefix(slash, "//")
		if separator := strings.IndexByte(remainder, '/'); separator >= 0 {
			host = remainder[:separator]
			slash = remainder[separator:]
		} else {
			host = remainder
			slash = "/"
		}
	} else if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	uri := url.URL{Scheme: "file", Host: host, Path: slash, RawQuery: query.Encode()}
	return uri.String()
}

func sqliteSQLString(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

func validateHarnessSnapshot(ctx context.Context, path string) error {
	db, err := openReadOnly(ctx, path)
	if err != nil {
		return fmt.Errorf("validate snapshot: %w", err)
	}
	defer func() { _ = db.Close() }()

	rows, err := db.QueryContext(ctx, `PRAGMA integrity_check`)
	if err != nil {
		return fmt.Errorf("validate snapshot integrity: %w", err)
	}
	results := 0
	violations := make([]string, 0, 3)
	for rows.Next() {
		var result string
		if err := rows.Scan(&result); err != nil {
			_ = rows.Close()
			return fmt.Errorf("validate snapshot integrity row: %w", err)
		}
		results++
		if result != "ok" && len(violations) < 3 {
			violations = append(violations, result)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("validate snapshot integrity rows: %w", err)
	}
	_ = rows.Close()
	if results == 0 {
		return fmt.Errorf("validate snapshot integrity: no result")
	}
	if len(violations) > 0 {
		return fmt.Errorf("snapshot failed SQLite integrity_check: %s", strings.Join(violations, "; "))
	}

	var migrationTable int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'schema_migrations'`).Scan(&migrationTable); err != nil {
		return fmt.Errorf("validate snapshot schema: %w", err)
	}
	if migrationTable == 0 {
		return fmt.Errorf("snapshot is not a Cloud Harness database: missing schema_migrations")
	}
	for _, table := range []string{"sessions", "turns", "runs", "steps", "model_responses", "tool_invocations", "events"} {
		var present int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&present); err != nil {
			return fmt.Errorf("validate snapshot table %s: %w", table, err)
		}
		if present == 0 {
			return fmt.Errorf("snapshot is not a supported Cloud Harness database: missing required table %s", table)
		}
	}
	files, err := migrations.Files()
	if err != nil {
		return err
	}
	known := make(map[int]bool, len(files))
	for _, file := range files {
		known[file.Version] = true
	}
	versionRows, err := db.QueryContext(ctx, `SELECT version FROM schema_migrations`)
	if err != nil {
		return fmt.Errorf("validate snapshot migrations: %w", err)
	}
	defer func() { _ = versionRows.Close() }()
	applied := 0
	for versionRows.Next() {
		var version int
		if err := versionRows.Scan(&version); err != nil {
			return fmt.Errorf("validate snapshot migration row: %w", err)
		}
		if !known[version] {
			return fmt.Errorf("snapshot has unsupported Cloud Harness schema migration version %d", version)
		}
		applied++
	}
	if err := versionRows.Err(); err != nil {
		return fmt.Errorf("validate snapshot migration rows: %w", err)
	}
	if applied == 0 {
		return fmt.Errorf("snapshot is not a Cloud Harness database: no schema migrations applied")
	}
	return nil
}
