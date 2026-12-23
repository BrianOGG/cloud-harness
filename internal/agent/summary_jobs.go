package agent

import (
	"context"
	"hash/maphash"
	"strings"
	"sync"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/security"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

const (
	summaryJobTimeout  = 2 * time.Minute
	summaryMaxAttempts = 3
	summaryPersistWait = 5 * time.Second
)

// summaryOwner keeps background work on the root manager even when a run is
// executing in a workspace-scoped fork.
func (m *Manager) summaryOwner() *Manager {
	for owner := m; owner != nil; owner = owner.cancelOwner {
		if owner.cancelOwner == nil {
			return owner
		}
	}
	return m
}

// scheduleSummaryJob admits one persistent job into the manager's background
// lifecycle. The caller's values (not its cancellation) are retained so role
// routing and the selected run provider remain available to the worker.
func (m *Manager) scheduleSummaryJob(ctx context.Context, job storage.SummaryJob, answer string) bool {
	return m.scheduleBackgroundSummary(ctx, job.ID, func(jobCtx context.Context) error {
		run, err := m.Store.GetRun(jobCtx, job.RunID)
		if err != nil {
			return m.failSummaryJob(jobCtx, job, err)
		}
		if answer == "" {
			answer = run.FinalAnswer
		}
		return m.runModelSummary(jobCtx, run, job, answer)
	})
}

func (m *Manager) scheduleBackgroundSummary(ctx context.Context, jobID string, execute func(context.Context) error) bool {
	if strings.TrimSpace(jobID) == "" {
		return false
	}
	owner := m.summaryOwner()
	owner.summaryMu.Lock()
	if owner.summaryClosed {
		owner.summaryMu.Unlock()
		return false
	}
	if owner.summaryJobs == nil {
		owner.summaryJobs = map[string]context.CancelFunc{}
	}
	if _, exists := owner.summaryJobs[jobID]; exists {
		owner.summaryMu.Unlock()
		return false
	}
	jobCtx, cancel := context.WithTimeout(storage.WithoutExecutionLease(context.WithoutCancel(ctx)), summaryJobTimeout)
	owner.summaryJobs[jobID] = cancel
	owner.summaryWG.Add(1)
	owner.summaryMu.Unlock()

	go func() {
		defer owner.summaryWG.Done()
		defer func() {
			cancel()
			owner.summaryMu.Lock()
			delete(owner.summaryJobs, jobID)
			owner.summaryMu.Unlock()
		}()
		_ = execute(jobCtx)
	}()
	return true
}

var sessionLockSeed = maphash.MakeSeed()

// sessionMemoryLock serializes read-modify-write memory updates within one
// session. Model-backed turn summaries and multi-turn compaction can otherwise
// overwrite each other when both finish in the background.
func (m *Manager) sessionMemoryLock(sessionID string) *sync.Mutex {
	owner := m.summaryOwner()
	// A bounded table trades occasional cross-session serialization for
	// constant memory without deleting locks that still have waiters.
	index := maphash.String(sessionLockSeed, sessionID) % uint64(len(owner.sessionMemLocks))
	return &owner.sessionMemLocks[index]
}

func summaryPersistContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), summaryPersistWait)
}

func (m *Manager) failSummaryJob(ctx context.Context, job storage.SummaryJob, cause error) error {
	persistCtx, cancel := summaryPersistContext(ctx)
	defer cancel()
	job.Status = storage.SummaryJobFailed
	job.LastError = security.Redact(cause.Error())
	job.Result = ""
	job.UpdatedAt = m.now()
	if err := m.Store.UpdateSummaryJob(persistCtx, job); err != nil {
		return err
	}
	return cause
}

// runOrScheduleSummaryJob preserves the lightweight embedded-manager fallback:
// without an assembled Summarizer the deterministic local summary is completed
// inline, while model-backed work is always detached from the final answer.
func (m *Manager) runOrScheduleSummaryJob(ctx context.Context, run storage.Run, job storage.SummaryJob, answer string) error {
	if m.Summarizer == nil {
		return m.runModelSummary(ctx, run, job, answer)
	}
	m.scheduleSummaryJob(ctx, job, answer)
	return nil
}

func summaryJobRetryable(job storage.SummaryJob) bool {
	if job.Kind == "" {
		job.Kind = storage.SummaryJobKindTurn
	}
	return job.Kind == storage.SummaryJobKindTurn && job.Status != storage.SummaryJobDone &&
		job.Attempts < summaryMaxAttempts
}
