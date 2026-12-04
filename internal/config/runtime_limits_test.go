package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

func TestRuntimeLimitsDefaultsRemainZero(t *testing.T) {
	cfg, err := Load("", func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RuntimeLimits != (RuntimeLimits{}) {
		t.Fatalf("default runtime limits = %+v, want zero overrides", cfg.RuntimeLimits)
	}

	path := filepath.Join(t.TempDir(), "harness.json")
	body := `{"runtime_limits":{"max_model_calls":0,"max_tool_calls":0,"max_script_calls":0,"max_child_runs":0,"max_child_concurrency":0,"max_duration_sec":0,"repeat_warning_threshold":0,"no_progress_limit":0}}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(path, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RuntimeLimits != (RuntimeLimits{}) {
		t.Fatalf("explicit zero limits = %+v, want zero overrides", cfg.RuntimeLimits)
	}
}

func TestRuntimeLimitsFromFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "harness.json")
	body := `{
		"runtime_limits": {
			"max_model_calls": 12,
			"max_tool_calls": 34,
			"max_script_calls": 5,
			"max_child_runs": 6,
			"max_child_concurrency": 2,
			"max_duration_sec": 90,
			"repeat_warning_threshold": 4,
			"no_progress_limit": 7
		}
	}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path, func(string) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	want := RuntimeLimits{
		MaxModelCalls:          12,
		MaxToolCalls:           34,
		MaxScriptCalls:         5,
		MaxChildRuns:           6,
		MaxChildConcurrency:    2,
		MaxDurationSec:         90,
		RepeatWarningThreshold: 4,
		NoProgressLimit:        7,
	}
	if cfg.RuntimeLimits != want {
		t.Fatalf("runtime limits = %+v, want %+v", cfg.RuntimeLimits, want)
	}
}

func TestRuntimeLimitsRejectNegativeValues(t *testing.T) {
	for _, field := range []string{
		"max_model_calls",
		"max_tool_calls",
		"max_script_calls",
		"max_child_runs",
		"max_child_concurrency",
		"max_duration_sec",
		"repeat_warning_threshold",
		"no_progress_limit",
	} {
		t.Run(field, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "harness.json")
			body := fmt.Sprintf(`{"runtime_limits":{%q:-1}}`, field)
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := Load(path, func(string) string { return "" })
			if !domain.IsCode(err, domain.CodeInvalidArgument) {
				t.Fatalf("negative %s accepted: %v", field, err)
			}
			if !strings.Contains(err.Error(), "runtime_limits."+field) {
				t.Fatalf("error does not identify %s: %v", field, err)
			}
		})
	}
}

func TestRuntimeLimitsValidateThresholdMinima(t *testing.T) {
	for _, tc := range []struct {
		name  string
		field string
		value int
	}{
		{name: "repeat_one", field: "repeat_warning_threshold", value: 1},
		{name: "no_progress_one", field: "no_progress_limit", value: 1},
		{name: "no_progress_two", field: "no_progress_limit", value: 2},
		{name: "no_progress_three", field: "no_progress_limit", value: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "harness.json")
			body := fmt.Sprintf(`{"runtime_limits":{%q:%d}}`, tc.field, tc.value)
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := Load(path, func(string) string { return "" })
			if !domain.IsCode(err, domain.CodeInvalidArgument) {
				t.Fatalf("%s=%d accepted: %v", tc.field, tc.value, err)
			}
		})
	}
	for _, limits := range []RuntimeLimits{
		{RepeatWarningThreshold: MinRepeatWarningThreshold},
		{NoProgressLimit: MinNoProgressLimit},
	} {
		if err := limits.Validate(); err != nil {
			t.Fatalf("minimum thresholds rejected: %+v: %v", limits, err)
		}
	}
}
