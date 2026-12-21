//go:build linux || darwin

package context

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sampleBundle() SkillBundle {
	return SkillBundle{SkillOrigin: SkillOrigin{Owner: "team", Slug: "review", Version: "1.0"}, Files: map[string][]byte{
		"SKILL.md": []byte(reviewDoc), "refs/a.bin": {0, 1, 255}, "refs/b.txt": []byte("before"),
	}}
}
func previewBundle(t *testing.T, root string, b SkillBundle) BundlePlan {
	t.Helper()
	plan, err := ReviewSkillBundle(root, "project", b, "", "")
	if err != nil {
		t.Fatal(err)
	}
	return plan
}
func applyBundle(t *testing.T, root string, b SkillBundle, p BundlePlan) {
	t.Helper()
	if _, err := ReviewSkillBundle(root, "project", b, p.Digest, p.Revision); err != nil {
		t.Fatal(err)
	}
}
func TestSkillBundleUpdate(t *testing.T) {
	root := t.TempDir()
	b := sampleBundle()
	b.Files["refs/a.bin"] = bytes.Repeat([]byte{255}, MaxBundleBytes-len(reviewDoc)-len("before"))
	p := previewBundle(t, root, b)
	if len(p.Changes) != 3 || p.Revision != "" || p.Reason != "" {
		t.Fatalf("unexpected plan %+v", p)
	}
	if _, err := os.Stat(filepath.Join(root, skillDir)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("preview created files", err)
	}
	applyBundle(t, root, b, p)
	doc, err := OpenSkillDocument(root, "project", "review")
	if err != nil || doc.Origin == nil || *doc.Origin != b.SkillOrigin || doc.Modified || doc.Content != reviewDoc {
		t.Fatalf("provenance %+v %v", doc, err)
	}
	if got, err := os.ReadFile(filepath.Join(root, skillDir, "review", "refs", "a.bin")); err != nil || !bytes.Equal(got, b.Files["refs/a.bin"]) {
		t.Fatalf("asset length %d %v", len(got), err)
	}
	b.Version = "2.0"
	b.Files["refs/b.txt"] = []byte("after")
	b.Files["readme.txt"] = []byte("fresh")
	delete(b.Files, "refs/a.bin")
	next := previewBundle(t, root, b)
	if len(next.Changes) != 3 || next.Revision != p.Digest || next.Changes[1].Kind != "removed" || next.Changes[2].Before != "before" || next.Changes[2].After != "after" {
		t.Fatalf("update diff %+v", next)
	}
	_, err = ReviewSkillBundle(root, "project", b, next.Digest, "stale")
	requireSkillConflict(t, err)
	b.Files["readme.txt"] = []byte("substituted")
	_, err = ReviewSkillBundle(root, "project", b, next.Digest, next.Revision)
	requireSkillConflict(t, err)
	b.Files["readme.txt"] = []byte("fresh")
	applyBundle(t, root, b, next)
	p = previewBundle(t, root, b)
	if p.Revision != p.Digest || p.Reason != "" || len(p.Changes) != 0 {
		t.Fatalf("applied %+v", p)
	}
	b.Files["readme.txt"] = []byte("retagged")
	if p := previewBundle(t, root, b); p.Reason == "" {
		t.Fatal("allowed mutable release")
	}
}
func TestSkillBundleGuards(t *testing.T) {
	for _, tc := range []string{"extra", "empty directory", "content", "missing", "file link", "dir link", "edit race", "manual"} {
		t.Run(tc, func(t *testing.T) {
			root := t.TempDir()
			b := sampleBundle()
			p := previewBundle(t, root, b)
			if tc == "manual" {
				if _, err := SaveSkillDocument(root, "project", "", reviewDoc, ""); err != nil {
					t.Fatal(err)
				}
				_, err := ReviewSkillBundle(root, "project", b, p.Digest, p.Revision)
				requireSkillConflict(t, err)
				return
			}
			applyBundle(t, root, b, p)
			b.Version = "2.0"
			update := previewBundle(t, root, b)
			d := filepath.Join(root, skillDir, "review")
			f := filepath.Join(d, "refs", "b.txt")
			var err error
			switch tc {
			case "extra":
				err = os.WriteFile(filepath.Join(d, "extra"), nil, 0600)
			case "empty directory":
				err = os.Mkdir(filepath.Join(d, "extra"), 0700)
			case "content":
				err = os.WriteFile(f, []byte("changed"), 0600)
			case "missing":
				err = os.Remove(f)
			case "file link":
				if err = os.Remove(f); err == nil {
					err = os.Symlink(filepath.Join(t.TempDir(), "outside"), f)
				}
			case "dir link":
				if err = os.RemoveAll(filepath.Dir(f)); err == nil {
					err = os.Symlink(t.TempDir(), filepath.Dir(f))
				}
			case "edit race":
				_, err = SaveSkillDocument(root, "project", "review", reviewDoc+"edited", skillRevision(reviewDoc))
			}
			if err != nil {
				t.Fatal(err)
			}
			_, err = ReviewSkillBundle(root, "project", b, update.Digest, update.Revision)
			requireSkillConflict(t, err)
			doc, err := OpenSkillDocument(root, "project", "review")
			if err != nil || !doc.Modified || doc.Origin.Version != "1.0" {
				t.Fatalf("local change lost: %+v %v", doc, err)
			}
		})
	}
}
func TestSkillBundleUnsafePath(t *testing.T) {
	for _, paths := range [][]string{{"../a"}, {"/x"}, {"ref\\x"}, {"a//b"}, {"a/../b"}, {".git/config"}, {"CON.txt"}, {"x", "X"}, {"x", "x/y"}, {"x/y", "x"}, {"a/b", "A/c"}, {"x", "x"}, {"SKILL.md"}, {strings.Repeat("x/", 8) + "a"}} {
		if err := ValidateBundlePaths(append([]string{"SKILL.md"}, paths...)); err == nil {
			t.Errorf("accepted %v", paths)
		}
	}
}
