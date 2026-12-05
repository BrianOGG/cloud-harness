package provider

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

func TestProfileProviderHonorsRetryAfter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		var times []time.Duration
		p := &ProfileProvider{
			Model: "primary",
			Provider: profileScript(func(context.Context, Request) (domain.ModelResponse, error) {
				times = append(times, time.Since(start))
				if len(times) == 1 {
					statusErr := NewHTTPStatusError(http.StatusTooManyRequests, "rate limited")
					statusErr.RetryAfter = 2 * time.Second
					return domain.ModelResponse{}, statusErr
				}
				return domain.ModelResponse{Complete: true}, nil
			}),
		}
		if _, err := p.Complete(t.Context(), Request{}); err != nil {
			t.Fatal(err)
		}
		if want := []time.Duration{0, 2 * time.Second}; !slices.Equal(times, want) {
			t.Fatalf("attempt times=%v; want %v", times, want)
		}
	})
}

func TestProfileProviderFallbackRemainsSingleAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var models []string
		var admitted []bool
		var fallbacks []FallbackEvent
		p := &ProfileProvider{
			Role: "executor", Model: "primary", FallbackModel: "backup",
			Provider: profileScript(func(_ context.Context, req Request) (domain.ModelResponse, error) {
				models = append(models, req.Model)
				return domain.ModelResponse{}, NewHTTPStatusError(http.StatusServiceUnavailable, " unavailable ")
			}),
			BeforeAttempt: func(_ context.Context, additional bool) error {
				admitted = append(admitted, additional)
				return nil
			},
			OnFallback: func(_ context.Context, ev FallbackEvent) error {
				fallbacks = append(fallbacks, ev)
				return nil
			},
		}
		_, err := p.Complete(t.Context(), Request{})
		if !domain.IsCode(err, domain.CodeProviderHTTP) {
			t.Fatalf("err=%v; want provider_http", err)
		}
		if want := []string{"primary", "primary", "primary", "primary", "backup"}; !slices.Equal(models, want) {
			t.Fatalf("models=%v; want %v", models, want)
		}
		if want := []bool{false, true, true, true, true}; !slices.Equal(admitted, want) {
			t.Fatalf("admitted=%v; want %v", admitted, want)
		}
		if want := []FallbackEvent{{Role: "executor", FromModel: "primary", ToModel: "backup", Reason: "upstream_5xx"}}; !slices.Equal(fallbacks, want) {
			t.Fatalf("fallbacks=%+v; want %+v", fallbacks, want)
		}
	})
}
