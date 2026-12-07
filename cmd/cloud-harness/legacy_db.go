package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/BrianOGG/cloud-harness/internal/config"
)

func warnLegacyDefaultDB(stderr io.Writer, workspaceAbs string) {
	if stderr == nil || workspaceAbs == "" {
		return
	}
	cwd, err := os.Getwd()
	if err != nil {
		return
	}
	if canonicalDatabaseDir(cwd) == canonicalDatabaseDir(workspaceAbs) {
		return
	}
	legacyDB := filepath.Join(cwd, config.DefaultDB)
	info, err := os.Stat(legacyDB)
	if err != nil || info.IsDir() {
		return
	}
	newDB := filepath.Join(workspaceAbs, config.DefaultDB)
	quote := shellQuote
	if runtime.GOOS == "windows" {
		quote = powerShellQuote
	}
	_, _ = fmt.Fprintf(stderr, `warning: legacy default database detected
  old database: %s
  new database: %s
  Cloud Harness will not copy the old database automatically. This command uses the new database; sessions, runs, approvals, and queued work recorded only in the old database will not appear or resume here.
  To inspect or resume the old database without migrating, pass:
    --db %s
  To migrate it manually, first stop every cloud-harness process using either database and confirm the new database has no data you need, then run:
    %s
  The migration command overwrites same-named files in the new database directory.
`, legacyDB, newDB, quote(legacyDB), legacyDBMigrationCommand(legacyDB, newDB))
}

func legacyDBMigrationCommand(legacyDB, newDB string) string {
	newDir := filepath.Dir(newDB)
	if runtime.GOOS == "windows" {
		return fmt.Sprintf("New-Item -ItemType Directory -Force -Path %s | Out-Null; Copy-Item -Force -Path %s -Destination %s; if (Test-Path %s) { Copy-Item -Force -Path %s -Destination %s }",
			powerShellQuote(newDir), powerShellQuote(legacyDB), powerShellQuote(newDB), powerShellQuote(legacyDB+"-wal"), powerShellQuote(legacyDB+"-wal"), powerShellQuote(newDB+"-wal"))
	}
	return fmt.Sprintf("mkdir -p %s && cp -p %s %s && if [ -e %s ]; then cp -p %s %s; fi",
		shellQuote(newDir), shellQuote(legacyDB), shellQuote(newDB), shellQuote(legacyDB+"-wal"), shellQuote(legacyDB+"-wal"), shellQuote(newDB+"-wal"))
}

func canonicalDatabaseDir(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved
	}
	return abs
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'"'"'`) + "'"
}

func powerShellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}
