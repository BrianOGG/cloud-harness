package provider

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

type retryRoundTrip func(*http.Request) (*http.Response, error)

func (f retryRoundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, time.December, 5, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name  string
		value string
		want  time.Duration
	}{
		{name: "seconds", value: "2", want: 2 * time.Second},
		{name: "http date", value: now.Add(3 * time.Second).Format(http.TimeFormat), want: 3 * time.Second},
		{name: "past date", value: now.Add(-time.Second).Format(http.TimeFormat)},
		{name: "invalid", value: "soon"},
		{name: "negative", value: "-1"},
		{name: "empty"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseRetryAfter(tc.value, now); got != tc.want {
				t.Fatalf("parseRetryAfter(%q) = %v; want %v", tc.value, got, tc.want)
			}
		})
	}
}

func TestRunWithRetryHonorsRetryAfter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		calls := 0
		err := runWithRetry(t.Context(), retryPolicy{maxRetries: 1, baseDelay: time.Millisecond}, func() error {
			calls++
			if calls == 1 {
				statusErr := NewHTTPStatusError(http.StatusTooManyRequests, "rate limited")
				statusErr.RetryAfter = 2 * time.Second
				return statusErr
			}
			return nil
		})
		if err != nil || calls != 2 {
			t.Fatalf("err=%v calls=%d", err, calls)
		}
		if elapsed := time.Since(start); elapsed != 2*time.Second {
			t.Fatalf("elapsed=%v; want 2s", elapsed)
		}
	})
}

func TestRetryPolicyUsesOneStatusAndTransportClassification(t *testing.T) {
	for _, tc := range []struct {
		name      string
		err       error
		wantCalls int
	}{
		{name: "429", err: NewHTTPStatusError(http.StatusTooManyRequests, "rate"), wantCalls: 2},
		{name: "500", err: NewHTTPStatusError(http.StatusInternalServerError, "upstream"), wantCalls: 2},
		{name: "501", err: NewHTTPStatusError(http.StatusNotImplemented, "upstream"), wantCalls: 2},
		{name: "599", err: NewHTTPStatusError(599, "upstream"), wantCalls: 2},
		{name: "400", err: NewHTTPStatusError(http.StatusBadRequest, "bad"), wantCalls: 1},
		{name: "transport reset", err: &transportError{err: syscall.ECONNRESET}, wantCalls: 2},
		{name: "ordinary", err: errors.New("protocol"), wantCalls: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				calls := 0
				_ = runWithRetry(t.Context(), retryPolicy{maxRetries: 1, baseDelay: time.Millisecond}, func() error {
					calls++
					if calls == 1 {
						return tc.err
					}
					return nil
				})
				if calls != tc.wantCalls {
					t.Fatalf("calls=%d; want %d", calls, tc.wantCalls)
				}
			})
		})
	}
}

func TestPostOnceCapturesRetryAfter(t *testing.T) {
	srv := httptestNewRetryServer(t)
	defer srv.Close()
	err := postOnce(t.Context(), postJSONConfig{URL: srv.URL, Client: srv.Client(), SingleAttempt: true}, func(*http.Response, io.Reader) error {
		t.Fatal("success consumer called for rejected status")
		return nil
	})
	var statusErr *HTTPStatusError
	if !errors.As(err, &statusErr) {
		t.Fatalf("err=%v; want HTTPStatusError", err)
	}
	if statusErr.StatusCode != http.StatusTooManyRequests || statusErr.RetryAfter != time.Second {
		t.Fatalf("status=%+v", statusErr)
	}
}

func TestOpenAICompatibleUsesSharedRetryAfterPolicy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		client := &http.Client{Transport: retryRoundTrip(func(*http.Request) (*http.Response, error) {
			if calls.Add(1) == 1 {
				return &http.Response{
					StatusCode: http.StatusTooManyRequests,
					Header:     http.Header{"Retry-After": []string{"1"}},
					Body:       io.NopCloser(strings.NewReader("rate limited")),
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body: io.NopCloser(strings.NewReader(
					`{"id":"chatcmpl_retry","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`,
				)),
			}, nil
		})}
		p := &OpenAICompatible{BaseURL: "https://provider.invalid/v1", APIKey: "key", Model: "model", Client: client, MaxRetries: 1}
		start := time.Now()
		resp, err := p.Complete(t.Context(), Request{Messages: []Message{{Role: "user", Content: "hello"}}})
		if err != nil || !resp.Complete {
			t.Fatalf("resp=%+v err=%v", resp, err)
		}
		if calls.Load() != 2 || time.Since(start) != time.Second {
			t.Fatalf("calls=%d elapsed=%v", calls.Load(), time.Since(start))
		}
	})
}

func httptestNewRetryServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "1")
		http.Error(w, "rate limited", http.StatusTooManyRequests)
	}))
}
