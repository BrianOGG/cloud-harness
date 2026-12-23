package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

func TestChatCompletionsFinishReason(t *testing.T) {
	for _, streaming := range []bool{true, false} {
		for _, tc := range []struct {
			reason   string
			complete bool
			msg      string
		}{
			{"length", false, "output token limit"},
			{"content_filter", false, "content filtering"},
			{"future_reason", false, "unsupported finish reason"},
			{"tool_calls", true, ""},
			{"stop", true, ""},
		} {
			t.Run(fmt.Sprintf("stream=%v/%s", streaming, tc.reason), func(t *testing.T) {
				s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path != "/chat/completions" {
						t.Errorf("unexpected URL %q", r.URL.Path)
					}
					if streaming {
						w.Header().Set("Content-Type", "text/event-stream")
						_, _ = fmt.Fprintf(w, "data: {\"id\":\"example\",\"choices\":[{\"delta\":{\"content\":\"visible text\"},\"finish_reason\":%q}]}\n\ndata: [DONE]\n\n", tc.reason)
						return
					}
					w.Header().Set("Content-Type", "application/json")
					_, _ = fmt.Fprintf(w, "{\"id\":\"example\",\"choices\":[{\"message\":{\"content\":\"visible text\"},\"finish_reason\":%q}]}", tc.reason)
				}))
				defer s.Close()
				var streamed strings.Builder
				p := &OpenAICompatible{BaseURL: s.URL, APIKey: "local-fixture", Model: "test-model", Client: s.Client()}
				ctx := context.Background()
				resp, err := p.Complete(ctx, Request{
					Messages: []Message{{Role: "user", Content: "reply with visible text"}},
					OnDelta:  func(text string) { _, _ = io.WriteString(&streamed, text) },
				})
				if err != nil {
					t.Fatal(err)
				}
				if resp.Complete != tc.complete || resp.Text() != "visible text" || streamed.String() != resp.Text() {
					t.Fatalf("response=%+v delta=%q", resp, streamed.String())
				}
				if !tc.complete {
					got, err := domain.Classify(resp)
					if got != domain.ActionProtocol || err == nil || !strings.Contains(err.Error(), tc.msg) {
						t.Fatalf("classify = %v, %v", got, err)
					}
				}
			})
		}
	}
}

func TestChatCompletionParsesMultilineEvent(t *testing.T) {
	body := ": comment\r\nevent: message\r\ndata: {\"choices\": [\r\ndata: {\"delta\":{\"content\":\"hello\"}, \"finish_reason\":\"stop\"}]}\r\n\r\ndata: [DONE]\r\n\r\n"
	got, err := parseSSE(strings.NewReader(body), nil)
	if err != nil || !got.Complete || got.Text() != "hello" {
		t.Fatalf("multiline SSE result = %+v, %v", got, err)
	}
}

func TestEventStreamBoundsFullFrame(t *testing.T) {
	body := "data: " + strings.Repeat("x", maxStreamEventBytes/2) +
		"\ndata: " + strings.Repeat("x", maxStreamEventBytes/2) + "\n\n"
	err := scanEventStream(strings.NewReader(body), func([]byte) (bool, error) {
		t.Fatal("delivered oversize frame")
		return false, nil
	})
	if !domain.IsCode(err, domain.CodeProviderHTTP) {
		t.Fatalf("expected provider error for combined size, got %v", err)
	}
}

func TestResponsesAndAnthropicParseMultilineTerminalEvent(t *testing.T) {
	for _, tc := range []struct {
		body string
		read func(io.Reader, func(string)) ([]byte, error)
	}{
		{"data: {\"type\":\"response.completed\",\rdata: \"response\":{\"id\":\"response\",\"status\":\"completed\"}}\r\r", parseOpenAIResponsesStream},
		{"data: {\"type\":\"message_start\",\rdata: \"message\":{\"id\":\"message\"}}\r\rdata: {\"type\":\"message_stop\"}\r\r", parseAnthropicStream},
	} {
		b, err := tc.read(strings.NewReader(tc.body), func(string) {})
		if err != nil || !json.Valid(b) {
			t.Fatalf("multiline terminal = %s, %v", b, err)
		}
	}
}
