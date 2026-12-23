package transport

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/workspaceroot"
)

func TestDraftWorkspaceBindings(t *testing.T) {
	base := canonicalWorkspacePath(t.TempDir())
	project := filepath.Join(base, "项目 B + 文件")
	if err := os.Mkdir(project, 0o755); err != nil {
		t.Fatal(err)
	}
	roots, _, err := workspaceroot.New(workspaceroot.Options{Workspace: base})
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{WorkspaceRoots: &roots}
	query := "?workspace=" + url.QueryEscape(project)
	rec := httptest.NewRecorder()
	s.workspaceFileMkdir(rec, httptest.NewRequest("POST", "/v1/workspace-files/mkdir"+query, strings.NewReader(`{"path":"probe"}`)))
	if rec.Code != 200 || !workspaceDirExists(filepath.Join(project, "probe")) || workspaceDirExists(filepath.Join(base, "probe")) {
		t.Fatalf("wrong directory: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	s.workspaceFilesTree(rec, httptest.NewRequest("GET", "/v1/workspace-files/tree"+query, nil))
	var tree WorkspaceTreeResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &tree); err != nil || tree.Workspace != project || len(tree.Entries) != 1 || tree.Entries[0].Name != "probe" {
		t.Fatalf("wrong tree: %s", rec.Body)
	}
	for _, invalid := range []string{"?workspace=", "?workspace=relative", "?workspace=" + url.QueryEscape(t.TempDir()), query + "&session_id=another"} {
		rec = httptest.NewRecorder()
		s.workspaceFilesTree(rec, httptest.NewRequest("GET", "/v1/workspace-files/tree"+invalid, nil))
		if rec.Code != http.StatusBadRequest && rec.Code != http.StatusForbidden {
			t.Fatalf("invalid scope %q accepted: %d %s", invalid, rec.Code, rec.Body)
		}
	}
	if ptySupported {
		defer s.terminalMgr().Close()
		rec = httptest.NewRecorder()
		s.terminalCreate(rec, httptest.NewRequest("POST", "/v1/terminal/sessions"+query, strings.NewReader("{}")))
		var term TerminalSessionView
		if err := json.Unmarshal(rec.Body.Bytes(), &term); err != nil || term.Workspace != project {
			t.Fatalf("wrong terminal: %s", rec.Body)
		}
	}
}

func TestWorkspaceConcurrentUploadAndSave(t *testing.T) {
	var server Server
	dir := t.TempDir()
	path := filepath.Join(dir, "shared.txt")
	staged := filepath.Join(dir, "draft")
	base := bytes.Repeat([]byte("a"), 1<<20)
	expected := sha256.Sum256(base)
	if err := os.WriteFile(path, base, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(staged, []byte("editor"), 0o600); err != nil {
		t.Fatal(err)
	}

	save := make(chan error, 1)
	go func() {
		save <- server.commitWorkspaceFile(t.Context(), staged, path, expected[:])
	}()
	uploadErr := server.writeWorkspaceChunk(path, workspaceFileUploadRequest{Data: []byte("upload")})
	saveErr := <-save
	if uploadErr != nil || (saveErr != nil && !domain.IsCode(saveErr, domain.CodeConflict)) {
		t.Fatalf("upload: %v, save: %v", uploadErr, saveErr)
	}
	// Either the editor committed first, or it rejected a stale draft.
	if content, err := os.ReadFile(path); err != nil || string(content) != "upload" {
		t.Fatalf("concurrent upload lost: size=%d err=%v", len(content), err)
	}
}

func TestWorkspaceFilePreviewEncoding(t *testing.T) {
	dir := t.TempDir()
	server := Server{WorkspaceRoots: &workspaceroot.Roots{Default: canonicalWorkspacePath(dir)}}
	for _, tc := range []struct {
		path                       string
		content                    string
		invalid, binary, truncated bool
	}{
		{"legacy.md", "# caf\xe9", true, false, false},
		{"legacy.html", "<p>\xff</p>", true, false, false},
		{"legacy.svg", "<text>\xff</text>", true, false, false},
		{"legacy.txt", "caf\xe9", true, true, false},
		{"late.txt", strings.Repeat("a", 8192) + "\xff", true, true, false},
		{"unicode.txt", strings.Repeat("a", 8191) + "界", false, false, false},
		{"valid.md", "原文含有 �", false, false, false},
		{"large.md", strings.Repeat("a", maxWorkspacePreviewBytes-1) + "界", false, false, true},
	} {
		t.Run(tc.path, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(dir, tc.path), []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/v1/workspace-files/content?path="+tc.path, nil)
			server.workspaceFileContent(rec, req)
			var got WorkspaceFileContentResponse
			if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
				t.Fatal(err)
			}
			if rec.Code != http.StatusOK || got.InvalidUTF8 != tc.invalid || got.Binary != tc.binary || got.Truncated != tc.truncated {
				t.Fatalf("status=%d invalid=%t binary=%t truncated=%t", rec.Code, got.InvalidUTF8, got.Binary, got.Truncated)
			}
			if !tc.invalid && !tc.truncated && got.Content != tc.content {
				t.Fatal("valid UTF-8 content changed")
			}
		})
	}
}

func TestWorkspaceFilesBrowsePreviewDownloadAndCRUD(t *testing.T) {
	base := t.TempDir()
	ws := filepath.Join(base, "workspace")
	outside := filepath.Join(base, "outside")
	if err := os.MkdirAll(filepath.Join(ws, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "index.html"), []byte("<!doctype html><link rel=stylesheet href=./style.css><h1>Hello</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "style.css"), []byte("h1 { color: red; }"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "docs", "指南.md"), []byte("# 使用说明\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, ".env"), []byte("SECRET=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "blob.bin"), []byte{0x00, 0xff, 0x01, 0x02}, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("top-secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(ws, "escape.txt")); err != nil {
		t.Fatal(err)
	}

	proxy := NewPreviewProxy(PreviewProxyOptions{ListenAddr: "127.0.0.1:0"})
	previewTS := httptest.NewServer(proxy.Handler())
	defer previewTS.Close()
	proxy.publicURL = previewTS.URL

	roots := &workspaceroot.Roots{Default: canonicalWorkspacePath(ws)}
	apiSrv := &Server{
		WorkspaceRoots: roots,
		Preview:        proxy,
	}
	apiTS := httptest.NewServer(apiSrv.Handler())
	defer apiTS.Close()

	// 1. Tree listing: directories first, hidden excluded by default, symlink escape filtered out.
	res, err := http.Get(apiTS.URL + "/v1/workspace-files/tree")
	if err != nil {
		t.Fatalf("GET tree: %v", err)
	}
	var tree WorkspaceTreeResponse
	if err := json.NewDecoder(res.Body).Decode(&tree); err != nil {
		t.Fatalf("decode tree: %v", err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("tree status = %d", res.StatusCode)
	}
	if len(tree.Entries) < 4 || !tree.Entries[0].IsDir || tree.Entries[0].Name != "docs" {
		t.Fatalf("unexpected tree entries: %+v", tree.Entries)
	}
	for _, e := range tree.Entries {
		if e.Name == ".env" || e.Name == "escape.txt" {
			t.Fatalf("unexpected hidden/escaped entry in tree: %+v", e)
		}
	}

	// 2. Recursive search finds nested Unicode Markdown file.
	res, err = http.Get(apiTS.URL + "/v1/workspace-files/tree?q=" + url.QueryEscape("指南"))
	if err != nil {
		t.Fatalf("search tree: %v", err)
	}
	var searchTree WorkspaceTreeResponse
	if err := json.NewDecoder(res.Body).Decode(&searchTree); err != nil {
		t.Fatalf("decode search: %v", err)
	}
	_ = res.Body.Close()
	if len(searchTree.Entries) != 1 || searchTree.Entries[0].Path != "docs/指南.md" {
		t.Fatalf("search entries = %+v", searchTree.Entries)
	}

	// 3. Content API returns HTML source + isolated PreviewURL, and PreviewURL serves HTML + relative CSS!
	res, err = http.Get(apiTS.URL + "/v1/workspace-files/content?path=index.html")
	if err != nil {
		t.Fatalf("GET content html: %v", err)
	}
	var htmlContent WorkspaceFileContentResponse
	if err := json.NewDecoder(res.Body).Decode(&htmlContent); err != nil {
		t.Fatalf("decode html content: %v", err)
	}
	_ = res.Body.Close()
	if htmlContent.Kind != "html" || !strings.Contains(htmlContent.Content, "<h1>Hello</h1>") {
		t.Fatalf("unexpected html content: %+v", htmlContent)
	}
	if !strings.HasPrefix(htmlContent.PreviewURL, previewTS.URL+"/__ch_workspace/") {
		t.Fatalf("unexpected preview_url: %q", htmlContent.PreviewURL)
	}

	// Fetch HTML & relative style.css from isolated preview origin.
	prevRes, err := http.Get(htmlContent.PreviewURL)
	if err != nil {
		t.Fatalf("GET preview_url: %v", err)
	}
	prevBody, _ := io.ReadAll(prevRes.Body)
	_ = prevRes.Body.Close()
	if prevRes.StatusCode != http.StatusOK || !strings.Contains(string(prevBody), "<h1>Hello</h1>") {
		t.Fatalf("preview HTML mismatch: status=%d body=%s", prevRes.StatusCode, string(prevBody))
	}
	cssURL := strings.TrimSuffix(htmlContent.PreviewURL, "index.html") + "style.css"
	cssRes, err := http.Get(cssURL)
	if err != nil {
		t.Fatalf("GET relative style.css: %v", err)
	}
	cssBody, _ := io.ReadAll(cssRes.Body)
	_ = cssRes.Body.Close()
	if cssRes.StatusCode != http.StatusOK || !strings.Contains(string(cssBody), "color: red") {
		t.Fatalf("relative CSS mismatch: status=%d body=%s", cssRes.StatusCode, string(cssBody))
	}
	// Symlink escape on preview origin must be 404.
	escURL := strings.TrimSuffix(htmlContent.PreviewURL, "index.html") + "escape.txt"
	escRes, err := http.Get(escURL)
	if err != nil {
		t.Fatalf("GET escape via preview: %v", err)
	}
	_ = escRes.Body.Close()
	if escRes.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for escaped symlink on preview origin, got %d", escRes.StatusCode)
	}

	// 4. Binary file detected cleanly.
	res, err = http.Get(apiTS.URL + "/v1/workspace-files/content?path=blob.bin")
	if err != nil {
		t.Fatalf("GET binary content: %v", err)
	}
	var binContent WorkspaceFileContentResponse
	_ = json.NewDecoder(res.Body).Decode(&binContent)
	_ = res.Body.Close()
	if !binContent.Binary || binContent.Kind != "binary" {
		t.Fatalf("expected binary detection, got %+v", binContent)
	}

	// 5. Raw API download header & sandbox CSP for inline HTML on API origin.
	dlRes, err := http.Get(apiTS.URL + "/v1/workspace-files/raw?path=" + url.QueryEscape("docs/指南.md") + "&download=1")
	if err != nil {
		t.Fatalf("GET raw download: %v", err)
	}
	dlBody, _ := io.ReadAll(dlRes.Body)
	_ = dlRes.Body.Close()
	if dlRes.StatusCode != http.StatusOK || string(dlBody) != "# 使用说明\n" {
		t.Fatalf("raw download mismatch: status=%d body=%q", dlRes.StatusCode, string(dlBody))
	}
	if cd := dlRes.Header.Get("Content-Disposition"); !strings.Contains(cd, "attachment;") || !strings.Contains(cd, "filename*=UTF-8''") {
		t.Fatalf("unexpected Content-Disposition: %q", cd)
	}

	inlineHTMLRes, err := http.Get(apiTS.URL + "/v1/workspace-files/raw?path=index.html")
	if err != nil {
		t.Fatalf("GET raw inline html: %v", err)
	}
	_ = inlineHTMLRes.Body.Close()
	if csp := inlineHTMLRes.Header.Get("Content-Security-Policy"); csp != "sandbox" {
		t.Fatalf("expected sandbox CSP on API origin inline HTML, got %q", csp)
	}

	// 6. Traversal and symlink rejection on API routes.
	for _, badPath := range []string{"../outside/secret.txt", "escape.txt"} {
		badRes, err := http.Get(apiTS.URL + "/v1/workspace-files/raw?path=" + url.QueryEscape(badPath))
		if err != nil {
			t.Fatalf("GET bad path %s: %v", badPath, err)
		}
		_ = badRes.Body.Close()
		if badRes.StatusCode != http.StatusForbidden {
			t.Fatalf("bad path %q: status = %d, want 403", badPath, badRes.StatusCode)
		}
	}

	// 7. File CRUD: mkdir -> chunked upload -> rename -> delete.
	doJSON := func(method, endpoint string, payload any) *http.Response {
		t.Helper()
		raw, _ := json.Marshal(payload)
		req, err := http.NewRequest(method, apiTS.URL+endpoint, bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	mkRes := doJSON(http.MethodPost, "/v1/workspace-files/mkdir", map[string]any{"path": "artifacts"})
	_ = mkRes.Body.Close()
	if mkRes.StatusCode != http.StatusOK {
		t.Fatalf("mkdir status = %d", mkRes.StatusCode)
	}

	part1 := []byte("hello ")
	part2 := []byte("world!")
	total := len(part1) + len(part2)
	u1 := doJSON(http.MethodPost, "/v1/workspace-files/upload", map[string]any{
		"path": "artifacts/note.txt", "offset": 0, "total_size": total, "data": base64.StdEncoding.EncodeToString(part1),
	})
	_ = u1.Body.Close()
	if u1.StatusCode != http.StatusOK {
		t.Fatalf("upload chunk 1 status = %d", u1.StatusCode)
	}
	u2 := doJSON(http.MethodPost, "/v1/workspace-files/upload", map[string]any{
		"path": "artifacts/note.txt", "offset": len(part1), "total_size": total, "data": base64.StdEncoding.EncodeToString(part2),
	})
	_ = u2.Body.Close()
	if u2.StatusCode != http.StatusOK {
		t.Fatalf("upload chunk 2 status = %d", u2.StatusCode)
	}
	gotUploaded, err := os.ReadFile(filepath.Join(ws, "artifacts", "note.txt"))
	if err != nil || string(gotUploaded) != "hello world!" {
		t.Fatalf("uploaded content = %q err=%v", string(gotUploaded), err)
	}

	atomicPath := filepath.Join(ws, "artifacts", "atomic.txt")
	if err := os.WriteFile(atomicPath, []byte("old"), 0o400); err != nil {
		t.Fatal(err)
	}
	writeID := "atomic-write-test-0001"
	original := sha256.Sum256([]byte("old"))
	a1 := doJSON(http.MethodPost, "/v1/workspace-files/upload", map[string]any{
		"path": "artifacts/atomic.txt", "offset": 0, "total_size": total, "data": base64.StdEncoding.EncodeToString(part1),
		"atomic": true, "write_id": writeID,
	})
	_ = a1.Body.Close()
	if a1.StatusCode != http.StatusAccepted {
		t.Fatalf("atomic upload chunk 1 status = %d", a1.StatusCode)
	}
	if raw, err := os.ReadFile(atomicPath); err != nil || string(raw) != "old" {
		t.Fatalf("incomplete atomic write changed target: %q err=%v", string(raw), err)
	}
	a2 := doJSON(http.MethodPost, "/v1/workspace-files/upload", map[string]any{
		"path": "artifacts/atomic.txt", "offset": len(part1), "total_size": total, "data": base64.StdEncoding.EncodeToString(part2),
		"atomic": true, "write_id": writeID, "expected_sha256": original[:],
	})
	_ = a2.Body.Close()
	if a2.StatusCode != http.StatusOK {
		t.Fatalf("atomic upload chunk 2 status = %d", a2.StatusCode)
	}
	// A second editor started from the same version before the first saved.
	stale := doJSON(http.MethodPost, "/v1/workspace-files/upload", map[string]any{
		"path": "artifacts/atomic.txt", "total_size": 5, "data": []byte("stale"),
		"atomic": true, "write_id": "atomic-write-test-0002", "expected_sha256": original[:],
	})
	_ = stale.Body.Close()
	if stale.StatusCode != http.StatusConflict {
		t.Fatalf("stale editor save status = %d", stale.StatusCode)
	}
	if raw, err := os.ReadFile(atomicPath); err != nil || string(raw) != "hello world!" {
		t.Fatalf("atomic content = %q err=%v", string(raw), err)
	}
	if info, err := os.Stat(atomicPath); err != nil || info.Mode().Perm() != 0o400 {
		t.Fatalf("atomic mode = %v err=%v", info.Mode().Perm(), err)
	}
	if matches, err := filepath.Glob(filepath.Join(ws, "artifacts", ".cloud-harness-write-*")); err != nil || len(matches) != 0 {
		t.Fatalf("atomic staging cleanup matches=%v err=%v", matches, err)
	}

	renRes := doJSON(http.MethodPatch, "/v1/workspace-files/rename", map[string]any{
		"from": "artifacts/note.txt", "to": "artifacts/renamed.txt",
	})
	_ = renRes.Body.Close()
	if renRes.StatusCode != http.StatusOK {
		t.Fatalf("rename status = %d", renRes.StatusCode)
	}

	delReq, _ := http.NewRequest(http.MethodDelete, apiTS.URL+"/v1/workspace-files?path=artifacts/renamed.txt", nil)
	delRes, err := http.DefaultClient.Do(delReq)
	if err != nil {
		t.Fatalf("DELETE file: %v", err)
	}
	_ = delRes.Body.Close()
	if delRes.StatusCode != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204", delRes.StatusCode)
	}
	if _, err := os.Stat(filepath.Join(ws, "artifacts", "renamed.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected file deleted, err=%v", err)
	}
}

func TestLargeWorkspaceTextRetainsCompleteUnicodePreview(t *testing.T) {
	root := canonicalWorkspacePath(t.TempDir())
	s := Server{WorkspaceRoots: &workspaceroot.Roots{Default: root}}
	data := strings.Repeat("界", maxWorkspacePreviewBytes/3+2)
	if err := os.WriteFile(filepath.Join(root, "unicode.txt"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	s.workspaceFileContent(rec, httptest.NewRequest(http.MethodGet, "/v1/workspace-files/content?path=unicode.txt", nil))
	var got WorkspaceFileContentResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || got.Kind != "text" || got.Binary || !got.Truncated || !utf8.ValidString(got.Content) || got.Content != data[:maxWorkspacePreviewBytes/3*3] {
		t.Fatalf("status=%d kind=%s binary=%t truncated=%t preview bytes=%d", rec.Code, got.Kind, got.Binary, got.Truncated, len(got.Content))
	}
}

func TestInterruptedAtomicWorkspaceUploadKeepsExistingFile(t *testing.T) {
	root := canonicalWorkspacePath(t.TempDir())
	s := Server{WorkspaceRoots: &workspaceroot.Roots{Default: root}}
	path := filepath.Join(root, "chapter.txt")
	if err := os.WriteFile(path, []byte("previous complete file"), 0o600); err != nil {
		t.Fatal(err)
	}
	send := func(ctx context.Context, chunk workspaceFileUploadRequest) int {
		raw, err := json.Marshal(chunk)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/workspace-files/upload", bytes.NewReader(raw))
		rec := httptest.NewRecorder()
		s.workspaceFileUpload(rec, req)
		return rec.Code
	}
	part := workspaceFileUploadRequest{Path: "chapter.txt", TotalSize: 8, Data: []byte("new "), Atomic: true, WriteID: "starter_upload_01"}
	if status := send(t.Context(), part); status != http.StatusAccepted {
		t.Fatalf("partial upload status=%d", status)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "previous complete file" {
		t.Fatalf("partial upload changed target: %q %v", data, err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	final := part
	final.Offset, final.Data = 4, []byte("text")
	if status := send(cancelled, final); status != http.StatusConflict {
		t.Fatalf("cancelled final request status=%d", status)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "previous complete file" {
		t.Fatalf("cancelled upload changed target: %q %v", data, err)
	}
	// A new upload may finish after the earlier upload/client is gone.
	part.WriteID = "starter_upload_02"
	if status := send(t.Context(), part); status != http.StatusAccepted {
		t.Fatalf("new upload start status=%d", status)
	}
	part.Offset, part.Data = 4, []byte("text")
	if status := send(t.Context(), part); status != http.StatusOK {
		t.Fatalf("new upload completion status=%d", status)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "new text" {
		t.Fatalf("completed upload: %q %v", data, err)
	}
}
