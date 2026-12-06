package transport

import (
	"net/http"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func (s *Server) sessionGoal(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPatch || r.Method == http.MethodDelete {
		r.Body = http.MaxBytesReader(w, r.Body, s.maxBodyBytes())
	}
	switch r.Method {
	case http.MethodGet:
		goal, err := s.Manager.Store.CurrentGoal(r.Context(), r.PathValue("id"))
		if err != nil {
			if domain.IsCode(err, domain.CodeNotFound) {
				_, sessionErr := s.Manager.Store.GetSession(r.Context(), r.PathValue("id"))
				if sessionErr == nil {
					writeJSON(w, http.StatusOK, nil)
					return
				}
				if !domain.IsCode(sessionErr, domain.CodeNotFound) {
					err = sessionErr
				}
			}
			writeErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, goal)
	case http.MethodPost:
		s.createGoal(w, r)
	case http.MethodPatch:
		s.patchGoal(w, r)
	case http.MethodDelete:
		if err := drainEmptyBody(r); err != nil {
			writeErr(w, err)
			return
		}
		s.changeGoal(w, r, storage.GoalActionClear, nil)
	}
}

func (s *Server) createGoal(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Objective       string `json:"objective"`
		SuccessCriteria string `json:"success_criteria"`
		MaxTurns        *int64 `json:"max_turns"`
		MaxSeconds      *int64 `json:"max_seconds"`
		MaxTokens       *int64 `json:"max_tokens"`
	}
	if err := decode(r, &body); err != nil {
		writeErr(w, err)
		return
	}
	limits := storage.DefaultGoalLimits()
	if body.MaxTurns != nil {
		limits.MaxTurns = *body.MaxTurns
	}
	if body.MaxSeconds != nil {
		limits.MaxSeconds = *body.MaxSeconds
	}
	if body.MaxTokens != nil {
		limits.MaxTokens = *body.MaxTokens
	}
	goal := storage.Goal{
		SessionID:       r.PathValue("id"),
		Objective:       body.Objective,
		SuccessCriteria: body.SuccessCriteria,
		Status:          storage.GoalStatusActive,
		MaxTurns:        limits.MaxTurns,
		MaxSeconds:      limits.MaxSeconds,
		MaxTokens:       limits.MaxTokens,
	}
	created, err := s.Manager.Store.CreateGoal(r.Context(), goal)
	s.Manager.WakeQueues()
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) patchGoal(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Version         *int64  `json:"version"`
		Objective       *string `json:"objective"`
		SuccessCriteria *string `json:"success_criteria"`
		MaxTurns        *int64  `json:"max_turns"`
		MaxSeconds      *int64  `json:"max_seconds"`
		MaxTokens       *int64  `json:"max_tokens"`
	}
	if err := decode(r, &body); err != nil {
		writeErr(w, err)
		return
	}
	if body.Version == nil || *body.Version < 1 {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "缺少目标版本"))
		return
	}
	goal, err := s.openGoal(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	if *body.Version != goal.Version {
		writeErr(w, goalVersionConflict())
		return
	}
	next := goal
	if body.Objective != nil {
		next.Objective = *body.Objective
	}
	if body.SuccessCriteria != nil {
		next.SuccessCriteria = *body.SuccessCriteria
	}
	if body.MaxTurns != nil {
		next.MaxTurns = *body.MaxTurns
	}
	if body.MaxSeconds != nil {
		next.MaxSeconds = *body.MaxSeconds
	}
	if body.MaxTokens != nil {
		next.MaxTokens = *body.MaxTokens
	}
	updated, err := s.Manager.Store.UpdateGoal(r.Context(), next, *body.Version)
	s.Manager.WakeQueues()
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) pauseGoal(w http.ResponseWriter, r *http.Request) {
	s.changeGoalWithOptionalVersion(w, r, storage.GoalActionPause)
}

func (s *Server) resumeGoal(w http.ResponseWriter, r *http.Request) {
	s.changeGoalWithOptionalVersion(w, r, storage.GoalActionResume)
}

func (s *Server) changeGoalWithOptionalVersion(w http.ResponseWriter, r *http.Request, action storage.GoalAction) {
	var body struct {
		Version *int64 `json:"version"`
	}
	if r.Body != nil && r.Body != http.NoBody && r.ContentLength != 0 {
		if err := decode(r, &body); err != nil {
			writeErr(w, err)
			return
		}
	} else if err := drainEmptyBody(r); err != nil {
		writeErr(w, err)
		return
	}
	s.changeGoal(w, r, action, body.Version)
}

func (s *Server) changeGoal(w http.ResponseWriter, r *http.Request, action storage.GoalAction, version *int64) {
	if version != nil {
		if *version < 1 {
			writeErr(w, domain.E(domain.CodeInvalidArgument, "目标版本无效"))
			return
		}
	}
	goal, err := s.Manager.Store.CurrentGoal(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	if version != nil && *version != goal.Version {
		writeErr(w, goalVersionConflict())
		return
	}
	status, err := storage.ValidateGoalTransition(goal, action)
	if err != nil {
		writeErr(w, err)
		return
	}
	next := goal
	next.Status = status
	switch action {
	case storage.GoalActionPause, storage.GoalActionResume, storage.GoalActionClear:
		next.PauseReason = ""
	}
	if action == storage.GoalActionResume {
		next.BlockerStreak = 0
	}
	updated, err := s.Manager.Store.UpdateGoal(r.Context(), next, goal.Version)
	s.Manager.WakeQueues()
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) openGoal(r *http.Request) (storage.Goal, error) {
	goal, err := s.Manager.Store.CurrentGoal(r.Context(), r.PathValue("id"))
	if err != nil {
		return storage.Goal{}, err
	}
	if !storage.GoalOpen(goal.Status) {
		return storage.Goal{}, domain.E(domain.CodeConflict, "没有未结束的目标")
	}
	return goal, nil
}

func goalVersionConflict() error {
	return domain.E(domain.CodeConflict, "目标已被修改，请刷新后重试")
}

func (s *Server) listGoalRuns(w http.ResponseWriter, r *http.Request) {
	goal, err := s.Manager.Store.CurrentGoal(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	runs, err := s.Manager.Store.ListGoalRuns(r.Context(), goal.SessionID, 200)
	if err != nil {
		writeErr(w, err)
		return
	}
	out := make([]storage.GoalRun, 0, len(runs))
	for _, run := range runs {
		if run.GoalID == goal.ID {
			out = append(out, run)
		}
	}
	writeJSON(w, http.StatusOK, out)
}
