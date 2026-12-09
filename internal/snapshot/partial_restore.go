package snapshot

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// selectPatchHunks keeps the file headers and the requested zero-based hunks
// from one single-file unified diff.
func selectPatchHunks(patch []byte, selected []int) ([]byte, error) {
	if len(selected) == 0 {
		return nil, errors.New("至少选择一个更改段")
	}
	lines := bytes.SplitAfter(patch, []byte("\n"))
	positions := make([]int, len(lines))
	pos := 0
	for i, line := range lines {
		positions[i] = pos
		pos += len(line)
	}
	first := -1
	boundaries := []int{}
	for i, line := range lines {
		if bytes.HasPrefix(line, []byte("@@ -")) {
			if first == -1 {
				first = i
			}
			boundaries = append(boundaries, i)
		}
	}
	if first == -1 || len(boundaries) == 0 {
		return nil, errors.New("此文件差异不是可选择还原的文本更改段")
	}
	want := make(map[int]bool, len(selected))
	for _, index := range selected {
		if index < 0 || index >= len(boundaries) {
			return nil, fmt.Errorf("更改段序号 %d 不存在", index+1)
		}
		want[index] = true
	}
	indexes := make([]int, 0, len(want))
	for index := range want {
		indexes = append(indexes, index)
	}
	sort.Ints(indexes)

	var out bytes.Buffer
	out.Write(patch[:positions[first]])
	endOf := func(hunk int) int {
		line := len(lines)
		if hunk+1 < len(boundaries) {
			line = boundaries[hunk+1]
		}
		return positions[line-1] + len(lines[line-1])
	}
	for _, hunk := range indexes {
		start := positions[boundaries[hunk]]
		out.Write(patch[start:endOf(hunk)])
	}
	return out.Bytes(), nil
}

func cleanGitEnvironment() []string {
	env := make([]string, 0, len(os.Environ())+2)
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(strings.ToUpper(key), "GIT_") {
			continue
		}
		env = append(env, entry)
	}
	return append(env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
}

// revertPatchHunks applies only selected hunks in reverse to the exact after
// bytes. Git performs the newline-at-EOF and context validation for us.
func (s *Snapshotter) revertPatchHunks(ctx context.Context, patch, after []byte, path string, selected []int) ([]byte, error) {
	limited, err := selectPatchHunks(patch, selected)
	if err != nil {
		return nil, err
	}
	temp, err := os.MkdirTemp("", "cloud-harness-partial-restore-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(temp) }()
	full := filepath.Join(temp, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(full, after, 0600); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, s.gitBin, "apply", "--reverse", "--whitespace=nowarn")
	cmd.Dir = temp
	cmd.Env = cleanGitEnvironment()
	cmd.Stdin = bytes.NewReader(limited)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("所选更改段不能干净还原：%s", strings.TrimSpace(string(out)))
	}
	merged, err := os.ReadFile(full)
	if err != nil {
		return nil, err
	}
	return merged, nil
}
