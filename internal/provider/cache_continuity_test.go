package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

func TestOpenAIMultiStepPreservesEarlierReasoningContentForPromptCache(t *testing.T) {
	var body struct {
		Messages []struct {
			Role             string `json:"role"`
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
		} `json:"messages"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"chatcmpl-3","choices":[{"message":{"role":"assistant","content":"done"},"finish_reason":"stop"}],"usage":{"prompt_tokens":100,"completion_tokens":5}}`)
	}))
	defer srv.Close()

	step1Opaque := []domain.ResponseItem{{
		Kind:   domain.ItemOpaque,
		Opaque: &domain.OpaqueItem{Provider: "openai", Kind: "reasoning_content", Payload: []byte("step-1-thinking")},
	}}
	step2Opaque := []domain.ResponseItem{{
		Kind:   domain.ItemOpaque,
		Opaque: &domain.OpaqueItem{Provider: "openai", Kind: "reasoning_content", Payload: []byte("step-2-thinking")},
	}}

	p := &OpenAICompatible{BaseURL: srv.URL, APIKey: "k", Model: "step-5", Client: srv.Client()}
	_, err := p.Complete(context.Background(), Request{
		Messages: []Message{
			{Role: "system", Content: "sys"},
			{Role: "user", Content: "fix bug"},
			{Role: "assistant", Content: "reading", ContinuationProvider: "openai", Continuation: step1Opaque, ToolCalls: []domain.ToolCall{{ProviderCallID: "c1", Name: "read_file", Arguments: json.RawMessage(`{"path":"a.go"}`)}}},
			{Role: "tool", ToolCallID: "c1", Content: `{"ok":true}`},
			{Role: "assistant", Content: "editing", ContinuationProvider: "openai", Continuation: step2Opaque, ToolCalls: []domain.ToolCall{{ProviderCallID: "c2", Name: "edit_file", Arguments: json.RawMessage(`{"path":"a.go"}`)}}},
			{Role: "tool", ToolCallID: "c2", Content: `{"ok":true}`},
		},
		ContinuationProvider: "openai",
		Continuation:         step2Opaque,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(body.Messages) != 6 {
		t.Fatalf("messages=%d, want 6", len(body.Messages))
	}
	if body.Messages[2].ReasoningContent != "step-1-thinking" {
		t.Fatalf("earlier assistant reasoning_content was stripped: got %q, want %q", body.Messages[2].ReasoningContent, "step-1-thinking")
	}
	if body.Messages[4].ReasoningContent != "step-2-thinking" {
		t.Fatalf("latest assistant reasoning_content mismatch: got %q, want %q", body.Messages[4].ReasoningContent, "step-2-thinking")
	}
}

func TestAnthropicMultiStepThinkingAndCacheControlBreakpoints(t *testing.T) {
	var body struct {
		Tools []struct {
			Name         string            `json:"name"`
			CacheControl map[string]string `json:"cache_control"`
		} `json:"tools"`
		Messages []struct {
			Role    string           `json:"role"`
			Content []map[string]any `json:"content"`
		} `json:"messages"`
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"msg_3","content":[{"type":"text","text":"done"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":5}}`)
	}))
	defer srv.Close()

	cont1 := []domain.ResponseItem{
		{Kind: domain.ItemOpaque, Opaque: &domain.OpaqueItem{Provider: "anthropic", Kind: "thinking", Payload: []byte(`{"type":"thinking","thinking":"first","signature":"sig1"}`)}},
		{Kind: domain.ItemToolCall, ToolCall: &domain.ToolCall{ProviderCallID: "t1", Name: "read_file", Arguments: json.RawMessage(`{"path":"a.go"}`)}},
	}
	cont2 := []domain.ResponseItem{
		{Kind: domain.ItemOpaque, Opaque: &domain.OpaqueItem{Provider: "anthropic", Kind: "thinking", Payload: []byte(`{"type":"thinking","thinking":"second","signature":"sig2"}`)}},
		{Kind: domain.ItemToolCall, ToolCall: &domain.ToolCall{ProviderCallID: "t2", Name: "edit_file", Arguments: json.RawMessage(`{"path":"a.go"}`)}},
	}

	p := &Anthropic{BaseURL: srv.URL, APIKey: "k", Model: "claude-sonnet-4-5", Client: srv.Client()}
	_, err := p.Complete(context.Background(), Request{
		Messages: []Message{
			{Role: "system", Content: "sys"},
			{Role: "user", Content: "fix bug"},
			{Role: "assistant", ContinuationProvider: "anthropic", Continuation: cont1, ToolCalls: []domain.ToolCall{{ProviderCallID: "t1", Name: "read_file", Arguments: json.RawMessage(`{"path":"a.go"}`)}}},
			{Role: "tool", ToolCallID: "t1", Content: `{"ok":true}`},
			{Role: "assistant", ContinuationProvider: "anthropic", Continuation: cont2, ToolCalls: []domain.ToolCall{{ProviderCallID: "t2", Name: "edit_file", Arguments: json.RawMessage(`{"path":"a.go"}`)}}},
			{Role: "tool", ToolCallID: "t2", Content: `{"ok":true}`},
		},
		Tools: []ToolDefinition{
			{Name: "read_file", Description: "read"},
			{Name: "edit_file", Description: "edit"},
		},
		ContinuationProvider: "anthropic",
		Continuation:         cont2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(body.Tools) != 2 || body.Tools[0].CacheControl != nil || body.Tools[1].CacheControl["type"] != "ephemeral" {
		t.Fatalf("expected cache_control ephemeral on last tool only, got %+v", body.Tools)
	}
	if len(body.Messages) != 5 {
		t.Fatalf("messages=%d, want 5", len(body.Messages))
	}
	if body.Messages[1].Content[0]["type"] != "thinking" || body.Messages[1].Content[0]["signature"] != "sig1" {
		t.Fatalf("earlier assistant thinking block lost: %+v", body.Messages[1].Content)
	}
	if body.Messages[3].Content[0]["type"] != "thinking" || body.Messages[3].Content[0]["signature"] != "sig2" {
		t.Fatalf("second assistant thinking block lost: %+v", body.Messages[3].Content)
	}
	lastUser := body.Messages[4].Content
	cc, _ := lastUser[len(lastUser)-1]["cache_control"].(map[string]any)
	if cc["type"] != "ephemeral" {
		t.Fatalf("expected cache_control ephemeral on last user/tool_result block, got %+v", lastUser)
	}
}
