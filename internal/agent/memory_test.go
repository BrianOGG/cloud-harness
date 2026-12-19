package agent

import (
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/provider"
	"testing"
)

func TestCompactPreservesProviderContinuation(t *testing.T) {
	input := []provider.Message{{Role: "assistant", Content: "call a tool",
		ContinuationProvider: "fixture", Continuation: []domain.ResponseItem{{Text: "resume"}},
		ToolCalls: []domain.ToolCall{{Name: "read_file", Ordinal: 3}},
	}}
	got := maybeCompact(input, 0, 0, 1, nil)
	if len(got) != 1 || got[0].ContinuationProvider != "fixture" || len(got[0].Continuation) != 1 || got[0].Continuation[0].Text != "resume" || len(got[0].ToolCalls) != 1 || got[0].ToolCalls[0].Ordinal != 3 {
		t.Fatalf("lost continuation: %+v", got)
	}
}
