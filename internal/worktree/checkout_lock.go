package worktree

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

// LockCheckout guards a checkout across server/CLI processes. Session locks
// live outside their checkout, so removal does not replace the locked inode.
// Shared turns in the primary checkout may overlap, but not a merge into it.
func LockCheckout(path string, exclusive bool) (func(), error) {
	noop := func() {}
	if path == "" {
		return noop, nil
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	name := "main"
	if root, owner, ok := sessionCheckout(path); ok {
		path, name = root, owner
	}
	dir := filepath.Join(path, ".git")
	st, err := os.Stat(dir)
	if name == "main" && errors.Is(err, os.ErrNotExist) {
		return noop, nil
	}
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		if !st.Mode().IsRegular() {
			return nil, errors.New("invalid Git directory pointer")
		}
		dir, err = lockGitDir(dir)
		if err != nil {
			return nil, err
		}
	}
	file, err := openCheckoutLock(dir, name)
	if err != nil {
		return nil, err
	}
	if err := tryCheckoutLock(file, exclusive); err != nil {
		_ = file.Close()
		if errors.Is(err, errLockBusy) {
			return nil, domain.E(domain.CodeConflict, "工作区正由其他运行或工作树操作使用")
		}
		return nil, err
	}
	return func() { _ = file.Close() }, nil
}

// Git uses this one-line pointer for linked checkouts, submodules and
// separate Git directories. Lock the same metadata even without a Git binary.
func lockGitDir(marker string) (string, error) {
	f, err := os.Open(marker)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	const maxSize = 64 << 10
	raw, err := io.ReadAll(io.LimitReader(f, maxSize+1))
	if err != nil {
		return "", err
	}
	target, ok := strings.CutPrefix(strings.TrimRight(string(raw), "\r\n"), "gitdir: ")
	if !ok || target == "" || len(raw) > maxSize || strings.ContainsAny(target, "\x00\r\n") {
		return "", errors.New("invalid Git directory pointer")
	}
	if !filepath.IsAbs(target) {
		// Resolve links before "..", as Git and the filesystem do.
		target = filepath.Dir(marker) + string(os.PathSeparator) + target
	}
	target, err = filepath.EvalSymlinks(target)
	if err != nil {
		return "", err
	}
	head, err := os.Stat(filepath.Join(target, "HEAD"))
	if err != nil {
		return "", err
	}
	if !head.Mode().IsRegular() {
		return "", errors.New("invalid Git directory HEAD")
	}
	return target, nil
}

func sessionCheckout(path string) (string, string, bool) {
	path = filepath.Clean(path)
	parent := filepath.Dir(path)
	control := filepath.Dir(parent)
	owner := filepath.Base(path)
	return filepath.Dir(control), owner, filepath.Base(parent) == "worktrees" && filepath.Base(control) == ".cloud-harness" && strings.HasPrefix(owner, "ses_") && runIDPattern.MatchString(owner)
}

func namedLock(dir, name string) (*os.File, error) {
	return os.OpenFile(filepath.Join(dir, "cloud-harness-"+name+".lock"), os.O_RDWR|os.O_CREATE, 0600)
}
