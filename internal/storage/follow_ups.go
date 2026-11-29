package storage

import (
	"context"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

// FollowUp is an operator's input pinned to one root run. IDs are supplied
// by clients so an uncertain submission can safely be repeated.
type FollowUp struct {
	ID              string `json:"id"`
	SessionID       string `json:"session_id"`
	RunID           string `json:"run_id"`
	Mode            string `json:"mode"`
	Content         string `json:"content"`
	Status          string `json:"status"`
	Revision        int64  `json:"revision"`
	DispatchedRunID string `json:"dispatched_run_id,omitempty"`
	Detail          string `json:"detail,omitempty"`
}

type FollowUpClaim struct {
	FollowUp
	Token, ReservedRunID string
	SessionApprovalMode  string // Rechecked atomically when dispatching.
}

type FollowUpStore interface {
	SubmitFollowUp(ctx context.Context, f FollowUp, workspace string, worktree bool) (FollowUp, error)
	ListFollowUps(ctx context.Context, sessionID string) ([]FollowUp, error)
	ChangeFollowUp(ctx context.Context, f FollowUp, cancel bool) (FollowUp, error)
	NextSteering(ctx context.Context, run Run) (*FollowUp, error)
	// Commit the hook decision only if the same revision is still pending under
	// the active lease. Rejected items get a detail and no model checkpoint.
	ConsumeSteering(ctx context.Context, run Run, owner string, lease int64, now time.Time, checked FollowUp, rejection *domain.Error, checkpoint func() ([]byte, error)) (bool, error)
	ClaimNextTurn(ctx context.Context, workspace string, worktree bool, now, until time.Time) (*FollowUpClaim, error)
	CreateQueuedRun(ctx context.Context, claim FollowUpClaim, turn Turn, run Run) error
	ReleaseNextTurn(ctx context.Context, claim FollowUpClaim, status, detail string) error
}
