package storage

import "context"

const (
	MemoryScopeGlobal  = "global"
	MemoryScopeProject = "project"

	MemoryKindPreference = "preference"
	MemoryKindConstraint = "constraint"
	MemoryKindFact       = "fact"
	MemoryKindDecision   = "decision"
	MemoryKindLesson     = "lesson"

	MemoryOriginManual = "manual"
	MemoryOriginAuto   = "auto"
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
	SourceSessionID string `json:"source_session_id"`
	SourceRunID     string `json:"source_run_id"`
	SourceAvailable bool   `json:"source_available"`
	UpdatedAt       string `json:"updated_at"`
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

type ProjectMemoryStore interface {
	ListProjectMemories(ctx context.Context, projectID string, limit int) ([]ProjectMemory, error)
	CreateProjectMemory(ctx context.Context, projectID string, source Run, kind, content string) (ProjectMemory, error)
	UpdateProjectMemory(ctx context.Context, projectID, id, kind, content string) error
	DeleteProjectMemory(ctx context.Context, projectID, id string) error

	ListScopedMemories(ctx context.Context, scope, projectID string, limit int) ([]ProjectMemory, error)
	SaveScopedMemory(ctx context.Context, input SaveMemoryInput) (ProjectMemory, error)
	UpdateScopedMemory(ctx context.Context, projectID, id string, patch UpdateMemoryPatch) (ProjectMemory, error)
	DeleteScopedMemory(ctx context.Context, projectID, id string) error
	RecordMemoryHits(ctx context.Context, ids []string) error
}
