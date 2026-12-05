package transport

import (
	"encoding/json"
	"fmt"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/agent"

	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func awaitTask(t *testing.T, m *agent.Manager, id string) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for m.Executing(id) {
		if time.Now().After(deadline) {
			t.Fatal("run did not settle")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestScheduledSkillUsesSessionSettingsAndShutdown(t *testing.T) {
	t.Setenv("CLOUD_HARNESS_CONFIG", filepath.Join(t.TempDir(), "config.json"))
	m, _ := newServer(t)
	m.Workspace, m.SkipPlanner = t.TempDir(), true
	installSkill(t, m.Workspace, "review", "summary", "review instructions")
	start := time.Now().UTC().Add(time.Hour)
	var clock atomic.Int64
	clock.Store(start.UnixMilli())
	srv := &Server{Manager: m, Token: approvalTestToken, Now: func() time.Time { return time.UnixMilli(clock.Load()) }}
	h := srv.Handler()
	path := "/v1/tasks/schedules"
	post := func(skill string, minutes, want int) *storage.SkillSchedule {
		t.Helper()
		rec := modelConfigRequest(t, h, "POST", path, map[string]any{"skill": skill, "minutes": minutes, "prompt": "检查文档"}, want, "")
		var item storage.SkillSchedule
		if want == 201 {
			if err := json.Unmarshal(rec.Body.Bytes(), &item); err != nil {
				t.Fatal(err)
			}
		}
		return &item
	}
	post("missing", 1, 400)
	post("review", 0, 400)
	sched := post("review", 1, 201)
	modelConfigRequest(t, h, "POST", path+"/"+sched.ID+"/configure", map[string]any{"skill": "review", "minutes": 1, "prompt": "检查文档并校对"}, 204, "")
	prefs, err := m.Store.GetSessionPreferences(t.Context(), sched.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	prefs.ApprovalMode = "safe"
	if err = m.Store.SaveSessionPreferences(t.Context(), prefs); err != nil {
		t.Fatal(err)
	}
	tick := func() {
		t.Helper()
		if err := srv.dispatchDue(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	tick()
	clock.Add(int64(time.Minute / time.Millisecond))
	tick()
	tick()
	runs, err := m.Store.ListRuns(t.Context(), sched.SessionID)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs=%+v %v", runs, err)
	}
	awaitTask(t, m, runs[0].ID)
	rec := modelConfigRequest(t, h, "GET", "/v1/tasks/inbox", nil, 200, "")
	if !strings.Contains(rec.Body.String(), runs[0].ID) || !strings.Contains(rec.Body.String(), "COMPLETED") {
		t.Fatal(rec.Body.String())
	}
	rec = modelConfigRequest(t, h, "GET", "/v1/runs/"+runs[0].ID, nil, 200, "")
	if !strings.Contains(rec.Body.String(), `"approval_mode":"safe"`) {
		t.Fatal(rec.Body.String())
	}
	requests := m.Provider.(*mockprovider.Mock).Requests
	input := requests[len(requests)-1].Messages
	if !strings.Contains(input[len(input)-1].Content, "review instructions") || !strings.Contains(input[len(input)-1].Content, "检查文档并校对") {
		t.Fatal("skill was not invoked")
	}
	modelConfigRequest(t, h, "PUT", path+"/"+sched.ID, map[string]any{"paused": true}, 204, "")
	clock.Add(2 * int64(time.Minute/time.Millisecond))
	tick()
	modelConfigRequest(t, h, "PUT", path+"/"+sched.ID, map[string]any{"paused": false}, 204, "")
	if err = m.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	clock.Add(int64(time.Minute / time.Millisecond))
	tick()
	tick()
	rec = modelConfigRequest(t, h, "GET", "/v1/tasks/inbox", nil, 200, "")
	if strings.Count(rec.Body.String(), "START_FAILED") != 1 {
		t.Fatal(rec.Body.String())
	}
	runs, _ = m.Store.ListRuns(t.Context(), sched.SessionID)
	if len(runs) != 1 {
		t.Fatal("shutdown admitted a run")
	}
}

type githubFixture func(*http.Request) (*http.Response, error)

func (f githubFixture) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestGitHubWorkReviewedRunAndApprovedPublication(t *testing.T) {
	m, _ := newServer(t)
	m.Workspace, m.SkipPlanner = t.TempDir(), true
	changesGit(t, m.Workspace, "init", "-q", "--template=")
	changesGit(t, m.Workspace, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--allow-empty", "-qm", "base")
	const key = "gh-fixture-secret"
	const external = "EXTERNAL_TEXT_ONLY"
	client := NewGitHubClient(key)
	posts := 0
	client.httpClient.Transport = githubFixture(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "api.github.com" || r.Header.Get("Authorization") != "Bearer "+key || r.Header.Get("X-GitHub-Api-Version") != "2022-11-28" {
			t.Fatal("incorrect upstream host or authorization")
		}
		var body string
		switch r.Method + " " + r.URL.Path {
		case "GET /repos/example/project/issues/14":
			body = `{"number":14,"title":"Issue","body":"EXTERNAL_TEXT_ONLY","state":"open"}`
		case "POST /repos/example/project/pulls":
			posts++
			var b map[string]any
			if err := json.NewDecoder(r.Body).Decode(&b); err != nil || len(b) != 5 || b["head"] != "fix/docs" || b["base"] != "dev" || b["title"] != "Update docs" || b["draft"] != true || b["body"] != "Refs #14" {
				t.Fatalf("draft body %+v %v", b, err)
			}
			body = `{"number":5}`
		case "GET /repos/example/project/pulls/5":
			body = fmt.Sprintf(`{"number":5,"head":{"sha":%q},"state":"open","title":"Review","draft":true}`, strings.Repeat("a", 40))
		case "GET /repos/example/project/commits/" + strings.Repeat("a", 40) + "/check-runs":
			body = `{"check_runs":[{"name":"go","status":"completed","conclusion":"success"}],"total_count":1}`
		case "GET /repos/example/project/pulls/5/reviews":
			body = `[{"user":{"login":"reviewer"},"state":"CHANGES_REQUESTED","body":"EXTERNAL_TEXT_ONLY"}]`
		default:
			t.Fatalf("unexpected outbound request %s %s", r.Method, r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})
	srv := &Server{Manager: m, GitHub: client, Token: approvalTestToken}
	h := srv.Handler()
	const base = "/v1/tasks/github"
	preview := modelConfigRequest(t, h, "GET", base+"/issue?repo=example/project&issue=14", nil, 200, key)
	if !strings.Contains(preview.Body.String(), external) {
		t.Fatal("missing issue preview")
	}
	rec := modelConfigRequest(t, h, "POST", base+"/work", map[string]any{"repo": "example/project", "issue": 14}, 201, key)
	var w storage.GitHubWork
	if err := json.Unmarshal(rec.Body.Bytes(), &w); err != nil {
		t.Fatal(err)
	}
	entry := base + "/work/" + w.ID
	draft := map[string]any{"head": "fix/docs", "base": "dev", "title": "Update docs", "approved": true}
	modelConfigRequest(t, h, "POST", entry+"/publish", draft, 409, key)
	modelConfigRequest(t, h, "POST", entry+"/run", map[string]any{"message": "Only update docs"}, 400, key)
	run := map[string]any{"message": "Only update docs", "approved": true}
	rec = modelConfigRequest(t, h, "POST", entry+"/run", run, 201, key)
	if err := json.Unmarshal(rec.Body.Bytes(), &w); err != nil {
		t.Fatal(err)
	}
	awaitTask(t, m, w.RunID)
	bound, err := m.Store.GetRun(t.Context(), w.RunID)
	if err != nil || bound.WorktreePath == "" || bound.WorktreeOwner() != w.SessionID {
		t.Fatal("issue must run in its own checkout", err)
	}
	modelConfigRequest(t, h, "POST", entry+"/run", run, 409, key)
	requests := m.Provider.(*mockprovider.Mock).Requests
	raw, _ := json.Marshal(requests)
	if len(requests) == 0 || strings.Contains(string(raw), external) || !strings.Contains(string(raw), "Only update docs") {
		t.Fatal("external content or missing reviewed instructions in run")
	}
	draft["approved"] = false
	modelConfigRequest(t, h, "POST", entry+"/publish", draft, 400, key)
	if posts != 0 {
		t.Fatal("unapproved publication")
	}
	draft["approved"] = true
	modelConfigRequest(t, h, "POST", entry+"/publish", draft, 201, key)
	modelConfigRequest(t, h, "POST", entry+"/publish", draft, 409, key)
	rec = modelConfigRequest(t, h, "GET", entry+"/pr", nil, 200, key)
	if posts != 1 || strings.Contains(rec.Body.String(), external) || !strings.Contains(rec.Body.String(), "CHANGES_REQUESTED") || !strings.Contains(rec.Body.String(), "success") {
		t.Fatal(rec.Body.String())
	}
	m.Workspace = t.TempDir()
	modelConfigRequest(t, h, "GET", entry+"/pr", nil, 404, key)
}

func TestGitHubManualLinkWithoutTokenOrNetwork(t *testing.T) {
	m, _ := newServer(t)
	m.Workspace = t.TempDir()
	client := NewGitHubClient("")
	client.httpClient.Transport = githubFixture(func(*http.Request) (*http.Response, error) { t.Fatal("manual flow contacted GitHub"); return nil, nil })
	h := (&Server{Manager: m, GitHub: client}).Handler()
	const work = "/v1/tasks/github/work"
	rec := modelConfigRequest(t, h, "POST", work, map[string]any{"repo": "team/project", "issue": 12}, 201, "")
	var item storage.GitHubWork
	if err := json.Unmarshal(rec.Body.Bytes(), &item); err != nil {
		t.Fatal(err)
	}
	path := work + "/" + item.ID
	modelConfigRequest(t, h, "POST", path+"/publish", map[string]any{"approved": true, "head": "feature", "base": "dev", "title": "Draft"}, 400, "")
	modelConfigRequest(t, h, "PUT", path+"/pr", map[string]int{"pr": 13}, 204, "")
	rec = modelConfigRequest(t, h, "GET", work, nil, 200, "")
	if !strings.Contains(rec.Body.String(), `"can_publish":false`) || !strings.Contains(rec.Body.String(), `"pr":13`) {
		t.Fatal(rec.Body.String())
	}
	modelConfigRequest(t, h, "PUT", path+"/pr", map[string]int{"pr": 14, "previous_pr": 13}, 204, "")
}
