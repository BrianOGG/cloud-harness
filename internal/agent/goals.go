package agent

import (
	"context"

	"github.com/BrianOGG/cloud-harness/internal/storage"
)

// PauseGoalsOnStart is the restart safety stop for unattended goal execution.
// The runner resumes goals only after an explicit operator action.
func (m *Manager) PauseGoalsOnStart(ctx context.Context) (int, error) {
	if m == nil || m.Store == nil {
		return 0, nil
	}
	return m.Store.PauseActiveGoals(ctx, storage.GoalPauseReasonServerRestart, m.now())
}
