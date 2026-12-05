package agent

import (
	"context"
	"encoding/json"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
	"strings"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/browser"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/internal/tools"
)

func registerPlanFakeBrowser(t *testing.T, m *Manager) {
	t.Helper()
	sessions := browser.NewManagerWithFactory(browser.Options{BaseDir: t.TempDir(), IdleTimeout: time.Hour}, func(context.Context, string, browser.SessionOptions) (browser.Runtime, error) {
		return planFakeBrowser{}, nil
	})
	t.Cleanup(sessions.Close)
	m.Browser = sessions
	tools.RegisterBrowser(m.Broker, sessions)
}

func saveBrowserSessionGrants(t *testing.T, ctx context.Context, db storage.Store, sessionID string) {
	t.Helper()
	for _, tool := range []string{tools.BrowserNavigateName, tools.BrowserScreenshotName} {
		for _, op := range []string{"call", "egress"} {
			if err := db.SaveGrant(ctx, domain.Grant{
				ID: domain.NewID("grd_"), SessionID: sessionID, Tool: tool, Op: op, ResourceScope: "https://example.com", State: "active",
			}, time.Now().UTC()); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestChildGateAndExecuteDenyBrowserTools(t *testing.T) {
	ctx := context.Background()
	for _, tool := range []string{tools.BrowserNavigateName, tools.BrowserScreenshotName} {
		t.Run(tool, func(t *testing.T) {
			m, db, _ := testManager(t, &mockprovider.Mock{})
			registerPlanFakeBrowser(t, m)
			session, err := m.CreateSession(ctx)
			if err != nil {
				t.Fatal(err)
			}
			saveBrowserSessionGrants(t, ctx, db, session.ID)
			m.Depth = 1
			args := json.RawMessage(`{"url":"https://example.com/"}`)
			if tool == tools.BrowserScreenshotName {
				args = json.RawMessage(`{}`)
			}
			run := storage.Run{ID: "run_child", ParentRunID: "run_parent", SessionID: session.ID}
			inv := domain.Invocation{ID: "inv_child", Name: tool, Arguments: args}
			if decision := m.gate(ctx, run, &loopState{})(inv); decision != domain.GateDeny {
				t.Fatalf("child gate decision = %s, want deny", decision)
			}
			if _, err := m.execute(ctx, run, &loopState{})(inv); !domain.IsCode(err, domain.CodeAuthDenied) {
				t.Fatalf("child execute error = %v, want auth denied", err)
			}
		})
	}
}

func TestDelegatedChildCannotDispatchBrowserNavigateWithSessionGrant(t *testing.T) {
	ctx := context.Background()
	navArgs := json.RawMessage(`{"url":"https://example.com/"}`)
	mock := mockAgentDelegate(`{"goal":"open the browser"}`,
		toolResp(domain.ToolCall{ProviderCallID: "navigate", Name: tools.BrowserNavigateName, Arguments: navArgs}),
		textOnly("child done"),
	)
	m, db, _ := testManager(t, mock)
	registerPlanFakeBrowser(t, m)
	session, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	saveBrowserSessionGrants(t, ctx, db, session.ID)
	parent, err := m.RunMessage(ctx, session.ID, "delegate a browser attempt")
	if err != nil || parent.Status != domain.RunCompleted {
		t.Fatalf("parent run = %+v, err = %v", parent, err)
	}
	child := delegateChildRun(t, db, parent)
	batches, err := db.LoadBatches(ctx, child.ID)
	if err != nil || len(batches) != 1 || len(batches[0].Invocations) != 1 {
		t.Fatalf("child batches = %+v, err = %v", batches, err)
	}
	inv := batches[0].Invocations[0]
	if inv.Name != tools.BrowserNavigateName || inv.Status != domain.InvDenied || inv.Dispatched {
		t.Fatalf("child browser invocation = %+v", inv)
	}
	rootAuth, err := m.Broker.Authorize(ctx, tools.Request{
		RunID: parent.ID, SessionID: session.ID, Tool: tools.BrowserNavigateName, Args: navArgs, Now: m.now(),
	})
	if err != nil || !rootAuth.OK {
		t.Fatalf("root session browser grant did not authorize: %+v, err = %v", rootAuth, err)
	}
	childAuth, err := m.Broker.Authorize(ctx, tools.Request{
		RunID: child.ID, SessionID: session.ID, ChildRun: true, Tool: tools.BrowserNavigateName, Args: navArgs, Now: m.now(),
	})
	if err != nil || childAuth.OK || childAuth.Error == nil || childAuth.Error.Code != domain.CodeAuthDenied {
		t.Fatalf("child broker authorization = %+v, err = %v", childAuth, err)
	}
}

func TestDelegatedChildNestedToolsRejectBrowserTargets(t *testing.T) {
	ctx := context.Background()
	pollArgs := json.RawMessage(`{"target_tool":"browser_navigate","target_args":{"url":"https://example.com/"},"until":{},"max_attempts":1}`)
	programArgs := json.RawMessage(`{"script":"def main():\n  return 1\n","allow":["browser_navigate"],"confirm_side_effects":["browser_navigate"]}`)
	mock := mockAgentDelegate(`{"goal":"try nested browser access","agent":"custom"}`,
		toolResp(
			domain.ToolCall{ProviderCallID: "poll", Name: domain.ToolPoll, Arguments: pollArgs},
			domain.ToolCall{ProviderCallID: "program", Name: domain.ToolExecuteProgram, Arguments: programArgs},
		),
		textOnly("child done"),
	)
	m, db, workspace := testManager(t, mock)
	writeDelegateDefinition(t, workspace, "custom", "tools: [poll_tool, execute_program]\n", "")
	registerPlanFakeBrowser(t, m)
	session, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	saveBrowserSessionGrants(t, ctx, db, session.ID)
	parent, err := m.RunMessage(ctx, session.ID, "delegate nested browser attempts")
	if err != nil || parent.Status != domain.RunCompleted {
		t.Fatalf("parent run = %+v, err = %v", parent, err)
	}
	child := delegateChildRun(t, db, parent)
	batches, err := db.LoadBatches(ctx, child.ID)
	if err != nil || len(batches) != 1 || len(batches[0].Invocations) != 2 {
		t.Fatalf("child batches = %+v, err = %v", batches, err)
	}
	poll, program := batches[0].Invocations[0], batches[0].Invocations[1]
	if poll.Status != domain.InvFailed || poll.Result == nil || !domain.IsCode(poll.Result.Error, domain.CodeAuthDenied) {
		t.Fatalf("nested poll invocation = %+v", poll)
	}
	if program.Status != domain.InvFailed || program.Result == nil || !domain.IsCode(program.Result.Error, domain.CodeScriptPolicy) || !strings.Contains(program.Result.Error.Message, "only available to the root run") {
		t.Fatalf("nested program invocation = %+v", program)
	}
}

func TestChildNestedToolsRejectBrowserTargets(t *testing.T) {
	m, _, _ := testManager(t, &mockprovider.Mock{})
	registerPlanFakeBrowser(t, m)
	run := storage.Run{ID: "run_child", ParentRunID: "run_parent", SessionID: "ses_child"}
	ctx := context.WithValue(context.Background(), runKey, run.ID)
	ctx = context.WithValue(ctx, sessionKey, run.SessionID)
	ctx = context.WithValue(ctx, policyContextKey{}, policyContext{run: run, st: &loopState{}})
	for _, tool := range []string{tools.BrowserNavigateName, tools.BrowserScreenshotName} {
		t.Run(tool, func(t *testing.T) {
			pollArgs := json.RawMessage(must(t, map[string]any{
				"target_tool": tool, "target_args": map[string]any{}, "until": map[string]any{}, "max_attempts": 1,
			}))
			if _, err := m.executePoll(ctx, pollArgs); !domain.IsCode(err, domain.CodeAuthDenied) {
				t.Fatalf("poll error = %v, want auth denied", err)
			}
			programArgs := json.RawMessage(must(t, map[string]any{
				"script": "def main():\n  return 1\n", "allow": []string{tool}, "confirm_side_effects": []string{tool},
			}))
			_, err := m.executeProgram(ctx, programArgs)
			if !domain.IsCode(err, domain.CodeScriptPolicy) {
				t.Fatalf("program error = %v, want script policy", err)
			}
			if !strings.Contains(err.Error(), "only available to the root run") {
				t.Fatalf("program error = %v, want root-only message", err)
			}
		})
	}
}

func TestGrantCoversSessionBrowserGrantsOnlyForRoot(t *testing.T) {
	grants := []domain.Grant{
		{Tool: tools.BrowserNavigateName, SessionID: "ses", State: "active"},
		{Tool: tools.BrowserScreenshotName, SessionID: "ses", State: "active"},
		{Tool: "read_file", SessionID: "ses", State: "active"},
	}
	for _, tool := range []string{tools.BrowserNavigateName, tools.BrowserScreenshotName} {
		if grantCovers(grants, tool, true) {
			t.Fatalf("child script grant coverage included session grant for %s", tool)
		}
		if !grantCovers(grants, tool, false) {
			t.Fatalf("root script grant coverage excluded session grant for %s", tool)
		}
	}
	if !grantCovers(grants, "read_file", true) {
		t.Fatal("child script grant coverage excluded another tool's session grant")
	}
}
