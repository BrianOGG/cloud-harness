package main

import (
	"context"
	"errors"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/config"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/provider"
)

type summarizerFixtureProvider string

func (p summarizerFixtureProvider) Name() string { return string(p) }
func (summarizerFixtureProvider) Complete(context.Context, provider.Request) (domain.ModelResponse, error) {
	return domain.ModelResponse{}, nil
}

func TestConfiguredSummarizerRoutingAndMockFallback(t *testing.T) {
	primary := summarizerFixtureProvider("primary")
	custom := summarizerFixtureProvider("custom")
	routing := config.ModelRouting{
		ModelProfiles: map[string]config.ModelProfile{
			"fast": {Model: "fast-model", ProviderID: "saved"},
		},
		ModelRoles: config.ModelRoles{Fast: "fast"},
	}
	got, err := configuredSummarizer(primary, func(id string) (provider.Provider, error) {
		if id != "saved" {
			t.Fatalf("resolver id = %q", id)
		}
		return custom, nil
	}, routing)
	if err != nil || got != custom {
		t.Fatalf("custom fast summarizer = %v, error = %v", got, err)
	}

	got, err = configuredSummarizer(primary, nil, config.ModelRouting{})
	if err != nil || got != primary {
		t.Fatalf("fallback summarizer = %v, error = %v", got, err)
	}
	got, err = configuredSummarizer(&provider.Mock{}, nil, routing)
	if err != nil || got != nil {
		t.Fatalf("mock summarizer = %v, error = %v", got, err)
	}
}

func TestConfiguredSummarizerSurfacesResolverFailure(t *testing.T) {
	failure := errors.New("missing saved provider")
	_, err := configuredSummarizer(summarizerFixtureProvider("primary"), func(string) (provider.Provider, error) {
		return nil, failure
	}, config.ModelRouting{
		ModelProfiles: map[string]config.ModelProfile{"fast": {Model: "fast-model", ProviderID: "missing"}},
		ModelRoles:    config.ModelRoles{Fast: "fast"},
	})
	if !errors.Is(err, failure) {
		t.Fatalf("resolver error = %v", err)
	}
}
