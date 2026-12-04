package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMessageWireContentFormatsNonSystemTimeTag(t *testing.T) {
	sys := Message{Role: "system", Content: "rules", TimeTag: "[2026-12-03 10:00 UTC]"}
	if got := sys.WireContent(); got != "rules" {
		t.Fatalf("system WireContent = %q, want rules", got)
	}
	usr := Message{Role: "user", Content: "hello", TimeTag: "[2026-12-03 10:00 UTC]"}
	if got := usr.WireContent(); got != "[2026-12-03 10:00 UTC]\nhello" {
		t.Fatalf("user WireContent = %q", got)
	}
	imgOnly := Message{Role: "user", TimeTag: "[2026-12-03 10:00 UTC]"}
	if got := imgOnly.WireContent(); got != "[2026-12-03 10:00 UTC]" {
		t.Fatalf("image-only WireContent = %q", got)
	}
}

func TestProvidersSerializeTimeTagOnWireWithoutTouchingSystemPrefix(t *testing.T) {
	msgs := []Message{
		{Role: "system", Content: "stay static", TimeTag: "[should-be-ignored]"},
		{Role: "user", Content: "check disk", TimeTag: "[2026-12-03 10:00 UTC]"},
	}

	// 1. OpenAI Responses API wire builder
	respReq, err := buildOpenAIResponsesRequest("gpt-5", Request{Messages: msgs}, newWireToolNames(nil), false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(respReq.Instructions, "should-be-ignored") {
		t.Fatalf("system instructions leaked time tag: %q", respReq.Instructions)
	}
	respRaw, _ := json.Marshal(respReq.Input)
	if !strings.Contains(string(respRaw), "[2026-12-03 10:00 UTC]\\ncheck disk") {
		t.Fatalf("responses input missing time tag: %s", string(respRaw))
	}

	// 2. Anthropic Messages API wire builder
	anthReq, err := buildAnthropicRequest("claude-sonnet-4-5", 1024, Request{Messages: msgs}, newWireToolNames(nil))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(anthReq.System, "should-be-ignored") {
		t.Fatalf("anthropic system leaked time tag: %q", anthReq.System)
	}
	anthRaw, _ := json.Marshal(anthReq.Messages)
	if !strings.Contains(string(anthRaw), "[2026-12-03 10:00 UTC]\\ncheck disk") {
		t.Fatalf("anthropic messages missing time tag: %s", string(anthRaw))
	}

	// 3. OpenAI Chat Completions wire request
	var captured []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"id\":\"chatcmpl_1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
	}))
	defer srv.Close()

	p := &OpenAICompatible{BaseURL: srv.URL, APIKey: "test-key", Model: "gpt-5", Client: srv.Client()}
	if _, err := p.Complete(context.Background(), Request{Messages: msgs}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(captured), "should-be-ignored") {
		t.Fatalf("openai chat system leaked time tag: %s", string(captured))
	}
	if !strings.Contains(string(captured), "[2026-12-03 10:00 UTC]\\ncheck disk") {
		t.Fatalf("openai chat user message missing time tag: %s", string(captured))
	}
}
