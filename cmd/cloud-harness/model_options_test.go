package main

import (
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/config"
)

func TestBuildProviderEmptyStaysUnconfigured(t *testing.T) {
	prov, err := buildProvider(config.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if prov != nil {
		t.Fatalf("empty config built provider %T", prov)
	}
}

func TestBuildProviderRejectsMock(t *testing.T) {
	if _, err := buildProvider(config.Config{Provider: "mock"}); err == nil {
		t.Fatal("mock provider should not be available in production")
	}
}

func TestDesktopModels(t *testing.T) {
	cfg := config.Config{Provider: "openai", OpenAIModel: "configured"}
	rows := desktopModels(configuredModelOptions(cfg), "")
	if len(rows) != 1 || rows[0].Name != "configured" {
		t.Fatalf("configured provider lost: %+v", rows)
	}
	cfg.ModelProfiles = map[string]config.ModelProfile{"a": {Model: "first"}, "z": {Model: "executor"}}
	cfg.ModelRoles.Executor = "z"
	rows = desktopModels(configuredModelOptions(cfg), cfg.ModelRoles.Executor)
	if len(rows) != 2 || rows[0].ID != "profile:z" || rows[1].ID != "profile:a" {
		t.Fatalf("executor order: %+v", rows)
	}
	if rows := desktopModels(configuredModelOptions(config.Config{}), ""); rows == nil || len(rows) != 0 {
		t.Fatalf("unconfigured desktop models: %+v", rows)
	}
}

func TestConfiguredModelOptions(t *testing.T) {
	cfg := config.Config{Provider: "anthropic", AnthropicModel: "default-anthropic", ModelProfiles: map[string]config.ModelProfile{"z": {Model: "last"}, "a": {Model: "first", FallbackModel: "backup"}}}
	rows := configuredModelOptions(cfg)
	if len(rows) != 3 || rows[0].ID != "default" || rows[0].Model != "default-anthropic" || rows[0].Provider != "anthropic" || rows[1].ID != "profile:a" || rows[1].Model != "first" || rows[1].FallbackModel != "backup" || rows[2].ID != "profile:z" {
		t.Fatalf("catalog=%+v", rows)
	}
	cfg.ModelRoles.Executor = "a"
	rows = configuredModelOptions(cfg)
	if rows[0].Model != "first" || rows[0].FallbackModel != "backup" {
		t.Fatal("default executor route was lost")
	}
	rows = configuredModelOptions(config.Config{})
	if rows == nil || len(rows) != 0 {
		t.Fatalf("empty config should not expose built-in model: %+v", rows)
	}
}
