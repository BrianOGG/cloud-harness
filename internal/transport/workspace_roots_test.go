package transport

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/workspaceroot"
)

type workspaceEndpointFixture struct {
	base      string
	workspace string
	home      string
	roots     *workspaceroot.Roots
}

func newWorkspaceEndpointFixture(t *testing.T) workspaceEndpointFixture {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	base = filepath.Clean(base)
	workspace := filepath.Join(base, "workspace")
	home := filepath.Join(base, "home")
	configDir := filepath.Join(base, "config")
	dbDir := filepath.Join(base, "db")
	for _, dir := range []string{workspace, home, configDir, dbDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	roots, warnings, err := workspaceroot.New(workspaceroot.Options{
		Workspace: workspace, Home: home, ConfigDir: configDir, DBPath: filepath.Join(dbDir, "harness.db"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Fatalf("unexpected root warnings: %v", warnings)
	}
	return workspaceEndpointFixture{base: base, workspace: workspace, home: home, roots: &roots}
}

func decodeBody(t *testing.T, body string) map[string]any {
	t.Helper()
	var decoded map[string]any
	if err := json.Unmarshal([]byte(body), &decoded); err != nil {
		t.Fatalf("invalid JSON %q: %v", body, err)
	}
	return decoded
}

func keysOf(value map[string]any) []string {
	keys := make([]string, 0, len(value))
	for key := range value {
		keys = append(keys, key)
	}
	return keys
}

func sortedStrings(values []string) []string {
	out := append([]string(nil), values...)
	sort.Strings(out)
	return out
}

func TestWorkspaceRootsEndpointShape(t *testing.T) {
	f := newWorkspaceEndpointFixture(t)
	_, base := startGuarded(t, &Server{LoopbackBind: true, WorkspaceRoots: f.roots})
	status, body := guardedRequest{method: http.MethodGet, path: "/v1/workspace-roots"}.do(t, base)
	if status != http.StatusOK {
		t.Fatalf("workspace-roots status %d body %s", status, body)
	}
	decoded := decodeBody(t, body)
	if got, want := sortedStrings(keysOf(decoded)), []string{"default", "recent", "roots"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("response keys = %v, want %v", got, want)
	}
	if decoded["default"] != f.workspace {
		t.Fatalf("default = %#v, want %q", decoded["default"], f.workspace)
	}
	recent, ok := decoded["recent"].([]any)
	if !ok || len(recent) != 0 {
		t.Fatalf("recent = %#v, want an empty array", decoded["recent"])
	}
	roots, ok := decoded["roots"].([]any)
	if !ok || len(roots) != 2 {
		t.Fatalf("roots = %#v, want two entries", decoded["roots"])
	}
	first, ok := roots[0].(map[string]any)
	if !ok {
		t.Fatalf("root entry is not an object: %#v", roots[0])
	}
	if got, want := sortedStrings(keysOf(first)), []string{"label", "path"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("root keys = %v, want %v", got, want)
	}
	if first["path"] != f.workspace || first["label"] != filepath.Base(f.workspace) {
		t.Fatalf("first root = %#v, workspace %q", first, f.workspace)
	}
	second, ok := roots[1].(map[string]any)
	if !ok || second["path"] != f.home || second["label"] != filepath.Base(f.home) {
		t.Fatalf("second root = %#v, home %q", roots[1], f.home)
	}
}

func TestWorkspaceDirsEndpointShapeAndDefault(t *testing.T) {
	f := newWorkspaceEndpointFixture(t)
	child := filepath.Join(f.workspace, "child")
	if err := os.MkdirAll(child, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.workspace, "not-an-entry.txt"), []byte("file"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, base := startGuarded(t, &Server{LoopbackBind: true, WorkspaceRoots: f.roots})

	status, body := guardedRequest{method: http.MethodGet, path: "/v1/workspace-dirs"}.do(t, base)
	if status != http.StatusOK {
		t.Fatalf("workspace-dirs default status %d body %s", status, body)
	}
	decoded := decodeBody(t, body)
	if decoded["path"] != f.workspace {
		t.Fatalf("default path = %#v, want %q", decoded["path"], f.workspace)
	}
	if decoded["selectable"] != true || decoded["truncated"] != false {
		t.Fatalf("selectable/truncated = %#v/%#v", decoded["selectable"], decoded["truncated"])
	}
	entries, ok := decoded["entries"].([]any)
	if !ok || len(entries) != 1 {
		t.Fatalf("entries = %#v, want one directory", decoded["entries"])
	}
	entry, ok := entries[0].(map[string]any)
	if !ok {
		t.Fatalf("entry is not an object: %#v", entries[0])
	}
	if got, want := sortedStrings(keysOf(entry)), []string{"git", "hidden", "name", "path", "selectable", "symlink"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("entry keys = %v, want %v", got, want)
	}
	if entry["name"] != "child" || entry["path"] != child || entry["hidden"] != false || entry["git"] != false || entry["symlink"] != false || entry["selectable"] != true {
		t.Fatalf("child entry = %#v, want canonical child %q", entry, child)
	}
	crumbs, ok := decoded["crumbs"].([]any)
	if !ok || len(crumbs) != 1 {
		t.Fatalf("crumbs = %#v, want the workspace root", decoded["crumbs"])
	}

	status, body = guardedRequest{method: http.MethodGet, path: "/v1/workspace-dirs?path=" + url.QueryEscape(child)}.do(t, base)
	if status != http.StatusOK {
		t.Fatalf("workspace-dirs child status %d body %s", status, body)
	}
	decoded = decodeBody(t, body)
	if decoded["path"] != child || decoded["parent"] != f.workspace {
		t.Fatalf("child path/parent = %#v/%#v", decoded["path"], decoded["parent"])
	}
	crumbs, ok = decoded["crumbs"].([]any)
	if !ok || len(crumbs) != 2 {
		t.Fatalf("child crumbs = %#v, want root and child", decoded["crumbs"])
	}
	entries, ok = decoded["entries"].([]any)
	if !ok || len(entries) != 0 {
		t.Fatalf("empty child entries = %#v, want an empty array", decoded["entries"])
	}
}

func TestWorkspaceDirsEndpointErrors(t *testing.T) {
	f := newWorkspaceEndpointFixture(t)
	file := filepath.Join(f.workspace, "file.txt")
	if err := os.WriteFile(file, []byte("file"), 0o644); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(f.base, "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	_, base := startGuarded(t, &Server{LoopbackBind: true, WorkspaceRoots: f.roots})
	for _, tc := range []struct {
		name   string
		path   string
		status int
		code   string
	}{
		{name: "explicit empty", path: "", status: http.StatusBadRequest, code: domain.CodeInvalidArgument},
		{name: "relative", path: "workspace", status: http.StatusBadRequest, code: domain.CodeInvalidArgument},
		{name: "NUL", path: "/tmp/\x00x", status: http.StatusBadRequest, code: domain.CodeInvalidArgument},
		{name: "too long", path: "/" + strings.Repeat("x", workspaceroot.MaxPathLength), status: http.StatusBadRequest, code: domain.CodeInvalidArgument},
		{name: "outside", path: outside, status: http.StatusForbidden, code: domain.CodeAuthDenied},
		{name: "control directory", path: filepath.Join(f.workspace, ".cloud-harness"), status: http.StatusForbidden, code: domain.CodeAuthDenied},
		{name: "missing", path: filepath.Join(f.workspace, "missing"), status: http.StatusNotFound, code: domain.CodeNotFound},
		{name: "file", path: file, status: http.StatusNotFound, code: domain.CodeNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, body := guardedRequest{method: http.MethodGet, path: "/v1/workspace-dirs?path=" + url.QueryEscape(tc.path)}.do(t, base)
			if status != tc.status {
				t.Fatalf("status %d body %s, want %d", status, body, tc.status)
			}
			decoded := decodeBody(t, body)
			errObject, ok := decoded["error"].(map[string]any)
			if !ok || errObject["code"] != tc.code {
				t.Fatalf("error = %#v, want code %s", decoded["error"], tc.code)
			}
		})
	}
}

func TestWorkspaceEndpointsRequireBearerToken(t *testing.T) {
	f := newWorkspaceEndpointFixture(t)
	token := "workspace-endpoints-token-0123456789"
	_, base := startGuarded(t, &Server{Token: token, WorkspaceRoots: f.roots})
	for _, path := range []string{"/v1/workspace-roots", "/v1/workspace-dirs"} {
		status, body := guardedRequest{method: http.MethodGet, path: path}.do(t, base)
		if status != http.StatusUnauthorized || !strings.Contains(body, domain.CodeAuthDenied) {
			t.Fatalf("%s without token: %d %s", path, status, body)
		}
		status, body = guardedRequest{method: http.MethodGet, path: path, token: token}.do(t, base)
		if status != http.StatusOK {
			t.Fatalf("%s with token: %d %s", path, status, body)
		}
	}
}

func TestWorkspaceDirCreateEndpoint(t *testing.T) {
	f := newWorkspaceEndpointFixture(t)
	_, base := startGuarded(t, &Server{WorkspaceRoots: f.roots})

	status, body := guardedRequest{
		method:      http.MethodPost,
		path:        "/v1/workspace-dirs",
		contentType: "application/json",
		body:        `{"parent":` + strconv.Quote(f.workspace) + `,"name":"fresh-project"}`,
	}.do(t, base)
	if status != http.StatusCreated {
		t.Fatalf("create status %d body %s", status, body)
	}
	decoded := decodeBody(t, body)
	want := filepath.Join(f.workspace, "fresh-project")
	if decoded["path"] != want || decoded["label"] != "fresh-project" {
		t.Fatalf("decoded = %#v, want path=%s", decoded, want)
	}
	info, err := os.Stat(want)
	if err != nil || !info.IsDir() {
		t.Fatalf("created dir missing: err=%v", err)
	}

	// Duplicate creation returns conflict.
	status, body = guardedRequest{
		method:      http.MethodPost,
		path:        "/v1/workspace-dirs",
		contentType: "application/json",
		body:        `{"parent":` + strconv.Quote(f.workspace) + `,"name":"fresh-project"}`,
	}.do(t, base)
	if status != http.StatusConflict {
		t.Fatalf("duplicate status %d body %s", status, body)
	}

	// Invalid names and denied segments are rejected.
	for _, tc := range []struct {
		name   string
		body   string
		status int
	}{
		{name: "empty", body: `{"name":"   "}`, status: http.StatusBadRequest},
		{name: "slash", body: `{"name":"a/b"}`, status: http.StatusBadRequest},
		{name: "dotdot", body: `{"name":".."}`, status: http.StatusBadRequest},
		{name: "denied segment", body: `{"name":".git"}`, status: http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, b := guardedRequest{method: http.MethodPost, path: "/v1/workspace-dirs", contentType: "application/json", body: tc.body}.do(t, base)
			if st != tc.status {
				t.Fatalf("status %d body %s, want %d", st, b, tc.status)
			}
		})
	}
}
