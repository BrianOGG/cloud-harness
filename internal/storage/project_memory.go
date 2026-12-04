package storage

import (
	"context"
	"encoding/json"
	"time"
)

const (
	MemoryScopeGlobal  = "global"
	MemoryScopeProject = "project"
	MemoryScopeAll     = "all"

	MemoryKindPreference = "preference"
	MemoryKindConstraint = "constraint"
	MemoryKindFact       = "fact"
	MemoryKindDecision   = "decision"
	MemoryKindLesson     = "lesson"

	MemoryOriginManual = "manual"
	MemoryOriginAuto   = "auto"

	MemoryStatusActive   = "active"
	MemoryStatusArchived = "archived"

	MemoryJobKindPreview = "preview"
	MemoryJobKindApply   = "apply"

	MemoryJobPending = "pending"
	MemoryJobRunning = "running"
	MemoryJobDone    = "done"
	MemoryJobFailed  = "failed"
	MemoryJobApplied = "applied"

	MemoryOperationMerge    = "merge"
	MemoryOperationCompress = "compress"
	MemoryOperationArchive  = "archive"
	MemoryOperationPromote  = "promote"
	MemoryOperationUpdate   = "update"
	MemoryOperationRestore  = "restore"
)

// ProjectMemory holds a durable global (cross-project) or project-scoped memory.
// Source IDs stay immutable even if the underlying conversation is later pruned.
type ProjectMemory struct {
	ID              string `json:"id"`
	Scope           string `json:"scope"`
	ProjectID       string `json:"project_id,omitempty"`
	Kind            string `json:"kind"`
	Content         string `json:"content"`
	Origin          string `json:"origin"`
	Pinned          bool   `json:"pinned"`
	HitCount        int    `json:"hit_count"`
	LastHitAt       string `json:"last_hit_at"`
	Status          string `json:"status"`
	ArchiveReason   string `json:"archive_reason"`
	SourceSessionID string `json:"source_session_id"`
	SourceRunID     string `json:"source_run_id"`
	SourceAvailable bool   `json:"source_available"`
	UpdatedAt       string `json:"updated_at"`
}

// MemoryListOptions controls whether soft-archived rows are included.
type MemoryListOptions struct {
	IncludeArchived bool
}

// MemoryRecall is one active memory selected for a run. Score is relative and is
// intended for explainability/ranking, not a probability.
type MemoryRecall struct {
	ProjectMemory
	Score  float64 `json:"score"`
	Reason string  `json:"reason"`
}

// SaveMemoryInput creates a global or project-scoped durable memory.
type SaveMemoryInput struct {
	Scope           string
	ProjectID       string
	Kind            string
	Content         string
	Origin          string
	Pinned          bool
	SourceSessionID string
	SourceRunID     string
}

// UpdateMemoryPatch edits an existing memory's content, kind, scope, or pin state.
type UpdateMemoryPatch struct {
	Kind    string
	Content string
	Scope   string // optional: "global" or "project" to promote/demote scope
	Pinned  *bool  // optional: nil leaves pin state unchanged
}

// MemoryOperation is an auditable consolidation suggestion. Before is the
// redacted content observed when the preview was generated. SourceMemoryIDs and
// SourceBefores make merge/promote/archive operations optimistic across every
// affected row, not only the primary memory.
type MemoryOperation struct {
	ID              string            `json:"id"`
	Type            string            `json:"type"`
	MemoryID        string            `json:"memory_id"`
	Before          string            `json:"before"`
	After           string            `json:"after"`
	Reason          string            `json:"reason"`
	SourceMemoryIDs []string          `json:"source_memory_ids,omitempty"`
	SourceBefores   map[string]string `json:"source_befores,omitempty"`
	Kind            string            `json:"kind,omitempty"`
	Scope           string            `json:"scope,omitempty"`
	ProjectID       string            `json:"project_id,omitempty"`
	Pinned          *bool             `json:"pinned,omitempty"`
}

// MemoryPreview is persisted in memory_jobs.preview_json.
type MemoryPreview struct {
	Operations []MemoryOperation `json:"operations"`
}

// MemoryAppliedOperation is the durable audit record for one applied operation.
type MemoryAppliedOperation struct {
	MemoryOperation
	AppliedAt       string               `json:"applied_at"`
	ArchivedSources []MemorySourceRecord `json:"archived_sources,omitempty"`
}

// MemorySourceRecord preserves the provenance of rows merged/promoted into a
// surviving memory. The original source_session_id/source_run_id on the target
// remain unchanged.
type MemorySourceRecord struct {
	ID              string `json:"id"`
	Scope           string `json:"scope"`
	ProjectID       string `json:"project_id,omitempty"`
	SourceSessionID string `json:"source_session_id"`
	SourceRunID     string `json:"source_run_id"`
	Before          string `json:"before"`
}

// MemoryApplyResult is persisted in memory_jobs.result_json and returned by the
// apply API. AppliedOperationIDs makes repeat applies idempotent per operation.
type MemoryApplyResult struct {
	ConsolidationID     string                   `json:"consolidation_id"`
	AppliedOperationIDs []string                 `json:"applied_operation_ids"`
	Operations          []MemoryAppliedOperation `json:"operations"`
	AppliedAt           string                   `json:"applied_at"`
}

// MemoryJob is a recoverable consolidation preview/apply job.
type MemoryJob struct {
	ID        string          `json:"id"`
	Scope     string          `json:"scope"`
	ProjectID string          `json:"project_id"`
	Kind      string          `json:"kind"`
	Status    string          `json:"status"`
	Attempts  int             `json:"attempts"`
	Preview   MemoryPreview   `json:"preview"`
	Result    json.RawMessage `json:"result"`
	LastError string          `json:"last_error"`
	CreatedAt time.Time       `json:"created_at"`
	UpdatedAt time.Time       `json:"updated_at"`
}

// HistorySearchFilter narrows scoped history search without changing the legacy
// SearchHistoryByScope signature. From/To are inclusive UTC instants; zero
// values leave that side open. Kind matches metadata_json $.kind.
type HistorySearchFilter struct {
	Kind string
	From time.Time
	To   time.Time
}

// HistoryFilter is a concise alias for embedders.
type HistoryFilter = HistorySearchFilter

type ProjectMemoryStore interface {
	ListProjectMemories(ctx context.Context, projectID string, limit int) ([]ProjectMemory, error)
	CreateProjectMemory(ctx context.Context, projectID string, source Run, kind, content string) (ProjectMemory, error)
	UpdateProjectMemory(ctx context.Context, projectID, id, kind, content string) error
	DeleteProjectMemory(ctx context.Context, projectID, id string) error

	// ListScopedMemories returns active rows by default.
	ListScopedMemories(ctx context.Context, scope, projectID string, limit int) ([]ProjectMemory, error)
	ListScopedMemoriesWithOptions(ctx context.Context, scope, projectID string, limit int, opts MemoryListOptions) ([]ProjectMemory, error)
	ListScopedMemoriesIncludingArchived(ctx context.Context, scope, projectID string, limit int) ([]ProjectMemory, error)
	RecallProjectMemories(ctx context.Context, scope, projectID, query string, limit int) ([]MemoryRecall, error)
	ListAllMemoriesForConsolidation(ctx context.Context) ([]ProjectMemory, error)
	ArchiveMemory(ctx context.Context, projectID, id, reason string) (ProjectMemory, error)
	RestoreMemory(ctx context.Context, projectID, id string) (ProjectMemory, error)
	SaveScopedMemory(ctx context.Context, input SaveMemoryInput) (ProjectMemory, error)
	UpdateScopedMemory(ctx context.Context, projectID, id string, patch UpdateMemoryPatch) (ProjectMemory, error)
	DeleteScopedMemory(ctx context.Context, projectID, id string) error
	RecordMemoryHits(ctx context.Context, ids []string) error

	SaveMemoryJob(ctx context.Context, job MemoryJob) error
	GetMemoryJob(ctx context.Context, id string) (MemoryJob, error)
	ListMemoryJobs(ctx context.Context, scope, projectID string, limit int) ([]MemoryJob, error)
	ListOpenMemoryJobs(ctx context.Context, scope, projectID string, limit int) ([]MemoryJob, error)
	UpdateMemoryJob(ctx context.Context, job MemoryJob) error
	DeleteMemoryJob(ctx context.Context, id string) error
	// ApplyMemoryOperations atomically validates every before image and records
	// the result. Repeating already-applied operation IDs returns that result.
	ApplyMemoryOperations(ctx context.Context, jobID string, operationIDs []string, now time.Time) (MemoryJob, error)
}
