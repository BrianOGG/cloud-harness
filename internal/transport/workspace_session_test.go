package transport

import (
	"context"
	"encoding/json"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/agent"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/internal/storage/sqlite"
)

func initWorkspaceGit(t *testing.T, root string) {
	t.Helper()
	for _, args := range [][]string{{"init", "-q", "--template="}, {"config", "user.name", "Workspace Test"}, {"config", "user.email", "workspace@example.invalid"}, {"config", "commit.gpgsign", "false"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s %v", args, out, err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "base.txt"), []byte("base"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "."}, {"commit", "-qm", "base"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s %v", args, out, err)
		}
	}
}

func workspaceSessionHandler(t *testing.T, perRun bool) (*Server, http.Handler, string, *sqlite.DB) {
	t.Helper()
	f := newWorkspaceEndpointFixture(t)
	db, err := sqlite.Open(context.Background(), filepath.Join(t.TempDir(), "h.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	initWorkspaceGit(t, f.workspace)
	m := &agent.Manager{Store: db, Provider: &mockprovider.Mock{}, Workspace: f.workspace, Worktree: perRun, OwnerID: "api"}
	s := &Server{Manager: m, WorkspaceRoots: f.roots}
	return s, s.Handler(), f.workspace, db
}

func postSession(t *testing.T, h http.Handler, raw, query string) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/sessions"+query, strings.NewReader(raw))
	if raw != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestResolveWorkspaceRootRejectsStoredPathOutsideAllowedRoots(t *testing.T) {
	s, _, def, db := workspaceSessionHandler(t, false)
	outside := filepath.Join(filepath.Dir(filepath.Dir(def)), "outside-workspace")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := db.CreateSession(t.Context(), storage.Session{ID: "ses_outside", WorkspacePath: outside, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	_, err := s.resolveWorkspaceRoot(t.Context(), "ses_outside")
	if !domain.IsCode(err, domain.CodeAuthDenied) {
		t.Fatalf("resolveWorkspaceRoot err=%v, want auth_denied", err)
	}
}

func TestCreateSessionWorkspaceValidation(t *testing.T) {
	_, h, def, _ := workspaceSessionHandler(t, false)
	base := filepath.Dir(def)
	chosen := filepath.Join(def, "chosen")
	if err := os.Mkdir(chosen, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(filepath.Dir(base), "outside")
	if err := os.Mkdir(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, body, query string
		status            int
	}{
		{"empty body", "", "", http.StatusCreated},
		{"empty object", `{}`, "", http.StatusCreated},
		{"chosen", `{"workspace":` + strconvQ(chosen) + `}`, "", http.StatusCreated},
		{"relative", `{"workspace":"relative"}`, "", http.StatusBadRequest},
		{"outside", `{"workspace":` + strconvQ(outside) + `}`, "", http.StatusForbidden},
		{"missing", `{"workspace":` + strconvQ(filepath.Join(def, "missing")) + `}`, "", http.StatusNotFound},
		{"isolated conflict", `{"workspace":` + strconvQ(chosen) + `}`, "?workspace_mode=isolated", http.StatusBadRequest},
		{"isolated empty body", "", "?workspace_mode=isolated", http.StatusCreated},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, body := postSession(t, h, tc.body, tc.query)
			if status != tc.status {
				t.Fatalf("status %d body %#v want %d", status, body, tc.status)
			}
		})
	}
}

func TestCreateSessionWorkspaceRejectsPerRunWorktreeMode(t *testing.T) {
	_, h, def, _ := workspaceSessionHandler(t, true)
	other := filepath.Join(def, "other")
	if err := os.Mkdir(other, 0o755); err != nil {
		t.Fatal(err)
	}
	status, body := postSession(t, h, `{"workspace":`+strconvQ(other)+`}`, "")
	if status != http.StatusConflict || !strings.Contains(strconvQ(body), "每次运行独立工作树") {
		t.Fatalf("status %d body %#v", status, body)
	}
	status, _ = postSession(t, h, `{"workspace":`+strconvQ(def)+`}`, "")
	if status != http.StatusCreated {
		t.Fatalf("default in per-run mode status %d", status)
	}
}

func TestSessionListWorkspaceFieldsAndRecentWorkspaces(t *testing.T) {
	_, h, def, db := workspaceSessionHandler(t, false)
	a, b, missing := filepath.Join(def, "a"), filepath.Join(def, "b"), filepath.Join(def, "missing")
	for _, dir := range []string{a, b} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	for i, item := range []struct{ id, path string }{{"ses_a1", a}, {"ses_a2", a}, {"ses_b", b}, {"ses_missing", missing}, {"ses_default", def}} {
		if err := db.CreateSession(t.Context(), storage.Session{ID: item.id, WorkspacePath: item.path, CreatedAt: at, UpdatedAt: at.Add(time.Duration(i+1) * time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.CreateSession(t.Context(), storage.Session{ID: "ses_wt", CreatedAt: at.Add(time.Hour), UpdatedAt: at.Add(time.Hour), Worktree: &storage.SessionWorktree{BaseSHA: "base", Branch: "branch", Path: filepath.Join(def, "checkout"), State: "ready"}}); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/sessions", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"workspace_exists":true`) {
		t.Fatalf("sessions %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/workspace-roots", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("roots %d %s", rec.Code, rec.Body)
	}
	var response struct {
		Recent []struct {
			Path       string `json:"path"`
			LastUsedAt string `json:"last_used_at"`
			Exists     bool   `json:"exists"`
		} `json:"recent"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	got := make([]string, len(response.Recent))
	exists := map[string]bool{}
	for i, item := range response.Recent {
		got[i] = item.Path
		exists[item.Path] = item.Exists
		if _, err := time.Parse(time.RFC3339, item.LastUsedAt); err != nil {
			t.Fatalf("timestamp %q: %v", item.LastUsedAt, err)
		}
	}
	want := []string{def, missing, b, a}
	if strings.Join(got, ",") != strings.Join(want, ",") || !exists[a] || exists[missing] {
		t.Fatalf("recent=%+v want order %v", response.Recent, want)
	}
}

func strconvQ(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

func TestCreateSessionNilRootsAcceptsOnlyDefault(t *testing.T) {
	db, err := sqlite.Open(context.Background(), filepath.Join(t.TempDir(), "h.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	root := t.TempDir()
	m := &agent.Manager{Store: db, Provider: &mockprovider.Mock{}, Workspace: root, OwnerID: "api"}
	h := (&Server{Manager: m}).Handler()
	status, _ := postSession(t, h, "", "")
	if status != http.StatusCreated {
		t.Fatalf("empty nil-roots status %d", status)
	}
	status, _ = postSession(t, h, `{"workspace":`+strconvQ(filepath.Join(root, "other"))+`}`, "")
	if status != http.StatusForbidden {
		t.Fatalf("nondefault nil-roots status %d", status)
	}
}
