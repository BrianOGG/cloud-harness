package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	harnessqlite "github.com/BrianOGG/cloud-harness/internal/storage/sqlite"
)

const migrateDBUsage = "usage: cloud-harness migrate-db --from PATH --to PATH [--force]"

var (
	copyMigrationFile   = copyFileAtomicallyStable
	removeMigrationFile = os.Remove
	renameMigrationFile = os.Rename
	linkMigrationFile   = os.Link
)

func cmdMigrateDB(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("migrate-db", flag.ContinueOnError)
	fs.SetOutput(stderr)
	from := fs.String("from", "", "source SQLite database path")
	to := fs.String("to", "", "destination SQLite database path")
	force := fs.Bool("force", false, "back up and replace an existing destination database set")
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
		_, _ = fmt.Fprintf(stdout, "previous destination copied to: %s\n", backupDir)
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
	if !sourceInfo.Mode().IsRegular() {
		kind := "unsupported file type"
		if sourceInfo.IsDir() {
			kind = "directory"
		}
		return "", fmt.Errorf("source database %q is a %s", source, kind)
	}
	if destinationInfo, statErr := os.Stat(destination); statErr == nil {
		if os.SameFile(sourceInfo, destinationInfo) {
			return "", fmt.Errorf("source and destination databases must differ")
		}
	}

	destinationFiles, err := existingDatabaseFiles(destination)
	if err != nil {
		return "", err
	}
	if err := validateDestinationDatabaseFiles(destinationFiles); err != nil {
		return "", err
	}
	if len(destinationFiles) > 0 && !force {
		return "", fmt.Errorf("destination database or sidecar already exists; rerun with --force to back it up before migrating")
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
	if err := harnessqlite.CreateHarnessSnapshot(context.Background(), source, stage); err != nil {
		return "", err
	}
	return installMigratedDatabase(stage, destination, destinationFiles)
}

func installMigratedDatabase(stage, destination string, destinationFiles []string) (string, error) {
	backupDir := ""
	if err := checkMigrationDestination(destination, destinationFiles); err != nil {
		return "", err
	}
	if len(destinationFiles) == 0 {
		// Stage is beside the destination on the same filesystem. Unlike
		// Rename, Link fails atomically if another process created the path
		// after the check, without changing either file.
		if err := linkMigrationFile(stage, destination); err != nil {
			if errors.Is(err, os.ErrExist) {
				return "", fmt.Errorf("destination database appeared during migration; not overwritten: %w", err)
			}
			return "", fmt.Errorf("install migrated database without replacing a file: %w", err)
		}
	} else {
		var err error
		backupDir, err = backupDatabaseFiles(destination, destinationFiles)
		if err != nil {
			return "", err
		}
		if err := checkMigrationDestination(destination, destinationFiles); err != nil {
			return backupDir, err
		}
		if err := removeDatabaseFiles(destinationFiles); err != nil {
			return backupDir, recoveredMigrationError(backupDir, destinationFiles, fmt.Errorf("remove existing destination database: %w", err))
		}
		if err := renameMigrationFile(stage, destination); err != nil {
			return backupDir, recoveredMigrationError(backupDir, destinationFiles, fmt.Errorf("install migrated database: %w", err))
		}
	}
	if err := syncDirectory(filepath.Dir(destination)); err != nil {
		return backupDir, fmt.Errorf("migrated database installed, but sync destination directory: %w", err)
	}
	return backupDir, nil
}

func recoveredMigrationError(backupDir string, files []string, cause error) error {
	if restoreErr := restoreDatabaseFiles(backupDir, files); restoreErr != nil {
		return fmt.Errorf("%v; automatic restoration failed: %v; the complete original database copy is preserved in %q", cause, restoreErr, backupDir)
	}
	return fmt.Errorf("%v; the original database was restored; its backup copy is retained in %q", cause, backupDir)
}

func validateDestinationDatabaseFiles(files []string) error {
	for _, path := range files {
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			continue
		}
		kind := "unsupported file type"
		switch {
		case info.IsDir():
			kind = "directory"
		case info.Mode()&os.ModeSymlink != 0:
			kind = "symlink"
		}
		return fmt.Errorf("destination database path %q is a %s; move or resolve it manually before migrating", path, kind)
	}
	return nil
}

func existingDatabaseFiles(databasePath string) ([]string, error) {
	paths := make([]string, 0, 4)
	for _, path := range databaseFileSet(databasePath) {
		if _, err := os.Lstat(path); err == nil {
			paths = append(paths, path)
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("inspect migration destination %q: %w", path, err)
		}
	}
	return paths, nil
}

func checkMigrationDestination(path string, expected []string) error {
	current, err := existingDatabaseFiles(path)
	if err != nil {
		return err
	}
	if !slices.Equal(current, expected) {
		return fmt.Errorf("destination database or sidecars changed during preparation; stop destination writers and retry")
	}
	return validateDestinationDatabaseFiles(current)
}

func databaseFileSet(databasePath string) []string {
	return []string{databasePath, databasePath + "-wal", databasePath + "-shm", databasePath + "-journal"}
}

func backupDatabaseFiles(databasePath string, files []string) (backupDir string, err error) {
	base := databasePath + ".backup-" + time.Now().UTC().Format("20060102T150405")
	backupDir = base
	for i := 1; ; i++ {
		if err := os.Mkdir(backupDir, 0o700); err == nil {
			break
		} else if !errors.Is(err, os.ErrExist) {
			return "", fmt.Errorf("create database backup directory: %w", err)
		}
		backupDir = fmt.Sprintf("%s-%d", base, i)
	}
	backupPath := backupDir
	complete := false
	defer func() {
		if !complete {
			_ = os.RemoveAll(backupPath)
		}
	}()
	before, err := readDatabaseSnapshot(files)
	if err != nil {
		return "", fmt.Errorf("read destination database before backup: %w", err)
	}
	copied := make([]databaseSnapshotFile, len(files))
	for i, path := range files {
		copied[i], err = copyMigrationFile(path, filepath.Join(backupDir, filepath.Base(path)))
		if err != nil {
			return "", fmt.Errorf("back up destination database file %q: %w", path, err)
		}
	}
	after, err := readDatabaseSnapshot(files)
	if err != nil {
		return "", fmt.Errorf("verify destination database backup: %w", err)
	}
	if !equalDatabaseSnapshot(before, copied) || !equalDatabaseSnapshot(before, after) {
		return "", fmt.Errorf("destination database changed while backing up; stop cloud-harness processes and retry")
	}
	if err := syncDirectory(backupPath); err != nil {
		return "", fmt.Errorf("sync database backup directory: %w", err)
	}
	if err := syncDirectory(filepath.Dir(backupPath)); err != nil {
		return "", fmt.Errorf("sync database backup parent directory: %w", err)
	}
	complete = true
	return backupDir, nil
}

func copyFileAtomicallyStable(sourcePath, destinationPath string) (databaseSnapshotFile, error) {
	temporary, err := os.CreateTemp(filepath.Dir(destinationPath), ".cloud-harness-copy-")
	if err != nil {
		return databaseSnapshotFile{}, err
	}
	temporaryPath := temporary.Name()
	if err := temporary.Close(); err != nil {
		_ = os.Remove(temporaryPath)
		return databaseSnapshotFile{}, err
	}
	removeTemporary := true
	defer func() {
		if removeTemporary {
			_ = os.Remove(temporaryPath)
		}
	}()
	snapshot, stable, err := copyDatabaseFile(sourcePath, temporaryPath)
	if err != nil {
		return databaseSnapshotFile{}, err
	}
	if !stable {
		return databaseSnapshotFile{}, fmt.Errorf("%q changed while copying", sourcePath)
	}
	if err := os.Rename(temporaryPath, destinationPath); err != nil {
		return databaseSnapshotFile{}, err
	}
	removeTemporary = false
	if err := syncCopiedDatabaseFile(destinationPath); err != nil {
		return databaseSnapshotFile{}, err
	}
	return snapshot, nil
}

func syncCopiedDatabaseFile(path string) error {
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("open copied database file for sync: %w", err)
	}
	syncErr := file.Sync()
	closeErr := file.Close()
	if syncErr != nil {
		return fmt.Errorf("sync copied database file: %w", syncErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close synced database file: %w", closeErr)
	}
	return nil
}

func removeDatabaseFiles(files []string) error {
	for i := len(files) - 1; i >= 0; i-- {
		if err := removeMigrationFile(files[i]); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func restoreDatabaseFiles(backupDir string, files []string) error {
	errs := make([]error, 0)
	for _, destination := range files {
		if err := removeMigrationFile(destination); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	for _, destination := range files {
		if _, err := copyMigrationFile(filepath.Join(backupDir, filepath.Base(destination)), destination); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
