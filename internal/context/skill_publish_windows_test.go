package context

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsSkillBundleFirstInstallAndUpdatePreview(t *testing.T) {
	root := t.TempDir()
	b := SkillBundle{SkillOrigin: SkillOrigin{Owner: "team", Slug: "review", Version: "1.0"}, Files: map[string][]byte{"SKILL.md": []byte(reviewDoc)}}
	plan, err := ReviewSkillBundle(root, "project", b, "", "")
	if err != nil || plan.Reason != "" || !plan.ManualImport {
		t.Fatal(plan, err)
	}
	b.Files["refs/raw"] = []byte{1, 0, 255}
	plan, err = ReviewSkillBundle(root, "project", b, "", "")
	if err != nil || plan.ManualImport {
		t.Fatal(plan, err)
	}
	if _, err = ReviewSkillBundle(root, "project", b, plan.Digest, ""); err != nil {
		t.Fatal(err)
	}
	doc, err := OpenSkillDocument(root, "project", "review")
	if err != nil || doc.Modified || doc.Origin == nil || doc.Origin.Version != "1.0" {
		t.Fatal(doc, err)
	}
	b.Version = "2.0"
	delete(b.Files, "refs/raw")
	update, err := ReviewSkillBundle(root, "project", b, "", "")
	if err != nil || update.Reason == "" || update.ManualImport || len(update.Changes) != 1 {
		t.Fatal(update, err)
	}
	_, err = ReviewSkillBundle(root, "project", b, update.Digest, update.Revision)
	requireSkillConflict(t, err)
	data, err := os.ReadFile(filepath.Join(root, skillDir, "review", "refs", "raw"))
	if err != nil || string(data) != string([]byte{1, 0, 255}) {
		t.Fatal(data, err)
	}
}

func TestWindowsSkillBundlePublishRefusesExistingDirectory(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"stage", "existing"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	parent, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = parent.Close() }()
	if err := publishBundle(parent, "stage", "existing", false); !errors.Is(err, fs.ErrExist) {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "stage")); err != nil {
		t.Fatal(err)
	}
}
