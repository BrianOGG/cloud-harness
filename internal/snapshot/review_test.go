package snapshot

import (
	"slices"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func TestReviewPairsCaptureDuration(t *testing.T) {
	at := func(tick int) time.Time {
		if tick == 0 {
			return time.Time{} // Unknown in legacy metadata.
		}
		return time.Unix(int64(tick), 0).UTC()
	}
	rec := func(run, phase string, start, end int) storage.WorkspaceSnapshot {
		label := run + "/batch-1/exec_write/" + phase
		return storage.WorkspaceSnapshot{ID: label, Label: label, RunID: run, WorkspaceID: "ws", CaptureStartedAt: at(start), CreatedAt: at(end)}
	}
	checkpoint := func(phase string, start, end int) storage.WorkspaceSnapshot {
		s := rec("b", phase, start, end)
		s.Label = "b/batch-1/" + phase
		s.ID = s.Label
		return s
	}
	for _, tc := range []struct {
		name                             string
		selectedStart, selectedCreation  int
		foreign                          []storage.WorkspaceSnapshot
		foreignCreation, foreignTerminal int
		visible                          bool
	}{
		{"new disjoint despite earlier run creation", 10, 1, []storage.WorkspaceSnapshot{rec("b", "pre", 2, 3)}, 1, 9, true},
		{"missing post ends during baseline", 10, 1, []storage.WorkspaceSnapshot{rec("b", "pre", 2, 3)}, 1, 11, false},
		{"checkpoint finishing later cannot close a concurrent dispatch", 10, 1, []storage.WorkspaceSnapshot{rec("b", "pre", 3, 4), checkpoint("post", 2, 5)}, 1, 0, false},
		{"missing dispatch markers with open batch", 10, 1, []storage.WorkspaceSnapshot{checkpoint("pre", 2, 3)}, 1, 0, false},
		{"missing dispatch markers but batch terminal before baseline", 10, 1, []storage.WorkspaceSnapshot{checkpoint("pre", 2, 3)}, 1, 9, true},
		{"legacy baseline could have overlapped", 0, 1, []storage.WorkspaceSnapshot{rec("b", "pre", 2, 3)}, 1, 9, false},
		{"legacy baseline created after terminal", 0, 10, []storage.WorkspaceSnapshot{rec("b", "pre", 2, 3)}, 1, 9, true},
		{"legacy baseline without creation", 0, 0, []storage.WorkspaceSnapshot{rec("b", "pre", 2, 3)}, 1, 9, false},
		{"foreign post ends inside selected pre", 10, 1, []storage.WorkspaceSnapshot{rec("b", "pre", 2, 3), rec("b", "post", 8, 11)}, 1, 12, false},
		{"foreign pre begins inside selected post", 10, 1, []storage.WorkspaceSnapshot{rec("b", "pre", 19, 21), rec("b", "post", 24, 25)}, 1, 26, false},
		{"captures touch at same instant", 10, 1, []storage.WorkspaceSnapshot{rec("b", "pre", 20, 21), rec("b", "post", 24, 25)}, 1, 26, false},
		{"disjoint new captures", 10, 1, []storage.WorkspaceSnapshot{rec("b", "pre", 21, 22), rec("b", "post", 24, 25)}, 1, 26, true},
		{"missing pre overlaps final capture", 10, 1, []storage.WorkspaceSnapshot{rec("b", "post", 24, 25)}, 19, 26, false},
		{"missing legacy pre started later", 10, 1, []storage.WorkspaceSnapshot{rec("b", "post", 0, 25)}, 21, 26, true},
		{"legacy foreign capture could overlap", 10, 1, []storage.WorkspaceSnapshot{rec("b", "pre", 0, 22), rec("b", "post", 0, 25)}, 1, 26, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			history := append([]storage.WorkspaceSnapshot{rec("a", "pre", tc.selectedStart, 13), rec("a", "post", 17, 20)}, tc.foreign...)
			slices.SortFunc(history, func(a, b storage.WorkspaceSnapshot) int { return a.CreatedAt.Compare(b.CreatedAt) })
			bounds := func(id string) (time.Time, time.Time) {
				if id == "a" {
					return at(tc.selectedCreation), at(30)
				}
				return at(tc.foreignCreation), at(tc.foreignTerminal)
			}
			pairs, partial := ReviewPairs(history, "a", "ws", "/workspace", bounds)
			if (len(pairs) == 1) != tc.visible || partial == tc.visible {
				t.Fatalf("visible=%t: pairs=%v, incomplete=%t", tc.visible, pairs, partial)
			}
		})
	}
}

func TestReviewPairsRewindWindow(t *testing.T) {
	at := func(sec int) time.Time { return time.Unix(int64(sec), 0).UTC() }
	label := func(sec int) string { return "rewind-safety/b/" + at(sec).Format("20060102T150405.000000000Z") }
	pair := []storage.WorkspaceSnapshot{
		{ID: "pre", RunID: "a", Label: "a/batch-1/exec_x/pre", WorkspaceID: "ws", CaptureStartedAt: at(10), CreatedAt: at(11)},
		{ID: "post", RunID: "a", Label: "a/batch-1/exec_x/post", WorkspaceID: "ws", CaptureStartedAt: at(19), CreatedAt: at(20)},
	}
	for _, tc := range []struct {
		name, label, owner  string
		runCreated, created int
		finished            time.Time
		visible             bool
	}{
		{"pair finished before rewind", label(21), "b", 1, 25, time.Time{}, true},
		{"pair touches rewind start", label(20), "b", 1, 25, time.Time{}, false},
		{"rewind during pair", label(15), "b", 1, 25, time.Time{}, false},
		{"writes can follow safety tree", label(4), "b", 1, 5, time.Time{}, false},
		{"rewind finished before pair", label(4), "b", 1, 5, at(9), true},
		{"rewind finish touches baseline", label(4), "b", 1, 5, at(10), false},
		{"contradictory finish", label(4), "b", 1, 5, at(3), false},
		{"timestamp predates owner", label(15), "b", 22, 25, time.Time{}, false},
		{"tree predates owner", label(21), "b", 26, 25, time.Time{}, false},
		{"timestamp after tree", label(26), "b", 1, 25, time.Time{}, false},
		{"malformed timestamp", "rewind-safety/b/bad", "b", 1, 25, time.Time{}, false},
		{"wrong label owner", label(21), "a", 1, 25, time.Time{}, false},
		{"unknown owner", label(21), "", 1, 25, time.Time{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			history := append(slices.Clone(pair), storage.WorkspaceSnapshot{ID: "safety", RunID: tc.owner, Label: tc.label, WorkspaceID: "ws", CreatedAt: at(tc.created), RestoreFinishedAt: tc.finished})
			slices.SortFunc(history, func(a, b storage.WorkspaceSnapshot) int { return a.CreatedAt.Compare(b.CreatedAt) })
			// The original run completed long before its code was rewound.
			pairs, incomplete := ReviewPairs(history, "a", "ws", "/workspace", func(string) (time.Time, time.Time) { return at(tc.runCreated), at(tc.runCreated + 1) })
			if (len(pairs) == 1) != tc.visible || incomplete == tc.visible {
				t.Fatalf("pairs=%v incomplete=%v, want visible=%v", pairs, incomplete, tc.visible)
			}
		})
	}
}

func TestReviewPairsPartialForeignOverlap(t *testing.T) {
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	var records []storage.WorkspaceSnapshot
	for i, label := range []string{"b/batch-1/exec_x/pre", "a/batch-1/exec_x/pre", "a/batch-1/exec_x/post", "a/batch-2/exec_y/pre", "a/batch-2/exec_y/post"} {
		at := start.Add(time.Duration(i) * time.Second)
		records = append(records, storage.WorkspaceSnapshot{ID: label, Label: label, RunID: label[:1], WorkspaceID: "ws", CaptureStartedAt: at, CreatedAt: at})
	}
	bounds := func(string) (time.Time, time.Time) { return start, records[1].CreatedAt }
	pairs, partial := ReviewPairs(records, "a", "ws", "/workspace", bounds)
	if !partial || len(pairs) != 1 || pairs[0].Number != 2 {
		t.Fatalf("overlap should affect only the first pair: %v, partial=%t", pairs, partial)
	}
	records[3].CreatedAt = time.Time{} // No timestamp evidence of separation.
	pairs, partial = ReviewPairs(records, "a", "ws", "/workspace", bounds)
	if !partial || len(pairs) != 0 {
		t.Fatalf("incomplete timeline should stay conservative: %v, partial=%t", pairs, partial)
	}
}

func TestReviewPairsUsesOnlyCompleteExecutionAttempts(t *testing.T) {
	snap := func(run, label string) storage.WorkspaceSnapshot {
		return storage.WorkspaceSnapshot{ID: run + "/" + label, Label: run + "/" + label, RunID: run, WorkspaceID: "ws", WorkspacePath: "/workspace"}
	}
	oldPre, oldPost := snap("run_a", "batch-1/pre"), snap("run_a", "batch-1/post")
	a, b := snap("run_a", "batch-1/exec_one/pre"), snap("run_a", "batch-1/exec_one/post")
	c, d := snap("run_a", "batch-1/exec_retry/pre"), snap("run_a", "batch-1/exec_retry/post")
	x, y := snap("run_b", "batch-1/exec_one/pre"), snap("run_b", "batch-1/exec_one/post")
	type records = []storage.WorkspaceSnapshot
	for _, tc := range []struct {
		name    string
		history records
		want    records // consecutive before/after endpoints
		partial bool
	}{
		{"legacy single post may follow approval", records{oldPre, oldPost}, nil, true},
		{"legacy multiple posts", records{oldPre, oldPost, oldPost}, nil, true},
		{"resumed legacy batch", records{oldPre, c, d, oldPost}, records{c, d}, false},
		{"upgrade after a legacy execution", records{oldPre, oldPost, c, d, oldPost}, records{c, d}, true},
		{"independent attempts with same batch", records{oldPre, a, b, oldPost, x, y, c, d, oldPost}, records{a, b, c, d}, false},
		{"missing post then retry", records{a, c, d}, records{c, d}, true},
		{"missing retry pre", records{a, b, d}, records{a, b}, true},
		{"different attempts never pair", records{a, d}, nil, true},
		{"duplicate post", records{a, b, b}, nil, true},
		{"reversed", records{b, a}, nil, true},
		{"nested foreign", records{a, x, y, b}, nil, true},
		{"enclosing foreign", records{x, a, b, y}, nil, true},
		{"foreign still executing", records{x, a, b}, nil, true},
		{"foreign missing post before closed checkpoint", records{x, snap("run_b", "batch-1/post"), a, b}, records{a, b}, false},
		{"foreign legacy start in interval", records{a, snap("run_b", "batch-9/pre"), b}, nil, true},
		{"nested legacy foreign", records{a, snap("run_b", "batch-8/pre"), snap("run_b", "batch-8/post"), b}, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for i := range tc.history {
				at := time.Unix(int64(i+1), 0)
				tc.history[i].CreatedAt = at
				tc.history[i].CaptureStartedAt = at.Add(-time.Millisecond)
			}
			pairs, partial := ReviewPairs(tc.history, "run_a", "ws", "/workspace", nil)
			if partial != tc.partial || 2*len(pairs) != len(tc.want) {
				t.Fatalf("pairs=%v incomplete=%v", pairs, partial)
			}
			for i, pair := range pairs {
				if pair.Number != 1 || pair.Before.ID != tc.want[2*i].ID || pair.After.ID != tc.want[2*i+1].ID {
					t.Fatalf("unexpected endpoints: %+v", pair)
				}
			}
		})
	}
}
