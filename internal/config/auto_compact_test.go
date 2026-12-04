package config

import "testing"

func TestAutoCompactConfigurationAndEnvironment(t *testing.T) {
	env := map[string]string{
		"CLOUD_HARNESS_AUTO_COMPACT_TURNS":             "7",
		"CLOUD_HARNESS_AUTO_COMPACT_TOKENS":            "12000",
		"CLOUD_HARNESS_DISABLE_AUTO_COMPACT":           "true",
		"CLOUD_HARNESS_MEMORY_CONSOLIDATION_THRESHOLD": "9",
		"CLOUD_HARNESS_DISABLE_MEMORY_CONSOLIDATION":   "true",
	}
	cfg, err := Load("", func(key string) string { return env[key] })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AutoCompactTurns != 7 || cfg.AutoCompactTokens != 12000 || !cfg.DisableAutoCompact {
		t.Fatalf("auto compaction config = %+v", cfg)
	}
	if cfg.MemoryConsolidationThreshold != 9 || !cfg.DisableMemoryConsolidation {
		t.Fatalf("memory consolidation config = %+v", cfg)
	}
}

func TestAutoCompactConfigurationRejectsNegativeValues(t *testing.T) {
	for _, tc := range []struct {
		key   string
		value string
	}{
		{"CLOUD_HARNESS_AUTO_COMPACT_TURNS", "-1"},
		{"CLOUD_HARNESS_AUTO_COMPACT_TOKENS", "-1"},
		{"CLOUD_HARNESS_DISABLE_AUTO_COMPACT", "sometimes"},
		{"CLOUD_HARNESS_MEMORY_CONSOLIDATION_THRESHOLD", "-1"},
		{"CLOUD_HARNESS_DISABLE_MEMORY_CONSOLIDATION", "sometimes"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			if _, err := Load("", func(key string) string {
				if key == tc.key {
					return tc.value
				}
				return ""
			}); err == nil {
				t.Fatalf("invalid %s was accepted", tc.key)
			}
		})
	}
}
