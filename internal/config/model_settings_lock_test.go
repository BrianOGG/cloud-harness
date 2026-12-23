package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/security"
)

func TestSettingsWritersWaitForExistingFileLock(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLOUD_HARNESS_CONFIG", filepath.Join(dir, "harness.json"))
	rolesPath, err := modelRolePath()
	if err != nil {
		t.Fatal(err)
	}
	store := CustomProviderStore{Directory: dir}
	for _, spec := range []struct {
		path string
		save func() error
	}{
		{rolesPath, func() error {
			_, err := SaveModelRoleSettings(ModelRoleSettings{}, func(string) (ModelRoleModel, bool) {
				return ModelRoleModel{}, false
			})
			return err
		}},
		{store.path(), func() error {
			_, err := store.Save(CustomProvider{
				ID: "fixture", Name: "Fixture", Model: "example", BaseURL: "https://example.com/v1", APIKey: "local-only",
			})
			return err
		}},
	} {
		t.Run(filepath.Base(spec.path), func(t *testing.T) {
			unlock, err := security.LockSettingsFile(spec.path)
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- spec.save() }()
			select {
			case err := <-done:
				unlock()
				t.Fatalf("save returned before the existing writer unlocked: %v", err)
			case <-time.After(100 * time.Millisecond):
			}
			_, statErr := os.Stat(spec.path)
			unlock()
			if !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("settings written while locked: %v", statErr)
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("writer did not run after unlock")
			}
		})
	}
}
