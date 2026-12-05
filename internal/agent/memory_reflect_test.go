package agent

import (
	"context"
	"encoding/json"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/internal/storage/sqlite"
	"github.com/BrianOGG/cloud-harness/internal/tools"
)

func TestSaveMemoryToolCrossProjectAndSecretFilter(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "mem.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	wsA := t.TempDir()
	wsB := t.TempDir()

	mockA := &mockprovider.Mock{
		Responses: []domain.ModelResponse{
			toolResp(
				domain.ToolCall{
					ProviderCallID: "m1",
					Name:           domain.ToolSaveMemory,
					Arguments:      json.RawMessage(`{"op":"add","scope":"global","kind":"constraint","content":"回复始终用简洁中文，并在最后给可点击链接","pinned":true}`),
				},
				domain.ToolCall{
					ProviderCallID: "m2",
					Name:           domain.ToolSaveMemory,
					Arguments:      json.RawMessage(`{"op":"add","scope":"project","kind":"fact","content":"Project A API listens on 19447"}`),
				},
				domain.ToolCall{
					ProviderCallID: "m3",
					Name:           domain.ToolSaveMemory,
					Arguments:      json.RawMessage(`{"op":"add","scope":"global","kind":"fact","content":"my key is sk-1234567890abcdefghij123456"}`),
				},
			),
			textOnly("已记住你的跨项目偏好和当前项目端口。"),
		},
	}

	mgrA := &Manager{
		Store: db, Provider: mockA, Broker: tools.NewBroker(db, db), Workspace: wsA,
		OwnerID: "test-a", DisableRepoMap: true, DisableSnapshots: true, SkipPlanner: true,
	}
	sesA, err := mgrA.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	runA, err := mgrA.RunMessage(ctx, sesA.ID, "记住我以后的全局风格和当前项目端口")
	if err != nil || runA.Status != domain.RunCompleted {
		t.Fatalf("runA=%+v err=%v", runA, err)
	}

	// Secret memory call must have been rejected, while global + project memories succeeded.
	globals, err := db.ListScopedMemories(ctx, storage.MemoryScopeGlobal, "", 20)
	if err != nil || len(globals) != 1 || !globals[0].Pinned || !strings.Contains(globals[0].Content, "简洁中文") {
		t.Fatalf("expected 1 pinned global memory without secret, got %+v err=%v", globals, err)
	}

	// Start a brand-new session in Project B (completely different workspace/project!).
	mockB := &mockprovider.Mock{
		Responses: []domain.ModelResponse{textOnly("Project B ready.")},
	}
	mgrB := &Manager{
		Store: db, Provider: mockB, Broker: tools.NewBroker(db, db), Workspace: wsB,
		OwnerID: "test-b", DisableRepoMap: true, DisableSnapshots: true, SkipPlanner: true,
	}
	sesB, err := mgrB.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	runB, err := mgrB.RunMessage(ctx, sesB.ID, "在项目 B 里帮我写文档")
	if err != nil || runB.Status != domain.RunCompleted {
		t.Fatalf("runB=%+v err=%v", runB, err)
	}

	// Project B's prompt MUST automatically receive the Global habit learned in Project A,
	// and MUST NOT receive Project A's private project memory!
	reqText := messageText(mockB.Requests[0].Messages)
	if !strings.Contains(reqText, "简洁中文") {
		t.Fatalf("global memory from Project A was not injected into Project B:\n%s", reqText)
	}
	if strings.Contains(reqText, "Project A API listens on 19447") {
		t.Fatalf("Project A memory leaked into Project B:\n%s", reqText)
	}

	// Hit count on the global memory should have been incremented by Project B's injection.
	globalsAfter, err := db.ListScopedMemories(ctx, storage.MemoryScopeGlobal, "", 20)
	if err != nil || len(globalsAfter) != 1 || globalsAfter[0].HitCount != 1 {
		t.Fatalf("expected hit_count=1 after Project B injection, got %+v err=%v", globalsAfter, err)
	}
}

func TestAsyncMemoryReflectionAddUpdateDeleteAndSecretBlock(t *testing.T) {
	ctx := context.Background()
	mock := &mockprovider.Mock{
		Responses: []domain.ModelResponse{
			textOnly("好的，以后我都用 pnpm，并且避免提交代码。"),
			textOnly("明白，改为使用 bun 并删除旧限制。"),
		},
	}
	m, db, _ := testManager(t, mock)
	m.SkipPlanner, m.DisableRepoMap, m.DisableSnapshots = true, true, true

	// Pre-seed an existing global preference that Turn 2 will UPDATE and one that Turn 2 will DELETE.
	oldPref, err := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{
		Scope: storage.MemoryScopeGlobal, Kind: storage.MemoryKindPreference, Content: "前端默认用 npm",
	})
	if err != nil {
		t.Fatal(err)
	}
	obsolete, err := db.SaveScopedMemory(ctx, storage.SaveMemoryInput{
		Scope: storage.MemoryScopeGlobal, Kind: storage.MemoryKindConstraint, Content: "旧约束：输出全英文",
	})
	if err != nil {
		t.Fatal(err)
	}

	reflector := &mockprovider.Mock{
		Responses: []domain.ModelResponse{
			// Turn 1 reflection: ADD global constraint + blocked secret ADD
			textOnly(`{"operations":[
				{"op":"ADD","scope":"global","kind":"constraint","content":"未经要求不要自动 git commit","pinned":true},
				{"op":"ADD","scope":"global","kind":"fact","content":"api_key=sk-secret1234567890abcdef12345"}
			]}`),
			// Turn 2 reflection: UPDATE oldPref + DELETE obsolete
			textOnly(`{"operations":[
				{"op":"UPDATE","scope":"global","id":"` + oldPref.ID + `","kind":"preference","content":"前端默认改用 bun"},
				{"op":"DELETE","scope":"global","id":"` + obsolete.ID + `"}
			]}`),
		},
	}
	m.Reflector = reflector

	ses, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.RunMessage(ctx, ses.ID, "记住以后未经我同意不要 git commit，前端尽量统一规范"); err != nil {
		t.Fatal(err)
	}
	m.WaitMemoryReflection()

	if _, err := m.RunMessage(ctx, ses.ID, "以后前端包管理器改用 bun，不用全英文输出了"); err != nil {
		t.Fatal(err)
	}
	m.WaitMemoryReflection()

	globals, err := db.ListScopedMemories(ctx, storage.MemoryScopeGlobal, "", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(globals) != 2 {
		t.Fatalf("expected 2 global memories after ADD/UPDATE/DELETE (secret dropped), got %+v", globals)
	}
	byID := map[string]storage.ProjectMemory{}
	for _, g := range globals {
		byID[g.ID] = g
		if strings.Contains(g.Content, "sk-secret") {
			t.Fatalf("secret leaked into durable memory: %+v", g)
		}
	}
	if got := byID[oldPref.ID]; got.Content != "前端默认改用 bun" {
		t.Fatalf("expected oldPref updated, got %+v", got)
	}
	if _, exists := byID[obsolete.ID]; exists {
		t.Fatalf("expected obsolete memory deleted, still present: %+v", byID[obsolete.ID])
	}
}

func TestRetrieveHistoryCrossSessionProjectAndAllScope(t *testing.T) {
	ctx := context.Background()
	mock := &mockprovider.Mock{
		Responses: []domain.ModelResponse{
			textOnly("noted architecture marker ARCH_TOKEN_9876"),
			toolResp(domain.ToolCall{
				ProviderCallID: "h1",
				Name:           domain.ToolRetrieveHistory,
				Arguments:      json.RawMessage(`{"query":"ARCH_TOKEN_9876","scope":"project"}`),
			}),
			textOnly("found prior session decision"),
		},
	}
	m, _, _ := testManager(t, mock)
	m.SkipPlanner, m.DisableRepoMap, m.DisableSnapshots = true, true, true

	ses1, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.RunMessage(ctx, ses1.ID, "record ARCH_TOKEN_9876 for deployment"); err != nil {
		t.Fatal(err)
	}

	// Second session in the SAME project searches with scope="project".
	ses2, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	run2, err := m.RunMessage(ctx, ses2.ID, "find what we wrote about ARCH_TOKEN_9876 earlier")
	if err != nil || run2.Status != domain.RunCompleted {
		t.Fatalf("run2=%+v err=%v", run2, err)
	}

	// Second request in run2 carries the tool output from retrieve_history(scope="project").
	if len(mock.Requests) < 3 {
		t.Fatalf("expected at least 3 model requests, got %d", len(mock.Requests))
	}
	toolReply := messageText(mock.Requests[2].Messages)
	if !strings.Contains(toolReply, "ARCH_TOKEN_9876") || !strings.Contains(toolReply, ses1.ID) {
		t.Fatalf("cross-session project history hit missing from tool reply:\n%s", toolReply)
	}
}
