package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

// GoalStatus is the durable control state of a session goal.
type GoalStatus string

const (
	GoalStatusActive        GoalStatus = "active"
	GoalStatusPaused        GoalStatus = "paused"
	GoalStatusWaiting       GoalStatus = "waiting"
	GoalStatusBlocked       GoalStatus = "blocked"
	GoalStatusBudgetLimited GoalStatus = "budget_limited"
	GoalStatusComplete      GoalStatus = "complete"
	GoalStatusCleared       GoalStatus = "cleared"
)

// GoalAction is a control operation on a goal.
type GoalAction string

const (
	GoalActionPause        GoalAction = "pause"
	GoalActionResume       GoalAction = "resume"
	GoalActionClear        GoalAction = "clear"
	GoalActionRestartPause GoalAction = "restart_pause"
)

const (
	// GoalPauseReasonServerRestart records the startup safety pause.
	GoalPauseReasonServerRestart = "server_restart"
)

const (
	DefaultGoalMaxTurns   = 20
	DefaultGoalMaxSeconds = 7200
	DefaultGoalMaxTokens  = 2_000_000
)

const (
	goalMaxTextRunes = 4000
	goalMinTurns     = 1
	goalMaxTurns     = 200
	goalMinSeconds   = 60
	goalMaxSeconds   = 86400
	goalMinTokens    = 10_000
	goalMaxTokens    = 50_000_000
)

// GoalLimits are the operator-configured resource caps for one goal.
type GoalLimits struct {
	MaxTurns   int64 `json:"max_turns"`
	MaxSeconds int64 `json:"max_seconds"`
	MaxTokens  int64 `json:"max_tokens"`
}

// DefaultGoalLimits returns the limits applied when a create request omits them.
func DefaultGoalLimits() GoalLimits {
	return GoalLimits{MaxTurns: DefaultGoalMaxTurns, MaxSeconds: DefaultGoalMaxSeconds, MaxTokens: DefaultGoalMaxTokens}
}

// Goal is the durable record for one session objective. Usage fields are
// updated by the goal runner; the control API treats them as read-only.
type Goal struct {
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
	ID              string     `json:"id"`
	SessionID       string     `json:"session_id"`
	Objective       string     `json:"objective"`
	SuccessCriteria string     `json:"success_criteria"`
	Status          GoalStatus `json:"status"`
	MaxTurns        int64      `json:"max_turns"`
	MaxSeconds      int64      `json:"max_seconds"`
	MaxTokens       int64      `json:"max_tokens"`
	TurnsUsed       int64      `json:"turns_used"`
	SecondsUsed     int64      `json:"seconds_used"`
	TokensUsed      int64      `json:"tokens_used"`
	BlockerStreak   int64      `json:"blocker_streak"`
	LastBlocker     string     `json:"last_blocker"`
	LastRunID       string     `json:"last_run_id"`
	LastVerdict     string     `json:"last_verdict"`
	PauseReason     string     `json:"pause_reason"`
	Version         int64      `json:"version"`
}

// Goal turn triggers recorded in goal_runs.
const (
	GoalTriggerStart    = "start"
	GoalTriggerContinue = "continue"
	GoalTriggerUser     = "user"
	GoalTriggerWrapUp   = "wrap_up"
)

// GoalSpecHash identifies the user-editable objective, criteria, and limits a
// goal turn was started with. It is not a secret and is never used for security.
func GoalSpecHash(objective, successCriteria string, limits GoalLimits) string {
	raw, _ := json.Marshal(struct {
		Objective       string `json:"objective"`
		SuccessCriteria string `json:"success_criteria"`
		MaxTurns        int64  `json:"max_turns"`
		MaxSeconds      int64  `json:"max_seconds"`
		MaxTokens       int64  `json:"max_tokens"`
	}{objective, successCriteria, limits.MaxTurns, limits.MaxSeconds, limits.MaxTokens})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// GoalEvidenceItem is the model's structured evidence that one success
// criterion is satisfied. Both fields are model-supplied data, not instructions.
type GoalEvidenceItem struct {
	Criterion string `json:"criterion"`
	Evidence  string `json:"evidence"`
}

// GoalRun links one root run to a goal. run_id is deliberately not a foreign
// key: continuation rows reserve their id before the run row is inserted.
type GoalRun struct {
	CreatedAt      time.Time          `json:"created_at"`
	RunID          string             `json:"run_id"`
	GoalID         string             `json:"goal_id"`
	SessionID      string             `json:"session_id"`
	Seq            int64              `json:"seq"`
	Trigger        string             `json:"trigger"`
	GoalVersion    int64              `json:"goal_version"`
	ObjectiveHash  string             `json:"objective_hash"`
	Accounted      bool               `json:"accounted"`
	Outcome        string             `json:"outcome"`
	ReportStatus   string             `json:"report_status,omitempty"`
	ReportSummary  string             `json:"report_summary,omitempty"`
	ReportBlocker  string             `json:"report_blocker,omitempty"`
	ReportEvidence []GoalEvidenceItem `json:"report_evidence,omitempty"`
	Verdict        string             `json:"verdict,omitempty"`
	VerdictReason  string             `json:"verdict_reason,omitempty"`
	VerdictMissing []string           `json:"verdict_missing,omitempty"`
	VerifierModel  string             `json:"verifier_model,omitempty"`
	VerifierTokens int64              `json:"verifier_tokens,omitempty"`
}

// GoalVerdictRecord is the final independent verification outcome. Verdict
// must be met, not_met, or impossible; missing contains criterion gaps.
type GoalVerdictRecord struct {
	Verdict       string
	Reason        string
	Missing       []string
	Model         string
	VerifierUsage domain.UsageCharge
}

// GoalTurnReservationRequest atomically reserves one turn for a goal.
type GoalTurnReservationRequest struct {
	GoalID          string
	ExpectedVersion int64
	Trigger         string
	RunID           string
	Now             time.Time
}

// GoalTurnReservation is the result of a successful reservation. Reserved is
// false when the goal is not currently eligible; that is not an error.
type GoalTurnReservation struct {
	Goal     Goal
	Run      GoalRun
	Reserved bool
}

// GoalRunOutcomePatch is the runner-controlled state applied atomically with
// the run's exactly-once usage accounting. Objective, criteria, and limits are
// deliberately absent so the runner cannot overwrite a user edit.
type GoalRunOutcomePatch struct {
	RunID           string
	ExpectedVersion int64
	Status          GoalStatus
	BlockerStreak   int64
	LastBlocker     string
	LastVerdict     string
	PauseReason     string
}

// GoalRunAccounting is the state after applying a terminal run outcome.
// Applied is false when the run had already been accounted.
type GoalRunAccounting struct {
	Goal    Goal
	Run     GoalRun
	Applied bool
}

// GoalOpen reports whether status counts toward the one-open-goal rule.
func GoalOpen(status GoalStatus) bool {
	return status != GoalStatusComplete && status != GoalStatusCleared && ValidGoalStatus(status)
}

// ValidGoalStatus reports whether status is one of the durable states.
func ValidGoalStatus(status GoalStatus) bool {
	switch status {
	case GoalStatusActive, GoalStatusPaused, GoalStatusWaiting, GoalStatusBlocked, GoalStatusBudgetLimited, GoalStatusComplete, GoalStatusCleared:
		return true
	}
	return false
}

// ValidateGoalInput validates user-controlled goal text and fully resolved
// limits. Lengths count Unicode characters, not bytes.
func ValidateGoalInput(objective, successCriteria string, limits GoalLimits) error {
	objective = strings.TrimSpace(objective)
	if objective == "" {
		return domain.E(domain.CodeInvalidArgument, "目标不能为空")
	}
	if utf8.RuneCountInString(objective) > goalMaxTextRunes {
		return domain.E(domain.CodeInvalidArgument, "目标最多 4000 个字符")
	}
	if utf8.RuneCountInString(successCriteria) > goalMaxTextRunes {
		return domain.E(domain.CodeInvalidArgument, "完成标准最多 4000 个字符")
	}
	if limits.MaxTurns < goalMinTurns || limits.MaxTurns > goalMaxTurns {
		return domain.E(domain.CodeInvalidArgument, "最多轮次必须在 1 到 200 之间")
	}
	if limits.MaxSeconds < goalMinSeconds || limits.MaxSeconds > goalMaxSeconds {
		return domain.E(domain.CodeInvalidArgument, "最长时间必须在 60 到 86400 秒之间")
	}
	if limits.MaxTokens < goalMinTokens || limits.MaxTokens > goalMaxTokens {
		return domain.E(domain.CodeInvalidArgument, "token 上限必须在 10000 到 50000000 之间")
	}
	return nil
}

// ValidateGoal validates the user-controlled and state fields the store is
// responsible for enforcing. IDs, timestamps, and version are store metadata.
func ValidateGoal(g Goal) error {
	if err := ValidateGoalInput(g.Objective, g.SuccessCriteria, GoalLimits{MaxTurns: g.MaxTurns, MaxSeconds: g.MaxSeconds, MaxTokens: g.MaxTokens}); err != nil {
		return err
	}
	if !ValidGoalStatus(g.Status) {
		return domain.E(domain.CodeInvalidArgument, "目标状态无效")
	}
	if g.TurnsUsed < 0 || g.SecondsUsed < 0 || g.TokensUsed < 0 || g.BlockerStreak < 0 {
		return domain.E(domain.CodeInvalidArgument, "目标用量不能为负数")
	}
	return nil
}

// GoalWithinLimits reports whether every usage counter is still strictly
// below its limit. Equality means the cap has been reached.
func GoalWithinLimits(g Goal) bool {
	return g.TurnsUsed < g.MaxTurns && g.SecondsUsed < g.MaxSeconds && g.TokensUsed < g.MaxTokens
}

// GoalTransition returns the status produced by action. It is deliberately
// limited to state-machine legality; ValidateGoalTransition adds the usage
// guard that applies when resuming a budget-limited goal.
func GoalTransition(from GoalStatus, action GoalAction) (GoalStatus, error) {
	if !ValidGoalStatus(from) {
		return "", domain.E(domain.CodeInvalidArgument, "目标状态无效")
	}
	switch action {
	case GoalActionPause, GoalActionRestartPause:
		if from == GoalStatusActive || from == GoalStatusWaiting {
			return GoalStatusPaused, nil
		}
		return "", domain.E(domain.CodeConflict, "目标当前不能暂停")
	case GoalActionResume:
		if from == GoalStatusPaused || from == GoalStatusBlocked || from == GoalStatusBudgetLimited {
			return GoalStatusActive, nil
		}
		return "", domain.E(domain.CodeConflict, "目标当前不能继续")
	case GoalActionClear:
		if from == GoalStatusCleared {
			return "", domain.E(domain.CodeConflict, "目标已经清除")
		}
		return GoalStatusCleared, nil
	}
	return "", domain.E(domain.CodeInvalidArgument, "目标操作无效")
}

// ValidateGoalTransition applies GoalTransition to one concrete goal.
func ValidateGoalTransition(g Goal, action GoalAction) (GoalStatus, error) {
	to, err := GoalTransition(g.Status, action)
	if err != nil {
		return "", err
	}
	if action == GoalActionResume && g.Status == GoalStatusBudgetLimited && !GoalWithinLimits(g) {
		return "", domain.E(domain.CodeConflict, "目标已达上限，请先提高上限")
	}
	return to, nil
}

// GoalStore persists goal control state.
type GoalStore interface {
	CreateGoal(ctx context.Context, g Goal) (Goal, error)
	// CurrentGoal returns the session's open goal. If none is open it returns
	// the most recently updated terminal goal so clients can show its result;
	// it returns CodeNotFound when the session never had a goal.
	CurrentGoal(ctx context.Context, sessionID string) (Goal, error)
	// UpdateGoal replaces mutable goal fields when expectedVersion still
	// matches, increments version, and refreshes updated_at.
	UpdateGoal(ctx context.Context, g Goal, expectedVersion int64) (Goal, error)
	// PauseActiveGoals moves every active or waiting goal to paused with reason.
	PauseActiveGoals(ctx context.Context, reason string, now time.Time) (int, error)
	// ListGoalsForRunner returns a bounded set of goals that may need runner
	// work or exactly-once accounting for an already finished goal run.
	ListGoalsForRunner(ctx context.Context, limit int) ([]Goal, error)
	// ReserveGoalTurn atomically verifies eligibility, inserts goal_runs, and
	// bumps the goal version. A false Reserved result means "not eligible".
	ReserveGoalTurn(ctx context.Context, in GoalTurnReservationRequest) (GoalTurnReservation, error)
	// LatestGoalRun returns the highest-seq link for goalID.
	LatestGoalRun(ctx context.Context, goalID string) (GoalRun, bool, error)
	// GoalRunForRun returns the link for runID, if any.
	GoalRunForRun(ctx context.Context, runID string) (GoalRun, bool, error)
	// ListGoalRuns lists a session's goal links in seq order, bounded by limit.
	ListGoalRuns(ctx context.Context, sessionID string, limit int) ([]GoalRun, error)
	// LinkGoalUserRun links a root non-plan run to an active or waiting goal.
	// It is idempotent for the same run and reports whether a row was inserted.
	LinkGoalUserRun(ctx context.Context, run Run, now time.Time) (bool, error)
	// RecordGoalReport stores the model's terminal-status report for a linked
	// run without changing goal status. Re-reporting replaces the draft report.
	RecordGoalReport(ctx context.Context, runID, status, summary, blocker string, evidence []GoalEvidenceItem) (GoalRun, error)
	// BeginGoalVerification atomically marks a run's verification pending. It
	// returns started=false when a final verdict or an existing reservation is
	// already present, which makes verifier calls single-consumer and retry-safe.
	BeginGoalVerification(ctx context.Context, runID string) (GoalRun, bool, error)
	// RecordGoalVerdict replaces a pending verification marker with the final
	// verdict and charges verifier usage to the run budget atomically. A call
	// after a final verdict is a no-op so verifier tokens cannot be charged twice.
	RecordGoalVerdict(ctx context.Context, runID string, verdict GoalVerdictRecord) (GoalRun, error)
	// ApplyGoalRunOutcome folds a terminal run into usage and applies patch in
	// one transaction. It is exactly-once: a repeated call returns Applied false.
	ApplyGoalRunOutcome(ctx context.Context, patch GoalRunOutcomePatch) (GoalRunAccounting, error)
	// MarkGoalRunStartFailed closes a reserved row whose run never existed.
	MarkGoalRunStartFailed(ctx context.Context, runID string) error
}
