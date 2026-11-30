package storage

import (
	"strings"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

func validGoalLimits() GoalLimits {
	return DefaultGoalLimits()
}

func TestValidateGoalInputTextAndUnicodeLength(t *testing.T) {
	limits := validGoalLimits()
	if err := ValidateGoalInput("修复失败测试", "", limits); err != nil {
		t.Fatalf("valid input: %v", err)
	}
	if err := ValidateGoalInput(strings.Repeat("目", 4000), strings.Repeat("标", 4000), limits); err != nil {
		t.Fatalf("4000 CJK runes should be valid: %v", err)
	}
	for _, tc := range []struct {
		name      string
		objective string
		criteria  string
	}{
		{name: "empty", objective: ""},
		{name: "whitespace", objective: " \t\n　 "},
		{name: "objective too long", objective: strings.Repeat("目", 4001)},
		{name: "criteria too long", objective: "valid", criteria: strings.Repeat("标", 4001)},
	} {
		if err := ValidateGoalInput(tc.objective, tc.criteria, limits); !domain.IsCode(err, domain.CodeInvalidArgument) {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}

func TestValidateGoalInputLimitBounds(t *testing.T) {
	for _, tc := range []struct {
		name   string
		limits GoalLimits
		valid  bool
	}{
		{name: "minimums", limits: GoalLimits{MaxTurns: 1, MaxSeconds: 60, MaxTokens: 10_000}, valid: true},
		{name: "maximums", limits: GoalLimits{MaxTurns: 200, MaxSeconds: 86_400, MaxTokens: 50_000_000}, valid: true},
		{name: "turns below", limits: GoalLimits{MaxTurns: 0, MaxSeconds: 60, MaxTokens: 10_000}},
		{name: "turns above", limits: GoalLimits{MaxTurns: 201, MaxSeconds: 60, MaxTokens: 10_000}},
		{name: "seconds below", limits: GoalLimits{MaxTurns: 1, MaxSeconds: 59, MaxTokens: 10_000}},
		{name: "seconds above", limits: GoalLimits{MaxTurns: 1, MaxSeconds: 86_401, MaxTokens: 10_000}},
		{name: "tokens below", limits: GoalLimits{MaxTurns: 1, MaxSeconds: 60, MaxTokens: 9_999}},
		{name: "tokens above", limits: GoalLimits{MaxTurns: 1, MaxSeconds: 60, MaxTokens: 50_000_001}},
	} {
		err := ValidateGoalInput("objective", "", tc.limits)
		if tc.valid && err != nil {
			t.Errorf("%s: %v", tc.name, err)
		}
		if !tc.valid && !domain.IsCode(err, domain.CodeInvalidArgument) {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}

func TestGoalTransitionTable(t *testing.T) {
	statuses := []GoalStatus{GoalStatusActive, GoalStatusPaused, GoalStatusWaiting, GoalStatusBlocked, GoalStatusBudgetLimited, GoalStatusComplete, GoalStatusCleared}
	actions := []GoalAction{GoalActionPause, GoalActionResume, GoalActionClear, GoalActionRestartPause}
	allowed := map[GoalAction]map[GoalStatus]GoalStatus{
		GoalActionPause: {
			GoalStatusActive:  GoalStatusPaused,
			GoalStatusWaiting: GoalStatusPaused,
		},
		GoalActionRestartPause: {
			GoalStatusActive:  GoalStatusPaused,
			GoalStatusWaiting: GoalStatusPaused,
		},
		GoalActionResume: {
			GoalStatusPaused:        GoalStatusActive,
			GoalStatusBlocked:       GoalStatusActive,
			GoalStatusBudgetLimited: GoalStatusActive,
		},
		GoalActionClear: {
			GoalStatusActive:        GoalStatusCleared,
			GoalStatusPaused:        GoalStatusCleared,
			GoalStatusWaiting:       GoalStatusCleared,
			GoalStatusBlocked:       GoalStatusCleared,
			GoalStatusBudgetLimited: GoalStatusCleared,
			GoalStatusComplete:      GoalStatusCleared,
		},
	}
	checked := 0
	for _, action := range actions {
		for _, from := range statuses {
			got, err := GoalTransition(from, action)
			if want, ok := allowed[action][from]; ok {
				if err != nil || got != want {
					t.Errorf("%s %s: got %s err %v, want %s", from, action, got, err, want)
				}
			} else if !domain.IsCode(err, domain.CodeConflict) {
				t.Errorf("%s %s: got %s err %v, want conflict", from, action, got, err)
			}
			checked++
		}
	}
	if checked != 28 {
		t.Fatalf("transition table checked %d cases", checked)
	}
	if _, err := GoalTransition(GoalStatus("bogus"), GoalActionPause); !domain.IsCode(err, domain.CodeInvalidArgument) {
		t.Fatalf("invalid status: %v", err)
	}
	if _, err := GoalTransition(GoalStatusActive, GoalAction("bogus")); !domain.IsCode(err, domain.CodeInvalidArgument) {
		t.Fatalf("invalid action: %v", err)
	}
}

func TestGoalBudgetLimitedResumeRequiresRaisedLimits(t *testing.T) {
	base := Goal{
		Status:     GoalStatusBudgetLimited,
		MaxTurns:   20,
		MaxSeconds: 7200,
		MaxTokens:  2_000_000,
	}
	within := base
	within.TurnsUsed = 19
	if got, err := ValidateGoalTransition(within, GoalActionResume); err != nil || got != GoalStatusActive {
		t.Fatalf("within limits: %s %v", got, err)
	}
	for _, mutate := range []func(*Goal){
		func(g *Goal) { g.TurnsUsed = g.MaxTurns },
		func(g *Goal) { g.SecondsUsed = g.MaxSeconds },
		func(g *Goal) { g.TokensUsed = g.MaxTokens },
	} {
		goal := base
		mutate(&goal)
		if _, err := ValidateGoalTransition(goal, GoalActionResume); !domain.IsCode(err, domain.CodeConflict) {
			t.Fatalf("at limit resume: %+v err %v", goal, err)
		}
	}
}
