package agent

import (
	"context"
	"strings"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/security"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

const (
	memoryMaxAttempts                   = 3
	defaultMemoryConsolidationThreshold = 32
)

// StartMemoryConsolidation persists a preview job and detaches its execution
// from the request. It never applies suggestions automatically.
func (m *Manager) StartMemoryConsolidation(ctx context.Context, scope, projectID string) (storage.MemoryJob, error) {
	if m.Store == nil {
		return storage.MemoryJob{}, domain.E(domain.CodeConflict, "memory store is unavailable")
	}
	scope, projectID, err := normalizeConsolidationScope(scope, projectID)
	if err != nil {
		return storage.MemoryJob{}, err
	}
	if existing, ok, err := m.openMemoryJob(ctx, scope, projectID); err != nil {
		return storage.MemoryJob{}, err
	} else if ok {
		if existing.Status == storage.MemoryJobPending ||
			(existing.Status == storage.MemoryJobFailed && existing.Attempts < memoryMaxAttempts) {
			m.scheduleMemoryJob(ctx, existing)
		}
		return m.Store.GetMemoryJob(ctx, existing.ID)
	}

	now := m.now()
	job := storage.MemoryJob{
		ID: domain.NewID("memjob_"), Scope: scope, ProjectID: projectID,
		Kind: storage.MemoryJobKindPreview, Status: storage.MemoryJobPending,
		Preview:   storage.MemoryPreview{Operations: []storage.MemoryOperation{}},
		CreatedAt: now, UpdatedAt: now,
	}
	if err := m.Store.SaveMemoryJob(ctx, job); err != nil {
		// A concurrent creator may have won and may already have finished by
		// the time this request retries. Reuse that contemporary job rather
		// than leaking the partial-unique-index error.
		if jobs, listErr := m.Store.ListMemoryJobs(ctx, scope, projectID, 50); listErr == nil {
			for _, existing := range jobs {
				if existing.Kind != storage.MemoryJobKindPreview || existing.CreatedAt.Before(job.CreatedAt) {
					continue
				}
				if existing.Status == storage.MemoryJobPending ||
					(existing.Status == storage.MemoryJobFailed && existing.Attempts < memoryMaxAttempts) {
					m.scheduleMemoryJob(ctx, existing)
				}
				return m.Store.GetMemoryJob(ctx, existing.ID)
			}
		}
		if existing, ok, listErr := m.openMemoryJob(ctx, scope, projectID); listErr == nil && ok {
			if existing.Status == storage.MemoryJobPending ||
				(existing.Status == storage.MemoryJobFailed && existing.Attempts < memoryMaxAttempts) {
				m.scheduleMemoryJob(ctx, existing)
			}
			return m.Store.GetMemoryJob(ctx, existing.ID)
		}
		return storage.MemoryJob{}, err
	}
	if !m.scheduleMemoryJob(ctx, job) {
		current, getErr := m.Store.GetMemoryJob(ctx, job.ID)
		if getErr != nil {
			return storage.MemoryJob{}, getErr
		}
		owner := m.summaryOwner()
		owner.summaryMu.Lock()
		_, scheduled := owner.summaryJobs[job.ID]
		closed := owner.summaryClosed
		owner.summaryMu.Unlock()
		if scheduled || current.Status == storage.MemoryJobRunning {
			return current, nil
		}
		if closed {
			return current, domain.E(domain.CodeConflict, "runtime is shutting down")
		}
		return current, domain.E(domain.CodeConflict, "memory consolidation could not be scheduled")
	}
	return job, nil
}

// PreviewMemoryConsolidation is an explicit alias for API/embedding callers.
func (m *Manager) PreviewMemoryConsolidation(ctx context.Context, scope, projectID string) (storage.MemoryJob, error) {
	return m.StartMemoryConsolidation(ctx, scope, projectID)
}

// StartMemoryConsolidationPreview is kept as a descriptive compatibility alias.
func (m *Manager) StartMemoryConsolidationPreview(ctx context.Context, scope, projectID string) (storage.MemoryJob, error) {
	return m.StartMemoryConsolidation(ctx, scope, projectID)
}

func (m *Manager) openMemoryJob(ctx context.Context, scope, projectID string) (storage.MemoryJob, bool, error) {
	jobs, err := m.Store.ListOpenMemoryJobs(ctx, scope, projectID, 50)
	if err != nil {
		return storage.MemoryJob{}, false, err
	}
	if len(jobs) == 0 {
		return storage.MemoryJob{}, false, nil
	}
	return jobs[0], true, nil
}

func (m *Manager) scheduleMemoryJob(ctx context.Context, job storage.MemoryJob) bool {
	return m.scheduleBackgroundSummary(ctx, job.ID, func(jobCtx context.Context) error {
		defer m.notifySummaryJob()
		current, err := m.Store.GetMemoryJob(jobCtx, job.ID)
		if err != nil {
			return err
		}
		if current.Status == storage.MemoryJobDone || current.Status == storage.MemoryJobApplied || current.Status == storage.MemoryJobRunning {
			return nil
		}
		return m.runMemoryJob(jobCtx, current)
	})
}

func (m *Manager) runMemoryJob(ctx context.Context, job storage.MemoryJob) error {
	if job.Attempts >= memoryMaxAttempts {
		job.Status = storage.MemoryJobFailed
		job.LastError = "memory consolidation reached the maximum of 3 attempts"
		job.UpdatedAt = m.now()
		persistCtx, cancel := summaryPersistContext(ctx)
		defer cancel()
		return m.Store.UpdateMemoryJob(persistCtx, job)
	}
	job.Attempts++
	job.Status = storage.MemoryJobRunning
	job.LastError = ""
	job.Result = nil
	job.Preview = storage.MemoryPreview{Operations: []storage.MemoryOperation{}}
	job.UpdatedAt = m.now()
	persistCtx, cancel := summaryPersistContext(ctx)
	err := m.Store.UpdateMemoryJob(persistCtx, job)
	cancel()
	if err != nil {
		return err
	}

	preview, err := m.BuildMemoryConsolidationPreview(ctx, job.Scope, job.ProjectID)
	if err != nil {
		return m.failMemoryJob(ctx, job, err)
	}
	job.Status = storage.MemoryJobDone
	job.Preview = preview
	job.LastError = ""
	job.UpdatedAt = m.now()
	persistCtx, cancel = summaryPersistContext(ctx)
	defer cancel()
	return m.Store.UpdateMemoryJob(persistCtx, job)
}

func (m *Manager) failMemoryJob(ctx context.Context, job storage.MemoryJob, cause error) error {
	persistCtx, cancel := summaryPersistContext(ctx)
	defer cancel()
	job.Status = storage.MemoryJobFailed
	job.LastError = security.Redact(cause.Error())
	job.Result = nil
	job.UpdatedAt = m.now()
	if err := m.Store.UpdateMemoryJob(persistCtx, job); err != nil {
		return err
	}
	return cause
}

// RetryMemoryJob retries a failed preview while attempts < 3. The attempt count
// is retained as an honest audit of provider/storage attempts.
func (m *Manager) RetryMemoryJob(ctx context.Context, id string) (storage.MemoryJob, error) {
	if m.Store == nil {
		return storage.MemoryJob{}, domain.E(domain.CodeConflict, "memory store is unavailable")
	}
	job, err := m.Store.GetMemoryJob(ctx, id)
	if err != nil {
		return storage.MemoryJob{}, err
	}
	if job.Kind != storage.MemoryJobKindPreview {
		return storage.MemoryJob{}, domain.E(domain.CodeNotFound, "memory consolidation not found").WithRef(id)
	}
	if job.Status != storage.MemoryJobFailed {
		return storage.MemoryJob{}, domain.E(domain.CodeConflict, "only failed memory jobs can be retried")
	}
	if job.Attempts >= memoryMaxAttempts {
		return storage.MemoryJob{}, domain.E(domain.CodeConflict, "memory job already reached the maximum of 3 attempts")
	}
	job.Status = storage.MemoryJobPending
	job.LastError = ""
	job.Result = nil
	job.UpdatedAt = m.now()
	if err := m.Store.UpdateMemoryJob(ctx, job); err != nil {
		return storage.MemoryJob{}, err
	}
	if !m.scheduleMemoryJob(ctx, job) {
		current, getErr := m.Store.GetMemoryJob(ctx, job.ID)
		if getErr != nil {
			return storage.MemoryJob{}, getErr
		}
		owner := m.summaryOwner()
		owner.summaryMu.Lock()
		_, scheduled := owner.summaryJobs[job.ID]
		closed := owner.summaryClosed
		owner.summaryMu.Unlock()
		if scheduled || current.Status == storage.MemoryJobRunning {
			return current, nil
		}
		if closed {
			return current, domain.E(domain.CodeConflict, "runtime is shutting down")
		}
		return current, domain.E(domain.CodeConflict, "memory job could not be scheduled")
	}
	return job, nil
}

// RecoverMemoryJobs requeues durable pending/running previews after a restart.
// Work already tracked in this process is left alone. Interrupted attempts count
// toward the same three-attempt limit and failed jobs remain explicitly retryable.
func (m *Manager) RecoverMemoryJobs(ctx context.Context) error {
	if m.Store == nil {
		return nil
	}
	jobs, err := m.Store.ListOpenMemoryJobs(ctx, "", "", 200)
	if err != nil {
		return err
	}
	owner := m.summaryOwner()
	for _, job := range jobs {
		if job.Kind != storage.MemoryJobKindPreview || (job.Status != storage.MemoryJobPending && job.Status != storage.MemoryJobRunning) {
			continue
		}
		owner.summaryMu.Lock()
		_, scheduled := owner.summaryJobs[job.ID]
		closed := owner.summaryClosed
		owner.summaryMu.Unlock()
		if scheduled {
			continue
		}
		if closed {
			continue
		}
		if job.Attempts >= memoryMaxAttempts {
			job.Status = storage.MemoryJobFailed
			job.LastError = "memory consolidation was interrupted after 3 attempts"
			job.UpdatedAt = m.now()
			if err := m.Store.UpdateMemoryJob(ctx, job); err != nil {
				return err
			}
			continue
		}
		if job.Status == storage.MemoryJobRunning {
			job.Status = storage.MemoryJobPending
			job.LastError = "previous memory consolidation attempt was interrupted"
			job.UpdatedAt = m.now()
			if err := m.Store.UpdateMemoryJob(ctx, job); err != nil {
				return err
			}
		}
		if !m.scheduleMemoryJob(ctx, job) {
			return domain.E(domain.CodeConflict, "runtime is shutting down")
		}
	}
	return nil
}

// ApplyMemoryConsolidation applies only the requested preview operations. The
// store performs the atomic before-image checks and per-operation idempotency.
func (m *Manager) ApplyMemoryConsolidation(ctx context.Context, jobID string, operationIDs []string) (storage.MemoryJob, error) {
	if m.Store == nil {
		return storage.MemoryJob{}, domain.E(domain.CodeConflict, "memory store is unavailable")
	}
	jobID = strings.TrimSpace(jobID)
	if jobID == "" {
		return storage.MemoryJob{}, domain.E(domain.CodeInvalidArgument, "consolidation id is required")
	}
	job, err := m.Store.ApplyMemoryOperations(ctx, jobID, operationIDs, m.now())
	if err != nil {
		return storage.MemoryJob{}, err
	}
	return job, nil
}

// maybeScheduleMemoryConsolidation creates preview-only jobs after the active
// memory count crosses the configured threshold. It never applies operations.
func (m *Manager) maybeScheduleMemoryConsolidation(ctx context.Context, run storage.Run) {
	if BotTopic(run.SessionID) || BotJob(run.SessionID) {
		return
	}
	if m.Store == nil || run.ParentRunID != "" || m.Depth > 0 || m.DisableMemoryConsolidation {
		return
	}
	threshold := m.MemoryConsolidationThreshold
	if threshold <= 0 {
		threshold = defaultMemoryConsolidationThreshold
	}
	scope := storage.MemoryScopeProject
	projectID := run.ProjectID
	if projectID == "" {
		scope = storage.MemoryScopeGlobal
	}
	rows, err := m.Store.ListAllMemoriesForConsolidation(ctx)
	if err != nil {
		return
	}
	count := 0
	var newest time.Time
	for _, row := range rows {
		if scope == storage.MemoryScopeProject {
			if row.Scope != storage.MemoryScopeProject || row.ProjectID != projectID {
				continue
			}
		} else if row.Scope != storage.MemoryScopeGlobal {
			continue
		}
		count++
		if updated, err := time.Parse(time.RFC3339Nano, row.UpdatedAt); err == nil && updated.After(newest) {
			newest = updated
		}
	}
	if count <= threshold {
		return
	}
	jobs, err := m.Store.ListMemoryJobs(ctx, scope, projectID, 50)
	if err != nil {
		return
	}
	for _, job := range jobs {
		if job.CreatedAt.After(newest) || job.CreatedAt.Equal(newest) {
			return
		}
	}
	_, _ = m.StartMemoryConsolidation(ctx, scope, projectID)
}

// WaitMemoryJob waits for a persisted preview to leave pending/running.
func (m *Manager) WaitMemoryJob(ctx context.Context, id string) (storage.MemoryJob, error) {
	ticker := time.NewTicker(summaryJobPollFallback)
	defer ticker.Stop()
	for {
		notify := m.summaryJobWaitChannel()
		job, err := m.Store.GetMemoryJob(ctx, id)
		if err != nil {
			return storage.MemoryJob{}, err
		}
		if job.Status != storage.MemoryJobPending && job.Status != storage.MemoryJobRunning {
			return job, nil
		}
		select {
		case <-ctx.Done():
			return job, ctx.Err()
		case <-ticker.C:
		case <-notify:
		}
	}
}
