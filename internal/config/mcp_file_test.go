package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestMCPFileConcurrentEditsPreserveCLIEntries(t *testing.T) {
	file := MCPFile{Path: filepath.Join(t.TempDir(), "config.json")}
	if err := os.WriteFile(file.Path, []byte(`{"Servers":[{"name":"operator","command":"approved"}],"mcp_servers":[{"name":"fallback","command":"other"}],"provider":"mock"}`), 0600); err != nil {
		t.Fatal(err)
	}
	errs := make(chan error, 2)
	for _, name := range []string{"first", "second"} {
		go func() {
			c := MCPServerConfig{Name: name, URL: "https://example.invalid/mcp"}
			errs <- file.Change(name, nil, &c)
		}()
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(file.Path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]json.RawMessage
	if json.Unmarshal(raw, &doc) != nil || doc["Servers"] == nil || doc["servers"] != nil {
		t.Fatal("changed active array key")
	}
	cfg, err := Load(file.Path, func(string) string { return "" })
	if err != nil || len(cfg.Servers) != 3 || cfg.Servers[0].Command != "approved" || cfg.MCPServers[0].Name != "fallback" {
		t.Fatal("concurrent update lost a connector or changed the fallback list")
	}
	for _, c := range cfg.Servers[1:] {
		if err := file.Change(c.Name, &c, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := file.Change("operator", &cfg.Servers[0], nil); err == nil {
		t.Fatal("deletion would activate a dormant alias on restart")
	}
}
