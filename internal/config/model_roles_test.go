package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

func TestModelRoleSettingsRoundTripAndApply(t *testing.T) {
	t.Setenv("CLOUD_HARNESS_CONFIG", filepath.Join(t.TempDir(), "harness.json"))
	got, err := LoadModelRoleSettings()
	if err != nil || got.Version != 0 || got.Fast.ModelID != "" {
		t.Fatalf("missing settings = %+v, %v", got, err)
	}
	models := map[string]ModelRoleModel{
		"default":         {Model: "main", FallbackModel: "main-backup"},
		"profile:brief":   {Model: "brief"},
		"profile:plan":    {Model: "plan"},
		"custom:p/fast":   {Model: "fast", ProviderID: "p"},
		"custom:p/backup": {Model: "backup", ProviderID: "p"},
	}
	resolve := func(id string) (ModelRoleModel, bool) { model, ok := models[id]; return model, ok }
	input := ModelRoleSettings{
		Planner: ModelRoleBinding{ModelID: "profile:plan"},
		Fast:    ModelRoleBinding{ModelID: "custom:p/fast", FallbackModelID: "custom:p/backup"},
	}
	saved, err := SaveModelRoleSettings(input, resolve)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Version != 1 || saved.Executor.ModelID != "" || saved.Fast.ProviderID != "p" || saved.Fast.FallbackModel != "backup" {
		t.Fatalf("saved = %+v", saved)
	}
	path, err := modelRolePath()
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, %v", info, err)
	}
	loaded, err := LoadModelRoleSettings()
	if err != nil || loaded.Version != 1 || loaded.Fast.ModelID != "custom:p/fast" {
		t.Fatalf("loaded = %+v, %v", loaded, err)
	}
	base := ModelRouting{
		ModelProfiles: map[string]ModelProfile{"legacy": {Model: "legacy-model"}},
		ModelRoles:    ModelRoles{Executor: "legacy"},
	}
	routing, err := loaded.Apply(base)
	if err != nil {
		t.Fatal(err)
	}
	if _, profile, ok := routing.Profile(RoleFast); !ok || profile.Model != "fast" || profile.ProviderID != "p" || profile.FallbackModel != "backup" {
		t.Fatalf("fast profile = %+v, %t", profile, ok)
	}
	if _, profile, ok := routing.Profile(RolePlanner); !ok || profile.Model != "plan" {
		t.Fatalf("planner profile = %+v, %t", profile, ok)
	}
	if routing.ModelRoles.Executor != "legacy" {
		t.Fatalf("unbound executor was replaced: %+v", routing.ModelRoles)
	}
	if _, ok := routing.ModelProfiles["legacy"]; !ok {
		t.Fatal("legacy profile was removed")
	}
}

func TestModelRoleSettingsVersionAndValidation(t *testing.T) {
	t.Setenv("CLOUD_HARNESS_CONFIG", filepath.Join(t.TempDir(), "harness.json"))
	resolve := func(id string) (ModelRoleModel, bool) {
		switch id {
		case "custom:p/one":
			return ModelRoleModel{Model: "one", ProviderID: "p"}, true
		case "custom:p/two":
			return ModelRoleModel{Model: "two", ProviderID: "p"}, true
		case "custom:q/three":
			return ModelRoleModel{Model: "three", ProviderID: "q"}, true
		}
		return ModelRoleModel{}, false
	}
	first, err := SaveModelRoleSettings(ModelRoleSettings{Fast: ModelRoleBinding{ModelID: "custom:p/one"}}, resolve)
	if err != nil {
		t.Fatal(err)
	}
	stale := first
	stale.Version--
	if _, err := SaveModelRoleSettings(stale, resolve); !domain.IsCode(err, domain.CodeConflict) {
		t.Fatalf("stale save error = %v", err)
	}
	for _, tc := range []struct {
		name string
		in   ModelRoleSettings
		want string
	}{
		{"unknown", ModelRoleSettings{Fast: ModelRoleBinding{ModelID: "missing"}}, "unknown model"},
		{"fallback without primary", ModelRoleSettings{Fast: ModelRoleBinding{FallbackModelID: "custom:p/two"}}, "fallback requires"},
		{"same fallback", ModelRoleSettings{Fast: ModelRoleBinding{ModelID: "custom:p/one", FallbackModelID: "custom:p/one"}}, "must differ"},
		{"provider mismatch", ModelRoleSettings{Fast: ModelRoleBinding{ModelID: "custom:p/one", FallbackModelID: "custom:q/three"}}, "same provider"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current, err := LoadModelRoleSettings()
			if err != nil {
				t.Fatal(err)
			}
			tc.in.Version = current.Version
			_, err = SaveModelRoleSettings(tc.in, resolve)
			if !domain.IsCode(err, domain.CodeInvalidArgument) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestWebModelRolesKeepManualProfilesAndRestoreFallbackOnClear(t *testing.T) {
	base := ModelRouting{
		ModelProfiles: map[string]ModelProfile{
			"web-fast":  {Model: "manual-collision"},
			"web-cheap": {Model: "manual-model"},
		},
		ModelRoles: ModelRoles{Fast: "web-cheap"},
	}
	empty := ModelRoleSettings{}
	noOverride, err := empty.Apply(base)
	if err != nil {
		t.Fatal(err)
	}
	if _, p, ok := noOverride.Profile(RoleFast); !ok || p.Model != "manual-model" {
		t.Fatalf("manual fast profile disappeared: %+v", noOverride)
	}
	override := ModelRoleSettings{Fast: ModelRoleBinding{ModelID: "selected", Model: "web-selected"}}
	applied, err := override.Apply(noOverride)
	if err != nil {
		t.Fatal(err)
	}
	name, p, ok := applied.Profile(RoleFast)
	if !ok || name == "web-fast" || p.Model != "web-selected" || applied.ModelProfiles["web-fast"].Model != "manual-collision" {
		t.Fatalf("overlay collision: name=%q profile=%+v routing=%+v", name, p, applied)
	}
	restored, err := empty.Apply(applied)
	if err != nil {
		t.Fatal(err)
	}
	if _, p, ok := restored.Profile(RoleFast); !ok || p.Model != "manual-model" || len(restored.ModelProfiles) != 2 {
		t.Fatalf("clear did not restore base: %+v", restored)
	}
}
