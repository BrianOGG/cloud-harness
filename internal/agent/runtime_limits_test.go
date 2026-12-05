package agent

import (
	"context"
	"encoding/json"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/config"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/runtime"
)

func TestManagerBudgetKeepsDefaultsWithoutRuntimeLimits(t *testing.T) {
	m := &Manager{}
	if got := m.budget(); got != domain.DefaultBudget() {
		t.Fatalf("budget = %+v, want %+v", got, domain.DefaultBudget())
	}
	if got := m.repeatWarningThreshold(); got != domain.DefaultRepeatWarning {
		t.Fatalf("repeat threshold = %d, want %d", got, domain.DefaultRepeatWarning)
	}
	if got := m.noProgressLimit(); got != domain.DefaultNoProgressLimit {
		t.Fatalf("no-progress limit = %d, want %d", got, domain.DefaultNoProgressLimit)
	}
}

func TestManagerBudgetAppliesRuntimeLimitOverrides(t *testing.T) {
	m := &Manager{
		MaxRunTokens:  5000,
		MaxRunCostUSD: 1.5,
		RuntimeLimits: config.RuntimeLimits{
			MaxModelCalls:       12,
			MaxToolCalls:        34,
			MaxScriptCalls:      5,
			MaxChildRuns:        6,
			MaxChildConcurrency: 2,
			MaxDurationSec:      90,
		},
	}
	got := m.budget()
	if got.MaxModelCalls != 12 || got.MaxToolCalls != 34 || got.MaxScriptCalls != 5 ||
		got.MaxChildRuns != 6 || got.MaxChildConcurrency != 2 || got.MaxDurationSec != 90 {
		t.Fatalf("budget overrides = %+v", got)
	}
	if got.MaxTokens != 5000 || got.MaxCostUSD != 1.5 {
		t.Fatalf("token/cost limits changed = %+v", got)
	}

	m.RuntimeLimits = config.RuntimeLimits{MaxModelCalls: 7}
	got = m.budget()
	if got.MaxModelCalls != 7 || got.MaxToolCalls != domain.DefaultMaxToolCalls ||
		got.MaxScriptCalls != domain.DefaultMaxScriptCalls || got.MaxChildRuns != domain.DefaultMaxChildRuns ||
		got.MaxChildConcurrency != domain.DefaultMaxChildConcurrency || got.MaxDurationSec != 0 {
		t.Fatalf("zero overrides did not keep defaults = %+v", got)
	}
}

func TestManagerUseBudgetKeepsExplicitInitialBudget(t *testing.T) {
	initial := domain.Budget{MaxModelCalls: 2, MaxChildConcurrency: 1}
	m := &Manager{
		UseBudget:     true,
		InitialBudget: initial,
		RuntimeLimits: config.RuntimeLimits{
			MaxModelCalls:       99,
			MaxChildConcurrency: 8,
		},
	}
	if got := m.budget(); got != initial {
		t.Fatalf("explicit budget changed = %+v, want %+v", got, initial)
	}
}

func TestManagerRuntimeThresholdOverrides(t *testing.T) {
	m := &Manager{RuntimeLimits: config.RuntimeLimits{
		RepeatWarningThreshold: 5,
		NoProgressLimit:        7,
	}}
	if got := m.repeatWarningThreshold(); got != 5 {
		t.Fatalf("repeat threshold = %d, want 5", got)
	}
	if got := m.noProgressLimit(); got != 7 {
		t.Fatalf("no-progress limit = %d, want 7", got)
	}
}

func TestFingerprintInTailUsesConfiguredWindow(t *testing.T) {
	obs := []runtime.Observation{
		{Fingerprint: "A", ResultHash: "1"},
		{Fingerprint: "B", ResultHash: "2"},
		{Fingerprint: "A", ResultHash: "1"},
		{Fingerprint: "B", ResultHash: "2"},
		{Fingerprint: "A", ResultHash: "1"},
	}
	if !fingerprintInTailWithThreshold(obs, "A", 5) {
		t.Fatal("configured alternating tail did not match A")
	}
	if !fingerprintInTailWithThreshold(obs, "B", 5) {
		t.Fatal("configured alternating tail did not match B")
	}
	if fingerprintInTailWithThreshold(obs, "other", 5) {
		t.Fatal("configured alternating tail matched an unrelated fingerprint")
	}
	if fingerprintInTailWithThreshold(obs, "A", 6) {
		t.Fatal("short observation list matched a larger window")
	}
}

func TestNestedBudgetCarriesChildConcurrency(t *testing.T) {
	parent := domain.DefaultBudget()
	parent.MaxChildConcurrency = 2
	parent.MaxDurationSec = 90
	if got := nestedBudget(parent, 0, 0); got.MaxChildConcurrency != 2 || got.MaxDurationSec != 90 {
		t.Fatalf("child budget = %+v", got)
	}
}

func TestManagerRepeatWarningUsesRuntimeThreshold(t *testing.T) {
	ctx := context.Background()
	mock := &mockprovider.Mock{Responses: []domain.ModelResponse{
		toolResp(domain.ToolCall{ProviderCallID: "r1", Name: "read_file", Arguments: json.RawMessage(`{"path":"alpha.txt"}`)}),
		toolResp(domain.ToolCall{ProviderCallID: "r2", Name: "read_file", Arguments: json.RawMessage(`{"path":"alpha.txt"}`)}),
		{Provider: "mock", Complete: true, Items: []domain.ResponseItem{{Ordinal: 0, Kind: domain.ItemText, Text: "done"}}},
	}}
	m, _, root := testManager(t, mock)
	if err := os.WriteFile(filepath.Join(root, "alpha.txt"), []byte("A"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.RuntimeLimits.RepeatWarningThreshold = 2
	session, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	run, err := m.RunMessage(ctx, session.ID, "repeat")
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != domain.RunCompleted {
		t.Fatalf("run = %+v", run)
	}
	if len(mock.Requests) < 3 {
		t.Fatalf("requests = %d, want at least 3", len(mock.Requests))
	}
	found := false
	for _, message := range mock.Requests[2].Messages {
		if strings.Contains(message.Content, runtime.RepeatReminderForThreshold(2)) {
			found = true
		}
	}
	if !found {
		t.Fatal("configured repeat reminder was not injected")
	}
}

func TestManagerNoProgressUsesRuntimeThreshold(t *testing.T) {
	ctx := context.Background()
	mock := &mockprovider.Mock{Responses: []domain.ModelResponse{
		toolResp(domain.ToolCall{ProviderCallID: "r1", Name: "read_file", Arguments: json.RawMessage(`{"path":"alpha.txt"}`)}),
		toolResp(domain.ToolCall{ProviderCallID: "r2", Name: "read_file", Arguments: json.RawMessage(`{"path":"alpha.txt"}`)}),
		toolResp(domain.ToolCall{ProviderCallID: "r3", Name: "read_file", Arguments: json.RawMessage(`{"path":"alpha.txt"}`)}),
		toolResp(domain.ToolCall{ProviderCallID: "r4", Name: "read_file", Arguments: json.RawMessage(`{"path":"alpha.txt"}`)}),
		{Provider: "mock", Complete: true, Items: []domain.ResponseItem{{Ordinal: 0, Kind: domain.ItemText, Text: "done"}}},
	}}
	m, db, root := testManager(t, mock)
	if err := os.WriteFile(filepath.Join(root, "alpha.txt"), []byte("A"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.RuntimeLimits.NoProgressLimit = 5
	m.RuntimeLimits.RepeatWarningThreshold = 10
	session, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	run, err := m.RunMessage(ctx, session.ID, "repeat")
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != domain.RunCompleted {
		t.Fatalf("run = %+v", run)
	}
	batches, err := db.LoadBatches(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(batches) != 4 {
		t.Fatalf("batches = %+v", batches)
	}
	for _, batch := range batches {
		if len(batch.Invocations) != 1 || batch.Invocations[0].Status != domain.InvSucceeded {
			t.Fatalf("invocation below configured threshold = %+v", batch.Invocations)
		}
	}
}
