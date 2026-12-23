package transport

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/pathutil"
	"github.com/BrianOGG/cloud-harness/internal/worktree"
)

const (
	maxWorkspaceTreeEntries   = 500
	maxWorkspaceSearchEntries = 200
	maxWorkspacePreviewBytes  = 2 << 20  // 2 MiB inline text/code preview cap
	maxWorkspaceUploadBytes   = 20 << 20 // 20 MiB single uploaded file cap
)

// WorkspaceFileEntry describes one file or subdirectory inside a session's workspace.
type WorkspaceFileEntry struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	IsDir    bool   `json:"is_dir"`
	Size     int64  `json:"size"`
	ModTime  string `json:"mod_time"`
	MimeType string `json:"mime_type,omitempty"`
	Kind     string `json:"kind"`
}

// WorkspaceTreeResponse is returned by GET /v1/workspace-files/tree.
type WorkspaceTreeResponse struct {
	Workspace string               `json:"workspace"`
	Path      string               `json:"path"`
	Parent    string               `json:"parent,omitempty"`
	HasParent bool                 `json:"has_parent"`
	Entries   []WorkspaceFileEntry `json:"entries"`
	Truncated bool                 `json:"truncated,omitempty"`
}

// WorkspaceFileContentResponse is returned by GET /v1/workspace-files/content.
type WorkspaceFileContentResponse struct {
	Workspace   string `json:"workspace"`
	Path        string `json:"path"`
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	ModTime     string `json:"mod_time"`
	MimeType    string `json:"mime_type"`
	Kind        string `json:"kind"`
	Content     string `json:"content,omitempty"`
	Truncated   bool   `json:"truncated,omitempty"`
	Binary      bool   `json:"binary,omitempty"`
	InvalidUTF8 bool   `json:"invalid_utf8,omitempty"`
	PreviewURL  string `json:"preview_url,omitempty"`
}

// Before the first message there is no session binding. Validate the draft
// directory on every request, including mutations and individual upload chunks.
func (s *Server) workspaceRequestRoot(r *http.Request, sessionID string) (string, error) {
	paths, supplied := r.URL.Query()["workspace"]
	if !supplied {
		return s.resolveWorkspaceRoot(r.Context(), sessionID)
	}
	if len(paths) != 1 || sessionID != "" {
		return "", domain.E(domain.CodeInvalidArgument, "只能指定一个工作区或会话")
	}
	root, err := s.validateSessionWorkspace(paths[0])
	if err != nil {
		return "", err
	}
	if s.Manager != nil && s.Manager.Worktree && root != s.defaultWorkspace() {
		return "", domain.E(domain.CodeInvalidArgument, "每次运行独立工作树模式只能使用默认工作区")
	}
	return root, nil
}

// settingsWorkspace is the project a settings request manages: the caller's
// session or draft workspace, else the service workspace.
func (s *Server) settingsWorkspace(r *http.Request) (string, error) {
	query := r.URL.Query()
	if !query.Has("session_id") && !query.Has("workspace") {
		return s.Manager.Workspace, nil
	}
	return s.workspaceRequestRoot(r, query.Get("session_id"))
}

func (s *Server) resolveWorkspaceRoot(ctx context.Context, sessionID string) (string, error) {
	root := s.defaultWorkspace()
	if strings.TrimSpace(sessionID) != "" {
		if s.Manager == nil || s.Manager.Store == nil {
			return "", domain.E(domain.CodeNotFound, "会话存储未就绪")
		}
		session, err := s.Manager.Store.GetSession(ctx, strings.TrimSpace(sessionID))
		if err != nil {
			return "", err
		}
		if session.Worktree != nil {
			info, err := s.Manager.SessionBinding(session)
			if err != nil {
				return "", err
			}
			// SessionBinding ties the worktree to the service workspace as spelled, which may be a symlink alias.
			if session.Worktree.Closed() || worktree.CheckRetained(ctx, s.Manager.Workspace, info) != nil {
				return "", domain.E(domain.CodeConflict, "此工作树已结束或绑定已改变")
			}
			root = info.Path
		} else if session.WorkspacePath != "" {
			root = session.WorkspacePath
		}
	}
	root = canonicalWorkspacePath(root)
	if root == "" {
		return "", domain.E(domain.CodeNotFound, "当前没有可用的工作区目录")
	}
	if !workspaceDirExists(root) {
		return "", domain.E(domain.CodeConflict, "工作区目录不存在或已被移除")
	}
	return root, nil
}

// Check canonical paths as a workspace may include the user's configuration
// folder or contain a symlink into it. Worktree directories remain accessible.
func privateServicePath(path string) bool {
	p := "/" + strings.ToLower(filepath.ToSlash(filepath.Clean(path))) + "/"
	return strings.Contains(p, "/.cloud-harness/private/") || strings.HasSuffix(p, "/.cloud-harness/")
}

func resolveWorkspacePath(root, rawRel string, allowRoot bool) (absPath string, cleanRel string, err error) {
	if privateServicePath(root) {
		return "", "", domain.E(domain.CodeAuthDenied, "无法访问服务私有目录")
	}
	trimmed := strings.TrimSpace(rawRel)
	if strings.ContainsRune(trimmed, 0) {
		return "", "", domain.E(domain.CodeInvalidArgument, "文件路径包含非法字符")
	}
	// Accept paths written with either "/" or "\" and optional leading "./".
	slashed := strings.ReplaceAll(trimmed, "\\", "/")
	for strings.HasPrefix(slashed, "./") {
		slashed = strings.TrimPrefix(slashed, "./")
	}
	slashed = strings.TrimPrefix(slashed, "/")
	slashed = strings.TrimSuffix(slashed, "/")
	if slashed == "" || slashed == "." {
		if !allowRoot {
			return "", "", domain.E(domain.CodeInvalidArgument, "请指定有效的文件路径")
		}
		return root, "", nil
	}
	for _, seg := range strings.Split(slashed, "/") {
		if seg == ".." {
			return "", "", domain.E(domain.CodeAuthDenied, "文件路径不能跳出工作区范围")
		}
	}
	candidate := filepath.Join(root, filepath.FromSlash(slashed))
	resolved, evalErr := pathutil.EvalPath(candidate)
	if evalErr != nil {
		return "", "", domain.E(domain.CodeInvalidArgument, "无法解析文件路径")
	}
	if !pathutil.Inside(root, resolved) || privateServicePath(resolved) {
		return "", "", domain.E(domain.CodeAuthDenied, "文件路径超出当前工作区范围")
	}
	rel, relErr := filepath.Rel(root, resolved)
	if relErr != nil {
		return "", "", domain.E(domain.CodeInvalidArgument, "无法计算工作区相对路径")
	}
	if rel == "." {
		if !allowRoot {
			return "", "", domain.E(domain.CodeInvalidArgument, "不能对工作区根目录执行此操作")
		}
		return resolved, "", nil
	}
	return resolved, filepath.ToSlash(rel), nil
}

func classifyWorkspaceFile(name string, isDir bool) (kind string, mimeType string) {
	if isDir {
		return "dir", ""
	}
	ext := strings.ToLower(filepath.Ext(name))
	ct := workspaceContentType(name)
	switch ext {
	case ".html", ".htm":
		return "html", "text/html; charset=utf-8"
	case ".svg":
		return "svg", "image/svg+xml"
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".ico", ".avif":
		if ct == "" {
			ct = "application/octet-stream"
		}
		return "image", ct
	case ".md", ".mdx", ".markdown":
		return "markdown", "text/markdown; charset=utf-8"
	case ".pdf":
		return "pdf", "application/pdf"
	case ".zip", ".tar", ".gz", ".tgz", ".bz2", ".xz", ".7z", ".rar", ".wasm", ".exe", ".dll", ".so", ".dylib", ".bin", ".db", ".sqlite", ".sqlite3", ".woff", ".woff2", ".ttf", ".otf", ".mp4", ".mov", ".webm", ".mp3", ".wav", ".ogg", ".xlsx", ".docx", ".pptx":
		if ct == "" {
			ct = "application/octet-stream"
		}
		return "binary", ct
	}
	if ct == "" {
		ct = "text/plain; charset=utf-8"
	}
	return "text", ct
}

func (s *Server) workspaceFilesTree(w http.ResponseWriter, r *http.Request) {
	root, err := s.workspaceRequestRoot(r, r.URL.Query().Get("session_id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	dirAbs, cleanRel, err := resolveWorkspacePath(root, r.URL.Query().Get("path"), true)
	if err != nil {
		writeErr(w, err)
		return
	}
	info, err := os.Stat(dirAbs)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeErr(w, domain.E(domain.CodeNotFound, "目录不存在"))
			return
		}
		writeErr(w, domain.E(domain.CodeToolError, "无法读取目录"))
		return
	}
	if !info.IsDir() {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "指定路径不是目录"))
		return
	}
	showHidden := r.URL.Query().Get("show_hidden") == "1" || strings.EqualFold(r.URL.Query().Get("show_hidden"), "true")
	query := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	if len(query) > 256 {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "搜索关键词过长"))
		return
	}

	var entries []WorkspaceFileEntry
	truncated := false
	if query != "" {
		entries, truncated = searchWorkspaceEntries(root, dirAbs, query, showHidden)
	} else {
		entries, truncated, err = listWorkspaceDirEntries(root, dirAbs, showHidden)
		if err != nil {
			writeErr(w, domain.E(domain.CodeToolError, "无法读取目录内容"))
			return
		}
	}

	parent := ""
	hasParent := cleanRel != ""
	if hasParent {
		p := filepath.ToSlash(filepath.Dir(filepath.FromSlash(cleanRel)))
		if p != "." {
			parent = p
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, WorkspaceTreeResponse{
		Workspace: root,
		Path:      cleanRel,
		Parent:    parent,
		HasParent: hasParent,
		Entries:   entries,
		Truncated: truncated,
	})
}

func listWorkspaceDirEntries(root, dirAbs string, showHidden bool) ([]WorkspaceFileEntry, bool, error) {
	dirEntries, err := os.ReadDir(dirAbs)
	if err != nil {
		return nil, false, err
	}
	entries := make([]WorkspaceFileEntry, 0, len(dirEntries))
	truncated := false
	for _, de := range dirEntries {
		name := de.Name()
		if !showHidden && strings.HasPrefix(name, ".") {
			continue
		}
		full := filepath.Join(dirAbs, name)
		resolved, evalErr := pathutil.EvalPath(full)
		if evalErr != nil || !pathutil.Inside(root, resolved) || privateServicePath(resolved) {
			continue
		}
		info, statErr := os.Stat(resolved)
		if statErr != nil {
			continue
		}
		rel, relErr := filepath.Rel(root, full)
		if relErr != nil {
			continue
		}
		kind, mimeType := classifyWorkspaceFile(name, info.IsDir())
		entries = append(entries, WorkspaceFileEntry{
			Name:     name,
			Path:     filepath.ToSlash(rel),
			IsDir:    info.IsDir(),
			Size:     info.Size(),
			ModTime:  info.ModTime().UTC().Format(time.RFC3339),
			MimeType: mimeType,
			Kind:     kind,
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	if len(entries) > maxWorkspaceTreeEntries {
		entries = entries[:maxWorkspaceTreeEntries]
		truncated = true
	}
	return entries, truncated, nil
}

func searchWorkspaceEntries(root, startDir, query string, showHidden bool) ([]WorkspaceFileEntry, bool) {
	entries := make([]WorkspaceFileEntry, 0, 32)
	truncated := false
	_ = filepath.WalkDir(startDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if p == startDir {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if name == ".git" || (!showHidden && (strings.HasPrefix(name, ".") || name == "node_modules" || name == ".next" || name == "dist")) {
				return filepath.SkipDir
			}
		} else if !showHidden && strings.HasPrefix(name, ".") {
			return nil
		}
		rel, relErr := filepath.Rel(root, p)
		if relErr != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if !strings.Contains(strings.ToLower(relSlash), query) {
			return nil
		}
		resolved, evalErr := pathutil.EvalPath(p)
		if evalErr != nil || !pathutil.Inside(root, resolved) || privateServicePath(resolved) {
			return nil
		}
		info, statErr := os.Stat(resolved)
		if statErr != nil {
			return nil
		}
		kind, mimeType := classifyWorkspaceFile(name, info.IsDir())
		entries = append(entries, WorkspaceFileEntry{
			Name:     name,
			Path:     relSlash,
			IsDir:    info.IsDir(),
			Size:     info.Size(),
			ModTime:  info.ModTime().UTC().Format(time.RFC3339),
			MimeType: mimeType,
			Kind:     kind,
		})
		if len(entries) >= maxWorkspaceSearchEntries {
			truncated = true
			return fs.SkipAll
		}
		return nil
	})
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Path) < strings.ToLower(entries[j].Path)
	})
	return entries, truncated
}

func (s *Server) workspaceFileContent(w http.ResponseWriter, r *http.Request) {
	root, err := s.workspaceRequestRoot(r, r.URL.Query().Get("session_id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	absPath, cleanRel, err := resolveWorkspacePath(root, r.URL.Query().Get("path"), false)
	if err != nil {
		writeErr(w, err)
		return
	}
	info, err := os.Stat(absPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeErr(w, domain.E(domain.CodeNotFound, "文件不存在"))
			return
		}
		writeErr(w, domain.E(domain.CodeToolError, "无法读取文件信息"))
		return
	}
	if info.IsDir() {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "指定路径是目录，不是文件"))
		return
	}
	kind, mimeType := classifyWorkspaceFile(info.Name(), false)
	resp := WorkspaceFileContentResponse{
		Workspace: root,
		Path:      cleanRel,
		Name:      info.Name(),
		Size:      info.Size(),
		ModTime:   info.ModTime().UTC().Format(time.RFC3339),
		MimeType:  mimeType,
		Kind:      kind,
	}
	if s.Preview != nil && (kind == "html" || kind == "svg" || kind == "pdf" || kind == "image") {
		resp.PreviewURL = s.Preview.WorkspaceFileURL(root, cleanRel, r.Host, requestScheme(r))
	}

	// Read inline text for html, svg, markdown, and text files.
	if kind == "html" || kind == "svg" || kind == "markdown" || kind == "text" {
		f, err := os.Open(absPath)
		if err != nil {
			writeErr(w, domain.E(domain.CodeToolError, "无法打开文件"))
			return
		}
		defer func() { _ = f.Close() }()
		buf, err := io.ReadAll(io.LimitReader(f, maxWorkspacePreviewBytes+1))
		if err != nil {
			writeErr(w, domain.E(domain.CodeToolError, "读取文件内容失败"))
			return
		}
		truncated := len(buf) > maxWorkspacePreviewBytes
		if truncated {
			buf = buf[:maxWorkspacePreviewBytes]
		}
		// JSON replaces invalid bytes with U+FFFD. Detect that loss before
		// encoding, without mistaking a truncated final rune for a bad file.
		resp.InvalidUTF8 = !truncated && !utf8.Valid(buf)
		sample := buf[:min(len(buf), 8192)]
		if len(sample) < len(buf) || truncated {
			sample = trimIncompleteUTF8(sample)
		}
		if truncated {
			buf = trimIncompleteUTF8(buf)
		}
		if kind == "text" && (bytes.IndexByte(sample, 0) >= 0 || resp.InvalidUTF8 || (truncated && !utf8.Valid(sample))) {
			resp.Kind = "binary"
			resp.Binary = true
		} else {
			resp.Content = string(buf)
			resp.Truncated = truncated
		}
	} else {
		resp.Binary = kind == "binary"
	}

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, resp)
}

// A byte limit may bisect the last rune. Keep malformed complete bytes so
// callers can still distinguish binary data from valid multibyte text.
func trimIncompleteUTF8(buf []byte) []byte {
	for i := len(buf) - 1; i >= 0 && len(buf)-i < utf8.UTFMax; i-- {
		if utf8.RuneStart(buf[i]) {
			if !utf8.FullRune(buf[i:]) {
				return buf[:i]
			}
			break
		}
	}
	return buf
}

func (s *Server) workspaceFileRaw(w http.ResponseWriter, r *http.Request) {
	root, err := s.workspaceRequestRoot(r, r.URL.Query().Get("session_id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	absPath, _, err := resolveWorkspacePath(root, r.URL.Query().Get("path"), false)
	if err != nil {
		writeErr(w, err)
		return
	}
	info, err := os.Stat(absPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeErr(w, domain.E(domain.CodeNotFound, "文件不存在"))
			return
		}
		writeErr(w, domain.E(domain.CodeToolError, "无法读取文件"))
		return
	}
	if info.IsDir() {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "不能直接下载目录"))
		return
	}
	f, err := os.Open(absPath)
	if err != nil {
		writeErr(w, domain.E(domain.CodeToolError, "无法打开文件"))
		return
	}
	defer func() { _ = f.Close() }()

	kind, mimeType := classifyWorkspaceFile(info.Name(), false)
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	download := r.URL.Query().Get("download") == "1" || strings.EqualFold(r.URL.Query().Get("download"), "true")
	if download {
		w.Header().Set("Content-Disposition", attachmentContentDisposition(info.Name()))
	} else if kind == "html" || kind == "svg" {
		// Prevent active script execution on the authenticated Cloud Harness API origin.
		w.Header().Set("Content-Security-Policy", "sandbox")
	}
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

func attachmentContentDisposition(name string) string {
	clean := strings.Map(func(r rune) rune {
		if r == '"' || r == '\\' || r == '\r' || r == '\n' {
			return '_'
		}
		return r
	}, filepath.Base(name))
	asciiFallback := strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e {
			return '_'
		}
		return r
	}, clean)
	if asciiFallback == "" {
		asciiFallback = "download"
	}
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, asciiFallback, url.PathEscape(clean))
}

func (s *Server) workspaceFileMkdir(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SessionID string `json:"session_id"`
		Path      string `json:"path"`
	}
	if err := decode(r, &body); err != nil {
		writeErr(w, err)
		return
	}
	root, err := s.workspaceRequestRoot(r, body.SessionID)
	if err != nil {
		writeErr(w, err)
		return
	}
	absPath, cleanRel, err := resolveWorkspacePath(root, body.Path, false)
	if err != nil {
		writeErr(w, err)
		return
	}
	if _, statErr := os.Stat(absPath); statErr == nil {
		writeErr(w, domain.E(domain.CodeConflict, "同名文件或目录已存在"))
		return
	}
	if err := os.MkdirAll(absPath, 0o755); err != nil {
		writeErr(w, domain.E(domain.CodeToolError, "创建目录失败"))
		return
	}
	info, _ := os.Stat(absPath)
	mod := time.Now().UTC().Format(time.RFC3339)
	if info != nil {
		mod = info.ModTime().UTC().Format(time.RFC3339)
	}
	writeJSON(w, http.StatusOK, WorkspaceFileEntry{
		Name:    filepath.Base(absPath),
		Path:    cleanRel,
		IsDir:   true,
		ModTime: mod,
		Kind:    "dir",
	})
}

type workspaceFileUploadRequest struct {
	SessionID      string `json:"session_id"`
	Path           string `json:"path"`
	Offset         int64  `json:"offset"`
	TotalSize      int64  `json:"total_size"`
	Data           []byte `json:"data"`
	Atomic         bool   `json:"atomic"`
	WriteID        string `json:"write_id"`
	ExpectedSHA256 []byte `json:"expected_sha256,omitempty"`
}

func validAtomicWriteID(id string) bool {
	if len(id) < 16 || len(id) > 128 {
		return false
	}
	for _, r := range id {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			continue
		}
		return false
	}
	return true
}

func (s *Server) workspaceFileUpload(w http.ResponseWriter, r *http.Request) {
	var body workspaceFileUploadRequest
	if err := decode(r, &body); err != nil {
		writeErr(w, err)
		return
	}
	if body.ExpectedSHA256 != nil && (!body.Atomic || len(body.ExpectedSHA256) != sha256.Size) {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "文件版本校验参数无效"))
		return
	}
	if body.TotalSize < 0 || body.TotalSize > maxWorkspaceUploadBytes {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "单文件上传大小不能超过 20 MiB"))
		return
	}
	if body.Offset < 0 || body.Offset > body.TotalSize || body.Offset+int64(len(body.Data)) > body.TotalSize {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "上传分块偏移量无效"))
		return
	}
	root, err := s.workspaceRequestRoot(r, body.SessionID)
	if err != nil {
		writeErr(w, err)
		return
	}
	absPath, cleanRel, err := resolveWorkspacePath(root, body.Path, false)
	if err != nil {
		writeErr(w, err)
		return
	}
	if cleanRel == ".git" || strings.HasPrefix(cleanRel, ".git/") {
		writeErr(w, domain.E(domain.CodeAuthDenied, "不能直接修改 .git 目录"))
		return
	}
	if info, statErr := os.Stat(absPath); statErr == nil && info.IsDir() {
		writeErr(w, domain.E(domain.CodeConflict, "目标路径是目录，无法覆盖为文件"))
		return
	}
	parentDir := filepath.Dir(absPath)
	resolvedParent, evalErr := pathutil.EvalPath(parentDir)
	if evalErr != nil || !pathutil.Inside(root, resolvedParent) {
		writeErr(w, domain.E(domain.CodeAuthDenied, "父目录超出当前工作区范围"))
		return
	}
	if err := os.MkdirAll(resolvedParent, 0o755); err != nil {
		writeErr(w, domain.E(domain.CodeToolError, "创建父目录失败"))
		return
	}
	if body.Atomic {
		s.workspaceFileAtomicUpload(r.Context(), w, absPath, cleanRel, resolvedParent, body)
		return
	}

	if err := s.writeWorkspaceChunk(absPath, body); err != nil {
		writeErr(w, err)
		return
	}

	info, err := os.Stat(absPath)
	if err != nil {
		writeErr(w, domain.E(domain.CodeToolError, "读取上传结果失败"))
		return
	}
	kind, mimeType := classifyWorkspaceFile(info.Name(), false)
	writeJSON(w, http.StatusOK, WorkspaceFileEntry{
		Name:     info.Name(),
		Path:     cleanRel,
		IsDir:    false,
		Size:     info.Size(),
		ModTime:  info.ModTime().UTC().Format(time.RFC3339),
		MimeType: mimeType,
		Kind:     kind,
	})
}

func (s *Server) writeWorkspaceChunk(path string, body workspaceFileUploadRequest) error {
	// Never truncate or append between an editor's version check and rename.
	s.fileCommitMu.Lock()
	defer s.fileCommitMu.Unlock()

	// Opening a FIFO for writing can wait indefinitely for a reader.
	info, err := os.Stat(path)
	if err == nil && !info.Mode().IsRegular() {
		return domain.E(domain.CodeConflict, "目标路径不是普通文件")
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return domain.E(domain.CodeToolError, "无法读取目标文件状态")
	}
	flags := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	if body.Offset > 0 {
		if err != nil || info.Size() != body.Offset {
			return domain.E(domain.CodeConflict, "上传分块位置与已写入字节不匹配")
		}
		flags = os.O_WRONLY | os.O_APPEND
	}
	file, err := os.OpenFile(path, flags, 0o644)
	if err != nil {
		return domain.E(domain.CodeToolError, "写入文件失败")
	}
	_, writeErr := file.Write(body.Data)
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil {
		return domain.E(domain.CodeToolError, "写入文件失败")
	}
	return nil
}

// workspaceFileAtomicUpload stages every chunk beside the destination and only
// renames the completed temporary file over it. This keeps application-level
// text edits from leaving a truncated destination when a save is interrupted.
func (s *Server) workspaceFileAtomicUpload(ctx context.Context, w http.ResponseWriter, absPath, cleanRel, resolvedParent string, body workspaceFileUploadRequest) {
	if !validAtomicWriteID(body.WriteID) {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "原子写入标识无效"))
		return
	}
	stagingDir := filepath.Join(resolvedParent, ".cloud-harness-write-"+body.WriteID)
	if info, err := os.Lstat(stagingDir); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			writeErr(w, domain.E(domain.CodeToolError, "无法准备临时写入目录"))
			return
		}
		if err := os.Mkdir(stagingDir, 0o700); err != nil {
			writeErr(w, domain.E(domain.CodeToolError, "无法准备临时写入目录"))
			return
		}
	} else if !info.IsDir() {
		writeErr(w, domain.E(domain.CodeConflict, "临时写入路径已被占用"))
		return
	}
	tempPath := filepath.Join(stagingDir, "content")
	flags := os.O_WRONLY | os.O_CREATE
	if body.Offset == 0 {
		flags |= os.O_TRUNC
	}
	file, err := os.OpenFile(tempPath, flags, 0o600)
	if err != nil {
		writeErr(w, domain.E(domain.CodeToolError, "写入临时文件失败"))
		return
	}
	if body.Offset > 0 {
		info, statErr := file.Stat()
		if statErr != nil || info.Size() != body.Offset {
			_ = file.Close()
			writeErr(w, domain.E(domain.CodeConflict, "上传分块位置与临时文件不匹配"))
			return
		}
		if _, err := file.Seek(body.Offset, io.SeekStart); err != nil {
			_ = file.Close()
			writeErr(w, domain.E(domain.CodeToolError, "定位临时文件失败"))
			return
		}
	}
	written, writeErrVal := file.Write(body.Data)
	if writeErrVal == nil && written != len(body.Data) {
		writeErrVal = io.ErrShortWrite
	}
	complete := body.Offset+int64(written) == body.TotalSize
	if writeErrVal == nil && complete {
		writeErrVal = file.Sync()
	}
	closeErr := file.Close()
	if writeErrVal != nil || closeErr != nil {
		writeErr(w, domain.E(domain.CodeToolError, "写入临时文件失败"))
		return
	}
	received := body.Offset + int64(written)
	if received != body.TotalSize {
		writeJSON(w, http.StatusAccepted, map[string]any{"received": received, "total_size": body.TotalSize})
		return
	}

	err = s.commitWorkspaceFile(ctx, tempPath, absPath, body.ExpectedSHA256)
	if err != nil {
		_ = os.Remove(tempPath)
	}
	_ = os.Remove(stagingDir)
	if err != nil {
		writeErr(w, err)
		return
	}

	info, err := os.Stat(absPath)
	if err != nil {
		writeErr(w, domain.E(domain.CodeToolError, "读取写入结果失败"))
		return
	}
	kind, mimeType := classifyWorkspaceFile(info.Name(), false)
	writeJSON(w, http.StatusOK, WorkspaceFileEntry{
		Name:     info.Name(),
		Path:     cleanRel,
		IsDir:    false,
		Size:     info.Size(),
		ModTime:  info.ModTime().UTC().Format(time.RFC3339),
		MimeType: mimeType,
		Kind:     kind,
	})
}

func (s *Server) commitWorkspaceFile(ctx context.Context, tempPath, absPath string, expected []byte) error {
	// Serialize the version check and rename across editors sharing a workspace.
	s.fileCommitMu.Lock()
	defer s.fileCommitMu.Unlock()

	mode := os.FileMode(0o644)
	if info, err := os.Stat(absPath); err == nil {
		if !info.Mode().IsRegular() {
			return domain.E(domain.CodeConflict, "目标路径不是普通文件")
		}
		mode = info.Mode().Perm()
		if expected != nil {
			if err := checkWorkspaceVersion(absPath, expected); err != nil {
				return err
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return domain.E(domain.CodeToolError, "无法读取目标文件状态")
	} else if expected != nil {
		return domain.E(domain.CodeConflict, "文件已被移除，草稿已保留。")
	}
	if err := os.Chmod(tempPath, mode); err != nil {
		return domain.E(domain.CodeToolError, "设置文件权限失败")
	}
	// If the client stopped before the commit point, leave the original
	// alone. Once rename succeeds, a lost response does not undo the save.
	if ctx.Err() != nil {
		return domain.E(domain.CodeConflict, "上传已取消，原文件未更改")
	}
	if err := os.Rename(tempPath, absPath); err != nil {
		return domain.E(domain.CodeToolError, "替换目标文件失败")
	}
	return nil
}

func checkWorkspaceVersion(path string, expected []byte) error {
	file, err := os.Open(path)
	if err != nil {
		return domain.E(domain.CodeToolError, "无法打开原文件")
	}
	defer func() { _ = file.Close() }()
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(file, maxWorkspaceUploadBytes+1))
	if err != nil {
		return domain.E(domain.CodeToolError, "无法校验原文件版本")
	}
	if n > maxWorkspaceUploadBytes || !bytes.Equal(hash.Sum(nil), expected) {
		return domain.E(domain.CodeConflict, "文件已被修改，草稿已保留。请先复制草稿，再取消编辑并重新打开文件。")
	}
	return nil
}

func (s *Server) workspaceFileRename(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, s.maxBodyBytes())
	var body struct {
		SessionID string `json:"session_id"`
		From      string `json:"from"`
		To        string `json:"to"`
	}
	if err := decode(r, &body); err != nil {
		writeErr(w, err)
		return
	}
	root, err := s.workspaceRequestRoot(r, body.SessionID)
	if err != nil {
		writeErr(w, err)
		return
	}
	fromAbs, fromRel, err := resolveWorkspacePath(root, body.From, false)
	if err != nil {
		writeErr(w, err)
		return
	}
	toAbs, toRel, err := resolveWorkspacePath(root, body.To, false)
	if err != nil {
		writeErr(w, err)
		return
	}
	if fromRel == ".git" || strings.HasPrefix(fromRel, ".git/") || toRel == ".git" || strings.HasPrefix(toRel, ".git/") {
		writeErr(w, domain.E(domain.CodeAuthDenied, "不能重命名 .git 目录"))
		return
	}
	if _, err := os.Stat(fromAbs); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeErr(w, domain.E(domain.CodeNotFound, "源文件不存在"))
			return
		}
		writeErr(w, domain.E(domain.CodeToolError, "无法读取源文件"))
		return
	}
	if fromAbs != toAbs {
		if _, err := os.Stat(toAbs); err == nil {
			writeErr(w, domain.E(domain.CodeConflict, "目标名称已存在"))
			return
		}
		if err := os.MkdirAll(filepath.Dir(toAbs), 0o755); err != nil {
			writeErr(w, domain.E(domain.CodeToolError, "创建目标父目录失败"))
			return
		}
		if err := os.Rename(fromAbs, toAbs); err != nil {
			writeErr(w, domain.E(domain.CodeToolError, "重命名失败"))
			return
		}
	}
	info, err := os.Stat(toAbs)
	if err != nil {
		writeErr(w, domain.E(domain.CodeToolError, "读取重命名结果失败"))
		return
	}
	kind, mimeType := classifyWorkspaceFile(info.Name(), info.IsDir())
	writeJSON(w, http.StatusOK, WorkspaceFileEntry{
		Name:     info.Name(),
		Path:     toRel,
		IsDir:    info.IsDir(),
		Size:     info.Size(),
		ModTime:  info.ModTime().UTC().Format(time.RFC3339),
		MimeType: mimeType,
		Kind:     kind,
	})
}

func (s *Server) workspaceFileDelete(w http.ResponseWriter, r *http.Request) {
	root, err := s.workspaceRequestRoot(r, r.URL.Query().Get("session_id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	absPath, cleanRel, err := resolveWorkspacePath(root, r.URL.Query().Get("path"), false)
	if err != nil {
		writeErr(w, err)
		return
	}
	if cleanRel == ".git" || strings.HasPrefix(cleanRel, ".git/") {
		writeErr(w, domain.E(domain.CodeAuthDenied, "不能删除 .git 目录"))
		return
	}
	if _, err := os.Lstat(absPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeErr(w, domain.E(domain.CodeNotFound, "文件或目录不存在"))
			return
		}
		writeErr(w, domain.E(domain.CodeToolError, "无法访问目标路径"))
		return
	}
	if err := os.RemoveAll(absPath); err != nil {
		writeErr(w, domain.E(domain.CodeToolError, "删除失败"))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
