package agent

import (
	"context"
	"errors"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/config"
	"github.com/BrianOGG/cloud-harness/internal/provider"
)

func TestProfiledModelUsesSavedCustomProvider(t *testing.T) {
	m, _, _ := testManager(t, &mockprovider.Mock{})
	custom := &mockprovider.Mock{}
	m.ProviderResolver = func(id string) (provider.Provider, error) {
		if id != "saved" {
			t.Fatalf("provider id = %q", id)
		}
		return custom, nil
	}
	routing := config.ModelRouting{
		ModelProfiles: map[string]config.ModelProfile{
			"web-fast": {Model: "fast-model", FallbackModel: "backup-model", ProviderID: "saved"},
		},
		ModelRoles: config.ModelRoles{Fast: "web-fast"},
	}
	m.ModelRouting = &routing
	ctx := context.WithValue(t.Context(), modelRoutingKey{}, routing)
	profiled, err := m.profiledModel(ctx, "run_fixture", 0, config.RoleFast)
	if err != nil {
		t.Fatal(err)
	}
	if profiled == nil || profiled.Provider != custom || profiled.Model != "fast-model" || profiled.FallbackModel != "backup-model" {
		t.Fatalf("profiled = %+v", profiled)
	}
}

func TestProfiledModelRejectsMissingCustomProviderResolver(t *testing.T) {
	m, _, _ := testManager(t, &mockprovider.Mock{})
	routing := config.ModelRouting{
		ModelProfiles: map[string]config.ModelProfile{"web-fast": {Model: "fast-model", ProviderID: "missing"}},
		ModelRoles:    config.ModelRoles{Fast: "web-fast"},
	}
	ctx := context.WithValue(t.Context(), modelRoutingKey{}, routing)
	_, err := m.profiledModel(ctx, "run_fixture", 0, config.RoleFast)
	if err == nil {
		t.Fatal("missing resolver was accepted")
	}
	m.ProviderResolver = func(string) (provider.Provider, error) { return nil, errors.New("fixture missing") }
	if _, err := m.profiledModel(ctx, "run_fixture", 0, config.RoleFast); err == nil {
		t.Fatal("provider resolution failure was ignored")
	}
}
