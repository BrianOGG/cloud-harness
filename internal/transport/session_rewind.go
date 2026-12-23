package transport

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/snapshot"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/internal/worktree"
)

type rewindChangedFile struct {
	Path   string `json:"path"`
	Status string `json:"status"`
}

type sessionRewindPreview struct {
	RunID             string              `json:"run_id"`
	TurnID            string              `json:"turn_id,omitempty"`
	Prompt            string              `json:"prompt"`
	TruncatedTurns    int                 `json:"truncated_turns"`
	TruncatedRuns     int                 `json:"truncated_runs"`
	IsLatestTurn      bool                `json:"is_latest_turn"`
	CodeUnavailable   bool                `json:"code_unavailable,omitempty"`
	HasCodeChanges    bool                `json:"has_code_changes"`
	ChangedFiles      []rewindChangedFile `json:"changed_files,omitempty"`
	ChangedFilesTotal int                 `json:"changed_files_total,omitempty"`
	SnapshotID        string              `json:"snapshot_id,omitempty"`
}

type sessionRewindResponse struct {
	SessionID        string `json:"session_id"`
	RunID            string `json:"run_id"`
	TurnID           string `json:"turn_id,omitempty"`
	Prompt           string `json:"prompt"`
	Mode             string `json:"mode"`
	DeletedRuns      int    `json:"deleted_runs"`
	DeletedTurns     int    `json:"deleted_turns"`
	RestoredFiles    int    `json:"restored_files"`
	SafetySnapshotID string `json:"safety_snapshot_id,omitempty"`
}

func (s *Server) openRewindSnapshotter(targetRun storage.Run) (*snapshot.Snapshotter, string, error) {
	wsPath := s.workspaceForRun(targetRun)
	if wsPath == "" {
		return nil, "", codeRewindUnavailable()
	}
	absPath, err := filepath.Abs(wsPath)
	if err != nil {
		return nil, "", codeRewindUnavailable()
	}
	idForPath, err := snapshot.WorkspaceIDForPath(absPath)
	if err != nil || (targetRun.WorkspaceID != "" && idForPath != targetRun.WorkspaceID) {
		return nil, "", codeRewindUnavailable()
	}
	store, ok := s.Manager.Store.(snapshot.RecordStore)
	if !ok {
		return nil, "", codeRewindUnavailable()
	}
	snapper, err := snapshot.OpenExisting(absPath, store)
	if err != nil || snapper.Status().State != snapshot.StateEnabled {
		return nil, "", codeRewindUnavailable()
	}
	return snapper, absPath, nil
}

func codeRewindUnavailable() error {
	return domain.E(domain.CodeConflict, "无法核对或还原工作区快照；代码和对话均未回滚。请恢复工作区连接，或明确选择只回滚对话。")
}

func (s *Server) previewSessionRewind(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	sessionID := r.PathValue("id")
	runID := strings.TrimSpace(r.URL.Query().Get("run_id"))
	if runID == "" {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "run_id is required"))
		return
	}
	plan, err := s.Manager.Store.PreviewSessionRewind(ctx, sessionID, runID)
	if err != nil {
		writeErr(w, err)
		return
	}
	out := sessionRewindPreview{
		RunID:          plan.TargetRun.ID,
		TurnID:         plan.TargetTurnID,
		Prompt:         plan.Prompt,
		TruncatedTurns: plan.TruncatedTurns,
		TruncatedRuns:  plan.TruncatedRuns,
		IsLatestTurn:   plan.IsLatestTurn,
	}
	if plan.TargetSnapshot != nil {
		out.SnapshotID = plan.TargetSnapshot.ID
		snapper, _, openErr := s.openRewindSnapshotter(plan.TargetRun)
		out.CodeUnavailable = openErr != nil
		if openErr == nil {
			diff, diffErr := snapper.DiffCurrent(ctx, *plan.TargetSnapshot)
			out.CodeUnavailable = diffErr != nil
			if diffErr == nil && len(diff.Changes) > 0 {
				out.HasCodeChanges = true
				out.ChangedFilesTotal = len(diff.Changes)
				limit := min(len(diff.Changes), 50)
				out.ChangedFiles = make([]rewindChangedFile, 0, limit)
				for _, c := range diff.Changes[:limit] {
					out.ChangedFiles = append(out.ChangedFiles, rewindChangedFile{Path: c.Path, Status: c.Status})
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) rewindSession(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var body struct {
		RunID string `json:"run_id"`
		Mode  string `json:"mode"`
	}
	if err := decode(r, &body); err != nil {
		writeErr(w, err)
		return
	}
	body.RunID = strings.TrimSpace(body.RunID)
	if body.RunID == "" {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "run_id is required"))
		return
	}
	mode := strings.TrimSpace(body.Mode)
	if mode == "" {
		mode = "chat"
	}
	if mode != "chat" && mode != "all" {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "mode must be chat or all"))
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	sessionID := r.PathValue("id")

	if goal, err := s.Manager.Store.CurrentGoal(ctx, sessionID); err == nil &&
		(goal.Status == storage.GoalStatusActive || goal.Status == storage.GoalStatusWaiting) {
		writeErr(w, domain.E(domain.CodeConflict, "目标进行中，请先暂停或清除目标后再回滚"))
		return
	}

	plan, err := s.Manager.Store.PreviewSessionRewind(ctx, sessionID, body.RunID)
	if err != nil {
		writeErr(w, err)
		return
	}
	if plan.ActiveRuns {
		writeErr(w, domain.E(domain.CodeConflict, "会话正在运行中，请先停止后再回滚"))
		return
	}

	var restoredFiles int
	var safetySnapshot storage.WorkspaceSnapshot
	var snapper *snapshot.Snapshotter
	if mode == "all" {
		if plan.TargetSnapshot == nil {
			writeErr(w, codeRewindUnavailable())
			return
		}
		var wsPath string
		snapper, wsPath, err = s.openRewindSnapshotter(plan.TargetRun)
		if err != nil {
			writeErr(w, err)
			return
		}
		if err := retainedBinding(ctx, s.Manager.Workspace, plan.TargetRun); err != nil {
			writeErr(w, err)
			return
		}
		unlock, lockErr := worktree.LockCheckout(wsPath, true)
		if lockErr != nil {
			writeErr(w, lockErr)
			return
		}
		defer unlock()

		diff, diffErr := snapper.DiffCurrent(ctx, *plan.TargetSnapshot)
		if diffErr != nil {
			writeErr(w, codeRewindUnavailable())
			return
		}
		if len(diff.Changes) > 0 {
			restoredFiles = len(diff.Changes)
			label := "rewind-safety/" + plan.TargetRun.ID + "/" + time.Now().UTC().Format("20060102T150405.000000000Z")
			safetySnapshot, err = snapper.Snapshot(ctx, label)
			if err != nil {
				writeErr(w, domain.E(domain.CodeConflict, "创建回滚保护快照失败："+err.Error()))
				return
			}
			if finisher, ok := s.Manager.Store.(interface {
				FinishSnapshotRestore(context.Context, string) error
			}); ok {
				defer func() {
					finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
					defer cancel()
					_ = finisher.FinishSnapshotRestore(finishCtx, safetySnapshot.ID)
				}()
			}
			if err := snapper.Restore(ctx, *plan.TargetSnapshot); err != nil {
				writeErr(w, domain.E(domain.CodeConflict, "还原工作区代码失败，未回滚对话。保护快照 "+safetySnapshot.ID+"："+err.Error()))
				return
			}
		}
	}

	res, err := s.Manager.Store.RewindSessionToRun(ctx, sessionID, plan.TargetRun.ID)
	if err != nil {
		if safetySnapshot.ID != "" && snapper != nil {
			recoverCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			if recoverErr := snapper.Restore(recoverCtx, safetySnapshot); recoverErr != nil {
				writeErr(w, domain.E(domain.CodeConflict, "未能回滚对话，自动复原工作区也失败。请检查保护快照 "+safetySnapshot.ID+"："+recoverErr.Error()))
				return
			}
		}
		writeErr(w, err)
		return
	}

	writeJSON(w, http.StatusOK, sessionRewindResponse{
		SessionID:        res.SessionID,
		RunID:            res.TargetRunID,
		TurnID:           res.TargetTurnID,
		Prompt:           res.Prompt,
		Mode:             mode,
		DeletedRuns:      res.DeletedRuns,
		DeletedTurns:     res.DeletedTurns,
		RestoredFiles:    restoredFiles,
		SafetySnapshotID: safetySnapshot.ID,
	})
}
