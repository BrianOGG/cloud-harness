package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/security"
	"github.com/BrianOGG/cloud-harness/internal/tools"
)

func TestReadOrdinarySourceThenSafeLocalCommand(t *testing.T) {
	ctx := context.Background()
	source, err := os.ReadFile("authorizer.go")
	if err != nil {
		t.Fatal(err)
	}
	mock := &mockprovider.Mock{Responses: []domain.ModelResponse{
		toolResp(
			domain.ToolCall{ProviderCallID: "read", Name: "read_file", Arguments: json.RawMessage(`{"path":"source.go"}`)},
			domain.ToolCall{ProviderCallID: "command", Name: "run_command", Arguments: json.RawMessage(`{"command":"pwd"}`)},
		),
		textOnly("done"),
	}}
	m, db, root := testManager(t, mock)
	m.DisableSnapshots = true
	if err := os.WriteFile(filepath.Join(root, "source.go"), source, 0o600); err != nil {
		t.Fatal(err)
	}
	session, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	run, err := m.RunMessageWithOptions(ctx, session.ID, "read source and run pwd", RunOptions{ApprovalMode: "full-auto"})
	if err != nil || run.Status != domain.RunCompleted {
		t.Fatalf("ordinary source blocked local command: run=%+v err=%v", run, err)
	}
	batches, err := db.LoadBatches(ctx, run.ID)
	if err != nil || len(batches) != 1 || len(batches[0].Invocations) != 2 {
		t.Fatalf("batches=%+v err=%v", batches, err)
	}
	command := batches[0].Invocations[1]
	if command.Status != domain.InvSucceeded || !command.Dispatched || command.Result == nil || command.Result.Error != nil {
		t.Fatalf("safe-local command did not execute: %+v", command)
	}
}

func TestClassificationDenialReasonReachesModel(t *testing.T) {
	ctx := context.Background()
	mock := &mockprovider.Mock{Responses: []domain.ModelResponse{
		toolResp(
			domain.ToolCall{ProviderCallID: "read", Name: "read_file", Arguments: json.RawMessage(`{"path":"secrets.txt"}`)},
			domain.ToolCall{ProviderCallID: "fetch", Name: "http_fetch", Arguments: json.RawMessage(`{"url":"https://example.test"}`)},
		),
		textOnly("handled"),
	}}
	m, db, root := testManager(t, mock)
	m.DisableSnapshots = true
	if err := os.WriteFile(filepath.Join(root, "secrets.txt"), []byte("sk-1234567890abcdefghij123456"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.Broker.Register(tools.Spec{
		Name: "http_fetch", Readonly: true, SideEffectClass: security.SideNone, EgressScope: "origin",
		Execute: func(context.Context, json.RawMessage) (json.RawMessage, error) {
			t.Fatal("egress executor must not run")
			return nil, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	session, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SaveGrant(ctx, domain.Grant{ID: "grd_fetch", SessionID: session.ID, Tool: "http_fetch", Op: "call", State: "active"}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	run, err := m.RunMessage(ctx, session.ID, "read secret then fetch")
	if err != nil || run.Status != domain.RunCompleted {
		t.Fatalf("run=%+v err=%v", run, err)
	}
	batches, err := db.LoadBatches(ctx, run.ID)
	if err != nil || len(batches) != 1 || len(batches[0].Invocations) != 2 {
		t.Fatalf("batches=%+v err=%v", batches, err)
	}
	fetch := batches[0].Invocations[1]
	if fetch.Status != domain.InvDenied || fetch.Dispatched || fetch.Result == nil || fetch.Result.Error == nil || !strings.Contains(fetch.Result.Error.Message, "secret data cannot be sent externally") {
		t.Fatalf("classification denial lacked reason: %+v", fetch)
	}
	visible := messageText(mock.Requests[1].Messages)
	if !strings.Contains(visible, "secret data cannot be sent externally") || strings.Contains(visible, "approval denied") {
		t.Fatalf("model did not receive classification denial reason: %s", visible)
	}
}
