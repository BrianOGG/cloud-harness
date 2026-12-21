package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	contextpkg "github.com/BrianOGG/cloud-harness/internal/context"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/security"
)

func validProjectPath(path string) bool {
	if path == "." || !fs.ValidPath(path) || !filepath.IsLocal(path) || strings.ContainsAny(path, "\\\x00\r\n") || len(path) > 4096 {
		return false
	}
	for _, part := range strings.Split(path, "/") {
		if strings.EqualFold(part, ".git") || strings.EqualFold(part, ".cloud-harness") {
			return false
		}
	}
	return true
}

func permitsReference(d security.PolicyDecision) bool {
	return d.Effect == security.EffectAllow || d.Effect == security.EffectAsk && d.Source == "default"
}

// Check the configured read_file rule for both the lexical and physical path.
// A reference cannot satisfy an explicit ask rule. The normal tool remains
// available for that interaction with its own approval.
func CheckProjectFile(policy *security.Policy, path string) error {
	denied := domain.E(domain.CodeAuthDenied, "项目文件不可引用："+path)
	if policy == nil || !validProjectPath(path) {
		return denied
	}
	abs := filepath.Join(policy.Workspace, filepath.FromSlash(path))
	resolved, decision, err := policy.ResolveFileRead(abs)
	if err != nil || !permitsReference(decision) {
		return denied
	}
	root, err := filepath.EvalSymlinks(policy.Workspace)
	if err != nil || resolved != filepath.Join(root, filepath.FromSlash(path)) {
		return denied
	}
	info, err := os.Lstat(resolved)
	if err != nil || !info.Mode().IsRegular() {
		return denied
	}
	return nil
}

// Open one non-symlink directory at a time. Match the opened handle to
// the checked entry so a renamed symlink cannot redirect the next read.
func projectDir(parent *os.Root, name string) (*os.Root, error) {
	info, err := parent.Lstat(name)
	if err != nil || !info.IsDir() {
		return nil, fs.ErrPermission
	}
	dir, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	opened, err := dir.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		_ = dir.Close()
		return nil, fs.ErrPermission
	}
	return dir, nil
}

// OpenProjectFile opens a regular file without following symlinks. Callers
// must authorize the read against the workspace policy before opening it.
func OpenProjectFile(workspace, path string) (*os.File, error) {
	if !validProjectPath(path) {
		return nil, domain.E(domain.CodeInvalidArgument, "无效的项目文件路径")
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return nil, err
	}
	parts := strings.Split(path, "/")
	for _, part := range parts[:len(parts)-1] {
		sub, err := projectDir(root, part)
		_ = root.Close()
		if err != nil {
			return nil, err
		}
		root = sub
	}
	defer func() { _ = root.Close() }()
	name := parts[len(parts)-1]
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return nil, fs.ErrPermission
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		_ = f.Close()
		return nil, fs.ErrPermission
	}
	return f, nil
}

// The trusted reference flag selects this bounded read after the same
// read_file grant and budget checks as a normal tool invocation.
func projectFileContent(workspace, path string) (json.RawMessage, error) {
	f, err := OpenProjectFile(workspace, path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, contextpkg.MaxReferenceFileBytes+1))
	if err != nil {
		return nil, err
	}
	truncated := len(data) > contextpkg.MaxReferenceFileBytes
	if truncated {
		data = data[:contextpkg.MaxReferenceFileBytes]
		for i := 0; i < utf8.UTFMax-1 && len(data) > 0; i++ {
			_, size := utf8.DecodeLastRune(data)
			if size != 1 || data[len(data)-1] < utf8.RuneSelf {
				break
			}
			data = data[:len(data)-1]
		}
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return nil, domain.E(domain.CodeInvalidArgument, "只能引用 UTF-8 文本文件")
	}
	return json.Marshal(struct {
		Content   string `json:"content"`
		Truncated bool   `json:"truncated"`
	}{string(data), truncated})
}

type ProjectFiles struct {
	Files     []string `json:"files"`
	Truncated bool     `json:"truncated"`
}

// FindProjectFiles returns names only. Bound both traversal and result size,
// skip control folders, and use the current project policy for discovery.
func FindProjectFiles(ctx context.Context, project, checkout, query string) (ProjectFiles, error) {
	out := ProjectFiles{Files: []string{}}
	if project == "" || checkout == "" {
		return out, domain.E(domain.CodeInvalidArgument, "尚未绑定工作区")
	}
	policy, err := security.LoadCheckoutPolicy(project, checkout)
	if err != nil {
		return out, err
	}
	canList := func(path string) bool {
		return permitsReference(policy.Evaluate(security.PolicyRequest{Tool: "list_files", FileRead: true, Paths: []string{path}}))
	}
	if !canList(policy.Workspace) {
		return out, domain.E(domain.CodeAuthDenied, "策略不允许列出项目文件")
	}
	root, err := os.OpenRoot(policy.Workspace)
	if err != nil {
		return out, err
	}
	defer func() { _ = root.Close() }()
	scanned := 0
	var walk func(*os.Root, string, int) error
	walk = func(dir *os.Root, prefix string, depth int) error {
		f, err := dir.Open(".")
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		for {
			entries, readErr := f.ReadDir(128)
			for _, entry := range entries {
				if err := ctx.Err(); err != nil {
					return err
				}
				scanned++
				if scanned > 12000 || len(out.Files) >= 80 {
					out.Truncated = true
					return fs.SkipAll
				}
				path := prefix + entry.Name()
				if !validProjectPath(path) || entry.Type()&os.ModeSymlink != 0 {
					continue
				}
				if entry.IsDir() {
					if depth >= 32 || entry.Name() == "node_modules" || !canList(filepath.Join(policy.Workspace, path)) {
						continue
					}
					sub, err := projectDir(dir, entry.Name())
					if err != nil {
						continue
					}
					err = walk(sub, path+"/", depth+1)
					_ = sub.Close()
					if err == fs.SkipAll || ctx.Err() != nil {
						return err
					}
					continue
				}
				if entry.Type().IsRegular() && strings.Contains(strings.ToLower(path), query) && canList(filepath.Join(policy.Workspace, path)) && CheckProjectFile(policy, path) == nil {
					out.Files = append(out.Files, path)
				}
			}
			if readErr == io.EOF {
				return nil
			}
			if readErr != nil {
				return readErr
			}
		}
	}
	err = walk(root, "", 0)
	if err != nil && err != fs.SkipAll {
		return out, fmt.Errorf("list project files: %w", err)
	}
	sort.Strings(out.Files)
	return out, nil
}
