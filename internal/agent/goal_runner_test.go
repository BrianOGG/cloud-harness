package agent

import (
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func blockerReport(blocker string) storage.GoalRun {
	return storage.GoalRun{Trigger: storage.GoalTriggerContinue, ReportStatus: "blocked", ReportSummary: "blocked", ReportBlocker: blocker}
}

func TestCompletedGoalPatchBlockerStreakRules(t *testing.T) {
	base := storage.Goal{Status: storage.GoalStatusActive, MaxTurns: 20, MaxSeconds: 7200, MaxTokens: 2000000}
	run := storage.Run{Status: domain.RunCompleted, FinalAnswer: "progress"}

	first := completedGoalPatch(base, blockerReport(" Network   unavailable "), run, false)
	if first.BlockerStreak != 1 || first.LastBlocker != "network unavailable" || first.Status != storage.GoalStatusActive {
		t.Fatalf("first blocker %+v", first)
	}
	base.BlockerStreak, base.LastBlocker = first.BlockerStreak, first.LastBlocker
	second := completedGoalPatch(base, blockerReport("network unavailable"), run, false)
	if second.BlockerStreak != 2 {
		t.Fatalf("same blocker did not increment: %+v", second)
	}
	base.BlockerStreak, base.LastBlocker = second.BlockerStreak, second.LastBlocker
	different := completedGoalPatch(base, blockerReport("permission denied"), run, false)
	if different.BlockerStreak != 1 || different.LastBlocker != "permission denied" {
		t.Fatalf("different blocker did not restart streak: %+v", different)
	}
	clean := completedGoalPatch(base, storage.GoalRun{Trigger: storage.GoalTriggerContinue}, run, false)
	if clean.BlockerStreak != 0 || clean.LastBlocker != "" {
		t.Fatalf("clean turn did not reset: %+v", clean)
	}
	empty := completedGoalPatch(base, storage.GoalRun{Trigger: storage.GoalTriggerContinue}, storage.Run{Status: domain.RunCompleted}, true)
	if empty.BlockerStreak != 1 || empty.LastBlocker != "empty_response" {
		t.Fatalf("empty response audit: %+v", empty)
	}
}
