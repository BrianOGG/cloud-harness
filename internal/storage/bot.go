package storage

import (
	"context"
	"time"
)

// BotMessage contains only explicit publications. Job and Digest are private
// synchronization metadata and never included in the client representation.
type BotMessage struct {
	ID        string    `json:"id"`
	RunID     string    `json:"run_id"`
	CreatedAt time.Time `json:"created_at"`
	Text      string    `json:"text"`
	ReplyTo   string    `json:"reply_to,omitempty"`
	File      *BotFile  `json:"file,omitempty"`
	Task      *BotTask  `json:"task,omitempty"`
}

type BotFile struct {
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	State string `json:"state"`
}

type BotTask struct {
	ID       string       `json:"id"`
	HostID   string       `json:"host_id"`
	Host     string       `json:"host"`
	Project  string       `json:"project"`
	Status   string       `json:"status"`
	Question string       `json:"question,omitempty"`
	Approval *BotApproval `json:"approval,omitempty"`
}

type BotApproval struct {
	ID        string `json:"id"`
	Operation string `json:"operation"`
	Details   string `json:"details"`
}

type BotEntry struct {
	BotMessage
	Job    *BotJob
	Digest string
}

type BotJob struct {
	CancelRequested  bool
	LocalPreferences *SessionPreferences
	DispatchID       string
	Accepted         bool
	HostID           string
	Project          string
	Goal             string
	RemoteFile       string
}

type BotStore interface {
	SearchBotTopics(ctx context.Context, runID, query string) ([]Hit, error)
	BotSetting(context.Context, string) ([]byte, error)
	SaveBotSetting(context.Context, string, []byte) error
	BotEntry(context.Context, string) (BotEntry, error)
	SaveBotEntry(context.Context, BotEntry) error
	CompleteBotTask(ctx context.Context, item BotEntry, answer string) error
	BotFeed(context.Context, string) ([]BotEntry, error)
	BotRunEntries(context.Context, string) ([]BotEntry, error)
	PendingBotEntries(context.Context) ([]BotEntry, error)
}
