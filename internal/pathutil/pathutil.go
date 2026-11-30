// Package pathutil contains canonical filesystem path helpers shared by
// workspace-confined tools and workspace directory browsing.
package pathutil

import (
	"os"
	"path/filepath"
	"strings"
)

// EvalPath resolves symbolic links in p even when its final elements do not
// exist. It follows a dangling symlink chain far enough to determine where a
// write would land, and gives up after 40 hops.
func EvalPath(p string) (string, error) {
	return evalPathHop(filepath.Clean(p), 0)
}

func evalPathHop(p string, hops int) (string, error) {
	if hops > 40 {
		return "", os.ErrInvalid
	}
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return filepath.Clean(resolved), nil
	}
	var tail []string
	cur := p
	for {
		fi, lerr := os.Lstat(cur)
		if lerr == nil {
			if fi.Mode()&os.ModeSymlink != 0 {
				target, rerr := os.Readlink(cur)
				if rerr != nil {
					return "", rerr
				}
				if !filepath.IsAbs(target) {
					parentDir, perr := evalPathHop(filepath.Dir(cur), hops+1)
					if perr != nil {
						return "", perr
					}
					target = filepath.Join(parentDir, target)
				}
				resolvedTarget, err := evalPathHop(filepath.Clean(target), hops+1)
				if err != nil {
					return "", err
				}
				for i := len(tail) - 1; i >= 0; i-- {
					resolvedTarget = filepath.Join(resolvedTarget, tail[i])
				}
				return filepath.Clean(resolvedTarget), nil
			}
			resolvedCur, err := filepath.EvalSymlinks(cur)
			if err != nil {
				return "", err
			}
			for i := len(tail) - 1; i >= 0; i-- {
				resolvedCur = filepath.Join(resolvedCur, tail[i])
			}
			return filepath.Clean(resolvedCur), nil
		}
		if !os.IsNotExist(lerr) {
			return "", lerr
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", lerr
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

// Inside reports whether path is root itself or lies beneath root. Both paths
// must already be clean; callers security-check canonical paths, never string
// prefixes, so a sibling such as /tmp/root2 is not inside /tmp/root.
func Inside(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && (rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))))
}
