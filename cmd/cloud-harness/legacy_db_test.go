package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/config"
)

func writeLegacyDefaultDB(t *testing.T, launch string) string {
	t.Helper()
	path := filepath.Join(launch, config.DefaultDB)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("sqlite fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestShellQuoteEscapesSingleQuotes(t *testing.T) {
	if got, want := shellQuote("a'b c"), `'a'"'"'b c'`; got != want {
		t.Fatalf("shellQuote=%q, want %q", got, want)
	}
	if got, want := powerShellQuote("a'b c"), "'a''b c'"; got != want {
		t.Fatalf("powerShellQuote=%q, want %q", got, want)
	}
	if got, want := powerShellQuote("a‘b’c‚d‛e"), "'a‘‘b’’c‚‚d‛‛e'"; got != want {
		t.Fatalf("powerShellQuote smart quotes=%q, want %q", got, want)
	}
}

func TestWarnLegacyDefaultDBPrintsMigrationGuidance(t *testing.T) {
	launch := t.TempDir()
	workspace := t.TempDir()
	legacy := writeLegacyDefaultDB(t, launch)
	t.Chdir(launch)

	var stderr bytes.Buffer
	warnLegacyDefaultDB(&stderr, workspace)
	output := stderr.String()
	for _, want := range []string{
		"warning: possible legacy default database detected",
		"candidate database: " + legacy,
		"new database: " + filepath.Join(workspace, config.DefaultDB),
		"will not copy the candidate automatically",
		"will not appear or resume here",
		"Inspect it first",
		"--db " + shellQuote(legacy),
		"cloud-harness migrate-db --from " + shellQuote(legacy) + " --to " + shellQuote(filepath.Join(workspace, config.DefaultDB)) + " --force",
		"timestamped backup",
	} {
		if !strings.Contains(output, want) {
			t.Fatalf("warning missing %q:\n%s", want, output)
		}
	}
}

func TestWarnLegacyDefaultDBSkipsMissingOrSameDatabase(t *testing.T) {
	launch := t.TempDir()
	workspace := t.TempDir()
	t.Chdir(launch)

	var stderr bytes.Buffer
	warnLegacyDefaultDB(&stderr, workspace)
	if stderr.Len() != 0 {
		t.Fatalf("missing legacy database produced warning: %q", stderr.String())
	}

	writeLegacyDefaultDB(t, launch)
	warnLegacyDefaultDB(&stderr, launch)
	if stderr.Len() != 0 {
		t.Fatalf("same launch/workspace database produced warning: %q", stderr.String())
	}
}

func TestLoadWarnsOnlyForImplicitWorkspaceDefaultDB(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(configPath, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	setDiagnosticEnv(t, configPath, "")
	launch := t.TempDir()
	workspace := t.TempDir()
	writeLegacyDefaultDB(t, launch)
	t.Chdir(launch)

	var stderr bytes.Buffer
	cfg, err := load(&commonFlags{workspace: workspace}, &stderr)
	if err != nil {
		t.Fatal(err)
	}
	wantDB := filepath.Join(workspace, config.DefaultDB)
	if cfg.DBPath != wantDB {
		t.Fatalf("DBPath=%q, want %q", cfg.DBPath, wantDB)
	}
	if !strings.Contains(stderr.String(), "warning: possible legacy default database detected") {
		t.Fatalf("implicit default did not warn: %q", stderr.String())
	}

	stderr.Reset()
	explicit := filepath.Join(t.TempDir(), "explicit.db")
	cfg, err = load(&commonFlags{workspace: workspace, db: explicit}, &stderr)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DBPath != explicit {
		t.Fatalf("explicit DBPath=%q, want %q", cfg.DBPath, explicit)
	}
	if stderr.Len() != 0 {
		t.Fatalf("explicit database produced warning: %q", stderr.String())
	}

	stderr.Reset()
	envDB := filepath.Join(t.TempDir(), "env.db")
	t.Setenv("CLOUD_HARNESS_DB", envDB)
	cfg, err = load(&commonFlags{workspace: workspace}, &stderr)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DBPath != envDB {
		t.Fatalf("environment DBPath=%q, want %q", cfg.DBPath, envDB)
	}
	if stderr.Len() != 0 {
		t.Fatalf("environment-selected database produced warning: %q", stderr.String())
	}
}
