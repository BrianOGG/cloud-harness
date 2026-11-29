package provider

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

func TestChatContentReasoningIsPrivate(t *testing.T) {
	cases := []struct {
		name, content, structured, want string
	}{
		{"agnes orphan close", "可以回答问题和草稿\n</think>\n\n可以回答问题、最终答复", "", "可以回答问题、最终答复"},
		{"paired", "<think>private draft</think>\n\nFinal answer", "", "Final answer"},
		{"structured", "Final answer", "private structured draft", "Final answer"},
		{"both", "<think>private inline draft</think>Final answer", "private structured draft", "Final answer"},
		{"unclosed", "<think>private unfinished draft", "", ""},
		{"nested", "<THINK>private <think>nested</think> draft</THINK>Final answer", "", "Final answer"},
		{"multiple blocks", "<think>private one</think>Final <think>private two</think>answer", "", "Final answer"},
		{"plain preserved", "  Final answer\n\n", "", "  Final answer\n\n"},
	}
	for _, tc := range cases {
		for _, wire := range []string{"json", "sse"} {
			t.Run(tc.name+"/"+wire, func(t *testing.T) {
				var deltas strings.Builder
				var resp domain.ModelResponse
				var err error
				if wire == "json" {
					body, marshalErr := json.Marshal(map[string]any{"id": "fixture", "choices": []any{map[string]any{
						"finish_reason": "stop", "message": map[string]any{"content": tc.content, "reasoning_content": tc.structured},
					}}})
					if marshalErr != nil {
						t.Fatal(marshalErr)
					}
					resp, err = parseChatJSON(body, func(d string) { deltas.WriteString(d) })
				} else {
					var body strings.Builder
					// A separate SSE event per rune splits every possible tag boundary.
					for _, r := range tc.content {
						data, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]string{"content": string(r)}}}})
						fmt.Fprintf(&body, "data: %s\n\n", data)
					}
					data, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]string{"reasoning_content": tc.structured}, "finish_reason": "stop"}}})
					fmt.Fprintf(&body, "data: %s\n\ndata: [DONE]\n\n", data)
					resp, err = parseSSE(strings.NewReader(body.String()), nil, func(d string) { deltas.WriteString(d) })
				}
				if err != nil {
					t.Fatal(err)
				}
				if !resp.Complete || resp.Text() != tc.want || deltas.String() != tc.want {
					t.Fatalf("complete=%v visible=%q delta=%q, want=%q", resp.Complete, resp.Text(), deltas.String(), tc.want)
				}
				projection, _ := json.Marshal(domain.TraceView(resp.Items))
				if strings.Contains(string(projection), "private") || strings.Contains(domain.IndexableText(resp.Items), "private") {
					t.Fatal("private reasoning leaked through a public projection")
				}
				var reasoning strings.Builder
				for i, item := range resp.Items {
					if item.Ordinal != i {
						t.Fatal("non-contiguous ordinals")
					}
					if item.Kind == domain.ItemOpaque {
						if item.Opaque.Kind != "reasoning_content" || item.Opaque.Provider != "openai" {
							t.Fatal("reasoning did not use the existing opaque path")
						}
						reasoning.Write(item.Opaque.Payload)
					}
				}
				if tc.structured != "" && !strings.Contains(reasoning.String(), tc.structured) {
					t.Fatal("structured reasoning was lost")
				}
				if strings.Contains(tc.content, "private") && !strings.Contains(reasoning.String(), "private") {
					t.Fatal("inline reasoning was not retained privately")
				}
			})
		}
	}
}

func TestChatDoesNotPublishAmbiguousPrefix(t *testing.T) {
	a := newAssembler()
	a.onDelta = func(d string) { t.Errorf("published unclassified content: %q", d) }
	for _, text := range []string{"private draft", "</thi", "nk>"} {
		data, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]string{"content": text}}}})
		if err := a.consumeData(data); err != nil {
			t.Fatal(err)
		}
	}
	if resp := a.response(); resp.Text() != "" || resp.Complete {
		t.Fatal("cut-off reasoning was visible or marked complete")
	}
}

func consumeStreamDelta(t *testing.T, a *assembler, delta map[string]string) {
	t.Helper()
	data, err := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": delta}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.consumeData(data); err != nil {
		t.Fatal(err)
	}
}

func consumeStreamFinish(t *testing.T, a *assembler) {
	t.Helper()
	data, err := json.Marshal(map[string]any{"choices": []any{map[string]any{"finish_reason": "stop", "delta": map[string]string{}}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.consumeData(data); err != nil {
		t.Fatal(err)
	}
}

func TestIncrementalVisibleDeltasAfterThinkBlock(t *testing.T) {
	a := newAssembler()
	var deltas []string
	a.onDelta = func(d string) { deltas = append(deltas, d) }

	consumeStreamDelta(t, a, map[string]string{"content": "<think>private draft</think>"})
	if len(deltas) != 0 {
		t.Fatalf("think block leaked before visible text: %q", deltas)
	}
	consumeStreamDelta(t, a, map[string]string{"content": "Hi"})
	if len(deltas) != 1 || deltas[0] != "Hi" {
		t.Fatalf("first visible token was not published during the stream: %q", deltas)
	}
	consumeStreamDelta(t, a, map[string]string{"content": " there"})
	if len(deltas) != 2 || deltas[1] != " there" {
		t.Fatalf("second visible token was not published during the stream: %q", deltas)
	}
	consumeStreamFinish(t, a)
	resp := a.response()
	if got := strings.Join(deltas, ""); !resp.Complete || resp.Text() != "Hi there" || got != resp.Text() {
		t.Fatalf("complete=%v text=%q deltas=%q", resp.Complete, resp.Text(), got)
	}
	if strings.Contains(strings.Join(deltas, ""), "private") {
		t.Fatal("think body leaked through OnDelta")
	}
}

func TestAgnesOrphanCloseStreamsOnlyLaterVisibleText(t *testing.T) {
	a := newAssembler()
	var deltas []string
	a.onDelta = func(d string) { deltas = append(deltas, d) }

	consumeStreamDelta(t, a, map[string]string{"content": "可以回答问题和草稿"})
	consumeStreamDelta(t, a, map[string]string{"content": "\n</thi"})
	consumeStreamDelta(t, a, map[string]string{"content": "nk>\n\n"})
	if len(deltas) != 0 {
		t.Fatalf("implicit reasoning leaked before the orphan close resolved: %q", deltas)
	}
	consumeStreamDelta(t, a, map[string]string{"content": "可以回答问题、"})
	if len(deltas) != 1 || deltas[0] != "可以回答问题、" {
		t.Fatalf("visible text after the orphan close was not incremental: %q", deltas)
	}
	consumeStreamDelta(t, a, map[string]string{"content": "最终答复"})
	if len(deltas) != 2 || deltas[1] != "最终答复" {
		t.Fatalf("second visible token after the orphan close was not incremental: %q", deltas)
	}
	consumeStreamFinish(t, a)
	resp := a.response()
	got := strings.Join(deltas, "")
	if !resp.Complete || resp.Text() != "可以回答问题、最终答复" || got != resp.Text() {
		t.Fatalf("complete=%v text=%q deltas=%q", resp.Complete, resp.Text(), got)
	}
	if strings.Contains(got, "草稿") {
		t.Fatal("implicit reasoning prefix leaked through OnDelta")
	}
}

func TestReasoningContentAllowsContentToStreamLive(t *testing.T) {
	a := newAssembler()
	var deltas []string
	a.onDelta = func(d string) { deltas = append(deltas, d) }

	consumeStreamDelta(t, a, map[string]string{"reasoning_content": "private structured draft"})
	consumeStreamDelta(t, a, map[string]string{"content": "Final"})
	if len(deltas) != 1 || deltas[0] != "Final" {
		t.Fatalf("content beside reasoning_content was not published during the stream: %q", deltas)
	}
	consumeStreamDelta(t, a, map[string]string{"content": " answer"})
	if len(deltas) != 2 || deltas[1] != " answer" {
		t.Fatalf("second content delta beside reasoning_content was not published: %q", deltas)
	}
	consumeStreamFinish(t, a)
	resp := a.response()
	got := strings.Join(deltas, "")
	if !resp.Complete || resp.Text() != "Final answer" || got != resp.Text() {
		t.Fatalf("complete=%v text=%q deltas=%q", resp.Complete, resp.Text(), got)
	}
	if strings.Contains(got, "private") {
		t.Fatal("structured reasoning leaked through OnDelta")
	}
}

func TestPlainUntaggedContentStreamsIncrementally(t *testing.T) {
	a := newAssemblerWithImplicitReasoning(false)
	var deltas []string
	a.onDelta = func(d string) { deltas = append(deltas, d) }
	for i, chunk := range []string{"Hello", ", ", "streaming", " world!"} {
		consumeStreamDelta(t, a, map[string]string{"content": chunk})
		if len(deltas) != i+1 || deltas[i] != chunk {
			t.Fatalf("chunk %d was not published during the stream: %q", i, deltas)
		}
	}
	consumeStreamFinish(t, a)
	resp := a.response()
	if got := strings.Join(deltas, ""); !resp.Complete || resp.Text() != "Hello, streaming world!" || got != resp.Text() {
		t.Fatalf("complete=%v text=%q deltas=%q", resp.Complete, resp.Text(), got)
	}
}

func TestThinkTagsSplitAcrossDeltas(t *testing.T) {
	a := newAssembler()
	var deltas []string
	a.onDelta = func(d string) { deltas = append(deltas, d) }
	for _, chunk := range []string{"<th", "ink>private draft</th", "ink>"} {
		consumeStreamDelta(t, a, map[string]string{"content": chunk})
	}
	if len(deltas) != 0 {
		t.Fatalf("split think block leaked: %q", deltas)
	}
	consumeStreamDelta(t, a, map[string]string{"content": "Hi"})
	if len(deltas) != 1 || deltas[0] != "Hi" {
		t.Fatalf("visible text after split think tags was not incremental: %q", deltas)
	}
	consumeStreamFinish(t, a)
	resp := a.response()
	if got := strings.Join(deltas, ""); resp.Text() != "Hi" || got != "Hi" {
		t.Fatalf("text=%q deltas=%q", resp.Text(), got)
	}
}

func TestPartialThinkTagSuffixIsHeldUntilResolved(t *testing.T) {
	a := newAssemblerWithImplicitReasoning(false)
	var deltas strings.Builder
	a.onDelta = func(d string) { deltas.WriteString(d) }
	consumeStreamDelta(t, a, map[string]string{"content": "Hi</thi"})
	if got := deltas.String(); got != "Hi" {
		t.Fatalf("partial tag suffix was published too early: %q", got)
	}
	consumeStreamDelta(t, a, map[string]string{"content": "x"})
	consumeStreamFinish(t, a)
	resp := a.response()
	if resp.Text() != "Hi</thix" || deltas.String() != resp.Text() {
		t.Fatalf("text=%q deltas=%q", resp.Text(), deltas.String())
	}
}

func TestOrphanCloseCannotRetractPublishedVisibleText(t *testing.T) {
	a := newAssembler()
	var deltas strings.Builder
	a.onDelta = func(d string) { deltas.WriteString(d) }
	for _, chunk := range []string{"draft", "</think>", "Answer", "</think>", " more"} {
		consumeStreamDelta(t, a, map[string]string{"content": chunk})
	}
	consumeStreamFinish(t, a)
	resp := a.response()
	if resp.Text() != "Answer more" || deltas.String() != resp.Text() {
		t.Fatalf("orphan close reclassified published text: text=%q deltas=%q", resp.Text(), deltas.String())
	}
	if strings.Contains(deltas.String(), "draft") {
		t.Fatal("initial implicit reasoning leaked through OnDelta")
	}
}

func TestChatJSONPublishesOneClassifiedDelta(t *testing.T) {
	body, err := json.Marshal(map[string]any{"id": "fixture", "choices": []any{map[string]any{
		"finish_reason": "stop", "message": map[string]any{"content": "<think>private draft</think>\n\nFinal answer"},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	var deltas []string
	resp, err := parseChatJSON(body, func(d string) { deltas = append(deltas, d) })
	if err != nil {
		t.Fatal(err)
	}
	if resp.Text() != "Final answer" || len(deltas) != 1 || deltas[0] != "Final answer" {
		t.Fatalf("text=%q deltas=%q", resp.Text(), deltas)
	}
}
