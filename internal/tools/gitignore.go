package tools

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type gitIgnoreRule struct {
	base    string
	re      *regexp.Regexp
	negate  bool
	dirOnly bool
}

type gitIgnoreMatcher struct {
	root string
	dirs map[string][]gitIgnoreRule
}

func newGitIgnoreMatcher(root string) (*gitIgnoreMatcher, error) {
	m := &gitIgnoreMatcher{
		root: filepath.Clean(root),
		dirs: make(map[string][]gitIgnoreRule),
	}
	if _, err := m.rulesForDir(m.root); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *gitIgnoreMatcher) rulesForDir(dir string) ([]gitIgnoreRule, error) {
	dir = filepath.Clean(dir)
	if rules, ok := m.dirs[dir]; ok {
		return rules, nil
	}
	var inherited []gitIgnoreRule
	if dir != m.root {
		var err error
		inherited, err = m.rulesForDir(filepath.Dir(dir))
		if err != nil {
			return nil, err
		}
	}
	rel, err := filepath.Rel(m.root, dir)
	if err != nil {
		return nil, err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, fmt.Errorf("gitignore directory is outside the workspace: %s", dir)
	}
	base := ""
	if rel != "." {
		base = filepath.ToSlash(rel)
	}
	local, err := readGitIgnore(filepath.Join(dir, ".gitignore"), base)
	if err != nil {
		return nil, err
	}
	rules := make([]gitIgnoreRule, 0, len(inherited)+len(local))
	rules = append(rules, inherited...)
	rules = append(rules, local...)
	m.dirs[dir] = rules
	return rules, nil
}

func (m *gitIgnoreMatcher) ignored(rel string, isDir bool) (bool, error) {
	parent := ""
	if i := strings.LastIndexByte(rel, '/'); i >= 0 {
		parent = rel[:i]
	}
	rules, err := m.rulesForDir(filepath.Join(m.root, filepath.FromSlash(parent)))
	if err != nil {
		return false, err
	}
	ignored := false
	for _, rule := range rules {
		if rule.matches(rel, isDir) {
			ignored = !rule.negate
		}
	}
	return ignored, nil
}

func (r gitIgnoreRule) matches(rel string, isDir bool) bool {
	if r.dirOnly && !isDir {
		return false
	}
	if r.base != "" {
		if rel == r.base {
			return false
		}
		prefix := r.base + "/"
		if !strings.HasPrefix(rel, prefix) {
			return false
		}
		rel = strings.TrimPrefix(rel, prefix)
	}
	return r.re.MatchString(rel)
}

func readGitIgnore(filePath, base string) ([]gitIgnoreRule, error) {
	info, err := os.Lstat(filePath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// Do not follow a symlinked or otherwise special .gitignore outside the
	// workspace boundary. Regular files are the only inputs we need to parse.
	if !info.Mode().IsRegular() {
		return nil, nil
	}
	f, err := os.Open(filePath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	var rules []gitIgnoreRule
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 4096), maxFileBytes)
	for scanner.Scan() {
		rule, ok, err := parseGitIgnoreLine(scanner.Text(), base)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", filePath, err)
		}
		if ok {
			rules = append(rules, rule)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read %s: %w", filePath, err)
	}
	return rules, nil
}

func parseGitIgnoreLine(line, base string) (gitIgnoreRule, bool, error) {
	line = strings.TrimSuffix(line, "\r")
	if line == "" || strings.HasPrefix(line, "#") {
		return gitIgnoreRule{}, false, nil
	}
	negate := strings.HasPrefix(line, "!")
	if negate {
		line = strings.TrimPrefix(line, "!")
	}
	line = trimGitIgnoreSpaces(line)
	if line == "" {
		return gitIgnoreRule{}, false, nil
	}
	dirOnly := strings.HasSuffix(line, "/")
	if dirOnly {
		line = strings.TrimSuffix(line, "/")
	}
	if line == "" {
		return gitIgnoreRule{}, false, nil
	}
	anchored := strings.HasPrefix(line, "/")
	if anchored {
		line = strings.TrimPrefix(line, "/")
	}
	if line == "" {
		return gitIgnoreRule{}, false, nil
	}
	pattern := line
	if !anchored && !strings.Contains(pattern, "/") {
		pattern = "**/" + pattern
	}
	re, err := globToRegex(pattern)
	if err != nil {
		return gitIgnoreRule{}, false, fmt.Errorf("invalid .gitignore pattern %q: %w", line, err)
	}
	return gitIgnoreRule{base: base, re: re, negate: negate, dirOnly: dirOnly}, true, nil
}

func trimGitIgnoreSpaces(s string) string {
	for len(s) > 0 && s[len(s)-1] == ' ' {
		backslashes := 0
		for i := len(s) - 2; i >= 0 && s[i] == '\\'; i-- {
			backslashes++
		}
		if backslashes%2 == 1 {
			break
		}
		s = s[:len(s)-1]
	}
	return s
}
