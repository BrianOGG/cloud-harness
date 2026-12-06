package storage

import (
	"context"
	"time"
)

type SkillSchedule struct {
	ID        string `json:"id"`
	SessionID string `json:"session_id"`
	Skill     string `json:"skill"`
	Prompt    string `json:"prompt"`
	Minutes   int    `json:"minutes"`
	Cron      string `json:"cron"`
	Timezone  string `json:"timezone"`
	Paused    bool   `json:"paused"`
	LastAt    int64  `json:"last_at"`
	NextAt    int64  `json:"next_at"`
}

type SkillOccurrence struct {
	ScheduleID string `json:"schedule_id"`
	Skill      string `json:"skill"`
	StartedAt  int64  `json:"started_at"`
	Status     string `json:"status"`
	RunID      string `json:"run_id,omitempty"`
}

// ScheduleSpec is the editable part of a schedule. Cron, when set, replaces
// the fixed Minutes interval and is evaluated in Timezone.
type ScheduleSpec struct {
	Skill    string
	Prompt   string
	Minutes  int
	Cron     string
	Timezone string
}

type ScheduleStore interface {
	CreateSchedule(context.Context, string, ScheduleSpec, time.Time) (SkillSchedule, error)
	UpdateSchedule(context.Context, string, string, ScheduleSpec, time.Time) error
	// RunScheduleNow reserves one extra occurrence without moving the next
	// regular slot.
	RunScheduleNow(context.Context, string, string, time.Time) (*SkillSchedule, string, error)
	ListSchedules(context.Context, string) ([]SkillSchedule, error)
	SetSchedulePaused(context.Context, string, string, bool, time.Time) error
	DeleteSchedule(context.Context, string, string) error
	ClaimSchedule(context.Context, string, time.Time) (*SkillSchedule, string, error)
	SetOccurrenceState(context.Context, string, string) error
	ListOccurrences(context.Context, string) ([]SkillOccurrence, error)
}

type GitHubWork struct {
	ID         string `json:"id"`
	Repo       string `json:"repo"`
	Issue      int    `json:"issue"`
	SessionID  string `json:"session_id,omitempty"`
	RunID      string `json:"run_id,omitempty"`
	RunStatus  string `json:"run_status,omitempty"`
	PR         int    `json:"pr,omitempty"`
	Publishing bool   `json:"publishing"`
}

type GitHubWorkStore interface {
	ListGitHubWork(context.Context, string) ([]GitHubWork, error)
	GetGitHubWork(context.Context, string, string) (GitHubWork, error)
	ImportGitHubWork(context.Context, string, string, int) (GitHubWork, error)
	ClaimGitHubWork(context.Context, string, string, time.Time) (GitHubWork, error)
	ReleaseGitHubWork(context.Context, string, string, string) error
	ClaimPublication(context.Context, string, string) error
	LinkWorkPR(context.Context, string, string, int, int) error
	SetWorkPR(context.Context, string, string, int) error
}
