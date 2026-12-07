package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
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

func TestMigrateDatabaseMovesDestinationSetAside(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "old", "harness.db")
	destination := filepath.Join(root, "new", "harness.db")
	writeMigrationFile(t, source, "source-main")
	writeMigrationFile(t, source+"-wal", "source-wal")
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
	if got := readMigrationFile(t, destination); got != "source-main" {
		t.Fatalf("destination main=%q", got)
	}
	if got := readMigrationFile(t, destination+"-wal"); got != "source-wal" {
		t.Fatalf("destination wal=%q", got)
	}
	for _, path := range []string{destination + "-shm", destination + "-journal"} {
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

func TestMigrateDatabaseWithoutSourceWALLeavesNoDestinationWAL(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "old", "harness.db")
	destination := filepath.Join(root, "new", "harness.db")
	writeMigrationFile(t, source, "clean-source")
	writeMigrationFile(t, destination, "trial-destination")
	writeMigrationFile(t, destination+"-wal", "stale-wal")

	if _, err := migrateDatabase(source, destination, true); err != nil {
		t.Fatal(err)
	}
	if got := readMigrationFile(t, destination); got != "clean-source" {
		t.Fatalf("destination=%q", got)
	}
	if _, err := os.Lstat(destination + "-wal"); !os.IsNotExist(err) {
		t.Fatalf("stale destination WAL survived: %v", err)
	}
}

func TestMigrateDatabaseRefusesExistingDestinationWithoutForce(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "old", "harness.db")
	destination := filepath.Join(root, "new", "harness.db")
	writeMigrationFile(t, source, "source")
	writeMigrationFile(t, destination, "destination")

	_, err := migrateDatabase(source, destination, false)
	if err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("expected --force error, got %v", err)
	}
	if got := readMigrationFile(t, destination); got != "destination" {
		t.Fatalf("destination changed despite refusal: %q", got)
	}
}

func TestMigrateDatabaseCLI(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "old", "harness.db")
	destination := filepath.Join(root, "new", "harness.db")
	writeMigrationFile(t, source, "source")
	var stdout, stderr bytes.Buffer
	code := Main([]string{"migrate-db", "--from", source, "--to", destination}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "migrated database") {
		t.Fatalf("stdout=%q", stdout.String())
	}
}
