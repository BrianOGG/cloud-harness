package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/config"
	"github.com/BrianOGG/cloud-harness/internal/security"
)

func TestDefaultMCPConfigReload(t *testing.T) {
	dir := t.TempDir()
	for _, key := range []string{"XDG_CONFIG_HOME", "HOME", "AppData"} {
		t.Setenv(key, dir)
	}
	t.Setenv("CLOUD_HARNESS_CONFIG", "")
	settingsDir, err := security.ConfigDirectory()
	if err != nil {
		t.Fatal(err)
	}
	file := config.ActiveMCPFile(settingsDir)
	c := config.MCPServerConfig{Name: "docs", URL: "https://example.invalid/mcp"}
	if err := file.Change(c.Name, nil, &c); err != nil {
		t.Fatal(err)
	}
	cfg, err := load(nil)
	if err != nil || len(cfg.Servers) != 1 || cfg.Servers[0].URL != c.URL {
		t.Fatal("ordinary CLI startup did not load the saved connector", err)
	}
	st, err := os.Stat(file.Path)
	if err != nil || (runtime.GOOS != "windows" && st.Mode().Perm() != 0600) {
		t.Fatal("incorrect settings permissions")
	}
	explicit := filepath.Join(dir, "explicit.json")
	if err := os.WriteFile(explicit, []byte(`{"servers":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLOUD_HARNESS_CONFIG", explicit)
	cfg, err = load(nil)
	if err != nil || len(cfg.Servers) != 0 {
		t.Fatal("default connectors leaked into explicit config", err)
	}
}
