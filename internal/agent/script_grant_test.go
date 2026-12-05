package agent

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/domain"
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
