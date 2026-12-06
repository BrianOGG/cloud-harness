package agent

import (
	"context"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	contextpkg "github.com/BrianOGG/cloud-harness/internal/context"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/provider"
)

type repoMapMutatingProvider struct {
	inner *mockprovider.Mock
	path  string
	calls int
}

func (p *repoMapMutatingProvider) Name() string { return p.inner.Name() }

func (p *repoMapMutatingProvider) SupportsImages() bool { return true }

func (p *repoMapMutatingProvider) Complete(ctx context.Context, req provider.Request) (domain.ModelResponse, error) {
	resp, err := p.inner.Complete(ctx, req)
	p.calls++
	if p.calls == 1 {
		if writeErr := os.WriteFile(p.path, []byte("package sample\nfunc NewSymbol() {}\n"), 0o644); writeErr != nil {
			return domain.ModelResponse{}, writeErr
		}
	}
	return resp, err
}

func TestRepoMapStaysStableWithinRunAndRefreshesNextTurn(t *testing.T) {
	ctx := context.Background()
	mock := &mockprovider.Mock{Responses: []domain.ModelResponse{
		toolResp(domain.ToolCall{ProviderCallID: "read", Name: "read_file", Arguments: []byte(`{"path":"main.go"}`)}),
		textOnly("done-turn-1"),
		textOnly("done-turn-2"),
		textOnly("done-turn-3"),
	}}
	m, _, root := testManager(t, mock)
	m.DisableSnapshots = true
	m.SkipPlanner = true
	path := filepath.Join(root, "main.go")
	if err := os.WriteFile(path, []byte("package sample\nfunc OldSymbol() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m.Provider = &repoMapMutatingProvider{inner: mock, path: path}
	session, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	run, err := m.RunMessage(ctx, session.ID, "read the file")
	if err != nil || run.Status != domain.RunCompleted {
		t.Fatalf("run=%+v err=%v", run, err)
	}
	if len(mock.Requests) != 2 {
		t.Fatalf("requests=%d, want 2", len(mock.Requests))
	}
	first := repoMapMessage(t, mock.Requests[0].Messages)
	second := repoMapMessage(t, mock.Requests[1].Messages)
	if !strings.Contains(first, "func:OldSymbol") || strings.Contains(first, "lines=") {
		t.Fatalf("first request has wrong map: %s", first)
	}
	if second != first {
		t.Fatalf("Repo-Map mutated mid-run and broke prompt cache:\nfirst:\n%s\nsecond:\n%s", first, second)
	}
	// Turn 2 scans fresh workspace symbols once at turn start.
	run2, err := m.RunMessage(ctx, session.ID, "second turn")
	if err != nil || run2.Status != domain.RunCompleted {
		t.Fatalf("run2=%+v err=%v", run2, err)
	}
	third := repoMapMessage(t, mock.Requests[2].Messages)
	if !strings.Contains(third, "func:NewSymbol") || strings.Contains(third, "func:OldSymbol") {
		t.Fatalf("next turn did not refresh Repo-Map: %s", third)
	}
	// Editing only body lines without changing symbols keeps Turn 3's Repo-Map byte-identical.
	if err := os.WriteFile(path, []byte("package sample\n\n// extra comment line 1\n// extra comment line 2\nfunc NewSymbol() {\n\t_ = 42\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run3, err := m.RunMessage(ctx, session.ID, "third turn")
	if err != nil || run3.Status != domain.RunCompleted {
		t.Fatalf("run3=%+v err=%v", run3, err)
	}
	fourth := repoMapMessage(t, mock.Requests[3].Messages)
	if fourth != third {
		t.Fatalf("line-count-only edit changed Repo-Map across turns:\nthird:\n%s\nfourth:\n%s", third, fourth)
	}
	for i, req := range mock.Requests {
		if len(req.Prefix) != 2 || strings.Contains(req.Prefix[0].Content+req.Prefix[1].Content, "Repo-Map:") {
			t.Fatalf("request %d put Repo-Map in stable prefix: %+v", i, req.Prefix)
		}
	}
}

func TestRepoMapPreservesImagesInDynamicMessages(t *testing.T) {
	ctx := context.Background()
	mock := &mockprovider.Mock{}
	m, _, root := testManager(t, mock)
	m.DisableSnapshots = true
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\nfunc Main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	images := writeAgentImage(t, root)
	session, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	run, err := m.RunMessageWithImages(ctx, session.ID, "look at this", images)
	if err != nil || run.Status != domain.RunCompleted {
		t.Fatalf("run=%+v err=%v", run, err)
	}
	if len(mock.Requests) != 1 {
		t.Fatalf("requests=%d", len(mock.Requests))
	}
	assertAgentImage(t, mock.Requests[0], images[0])
	if repoMapMessage(t, mock.Requests[0].Messages) == "" {
		t.Fatal("Repo-Map missing from request with image input")
	}
}

func TestRepoMapDisabledAndEmptyWorkspace(t *testing.T) {
	isolateRuleConfig(t)
	for _, tc := range []struct {
		name       string
		disable    bool
		withSource bool
	}{
		{name: "disabled", disable: true, withSource: true},
		{name: "empty map", withSource: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			mock := &mockprovider.Mock{}
			m, db, root := testManager(t, mock)
			m.DisableSnapshots = true
			m.DisableRepoMap = tc.disable
			if tc.withSource {
				if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\nfunc Main() {}\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			session, err := m.CreateSession(ctx)
			if err != nil {
				t.Fatal(err)
			}
			run, err := m.RunMessage(ctx, session.ID, "hello")
			if err != nil || run.Status != domain.RunCompleted {
				t.Fatalf("run=%+v err=%v", run, err)
			}
			if len(mock.Requests) != 1 {
				t.Fatalf("requests=%d", len(mock.Requests))
			}
			if strings.Contains(messageText(mock.Requests[0].Messages), "Repo-Map:") {
				t.Fatal("Repo-Map unexpectedly injected")
			}
			if tc.disable {
				want := []provider.Message{
					{Role: "system", Content: sessionSystem("ask", "")},
					{Role: "system", Content: toolDigest("ask")},
					{Role: "user", Content: "hello", TimeTag: contextpkg.FormatMessageTimeTag(run.CreatedAt, time.Time{})},
				}
				if !reflect.DeepEqual(mock.Requests[0].Messages, want) {
					t.Fatalf("disabled Repo-Map changed the pre-feature request: got=%+v want=%+v", mock.Requests[0].Messages, want)
				}
			}
			events, err := db.ListEvents(ctx, run.ID, 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, event := range events {
				if strings.HasPrefix(event.Type, "repomap.") {
					t.Fatalf("unexpected Repo-Map diagnostic in %s case: %+v", tc.name, event)
				}
			}
		})
	}
}

func TestRepoMapScanFailureIsDiagnosticAndDoesNotFailRun(t *testing.T) {
	ctx := context.Background()
	mock := &mockprovider.Mock{}
	m, db, root := testManager(t, mock)
	m.DisableSnapshots = true
	m.Workspace = filepath.Join(root, "missing")
	session, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	run, err := m.RunMessage(ctx, session.ID, "hello")
	if err != nil || run.Status != domain.RunCompleted {
		t.Fatalf("run=%+v err=%v", run, err)
	}
	if len(mock.Requests) != 1 || strings.Contains(messageText(mock.Requests[0].Messages), "Repo-Map:") {
		t.Fatalf("failed map was not skipped: requests=%+v", mock.Requests)
	}
	events, err := db.ListEvents(ctx, run.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if event.Type == "repomap.skipped" && len(event.Payload) > 0 {
			return
		}
	}
	t.Fatalf("missing Repo-Map scan diagnostic: %+v", events)
}

func repoMapMessage(t *testing.T, messages []provider.Message) string {
	t.Helper()
	for _, message := range messages {
		if message.Role == "system" && strings.HasPrefix(message.Content, "Repo-Map:\n") {
			return message.Content
		}
	}
	t.Fatalf("request has no Repo-Map section: %+v", messages)
	return ""
}
