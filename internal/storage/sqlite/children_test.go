package sqlite

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func TestMigration035AddsParentInvocationWithLegacyDefault(t *testing.T) {
	ctx := context.Background()
	db := openTest(t)
	version, err := db.SchemaVersion(ctx)
	if err != nil || version != 35 {
		t.Fatalf("schema version = %d, %v", version, err)
	}
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	if err := db.CreateSession(ctx, storage.Session{ID: "ses", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateRun(ctx, storage.Run{ID: "legacy", SessionID: "ses", Status: domain.RunRunning, Budget: domain.DefaultBudget(), Version: 1, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	legacy, err := db.GetRun(ctx, "legacy")
	if err != nil || legacy.ParentInvocationID != "" {
		t.Fatalf("legacy parent invocation = %+v, %v", legacy, err)
	}
	child := storage.Run{ID: "child", ParentRunID: "legacy", ParentInvocationID: "inv_delegate", SessionID: "ses", Status: domain.RunRunning, Budget: domain.DefaultBudget(), Version: 1, CreatedAt: now, UpdatedAt: now}
	if err := db.CreateRun(ctx, child); err != nil {
		t.Fatal(err)
	}
	got, err := db.GetRun(ctx, child.ID)
	if err != nil || got.ParentRunID != child.ParentRunID || got.ParentInvocationID != child.ParentInvocationID {
		t.Fatalf("child round trip = %+v, %v", got, err)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var decoded storage.Run
	if err := json.Unmarshal(raw, &decoded); err != nil || decoded.ParentInvocationID != child.ParentInvocationID {
		t.Fatalf("JSON round trip = %+v, %v", decoded, err)
	}
}

func TestCompleteChildInvocationIsAtomicAndIdempotent(t *testing.T) {
	ctx := context.Background()
	db := openTest(t)
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	if err := db.CreateSession(ctx, storage.Session{ID: "ses", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	parent := storage.Run{ID: "parent", SessionID: "ses", Status: domain.RunWaiting, WaitReason: domain.WaitChild, Budget: domain.DefaultBudget(), Version: 1, CreatedAt: now, UpdatedAt: now}
	if err := db.CreateRun(ctx, parent); err != nil {
		t.Fatal(err)
	}
	child := storage.Run{ID: "child", ParentRunID: parent.ID, ParentInvocationID: "inv_delegate", SessionID: "ses", Status: domain.RunRunning, Budget: domain.DefaultBudget(), Version: 1, CreatedAt: now, UpdatedAt: now}
	if err := db.CreateRun(ctx, child); err != nil {
		t.Fatal(err)
	}
	batch := storage.StoredBatch{ID: "batch", RunID: parent.ID, Action: domain.ActionExecute, Status: domain.BatchOpen, Invocations: []domain.Invocation{{
		ID: "inv_delegate", ProviderCallID: "d1", Name: domain.ToolDelegateTask, Arguments: json.RawMessage(`{"goal":"child"}`),
		Class: domain.ActionExecute, Status: domain.InvRunning, Dispatched: true,
	}}}
	if err := db.SaveBatch(ctx, batch); err != nil {
		t.Fatal(err)
	}
	completed := child
	completed.Status = domain.RunCompleted
	completed.FinalAnswer = "done"
	completed.UpdatedAt = now.Add(time.Second)
	if err := db.CommitRunTransition(ctx, completed, child.Version, storage.Event{Type: "run.completed", Persistent: true, CreatedAt: completed.UpdatedAt}); err != nil {
		t.Fatal(err)
	}
	inv := batch.Invocations[0]
	inv.Status = domain.InvSucceeded
	inv.Result = &domain.CallResult{OK: true, Data: json.RawMessage(`{"child_run_id":"child","status":"COMPLETED","summary":"done","success":true,"unmet":""}`)}
	event := storage.Event{Type: "child.done", Persistent: true, CreatedAt: now.Add(2 * time.Second)}
	if err := db.CompleteChildInvocation(ctx, child.ID, inv, event); err != nil {
		t.Fatal(err)
	}
	gotParent, _ := db.GetRun(ctx, parent.ID)
	if gotParent.Status != domain.RunWaiting || gotParent.WaitReason != domain.WaitChild {
		t.Fatalf("completion skipped normal parent resume transition: %+v", gotParent)
	}
	gotBatch, err := db.LoadBatches(ctx, parent.ID)
	if err != nil || gotBatch[0].Invocations[0].Status != domain.InvSucceeded || gotBatch[0].Status != domain.BatchComplete {
		t.Fatalf("parent batch = %+v, %v", gotBatch, err)
	}
	events, _ := db.ListEvents(ctx, parent.ID, 0)
	if len(events) != 1 || events[0].Type != "child.done" || events[0].InvocationID != inv.ID {
		t.Fatalf("child_done events = %+v", events)
	}
	var payload map[string]any
	if err := json.Unmarshal(events[0].Payload, &payload); err != nil || payload["decision"] != "child_done" || payload["child_run_id"] != child.ID {
		t.Fatalf("child_done payload = %s, %v", events[0].Payload, err)
	}
	beforeVersion := gotBatch[0].Invocations[0].Version
	if err := db.CompleteChildInvocation(ctx, child.ID, inv, event); err != nil {
		t.Fatal(err)
	}
	gotBatch, _ = db.LoadBatches(ctx, parent.ID)
	events, _ = db.ListEvents(ctx, parent.ID, 0)
	if gotBatch[0].Invocations[0].Version != beforeVersion || len(events) != 1 {
		t.Fatalf("duplicate completion changed state: invocation=%+v events=%+v", gotBatch[0].Invocations[0], events)
	}
}

func TestCompleteChildInvocationRejectsNonTerminalChild(t *testing.T) {
	ctx := context.Background()
	db := openTest(t)
	now := time.Now().UTC()
	if err := db.CreateSession(ctx, storage.Session{ID: "ses", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateRun(ctx, storage.Run{ID: "parent", SessionID: "ses", Status: domain.RunWaiting, WaitReason: domain.WaitChild, Budget: domain.DefaultBudget(), Version: 1, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateRun(ctx, storage.Run{ID: "child", ParentRunID: "parent", ParentInvocationID: "inv", SessionID: "ses", Status: domain.RunRunning, Budget: domain.DefaultBudget(), Version: 1, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveBatch(ctx, storage.StoredBatch{ID: "batch", RunID: "parent", Action: domain.ActionExecute, Status: domain.BatchOpen, Invocations: []domain.Invocation{{ID: "inv", ProviderCallID: "d", Name: domain.ToolDelegateTask, Status: domain.InvRunning, Dispatched: true}}}); err != nil {
		t.Fatal(err)
	}
	err := db.CompleteChildInvocation(ctx, "child", domain.Invocation{ID: "inv", Status: domain.InvSucceeded, Result: &domain.CallResult{OK: true}}, storage.Event{Type: "child.done", Persistent: true, CreatedAt: now})
	if !domain.IsCode(err, domain.CodeConflict) {
		t.Fatalf("non-terminal child completion error = %v", err)
	}
}
