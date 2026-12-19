package provider

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

const (
	profileMaxRetries = 3
	profileMaxDelay   = 8 * time.Second
)

// HTTPStatusError identifies a rejected HTTP response before any model output.
// Read errors and error frames within a response stream use ordinary errors.
type HTTPStatusError struct {
	StatusCode int
	// RetryAfter is the server-requested delay parsed from Retry-After. Zero
	// means the header was absent, invalid, or already elapsed.
	RetryAfter time.Duration
	cause      *domain.Error
}

func NewHTTPStatusError(statusCode int, message string) *HTTPStatusError {
	return &HTTPStatusError{StatusCode: statusCode, cause: domain.E(domain.CodeProviderHTTP, message)}
}

func (e *HTTPStatusError) Error() string { return e.cause.Error() }
func (e *HTTPStatusError) Unwrap() error { return e.cause }

const FallbackEventType = "provider.fallback"

// FallbackEvent includes only the route and the category of upstream failure.
type FallbackEvent struct {
	Role      string `json:"role"`
	FromModel string `json:"from_model"`
	ToModel   string `json:"to_model"`
	Reason    string `json:"reason"`
}

// ProfileProvider owns retries and the active model for calls made by one
// sequential role in a run. The caller restores a previous switch when it
// creates a new instance (for example, upon resuming a waiting run).
type ProfileProvider struct {
	Provider
	Role          string
	Model         string
	FallbackModel string
	// SystemForModel renders the executor's opening message for the active route.
	SystemForModel func(model string) string
	// BeforeAttempt can deny a call before any request is sent. additional is
	// true for each retry and the first fallback attempt within a completion.
	BeforeAttempt func(ctx context.Context, additional bool) error
	OnFallback    func(context.Context, FallbackEvent) error
}

func (p *ProfileProvider) routedRequest(req Request) Request {
	req.Model = p.Model
	if p.SystemForModel == nil || len(req.Messages) == 0 || req.Messages[0].Role != "system" {
		return req
	}
	system := p.SystemForModel(p.Model)
	if req.Messages[0].Content != system {
		// The caller retains its messages for later attempts and checkpoints.
		req.Messages = slices.Clone(req.Messages)
		req.Messages[0].Content = system
		if len(req.Prefix) > 0 {
			req.Prefix = slices.Clone(req.Prefix)
			req.Prefix[0].Content = system
		}
	}
	return req
}

func (p *ProfileProvider) Complete(ctx context.Context, req Request) (domain.ModelResponse, error) {
	req = p.routedRequest(req)
	req.singleAttempt = true
	var lastErr error
	for retry := 0; ; retry++ {
		if retry > 0 {
			delay := profileRetryDelay(retry - 1)
			if retryAfter := retryAfterDelay(lastErr); retryAfter > delay {
				delay = retryAfter
			}
			if err := waitForRetry(ctx, delay); err != nil {
				return domain.ModelResponse{}, err
			}
		}
		if err := p.beforeAttempt(ctx, retry > 0); err != nil {
			return domain.ModelResponse{}, err
		}
		resp, err := p.Provider.Complete(ctx, req)
		lastErr = err
		reason := retryReason(err)
		if reason == "" || len(resp.Items) > 0 || ctx.Err() != nil {
			return resp, completionError(err)
		}
		if retry < profileMaxRetries {
			continue
		}
		if p.FallbackModel == "" || p.FallbackModel == p.Model {
			return resp, completionError(err)
		}
		// The primary model has exhausted its outer retry budget. The backup is
		// intentionally a single attempt: req.singleAttempt remains set, so an
		// inner provider loop cannot multiply retries or bypass BeforeAttempt.
		// Remember the switch even if the budget denies the backup call. A
		// resumed run can then start on the backup.
		if p.OnFallback != nil {
			ev := FallbackEvent{Role: p.Role, FromModel: p.Model, ToModel: p.FallbackModel, Reason: reason}
			if err := p.OnFallback(ctx, ev); err != nil {
				return domain.ModelResponse{}, err
			}
		}
		p.Model, p.FallbackModel = p.FallbackModel, ""
		if err := p.beforeAttempt(ctx, true); err != nil {
			return domain.ModelResponse{}, err
		}
		resp, err = p.Provider.Complete(ctx, p.routedRequest(req))
		return resp, completionError(err)
	}
}

func (p *ProfileProvider) beforeAttempt(ctx context.Context, additional bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.BeforeAttempt != nil {
		return p.BeforeAttempt(ctx, additional)
	}
	return nil
}

func retryReason(err error) string {
	var status *HTTPStatusError
	if errors.As(err, &status) {
		switch {
		case status.StatusCode == http.StatusTooManyRequests:
			return "rate_limited"
		case isRetryableHTTPStatus(status.StatusCode):
			return "upstream_5xx"
		}
	}
	return ""
}

func completionError(err error) error {
	var status *HTTPStatusError
	if errors.As(err, &status) {
		return status.cause
	}
	return err
}

func profileRetryDelay(retry int) time.Duration {
	delay := time.Second
	for i := 0; i < retry && delay < profileMaxDelay; i++ {
		delay *= 2
	}
	return delay
}

func waitForRetry(ctx context.Context, delay time.Duration) error {
	return sleepContext(ctx, delay)
}
