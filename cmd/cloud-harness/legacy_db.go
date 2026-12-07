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
	_, _ = fmt.Fprintf(stderr, `warning: possible legacy default database detected
  candidate database: %s
  new database: %s
  Cloud Harness will not copy the candidate automatically. This command uses the new database; sessions, runs, approvals, and queued work recorded only in the candidate database will not appear or resume here.
  The candidate may also be the current database for the launch directory or another workspace. Inspect it first, and migrate it only after verifying that its history belongs in the target workspace.
  To inspect or resume the candidate without migrating, pass:
    --db %s
  To migrate it manually, first stop every cloud-harness process using either database, then run:
    cloud-harness migrate-db --from %s --to %s --force
  If the destination exists, --force copies the complete destination database set into a timestamped backup before installing the verified candidate. Migration validates the candidate as a Cloud Harness SQLite database and consolidates committed WAL data into one file.
`, legacyDB, newDB, quote(legacyDB), quote(legacyDB), quote(newDB))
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
	replacer := strings.NewReplacer(
		`'`, `''`,
		`‘`, `‘‘`,
		`’`, `’’`,
		`‚`, `‚‚`,
		`‛`, `‛‛`,
	)
	return "'" + replacer.Replace(value) + "'"
}
