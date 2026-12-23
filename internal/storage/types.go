// Package storage is the persistence boundary. SQLite transactions stay inside
// the driver implementation; callers never see a database handle.
package storage

import (
	"context"
	"encoding/json"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/security"
)

// Session is a long-lived conversation.
type Session struct {
	Worktree      *SessionWorktree
	ID            string
	WorkspacePath string
	CreatedAt     time.Time
	UpdatedAt     time.Time
	ArchivedAt    *time.Time
}

// SessionPreferences are durable per-conversation runtime choices. Provider credentials never belong here.
type SessionPreferences struct {
	SessionID       string
	ApprovalMode    string
	ModelID         string
	ReasoningEffort string
	WorkMode        string
	UpdatedAt       time.Time
}

// SessionPreferencesUpdate applies Next only if Previous still matches the stored settings.
type SessionPreferencesUpdate struct {
	Previous SessionPreferences
	Next     SessionPreferences
}

// SessionSummary is a session and its run aggregates for read-only listings.
type SessionSummary struct {
	ID              string
	Title           string
	WorkspacePath   string
	WorktreePath    string
	CreatedAt       time.Time
	UpdatedAt       time.Time
	ArchivedAt      *time.Time
	RunCount        int
	LatestRunStatus domain.RunStatus
	LatestRunAt     *time.Time
}

// Turn is one user input.
type Turn struct {
	ID        string
	SessionID string
	UserInput string
	Status    string
	CreatedAt time.Time
}

// Message is one user-visible conversation record reconstructed from the
// durable session, run, model-response, batch, approval, and event rows.
// ID is stable across process restarts; CreatedAt and the store's cursor
// define the deterministic order returned by ListMessages.
type Message struct {
	ID        string
	SessionID string
	RunID     string
	TurnID    string
	Role      string
	Source    string
	Kind      string
	Status    string
	Content   string
	Event     string
	CreatedAt time.Time
}

// MessageCursor is the exclusive keyset boundary for one session. A message
// is after the cursor when (created_at, id) compares greater than this pair.
// The transport owns its opaque wire encoding; storage only sees this type.
type MessageCursor struct {
	CreatedAt time.Time
	ID        string
}

// MessagePage is one keyset-paginated slice of a session transcript.
type MessagePage struct {
	Messages   []Message
	NextCursor *MessageCursor
}

type MessageSyncPage struct {
	Messages   []Message
	Generation int64
	Revision   int64
	More       bool
	Reset      bool
}

// Run is the persisted execution record.
type Run struct {
	PlanMode           bool
	PlanSourceRunID    string
	ID                 string
	ParentRunID        string
	ParentInvocationID string
	SessionID          string
	TurnID             string
	WorkspaceID        string
	WorkspacePath      string
	ProjectID          string // Canonical project for explicitly confirmed memory.
	WorktreeBaseSHA    string
	WorktreeBranch     string
	WorktreePath       string
	WorktreeState      string // Empty until a successful merge or explicit discard.
	Status             domain.RunStatus
	WaitReason         domain.WaitReason
	Budget             domain.Budget
	Version            int64
	FinalAnswer        string
	Error              *domain.Error
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// ChatRewindResult describes the persistent events removed by a rewind.
type ChatRewindResult struct {
	DeletedEvents int
	FirstSeq      int64
	LastSeq       int64
	CheckpointSeq int64
}

// SessionRewindPlan describes the turns, runs, and optional pre-change workspace
// snapshot affected by rewinding a session back to before TargetRun.
type SessionRewindPlan struct {
	SessionID      string
	TargetRun      Run
	TargetTurnID   string
	Prompt         string
	DropTurnIDs    []string
	DropRunIDs     []string
	TruncatedTurns int
	TruncatedRuns  int
	IsLatestTurn   bool
	ActiveRuns     bool
	TargetSnapshot *WorkspaceSnapshot
}

// SessionRewindResult describes the records removed by RewindSessionToRun.
type SessionRewindResult struct {
	SessionID    string
	TargetRunID  string
	TargetTurnID string
	Prompt       string
	DeletedRuns  int
	DeletedTurns int
}

// Lease is the single-owner scheduler lock for a run.
type Lease struct {
	RunID        string
	OwnerID      string
	LeaseVersion int64
	ExpiresAt    time.Time
	HeartbeatAt  time.Time
}

// Event is an append-only persistent fact. Ephemeral stream deltas are not events.
type Event struct {
	ID             string
	RunID          string
	Seq            int64
	BatchID        string
	InvocationID   string
	Type           string
	Payload        json.RawMessage
	Classification security.Classification
	CreatedAt      time.Time
	Persistent     bool
}

// StoredResponse is a model response with opaque bytes split out.
type StoredResponse struct {
	ID                 string
	RunID              string
	StepID             string
	Provider           string
	ProviderResponseID string
	Complete           bool
	Usage              domain.Usage
	Items              []domain.VisibleItem
	Opaque             []byte
	Action             domain.Action
	CreatedAt          time.Time
}

// StoredBatch is the persisted tool batch.
type StoredBatch struct {
	ID              string
	ModelResponseID string
	RunID           string
	Status          domain.BatchStatus
	Action          domain.Action
	NextOrdinal     int
	ProtocolError   *domain.Error
	Invocations     []domain.Invocation
}

// HistoryDoc is one searchable record. RawText is authoritative; the FTS
// column is rebuildable from it.
type HistoryDoc struct {
	SourceID  string
	SessionID string
	RawText   string
	Metadata  json.RawMessage
	CreatedAt time.Time
}

// Hit is a search result. MatchKind is "exact" or "fts".
type Hit struct {
	SourceID  string
	SessionID string
	RawText   string
	MatchKind string
}

const (
	SummaryJobKindTurn    = "turn"
	SummaryJobKindCompact = "compact"

	SummaryJobPending = "pending"
	SummaryJobRunning = "running"
	SummaryJobDone    = "done"
	SummaryJobFailed  = "failed"
)

// SummaryJob is a recoverable post-hoc summary or multi-turn compaction. The
// run answer and raw history are already stored; Result is the redacted output.
type SummaryJob struct {
	ID        string    `json:"id"`
	SessionID string    `json:"session_id"`
	TurnID    string    `json:"-"`
	RunID     string    `json:"-"`
	Kind      string    `json:"kind"`
	Status    string    `json:"status"`
	Attempts  int       `json:"attempts"`
	LastError string    `json:"last_error"`
	Result    string    `json:"result"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// TurnSummary is a persisted turn summary with its turn timestamp.
type TurnSummary struct {
	TurnID     string
	Summary    string
	SourceRefs string
	CreatedAt  time.Time
}

// WorkspaceSnapshot records one Git tree captured for a workspace.
type WorkspaceSnapshot struct {
	ID               string
	RunID            string
	WorkspaceID      string
	WorkspacePath    string
	TreeOID          string
	Label            string
	EventSeq         *int64
	FileCount        int64
	TotalBytes       int64
	CaptureStartedAt time.Time // Zero for trees captured before migration 016.
	CreatedAt        time.Time

	// RestoreFinishedAt is set once the rewind that took this safety snapshot has stopped writing.
	RestoreFinishedAt time.Time
}

// HistoryCatalogEntry is a lightweight summary of one session history record.
type HistoryCatalogEntry struct {
	SourceID  string    `json:"source_id"`
	Kind      string    `json:"kind"`
	CreatedAt time.Time `json:"created_at"`
	Summary   string    `json:"summary"`
}

// ToolImageInput is one validated image produced by a tool invocation.
// Data is transient and is never serialized into result JSON or events.
type ToolImageInput struct {
	MediaType string
	Data      []byte
	Width     int
	Height    int
}

// ToolImageArtifact is the metadata for one staged image file. Path and
// StorageKey are implementation details; API and model JSON expose only the
// public id, digest, media type, dimensions, and byte size.
type ToolImageArtifact struct {
	ID           string
	RunID        string
	InvocationID string
	SHA256       string
	MediaType    string
	Width        int
	Height       int
	SizeBytes    int
	StorageKey   string
	Path         string
	CreatedAt    time.Time
}

// PruneRunsResult details the rows removed by a run pruning operation.
type PruneRunsResult struct {
	RunsDeleted        int                 `json:"runs_deleted"`
	RunsToDelete       int                 `json:"runs_to_delete"`
	SnapshotsDeleted   int                 `json:"snapshots_deleted"`
	SnapshotsToDelete  int                 `json:"snapshots_to_delete"`
	UnassignedRetained int                 `json:"unassigned_retained"`
	Snapshots          []WorkspaceSnapshot `json:"-"`
	Tables             map[string]int      `json:"tables"`
	WALCheckpoint      string              `json:"wal_checkpoint,omitempty"`
}

// WorkspaceRecent is one recently used workspace directory. LastUsedAt is
// the newest session update timestamp stored for that path.
type WorkspaceRecent struct {
	Path       string
	LastUsedAt time.Time
}

// Store is the single persisted source of truth used by the run manager.
type Store interface {
	BotStore
	WorkspaceActive(context.Context, string) (bool, error)
	BindNewSessionWorktree(context.Context, string, SessionWorktree) error
	SetSessionWorktreeState(context.Context, string, string) error
	SetSessionWorktreeTest(context.Context, string, string) error
	FollowUpStore
	ProjectMemoryStore
	GoalStore
	Close() error
	CreateSession(ctx context.Context, s Session) error
	GetSession(ctx context.Context, id string) (Session, error)
	ListSessions(ctx context.Context) ([]SessionSummary, error)
	SetSessionArchived(ctx context.Context, id string, archived bool) (Session, error)
	ArchiveSessionIfIdle(ctx context.Context, id string, cancelQueued bool) (time.Time, error)
	DeleteSession(ctx context.Context, id string) error
	PreviewSessionRewind(ctx context.Context, sessionID, runID string) (SessionRewindPlan, error)
	RewindSessionToRun(ctx context.Context, sessionID, runID string) (SessionRewindResult, error)
	BackfillWorkspacePaths(ctx context.Context, defaultPath string) error
	RecentWorkspacePaths(ctx context.Context, limit int) ([]WorkspaceRecent, error)
	GetSessionPreferences(ctx context.Context, sessionID string) (SessionPreferences, error)
	SaveSessionPreferences(ctx context.Context, preferences SessionPreferences) error
	CreateTurn(ctx context.Context, t Turn) error
	ListMessages(ctx context.Context, sessionID string, after *MessageCursor, limit int) (MessagePage, error)
	SyncMessages(ctx context.Context, sessionID string, generation, revision int64, limit int) (MessageSyncPage, error)
	CreateRun(ctx context.Context, r Run) error
	CreateChild(ctx context.Context, turn Turn, child Run, created, started Event) error
	CreateRunWithImages(context.Context, Run, *SessionPreferencesUpdate, map[string][]byte) error
	RunImage(ctx context.Context, runID, sha256 string) ([]byte, error)
	CreateRunWithPreferences(ctx context.Context, r Run, change *SessionPreferencesUpdate) error
	GetRun(ctx context.Context, id string) (Run, error)
	ListRuns(ctx context.Context, sessionID string) ([]Run, error)
	ListRunsByStatus(ctx context.Context, status domain.RunStatus) ([]Run, error)
	CompareAndSwapRun(ctx context.Context, next Run, expectedVersion int64) error
	Charge(ctx context.Context, runID string, kind domain.ChargeKind, n int) error
	ChargePair(ctx context.Context, parentID, childID string, kind domain.ChargeKind, n int) error
	// ChargeUsage records a finished model call's tokens and cost on the run
	// and on its parent. It does not fail when a limit is passed.
	ChargeUsage(ctx context.Context, runID string, u domain.UsageCharge) error
	AcquireLease(ctx context.Context, runID, owner string, now, expires time.Time) (Lease, error)
	HeartbeatLease(ctx context.Context, runID, owner string, version int64, now, expires time.Time) error
	RequireLease(ctx context.Context, runID, owner string, version int64, now time.Time) error
	ReleaseLease(ctx context.Context, runID, owner string, version int64) error
	AppendEvent(ctx context.Context, ev Event) (int64, error)
	ListEvents(ctx context.Context, runID string, afterSeq int64) ([]Event, error)
	SaveModelResponse(ctx context.Context, rec StoredResponse) error
	ListVisibleResponses(ctx context.Context, runID string) ([]StoredResponse, error)
	LoadContinuation(ctx context.Context, responseID string) ([]byte, error)
	SaveBatch(ctx context.Context, batch StoredBatch) error
	UpdateBatch(ctx context.Context, batch StoredBatch) error
	LoadBatches(ctx context.Context, runID string) ([]StoredBatch, error)
	SaveTurnSummary(ctx context.Context, turnID, summary, sourceRefs string) error
	GetTurnSummary(ctx context.Context, turnID string) (string, error)
	SaveMemory(ctx context.Context, sessionID, stateJSON, sourceRefs string) error
	StageToolImage(ctx context.Context, runID, invocationID string, image ToolImageInput) (ToolImageArtifact, error)
	RemoveStagedToolImage(ctx context.Context, artifact ToolImageArtifact) error
	ReadToolImage(ctx context.Context, runID, artifactRef string) (ToolImageArtifact, []byte, error)
	CommitInvocation(ctx context.Context, runID string, inv domain.Invocation, expectedVersion int64, ev Event, artifacts ...ToolImageArtifact) error
	// CompleteChildInvocation atomically records a terminal child result on its
	// parent delegate invocation and appends the child_done event. The parent
	// run remains WAITING(CHILD) until Resume performs the normal CAS transition.
	// Repeating a completion after the invocation is terminal is a no-op.
	CompleteChildInvocation(ctx context.Context, childRunID string, inv domain.Invocation, ev Event) error
	CommitRunTransition(ctx context.Context, next Run, expectedVersion int64, ev Event) error
	CommitCheckpointAndTransition(ctx context.Context, next Run, expectedVersion int64, ev Event, checkpoint []byte) error
	SaveCheckpoint(ctx context.Context, runID string, version int64, snapshot []byte, now time.Time) error
	LatestCheckpoint(ctx context.Context, runID string) ([]byte, error)
	LookupIdempotency(ctx context.Context, runID, toolName, key string) (json.RawMessage, bool, error)
	SaveIdempotency(ctx context.Context, runID, toolName, key string, result json.RawMessage, now time.Time) error
	ExtendBudget(ctx context.Context, runID string, x domain.BudgetExtension) (domain.Budget, error)
	SaveApproval(ctx context.Context, a domain.Approval) error
	UpdateApprovalState(ctx context.Context, runID, invocationID, state string) error
	ListApprovals(ctx context.Context, runID string) ([]domain.Approval, error)
	SaveGrant(ctx context.Context, g domain.Grant, now time.Time) error
	ListGrants(ctx context.Context, runID, sessionID string, now time.Time) ([]domain.Grant, error)
	IndexHistory(ctx context.Context, doc HistoryDoc) error
	SearchHistory(ctx context.Context, sessionID, query string, limit int) ([]Hit, error)
	SearchHistoryByScope(ctx context.Context, scope, sessionID, projectID, query string, limit int) ([]Hit, error)
	SearchHistoryByScopeFiltered(ctx context.Context, scope, sessionID, projectID, query string, limit int, filter HistorySearchFilter) ([]Hit, error)
	RebuildHistory(ctx context.Context, sessionID string) error
	PruneHistory(ctx context.Context, before time.Time) (int, error)
	PruneEventsByClassification(ctx context.Context, classification security.Classification, before time.Time) (int, error)
	PreviewPruneEventsByClassification(ctx context.Context, classification security.Classification, before time.Time) (int, error)
	PruneRuns(ctx context.Context, before time.Time) (PruneRunsResult, error)
	GetHistory(ctx context.Context, sourceID string) (HistoryDoc, error)
	RecentTurnSummaries(ctx context.Context, sessionID string, limit int) ([]TurnSummary, error)
	ListHistoryCatalog(ctx context.Context, sessionID string, limit int) ([]HistoryCatalogEntry, error)
	LatestMemory(ctx context.Context, sessionID string) (string, int, error)
	CountTurns(ctx context.Context, sessionID string) (int, error)
	SaveSummaryJob(ctx context.Context, job SummaryJob) error
	GetSummaryJob(ctx context.Context, id string) (SummaryJob, error)
	ListOpenSummaryJobs(ctx context.Context, sessionID string) ([]SummaryJob, error)
	UpdateSummaryJob(ctx context.Context, job SummaryJob) error
}
