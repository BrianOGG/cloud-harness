package agent

import (
	"context"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func (m *Manager) withInitialRunLease(ctx context.Context, runID string) context.Context {
	now := m.now()
	return storage.WithInitialRunLease(ctx, storage.Lease{RunID: runID, OwnerID: m.owner(),
		LeaseVersion: 1, ExpiresAt: now.Add(m.leaseFor()), HeartbeatAt: now})
}

func (m *Manager) releaseInitialRunLease(ctx context.Context, runID string) {
	if lease, ok := storage.InitialRunLease(ctx, runID); ok {
		_ = m.Store.ReleaseLease(context.WithoutCancel(ctx), runID, lease.OwnerID, lease.LeaseVersion)
	}
}

func (m *Manager) acquireExecutionLease(ctx context.Context, runID string) (storage.Lease, error) {
	now := m.now()
	if initial, ok := storage.InitialRunLease(ctx, runID); ok {
		if !initial.ExpiresAt.After(now) {
			return storage.Lease{}, domain.E(domain.CodeLease, "startup lease has expired").WithRef(runID)
		}
		if err := m.Store.RequireLease(ctx, runID, initial.OwnerID, initial.LeaseVersion, now); err == nil {
			return initial, nil
		} else if !domain.IsCode(err, domain.CodeLease) {
			return storage.Lease{}, err
		}
		// Some embedded stores do not atomically allocate the initial lease.
		// AcquireLease still rejects any live claimant, even the same owner.
	}
	return m.Store.AcquireLease(ctx, runID, m.owner(), now, now.Add(m.leaseFor()))
}
