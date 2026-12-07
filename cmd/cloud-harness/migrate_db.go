package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

const migrateDBUsage = "usage: cloud-harness migrate-db --from PATH --to PATH [--force]"

func cmdMigrateDB(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("migrate-db", flag.ContinueOnError)
	fs.SetOutput(stderr)
	from := fs.String("from", "", "source SQLite database path")
	to := fs.String("to", "", "destination SQLite database path")
	force := fs.Bool("force", false, "move an existing destination database set aside before migrating")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 || *from == "" || *to == "" {
		_, _ = fmt.Fprintln(stderr, migrateDBUsage)
		return 2
	}
	backupDir, err := migrateDatabase(*from, *to, *force)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	_, _ = fmt.Fprintf(stdout, "migrated database\nfrom: %s\nto: %s\n", *from, *to)
	if backupDir != "" {
		_, _ = fmt.Fprintf(stdout, "previous destination moved to: %s\n", backupDir)
	}
	return 0
}

func migrateDatabase(sourcePath, destinationPath string, force bool) (string, error) {
	source, err := filepath.Abs(sourcePath)
	if err != nil {
		return "", err
	}
	destination, err := filepath.Abs(destinationPath)
	if err != nil {
		return "", err
	}
	if source == destination {
		return "", fmt.Errorf("source and destination databases must differ")
	}
	sourceInfo, err := os.Stat(source)
	if err != nil {
		return "", fmt.Errorf("read source database: %w", err)
	}
	if sourceInfo.IsDir() {
		return "", fmt.Errorf("source database %q is a directory", source)
	}
	if destinationInfo, statErr := os.Stat(destination); statErr == nil {
		if os.SameFile(sourceInfo, destinationInfo) {
			return "", fmt.Errorf("source and destination databases must differ")
		}
	}

	destinationFiles := existingDatabaseFiles(destination)
	if len(destinationFiles) > 0 && !force {
		return "", fmt.Errorf("destination database or sidecar already exists; rerun with --force to move it aside before migrating")
	}
	destinationDir := filepath.Dir(destination)
	if err := os.MkdirAll(destinationDir, 0o755); err != nil {
		return "", err
	}
	stageDir, err := os.MkdirTemp(destinationDir, ".cloud-harness-migrate-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(stageDir) }()
	stage := filepath.Join(stageDir, "migration.db")
	if err := copyStableDatabase(source, stage); err != nil {
		return "", err
	}

	backupDir := ""
	if len(destinationFiles) > 0 {
		backupDir, err = moveDatabaseFilesAside(destination, destinationFiles)
		if err != nil {
			return "", err
		}
	}
	if err := os.Rename(stage, destination); err != nil {
		return "", fmt.Errorf("install migrated database: %w", err)
	}
	if _, err := os.Stat(stage + "-wal"); err == nil {
		if err := os.Rename(stage+"-wal", destination+"-wal"); err != nil {
			return "", fmt.Errorf("install migrated database WAL: %w", err)
		}
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return backupDir, nil
}

func existingDatabaseFiles(databasePath string) []string {
	paths := make([]string, 0, 4)
	for _, path := range databaseFileSet(databasePath) {
		if _, err := os.Lstat(path); err == nil {
			paths = append(paths, path)
		}
	}
	return paths
}

func databaseFileSet(databasePath string) []string {
	return []string{databasePath, databasePath + "-wal", databasePath + "-shm", databasePath + "-journal"}
}

func moveDatabaseFilesAside(databasePath string, files []string) (string, error) {
	base := databasePath + ".backup-" + time.Now().UTC().Format("20060102T150405")
	backupDir := base
	for i := 1; ; i++ {
		if _, err := os.Lstat(backupDir); errors.Is(err, os.ErrNotExist) {
			break
		}
		backupDir = fmt.Sprintf("%s-%d", base, i)
	}
	if err := os.Mkdir(backupDir, 0o700); err != nil {
		return "", err
	}
	for _, path := range files {
		if err := os.Rename(path, filepath.Join(backupDir, filepath.Base(path))); err != nil {
			return backupDir, fmt.Errorf("move existing destination database aside: %w", err)
		}
	}
	return backupDir, nil
}
