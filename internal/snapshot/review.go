package snapshot

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/storage"
)

// BatchPair identifies one tool execution within a batch. Resumes and retries
// have independent baselines, even when they share a batch and invocation ID.
type BatchPair struct {
	Number        int
	Before, After storage.WorkspaceSnapshot
}

type captureWindow struct {
	BatchPair
	run, batch  string
	first, last int
	records     int
}

// Dispatches in one run have an execution order. On older captures use that
// order only for comparisons within the run, never to separate two writers.
func dispatchStart(rec storage.WorkspaceSnapshot) time.Time {
	if rec.CaptureStartedAt.IsZero() {
		return rec.CreatedAt
	}
	return rec.CaptureStartedAt
}

// Closed intervals. A zero start is unbounded below. Missing ends are
// excluded from ends, so those intervals never count as already finished.
type captureIntervals struct{ starts, ends []time.Time }

func (c *captureIntervals) add(start, end time.Time) {
	c.starts = append(c.starts, start)
	if !end.IsZero() {
		c.ends = append(c.ends, end)
	}
}

func (c *captureIntervals) sort() {
	slices.SortFunc(c.starts, time.Time.Compare)
	slices.SortFunc(c.ends, time.Time.Compare)
}

func (c *captureIntervals) overlapping(start, end time.Time) int {
	started := sort.Search(len(c.starts), func(i int) bool { return c.starts[i].After(end) })
	finished := sort.Search(len(c.ends), func(i int) bool { return !c.ends[i].Before(start) })
	return started - finished
}

func captureLabel(rec storage.WorkspaceSnapshot) (batch, attempt, phase string, number int, ok bool) {
	tail, ok := strings.CutPrefix(rec.Label, rec.RunID+"/batch-")
	if !ok || rec.RunID == "" {
		return "", "", "", 0, false
	}
	num, rest, _ := strings.Cut(tail, "/")
	n, err := strconv.Atoi(num)
	if err != nil || n < 1 || strconv.Itoa(n) != num {
		return "", "", "", 0, false
	}
	batch = rec.RunID + "/batch-" + num
	attempt, phase, ok = strings.Cut(rest, "/")
	if !ok {
		attempt, phase = "", rest // Historical rewind checkpoint.
	} else if !strings.HasPrefix(attempt, "exec_") || attempt == "exec_" {
		return "", "", "", 0, false
	}
	return batch, attempt, phase, n, phase == "pre" || phase == "post"
}

// ReviewPairs consumes chronological workspace history. Legacy batch-wide
// checkpoints cannot prove that no approval wait occurred inside their diff.
func ReviewPairs(records []storage.WorkspaceSnapshot, runID, workspaceID, path string, runBounds func(string) (time.Time, time.Time)) (pairs []BatchPair, incomplete bool) {
	windows := map[string]*captureWindow{}
	var ordered []*captureWindow
	type checkpointHistory struct {
		run                                  string
		first, last                          int
		hasDispatch, dispatchSinceCheckpoint bool
	}
	checkpoints := map[string]*checkpointHistory{}
	type lifetime struct{ start, end time.Time }
	lifetimes := map[string]lifetime{}
	bounds := func(id string) lifetime {
		b, ok := lifetimes[id]
		if !ok && id != "" && runBounds != nil {
			b.start, b.end = runBounds(id)
			lifetimes[id] = b
		}
		return b
	}
	// A legacy timestamp dates the completed tree. Run creation is a safe
	// lower bound for its capture, even if a foreign write happened during add.
	startOf := func(rec storage.WorkspaceSnapshot) time.Time {
		if !rec.CaptureStartedAt.IsZero() {
			return rec.CaptureStartedAt
		}
		if t := bounds(rec.RunID).start; !t.After(rec.CreatedAt) {
			return t
		}
		return time.Time{}
	}
	var local, foreign captureIntervals
	var previous time.Time
	for i, rec := range records {
		if rec.WorkspaceID != workspaceID || (rec.WorkspacePath != "" && rec.WorkspacePath != path) {
			continue
		}
		if rec.CreatedAt.IsZero() || rec.CreatedAt.Before(previous) || rec.CaptureStartedAt.After(rec.CreatedAt) {
			return nil, true
		}
		previous = rec.CreatedAt
		rec.WorkspacePath = path
		if rec.Label == "rewind-safety" || strings.HasPrefix(rec.Label, "rewind-safety/") {
			start := rec.CaptureStartedAt
			if start.IsZero() {
				start = legacyRewindStart(rec, bounds(rec.RunID).start)
			}
			// The safety tree precedes the filesystem restore. Only an
			// explicit completion can bound its last possible write.
			end := rec.RestoreFinishedAt
			if end.Before(rec.CreatedAt) {
				end = time.Time{}
			}
			foreign.add(start, end)
			continue
		}
		// Separate processes can finish their captures in a different order
		// from when they started. Include even a foreign checkpoint's reads.
		if rec.RunID != runID && !rec.CaptureStartedAt.IsZero() {
			foreign.add(rec.CaptureStartedAt, rec.CreatedAt)
		}
		batch, attempt, phase, n, ok := captureLabel(rec)
		if !ok {
			if rec.RunID != runID && rec.CaptureStartedAt.IsZero() {
				foreign.add(startOf(rec), rec.CreatedAt)
			}
			continue
		}
		h := checkpoints[batch]
		if h == nil {
			h = &checkpointHistory{run: rec.RunID, first: -1, last: -1}
			checkpoints[batch] = h
		}
		if attempt == "" {
			if h.first < 0 {
				h.first = i
			}
			// A broad post with no dispatch boundaries since the previous
			// checkpoint can span an approval wait, even in a batch resumed
			// after upgrading. Never expose that interval for restore.
			if phase == "post" && !h.dispatchSinceCheckpoint {
				if rec.RunID == runID {
					incomplete = true
				} else {
					start := max(h.last, h.first)
					foreign.add(startOf(records[start]), rec.CreatedAt)
				}
			}
			h.last, h.dispatchSinceCheckpoint = i, false
			continue
		}
		h.hasDispatch, h.dispatchSinceCheckpoint = true, true
		key := batch + "/" + attempt
		w := windows[key]
		if w == nil {
			w = &captureWindow{BatchPair: BatchPair{Number: n}, run: rec.RunID, batch: batch, first: i}
			windows[key] = w
			ordered = append(ordered, w)
		}
		w.records++
		w.last = i
		if phase == "pre" {
			w.Before = rec
		} else {
			w.After = rec
		}
	}

	addForeign := func(first, last storage.WorkspaceSnapshot, missingPre, missingPost bool) {
		start, end := startOf(first), last.CreatedAt
		if missingPre || missingPost {
			b := bounds(first.RunID)
			if missingPre {
				start = b.start
				if start.After(dispatchStart(first)) {
					start = time.Time{}
				}
			}
			if missingPost {
				end = b.end
				if end.Before(last.CreatedAt) || b.start.After(dispatchStart(first)) {
					end = time.Time{}
				}
			}
		}
		foreign.add(start, end)
	}
	for _, h := range checkpoints {
		if h.hasDispatch {
			continue
		}
		if h.run == runID {
			incomplete = true
		} else {
			first, last := records[h.first], records[h.last]
			addForeign(first, last, strings.HasSuffix(first.Label, "/post"), strings.HasSuffix(last.Label, "/pre"))
		}
	}
	for _, w := range ordered {
		first, last := records[w.first], records[w.last]
		if w.run == runID {
			local.add(dispatchStart(first), last.CreatedAt)
			continue
		}
		missingPre, missingPost := w.Before.ID == "", w.After.ID == ""
		h := checkpoints[w.batch]
		if missingPre && h.first >= 0 && h.first < w.first && records[h.first].Label == w.batch+"/pre" {
			first, missingPre = records[h.first], false
		}
		if missingPost && h.last > w.last {
			post := records[h.last]
			// A concurrent checkpoint that merely finished later
			// cannot establish that this execution had stopped.
			if post.Label == w.batch+"/post" && post.CaptureStartedAt.After(last.CreatedAt) {
				last, missingPost = post, false
			}
		}
		addForeign(first, last, missingPre, missingPost)
	}
	local.sort()
	foreign.sort()
	for _, w := range ordered {
		if w.run != runID {
			continue
		}
		if w.records != 2 || w.Before.ID == "" || w.After.ID == "" ||
			records[w.first].ID != w.Before.ID ||
			(!w.After.CaptureStartedAt.IsZero() && w.After.CaptureStartedAt.Before(w.Before.CreatedAt)) ||
			local.overlapping(dispatchStart(w.Before), w.After.CreatedAt) != 1 ||
			foreign.overlapping(startOf(w.Before), w.After.CreatedAt) != 0 {
			incomplete = true
			continue
		}
		pairs = append(pairs, w.BatchPair)
	}
	return pairs, incomplete
}

func legacyRewindStart(rec storage.WorkspaceSnapshot, runStart time.Time) time.Time {
	const layout = "20060102T150405.000000000Z"
	tail, _ := strings.CutPrefix(rec.Label, "rewind-safety/")
	owner, stamp, ok := strings.Cut(tail, "/")
	if !ok || owner == "" || owner != rec.RunID || runStart.After(rec.CreatedAt) {
		return time.Time{} // No reliable run creation bound.
	}
	t, err := time.Parse(layout, stamp)
	if err != nil || t.Format(layout) != stamp || t.After(rec.CreatedAt) {
		return runStart
	}
	if t.Before(runStart) {
		return time.Time{} // The two possible start bounds contradict each other.
	}
	return t
}

func reviewPath(path string) bool {
	if !filepath.IsLocal(path) || filepath.ToSlash(filepath.Clean(path)) != path || strings.ContainsAny(path, "\\\x00") {
		return false
	}
	for _, part := range strings.Split(path, "/") {
		if part == "." || part == ".." || strings.EqualFold(part, ".git") || strings.EqualFold(part, ".cloud-harness") {
			return false
		}
	}
	return true
}

func (s *Snapshotter) checkPair(pair BatchPair, path string) error {
	if pair.Before.WorkspaceID != s.workspaceID || pair.After.WorkspaceID != s.workspaceID ||
		pair.Before.WorkspacePath != s.workspace || pair.After.WorkspacePath != s.workspace ||
		pair.Before.RunID == "" || pair.Before.RunID != pair.After.RunID || !reviewPath(path) {
		return errors.New("文件或快照绑定无效")
	}
	return s.requireGit()
}

const maxReviewDiff = 64 << 10

type patchBuffer struct {
	data      []byte
	truncated bool
}

func (b *patchBuffer) Write(p []byte) (int, error) {
	n := min(len(p), maxReviewDiff-len(b.data))
	b.data = append(b.data, p[:n]...)
	if n < len(p) {
		b.truncated = true
	}
	return len(p), nil
}

// FileDiff accepts literal path names only. Stream the patch into a capped
// buffer so one large file cannot exhaust the HTTP server's memory.
func (s *Snapshotter) FileDiff(ctx context.Context, pair BatchPair, path string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkPair(pair, path); err != nil {
		return "", false, err
	}
	// When a file becomes a directory Git also matches its descendants.
	// The trailing slash excludes only those descendants in either tree.
	cmd := exec.CommandContext(ctx, s.gitBin, "diff", "--no-ext-diff", "--no-textconv", "--no-color", "--no-renames", "--patch",
		pair.Before.TreeOID, pair.After.TreeOID, "--", ":(literal)"+path, ":(exclude,literal)"+path+"/")
	cmd.Dir, cmd.Env = s.workspace, gitEnvironment(s.shadowDir, s.workspace)
	var out patchBuffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return "", false, err
	}
	return strings.ToValidUTF8(string(out.data), "�"), out.truncated, nil
}
