package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestClassifiedRetentionConfigurationAndFallback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"retention_days":30,"sensitive_retention_days":0,"secret_retention_days":7}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.EffectiveSensitiveRetentionDays() != 30 || cfg.EffectiveSecretRetentionDays() != 7 {
		t.Fatalf("effective retention = %d/%d", cfg.EffectiveSensitiveRetentionDays(), cfg.EffectiveSecretRetentionDays())
	}
	cfg.RetentionDays = 0
	if cfg.EffectiveSensitiveRetentionDays() != 0 {
		t.Fatal("zero general retention should disable fallback cleanup")
	}
	cfg.SensitiveRetentionDays = 3
	if cfg.EffectiveSensitiveRetentionDays() != 3 {
		t.Fatal("explicit classified retention was ignored")
	}
}

func TestClassifiedRetentionEnvironmentAndValidation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"CLOUD_HARNESS_RETENTION_DAYS":           "10",
		"CLOUD_HARNESS_SENSITIVE_RETENTION_DAYS": "5",
		"CLOUD_HARNESS_SECRET_RETENTION_DAYS":    "2",
	}
	cfg, err := Load(path, func(key string) string { return env[key] })
	if err != nil || cfg.EffectiveSensitiveRetentionDays() != 5 || cfg.EffectiveSecretRetentionDays() != 2 {
		t.Fatalf("env retention = %+v, %v", cfg, err)
	}
	for _, key := range []string{"CLOUD_HARNESS_RETENTION_DAYS", "CLOUD_HARNESS_SENSITIVE_RETENTION_DAYS", "CLOUD_HARNESS_SECRET_RETENTION_DAYS"} {
		env[key] = "-1"
		if _, err := Load(path, func(name string) string { return env[name] }); err == nil {
			t.Fatalf("%s accepted a negative value", key)
		}
		delete(env, key)
	}
	if err := os.WriteFile(path, []byte(`{"secret_retention_days":-1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path, func(string) string { return "" }); err == nil {
		t.Fatal("negative file retention was accepted")
	}
}
