package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/config"
)

func TestOpenManagerLoadsRuntimeLimitsAndWebModelRoles(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(configPath, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLOUD_HARNESS_CONFIG", configPath)
	roles := `{"version":1,"planner":{"model_id":"","fallback_model_id":""},"executor":{"model_id":"","fallback_model_id":""},"fast":{"model_id":"default","fallback_model_id":"","model":"brief-model"}}`
	if err := os.WriteFile(filepath.Join(dir, "model-roles.json"), []byte(roles), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		Provider: "mock",
		DBPath:   filepath.Join(dir, "harness.db"),
		RuntimeLimits: config.RuntimeLimits{
			MaxModelCalls:       9,
			MaxChildConcurrency: 2,
		},
	}
	mgr, db, err := openManager(context.Background(), cfg, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if mgr.RuntimeLimits.MaxModelCalls != 9 || mgr.RuntimeLimits.MaxChildConcurrency != 2 {
		t.Fatalf("runtime limits = %+v", mgr.RuntimeLimits)
	}
	if mgr.ModelRouting == nil {
		t.Fatal("model routing was not loaded")
	}
	if _, profile, ok := mgr.ModelRouting.Profile(config.RoleFast); !ok || profile.Model != "brief-model" {
		t.Fatalf("fast profile = %+v, %t", profile, ok)
	}
}
