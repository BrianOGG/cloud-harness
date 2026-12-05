package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

func h3LocalSpec(t testing.TB, root, name string) Spec {
	t.Helper()
	b := NewBroker(&memCharge{b: domain.Budget{MaxToolCalls: 100}}, &memGrants{})
	specs, err := LocalSpecs(b, root)
	if err != nil {
		t.Fatal(err)
	}
	for _, spec := range specs {
		if spec.Name == name {
			return spec
		}
	}
	t.Fatalf("local tool %q not found", name)
	return Spec{}
}

func h3WriteFile(t testing.TB, root, rel, body string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

type h3CancelAfterChecks struct {
	context.Context
	cancelAt int
	checks   int
}

func (c *h3CancelAfterChecks) Err() error {
	c.checks++
	if c.checks >= c.cancelAt {
		return context.Canceled
	}
	return nil
}

func TestLocalGlobMatcherCompilesOnce(t *testing.T) {
	tests := []struct {
		pattern string
		rel     string
		want    bool
	}{
		{pattern: "**/*.go", rel: "main.go", want: true},
		{pattern: "**/*.go", rel: "pkg/sub/file.go", want: true},
		{pattern: "**/*.go", rel: "pkg/sub/file.txt", want: false},
		{pattern: "*.go", rel: "pkg/sub/file.go", want: true},
		{pattern: "src/**/test_?.go", rel: "src/test_a.go", want: true},
		{pattern: "src/**/test_?.go", rel: "src/pkg/sub/test_b.go", want: true},
		{pattern: "src/**/test_?.go", rel: "other/test_b.go", want: false},
		{pattern: `literal\*.txt`, rel: "dir/literal*.txt", want: true},
		{pattern: `literal\*.txt`, rel: "dir/literalX.txt", want: false},
		{pattern: "file[0-9].txt", rel: "dir/file7.txt", want: true},
		{pattern: "文件/*.go", rel: "文件/主.go", want: true},
	}
	for _, tt := range tests {
		t.Run(tt.pattern+"/"+tt.rel, func(t *testing.T) {
			matcher, err := compileGlob(tt.pattern)
			if err != nil {
				t.Fatal(err)
			}
			if got := matcher.match(tt.rel); got != tt.want {
				t.Fatalf("compileGlob(%q).match(%q) = %v, want %v", tt.pattern, tt.rel, got, tt.want)
			}
		})
	}
	if _, err := compileGlob("["); !domain.IsCode(err, domain.CodeInvalidArgument) {
		t.Fatalf("invalid glob error = %v, want invalid_argument", err)
	}
	matcher, err := compileGlob("**/*.go")
	if err != nil {
		t.Fatal(err)
	}
	if allocs := testing.AllocsPerRun(100, func() { matcher.match("pkg/sub/file.go") }); allocs != 0 {
		t.Fatalf("precompiled glob match allocated %v times, want 0", allocs)
	}
}

func TestLocalWalkHonorsCancellation(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 40; i++ {
		h3WriteFile(t, root, fmt.Sprintf("file_%03d.txt", i), "NEEDLE\n")
	}
	for _, tc := range []struct {
		name string
		args json.RawMessage
	}{
		{name: "list_dir", args: json.RawMessage(`{}`)},
		{name: "list_files", args: json.RawMessage(`{}`)},
		{name: "grep", args: json.RawMessage(`{"pattern":"NEEDLE"}`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := h3LocalSpec(t, root, tc.name)
			ctx := &h3CancelAfterChecks{Context: context.Background(), cancelAt: 6}
			if _, err := spec.Execute(ctx, tc.args); !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled walk returned %v (checks=%d)", err, ctx.checks)
			}
			canceled, cancel := context.WithCancel(context.Background())
			cancel()
			if _, err := spec.Execute(canceled, tc.args); !errors.Is(err, context.Canceled) {
				t.Fatalf("pre-canceled call returned %v", err)
			}
		})
	}
}

func TestGrepHonorsCancellationWhileScanning(t *testing.T) {
	root := t.TempDir()
	h3WriteFile(t, root, "many.txt", strings.Repeat("NEEDLE\n", 100))
	spec := h3LocalSpec(t, root, "grep")
	ctx := &h3CancelAfterChecks{Context: context.Background(), cancelAt: 10}
	if _, err := spec.Execute(ctx, json.RawMessage(`{"pattern":"NEEDLE"}`)); !errors.Is(err, context.Canceled) {
		t.Fatalf("scanner cancellation returned %v (checks=%d)", err, ctx.checks)
	}
}

func TestLocalToolsPruneGitignoredPaths(t *testing.T) {
	root := t.TempDir()
	h3WriteFile(t, root, ".gitignore", strings.Join([]string{
		"# comment",
		"ignored.txt",
		"ignored-dir/",
		"*.log",
		"!important.log",
		"/root-only.txt",
		"build/*",
		"!build/keep/",
	}, "\n"))
	h3WriteFile(t, root, "nested/.gitignore", "*.tmp\n!keep.tmp\n")
	h3WriteFile(t, root, "keep.txt", "NEEDLE keep\n")
	h3WriteFile(t, root, "ignored.txt", "NEEDLE ignored\n")
	h3WriteFile(t, root, "important.log", "NEEDLE important\n")
	h3WriteFile(t, root, "debug.log", "NEEDLE debug\n")
	h3WriteFile(t, root, "root-only.txt", "NEEDLE root only\n")
	h3WriteFile(t, root, "nested/root-only.txt", "NEEDLE nested root only\n")
	h3WriteFile(t, root, "ignored-dir/secret.txt", "NEEDLE ignored dir\n")
	// If the ignored directory is traversed, loading its .gitignore fails on
	// this overlong line. A successful search therefore proves pruning.
	h3WriteFile(t, root, "ignored-dir/.gitignore", strings.Repeat("x", maxFileBytes+1))
	h3WriteFile(t, root, "build/drop.txt", "NEEDLE build drop\n")
	h3WriteFile(t, root, "build/keep/keep.txt", "NEEDLE build keep\n")
	h3WriteFile(t, root, "nested/drop.tmp", "NEEDLE nested drop\n")
	h3WriteFile(t, root, "nested/keep.tmp", "NEEDLE nested keep\n")
	h3WriteFile(t, root, "nested/deep/drop.tmp", "NEEDLE nested deep drop\n")

	grepSpec := h3LocalSpec(t, root, "grep")
	data, err := grepSpec.Execute(context.Background(), json.RawMessage(`{"pattern":"NEEDLE","literal":true}`))
	if err != nil {
		t.Fatal(err)
	}
	var grepResult struct {
		Matches []string `json:"matches"`
		Total   int      `json:"total"`
	}
	if err := json.Unmarshal(data, &grepResult); err != nil {
		t.Fatal(err)
	}
	got := make(map[string]bool)
	for _, match := range grepResult.Matches {
		got[strings.SplitN(match, ":", 2)[0]] = true
	}
	want := []string{"build/keep/keep.txt", "important.log", "keep.txt", "nested/keep.tmp", "nested/root-only.txt"}
	if len(got) != len(want) || grepResult.Total != len(want) {
		t.Fatalf("gitignored grep matches = %v (total=%d), want %v", got, grepResult.Total, want)
	}
	for _, rel := range want {
		if !got[rel] {
			t.Fatalf("grep missing %q in %v", rel, got)
		}
	}

	listSpec := h3LocalSpec(t, root, "list_files")
	data, err = listSpec.Execute(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	var listResult struct {
		Files []string `json:"files"`
	}
	if err := json.Unmarshal(data, &listResult); err != nil {
		t.Fatal(err)
	}
	listed := make(map[string]bool)
	for _, rel := range listResult.Files {
		listed[rel] = true
	}
	for _, rel := range []string{"ignored.txt", "ignored-dir/secret.txt", "debug.log", "root-only.txt", "build/drop.txt", "nested/drop.tmp", "nested/deep/drop.tmp"} {
		if listed[rel] {
			t.Fatalf("list_files included gitignored path %q", rel)
		}
	}
	for _, rel := range want {
		if !listed[rel] {
			t.Fatalf("list_files missing %q", rel)
		}
	}
}

func TestGitIgnorePatternSemantics(t *testing.T) {
	tests := []struct {
		line  string
		base  string
		rel   string
		isDir bool
		want  bool
	}{
		{line: "ignored.txt", rel: "nested/ignored.txt", want: true},
		{line: "/root-only.txt", rel: "root-only.txt", want: true},
		{line: "/root-only.txt", rel: "nested/root-only.txt", want: false},
		{line: "build/", rel: "nested/build", isDir: true, want: true},
		{line: "build/", rel: "nested/build", isDir: false, want: false},
		{line: "docs/*.md", rel: "docs/readme.md", want: true},
		{line: "docs/*.md", rel: "docs/sub/readme.md", want: false},
		{line: "docs/**/a.md", rel: "docs/a.md", want: true},
		{line: "docs/**/a.md", rel: "docs/sub/a.md", want: true},
		{line: `\#literal`, rel: "dir/#literal", want: true},
		{line: `\!literal`, rel: "dir/!literal", want: true},
		{line: `trailing\ `, rel: "dir/trailing ", want: true},
		{line: "file[0-9].txt", rel: "dir/file7.txt", want: true},
		{line: "*.tmp", base: "nested", rel: "nested/drop.tmp", want: true},
		{line: "*.tmp", base: "nested", rel: "other/drop.tmp", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.line+"/"+tt.rel, func(t *testing.T) {
			rule, ok, err := parseGitIgnoreLine(tt.line, tt.base)
			if err != nil || !ok {
				t.Fatalf("parseGitIgnoreLine(%q) = %+v, %v, %v", tt.line, rule, ok, err)
			}
			if got := rule.matches(tt.rel, tt.isDir); got != tt.want {
				t.Fatalf("rule.matches(%q, dir=%v) = %v, want %v", tt.rel, tt.isDir, got, tt.want)
			}
		})
	}
	rule, ok, err := parseGitIgnoreLine("!keep.txt", "")
	if err != nil || !ok || !rule.negate {
		t.Fatalf("negation rule = %+v, %v, %v", rule, ok, err)
	}
	if _, _, err := parseGitIgnoreLine("[", ""); err == nil {
		t.Fatal("invalid gitignore pattern was accepted")
	}
}

func TestGrepSkipsBinaryFiles(t *testing.T) {
	root := t.TempDir()
	h3WriteFile(t, root, "binary.dat", "\x00NEEDLE\x00")
	h3WriteFile(t, root, "text.txt", "NEEDLE text\n")
	spec := h3LocalSpec(t, root, "grep")
	data, err := spec.Execute(context.Background(), json.RawMessage(`{"pattern":"NEEDLE","literal":true}`))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Matches []string `json:"matches"`
		Total   int      `json:"total"`
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Total != 1 || len(got.Matches) != 1 || got.Matches[0] != "text.txt:1:NEEDLE text" {
		t.Fatalf("binary grep result = %+v", got)
	}
}

func TestGrepReportsScannerErrors(t *testing.T) {
	root := t.TempDir()
	h3WriteFile(t, root, "long.txt", strings.Repeat("x", maxFileBytes+1)+"\nNEEDLE\n")
	spec := h3LocalSpec(t, root, "grep")
	_, err := spec.Execute(context.Background(), json.RawMessage(`{"pattern":"NEEDLE"}`))
	if !domain.IsCode(err, domain.CodeToolError) || !strings.Contains(err.Error(), "long.txt") {
		t.Fatalf("scanner error = %v, want tool_error naming long.txt", err)
	}
}

func TestGrepStopsAfterLimitWithLowerBoundTotal(t *testing.T) {
	root := t.TempDir()
	var body strings.Builder
	for i := 0; i < defaultGrepMaxHits+1; i++ {
		fmt.Fprintf(&body, "NEEDLE %d\n", i)
	}
	for i := 0; i < 500; i++ {
		body.WriteString("filler\n")
	}
	h3WriteFile(t, root, "hits.txt", body.String())
	spec := h3LocalSpec(t, root, "grep")
	ctx := &h3CancelAfterChecks{Context: context.Background(), cancelAt: 80}
	data, err := spec.Execute(ctx, json.RawMessage(`{"pattern":"NEEDLE","literal":true}`))
	if err != nil {
		t.Fatalf("early-stop grep returned %v after %d context checks", err, ctx.checks)
	}
	if ctx.checks >= 80 {
		t.Fatalf("grep kept scanning after max_hits; context checks=%d", ctx.checks)
	}
	var got struct {
		Matches   []string `json:"matches"`
		Count     int      `json:"count"`
		Total     int      `json:"total"`
		Truncated bool     `json:"truncated"`
		Notice    string   `json:"notice"`
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Count != defaultGrepMaxHits || got.Total != defaultGrepMaxHits+1 || !got.Truncated || !strings.Contains(got.Notice, fmt.Sprintf("at least %d", defaultGrepMaxHits+1)) {
		t.Fatalf("early-stop metadata = %+v", got)
	}
}

func TestGrepExactLimitIsNotTruncated(t *testing.T) {
	root := t.TempDir()
	var body strings.Builder
	for i := 0; i < defaultGrepMaxHits; i++ {
		fmt.Fprintf(&body, "NEEDLE %d\n", i)
	}
	body.WriteString("filler\n")
	h3WriteFile(t, root, "hits.txt", body.String())
	spec := h3LocalSpec(t, root, "grep")
	data, err := spec.Execute(context.Background(), json.RawMessage(`{"pattern":"NEEDLE","literal":true}`))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Total     int  `json:"total"`
		Truncated bool `json:"truncated"`
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Total != defaultGrepMaxHits || got.Truncated {
		t.Fatalf("exact-limit metadata = %+v", got)
	}
}

func TestLocalToolsPreserveSymlinkBoundaries(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	h3WriteFile(t, outside, "secret.txt", "NEEDLE outside-secret\n")
	h3WriteFile(t, outside, "evil.gitignore", "[\n")
	h3WriteFile(t, root, "inside.txt", "NEEDLE inside\n")
	h3WriteFile(t, root, ".cloud-harness/state", "NEEDLE control\n")
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(root, "outside.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "evil.gitignore"), filepath.Join(root, ".gitignore")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "outside-dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "inside.txt"), filepath.Join(root, "inside-alias.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, ".cloud-harness"), filepath.Join(root, "control-alias")); err != nil {
		t.Fatal(err)
	}

	grepSpec := h3LocalSpec(t, root, "grep")
	data, err := grepSpec.Execute(context.Background(), json.RawMessage(`{"pattern":"NEEDLE","literal":true}`))
	if err != nil {
		t.Fatal(err)
	}
	var grepResult struct {
		Matches []string `json:"matches"`
	}
	if err := json.Unmarshal(data, &grepResult); err != nil {
		t.Fatal(err)
	}
	if len(grepResult.Matches) != 2 {
		t.Fatalf("symlink grep matches = %v", grepResult.Matches)
	}
	for _, match := range grepResult.Matches {
		if strings.Contains(match, "outside") || strings.Contains(match, "control") {
			t.Fatalf("grep crossed a symlink/security boundary: %q", match)
		}
	}

	listSpec := h3LocalSpec(t, root, "list_files")
	data, err = listSpec.Execute(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	var listResult struct {
		Files []string `json:"files"`
	}
	if err := json.Unmarshal(data, &listResult); err != nil {
		t.Fatal(err)
	}
	listed := make(map[string]bool)
	for _, rel := range listResult.Files {
		listed[rel] = true
	}
	if !listed["inside.txt"] || !listed["inside-alias.txt"] {
		t.Fatalf("internal symlink behavior changed: %v", listResult.Files)
	}
	for _, rel := range []string{"outside.txt", "outside-dir", "control-alias", ".cloud-harness/state"} {
		if listed[rel] {
			t.Fatalf("list_files crossed a symlink/security boundary: %q", rel)
		}
	}
}

func BenchmarkLocalGlobMatcher(b *testing.B) {
	matcher, err := compileGlob("**/*.go")
	if err != nil {
		b.Fatal(err)
	}
	b.Run("precompiled", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if !matcher.match("pkg/sub/file.go") {
				b.Fatal("glob did not match")
			}
		}
	})
	b.Run("compile_per_file", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			m, err := compileGlob("**/*.go")
			if err != nil {
				b.Fatal(err)
			}
			if !m.match("pkg/sub/file.go") {
				b.Fatal("glob did not match")
			}
		}
	})
}

func BenchmarkLocalGrepEarlyStop(b *testing.B) {
	root := b.TempDir()
	var body strings.Builder
	for i := 0; i < 1000; i++ {
		fmt.Fprintf(&body, "NEEDLE %d\n", i)
	}
	h3WriteFile(b, root, "hits.txt", body.String())
	spec := h3LocalSpec(b, root, "grep")
	for _, limit := range []int{defaultGrepMaxHits, hardGrepMaxHits} {
		b.Run(fmt.Sprintf("max_hits_%d", limit), func(b *testing.B) {
			args := json.RawMessage(fmt.Sprintf(`{"pattern":"NEEDLE","literal":true,"max_hits":%d}`, limit))
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if _, err := spec.Execute(context.Background(), args); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
