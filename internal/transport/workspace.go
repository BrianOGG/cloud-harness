package transport

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/pathutil"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func canonicalWorkspacePath(path string) string {
	if path == "" {
		return ""
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	if resolved, err := pathutil.EvalPath(abs); err == nil {
		return resolved
	}
	return filepath.Clean(abs)
}

func workspaceDirExists(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func (s *Server) defaultWorkspace() string {
	if s.WorkspaceRoots != nil {
		return s.WorkspaceRoots.Default
	}
	if s.Manager == nil {
		return ""
	}
	return canonicalWorkspacePath(s.Manager.Workspace)
}

func workspaceSelectionError(err error) error {
	switch {
	case domain.IsCode(err, domain.CodeInvalidArgument):
		return domain.E(domain.CodeInvalidArgument, "工作区路径无效")
	case domain.IsCode(err, domain.CodeAuthDenied):
		return domain.E(domain.CodeAuthDenied, "工作区目录不在允许范围内")
	case domain.IsCode(err, domain.CodeNotFound):
		return domain.E(domain.CodeNotFound, "工作区目录不存在或不是目录")
	default:
		return err
	}
}

func (s *Server) validateSessionWorkspace(raw string) (string, error) {
	if raw == "" || !filepath.IsAbs(raw) {
		return "", domain.E(domain.CodeInvalidArgument, "工作区路径无效")
	}
	def := s.defaultWorkspace()
	if s.WorkspaceRoots == nil {
		if canonicalWorkspacePath(raw) != def {
			return "", domain.E(domain.CodeAuthDenied, "未配置工作区根，只能选择默认工作区")
		}
		return def, nil
	}
	resolved, err := s.WorkspaceRoots.Resolve(raw)
	if err != nil {
		return "", workspaceSelectionError(err)
	}
	return resolved, nil
}

func (s *Server) workspaceForSessionRecord(root, worktree string) string {
	if worktree != "" {
		return worktree
	}
	if root != "" {
		return root
	}
	return s.defaultWorkspace()
}

func (s *Server) workspaceForRun(run storage.Run) string {
	if run.WorktreePath != "" {
		return run.WorktreePath
	}
	if run.WorkspacePath != "" {
		return run.WorkspacePath
	}
	return s.defaultWorkspace()
}

const recentWorkspaceLimit = 8

type recentWorkspaceView struct {
	Path       string `json:"path"`
	LastUsedAt string `json:"last_used_at"`
	Exists     bool   `json:"exists"`
}

func (s *Server) recentWorkspaces(ctx context.Context) ([]recentWorkspaceView, error) {
	out := make([]recentWorkspaceView, 0)
	if s.Manager == nil || s.Manager.Store == nil || s.WorkspaceRoots == nil {
		return out, nil
	}
	// Over-fetch: rejected paths are skipped and two stored spellings may now
	// resolve to one directory, so filter and dedupe before cutting to 8.
	items, err := s.Manager.Store.RecentWorkspacePaths(ctx, 4*recentWorkspaceLimit)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, item := range items {
		if len(out) == recentWorkspaceLimit {
			break
		}
		resolved, resolveErr := s.WorkspaceRoots.Resolve(item.Path)
		path := resolved
		exists := true
		if resolveErr != nil {
			if !domain.IsCode(resolveErr, domain.CodeNotFound) {
				continue
			}
			// Resolve also uses CodeNotFound for a path that is now a file. Keep
			// only genuinely missing directories, marked as absent.
			info, statErr := os.Stat(item.Path)
			if !errors.Is(statErr, os.ErrNotExist) || (statErr == nil && info.IsDir()) {
				continue
			}
			path, exists = item.Path, false
		}
		if seen[path] {
			continue
		}
		seen[path] = true
		out = append(out, recentWorkspaceView{Path: path, LastUsedAt: item.LastUsedAt.UTC().Format(time.RFC3339), Exists: exists})
	}
	return out, nil
}
