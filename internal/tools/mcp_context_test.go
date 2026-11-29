package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestMCPContextLimits(t *testing.T) {
	for _, response := range []string{`{"resources":[],"nextCursor":"loop"}`, `{"resources":null}`, `{"resources":[{"name":"x","uri":"u"},{"name":"x","uri":"u"}]}`, strings.Repeat(" ", 257<<10)} {
		calls := 0
		_, err := listContext(t.Context(), func(context.Context, string, map[string]any) (json.RawMessage, error) {
			calls++
			return []byte(response), nil
		}, "resources")
		if err == nil || calls > 2 {
			t.Fatal(err, calls)
		}
	}
	for _, response := range []string{`{"contents":[{"blob":"AAAA"}]}`, `{"contents":[{"text":"` + strings.Repeat("x", 65537) + `"}]}`} {
		if _, err := contextText("resources", []byte(response)); err == nil {
			t.Fatal("unsupported output accepted")
		}
	}
}
func TestMCPContextStdio(t *testing.T) {
	bin, args := helperModeArgs("context")
	set := StartMCPServers(t.Context(), nil, []StdioMCPConfig{{Name: "docs", Command: bin, Args: args}}, 5*time.Second)
	defer func() { _ = set.Close() }()
	items, _, err := set.ContextItems(t.Context(), "docs", "resources", nil)
	if err != nil || len(items) != 1 {
		t.Fatal(items, err)
	}
	_, input, err := set.ContextItems(t.Context(), "docs", "resources", &MCPSelection{ID: items[0].ID})
	if err != nil || input.Text != "data" {
		t.Fatal(input, err)
	}
	if _, _, err := set.ContextItems(t.Context(), "docs", "prompts", nil); err == nil {
		t.Fatal("unadvertised method allowed")
	}
}
