package transport

import (
	"context"

	"github.com/BrianOGG/cloud-harness/internal/agent"
)

// RunGoalQueue drives session goals using the same request preparation path as
// a new HTTP turn, so the session's current model, reasoning effort, and
// approval mode are frozen into every continuation.
func (s *Server) RunGoalQueue(ctx context.Context) {
	s.Manager.RunGoalQueue(ctx, s.startGoalTurn)
}

func (s *Server) startGoalTurn(ctx context.Context, start agent.GoalTurnStart) (*agent.Execution, error) {
	message, opts, err := s.prepareRunRequest(ctx, start.SessionID, runRequest{Message: start.Input, disablePersistedPlan: true})
	if err != nil {
		return nil, err
	}
	opts.ReservedRunID = start.RunID
	opts.GoalPrompt = start.Prompt
	return s.Manager.StartMessage(ctx, start.SessionID, message, opts)
}
