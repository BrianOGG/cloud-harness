package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/internal/tools"
)

// PauseGoalsOnStart is the restart safety stop for unattended goal execution.
// The runner resumes goals only after an explicit operator action.
func (m *Manager) PauseGoalsOnStart(ctx context.Context) (int, error) {
	if m == nil || m.Store == nil {
		return 0, nil
	}
	return m.Store.PauseActiveGoals(ctx, storage.GoalPauseReasonServerRestart, m.now())
}

const (
	GoalToolGet    = "get_goal"
	GoalToolUpdate = "update_goal"
)

func isGoalTool(name string) bool {
	return name == GoalToolGet || name == GoalToolUpdate
}

func (m *Manager) goalLink(ctx context.Context, runID string) (storage.GoalRun, error) {
	if m == nil || m.Store == nil || runID == "" {
		return storage.GoalRun{}, domain.E(domain.CodeToolError, "unknown tool "+GoalToolGet)
	}
	gr, ok, err := m.Store.GoalRunForRun(ctx, runID)
	if err != nil {
		return storage.GoalRun{}, err
	}
	if !ok {
		return storage.GoalRun{}, domain.E(domain.CodeToolError, "unknown tool")
	}
	return gr, nil
}

func remainingLimit(used, max int64) int64 {
	if max < used {
		return 0
	}
	return max - used
}

// goalCriteriaItems treats every non-empty line of success_criteria as one
// criterion. Bullets and simple numeric prefixes are formatting, not content.
// The rule is deliberately deterministic and line-based.
func goalCriteriaItems(criteria string) []string {
	var out []string
	for _, line := range strings.Split(criteria, "\n") {
		line = normalizeGoalCriterion(line)
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

func normalizeGoalCriterion(text string) string {
	text = strings.ToLower(strings.Join(strings.Fields(text), " "))
	for {
		trimmed := strings.TrimSpace(text)
		if trimmed == "" {
			return ""
		}
		if strings.HasPrefix(trimmed, "-") || strings.HasPrefix(trimmed, "*") || strings.HasPrefix(trimmed, "•") {
			text = strings.TrimSpace(trimmed[1:])
			continue
		}
		i := 0
		for i < len(trimmed) && trimmed[i] >= '0' && trimmed[i] <= '9' {
			i++
		}
		if i > 0 && i+1 < len(trimmed) && (trimmed[i] == '.' || trimmed[i] == ')') && trimmed[i+1] == ' ' {
			text = strings.TrimSpace(trimmed[i+1:])
			continue
		}
		return strings.TrimRight(trimmed, " .;:")
	}
}

func validateGoalCompletionEvidence(goal storage.Goal, evidence []storage.GoalEvidenceItem) error {
	if len(evidence) == 0 {
		return domain.E(domain.CodeToolError, "complete requires a non-empty evidence list with one {criterion,evidence} item for each success criterion")
	}
	if len(evidence) > 100 {
		return domain.E(domain.CodeToolError, "complete evidence is limited to 100 items")
	}
	covered := map[string]bool{}
	for _, item := range evidence {
		criterion := normalizeGoalCriterion(item.Criterion)
		if criterion == "" {
			return domain.E(domain.CodeToolError, "complete evidence item has a blank criterion")
		}
		if strings.TrimSpace(item.Evidence) == "" {
			return domain.E(domain.CodeToolError, "complete evidence item has blank evidence")
		}
		if len(item.Criterion) > 2048 || len(item.Evidence) > 8192 {
			return domain.E(domain.CodeToolError, "complete evidence item is too long")
		}
		for _, required := range goalCriteriaItems(goal.SuccessCriteria) {
			// The item must contain the complete normalized criterion line. This
			// conservative substring rule avoids fuzzy matching while allowing the
			// model to prefix labels such as "criterion:".
			if strings.Contains(criterion, required) {
				covered[required] = true
			}
		}
	}
	var missing []string
	for _, required := range goalCriteriaItems(goal.SuccessCriteria) {
		if !covered[required] {
			missing = append(missing, required)
		}
	}
	if len(missing) > 0 {
		return domain.E(domain.CodeToolError, "complete evidence does not cover every success criterion; missing: "+strings.Join(missing, "; "))
	}
	return nil
}

func (m *Manager) executeGetGoal(ctx context.Context, _ json.RawMessage) (json.RawMessage, error) {
	runID, _ := ctx.Value(runKey).(string)
	gr, err := m.goalLink(ctx, runID)
	if err != nil {
		return nil, domain.E(domain.CodeToolError, "unknown tool "+GoalToolGet)
	}
	goal, err := m.Store.CurrentGoal(ctx, gr.SessionID)
	if err != nil {
		return nil, err
	}
	if goal.ID != gr.GoalID {
		return nil, domain.E(domain.CodeConflict, "goal link is no longer current")
	}
	return json.Marshal(map[string]any{
		"goal_id": goal.ID, "objective": goal.Objective, "success_criteria": goal.SuccessCriteria, "status": goal.Status,
		"limits": map[string]int64{"max_turns": goal.MaxTurns, "max_seconds": goal.MaxSeconds, "max_tokens": goal.MaxTokens},
		"usage":  map[string]int64{"turns_used": goal.TurnsUsed, "seconds_used": goal.SecondsUsed, "tokens_used": goal.TokensUsed},
		"remaining": map[string]int64{
			"turns": remainingLimit(goal.TurnsUsed, goal.MaxTurns), "seconds": remainingLimit(goal.SecondsUsed, goal.MaxSeconds), "tokens": remainingLimit(goal.TokensUsed, goal.MaxTokens),
		},
		"blocker_streak": goal.BlockerStreak, "last_blocker": goal.LastBlocker, "seq": gr.Seq, "trigger": gr.Trigger,
	})
}

func (m *Manager) executeUpdateGoal(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	runID, _ := ctx.Value(runKey).(string)
	gr, err := m.goalLink(ctx, runID)
	if err != nil {
		return nil, domain.E(domain.CodeToolError, "unknown tool "+GoalToolUpdate)
	}
	var body struct {
		Status   string                     `json:"status"`
		Summary  string                     `json:"summary"`
		Blocker  string                     `json:"blocker"`
		Evidence []storage.GoalEvidenceItem `json:"evidence"`
	}
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		return nil, domain.E(domain.CodeInvalidArgument, "update_goal arguments must be a JSON object with status, summary, and optional blocker")
	}
	if body.Status != "complete" && body.Status != "blocked" {
		return nil, domain.E(domain.CodeInvalidArgument, "update_goal status must be complete or blocked; the model cannot pause, resume, or change goal limits")
	}
	if strings.TrimSpace(body.Summary) == "" {
		return nil, domain.E(domain.CodeInvalidArgument, "update_goal requires a non-empty summary; complete reports must list each success criterion and its evidence")
	}
	if body.Status == "blocked" && strings.TrimSpace(body.Blocker) == "" {
		return nil, domain.E(domain.CodeInvalidArgument, "blocked requires a blocker")
	}
	if body.Status == "complete" {
		goal, err := m.Store.CurrentGoal(ctx, gr.SessionID)
		if err != nil {
			return nil, err
		}
		if err := validateGoalCompletionEvidence(goal, body.Evidence); err != nil {
			return nil, err
		}
	}
	gr, err = m.Store.RecordGoalReport(ctx, runID, body.Status, strings.TrimSpace(body.Summary), strings.TrimSpace(body.Blocker), body.Evidence)
	if err != nil {
		return nil, err
	}
	payload := map[string]any{"goal_id": gr.GoalID, "seq": gr.Seq, "status": body.Status, "evidence": body.Evidence}
	if body.Blocker != "" {
		payload["blocker"] = strings.TrimSpace(body.Blocker)
	}
	_ = m.event(ctx, runID, "goal.report", payload)
	return json.Marshal(map[string]any{
		"recorded": true, "goal_id": gr.GoalID, "run_id": runID, "report_status": body.Status,
		"note": "the report is applied only if this run completes",
	})
}

func (m *Manager) registerGoalTools() {
	if m.Broker == nil {
		return
	}
	register := func(spec tools.Spec) {
		if err := m.Broker.Register(spec); err != nil {
			panic(err)
		}
	}
	if !m.Broker.Has(GoalToolGet) {
		register(tools.Spec{
			Name: GoalToolGet, Description: "Read the current session goal, its limits, usage, remaining budget, and blocker streak.",
			Readonly: true, Idempotent: true, SideEffectClass: "none",
			Parameters: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
			Execute: func(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
				return m.activeManager(ctx).executeGetGoal(ctx, args)
			},
		})
	}
	if !m.Broker.Has(GoalToolUpdate) {
		register(tools.Spec{
			Name: GoalToolUpdate, Description: "Record this goal run's completion or blocked report. Complete needs evidence for every success criterion. Blocked needs the repeated blocker. The runner applies the report only after the run completes; the model cannot pause, resume, or change limits.",
			Required: []string{"status", "summary"}, Readonly: true, Idempotent: false, SideEffectClass: "none",
			Parameters: json.RawMessage(`{"type":"object","properties":{"status":{"type":"string","enum":["complete","blocked"]},"summary":{"type":"string"},"blocker":{"type":"string"},"evidence":{"type":"array","description":"Required with complete. Use one item for every success-criterion line; copy the criterion into criterion and give concrete observed evidence in evidence.","items":{"type":"object","properties":{"criterion":{"type":"string"},"evidence":{"type":"string"}},"required":["criterion","evidence"],"additionalProperties":false}}},"required":["status","summary"],"additionalProperties":false}`),
			Execute: func(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
				return m.activeManager(ctx).executeUpdateGoal(ctx, args)
			},
		})
	}
}
