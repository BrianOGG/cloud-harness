package sqlite

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func TestSessionRewindToRunPreservesEarlierTurnsAndResetsMessageSync(t *testing.T) {
	ctx := context.Background()
	db := openTest(t)
	base := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

	if err := db.CreateSession(ctx, storage.Session{ID: "ses_rw", CreatedAt: base, UpdatedAt: base}); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateSession(ctx, storage.Session{ID: "ses_other", CreatedAt: base, UpdatedAt: base}); err != nil {
		t.Fatal(err)
	}

	// Turn 1 (keep), Turn 2 (target), Turn 3 (drop along with Turn 2)
	turns := []struct {
		turnID, runID, prompt string
		at                    time.Time
	}{
		{"trn_1", "run_1", "first question", base.Add(time.Second)},
		{"trn_2", "run_2", "second question", base.Add(2 * time.Second)},
		{"trn_3", "run_3", "third question", base.Add(3 * time.Second)},
	}
	for _, tc := range turns {
		if err := db.CreateTurn(ctx, storage.Turn{ID: tc.turnID, SessionID: "ses_rw", UserInput: tc.prompt, Status: "completed", CreatedAt: tc.at}); err != nil {
			t.Fatal(err)
		}
		if err := db.CreateRun(ctx, storage.Run{
			ID: tc.runID, SessionID: "ses_rw", TurnID: tc.turnID, Status: domain.RunCompleted,
			Budget: domain.DefaultBudget(), Version: 1, FinalAnswer: "answer for " + tc.turnID,
			CreatedAt: tc.at, UpdatedAt: tc.at,
		}); err != nil {
			t.Fatal(err)
		}
		if err := db.SaveTurnSummary(ctx, tc.turnID, "summary "+tc.turnID, tc.turnID); err != nil {
			t.Fatal(err)
		}
		if err := db.IndexHistory(ctx, storage.HistoryDoc{SourceID: tc.turnID, SessionID: "ses_rw", RawText: tc.prompt, Metadata: json.RawMessage(`{}`), CreatedAt: tc.at}); err != nil {
			t.Fatal(err)
		}
		if err := db.SaveMemory(ctx, "ses_rw", `{"note":"`+tc.turnID+`"}`, `["`+tc.turnID+`"]`); err != nil {
			t.Fatal(err)
		}
	}

	// Preview Turn 2: drops 2 turns & 2 runs, not latest turn.
	plan, err := db.PreviewSessionRewind(ctx, "ses_rw", "run_2")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Prompt != "second question" || plan.TruncatedTurns != 2 || plan.TruncatedRuns != 2 || plan.IsLatestTurn {
		t.Fatalf("unexpected plan: %+v", plan)
	}

	// Sync before rewind to establish a generation baseline.
	syncBefore, err := db.SyncMessages(ctx, "ses_rw", 0, 0, 50)
	if err != nil || len(syncBefore.Messages) < 3 {
		t.Fatalf("syncBefore=%+v err=%v", syncBefore, err)
	}

	// Rewind to Turn 2.
	res, err := db.RewindSessionToRun(ctx, "ses_rw", "run_2")
	if err != nil {
		t.Fatal(err)
	}
	if res.Prompt != "second question" || res.DeletedRuns != 2 || res.DeletedTurns != 2 {
		t.Fatalf("unexpected rewind result: %+v", res)
	}

	// Only Turn 1 & Run 1 remain; memory reverted to trn_1; message_sync advances generation (Reset == true).
	runs, err := db.ListRuns(ctx, "ses_rw")
	if err != nil || len(runs) != 1 || runs[0].ID != "run_1" {
		t.Fatalf("runs after rewind=%+v err=%v", runs, err)
	}
	syncAfter, err := db.SyncMessages(ctx, "ses_rw", syncBefore.Generation, syncBefore.Revision, 50)
	if err != nil || !syncAfter.Reset {
		t.Fatalf("expected SyncMessages reset after rewind: before=%+v after=%+v err=%v", syncBefore, syncAfter, err)
	}
	for _, msg := range syncAfter.Messages {
		if msg.TurnID == "trn_2" || msg.TurnID == "trn_3" || msg.RunID == "run_2" || msg.RunID == "run_3" {
			t.Fatalf("rewound message survived: %+v", msg)
		}
	}
	memRaw, _, err := db.LatestMemory(ctx, "ses_rw")
	if err != nil || memRaw != `{"note":"trn_1"}` {
		t.Fatalf("memory not rolled back: %q err=%v", memRaw, err)
	}
	if _, err := db.GetHistory(ctx, "trn_2"); !domain.IsCode(err, domain.CodeNotFound) {
		t.Fatalf("history doc for trn_2 survived: %v", err)
	}
	if violations, err := db.ForeignKeyCheck(ctx); err != nil || len(violations) != 0 {
		t.Fatalf("fk violations after rewind: %+v err=%v", violations, err)
	}
}
