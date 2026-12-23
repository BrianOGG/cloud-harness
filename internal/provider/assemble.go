package provider

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

type partialCall struct {
	index int
	id    string
	name  string
	args  strings.Builder
}

type assembler struct {
	id             string
	reasoning      strings.Builder
	calls          map[int]*partialCall
	order          []int
	finish         string
	sawDone        bool
	usage          domain.Usage
	onDelta        func(string)
	stream         *thinkingStream
	batch          bool
	batchPublished bool
	batchText      string
	batchReasoning string
}

func newAssembler() *assembler {
	return newAssemblerWithImplicitReasoning(true)
}

func newAssemblerWithImplicitReasoning(implicit bool) *assembler {
	a := &assembler{calls: map[int]*partialCall{}}
	a.initStream(implicit)
	return a
}

func (a *assembler) initStream(implicit bool) {
	a.stream = newThinkingStream(implicit, func(d string) {
		if a.onDelta != nil {
			a.onDelta(d)
		}
	})
}

func (a *assembler) ensureStream() {
	if a.stream == nil {
		a.initStream(true)
	}
	if a.calls == nil {
		a.calls = map[int]*partialCall{}
	}
}

func (a *assembler) consumeData(line []byte) error {
	a.ensureStream()
	line = bytes.TrimSpace(line)
	if len(line) == 0 || bytes.Equal(line, []byte("[DONE]")) {
		if bytes.Equal(line, []byte("[DONE]")) {
			a.sawDone = true
		}
		return nil
	}
	var chunk struct {
		ID      string `json:"id"`
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Delta        struct {
				Content          string `json:"content"`
				ReasoningContent string `json:"reasoning_content"`
				ToolCalls        []struct {
					Index    int    `json:"index"`
					ID       string `json:"id"`
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"delta"`
		} `json:"choices"`
		Usage *chatUsage `json:"usage"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(line, &chunk); err != nil {
		return domain.E(domain.CodeProviderHTTP, "stream chunk was not JSON")
	}
	if chunk.Error != nil && chunk.Error.Message != "" {
		return domain.E(domain.CodeProviderHTTP, chunk.Error.Message)
	}
	if chunk.ID != "" {
		a.id = chunk.ID
	}
	if chunk.Usage != nil {
		a.usage = chunk.Usage.domain()
	}
	for _, ch := range chunk.Choices {
		if ch.FinishReason != "" {
			a.finish = ch.FinishReason
		}
		if ch.Delta.Content != "" {
			a.stream.write(ch.Delta.Content)
		}
		if ch.Delta.ReasoningContent != "" {
			a.reasoning.WriteString(ch.Delta.ReasoningContent)
			a.stream.structuredReasoning()
		}
		for _, tc := range ch.Delta.ToolCalls {
			call := a.calls[tc.Index]
			if call == nil {
				call = &partialCall{index: tc.Index}
				a.calls[tc.Index] = call
				a.order = append(a.order, tc.Index)
			}
			if tc.ID != "" {
				call.id = tc.ID
			}
			if tc.Function.Name != "" {
				call.name = tc.Function.Name
			}
			call.args.WriteString(tc.Function.Arguments)
		}
	}
	return nil
}

func (a *assembler) response() domain.ModelResponse {
	a.ensureStream()
	text, inlineReasoning := a.batchText, a.batchReasoning
	if !a.batch {
		text, inlineReasoning, _ = a.stream.finish()
	} else if !a.batchPublished {
		a.batchPublished = true
		if text != "" && a.onDelta != nil {
			a.onDelta(text)
		}
	}
	items := make([]domain.ResponseItem, 0, 2+len(a.order))
	add := func(it domain.ResponseItem) {
		it.Ordinal = len(items)
		items = append(items, it)
	}
	if a.reasoning.Len() > 0 {
		add(domain.ResponseItem{
			Kind: domain.ItemOpaque,
			Opaque: &domain.OpaqueItem{
				Provider: "openai",
				Kind:     "reasoning_content",
				Payload:  []byte(a.reasoning.String()),
			},
		})
	}
	if inlineReasoning != "" {
		add(domain.ResponseItem{Kind: domain.ItemOpaque, Opaque: &domain.OpaqueItem{
			Provider: "openai", Kind: "reasoning_content", Payload: []byte(inlineReasoning),
		}})
	}
	if text != "" {
		add(domain.ResponseItem{Kind: domain.ItemText, Text: text})
	}
	for _, idx := range a.order {
		call := a.calls[idx]
		args := strings.TrimSpace(call.args.String())
		if args == "" {
			args = "{}"
		}
		add(domain.ResponseItem{
			Kind: domain.ItemToolCall,
			ToolCall: &domain.ToolCall{
				ProviderCallID: call.id,
				Name:           call.name,
				Arguments:      json.RawMessage(args),
			},
		})
	}
	if hasUsage(a.usage) {
		u := a.usage
		add(domain.ResponseItem{Kind: domain.ItemUsage, Usage: &u})
	}
	complete, reason := chatCompletionStatus(a.finish)
	return domain.ModelResponse{
		Provider:           "openai",
		ProviderResponseID: a.id,
		Complete:           complete,
		IncompleteReason:   reason,
		Items:              items,
	}
}

// A terminal event says the provider is finished transmitting, not necessarily
// that the completion can be dispatched. Only successful finish reasons count.
func chatCompletionStatus(finish string) (bool, string) {
	switch finish {
	case "stop", "tool_calls":
		return true, ""
	case "length":
		return false, "model stopped at the output token limit; the response is incomplete"
	case "content_filter":
		return false, "provider content filtering interrupted the response"
	case "":
		return false, "chat completion arrived without a terminal finish reason"
	default:
		return false, "chat completion ended with an unsupported finish reason"
	}
}

func parseSSE(r io.Reader, scrubber func(string) string, onDelta ...func(string)) (domain.ModelResponse, error) {
	return parseSSEWithImplicitReasoning(r, scrubber, true, onDelta...)
}

func parseSSEWithImplicitReasoning(r io.Reader, scrubber func(string) string, implicit bool, onDelta ...func(string)) (domain.ModelResponse, error) {
	a := newAssemblerWithImplicitReasoning(implicit)
	if len(onDelta) > 0 {
		a.onDelta = onDelta[0]
	}
	err := scanEventStream(r, func(data []byte) (bool, error) {
		err := a.consumeData(data)
		return a.sawDone, err
	})
	if err != nil {
		if scrubber != nil {
			return domain.ModelResponse{}, domain.E(domain.CodeProviderHTTP, scrubber(err.Error()))
		}
		return domain.ModelResponse{}, err
	}
	return a.response(), nil
}

func parseChatJSON(body []byte, onDelta ...func(string)) (domain.ModelResponse, error) {
	var parsed struct {
		ID      string     `json:"id"`
		Usage   *chatUsage `json:"usage"`
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content          string         `json:"content"`
				ReasoningContent string         `json:"reasoning_content"`
				ToolCalls        []chatToolCall `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return domain.ModelResponse{}, domain.E(domain.CodeProviderHTTP, "response was not a chat completion")
	}
	if len(parsed.Choices) == 0 {
		return domain.ModelResponse{}, domain.E(domain.CodeProtocol, "chat completion had no choices")
	}
	msg := parsed.Choices[0].Message
	a := newAssembler()
	if len(onDelta) > 0 {
		a.onDelta = onDelta[0]
	}
	a.id = parsed.ID
	a.finish = parsed.Choices[0].FinishReason
	if a.finish == "" {
		a.finish = "stop"
	}
	if parsed.Usage != nil {
		a.usage = parsed.Usage.domain()
	}
	if msg.ReasoningContent != "" {
		a.reasoning.WriteString(msg.ReasoningContent)
	}
	if msg.Content != "" {
		a.batch = true
		a.batchText, a.batchReasoning, _ = splitThinkingContent(msg.Content)
	}
	for i, tc := range msg.ToolCalls {
		idx := i
		if tc.Index != nil {
			idx = *tc.Index
		}
		call := &partialCall{index: idx, id: tc.ID, name: tc.Function.Name}
		call.args.WriteString(tc.Function.Arguments)
		a.calls[idx] = call
		a.order = append(a.order, idx)
	}
	return a.response(), nil
}

type chatToolCall struct {
	Index    *int   `json:"index,omitempty"`
	ID       string `json:"id,omitempty"`
	Type     string `json:"type,omitempty"`
	Function struct {
		Name      string `json:"name,omitempty"`
		Arguments string `json:"arguments,omitempty"`
	} `json:"function"`
}
