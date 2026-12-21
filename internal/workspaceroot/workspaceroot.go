// Package workspaceroot configures the directories a serve process exposes to
// the workspace picker and safely browses one directory level at a time.
package workspaceroot

import (
	"container/heap"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/pathutil"
)

const (
	// MaxEntries is the production cap for one directory listing. Hidden
	// entries count toward it; files and entries suppressed by the deny rules
	// are not listing entries at all.
	MaxEntries = 1000
	// MaxPathLength bounds one API path in bytes.
	MaxPathLength = 4096
	// ListTimeout bounds one HTTP listing request.
	ListTimeout = 2 * time.Second
	// readDirBatch bounds the temporary memory used while scanning a directory.
	readDirBatch = 128
)

// DenyRule describes one kind of directory that is never browsable or
// selectable. Exactly one field is meaningful in each entry: Absolute is a
// canonical absolute directory and everything under it; HomeRelative is a
// slash-separated path under the service user's home; Segment matches any exact
// path segment; ConfigDir and DBDir select those harness-specific directories.
type DenyRule struct {
	Absolute     string
	HomeRelative string
	Segment      string
	ConfigDir    bool
	DBDir        bool
}

// DenyRules is the single canonical deny list for workspace browsing now and
// workspace selection validation in PR-2. It is deliberately broader than the
// containment check: even when an operator allows a root that contains one of
// these directories, the directory and everything under it stays hidden. The
// whole home .config directory is denied because many applications store
// tokens there; the gcloud and gh entries remain explicit defense in depth.
// .netrc is normally a file, but a directory by that name is protected too.
var DenyRules = []DenyRule{
	{Absolute: "/proc"},
	{Absolute: "/sys"},
	{Absolute: "/dev"},
	{Absolute: "/boot"},
	{Absolute: "/etc"},
	{Absolute: "/root"},
	{Absolute: "/var/lib"},
	{HomeRelative: ".ssh"},
	{HomeRelative: ".gnupg"},
	{HomeRelative: ".aws"},
	{HomeRelative: ".azure"},
	{HomeRelative: ".kube"},
	{HomeRelative: ".docker"},
	{HomeRelative: ".password-store"},
	{HomeRelative: ".netrc"},
	{HomeRelative: ".config"},
	{HomeRelative: ".config/gcloud"},
	{HomeRelative: ".config/gh"},
	{HomeRelative: ".local/share/keyrings"},
	{ConfigDir: true},
	{DBDir: true},
	{Segment: ".git"},
	{Segment: ".cloud-harness"},
}

// Options configures Roots. Home, ConfigDir, and DBPath are injected so tests
// do not depend on the service machine. Configured replaces the default home
// root when UseConfigured is true; Workspace is always considered separately.
// EntryLimit is optional test infrastructure and is clamped to MaxEntries.
type Options struct {
	Workspace     string
	Home          string
	ConfigDir     string
	DBPath        string
	Configured    []string
	UseConfigured bool
	EntryLimit    int
}

// Roots contains canonical allowed roots and the derived deny configuration.
type Roots struct {
	Allowed   []string
	Default   string
	Home      string
	ConfigDir string
	DBDir     string
	Denied    []string

	deniedSegments map[string]bool
	// unselectable holds harness directories that contain an allowed root.
	// Denying them as subtrees would hide that whole root (for example
	// --workspace /srv/x/ws with --db /srv/x/harness.db), so they are only
	// refused as a workspace selection.
	unselectable map[string]bool
	entryLimit   int
}

// Crumb is one breadcrumb segment from an allowed root to the listed path.
type Crumb struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// Entry is one child directory in a listing. Path is canonical; for a symlink
// entry it is the canonical target, not the symlink's own location.
type Entry struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	Hidden     bool   `json:"hidden"`
	Git        bool   `json:"git"`
	Symlink    bool   `json:"symlink"`
	Selectable bool   `json:"selectable"`
}

// Listing is one canonical directory level.
type Listing struct {
	Path       string  `json:"path"`
	Parent     string  `json:"parent,omitempty"`
	Crumbs     []Crumb `json:"crumbs"`
	Entries    []Entry `json:"entries"`
	Truncated  bool    `json:"truncated"`
	Selectable bool    `json:"selectable"`
}

// ParseList parses CLOUD_HARNESS_WORKSPACE_ROOTS. The separator is a comma;
// blank entries are ignored. A comma cannot be escaped, so paths containing
// commas must be configured with repeated --workspace-root flags instead.
func ParseList(value string) []string {
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if path := strings.TrimSpace(part); path != "" {
			out = append(out, path)
		}
	}
	return out
}

// New canonicalizes the workspace and root configuration. Missing or
// non-directory candidates are dropped and reported as warnings. A candidate
// that resolves to / is never accepted: an explicit root or the server
// workspace makes configuration invalid, while an unconfigured service home of
// / is dropped because it was implicit rather than configured.
func New(opts Options) (Roots, []string, error) {
	workspace := opts.Workspace
	if workspace == "" {
		workspace = "."
	}
	defaultPath, err := canonicalRootInput(workspace, true)
	if err != nil {
		return Roots{}, nil, fmt.Errorf("workspace root %q cannot be resolved: %w", workspace, err)
	}

	type candidateKind int
	const (
		workspaceCandidate candidateKind = iota
		homeCandidate
		configuredCandidate
	)
	type candidate struct {
		raw  string
		kind candidateKind
	}
	candidates := []candidate{{raw: workspace, kind: workspaceCandidate}}
	if opts.UseConfigured {
		for _, configured := range opts.Configured {
			candidates = append(candidates, candidate{raw: configured, kind: configuredCandidate})
		}
	} else if opts.Home != "" {
		candidates = append(candidates, candidate{raw: opts.Home, kind: homeCandidate})
	}

	warnings := make([]string, 0)
	allowed := make([]string, 0, len(candidates))
	seen := map[string]bool{}
	for _, item := range candidates {
		canonical, err := canonicalRootInput(item.raw, item.kind == workspaceCandidate)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("workspace root %q dropped: %v", item.raw, err))
			continue
		}
		if canonical == "/" {
			if item.kind == homeCandidate {
				warnings = append(warnings, fmt.Sprintf("workspace root %q dropped: / is never allowed as a workspace root", item.raw))
				continue
			}
			return Roots{}, warnings, fmt.Errorf("workspace root %q resolves to /; / is never allowed as a workspace root", item.raw)
		}
		info, err := os.Stat(canonical)
		if err != nil {
			reason := "cannot be inspected"
			if os.IsNotExist(err) {
				reason = "does not exist"
			}
			warnings = append(warnings, fmt.Sprintf("workspace root %q dropped: %s", item.raw, reason))
			continue
		}
		if !info.IsDir() {
			warnings = append(warnings, fmt.Sprintf("workspace root %q dropped: not a directory", item.raw))
			continue
		}
		if seen[canonical] {
			continue
		}
		seen[canonical] = true
		allowed = append(allowed, canonical)
	}

	home := canonicalBase(opts.Home, false)
	configDir := canonicalBase(opts.ConfigDir, false)
	dbPath := canonicalBase(opts.DBPath, true)
	dbDir := ""
	if dbPath != "" {
		dbDir = filepath.Dir(dbPath)
	}
	denied, segments, unselectable := compileDenyRules(home, configDir, dbDir, allowed)
	limit := opts.EntryLimit
	if limit <= 0 || limit > MaxEntries {
		limit = MaxEntries
	}
	return Roots{
		Allowed:        allowed,
		Default:        defaultPath,
		Home:           home,
		ConfigDir:      configDir,
		DBDir:          dbDir,
		Denied:         denied,
		deniedSegments: segments,
		unselectable:   unselectable,
		entryLimit:     limit,
	}, warnings, nil
}

// Resolve validates input as a workspace selection. It returns the canonical
// existing directory only when it is inside an allowed root, outside every
// denied directory, and selectable under the workspace rules.
func (r Roots) Resolve(input string) (string, error) {
	_, canonical, _, err := r.browsePath(input)
	if err != nil {
		return "", err
	}
	if !r.selectable(canonical) {
		return "", deniedError()
	}
	info, err := os.Stat(canonical)
	if err != nil {
		if os.IsNotExist(err) {
			return "", domain.E(domain.CodeNotFound, "directory not found")
		}
		return "", deniedError()
	}
	if !info.IsDir() {
		return "", domain.E(domain.CodeNotFound, "path is not a directory")
	}
	return canonical, nil
}

// List reads one directory level. Path must be absolute; containment is checked
// after symbolic links are resolved, while deny rules cover both the lexical
// request and the canonical target.
func (r Roots) List(ctx context.Context, input string) (Listing, error) {
	_, canonical, root, err := r.browsePath(input)
	if err != nil {
		return Listing{}, err
	}
	info, err := os.Stat(canonical)
	if err != nil {
		if os.IsNotExist(err) {
			return Listing{}, domain.E(domain.CodeNotFound, "directory not found")
		}
		return Listing{}, deniedError()
	}
	if !info.IsDir() {
		return Listing{}, domain.E(domain.CodeNotFound, "path is not a directory")
	}
	dir, err := os.Open(canonical)
	if err != nil {
		if os.IsNotExist(err) {
			return Listing{}, domain.E(domain.CodeNotFound, "directory not found")
		}
		if os.IsPermission(err) {
			return Listing{}, deniedError()
		}
		return Listing{}, err
	}
	defer func() { _ = dir.Close() }()

	entries, truncated, err := r.readEntries(ctx, dir, canonical)
	if err != nil {
		return Listing{}, err
	}
	out := Listing{
		Path:       canonical,
		Crumbs:     breadcrumbs(root, canonical),
		Entries:    entries,
		Truncated:  truncated,
		Selectable: r.selectable(canonical),
	}
	if parent := filepath.Dir(canonical); parent != canonical && r.containingRoot(parent) != "" {
		out.Parent = parent
	}
	return out, nil
}

// Create makes a new child directory inside an allowed parent directory and
// returns its canonical path.
func (r Roots) Create(parent, name string) (string, error) {
	clean, canonical, _, err := r.browsePath(parent)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(canonical)
	if err != nil {
		if os.IsNotExist(err) {
			return "", domain.E(domain.CodeNotFound, "parent directory not found")
		}
		return "", deniedError()
	}
	if !info.IsDir() {
		return "", domain.E(domain.CodeNotFound, "parent path is not a directory")
	}
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || trimmed == "." || trimmed == ".." {
		return "", domain.E(domain.CodeInvalidArgument, "workspace name is invalid")
	}
	if strings.IndexByte(trimmed, 0) >= 0 || strings.ContainsAny(trimmed, `/\`) {
		return "", domain.E(domain.CodeInvalidArgument, "workspace name must be a single directory name")
	}
	if len(trimmed) > 255 {
		return "", domain.E(domain.CodeInvalidArgument, "workspace name is too long")
	}
	targetClean := filepath.Join(clean, trimmed)
	targetCanonical := filepath.Join(canonical, trimmed)
	if len(targetCanonical) > MaxPathLength {
		return "", domain.E(domain.CodeInvalidArgument, "path is too long")
	}
	if r.containingRoot(targetCanonical) == "" || r.isDenied(targetClean, targetCanonical) || !r.selectable(targetCanonical) {
		return "", deniedError()
	}
	if err := os.Mkdir(targetCanonical, 0o755); err != nil {
		if os.IsExist(err) {
			return "", domain.E(domain.CodeConflict, "workspace directory already exists")
		}
		if os.IsPermission(err) {
			return "", deniedError()
		}
		return "", err
	}
	return r.Resolve(targetCanonical)
}

func (r Roots) browsePath(input string) (clean, canonical, root string, err error) {
	clean, err = validateInputPath(input)
	if err != nil {
		return "", "", "", err
	}
	canonical, err = pathutil.EvalPath(clean)
	if err != nil {
		return "", "", "", deniedError()
	}
	root = r.containingRoot(canonical)
	if root == "" || r.isDenied(clean, canonical) {
		return "", "", "", deniedError()
	}
	return clean, canonical, root, nil
}

func validateInputPath(input string) (string, error) {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return "", domain.E(domain.CodeInvalidArgument, "path is empty")
	}
	if strings.IndexByte(trimmed, 0) >= 0 {
		return "", domain.E(domain.CodeInvalidArgument, "path contains a NUL byte")
	}
	if len(trimmed) > MaxPathLength {
		return "", domain.E(domain.CodeInvalidArgument, "path is too long")
	}
	if !filepath.IsAbs(trimmed) {
		return "", domain.E(domain.CodeInvalidArgument, "path must be absolute")
	}
	return filepath.Clean(trimmed), nil
}

func deniedError() *domain.Error {
	return domain.E(domain.CodeAuthDenied, "path is not an allowed workspace directory")
}

func canonicalRootInput(raw string, allowRelative bool) (string, error) {
	if raw == "" {
		return "", errors.New("path is empty")
	}
	if strings.IndexByte(raw, 0) >= 0 {
		return "", errors.New("path contains a NUL byte")
	}
	p := raw
	if !filepath.IsAbs(p) {
		if !allowRelative {
			return "", errors.New("path must be absolute")
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			return "", err
		}
		p = abs
	}
	return pathutil.EvalPath(filepath.Clean(p))
}

// canonicalBase canonicalizes an injected machine path. Missing final elements
// are permitted so deny rules still cover paths created later; if resolution
// itself fails, the clean absolute spelling is safer than dropping the rule.
func canonicalBase(path string, allowRelative bool) string {
	if path == "" || strings.IndexByte(path, 0) >= 0 {
		return ""
	}
	p := path
	if !filepath.IsAbs(p) {
		if !allowRelative {
			return ""
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			return ""
		}
		p = abs
	}
	p = filepath.Clean(p)
	resolved, err := pathutil.EvalPath(p)
	if err != nil {
		return p
	}
	return resolved
}

// compileDenyRules expands DenyRules. The Cloud Harness config and database
// directories are machine-specific: when one of them is an allowed root or an
// ancestor of one, it is returned as unselectable instead of denied, so the
// root stays browsable while the harness directory itself cannot be chosen.
// Its .git/.cloud-harness internals and the database file remain protected by
// the segment rules and by directory-only listings.
func compileDenyRules(home, configDir, dbDir string, allowed []string) ([]string, map[string]bool, map[string]bool) {
	unselectable := map[string]bool{}
	containsRoot := func(path string) bool {
		for _, root := range allowed {
			if pathutil.Inside(path, root) {
				return true
			}
		}
		return false
	}
	addHarness := func(path string, add func(string)) {
		if path == "" || !filepath.IsAbs(path) {
			return
		}
		if containsRoot(filepath.Clean(path)) || containsRoot(canonicalBase(path, false)) {
			unselectable[filepath.Clean(path)] = true
			if resolved := canonicalBase(path, false); resolved != "" {
				unselectable[resolved] = true
			}
			return
		}
		add(path)
	}
	paths := map[string]bool{}
	segments := map[string]bool{}
	addPath := func(path string) {
		if path == "" || !filepath.IsAbs(path) {
			return
		}
		clean := filepath.Clean(path)
		paths[clean] = true
		if resolved := canonicalBase(clean, false); resolved != "" {
			paths[resolved] = true
		}
	}
	for _, rule := range DenyRules {
		switch {
		case rule.Absolute != "":
			addPath(rule.Absolute)
		case rule.HomeRelative != "":
			if home != "" {
				addPath(filepath.Join(home, filepath.FromSlash(rule.HomeRelative)))
			}
		case rule.Segment != "":
			segments[rule.Segment] = true
		case rule.ConfigDir:
			addHarness(configDir, addPath)
		case rule.DBDir:
			addHarness(dbDir, addPath)
		}
	}
	out := make([]string, 0, len(paths))
	for path := range paths {
		out = append(out, path)
	}
	sort.Strings(out)
	return out, segments, unselectable
}

func (r Roots) containingRoot(canonical string) string {
	best := ""
	for _, root := range r.Allowed {
		if pathutil.Inside(root, canonical) && len(root) > len(best) {
			best = root
		}
	}
	return best
}

func (r Roots) isDenied(lexical, canonical string) bool {
	for _, path := range []string{lexical, canonical} {
		if path == "" {
			continue
		}
		if r.hasDeniedSegment(path) {
			return true
		}
		for _, denied := range r.Denied {
			if pathutil.Inside(denied, path) {
				return true
			}
		}
	}
	return false
}

func (r Roots) hasDeniedSegment(path string) bool {
	for _, segment := range strings.Split(filepath.ToSlash(filepath.Clean(path)), "/") {
		if r.deniedSegments[segment] {
			return true
		}
	}
	return false
}

func (r Roots) selectable(canonical string) bool {
	if canonical == "/" {
		return false
	}
	// The operator's --workspace is the server default today; it stays
	// selectable even when it is $HOME or holds the database.
	if r.Default != "" && canonical == r.Default {
		return true
	}
	if r.unselectable[canonical] {
		return false
	}
	return r.Home == "" || canonical != r.Home
}

func breadcrumbs(root, canonical string) []Crumb {
	crumbs := make([]Crumb, 0, 1)
	if root == "" {
		return crumbs
	}
	crumbs = append(crumbs, Crumb{Name: filepath.Base(root), Path: root})
	rel, err := filepath.Rel(root, canonical)
	if err != nil || rel == "." {
		return crumbs
	}
	current := root
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if part == "" || part == "." || part == ".." {
			continue
		}
		current = filepath.Join(current, part)
		crumbs = append(crumbs, Crumb{Name: filepath.Base(current), Path: current})
	}
	return crumbs
}

func (r Roots) limit() int {
	if r.entryLimit <= 0 || r.entryLimit > MaxEntries {
		return MaxEntries
	}
	return r.entryLimit
}

// readEntries keeps only the lexicographically smallest limit+1 eligible
// entries in a max-heap while streaming the directory in fixed-size batches.
// Memory therefore stays bounded by the cap rather than by the directory size.
func (r Roots) readEntries(ctx context.Context, dir *os.File, parent string) ([]Entry, bool, error) {
	limit := r.limit()
	candidates := &entryHeap{}
	heap.Init(candidates)
	count := 0
	for {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		batch, err := dir.ReadDir(readDirBatch)
		for _, item := range batch {
			if err := ctx.Err(); err != nil {
				return nil, false, err
			}
			entry, ok := r.entry(parent, item)
			if !ok {
				continue
			}
			count++
			if candidates.Len() < limit+1 {
				heap.Push(candidates, entry)
			} else if entry.Name < (*candidates)[0].Name {
				_ = heap.Pop(candidates)
				heap.Push(candidates, entry)
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if os.IsPermission(err) {
				return nil, false, deniedError()
			}
			return nil, false, err
		}
		if len(batch) == 0 {
			break
		}
	}
	all := make([]Entry, 0, candidates.Len())
	for candidates.Len() > 0 {
		all = append(all, heap.Pop(candidates).(Entry))
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Name < all[j].Name })
	truncated := count > limit
	if truncated {
		all = all[:limit]
	}
	return all, truncated, nil
}

func (r Roots) entry(parent string, item os.DirEntry) (Entry, bool) {
	name := item.Name()
	if name == "" {
		return Entry{}, false
	}
	lexical := filepath.Join(parent, name)
	canonical := lexical
	isSymlink := item.Type()&os.ModeSymlink != 0
	isDir := item.IsDir()
	if item.Type() == 0 {
		// A zero type can mean a regular file, but some filesystems also leave
		// the type unknown. Lstat once so those filesystems still expose
		// directories and symlinks correctly.
		info, err := item.Info()
		if err != nil {
			return Entry{}, false
		}
		isSymlink = info.Mode()&os.ModeSymlink != 0
		isDir = info.IsDir()
	}
	if isSymlink {
		resolved, err := pathutil.EvalPath(lexical)
		if err != nil {
			return Entry{}, false
		}
		canonical = resolved
	} else if !isDir {
		return Entry{}, false
	}
	if r.containingRoot(canonical) == "" || r.isDenied(lexical, canonical) {
		return Entry{}, false
	}
	info, err := os.Stat(canonical)
	if err != nil || !info.IsDir() {
		return Entry{}, false
	}
	return Entry{
		Name:       name,
		Path:       canonical,
		Hidden:     strings.HasPrefix(name, "."),
		Git:        hasGitEntry(canonical),
		Symlink:    isSymlink,
		Selectable: r.selectable(canonical),
	}, true
}

func hasGitEntry(dir string) bool {
	info, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil && (info.IsDir() || info.Mode().IsRegular())
}

// entryHeap is a max-heap by name, so its root is the first entry to discard
// while retaining the lexicographically smallest cap+1 candidates.
type entryHeap []Entry

func (h entryHeap) Len() int           { return len(h) }
func (h entryHeap) Less(i, j int) bool { return h[i].Name > h[j].Name }
func (h entryHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *entryHeap) Push(x any)        { *h = append(*h, x.(Entry)) }
func (h *entryHeap) Pop() any {
	old := *h
	n := len(old)
	item := old[n-1]
	*h = old[:n-1]
	return item
}
