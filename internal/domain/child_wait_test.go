package domain

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestDriveChildWaitingLeavesInvocationRunningWithoutResult(t *testing.T) {
	resp := ModelResponse{Complete: true, Items: []ResponseItem{{
		Ordinal: 0, Kind: ItemToolCall,
		ToolCall: &ToolCall{ProviderCallID: "d1", Name: ToolDelegateTask, Arguments: []byte(`{"goal":"child"}`)},
	}}}
	batch, err := PlanBatch("run", resp, NewID)
	if err != nil {
		t.Fatal(err)
	}
	err = Drive(&batch, func(Invocation) GateDecision { return GateAllow }, func(Invocation) (json.RawMessage, error) {
		return nil, ErrChildWaiting
	})
	if !errors.Is(err, ErrChildWaiting) {
		t.Fatalf("Drive error = %v", err)
	}
	inv := batch.Invocations[0]
	if inv.Status != InvRunning || inv.Result != nil || !inv.Dispatched {
		t.Fatalf("child wait changed invocation: %+v", inv)
	}
	if batch.Status != BatchOpen {
		t.Fatalf("child wait batch status = %s", batch.Status)
	}
}
