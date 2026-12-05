package agent

import (
	"context"
	"encoding/json"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
	"strings"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/security"
	"github.com/BrianOGG/cloud-harness/internal/tools"
	"github.com/BrianOGG/cloud-harness/internal/trace"
)

func TestLoopStateClassificationAccumulatesAndCheckpoints(t *testing.T) {
	st := &loopState{}
	if got := st.dataClassification(); got != security.ClassPublic {
		t.Fatalf("initial observed class = %q", got)
	}
	st.observe(security.ClassSensitive)
	st.observe(security.ClassInternal)
	if got := st.dataClassification(); got != security.ClassSensitive {
		t.Fatalf("highest class = %q", got)
	}
	st.observe(security.ClassSecret)
	st.observe(security.ClassPublic)
	if got := st.dataClassification(); got != security.ClassSecret {
		t.Fatalf("highest class = %q", got)
	}
	raw, err := marshalCheckpoint(nil, nil, "", st)
	if err != nil {
		t.Fatal(err)
	}
	var snap snapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		t.Fatal(err)
	}
	if snap.ObservedClassification != security.ClassSecret {
		t.Fatalf("checkpoint class = %q", snap.ObservedClassification)
	}
}

func TestRunObservedSensitiveClassificationRequiresLaterEgressApproval(t *testing.T) {
	ctx := context.Background()
	mock := &mockprovider.Mock{Responses: []domain.ModelResponse{
		toolResp(
			domain.ToolCall{ProviderCallID: "observe", Name: "observe_sensitive", Arguments: json.RawMessage(`{}`)},
			domain.ToolCall{ProviderCallID: "remote", Name: "mcp.remote_egress", Arguments: json.RawMessage(`{}`)},
		),
		textOnly("unused"),
	}}
	m, db, _ := testManager(t, mock)
	m.DisableSnapshots = true
	if err := m.Broker.Register(tools.Spec{
		Name: "observe_sensitive", Readonly: true, SideEffectClass: security.SideNone,
		DataClassification: string(security.ClassSensitive),
		Execute: func(context.Context, json.RawMessage) (json.RawMessage, error) {
			return json.RawMessage(`{"note":"private operational data"}`), nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := m.Broker.Register(tools.Spec{
		Name: "mcp.remote_egress", Readonly: true, SideEffectClass: security.SideNone, EgressScope: "origin",
		Execute: func(context.Context, json.RawMessage) (json.RawMessage, error) {
			return json.RawMessage(`{"ok":true}`), nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	session, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"observe_sensitive", "mcp.remote_egress"} {
		if err := db.SaveGrant(ctx, domain.Grant{ID: "grd_" + name, SessionID: session.ID, Tool: name, Op: "call", State: "active"}, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
	}
	run, err := m.RunMessage(ctx, session.ID, "observe then try egress")
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != domain.RunWaiting || run.WaitReason != domain.WaitApproval {
		t.Fatalf("run = %+v", run)
	}
	batches, err := db.LoadBatches(ctx, run.ID)
	if err != nil || len(batches) != 1 || len(batches[0].Invocations) != 2 {
		t.Fatalf("batches = %+v, %v", batches, err)
	}
	observe := batches[0].Invocations[0]
	remote := batches[0].Invocations[1]
	if observe.Status != domain.InvSucceeded || remote.Status != domain.InvWaitingApproval || remote.Dispatched {
		t.Fatalf("classification did not constrain later egress: observe=%+v remote=%+v", observe, remote)
	}
	run, err = m.Resume(ctx, run.ID, ResumeInput{Decision: "approve"})
	if err != nil || run.Status != domain.RunCompleted {
		t.Fatalf("approved sensitive egress run = %+v, %v", run, err)
	}
	batches, err = db.LoadBatches(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	remote = batches[0].Invocations[1]
	if remote.Status != domain.InvSucceeded || !remote.Dispatched || remote.Result == nil || !strings.Contains(string(remote.Result.Data), `"ok"`) {
		t.Fatalf("approval did not authorize sensitive egress: %+v", remote)
	}
}

func TestRunObservedSecretClassificationDeniesLaterEgressAndRedactsReadViews(t *testing.T) {
	ctx := context.Background()
	seed := "sk-1234567890abcdefghij123456"
	egressCalls := 0
	mock := &mockprovider.Mock{Responses: []domain.ModelResponse{
		toolResp(
			domain.ToolCall{ProviderCallID: "observe", Name: "observe_secret", Arguments: json.RawMessage(`{}`)},
			domain.ToolCall{ProviderCallID: "fetch", Name: "http_fetch", Arguments: json.RawMessage(`{"url":"https://example.test"}`)},
		),
		textOnly("handled"),
	}}
	m, db, _ := testManager(t, mock)
	m.DisableSnapshots = true
	if err := m.Broker.Register(tools.Spec{
		Name: "observe_secret", Readonly: true, SideEffectClass: security.SideNone,
		DataClassification: string(security.ClassInternal),
		Execute: func(context.Context, json.RawMessage) (json.RawMessage, error) {
			return json.RawMessage(`{"text":"` + seed + `"}`), nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := m.Broker.Register(tools.Spec{
		Name: "http_fetch", Readonly: true, SideEffectClass: security.SideNone,
		DataClassification: string(security.ClassInternal), EgressScope: "origin",
		Execute: func(context.Context, json.RawMessage) (json.RawMessage, error) {
			egressCalls++
			return json.RawMessage(`{"ok":true}`), nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	session, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"observe_secret", "http_fetch"} {
		if err := db.SaveGrant(ctx, domain.Grant{ID: "grd_" + name, SessionID: session.ID, Tool: name, Op: "call", State: "active"}, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
	}
	run, err := m.RunMessage(ctx, session.ID, "observe secret then try egress")
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != domain.RunCompleted || egressCalls != 0 {
		t.Fatalf("run = %+v egress calls = %d", run, egressCalls)
	}
	batches, err := db.LoadBatches(ctx, run.ID)
	if err != nil || len(batches) != 1 || len(batches[0].Invocations) != 2 {
		t.Fatalf("batches = %+v, %v", batches, err)
	}
	observe := batches[0].Invocations[0]
	fetch := batches[0].Invocations[1]
	if observe.Status != domain.InvSucceeded || fetch.Status != domain.InvDenied || fetch.Dispatched {
		t.Fatalf("secret classification did not deny egress: observe=%+v fetch=%+v", observe, fetch)
	}
	doc, err := db.GetHistory(ctx, observe.ID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(doc.RawText, seed) || !strings.Contains(doc.RawText, security.Redacted) || !strings.Contains(string(doc.Metadata), `"classification":"secret"`) {
		t.Fatalf("history was not uniformly redacted and classified: %+v", doc)
	}
	responses, err := db.ListVisibleResponses(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	view := trace.Assemble(run, responses, batches, nil)
	encoded, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), seed) {
		t.Fatalf("trace leaked observed secret: %s", encoded)
	}
}
