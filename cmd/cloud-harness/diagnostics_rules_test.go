package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/BrianOGG/cloud-harness/internal/testenv"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/config"
)

func TestDoctorAllowsUnconfiguredProvider(t *testing.T) {
	setDiagnosticEnv(t, filepath.Join(t.TempDir(), "config.json"), "")
	item := checkProvider(context.Background(), config.Config{})
	if item.Status != "warn" || !strings.Contains(item.Detail, "no provider configured") {
		t.Fatalf("provider check = %+v", item)
	}
}

func TestDoctorRecognizesEnabledCustomProvider(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.json")
	setDiagnosticEnv(t, configPath, "")
	if err := os.WriteFile(configPath, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	store := config.CustomProviderStore{Directory: filepath.Dir(configPath)}
	const key = "doctor-custom-provider-key"
	if _, err := store.Save(config.CustomProvider{
		ID: "stepfun", Name: "StepFun", BaseURL: "https://api.stepfun.com/v1",
		Model: "step-5", APIKey: key, Protocol: "openai",
	}); err != nil {
		t.Fatal(err)
	}

	workspace := t.TempDir()
	var out, stderr bytes.Buffer
	code := Main([]string{"doctor", "--workspace", workspace, "--db", filepath.Join(workspace, "missing.db"), "--json"}, &out, &stderr)
	if code != 0 {
		t.Fatalf("doctor exit=%d stdout=%s stderr=%s", code, out.String(), stderr.String())
	}
	var items []doctorItem
	if err := json.Unmarshal(out.Bytes(), &items); err != nil {
		t.Fatal(err)
	}
	item := findDoctor(items, "provider")
	if item == nil || item.Status != "ok" || !strings.Contains(item.Detail, "StepFun") || !strings.Contains(item.Detail, "step-5") {
		t.Fatalf("provider check = %+v", item)
	}
	if strings.Contains(item.Detail, "no provider configured") {
		t.Fatalf("custom provider reported as unconfigured: %+v", item)
	}
	if strings.Contains(out.String(), key) || strings.Contains(stderr.String(), key) {
		t.Fatal("doctor leaked custom provider API key")
	}
}

func TestDoctorIgnoresCustomProviderWithoutEnabledModels(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.json")
	setDiagnosticEnv(t, configPath, "")
	raw := `{"providers":[{"id":"stepfun","name":"StepFun","base_url":"https://api.stepfun.com/v1","model":"","models":[],"protocol":"openai","catalog":[{"id":"step-5"}]}]}`
	if err := os.WriteFile(filepath.Join(filepath.Dir(configPath), "compatible-providers.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	item := checkProvider(context.Background(), config.Config{})
	if item.Status != "warn" || !strings.Contains(item.Detail, "no provider configured") {
		t.Fatalf("provider check = %+v", item)
	}
}

func TestDoctorProjectRules(t *testing.T) {
	for _, populated := range []bool{false, true} {
		t.Run(fmt.Sprint(populated), func(t *testing.T) {
			setDiagnosticEnv(t, "", "")
			testenv.ConfigHome(t)
			workspace := t.TempDir()
			var expected []string
			if populated {
				global := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "cloud-harness")
				for _, file := range []struct{ path, body string }{
					{filepath.Join(global, "AGENTS.md"), "global rule"},
					{filepath.Join(workspace, "AGENTS.md"), "root rule"},
					{filepath.Join(workspace, "src/AGENTS.md"), "子目录规则"},
				} {
					if err := os.MkdirAll(filepath.Dir(file.path), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(file.path, []byte(file.body), 0o644); err != nil {
						t.Fatal(err)
					}
					expected = append(expected, fmt.Sprintf("%s (%d bytes)", file.path, len(file.body)))
				}
			}
			for _, asJSON := range []bool{false, true} {
				args := []string{"doctor", "--workspace", workspace, "--db", filepath.Join(workspace, "missing.db")}
				if asJSON {
					args = append(args, "--json")
				}
				var out, stderr bytes.Buffer
				if code := Main(args, &out, &stderr); code != 0 {
					t.Fatalf("doctor exit=%d stdout=%s stderr=%s", code, out.String(), stderr.String())
				}
				detail := out.String()
				if asJSON {
					var items []doctorItem
					if err := json.Unmarshal(out.Bytes(), &items); err != nil {
						t.Fatal(err)
					}
					item := findDoctor(items, "project_rules")
					if item == nil || item.Status != "ok" {
						t.Fatalf("missing rule diagnostics: %+v", item)
					}
					detail = item.Detail
				}
				if !populated && !strings.Contains(detail, "AGENTS.md: none") {
					t.Fatalf("missing explicit none: %s", detail)
				}
				previous := -1
				for _, want := range expected {
					at := strings.Index(detail, want)
					if at <= previous {
						t.Fatalf("missing or unordered %q: %s", want, detail)
					}
					previous = at
				}
				if strings.Contains(detail, "global rule") || strings.Contains(detail, "root rule") || strings.Contains(detail, "子目录规则") {
					t.Fatal("doctor printed rule bodies")
				}
			}
			if _, err := os.Stat(filepath.Join(workspace, "missing.db")); !os.IsNotExist(err) {
				t.Fatalf("doctor created database: %v", err)
			}
		})
	}
}

func TestDoctorProjectRulesTruncationAndReadFailure(t *testing.T) {
	setDiagnosticEnv(t, "", "")
	testenv.ConfigHome(t)
	workspace := t.TempDir()
	path := filepath.Join(workspace, "AGENTS.md")
	if err := os.WriteFile(path, []byte(strings.Repeat("x", 40*1024)), 0o644); err != nil {
		t.Fatal(err)
	}
	item := checkProjectRules(workspace)
	if item.Status != "warn" || !strings.Contains(item.Detail, "40960 bytes") || !strings.Contains(item.Detail, "truncated at 32 KiB") {
		t.Fatalf("truncation check: %+v", item)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("AGENTS.md", path); err != nil {
		t.Fatal(err)
	}
	item = checkProjectRules(workspace)
	if item.Status != "warn" || !strings.Contains(item.Detail, "skipped") || !strings.Contains(item.Detail, path) {
		t.Fatalf("read failure check: %+v", item)
	}
}
