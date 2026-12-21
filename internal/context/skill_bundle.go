package context

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

const (
	MaxBundleFiles   = 32
	MaxBundleBytes   = 512 << 10
	bundleRecordName = ".cloud-harness-origin.json"
)

type SkillOrigin struct {
	Owner   string `json:"owner"`
	Slug    string `json:"slug"`
	Version string `json:"version"`
}
type SkillBundle struct {
	SkillOrigin
	Files map[string][]byte
}
type bundleRecord struct {
	SkillOrigin
	Hashes map[string]string `json:"hashes"`
}
type BundleChange struct {
	Path    string `json:"path"`
	Kind    string `json:"kind"`
	Before  string `json:"before,omitempty"`
	After   string `json:"after,omitempty"`
	OldHash string `json:"old_sha256,omitempty"`
	NewHash string `json:"sha256,omitempty"`
}
type BundlePlan struct {
	Name         string         `json:"name"`
	ManualImport bool           `json:"manual_import,omitempty"`
	Digest       string         `json:"digest"`
	Revision     string         `json:"revision,omitempty"`
	Installed    *SkillOrigin   `json:"installed,omitempty"`
	Changes      []BundleChange `json:"changes"`
	Reason       string         `json:"reason,omitempty"`
}

var portablePart = regexp.MustCompile("^[A-Za-z0-9_][A-Za-z0-9._ -]{0,95}$")
var reservedPart = regexp.MustCompile("(?i)^(con|prn|aux|nul|com[1-9]|lpt[1-9])([.]|$)")

// Validate the entire tree before fetching bytes, including collisions on
// case-insensitive filesystems and a path that is both a file and directory.
func ValidateBundlePaths(paths []string) error {
	if len(paths) == 0 || len(paths) > MaxBundleFiles {
		return errors.New("版本须包含 1–32 个文件")
	}
	names := map[string]string{}
	files := map[string]bool{}
	for _, p := range paths {
		parts := strings.Split(p, "/")
		if len(p) > 240 || len(parts) > 8 {
			return errors.New("版本文件路径过长")
		}
		for i, part := range parts {
			if !portablePart.MatchString(part) || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") || reservedPart.MatchString(part) {
				return errors.New("版本包含不安全的文件路径")
			}
			prefix := strings.Join(parts[:i+1], "/")
			key := strings.ToLower(prefix)
			prior := names[key]
			if files[key] || prior != "" && (prior != prefix || i == len(parts)-1) {
				return errors.New("版本文件路径冲突")
			}
			names[key] = prefix
			if i == len(parts)-1 {
				files[key] = true
			}
		}
	}
	if !slices.Contains(paths, skillFile) {
		return errors.New("版本缺少根目录 SKILL.md")
	}
	return nil
}

func bundleSample(data []byte, offset int) string {
	if !utf8.Valid(data) || bytes.IndexFunc(data, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' }) >= 0 {
		return "（二进制文件）"
	}
	if len(data) <= 4096 {
		return string(data)
	}
	start := min(max(0, offset-128), len(data)-4096)
	for start > 0 && !utf8.RuneStart(data[start]) {
		start--
	}
	end := start + 4096
	for end < len(data) && !utf8.RuneStart(data[end]) {
		end--
	}
	sample := string(data[start:end])
	if start > 0 {
		sample = "…\n" + sample
	}
	if end < len(data) {
		sample += "\n…"
	}
	return sample
}

func bundleRead(dir *os.Root, name string, limit int64) ([]byte, error) {
	st, err := dir.Lstat(name)
	if err != nil {
		return nil, err
	}
	// Windows exposes the DOS read-only bit through Go permissions.
	expectedMode := fs.FileMode(0o600)
	if runtime.GOOS == "windows" {
		expectedMode = 0o666
	}
	if !st.Mode().IsRegular() || st.Mode().Perm() != expectedMode || st.Size() > limit {
		return nil, skillConflict()
	}
	f, err := dir.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	current, err := f.Stat()
	if err != nil || !os.SameFile(st, current) {
		return nil, skillConflict()
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(b)) > limit {
		return nil, skillConflict()
	}
	return b, err
}

func readBundleRecord(dir *os.Root) (r bundleRecord, rev string, err error) {
	data, err := bundleRead(dir, bundleRecordName, MaxSkillBytes)
	if err != nil {
		return r, "", err
	}
	if json.Unmarshal(data, &r) != nil || r.Owner == "" || r.Slug == "" || r.Version == "" || ValidateBundlePaths(slices.Collect(maps.Keys(r.Hashes))) != nil {
		return r, "", skillConflict()
	}
	return r, skillRevision(string(data)), nil
}

// Refuse updates for extra, removed or changed files (including links and
// empty directories). Read at most one more directory entry than expected.
func inspectBundle(root *os.Root, record bundleRecord) (map[string][]byte, error) {
	dirs := map[string]bool{".": true}
	for p := range record.Hashes {
		for d := path.Dir(p); d != "."; d = path.Dir(d) {
			dirs[d] = true
		}
	}
	out := map[string][]byte{}
	total := 0
	var walk func(*os.Root, string) error
	walk = func(dir *os.Root, prefix string) error {
		f, err := dir.Open(".")
		if err != nil {
			return err
		}
		entries, err := f.ReadDir(MaxBundleFiles + 2)
		_ = f.Close()
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		if len(entries) > MaxBundleFiles+1 {
			return skillConflict()
		}
		for _, e := range entries {
			p := path.Join(prefix, e.Name())
			if p == bundleRecordName {
				continue
			}
			if dirs[p] {
				child, err := skillSubdir(dir, e.Name(), false, false)
				if err != nil {
					return err
				}
				err = walk(child, p)
				_ = child.Close()
				if err != nil {
					return err
				}
				continue
			}
			hash, expected := record.Hashes[p]
			if !expected {
				return skillConflict()
			}
			limit := MaxBundleBytes - total
			if p == skillFile {
				limit = min(limit, MaxSkillBytes)
			}
			data, err := bundleRead(dir, e.Name(), int64(limit))
			if err != nil {
				return err
			}
			total += len(data)
			if total > MaxBundleBytes || hash != skillRevision(string(data)) {
				return skillConflict()
			}
			out[p] = data
		}
		return nil
	}
	if err := walk(root, "."); err != nil {
		return nil, err
	}
	if len(out) != len(record.Hashes) {
		return nil, skillConflict()
	}
	return out, nil
}

func (b SkillBundle) record() ([]byte, string, error) {
	paths := slices.Collect(maps.Keys(b.Files))
	if err := ValidateBundlePaths(paths); err != nil {
		return nil, "", err
	}
	record := bundleRecord{SkillOrigin: b.SkillOrigin, Hashes: map[string]string{}}
	total := 0
	for p, data := range b.Files {
		total += len(data)
		if total > MaxBundleBytes {
			return nil, "", errors.New("技能包总大小超过 512 KiB")
		}
		record.Hashes[p] = skillRevision(string(data))
	}
	if err := ValidateSkillImport(b.Files[skillFile]); err != nil {
		return nil, "", err
	}
	skill, err := parseSkill("", bytes.NewReader(b.Files[skillFile]))
	if err != nil {
		return nil, "", err
	}
	raw, err := json.Marshal(record)
	return raw, skill.Name, err
}

func (b SkillBundle) plan(local *os.Root, name, digest string) (BundlePlan, error) {
	p := BundlePlan{Name: name, Digest: digest, Changes: []BundleChange{}}
	old := map[string][]byte{}
	if local != nil {
		rec, revision, err := readBundleRecord(local)
		if err != nil {
			p.Reason = "该作用域已有同名目录，无法覆盖手动技能或无效的来源记录。"
			return p, nil
		}
		p.Installed = &rec.SkillOrigin
		p.Revision = revision
		if rec.Owner != b.Owner || rec.Slug != b.Slug {
			p.Reason = "同名技能来自其他来源。"
			return p, nil
		}
		old, err = inspectBundle(local, rec)
		if err != nil {
			p.Reason = "本地文件已修改，无法更新。请先保留并处理本地更改。"
			return p, nil
		}
		if rec.Version == b.Version && revision != digest {
			p.Reason = "同一版本的发布摘要已改变。"
			return p, nil
		}
	}
	paths := map[string]bool{}
	for k := range old {
		paths[k] = true
	}
	for k := range b.Files {
		paths[k] = true
	}
	for _, k := range slices.Sorted(maps.Keys(paths)) {
		prev, had := old[k]
		next, has := b.Files[k]
		if had && has && bytes.Equal(prev, next) {
			continue
		}
		// Center bounded text previews around the first changed byte.
		offset := 0
		for offset < len(prev) && offset < len(next) && prev[offset] == next[offset] {
			offset++
		}
		c := BundleChange{Path: k, Kind: "modified"}
		if had {
			c.Before = bundleSample(prev, offset)
			c.OldHash = skillRevision(string(prev))
		} else {
			c.Kind = "added"
		}
		if has {
			c.After = bundleSample(next, offset)
			c.NewHash = skillRevision(string(next))
		} else {
			c.Kind = "removed"
		}
		p.Changes = append(p.Changes, c)
	}
	if local == nil {
		p.ManualImport = !bundleSwap && len(b.Files) == 1
		if !bundleInstall {
			p.Reason = "此平台不支持技能包的原子安装。"
		}
	} else if !bundleSwap && digest != p.Revision {
		p.Reason = "此平台不支持原子更新已有技能包。已安装的文件将保留。"
	}
	return p, nil
}

// Empty expectedDigest denotes a read-only preview. Installation revalidates
// the freshly fetched bundle and the current tree under the editor's lock.
func ReviewSkillBundle(workspace, scope string, b SkillBundle, expectedDigest, expectedRevision string) (BundlePlan, error) {
	raw, name, err := b.record()
	if err != nil {
		return BundlePlan{}, domain.E(domain.CodeInvalidArgument, err.Error())
	}
	apply := expectedDigest != ""
	digest := skillRevision(string(raw))
	if apply && digest != expectedDigest {
		return BundlePlan{}, skillConflict()
	}
	if err := checkSkillLayers(workspace); err != nil {
		return BundlePlan{}, err
	}
	parent, err := skillParent(workspace, scope, apply)
	if !apply && errors.Is(err, fs.ErrNotExist) {
		return b.plan(nil, name, digest)
	}
	if err != nil {
		return BundlePlan{}, err
	}
	defer func() { _ = parent.Close() }()
	local, err := skillSubdir(parent, name, false, true)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return BundlePlan{}, err
	}
	if local != nil {
		defer func() { _ = local.Close() }()
	}
	if !apply || !bundleInstall || local != nil && !bundleSwap {
		plan, err := b.plan(local, name, digest)
		if err == nil && apply {
			err = plan.checkRevision(expectedRevision)
		}
		return plan, err
	}
	// Stage all bytes privately before taking the revision lock.
	stage := ".import-" + rand.Text()
	if err := parent.Mkdir(stage, 0o700); err != nil {
		return BundlePlan{}, err
	}
	staged, err := parent.Lstat(stage)
	if err != nil {
		return BundlePlan{}, err
	}
	// Only remove our own staged tree here. After an exchange the old
	// directory is reclaimed separately, once its identity is verified.
	defer func() {
		if sameEntry(parent, stage, staged) {
			_ = parent.RemoveAll(stage)
		}
	}()
	if err := stageBundle(parent, stage, b.Files, raw); err != nil {
		return BundlePlan{}, err
	}
	return b.publish(workspace, scope, name, digest, expectedRevision, parent, local, stage)
}

func (plan BundlePlan) checkRevision(expected string) error {
	if plan.Reason != "" {
		return domain.E(domain.CodeConflict, plan.Reason)
	}
	if plan.Revision != expected {
		return skillConflict()
	}
	return nil
}

func (b SkillBundle) publish(workspace, scope, name, digest, expectedRevision string, parent, local *os.Root, stage string) (BundlePlan, error) {
	if local != nil {
		unlock, err := lockSkillDirectory(local)
		if err != nil {
			return BundlePlan{}, err
		}
		defer unlock()
		if err := checkCurrentSkill(workspace, scope, name, local); err != nil {
			return BundlePlan{}, err
		}
	}
	plan, err := b.plan(local, name, digest)
	if err != nil {
		return plan, err
	}
	if err := plan.checkRevision(expectedRevision); err != nil {
		return plan, err
	}
	if plan.Revision == digest {
		return plan, nil
	}
	fd, err := parent.Open(".")
	if err != nil {
		return plan, err
	}
	defer func() { _ = fd.Close() }()
	// There is no old generation to protect on first install. The OS must
	// atomically refuse an existing destination, including an empty directory.
	if local == nil {
		err := publishBundle(fd, stage, name, false)
		if errors.Is(err, fs.ErrExist) {
			return plan, skillConflict()
		}
		return plan, err
	}
	// Keep the new inode locked too. A waiting editor must re-open or
	// revalidate its target if an external filesystem edit forces rollback.
	stagedDir, err := skillSubdir(parent, stage, false, false)
	if err != nil {
		return plan, err
	}
	defer func() { _ = stagedDir.Close() }()
	unlock, err := lockSkillDirectory(stagedDir)
	if err != nil {
		return plan, err
	}
	defer unlock()
	staged, err := stagedDir.Stat(".")
	if err != nil {
		return plan, err
	}
	if err := publishBundle(fd, stage, name, true); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return plan, skillConflict()
		}
		return plan, fmt.Errorf("发布技能目录失败: %w", err)
	}
	// A filesystem editor may ignore our advisory lock. Verify the
	// retired directory before deleting it; preserve it on ambiguity.
	old, statErr := local.Stat(".")
	record, rev, readErr := readBundleRecord(local)
	if statErr == nil && readErr == nil && rev == expectedRevision && sameEntry(parent, stage, old) {
		if _, err := inspectBundle(local, record); err == nil {
			return plan, parent.RemoveAll(stage)
		}
	}
	if sameEntry(parent, name, staged) && publishBundle(fd, stage, name, true) == nil {
		return plan, skillConflict()
	}
	return plan, domain.E(domain.CodeConflict, "目录在发布时被更改，已保留旧目录 "+stage+"，请检查本地文件。")
}

func sameEntry(parent *os.Root, name string, expected fs.FileInfo) bool {
	info, err := parent.Lstat(name)
	return err == nil && os.SameFile(info, expected)
}

func stageBundle(parent *os.Root, stage string, files map[string][]byte, record []byte) error {
	dir, err := skillSubdir(parent, stage, false, false)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	write := func(p string, data []byte) error {
		if d := path.Dir(p); d != "." {
			if err := dir.MkdirAll(d, 0o700); err != nil {
				return err
			}
		}
		f, err := dir.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		if err = f.Chmod(0o600); err == nil {
			_, err = f.Write(data)
		}
		return errors.Join(err, f.Close())
	}
	for p, data := range files {
		if err := write(p, data); err != nil {
			return err
		}
	}
	return write(bundleRecordName, record)
}
