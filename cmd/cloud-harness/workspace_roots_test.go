package main

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestWorkspaceRootConfiguration(t *testing.T) {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	var values multiStringFlag
	fs.Var(&values, "workspace-root", "")
	if err := fs.Parse([]string{"--workspace-root", "/one", "--workspace-root", "/two"}); err != nil {
		t.Fatal(err)
	}
	got, explicit := workspaceRootConfiguration(values, "/env")
	if !explicit || !reflect.DeepEqual(got, []string{"/one", "/two"}) {
		t.Fatalf("flag roots = %#v, %t", got, explicit)
	}

	got, explicit = workspaceRootConfiguration(nil, " /env-one, ,/env-two ")
	if !explicit || !reflect.DeepEqual(got, []string{"/env-one", "/env-two"}) {
		t.Fatalf("environment roots = %#v, %t", got, explicit)
	}
	got, explicit = workspaceRootConfiguration(nil, " , ")
	if !explicit || len(got) != 0 {
		t.Fatalf("separator-only environment = %#v, %t", got, explicit)
	}
	got, explicit = workspaceRootConfiguration(nil, "  ")
	if explicit || len(got) != 0 {
		t.Fatalf("blank environment = %#v, %t", got, explicit)
	}
}

func TestServeRejectsFilesystemWorkspaceRootBeforeStartup(t *testing.T) {
	setDiagnosticEnv(t, "", "")
	t.Setenv("CLOUD_HARNESS_WORKSPACE_ROOTS", "")
	configDir := t.TempDir()
	configPath := filepath.Join(configDir, "config.json")
	if err := os.WriteFile(configPath, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLOUD_HARNESS_CONFIG", configPath)
	root := t.TempDir()
	dbPath := filepath.Join(root, "must-not-exist.db")
	var stdout, stderr bytes.Buffer
	code := Main([]string{"serve", "--addr", "127.0.0.1:0", "--workspace", root, "--db", dbPath, "--workspace-root", "/"}, &stdout, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "/ is never allowed as a workspace root") {
		t.Fatalf("serve exit=%d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("serve announced startup: %q", stdout.String())
	}
	if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
		t.Fatalf("serve initialized the store before rejecting the root: %v", err)
	}
}

func TestUsageDocumentsWorkspaceRootFlag(t *testing.T) {
	if !strings.Contains(usage, "[--workspace-root DIR]...") {
		t.Fatalf("usage does not document --workspace-root:\n%s", usage)
	}
}
