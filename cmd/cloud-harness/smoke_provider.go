//go:build smoke

package main

import (
	"github.com/BrianOGG/cloud-harness/internal/provider"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
)

func init() {
	smokeProviderBuilder = func() (provider.Provider, error) { return &mockprovider.Mock{}, nil }
}
