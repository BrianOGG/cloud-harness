package agent

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/security"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func TestGrantScriptToolsCreatesBroadRunScopedGrants(t *testing.T) {
	m, db, root := testManager(t, nil)
	ctx := context.Background()
	session, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	run := storage.Run{ID: "run_script", SessionID: session.ID, WorkspacePath: root}
	inv := domain.Invocation{ID: "inv_script", Name: domain.ToolExecuteProgram, Arguments: json.RawMessage(`{"script":"def main(): return 1","allow":["read_file","write_file"],"confirm_side_effects":["write_file"]}`)}
	if err := m.grantScriptTools(ctx, run, inv); err != nil {
		t.Fatal(err)
	}
	grants, err := db.ListGrants(ctx, run.ID, session.ID, m.now())
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]domain.Grant{}
	for _, grant := range grants {
		if grant.Subject == "script" {
			found[grant.Tool] = grant
		}
	}
	write, ok := found["write_file"]
	if !ok || write.InvocationID != "" || write.RunID != run.ID || write.SessionID != session.ID || write.ResourceScope != root || write.State != "active" {
		t.Fatalf("write grant = %+v", write)
	}
	if _, ok := found["read_file"]; !ok {
		t.Fatal("read grant missing")
	}
}

func TestPolicyAllowedScriptGrantsNestedToolsBeforeLegacyReturn(t *testing.T) {
	m, db, root := testManager(t, nil)
	m.ensureTools()
	ctx := context.Background()
	session, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	run := storage.Run{ID: "run_policy_script", SessionID: session.ID, WorkspacePath: root}
	if err := db.SaveGrant(ctx, domain.Grant{ID: "grd_program", Subject: "harness", RunID: run.ID, SessionID: run.SessionID, Tool: domain.ToolExecuteProgram, Op: "call", State: "active"}, m.now()); err != nil {
		t.Fatal(err)
	}
	inv := domain.Invocation{ID: "inv_policy_script", Name: domain.ToolExecuteProgram, Arguments: json.RawMessage(`{"script":"def main(): return 1","allow":["write_file"],"confirm_side_effects":["write_file"]}`)}
	st := &loopState{approvalMode: "full-auto", policy: &security.Policy{}}
	allowed, err := m.allowPolicyInvocation(ctx, run, st, inv, security.PolicyDecision{Effect: security.EffectAllow})
	if err != nil || !allowed {
		t.Fatalf("policy allow=%v err=%v", allowed, err)
	}
	grants, err := db.ListGrants(ctx, run.ID, run.SessionID, m.now())
	if err != nil {
		t.Fatal(err)
	}
	for _, grant := range grants {
		if grant.Tool == "write_file" && grant.Subject == "script" && grant.InvocationID == "" {
			return
		}
	}
	t.Fatal("policy-allowed script returned before granting nested write_file")
}

func TestGrantScriptToolsDoesNotGrantUnconfirmedSideEffects(t *testing.T) {
	m, db, root := testManager(t, nil)
	ctx := context.Background()
	session, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	run := storage.Run{ID: "run_script", SessionID: session.ID, WorkspacePath: root}
	inv := domain.Invocation{ID: "inv_script", Name: domain.ToolExecuteProgram, Arguments: json.RawMessage(`{"script":"def main(): return 1","allow":["write_file"]}`)}
	if err := m.grantScriptTools(ctx, run, inv); err != nil {
		t.Fatal(err)
	}
	grants, err := db.ListGrants(ctx, run.ID, session.ID, m.now())
	if err != nil {
		t.Fatal(err)
	}
	for _, grant := range grants {
		if grant.Subject == "script" {
			t.Fatalf("unconfirmed side effect was granted: %+v", grant)
		}
	}
}
