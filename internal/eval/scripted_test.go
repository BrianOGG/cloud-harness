package eval

import (
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/provider"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
)

func init() {
	scriptedProviderFactory = scriptedProvider
	scriptedResponseFactory = func(responses []domain.ModelResponse) provider.Provider {
		return &mockprovider.Mock{Responses: responses}
	}
}
