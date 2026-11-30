package workspaceroot

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

type fixture struct {
	base      string
	home      string
	workspace string
	configDir string
	dbDir     string
	dbPath    string
	roots     Roots
	warnings  []string
}

func newFixture(t *testing.T, configured []string, useConfigured bool, entryLimit int) fixture {
	t.Helper()
	base := canonicalDir(t, t.TempDir())
	home := mkdir(t, base, "home")
	workspace := mkdir(t, base, "workspace")
	configDir := mkdir(t, base, "config")
	dbDir := mkdir(t, base, "db")
	dbPath := filepath.Join(dbDir, "harness.db")
	roots, warnings, err := New(Options{
		Workspace: workspace, Home: home, ConfigDir: configDir, DBPath: dbPath,
		Configured: configured, UseConfigured: useConfigured, EntryLimit: entryLimit,
	})
	if err != nil {
		t.Fatal(err)
	}
	return fixture{base: base, home: home, workspace: workspace, configDir: configDir, dbDir: dbDir, dbPath: dbPath, roots: roots, warnings: warnings}
}

func canonicalDir(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Clean(resolved)
}

func mkdir(t *testing.T, parts ...string) string {
	t.Helper()
	path := filepath.Join(parts...)
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return canonicalDir(t, path)
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func requireDomain(t *testing.T, err error, code string) {
	t.Helper()
	if !domain.IsCode(err, code) {
		t.Fatalf("error code: got %v, want %s", err, code)
	}
}

func entryNames(entries []Entry) []string {
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name)
	}
	return names
}

func entryByName(t *testing.T, entries []Entry, name string) Entry {
	t.Helper()
	for _, entry := range entries {
		if entry.Name == name {
			return entry
		}
	}
	t.Fatalf("entry %q missing from %v", name, entryNames(entries))
	return Entry{}
}

func TestParseList(t *testing.T) {
	got := ParseList(" /a, ,/b,,/c with spaces ,")
	want := []string{"/a", "/b", "/c with spaces"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseList = %#v, want %#v", got, want)
	}
	if got := ParseList(" ,, "); len(got) != 0 {
		t.Fatalf("blank ParseList = %#v", got)
	}
}

func TestNewRootConfiguration(t *testing.T) {
	base := canonicalDir(t, t.TempDir())
	workspace := mkdir(t, base, "workspace")
	home := mkdir(t, base, "home")
	rootA := mkdir(t, base, "root-a")
	rootB := mkdir(t, base, "root-b")
	aliasA := filepath.Join(base, "alias-a")
	symlink(t, rootA, aliasA)
	fileRoot := filepath.Join(base, "file-root")
	writeFile(t, fileRoot, "not a directory")
	missing := filepath.Join(base, "missing")

	roots, warnings, err := New(Options{
		Workspace: workspace, Home: home, ConfigDir: filepath.Join(base, "config"), DBPath: filepath.Join(base, "db", "h.db"),
		Configured: []string{rootA, aliasA, missing, fileRoot, rootB, "relative-root"}, UseConfigured: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	wantAllowed := []string{workspace, rootA, rootB}
	if !reflect.DeepEqual(roots.Allowed, wantAllowed) {
		t.Fatalf("allowed roots = %#v, want %#v", roots.Allowed, wantAllowed)
	}
	if roots.Default != workspace {
		t.Fatalf("default = %q, want %q", roots.Default, workspace)
	}
	joined := strings.Join(warnings, "\n")
	for _, want := range []string{missing, fileRoot, "relative-root", "does not exist", "not a directory", "path must be absolute"} {
		if !strings.Contains(joined, want) {
			t.Errorf("warnings missing %q:\n%s", want, joined)
		}
	}

	roots, _, err = New(Options{Workspace: workspace, Home: home, ConfigDir: filepath.Join(base, "config"), DBPath: filepath.Join(base, "db", "h.db")})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(roots.Allowed, []string{workspace, home}) {
		t.Fatalf("default roots = %#v", roots.Allowed)
	}
	roots, _, err = New(Options{Workspace: workspace, Home: home, ConfigDir: filepath.Join(base, "config"), DBPath: filepath.Join(base, "db", "h.db"), Configured: []string{rootA}, UseConfigured: true})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(roots.Allowed, []string{workspace, rootA}) {
		t.Fatalf("explicit roots = %#v", roots.Allowed)
	}
}

func TestNewRejectsFilesystemRoot(t *testing.T) {
	base := canonicalDir(t, t.TempDir())
	workspace := mkdir(t, base, "workspace")
	home := mkdir(t, base, "home")
	for _, tc := range []struct {
		name      string
		workspace string
		root      string
	}{
		{name: "configured slash", workspace: workspace, root: "/"},
		{name: "configured symlink to slash", workspace: workspace, root: filepath.Join(base, "slash-link")},
		{name: "workspace slash", workspace: "/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if strings.HasSuffix(tc.root, "slash-link") {
				symlink(t, "/", tc.root)
			}
			_, _, err := New(Options{Workspace: tc.workspace, Home: home, ConfigDir: filepath.Join(base, "config"), DBPath: filepath.Join(base, "db", "h.db"), Configured: []string{tc.root}, UseConfigured: tc.workspace != "/"})
			if err == nil || !strings.Contains(err.Error(), "/ is never allowed") {
				t.Fatalf("New error = %v, want filesystem-root rejection", err)
			}
		})
	}
}

func TestInputValidation(t *testing.T) {
	f := newFixture(t, nil, false, 0)
	long := "/" + strings.Repeat("a", MaxPathLength)
	for _, tc := range []struct {
		name string
		path string
		want string
	}{
		{name: "empty", path: "", want: "path is empty"},
		{name: "blank after trim", path: " \t\n", want: "path is empty"},
		{name: "relative", path: "project", want: "path must be absolute"},
		{name: "dot relative", path: "../x", want: "path must be absolute"},
		{name: "NUL", path: "/tmp/\x00x", want: "NUL"},
		{name: "too long", path: long, want: "path is too long"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := f.roots.List(context.Background(), tc.path)
			requireDomain(t, err, domain.CodeInvalidArgument)
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("List error = %v, want %q", err, tc.want)
			}
			_, err = f.roots.Resolve(tc.path)
			requireDomain(t, err, domain.CodeInvalidArgument)
		})
	}
}

func TestContainmentAndDotDot(t *testing.T) {
	base := canonicalDir(t, t.TempDir())
	root := mkdir(t, base, "root")
	root2 := mkdir(t, base, "root2")
	home := mkdir(t, base, "home")
	mkdir(t, root, "a", "b")
	staying := mkdir(t, root, "a", "c")
	roots, _, err := New(Options{Workspace: root, Home: home, ConfigDir: filepath.Join(base, "config"), DBPath: filepath.Join(base, "db", "h.db")})
	if err != nil {
		t.Fatal(err)
	}

	inside, err := roots.List(context.Background(), filepath.Join(root, "a", "b", "..", "c"))
	if err != nil {
		t.Fatal(err)
	}
	if inside.Path != staying {
		t.Fatalf("dot-dot inside path = %q, want %q", inside.Path, staying)
	}
	for _, path := range []string{
		filepath.Join(root, "..", "root2"),
		root2,
		filepath.Join(base, "root2-missing"),
	} {
		_, err := roots.List(context.Background(), path)
		requireDomain(t, err, domain.CodeAuthDenied)
	}
}

func TestSymlinkRules(t *testing.T) {
	f := newFixture(t, nil, false, 0)
	target := mkdir(t, f.workspace, "inside", "target")
	outside := mkdir(t, f.base, "outside")
	symlink(t, outside, filepath.Join(f.workspace, "outside-link"))
	symlink(t, target, filepath.Join(f.workspace, "inside-link"))
	symlink(t, filepath.Join(f.workspace, "missing-target"), filepath.Join(f.workspace, "broken-link"))
	symlink(t, filepath.Join(f.workspace, "loop-b"), filepath.Join(f.workspace, "loop-a"))
	symlink(t, filepath.Join(f.workspace, "loop-a"), filepath.Join(f.workspace, "loop-b"))
	outsideFile := filepath.Join(outside, "file.txt")
	writeFile(t, outsideFile, "file")
	symlink(t, outsideFile, filepath.Join(f.workspace, "file-link"))

	listing, err := f.roots.List(context.Background(), f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	names := entryNames(listing.Entries)
	for _, absent := range []string{"outside-link", "broken-link", "loop-a", "loop-b", "file-link"} {
		for _, name := range names {
			if name == absent {
				t.Fatalf("%s was listed: %v", absent, names)
			}
		}
	}
	linked := entryByName(t, listing.Entries, "inside-link")
	if !linked.Symlink || linked.Path != target || !linked.Selectable {
		t.Fatalf("inside symlink entry = %+v, target %q", linked, target)
	}

	_, err = f.roots.List(context.Background(), filepath.Join(f.workspace, "outside-link"))
	requireDomain(t, err, domain.CodeAuthDenied)
	resolved, err := f.roots.List(context.Background(), filepath.Join(f.workspace, "inside-link"))
	if err != nil {
		t.Fatal(err)
	}
	if resolved.Path != target {
		t.Fatalf("requested inside symlink = %q, want %q", resolved.Path, target)
	}
}

func TestMissingAndFileAreNotFound(t *testing.T) {
	f := newFixture(t, nil, false, 0)
	file := filepath.Join(f.workspace, "file.txt")
	writeFile(t, file, "not a directory")
	for _, tc := range []struct {
		name string
		path string
		want string
	}{
		{name: "missing", path: filepath.Join(f.workspace, "missing"), want: "directory not found"},
		{name: "file", path: file, want: "path is not a directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := f.roots.List(context.Background(), tc.path)
			requireDomain(t, err, domain.CodeNotFound)
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("List error = %v, want %q", err, tc.want)
			}
			_, err = f.roots.Resolve(tc.path)
			requireDomain(t, err, domain.CodeNotFound)
		})
	}
}

func TestDeniedDirectoriesHiddenAndRefused(t *testing.T) {
	base := canonicalDir(t, t.TempDir())
	workspace := mkdir(t, base, "workspace")
	home := mkdir(t, base, "home")
	configDir := mkdir(t, base, "config")
	dbDir := mkdir(t, base, "db")
	mkdir(t, base, ".git")
	mkdir(t, base, ".cloud-harness")
	mkdir(t, home, ".ssh")
	mkdir(t, home, ".config", "gh")
	visible := mkdir(t, base, "visible")
	harmless := mkdir(t, base, "linktest", "harmless")
	symlink(t, harmless, filepath.Join(base, "linktest", ".git"))
	symlink(t, configDir, filepath.Join(base, "config-link"))
	roots, _, err := New(Options{
		Workspace: workspace, Home: home, ConfigDir: configDir, DBPath: filepath.Join(dbDir, "harness.db"),
		Configured: []string{base}, UseConfigured: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	baseListing, err := roots.List(context.Background(), base)
	if err != nil {
		t.Fatal(err)
	}
	baseNames := entryNames(baseListing.Entries)
	for _, want := range []string{"home", "visible", "workspace", "linktest"} {
		entryByName(t, baseListing.Entries, want)
	}
	for _, denied := range []string{".git", ".cloud-harness", "config", "db", "config-link"} {
		for _, name := range baseNames {
			if name == denied {
				t.Fatalf("denied entry %s was listed in %v", denied, baseNames)
			}
		}
	}
	homeListing, err := roots.List(context.Background(), home)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range entryNames(homeListing.Entries) {
		if name == ".ssh" || name == ".config" {
			t.Fatalf("denied home entry %s was listed", name)
		}
	}
	linkListing, err := roots.List(context.Background(), filepath.Join(base, "linktest"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range entryNames(linkListing.Entries) {
		if name == ".git" {
			t.Fatalf("symlink named .git was listed")
		}
	}
	if entryByName(t, baseListing.Entries, "visible").Path != visible {
		t.Fatalf("visible entry has wrong canonical path")
	}

	deniedPaths := []string{
		filepath.Join(base, ".git"),
		filepath.Join(base, ".git", "objects"),
		filepath.Join(base, ".cloud-harness"),
		filepath.Join(base, ".cloud-harness", "worktrees"),
		filepath.Join(base, "linktest", ".git"),
		filepath.Join(base, "config-link"),
		configDir,
		filepath.Join(configDir, "missing-child"),
		dbDir,
		filepath.Join(dbDir, "missing-child"),
		filepath.Join(home, ".ssh"),
		filepath.Join(home, ".ssh", "missing-child"),
		filepath.Join(home, ".config"),
		filepath.Join(home, ".config", "gh"),
		filepath.Join(home, ".gnupg"),
		filepath.Join(home, ".aws"),
		filepath.Join(home, ".azure"),
		filepath.Join(home, ".kube"),
		filepath.Join(home, ".docker"),
		filepath.Join(home, ".password-store"),
		filepath.Join(home, ".netrc"),
		filepath.Join(home, ".config", "gcloud"),
		filepath.Join(home, ".local", "share", "keyrings"),
	}
	for _, path := range deniedPaths {
		_, err := roots.List(context.Background(), path)
		requireDomain(t, err, domain.CodeAuthDenied)
		_, err = roots.Resolve(path)
		requireDomain(t, err, domain.CodeAuthDenied)
	}
}

func TestNoExistenceOracleInDeniedErrors(t *testing.T) {
	f := newFixture(t, nil, false, 0)
	outsideExisting := mkdir(t, f.base, "outside-existing")
	mkdir(t, f.home, ".ssh")
	paths := []string{
		outsideExisting,
		filepath.Join(f.base, "outside-missing"),
		filepath.Join(f.home, ".ssh"),
		filepath.Join(f.home, ".aws"),
	}
	messages := map[string]int{}
	for _, path := range paths {
		_, err := f.roots.List(context.Background(), path)
		requireDomain(t, err, domain.CodeAuthDenied)
		messages[err.(*domain.Error).Message]++
	}
	if len(messages) != 1 {
		t.Fatalf("denied errors leak existence through distinct messages: %#v", messages)
	}
}

func TestSelectabilityAndResolve(t *testing.T) {
	f := newFixture(t, nil, false, 0)
	project := mkdir(t, f.home, "projects", "demo")

	workspaceListing, err := f.roots.List(context.Background(), f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	if !workspaceListing.Selectable {
		t.Fatalf("workspace root should be selectable: %+v", workspaceListing)
	}
	homeListing, err := f.roots.List(context.Background(), f.home)
	if err != nil {
		t.Fatal(err)
	}
	if homeListing.Selectable {
		t.Fatalf("home itself must not be selectable")
	}
	projects := entryByName(t, homeListing.Entries, "projects")
	if !projects.Selectable {
		t.Fatalf("home child should be selectable: %+v", projects)
	}

	got, err := f.roots.Resolve(project)
	if err != nil || got != project {
		t.Fatalf("Resolve(project) = %q, %v; want %q", got, err, project)
	}
	for _, path := range []string{f.home, "/"} {
		_, err := f.roots.Resolve(path)
		requireDomain(t, err, domain.CodeAuthDenied)
	}
}

func TestSortingHiddenGitAndDirectoriesOnly(t *testing.T) {
	f := newFixture(t, nil, false, 0)
	for _, name := range []string{"z", "A", "_mid", "10", ".hidden", "repo-dir", "repo-file"} {
		mkdir(t, f.workspace, name)
	}
	mkdir(t, f.workspace, "repo-dir", ".git")
	writeFile(t, filepath.Join(f.workspace, "repo-file", ".git"), "gitdir: elsewhere")
	writeFile(t, filepath.Join(f.workspace, "aaa-file"), "files are not entries")

	listing, err := f.roots.List(context.Background(), f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{".hidden", "10", "A", "_mid", "repo-dir", "repo-file", "z"}
	if got := entryNames(listing.Entries); !reflect.DeepEqual(got, want) {
		t.Fatalf("entry names = %#v, want %#v", got, want)
	}
	if !entryByName(t, listing.Entries, ".hidden").Hidden {
		t.Fatalf(".hidden did not carry hidden=true")
	}
	if entryByName(t, listing.Entries, "10").Hidden {
		t.Fatalf("10 unexpectedly carries hidden=true")
	}
	if !entryByName(t, listing.Entries, "repo-dir").Git {
		t.Fatalf("directory .git was not detected")
	}
	if !entryByName(t, listing.Entries, "repo-file").Git {
		t.Fatalf("file .git was not detected")
	}
	if entryByName(t, listing.Entries, "z").Git {
		t.Fatalf("ordinary directory unexpectedly carries git=true")
	}
	for _, entry := range listing.Entries {
		if entry.Name == "aaa-file" {
			t.Fatalf("file was listed as an entry: %+v", entry)
		}
	}
}

func TestCrumbsAndParentStopAtRoot(t *testing.T) {
	base := canonicalDir(t, t.TempDir())
	workspace := mkdir(t, base, "workspace")
	home := mkdir(t, base, "home")
	root := mkdir(t, base, "browse-root")
	deep := mkdir(t, root, "a", "b")
	roots, _, err := New(Options{
		Workspace: workspace, Home: home, ConfigDir: filepath.Join(base, "config"), DBPath: filepath.Join(base, "db", "h.db"),
		Configured: []string{root}, UseConfigured: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	atRoot, err := roots.List(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if atRoot.Parent != "" {
		t.Fatalf("root parent = %q, want empty", atRoot.Parent)
	}
	if len(atRoot.Crumbs) != 1 || atRoot.Crumbs[0].Path != root || atRoot.Crumbs[0].Name != filepath.Base(root) {
		t.Fatalf("root crumbs = %+v", atRoot.Crumbs)
	}

	atDeep, err := roots.List(context.Background(), deep)
	if err != nil {
		t.Fatal(err)
	}
	if atDeep.Parent != filepath.Dir(deep) {
		t.Fatalf("deep parent = %q, want %q", atDeep.Parent, filepath.Dir(deep))
	}
	wantCrumbs := []Crumb{
		{Name: filepath.Base(root), Path: root},
		{Name: "a", Path: filepath.Join(root, "a")},
		{Name: "b", Path: deep},
	}
	if !reflect.DeepEqual(atDeep.Crumbs, wantCrumbs) {
		t.Fatalf("deep crumbs = %+v, want %+v", atDeep.Crumbs, wantCrumbs)
	}
}

func TestTruncationUsesInjectedCapAndHiddenEntries(t *testing.T) {
	f := newFixture(t, nil, false, 3)
	for _, name := range []string{"m", ".a", "z", "b", "c"} {
		mkdir(t, f.workspace, name)
	}
	writeFile(t, filepath.Join(f.workspace, "0-file"), "files do not count")
	listing, err := f.roots.List(context.Background(), f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	if !listing.Truncated {
		t.Fatalf("listing should be truncated: %+v", listing)
	}
	if got, want := entryNames(listing.Entries), []string{".a", "b", "c"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("truncated entries = %#v, want %#v", got, want)
	}

	filesDir := mkdir(t, f.workspace, "files-dir")
	for _, name := range []string{"a", "b", "c"} {
		mkdir(t, filesDir, name)
	}
	for _, name := range []string{"0", "1", "2", "3", "4"} {
		writeFile(t, filepath.Join(filesDir, name), "file")
	}
	fileListing, err := f.roots.List(context.Background(), filesDir)
	if err != nil {
		t.Fatal(err)
	}
	if fileListing.Truncated {
		t.Fatalf("files counted toward the entry cap: %+v", fileListing)
	}
	if got, want := entryNames(fileListing.Entries), []string{"a", "b", "c"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("files-dir entries = %#v, want %#v", got, want)
	}
}

func TestListObservesContextCancellation(t *testing.T) {
	f := newFixture(t, nil, false, 0)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := f.roots.List(ctx, f.workspace)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("List error = %v, want context.Canceled", err)
	}
}

func TestUnreadableDirectoryIsDenied(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read directories without permission bits")
	}
	f := newFixture(t, nil, false, 0)
	blocked := mkdir(t, f.workspace, "blocked")
	if err := os.Chmod(blocked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(blocked, 0o755) })
	_, err := f.roots.List(context.Background(), blocked)
	requireDomain(t, err, domain.CodeAuthDenied)
}

// A harness config or database directory that is an allowed root, or contains
// one, must not hide that root; it is only refused as a selection. This is the
// preview layout --workspace /x/workspace --db /x/preview.db, and a database
// kept directly in the service home.
func TestHarnessDirectoryContainingRootStaysBrowsable(t *testing.T) {
	base := canonicalDir(t, t.TempDir())
	home := mkdir(t, base, "home")
	workspace := mkdir(t, base, "workspace")
	mkdir(t, workspace, "sub")
	mkdir(t, home, "proj")
	cases := []struct {
		name       string
		dbPath     string
		configDir  string
		listed     string
		wantChild  string
		unselected string
	}{
		{name: "db beside workspace", dbPath: filepath.Join(base, "preview.db"), configDir: filepath.Join(base, "cfg"), listed: workspace, wantChild: "sub", unselected: base},
		{name: "db directly in home", dbPath: filepath.Join(home, "h.db"), configDir: filepath.Join(base, "cfg"), listed: home, wantChild: "proj", unselected: home},
		{name: "config dir is home", dbPath: filepath.Join(base, "db", "h.db"), configDir: home, listed: home, wantChild: "proj", unselected: home},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			roots, _, err := New(Options{Workspace: workspace, Home: home, ConfigDir: tc.configDir, DBPath: tc.dbPath})
			if err != nil {
				t.Fatal(err)
			}
			listing, err := roots.List(context.Background(), tc.listed)
			if err != nil {
				t.Fatalf("List(%s): %v", tc.listed, err)
			}
			found := false
			for _, entry := range listing.Entries {
				found = found || entry.Name == tc.wantChild
			}
			if !found {
				t.Fatalf("child %q missing from %+v", tc.wantChild, listing.Entries)
			}
			if roots.selectable(tc.unselected) {
				t.Fatalf("%s must not be selectable", tc.unselected)
			}
			if tc.unselected == tc.listed && listing.Selectable {
				t.Fatalf("listing of %s reported selectable", tc.listed)
			}
		})
	}
	// The server default workspace stays selectable even when it holds the database.
	roots, _, err := New(Options{Workspace: workspace, Home: home, ConfigDir: filepath.Join(base, "cfg"), DBPath: filepath.Join(workspace, "harness.db")})
	if err != nil {
		t.Fatal(err)
	}
	if listing, err := roots.List(context.Background(), workspace); err != nil || !listing.Selectable {
		t.Fatalf("default workspace must stay selectable: %+v %v", listing, err)
	}
	// A database directory outside every root is still denied as a subtree.
	dbDir := mkdir(t, base, "db")
	roots, _, err = New(Options{Workspace: workspace, Home: home, ConfigDir: filepath.Join(base, "cfg"), DBPath: filepath.Join(dbDir, "h.db"), Configured: []string{base}, UseConfigured: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := roots.List(context.Background(), dbDir); !domain.IsCode(err, domain.CodeAuthDenied) {
		t.Fatalf("db dir inside a root but containing none must be denied, got %v", err)
	}
}
