package tools

import (
	"context"
	"encoding/json"
	"testing"
)

func TestInvocationIDFromContextIsReadOnlyAndScoped(t *testing.T) {
	ctx := context.Background()
	if got := InvocationIDFromContext(ctx); got != "" {
		t.Fatalf("unbound invocation id = %q", got)
	}
	broker := NewBroker(nil, nil)
	if err := broker.Register(Spec{
		Name: "capture", Description: "capture invocation", Readonly: true, Idempotent: true, SideEffectClass: "none",
		Execute: func(ctx context.Context, _ json.RawMessage) (json.RawMessage, error) {
			if got := InvocationIDFromContext(ctx); got != "inv_parent" {
				t.Fatalf("invocation id = %q", got)
			}
			return json.RawMessage(`{}`), nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	// Invoke needs budget and grants; executeTool binds the same trusted
	// request context directly for this read-only helper test.
	req := Request{RunID: "run", InvocationID: "inv_parent", Tool: "capture"}
	spec, _ := broker.spec(req.Tool)
	if _, _, err := executeTool(context.WithValue(context.Background(), requestKey, req), spec, req); err != nil {
		t.Fatal(err)
	}
	if got := InvocationIDFromContext(context.Background()); got != "" {
		t.Fatalf("invocation id escaped its context: %q", got)
	}
}
