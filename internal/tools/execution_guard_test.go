package tools

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

func TestExecutionGuardStopsBeforeChargeAndExecute(t *testing.T) {
	charge := &memCharge{b: domain.Budget{MaxToolCalls: 1}}
	broker := NewBroker(charge, memGrants{})
	calls := 0
	if err := broker.Register(Spec{
		Name: "echo", Readonly: true, Idempotent: true, SideEffectClass: "none",
		Execute: func(context.Context, json.RawMessage) (json.RawMessage, error) {
			calls++
			return json.RawMessage(`{"ok":true}`), nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	guardErr := domain.E(domain.CodeBudget, "run duration budget exhausted").WithLimitKind(domain.LimitDuration)
	guarded := WithExecutionGuard(context.Background(), func() error { return guardErr })
	res, err := broker.Invoke(guarded, Request{RunID: "run", Tool: "echo", Args: json.RawMessage(`{}`), DefaultAllow: []string{"echo"}})
	if err != nil || res.Error == nil || res.Error.LimitKind != domain.LimitDuration || res.Dispatched || calls != 0 || charge.b.UsedToolCalls != 0 {
		t.Fatalf("guarded dispatch=%+v calls=%d budget=%+v err=%v", res, calls, charge.b, err)
	}
	// Contexts without a guard retain the existing broker behavior.
	ok, err := broker.Invoke(context.Background(), Request{RunID: "run", Tool: "echo", Args: json.RawMessage(`{}`), DefaultAllow: []string{"echo"}})
	if err != nil || !ok.OK || !ok.Dispatched || calls != 1 || charge.b.UsedToolCalls != 1 {
		t.Fatalf("unguarded dispatch=%+v calls=%d budget=%+v err=%v", ok, calls, charge.b, err)
	}
}
