package worktree

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

// ProjectPath maps a registered linked worktree to the main workspace. A
// separately configured subdirectory stays scoped to that same subdirectory.
func ProjectPath(ctx context.Context, workspace string) (string, error) {
	root, err := filepath.Abs(workspace)
	if err != nil {
		return "", err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	for dir := root; ; dir = filepath.Dir(dir) {
		marker := filepath.Join(dir, ".git")
		info, statErr := os.Lstat(marker)
		if statErr == nil {
			if info.Mode().IsRegular() {
				if main := linkedProject(ctx, dir); main != "" {
					suffix, err := filepath.Rel(dir, root)
					if err != nil {
						return "", err
					}
					return filepath.Join(main, suffix), nil
				}
			}
			break
		}
		if !os.IsNotExist(statErr) {
			return "", statErr
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}
	return root, nil
}

func canonicalGitDir(ctx context.Context, dir, flag string) (string, error) {
	raw, err := git(ctx, dir, nil, "rev-parse", "--path-format=absolute", flag)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(strings.TrimSuffix(string(raw), "\n"))
}

func linkedProject(ctx context.Context, dir string) string {
	common, err := canonicalGitDir(ctx, dir, "--git-common-dir")
	if err != nil || !registeredWorktree(ctx, dir, common) {
		return ""
	}
	if filepath.Base(common) == ".git" {
		return filepath.Dir(common)
	}
	return common
}

// A .git file can point anywhere. Check the physical checkout path against
// Git's reverse registration in the expected common directory.
func registeredWorktree(ctx context.Context, dir, common string) bool {
	registered, err := git(ctx, dir, nil, "--git-dir="+common, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return false
	}
	for _, field := range strings.Split(string(registered), "\x00") {
		if path, ok := strings.CutPrefix(field, "worktree "); ok {
			registeredPath, err := filepath.EvalSymlinks(path)
			if err == nil && registeredPath == dir {
				return true
			}
		}
	}
	return false
}
