package transport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/schedule"
	"github.com/BrianOGG/cloud-harness/internal/snapshot"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func (s *Server) taskRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/tasks/schedules", s.schedules)
	mux.HandleFunc("POST /v1/tasks/schedules", s.schedules)
	mux.HandleFunc("PUT /v1/tasks/schedules/{id}", s.schedules)
	mux.HandleFunc("POST /v1/tasks/schedules/{id}/configure", s.schedules)
	mux.HandleFunc("DELETE /v1/tasks/schedules/{id}", s.schedules)
	mux.HandleFunc("POST /v1/tasks/schedules/{id}/run", s.runScheduleNow)
	mux.HandleFunc("GET /v1/tasks/inbox", s.taskInbox)
	s.gitHubRoutes(mux)
}

func (s *Server) taskNow() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Two helpers using the same DB but different workspaces or isolation modes
// must never pick up one another's automation.
func (s *Server) taskScope() (string, error) {
	if s.Manager == nil {
		return "", domain.E("unavailable", "任务服务不可用")
	}
	scope, err := snapshot.WorkspaceIDForPath(s.Manager.Workspace)
	if s.Manager.Worktree {
		scope += "/worktree"
	}
	return scope, err
}

func (s *Server) schedules(w http.ResponseWriter, r *http.Request) {
	scope, err := s.taskScope()
	if err != nil {
		writeErr(w, err)
		return
	}
	db, ok := s.Manager.Store.(storage.ScheduleStore)
	if !ok {
		writeErr(w, domain.E("unavailable", "计划存储不可用"))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	switch r.Method {
	case http.MethodGet:
		var rows []storage.SkillSchedule
		rows, err = db.ListSchedules(ctx, scope)
		if err == nil {
			writeJSON(w, 200, rows)
			return
		}
	case http.MethodPost:
		var b struct {
			Skill    string `json:"skill"`
			Prompt   string `json:"prompt"`
			Minutes  int    `json:"minutes"`
			Cron     string `json:"cron"`
			Timezone string `json:"timezone"`
		}
		if err = decode(r, &b); err != nil {
			break
		}
		spec := storage.ScheduleSpec{Skill: b.Skill, Prompt: strings.TrimSpace(b.Prompt), Minutes: b.Minutes,
			Cron: strings.Join(strings.Fields(b.Cron), " "), Timezone: strings.TrimSpace(b.Timezone)}
		if utf8.RuneCountInString(spec.Prompt) > 4000 {
			err = domain.E(domain.CodeInvalidArgument, "任务要求最多 4000 字")
			break
		}
		if spec.Cron != "" {
			// A Cron trigger replaces the interval. Store the zone explicitly so
			// the schedule does not shift when the host's zone changes.
			if spec.Minutes != 0 {
				err = domain.E(domain.CodeInvalidArgument, "固定间隔与 Cron 表达式只能选择一种")
				break
			}
			if spec.Timezone == "" {
				spec.Timezone = localZoneName()
			}
			if _, err = schedule.Next(spec.Cron, spec.Timezone, s.taskNow()); err != nil {
				break
			}
		} else if spec.Timezone != "" {
			err = domain.E(domain.CodeInvalidArgument, "时区仅适用于 Cron 表达式")
			break
		} else if spec.Minutes < 1 || spec.Minutes > 525600 {
			err = domain.E(domain.CodeInvalidArgument, "间隔应为 1 至 525600 分钟")
			break
		}
		if _, _, err = loadRequestedSkill(s.Manager.Workspace, spec.Skill, spec.Prompt); err != nil {
			break
		}
		if id := r.PathValue("id"); id != "" {
			err = db.UpdateSchedule(ctx, scope, id, spec, s.taskNow())
			break
		}
		var row storage.SkillSchedule
		row, err = db.CreateSchedule(ctx, scope, spec, s.taskNow())
		if err == nil {
			writeJSON(w, 201, row)
			return
		}
	case http.MethodPut:
		var b struct {
			Paused *bool `json:"paused"`
		}
		if err = decode(r, &b); err != nil {
			break
		}
		if b.Paused == nil {
			err = domain.E(domain.CodeInvalidArgument, "请选择暂停或恢复")
			break
		}
		err = db.SetSchedulePaused(ctx, scope, r.PathValue("id"), *b.Paused, s.taskNow())
	case http.MethodDelete:
		err = db.DeleteSchedule(ctx, scope, r.PathValue("id"))
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// localZoneName is the host's IANA zone, or UTC when it cannot be named
// (time.Local reports "Local" when the zone comes from /etc/localtime).
func localZoneName() string {
	// time.Local is always named "Local", so recover the IANA name from TZ
	// or the /etc/localtime symlink.
	names := []string{strings.TrimPrefix(os.Getenv("TZ"), ":")}
	if target, err := os.Readlink("/etc/localtime"); err == nil {
		if _, name, ok := strings.Cut(filepath.ToSlash(target), "zoneinfo/"); ok {
			names = append(names, name)
		}
	}
	for _, name := range names {
		if name == "" {
			continue
		}
		if _, err := schedule.Location(name); err == nil {
			return name
		}
	}
	return "UTC"
}

// runScheduleNow starts one extra occurrence, paused or not, and leaves the
// next regular slot where it was.
func (s *Server) runScheduleNow(w http.ResponseWriter, r *http.Request) {
	scope, err := s.taskScope()
	if err != nil {
		writeErr(w, err)
		return
	}
	db, ok := s.Manager.Store.(storage.ScheduleStore)
	if !ok {
		writeErr(w, domain.E("unavailable", "计划存储不可用"))
		return
	}
	ctx := r.Context()
	task, id, err := db.RunScheduleNow(ctx, scope, r.PathValue("id"), s.taskNow())
	if err != nil {
		writeErr(w, err)
		return
	}
	if err = s.startTask(ctx, task.SessionID, id, runRequest{Skill: task.Skill, Message: task.Prompt}); err != nil {
		if stateErr := db.SetOccurrenceState(context.WithoutCancel(ctx), id, "START_FAILED"); stateErr != nil {
			err = stateErr
		}
		writeErr(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusAccepted, map[string]string{"run_id": id, "session_id": task.SessionID})
}

func (s *Server) taskInbox(w http.ResponseWriter, r *http.Request) {
	scope, err := s.taskScope()
	if err != nil {
		writeErr(w, err)
		return
	}
	db, ok := s.Manager.Store.(storage.ScheduleStore)
	if !ok {
		writeErr(w, domain.E("unavailable", "计划存储不可用"))
		return
	}
	rows, err := db.ListOccurrences(r.Context(), scope)
	if err != nil {
		writeErr(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, rows)
}

func (s *Server) startTask(ctx context.Context, sessionID, runID string, body runRequest) error {
	message, opts, err := s.prepareRunRequest(ctx, sessionID, body)
	if err != nil {
		return err
	}
	opts.ReservedRunID = runID
	ex, err := s.Manager.StartMessage(ctx, sessionID, message, opts)
	if err != nil {
		return err
	}
	go func() { <-ex.Done(); s.Notify(ex.Run.ID) }()
	return nil
}

func (s *Server) dispatchDue(ctx context.Context) error {
	scope, err := s.taskScope()
	if err != nil {
		return err
	}
	db, ok := s.Manager.Store.(storage.ScheduleStore)
	if !ok {
		return domain.E("unavailable", "计划存储不可用")
	}
	for i := 0; i < 32 && ctx.Err() == nil; i++ {
		task, id, err := db.ClaimSchedule(ctx, scope, s.taskNow())
		if err != nil || task == nil {
			return err
		}
		// An accepted slot is never replayed after an ambiguous shutdown.
		if err = ctx.Err(); err == nil {
			err = s.startTask(ctx, task.SessionID, id, runRequest{Skill: task.Skill, Message: task.Prompt})
		}
		if err != nil {
			state := "START_FAILED"
			if ctx.Err() != nil {
				state = "INTERRUPTED"
			}
			if err = db.SetOccurrenceState(context.WithoutCancel(ctx), id, state); err != nil {
				return err
			}
		}
	}
	return ctx.Err()
}

// StartSkillScheduler runs only for the lifetime of the serving host. Waiting
// for stop before Manager.Shutdown allows every accepted start to be cancelled
// and recorded using the normal manager lifecycle.
func (s *Server) StartSkillScheduler(parent context.Context, diagnostics io.Writer) func() {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			if err := s.dispatchDue(ctx); err != nil && !errors.Is(err, context.Canceled) {
				_, _ = fmt.Fprintln(diagnostics, "skill scheduler: could not dispatch due schedules")
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return func() { cancel(); <-done }
}
