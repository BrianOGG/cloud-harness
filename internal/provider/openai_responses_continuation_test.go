package provider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

type responsesRequestFixture struct {
	Model              string            `json:"model"`
	PreviousResponseID string            `json:"previous_response_id"`
	Store              bool              `json:"store"`
	Stream             bool              `json:"stream"`
	Input              []json.RawMessage `json:"input"`
}

func TestOpenAIResponsesPreviousResponseIDTwoStepContract(t *testing.T) {
	bodies := make(chan responsesRequestFixture, 2)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body responsesRequestFixture
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		bodies <- body
		w.Header().Set("Content-Type", "application/json")
		if calls.Add(1) == 1 {
			_, _ = io.WriteString(w, `{"id":"resp_1","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"first"}]}]}`)
			return
		}
		_, _ = io.WriteString(w, `{"id":"resp_2","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"second"}]}]}`)
	}))
	defer srv.Close()
	p := &OpenAIResponses{BaseURL: srv.URL, APIKey: "k", Model: "gpt-test", Client: srv.Client()}
	first, err := p.Complete(context.Background(), Request{
		UsePreviousResponseID: true,
		Messages:              []Message{{Role: "user", Content: "first input"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if first.ProviderResponseID != "resp_1" {
		t.Fatalf("provider response id = %q", first.ProviderResponseID)
	}
	second, err := p.Complete(context.Background(), Request{
		UsePreviousResponseID: true,
		PreviousResponseID:    first.ProviderResponseID,
		Messages:              []Message{{Role: "user", Content: "second input"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if second.ProviderResponseID != "resp_2" {
		t.Fatalf("second provider response id = %q", second.ProviderResponseID)
	}
	firstBody, secondBody := <-bodies, <-bodies
	if !firstBody.Store || firstBody.PreviousResponseID != "" {
		t.Fatalf("first chaining request = %+v", firstBody)
	}
	if !secondBody.Store || secondBody.PreviousResponseID != "resp_1" {
		t.Fatalf("second chaining request = %+v", secondBody)
	}
	if len(secondBody.Input) != 1 || !strings.Contains(string(secondBody.Input[0]), "second input") || strings.Contains(string(secondBody.Input[0]), "first input") {
		t.Fatalf("chaining must append only the new input: %s", secondBody.Input)
	}
}

func TestOpenAIResponsesPreviousResponseIDDefaultOffPreservesOpaqueReplay(t *testing.T) {
	var body responsesRequestFixture
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"resp_legacy","status":"completed","output":[]}`)
	}))
	defer srv.Close()
	p := &OpenAIResponses{BaseURL: srv.URL, APIKey: "k", Model: "gpt-test", Client: srv.Client()}
	continuation := []domain.ResponseItem{{
		Kind: domain.ItemOpaque,
		Opaque: &domain.OpaqueItem{
			Provider: "openai-responses",
			Kind:     "reasoning",
			Payload:  []byte(`{"type":"reasoning","id":"rs_1","encrypted_content":"secret"}`),
		},
	}}
	_, err := p.Complete(context.Background(), Request{
		PreviousResponseID:    "resp_must_be_ignored",
		UsePreviousResponseID: false,
		Messages: []Message{
			{Role: "user", Content: "go"},
			{Role: "assistant", ContinuationProvider: "openai-responses", Continuation: continuation},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if body.Store || body.PreviousResponseID != "" {
		t.Fatalf("default-off request changed legacy wire shape: %+v", body)
	}
	if len(body.Input) != 2 || !strings.Contains(string(body.Input[1]), `"encrypted_content":"secret"`) {
		t.Fatalf("opaque continuation was altered: %s", body.Input)
	}
}

func TestOpenAIResponsesPreviousResponseIDRejectionRequiresExplicitFallback(t *testing.T) {
	var calls atomic.Int32
	bodies := make(chan responsesRequestFixture, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body responsesRequestFixture
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		bodies <- body
		if calls.Add(1) == 1 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"Previous response resp_missing not found"}}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"resp_manual","status":"completed","output":[]}`)
	}))
	defer srv.Close()
	p := &OpenAIResponses{BaseURL: srv.URL, APIKey: "k", Model: "gpt-test", Client: srv.Client(), RetryBaseDelay: time.Millisecond}
	_, err := p.Complete(context.Background(), Request{
		UsePreviousResponseID: true,
		PreviousResponseID:    "resp_missing",
		Messages:              []Message{{Role: "user", Content: "next"}},
	})
	if err == nil || !strings.Contains(err.Error(), "disable UsePreviousResponseID") {
		t.Fatalf("rejection must be explicit and diagnostic: %v", err)
	}
	var status *HTTPStatusError
	if !errors.As(err, &status) || status.StatusCode != http.StatusBadRequest {
		t.Fatalf("rejection status = %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("rejected previous_response_id was silently replayed: %d calls", calls.Load())
	}
	firstBody := <-bodies
	if firstBody.PreviousResponseID != "resp_missing" || !firstBody.Store {
		t.Fatalf("first request = %+v", firstBody)
	}

	// The caller explicitly disables server-side chaining and retries with the
	// complete manual history. The provider must then restore the legacy shape.
	_, err = p.Complete(context.Background(), Request{
		UsePreviousResponseID: false,
		PreviousResponseID:    "resp_missing",
		Messages: []Message{
			{Role: "user", Content: "first"},
			{Role: "assistant", Content: "previous answer"},
			{Role: "user", Content: "next"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	secondBody := <-bodies
	if secondBody.Store || secondBody.PreviousResponseID != "" || len(secondBody.Input) != 3 {
		t.Fatalf("explicit legacy fallback = %+v", secondBody)
	}
}

func TestOpenAIResponsesPreviousResponseIDStreamingRetryKeepsContract(t *testing.T) {
	var calls atomic.Int32
	var mu sync.Mutex
	var bodies []responsesRequestFixture
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body responsesRequestFixture
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		mu.Lock()
		bodies = append(bodies, body)
		mu.Unlock()
		if calls.Add(1) == 1 {
			http.Error(w, "retry", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"ok\"}\n\n")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_stream\",\"status\":\"completed\",\"output\":[{\"type\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"ok\"}]}]}}\n\n")
	}))
	defer srv.Close()
	p := &OpenAIResponses{BaseURL: srv.URL, APIKey: "k", Model: "gpt-test", Client: srv.Client(), MaxRetries: 1, RetryBaseDelay: time.Millisecond}
	var deltas []string
	resp, err := p.Complete(context.Background(), Request{
		UsePreviousResponseID: true,
		PreviousResponseID:    "resp_prior",
		Messages:              []Message{{Role: "user", Content: "go"}},
		OnDelta:               func(delta string) { deltas = append(deltas, delta) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 || resp.ProviderResponseID != "resp_stream" || strings.Join(deltas, "") != "ok" {
		t.Fatalf("calls=%d response=%+v deltas=%v", calls.Load(), resp, deltas)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 2 {
		t.Fatalf("bodies=%d", len(bodies))
	}
	for i, body := range bodies {
		if !body.Stream || !body.Store || body.PreviousResponseID != "resp_prior" {
			t.Fatalf("attempt %d changed the chaining contract: %+v", i, body)
		}
	}
}
