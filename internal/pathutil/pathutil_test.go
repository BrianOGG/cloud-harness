package pathutil

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEvalPathFollowsSymlinksIntoMissingTail(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "real")
	outside := filepath.Join(base, "outside")
	for _, dir := range []string{real, outside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(real, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	got, err := EvalPath(filepath.Join(link, "missing", "child"))
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(outside, "missing", "child")
	if got != want {
		t.Fatalf("EvalPath = %q, want %q", got, want)
	}
}

func TestEvalPathRejectsSymlinkLoop(t *testing.T) {
	base := t.TempDir()
	a := filepath.Join(base, "a")
	b := filepath.Join(base, "b")
	if err := os.Symlink(b, a); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(a, b); err != nil {
		t.Fatal(err)
	}
	if _, err := EvalPath(a); err == nil {
		t.Fatal("EvalPath accepted a symlink loop")
	}
}

func TestInsideUsesPathBoundaries(t *testing.T) {
	root := filepath.Join(string(filepath.Separator), "tmp", "x", "root")
	for _, tc := range []struct {
		name string
		path string
		want bool
	}{
		{name: "root itself", path: root, want: true},
		{name: "child", path: filepath.Join(root, "child"), want: true},
		{name: "parent", path: filepath.Dir(root), want: false},
		{name: "sibling prefix", path: root + "2", want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Inside(root, tc.path); got != tc.want {
				t.Fatalf("Inside(%q, %q) = %t, want %t", root, tc.path, got, tc.want)
			}
		})
	}
}
