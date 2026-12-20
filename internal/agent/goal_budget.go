package agent

import (
	"context"

	contextpkg "github.com/BrianOGG/cloud-harness/internal/context"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/provider"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

const goalTokenLimit = "goal_tokens"
const goalTokenNotice = "目标剩余 token 不足，请提高上限后继续"

// The provider reports exact input usage only after a call. Reserve space for
// the transcript, tool definitions and message framing before limiting output.
func capGoalRequest(model provider.Provider, req *provider.Request, remaining int64) error {
	input := contextpkg.Estimate(toContext(req.Messages)) + 256
	for _, msg := range req.Messages {
		input += 1024 * len(msg.Images)
	}
	for _, tool := range req.Tools {
		input += (len(tool.Name)+len(tool.Description)+len(tool.Parameters)+2)/3 + 12
	}
	name := req.Model
	if routed, ok := model.(*provider.ProfileProvider); ok && routed.Model != "" {
		name = routed.Model
	}
	meta := provider.ModelMetadata(model, name)
	maxOutput := meta.MaxOutputTokens
	if maxOutput <= 0 {
		maxOutput = 4096
	}
	available := min(remaining-int64(input), int64(maxOutput))
	if meta.ContextWindow > 0 {
		available = min(available, int64(meta.ContextWindow-input))
	}
	if available < 1 {
		return domain.E(domain.CodeBudget, goalTokenNotice).WithLimitKind(goalTokenLimit)
	}
	if req.MaxOutputTokens == 0 || available < int64(req.MaxOutputTokens) {
		req.MaxOutputTokens = int(available)
	}
	return nil
}

// Child usage is also charged to the parent. Read its live ledger on every
// call, including after an approval or a checkpoint resume.
func (m *Manager) limitGoalRequest(ctx context.Context, runID string, model provider.Provider, req *provider.Request) error {
	if m.Store == nil || runID == "" {
		return nil
	}
	run, err := m.Store.GetRun(ctx, runID)
	if domain.IsCode(err, domain.CodeNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if run.ParentRunID != "" {
		run, err = m.Store.GetRun(ctx, run.ParentRunID)
		if err != nil {
			return err
		}
	}
	link, ok, err := m.Store.GoalRunForRun(ctx, run.ID)
	if err != nil || !ok {
		return err
	}
	goal, err := m.Store.CurrentGoal(ctx, run.SessionID)
	if err != nil {
		return err
	}
	if goal.ID != link.GoalID || link.Accounted {
		return domain.E(domain.CodeConflict, "目标运行已结束")
	}
	return capGoalRequest(model, req, goal.MaxTokens-goal.TokensUsed-run.Budget.UsedTokens())
}

func goalTokensSpent(goal storage.Goal, run storage.Run) bool {
	return goal.MaxTokens > 0 && goal.TokensUsed+run.Budget.UsedTokens() >= goal.MaxTokens
}
