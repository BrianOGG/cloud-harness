package storage

import (
	"context"
	"time"
)

type leaseContextKey uint8

const (
	initialLeaseKey leaseContextKey = iota
	executionLeaseKey
)

// WithInitialRunLease asks the store to commit this lease in the same
// transaction as the new RUNNING row. It applies only to the given run ID.
func WithInitialRunLease(ctx context.Context, lease Lease) context.Context {
	return context.WithValue(ctx, initialLeaseKey, lease)
}

func InitialRunLease(ctx context.Context, runID string) (Lease, bool) {
	lease, ok := ctx.Value(initialLeaseKey).(Lease)
	return lease, ok && lease.RunID == runID
}

type executionLease struct {
	lease Lease
	now   func() time.Time
}

// WithExecutionLease fences state writes made by an execution. Request-side
// transitions (for example an explicit user cancellation) have no claim.
func WithExecutionLease(ctx context.Context, lease Lease, now func() time.Time) context.Context {
	return context.WithValue(ctx, executionLeaseKey, executionLease{lease, now})
}

func ExecutionLease(ctx context.Context, runID string) (Lease, time.Time, bool) {
	claim, ok := ctx.Value(executionLeaseKey).(executionLease)
	if !ok || claim.now == nil || claim.lease.RunID != runID {
		return Lease{}, time.Time{}, false
	}
	return claim.lease, claim.now(), true
}

// WithoutExecutionLease detaches deliberately post-run background work from
// the foreground state-writer's claim, preserving routing and job metadata.
func WithoutExecutionLease(ctx context.Context) context.Context {
	return context.WithValue(ctx, executionLeaseKey, executionLease{})
}
