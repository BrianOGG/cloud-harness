package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	harnessqlite "github.com/BrianOGG/cloud-harness/internal/storage/sqlite"
)

func writeMigrationFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readMigrationFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func createMigrationSourceDB(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := harnessqlite.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

func replaceMigrationOps(t *testing.T, copyFn func(string, string) (databaseSnapshotFile, error), removeFn func(string) error, renameFn func(string, string) error) {
	t.Helper()
	oldCopy, oldRemove, oldRename := copyMigrationFile, removeMigrationFile, renameMigrationFile
	if copyFn != nil {
		copyMigrationFile = copyFn
	}
	if removeFn != nil {
		removeMigrationFile = removeFn
	}
	if renameFn != nil {
		renameMigrationFile = renameFn
	}
	t.Cleanup(func() {
		copyMigrationFile, removeMigrationFile, renameMigrationFile = oldCopy, oldRemove, oldRename
	})
}

func assertDestinationSet(t *testing.T, destination string, want map[string]string) {
	t.Helper()
	for suffix, content := range want {
		if got := readMigrationFile(t, destination+suffix); got != content {
			t.Fatalf("destination%s=%q, want %q", suffix, got, content)
		}
	}
}

func TestMigrateDatabaseMovesDestinationSetAside(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "old", "harness.db")
	destination := filepath.Join(root, "new", "harness.db")
	createMigrationSourceDB(t, source)
	writeMigrationFile(t, destination, "destination-main")
	writeMigrationFile(t, destination+"-wal", "stale-destination-wal")
	writeMigrationFile(t, destination+"-shm", "stale-destination-shm")
	writeMigrationFile(t, destination+"-journal", "stale-destination-journal")

	backupDir, err := migrateDatabase(source, destination, true)
	if err != nil {
		t.Fatal(err)
	}
	if backupDir == "" {
		t.Fatal("expected destination backup")
	}
	info, err := harnessqlite.InspectReadOnly(context.Background(), destination)
	if err != nil {
		t.Fatal(err)
	}
	if info.SchemaVersion == 0 || len(info.ForeignKeyViolations) != 0 {
		t.Fatalf("invalid migrated database: %+v", info)
	}
	if runtime.GOOS != "windows" {
		stat, err := os.Stat(destination)
		if err != nil {
			t.Fatal(err)
		}
		if got := stat.Mode().Perm(); got != 0o600 {
			t.Fatalf("migrated database permissions=%o, want 600", got)
		}
	}
	for _, path := range []string{destination + "-wal", destination + "-shm", destination + "-journal"} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("stale destination sidecar survived at %s", path)
		}
	}
	for name, want := range map[string]string{
		"harness.db":         "destination-main",
		"harness.db-wal":     "stale-destination-wal",
		"harness.db-shm":     "stale-destination-shm",
		"harness.db-journal": "stale-destination-journal",
	} {
		if got := readMigrationFile(t, filepath.Join(backupDir, name)); got != want {
			t.Fatalf("backup %s=%q, want %q", name, got, want)
		}
	}
}

func TestMigrateDatabaseSymlinkIncludesCommittedWAL(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink fixture requires privilege on Windows")
	}
	root := t.TempDir()
	realSource := filepath.Join(root, "old", "harness.db")
	linkedSource := filepath.Join(root, "old", "legacy.db")
	destination := filepath.Join(root, "new", "harness.db")
	createMigrationSourceDB(t, realSource)

	db, err := sql.Open("sqlite", "file:"+realSource)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`INSERT INTO sessions(id, created_at, updated_at) VALUES('ses_wal', '2026-12-07T00:00:00Z', '2026-12-07T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(realSource + "-wal"); err != nil {
		t.Fatalf("test fixture did not create WAL: %v", err)
	}
	if err := os.Symlink(realSource, linkedSource); err != nil {
		t.Fatal(err)
	}
	if _, err := migrateDatabase(linkedSource, destination, false); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	migrated, err := sql.Open("sqlite", "file:"+destination)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = migrated.Close() }()
	var count int
	if err := migrated.QueryRow(`SELECT COUNT(*) FROM sessions WHERE id = 'ses_wal'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("committed WAL row count=%d, want 1", count)
	}
}

func TestMigrateDatabaseReadOnlyArchive(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod read-only archive semantics differ on Windows")
	}
	root := t.TempDir()
	source := filepath.Join(root, "archive", "harness.db")
	destination := filepath.Join(root, "new", "harness.db")
	createMigrationSourceDB(t, source)
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		_ = os.Remove(source + suffix)
	}
	sourceDir := filepath.Dir(source)
	if err := os.Chmod(source, 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sourceDir, 0o555); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(sourceDir, 0o755) }()

	if _, err := migrateDatabase(source, destination, false); err != nil {
		t.Fatal(err)
	}
	if _, err := harnessqlite.InspectReadOnly(context.Background(), destination); err != nil {
		t.Fatal(err)
	}
}

func TestMigrateDatabaseRejectsInvalidSourceAndLeavesDestinationUntouched(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "old", "harness.db")
	destination := filepath.Join(root, "new", "harness.db")
	writeMigrationFile(t, source, "not a sqlite database")
	writeMigrationFile(t, destination, "working-destination")
	writeMigrationFile(t, destination+"-wal", "working-wal")

	_, err := migrateDatabase(source, destination, true)
	if err == nil {
		t.Fatal("expected invalid source error")
	}
	assertDestinationSet(t, destination, map[string]string{"": "working-destination", "-wal": "working-wal"})
	if matches, globErr := filepath.Glob(destination + ".backup-*"); globErr != nil || len(matches) != 0 {
		t.Fatalf("unexpected backup dirs=%v err=%v", matches, globErr)
	}
}

func TestMigrateDatabaseRejectsValidSQLiteWithoutHarnessSchema(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "old", "harness.db")
	destination := filepath.Join(root, "new", "harness.db")
	if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+source)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE unrelated(id INTEGER PRIMARY KEY)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	writeMigrationFile(t, destination, "working-destination")

	_, err = migrateDatabase(source, destination, true)
	if err == nil || !strings.Contains(err.Error(), "schema_migrations") {
		t.Fatalf("expected harness schema error, got %v", err)
	}
	if got := readMigrationFile(t, destination); got != "working-destination" {
		t.Fatalf("destination changed despite rejection: %q", got)
	}
}

func TestMigrateDatabaseRejectsForgedMigrationsWithoutHarnessTables(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "old", "harness.db")
	destination := filepath.Join(root, "new", "harness.db")
	if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+source)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE schema_migrations(version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at TEXT NOT NULL); INSERT INTO schema_migrations(version, name, applied_at) VALUES(1, '001_init.sql', '2026-12-07T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	writeMigrationFile(t, destination, "working-destination")

	_, err = migrateDatabase(source, destination, true)
	if err == nil || !strings.Contains(err.Error(), "missing required table") {
		t.Fatalf("expected required table error, got %v", err)
	}
	if got := readMigrationFile(t, destination); got != "working-destination" {
		t.Fatalf("destination changed despite rejection: %q", got)
	}
}

func TestMigrateDatabaseRejectsDirectoryDestination(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "old", "harness.db")
	destination := filepath.Join(root, "new", "harness.db")
	createMigrationSourceDB(t, source)
	if err := os.MkdirAll(destination, 0o755); err != nil {
		t.Fatal(err)
	}
	writeMigrationFile(t, filepath.Join(destination, "unrelated.txt"), "keep me")

	_, err := migrateDatabase(source, destination, true)
	if err == nil || !strings.Contains(err.Error(), "directory") {
		t.Fatalf("expected directory error, got %v", err)
	}
	info, statErr := os.Stat(destination)
	if statErr != nil || !info.IsDir() {
		t.Fatalf("destination directory changed: info=%v err=%v", info, statErr)
	}
	if got := readMigrationFile(t, filepath.Join(destination, "unrelated.txt")); got != "keep me" {
		t.Fatalf("unrelated contents changed: %q", got)
	}
}

func TestMigrateDatabaseWithoutSourceWALLeavesNoDestinationWAL(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "old", "harness.db")
	destination := filepath.Join(root, "new", "harness.db")
	createMigrationSourceDB(t, source)
	writeMigrationFile(t, destination, "trial-destination")
	writeMigrationFile(t, destination+"-wal", "stale-wal")

	if _, err := migrateDatabase(source, destination, true); err != nil {
		t.Fatal(err)
	}
	if _, err := harnessqlite.InspectReadOnly(context.Background(), destination); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(destination + "-wal"); !os.IsNotExist(err) {
		t.Fatalf("stale destination WAL survived: %v", err)
	}
}

func TestMigrateDatabaseRefusesExistingDestinationWithoutForce(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "old", "harness.db")
	destination := filepath.Join(root, "new", "harness.db")
	createMigrationSourceDB(t, source)
	writeMigrationFile(t, destination, "destination")

	_, err := migrateDatabase(source, destination, false)
	if err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("expected --force error, got %v", err)
	}
	if got := readMigrationFile(t, destination); got != "destination" {
		t.Fatalf("destination changed despite refusal: %q", got)
	}
}

func TestMigrateDatabaseMidBackupFailureLeavesDestinationUntouched(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "old", "harness.db")
	destination := filepath.Join(root, "new", "harness.db")
	createMigrationSourceDB(t, source)
	writeMigrationFile(t, destination, "destination-main")
	writeMigrationFile(t, destination+"-wal", "destination-wal")

	calls := 0
	replaceMigrationOps(t, func(sourcePath, destinationPath string) (databaseSnapshotFile, error) {
		calls++
		if calls == 2 {
			return databaseSnapshotFile{}, errors.New("injected backup failure")
		}
		return copyFileAtomicallyStable(sourcePath, destinationPath)
	}, nil, nil)

	_, err := migrateDatabase(source, destination, true)
	if err == nil || !strings.Contains(err.Error(), "injected backup failure") {
		t.Fatalf("expected backup failure, got %v", err)
	}
	assertDestinationSet(t, destination, map[string]string{"": "destination-main", "-wal": "destination-wal"})
	if matches, globErr := filepath.Glob(destination + ".backup-*"); globErr != nil || len(matches) != 0 {
		t.Fatalf("partial backup dirs=%v err=%v", matches, globErr)
	}
}

func TestMigrateDatabaseRemoveFailureRestoresDestination(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "old", "harness.db")
	destination := filepath.Join(root, "new", "harness.db")
	createMigrationSourceDB(t, source)
	writeMigrationFile(t, destination, "destination-main")
	writeMigrationFile(t, destination+"-wal", "destination-wal")
	writeMigrationFile(t, destination+"-shm", "destination-shm")

	failed := false
	replaceMigrationOps(t, nil, func(path string) error {
		if path == destination && !failed {
			failed = true
			return errors.New("injected remove failure")
		}
		return os.Remove(path)
	}, nil)

	_, err := migrateDatabase(source, destination, true)
	if err == nil || !strings.Contains(err.Error(), "original database was restored") {
		t.Fatalf("expected restored error, got %v", err)
	}
	assertDestinationSet(t, destination, map[string]string{"": "destination-main", "-wal": "destination-wal", "-shm": "destination-shm"})
}

func TestMigrateDatabaseInstallFailureRestoresDestination(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "old", "harness.db")
	destination := filepath.Join(root, "new", "harness.db")
	createMigrationSourceDB(t, source)
	writeMigrationFile(t, destination, "destination-main")
	writeMigrationFile(t, destination+"-wal", "destination-wal")

	replaceMigrationOps(t, nil, nil, func(_, _ string) error {
		return errors.New("injected install failure")
	})

	_, err := migrateDatabase(source, destination, true)
	if err == nil || !strings.Contains(err.Error(), "original database was restored") {
		t.Fatalf("expected restored error, got %v", err)
	}
	assertDestinationSet(t, destination, map[string]string{"": "destination-main", "-wal": "destination-wal"})
}

func TestMigrateDatabaseCLI(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "old", "harness.db")
	destination := filepath.Join(root, "new", "harness.db")
	createMigrationSourceDB(t, source)
	var stdout, stderr bytes.Buffer
	code := Main([]string{"migrate-db", "--from", source, "--to", destination}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "migrated database") {
		t.Fatalf("stdout=%q", stdout.String())
	}
}

func TestMigrateDatabasePreservesDestinationCreatedDuringInstall(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source.db")
	destination := filepath.Join(root, "destination.db")
	createMigrationSourceDB(t, source)

	link := linkMigrationFile
	t.Cleanup(func() { linkMigrationFile = link })
	linkMigrationFile = func(stage, target string) error {
		// Simulate another ordinary writer after the final preflight check,
		// at the point where the filesystem has to enforce no replacement.
		if target != destination {
			t.Fatalf("unexpected destination %q", target)
		}
		writeMigrationFile(t, target, "new destination created meanwhile")
		return os.Link(stage, target)
	}
	backup, err := migrateDatabase(source, destination, false)
	if err == nil || !errors.Is(err, os.ErrExist) || backup != "" {
		t.Fatalf("backup=%q err=%v", backup, err)
	}
	if got := readMigrationFile(t, destination); got != "new destination created meanwhile" {
		t.Fatalf("new destination changed: %q", got)
	}
}
