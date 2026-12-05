package agent

import (
	"context"
	"strings"
	"time"

	contextpkg "github.com/BrianOGG/cloud-harness/internal/context"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/security"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

const defaultAutoCompactTurns = 12

// StartCompaction validates a session and creates or reuses its persistent
// multi-turn compaction job. Model work is detached from the request.
func (m *Manager) StartCompaction(ctx context.Context, sessionID string) (storage.SummaryJob, error) {
	if m.Store == nil {
		return storage.SummaryJob{}, domain.E(domain.CodeConflict, "session store is unavailable")
	}
	if _, err := m.Store.GetSession(ctx, sessionID); err != nil {
		return storage.SummaryJob{}, err
	}
	runs, err := m.Store.ListRuns(ctx, sessionID)
	if err != nil {
		return storage.SummaryJob{}, err
	}
	var latest storage.Run
	for _, run := range runs {
		if run.Status == domain.RunRunning || run.Status == domain.RunWaiting {
			return storage.SummaryJob{}, domain.E(domain.CodeConflict, "session has an active run")
		}
		if latest.ID == "" || run.CreatedAt.After(latest.CreatedAt) {
			latest = run
		}
	}
	if latest.ID == "" || len(m.sessionTurns(ctx, sessionID, "")) == 0 {
		return storage.SummaryJob{}, domain.E(domain.CodeInvalidArgument, "session has no run history to compact")
	}

	if existing, ok, err := m.openCompactionJob(ctx, sessionID); err != nil {
		return storage.SummaryJob{}, err
	} else if ok {
		if existing.Status == storage.SummaryJobPending ||
			(existing.Status == storage.SummaryJobFailed && existing.Attempts < summaryMaxAttempts) {
			m.scheduleCompactionJob(ctx, existing)
		}
		current, err := m.Store.GetSummaryJob(ctx, existing.ID)
		if err != nil {
			return storage.SummaryJob{}, err
		}
		return current, nil
	}

	now := m.now()
	job := storage.SummaryJob{
		ID: domain.NewID("cmpjob_"), SessionID: sessionID, TurnID: latest.TurnID, RunID: latest.ID,
		Kind: storage.SummaryJobKindCompact, Status: storage.SummaryJobPending,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := m.Store.SaveSummaryJob(ctx, job); err != nil {
		// The partial unique index serializes concurrent creators. If another
		// request won, reuse its durable job rather than exposing a raw SQL error.
		if existing, ok, listErr := m.openCompactionJob(ctx, sessionID); listErr == nil && ok {
			if existing.Status == storage.SummaryJobPending ||
				(existing.Status == storage.SummaryJobFailed && existing.Attempts < summaryMaxAttempts) {
				m.scheduleCompactionJob(ctx, existing)
			}
			return m.Store.GetSummaryJob(ctx, existing.ID)
		}
		return storage.SummaryJob{}, err
	}
	m.scheduleCompactionJob(ctx, job)
	return job, nil
}

// RetryCompaction resets a failed compaction to pending and schedules it again.
// Attempts is retained so the API remains an honest audit of provider calls.
func (m *Manager) RetryCompaction(ctx context.Context, id string) (storage.SummaryJob, error) {
	if m.Store == nil {
		return storage.SummaryJob{}, domain.E(domain.CodeConflict, "session store is unavailable")
	}
	job, err := m.Store.GetSummaryJob(ctx, id)
	if err != nil {
		return storage.SummaryJob{}, err
	}
	if job.Kind != storage.SummaryJobKindCompact {
		return storage.SummaryJob{}, domain.E(domain.CodeNotFound, "compaction not found").WithRef(id)
	}
	if job.Status != storage.SummaryJobFailed {
		return storage.SummaryJob{}, domain.E(domain.CodeConflict, "only failed compactions can be retried")
	}
	job.Status = storage.SummaryJobPending
	job.LastError = ""
	job.Result = ""
	job.UpdatedAt = m.now()
	if err := m.Store.UpdateSummaryJob(ctx, job); err != nil {
		return storage.SummaryJob{}, err
	}
	if !m.scheduleCompactionJob(ctx, job) {
		current, getErr := m.Store.GetSummaryJob(ctx, job.ID)
		if getErr != nil {
			return storage.SummaryJob{}, getErr
		}
		owner := m.summaryOwner()
		owner.summaryMu.Lock()
		_, scheduled := owner.summaryJobs[job.ID]
		closed := owner.summaryClosed
		owner.summaryMu.Unlock()
		if scheduled || current.Status == storage.SummaryJobRunning {
			return current, nil
		}
		if closed {
			return current, domain.E(domain.CodeConflict, "runtime is shutting down")
		}
		return current, domain.E(domain.CodeConflict, "compaction could not be scheduled")
	}
	return job, nil
}

func (m *Manager) openCompactionJob(ctx context.Context, sessionID string) (storage.SummaryJob, bool, error) {
	jobs, err := m.Store.ListOpenSummaryJobs(ctx, sessionID)
	if err != nil {
		return storage.SummaryJob{}, false, err
	}
	for _, job := range jobs {
		if job.Kind == storage.SummaryJobKindCompact {
			return job, true, nil
		}
	}
	return storage.SummaryJob{}, false, nil
}

func (m *Manager) scheduleCompactionJob(ctx context.Context, job storage.SummaryJob) bool {
	return m.scheduleBackgroundSummary(ctx, job.ID, func(jobCtx context.Context) error {
		defer m.notifySummaryJob()
		current, err := m.Store.GetSummaryJob(jobCtx, job.ID)
		if err != nil {
			return err
		}
		if current.Status == storage.SummaryJobDone || current.Status == storage.SummaryJobRunning {
			return nil
		}
		return m.runCompactionJob(jobCtx, current)
	})
}

func (m *Manager) runCompactionJob(ctx context.Context, job storage.SummaryJob) error {
	job.Attempts++
	job.Status = storage.SummaryJobRunning
	job.LastError = ""
	job.Result = ""
	job.UpdatedAt = m.now()
	persistCtx, cancel := summaryPersistContext(ctx)
	err := m.Store.UpdateSummaryJob(persistCtx, job)
	cancel()
	if err != nil {
		return err
	}
	summary, err := m.CompactSession(ctx, job.SessionID)
	if err != nil {
		return m.failSummaryJob(ctx, job, err)
	}
	job.Status = storage.SummaryJobDone
	job.LastError = ""
	job.Result = security.Redact(summary)
	job.UpdatedAt = m.now()
	persistCtx, cancel = summaryPersistContext(ctx)
	defer cancel()
	return m.Store.UpdateSummaryJob(persistCtx, job)
}

// scheduleAutoCompaction performs only durable bookkeeping before returning; the
// summary model runs in the background. It never changes the completed answer.
func (m *Manager) scheduleAutoCompaction(ctx context.Context, run storage.Run) {
	if m.Store == nil || run.ParentRunID != "" || m.Depth > 0 {
		return
	}
	// A previous process may have left a manual or automatic compaction open.
	// Resume it only after this run has reached a terminal state, never while
	// the run that triggered recovery is still active.
	if existing, ok, err := m.openCompactionJob(ctx, run.SessionID); err == nil && ok {
		if existing.Status == storage.SummaryJobPending ||
			(existing.Status == storage.SummaryJobFailed && existing.Attempts < summaryMaxAttempts) {
			m.scheduleCompactionJob(ctx, existing)
		}
		return
	}
	primary := providerFromContext(ctx, m.Provider)
	if m.DisableAutoCompact || (m.Summarizer == nil && (primary == nil || primary.Name() == "mock")) {
		return
	}
	threshold := m.AutoCompactTurns
	if threshold <= 0 {
		threshold = defaultAutoCompactTurns
	}
	memRaw, _, err := m.Store.LatestMemory(ctx, run.SessionID)
	if err != nil {
		return
	}
	mem, err := contextpkg.ParseMemory(memRaw)
	if err != nil {
		return
	}
	turns := m.sessionTurns(ctx, run.SessionID, "")
	uncompressed := len(turns)
	if mem.CompactedThrough != "" {
		uncompressed = len(turns)
		for i, turn := range turns {
			if turn.TurnID == mem.CompactedThrough {
				uncompressed = len(turns) - i - 1
				break
			}
		}
	}
	trigger := uncompressed >= threshold
	if !trigger && m.AutoCompactTokens > 0 {
		history, _, _ := m.historyAfterCompaction(ctx, run.SessionID, "", mem.CompactedThrough)
		trigger = contextpkg.Estimate(history) >= m.AutoCompactTokens
	}
	if !trigger {
		return
	}
	_, _ = m.StartCompaction(ctx, run.SessionID)
}

// WaitCompaction waits for a persisted compaction to leave the running state.
// It is used by CLI callers that want to print the final summary.
func (m *Manager) WaitCompaction(ctx context.Context, id string) (storage.SummaryJob, error) {
	ticker := time.NewTicker(summaryJobPollFallback)
	defer ticker.Stop()
	for {
		notify := m.summaryJobWaitChannel()
		job, err := m.Store.GetSummaryJob(ctx, id)
		if err != nil {
			return storage.SummaryJob{}, err
		}
		if job.Status != storage.SummaryJobRunning && job.Status != storage.SummaryJobPending {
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

// CompactSessionWithJob is the synchronous CLI/embedding convenience wrapper:
// compaction still executes as a durable kind=compact job, then waits for it.
func (m *Manager) CompactSessionWithJob(ctx context.Context, sessionID string) (string, error) {
	job, err := m.StartCompaction(ctx, sessionID)
	if err != nil {
		return "", err
	}
	if job.Status == storage.SummaryJobFailed {
		return "", domain.E(domain.CodeConflict, strings.TrimSpace(job.LastError))
	}
	job, err = m.WaitCompaction(ctx, job.ID)
	if err != nil {
		return "", err
	}
	if job.Status != storage.SummaryJobDone {
		return "", domain.E(domain.CodeConflict, "compaction "+job.Status+": "+strings.TrimSpace(job.LastError))
	}
	return job.Result, nil
}
