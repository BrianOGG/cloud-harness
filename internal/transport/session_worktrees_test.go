package transport

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/agent"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/security"
	"github.com/BrianOGG/cloud-harness/internal/snapshot"
	"github.com/BrianOGG/cloud-harness/internal/storage/sqlite"
	"github.com/BrianOGG/cloud-harness/internal/tools"
	"github.com/BrianOGG/cloud-harness/internal/worktree"
)

func sessionAPI(t *testing.T, testGate func(context.Context, string) error) (*agent.Manager, http.Handler, string) {
	t.Helper()
	m, _ := newServer(t)
	m.Workspace = t.TempDir()
	changesGit(t, m.Workspace, "init", "-q", "--template=")
	changesGit(t, m.Workspace, "-c", "user.name=Test", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-qm", "base")
	h := (&Server{Manager: m, WorktreeMerge: worktree.MergeOptions{Test: testGate}}).Handler()
	response := modelConfigRequest(t, h, "POST", "/v1/sessions?workspace_mode=isolated", nil, 201, "")
	var reply struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &reply); err != nil || reply.ID == "" {
		t.Fatal(response.Body.String())
	}
	return m, h, reply.ID
}

func getSessionTree(t *testing.T, h http.Handler, id string) sessionWorkspaceView {
	t.Helper()
	rec := modelConfigRequest(t, h, "GET", "/v1/sessions/"+id+"/worktree", nil, 200, "")
	var view sessionWorkspaceView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	return view
}

func TestIsolatedProjectFilesHonorParentPolicy(t *testing.T) {
	config := t.TempDir()
	t.Setenv("CLOUD_HARNESS_CONFIG", filepath.Join(config, "config.json"))
	m, h, id := sessionAPI(t, nil)
	checkout := getSessionTree(t, h, id).Path
	sessions := readComposerResponse[[]sessionView](t, modelConfigRequest(t, h, "GET", "/v1/sessions", nil, 200, ""))
	if !slices.ContainsFunc(sessions, func(row sessionView) bool {
		return row.ID == id && row.Isolated && row.Workspace == checkout && row.ProjectWorkspace == m.Workspace
	}) {
		t.Fatalf("expected separate project and checkout paths, got %+v", sessions)
	}
	write := func(root, path, content string) {
		t.Helper()
		path = filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	parentPolicy := `{"rules":[
		{"tool":"read_file","path_glob":"private.txt","effect":"deny"},
		{"tool":"read_file","path_glob":"ask.txt","effect":"ask"},
		{"tool":"list_files","path_glob":"restricted","effect":"deny"}
	]}`
	write(m.Workspace, ".cloud-harness/policy.json", parentPolicy)
	if err := security.TrustContent(m.Workspace, config, map[string][]byte{security.TrustPolicyFile: []byte(parentPolicy)}, time.Now()); err != nil {
		t.Fatal(err)
	}
	write(m.Workspace, "parent-only.txt", "shared")
	write(checkout, ".cloud-harness/policy.json", `{"rules":[{"tool":"read_file","path_glob":"visible.txt","effect":"deny"}]}`)
	for _, name := range []string{"private.txt", "ask.txt", "restricted/note.txt", "visible.txt"} {
		write(checkout, name, "checkout")
	}
	rec := modelConfigRequest(t, h, "GET", "/v1/project-files?session_id="+id+"&q=.txt", nil, 200, "")
	files := readComposerResponse[tools.ProjectFiles](t, rec)
	if !slices.Equal(files.Files, []string{"visible.txt"}) {
		t.Fatalf("unexpected files under parent policy: %v", files.Files)
	}
	// Directly submitting a reference must use the same parent read rules.
	for _, name := range []string{"private.txt", "ask.txt"} {
		modelConfigRequest(t, h, "POST", "/v1/sessions/"+id+"/runs", map[string]any{"files": []string{name}}, 403, "")
	}
	m.Broker = tools.NewBroker(m.Store, m.Store)
	rec = modelConfigRequest(t, h, "POST", "/v1/sessions/"+id+"/runs?wait=1", map[string]any{"files": []string{"visible.txt"}}, 201, "")
	if run := readComposerResponse[view](t, rec); run.Status != domain.RunCompleted || run.Budget.UsedToolCalls != 1 {
		t.Fatalf("allowed checkout reference did not complete: %+v", run)
	}
}

func TestSessionWorktreeReviewedBindingAndDiscard(t *testing.T) {
	m, h, id := sessionAPI(t, nil)
	ctx := t.Context()
	view := getSessionTree(t, h, id)
	if view.Mode != "isolated" || view.State != "ready" || view.Branch != "cloud-harness/"+id || view.BaseSHA == "" {
		t.Fatalf("new worktree: %+v", view)
	}
	base := "/v1/sessions/" + id + "/worktree"
	first, err := m.RunMessage(ctx, id, "first")
	if err != nil {
		t.Fatal(err)
	}
	db := m.Store.(*sqlite.DB)
	ss, err := snapshot.Open(view.Path, db)
	if err != nil {
		t.Fatal(err)
	}
	f := changesFixture{t: t, h: h, m: m, db: db, run: first, path: view.Path, snap: ss}
	f.before = f.capture("pre")
	f.write("review.txt", "change\n")
	f.after = f.capture("post")
	files := modelConfigRequest(t, h, "GET", "/v1/project-files?q=review.txt&session_id="+id, nil, 200, "")
	if !strings.Contains(files.Body.String(), "review.txt") {
		t.Fatal("session file omitted:", files.Body.String())
	}
	sharedFiles := modelConfigRequest(t, h, "GET", "/v1/project-files?q=review.txt", nil, 200, "")
	if strings.Contains(sharedFiles.Body.String(), "review.txt") {
		t.Fatal("isolated file exposed in shared listing")
	}
	var changes review
	reply := modelConfigRequest(t, h, "GET", f.base(), nil, 200, "")
	if err := json.Unmarshal(reply.Body.Bytes(), &changes); err != nil || changes.RevisionUnavailable != "" {
		t.Fatal("persistent checkout rejected revision", changes.RevisionUnavailable, err)
	}
	modelConfigRequest(t, h, "GET", base+"/diff", nil, 200, "")
	if !strings.Contains(f.diff("review.txt", 200), "change") {
		t.Fatal("missing reviewed diff")
	}
	modelConfigRequest(t, h, "POST", base, map[string]any{"action": "retain"}, 200, "")
	if getSessionTree(t, h, id).State != "retained" {
		t.Fatal("checkout was not retained")
	}
	second, err := m.RunMessage(ctx, id, "continue after retain")
	if err != nil || second.WorktreePath != first.WorktreePath {
		t.Fatalf("retained turn: %+v %v", second, err)
	}
	// The second turn shares the checkout, never the first turn’s reviewed pair.
	f.run = second
	f.diff("review.txt", 409)
	f.run = first
	unlock, err := worktree.LockCheckout(view.Path, true)
	if err != nil {
		t.Fatal(err)
	}
	modelConfigRequest(t, h, "POST", base, map[string]any{"action": "discard", "confirm": true}, 409, "")
	f.restore("review.txt", true, 409)
	unlock()
	f.restore("review.txt", true, 200)
	if _, err := os.Stat(filepath.Join(m.Workspace, "review.txt")); !os.IsNotExist(err) {
		t.Fatal("restore affected main checkout")
	}
	// A waiting run is busy even with no in-process executor holding a lock.
	wait := second
	wait.ID = "run_waiting"
	wait.Status = domain.RunWaiting
	wait.WaitReason = domain.WaitUser
	if err := m.Store.CreateRun(ctx, wait); err != nil {
		t.Fatal(err)
	}
	if !getSessionTree(t, h, id).Active {
		t.Fatal("waiting session reported idle")
	}
	modelConfigRequest(t, h, "POST", base, map[string]any{"action": "discard", "confirm": true}, 409, "")
	if _, err := m.Cancel(ctx, wait.ID); err != nil {
		t.Fatal(err)
	}
	modelConfigRequest(t, h, "POST", base, map[string]any{"action": "discard"}, 400, "")
	modelConfigRequest(t, h, "POST", base, map[string]any{"action": "discard", "confirm": true}, 200, "")
	if got := getSessionTree(t, h, id); got.State != "discarded" || got.CleanupPending {
		t.Fatalf("discard: %+v", got)
	}
	if _, err := os.Stat(view.Path); !os.IsNotExist(err) {
		t.Fatal("discard did not remove checkout")
	}
	f.diff("review.txt", 409)
	if _, err := m.RunMessage(ctx, id, "recreate"); !domain.IsCode(err, domain.CodeConflict) {
		t.Fatalf("closed checkout reopened: %v", err)
	}
}

func TestSessionWorktreeGatedMergeAndMainActivity(t *testing.T) {
	var gates []string
	shouldFail := true
	m, h, id := sessionAPI(t, func(_ context.Context, path string) error {
		gates = append(gates, path)
		if shouldFail {
			return errors.New("test fixture failed")
		}
		return nil
	})
	view := getSessionTree(t, h, id)
	if err := os.WriteFile(filepath.Join(view.Path, "merged.txt"), []byte("merged\n"), 0644); err != nil {
		t.Fatal(err)
	}
	base := "/v1/sessions/" + id + "/worktree"
	body := map[string]any{"action": "merge", "confirm": true}
	modelConfigRequest(t, h, "POST", base, map[string]any{"action": "merge"}, 400, "")
	unlock, err := worktree.LockCheckout(m.Workspace, false)
	if err != nil {
		t.Fatal(err)
	}
	modelConfigRequest(t, h, "POST", base, body, 409, "")
	unlock()
	shared, err := m.CreateSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	run, err := m.RunMessage(t.Context(), shared.ID, "shared")
	if err != nil {
		t.Fatal(err)
	}
	wait := run
	wait.ID = "run_shared_wait"
	wait.Status, wait.WaitReason = domain.RunWaiting, domain.WaitUser
	wait.CreatedAt, wait.UpdatedAt = time.Now(), time.Now()
	if err := m.Store.CreateRun(t.Context(), wait); err != nil {
		t.Fatal(err)
	}
	modelConfigRequest(t, h, "POST", base, body, 409, "")
	if _, err := m.Cancel(t.Context(), wait.ID); err != nil {
		t.Fatal(err)
	}
	if len(gates) != 0 {
		t.Fatal("merge began before activity checks")
	}
	modelConfigRequest(t, h, "POST", base, body, 409, "")
	failed := getSessionTree(t, h, id)
	if failed.State != "ready" || failed.TestResult != "合并测试失败" || len(gates) != 1 || gates[0] != view.Path {
		t.Fatalf("failed gate: %+v %v", failed, gates)
	}
	if _, err := os.Stat(filepath.Join(m.Workspace, "merged.txt")); !os.IsNotExist(err) {
		t.Fatal("failed gate modified main")
	}
	shouldFail = false
	modelConfigRequest(t, h, "POST", base, body, 200, "")
	merged := getSessionTree(t, h, id)
	if merged.State != "merged" || merged.TestResult != "合并测试通过" || merged.CleanupPending || len(gates) != 3 || !strings.HasPrefix(filepath.Base(gates[2]), ".merge-gate-") {
		t.Fatalf("merged: %+v %v", merged, gates)
	}
	data, err := os.ReadFile(filepath.Join(m.Workspace, "merged.txt"))
	if err != nil || string(data) != "merged\n" {
		t.Fatalf("main merge: %q %v", data, err)
	}
}

// The no-option API still respects a CLI server's per-run setting.
func TestSessionWorktreeServerDefault(t *testing.T) {
	m, h, id := sessionAPI(t, nil)
	m.Worktree = true
	shared, err := m.CreateSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if got := getSessionTree(t, h, shared.ID); got.Mode != "per_run" {
		t.Fatalf("CLI mode lost: %+v", got)
	}
	if got := getSessionTree(t, h, id); got.Mode != "isolated" {
		t.Fatalf("session mode lost: %+v", got)
	}
}

func TestIsolatedSessionFilesThroughWorkspaceAlias(t *testing.T) {
	m, _ := newServer(t)
	real := t.TempDir()
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(real, alias); err != nil {
		t.Fatal(err)
	}
	m.Workspace = alias
	changesGit(t, real, "init", "-q", "--template=")
	changesGit(t, real, "-c", "user.name=Test", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-qm", "base")
	h := (&Server{Manager: m}).Handler()
	response := modelConfigRequest(t, h, "POST", "/v1/sessions?workspace_mode=isolated", nil, 201, "")
	var reply struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &reply); err != nil || reply.ID == "" {
		t.Fatal(response.Body.String())
	}
	modelConfigRequest(t, h, "GET", "/v1/workspace-files/tree?session_id="+reply.ID, nil, 200, "")
}
