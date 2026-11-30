package transport

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/agent"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/provider"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/internal/storage/sqlite"
	"github.com/BrianOGG/cloud-harness/internal/tools"
)

type goalRunnerFixture struct {
	db  *sqlite.DB
	mgr *agent.Manager
	srv *Server
	ses storage.Session
}

func withUsage(resp domain.ModelResponse) domain.ModelResponse {
	resp.Items = append(resp.Items, domain.ResponseItem{Ordinal: len(resp.Items), Kind: domain.ItemUsage, Usage: &domain.Usage{InputTokens: 30, OutputTokens: 10}})
	return resp
}

func textResponse(text string) domain.ModelResponse {
	return withUsage(domain.ModelResponse{Provider: "mock", Complete: true, Items: []domain.ResponseItem{{Kind: domain.ItemText, Text: text}}})
}

func toolResponse(callID, name, args string) domain.ModelResponse {
	resp := domain.ModelResponse{Provider: "mock", Complete: true}
	resp.Items = append(resp.Items, domain.ResponseItem{Kind: domain.ItemToolCall, ToolCall: &domain.ToolCall{
		ProviderCallID: callID, Name: name, Arguments: json.RawMessage(args),
	}})
	return withUsage(resp)
}

func newGoalRunnerFixture(t *testing.T, mock provider.Provider) goalRunnerFixture {
	t.Helper()
	t.Setenv("CLOUD_HARNESS_CONFIG", "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "h.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	ws := t.TempDir()
	broker := tools.NewBroker(db, db)
	if err := tools.RegisterLocal(broker, ws); err != nil {
		t.Fatal(err)
	}
	m := &agent.Manager{Store: db, Provider: mock, Broker: broker, Workspace: ws, OwnerID: "goal-test", SkipPlanner: true, DisableRepoMap: true, DisableSnapshots: true}
	srv := &Server{Manager: m}
	ses, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return goalRunnerFixture{db: db, mgr: m, srv: srv, ses: ses}
}

func createRunnerGoal(t *testing.T, db *sqlite.DB, sessionID string, maxTurns int64) storage.Goal {
	t.Helper()
	goal, err := db.CreateGoal(context.Background(), storage.Goal{
		ID: domain.NewID("goal_"), SessionID: sessionID, Objective: "finish the durable objective", SuccessCriteria: "evidence is recorded",
		Status: storage.GoalStatusActive, MaxTurns: maxTurns, MaxSeconds: 7200, MaxTokens: 2_000_000,
	})
	if err != nil {
		t.Fatal(err)
	}
	return goal
}

func goalTick(t *testing.T, fx goalRunnerFixture) {
	t.Helper()
	if err := fx.mgr.ReconcileGoals(context.Background(), fx.srv.startGoalTurn); err != nil {
		t.Fatal(err)
	}
}

func waitRunPredicate(t *testing.T, db *sqlite.DB, runID string, ok func(storage.Run) bool) storage.Run {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		run, err := db.GetRun(context.Background(), runID)
		if err == nil && ok(run) {
			return run
		}
		time.Sleep(10 * time.Millisecond)
	}
	run, err := db.GetRun(context.Background(), runID)
	if err != nil {
		t.Fatalf("run never appeared: %v", err)
	}
	t.Fatalf("run did not reach expected state: %+v", run)
	return storage.Run{}
}

func waitTerminalRun(t *testing.T, db *sqlite.DB, runID string) storage.Run {
	t.Helper()
	return waitRunPredicate(t, db, runID, func(run storage.Run) bool { return domain.TerminalRun(run.Status) })
}

func goalRuns(t *testing.T, db *sqlite.DB, sessionID string) []storage.GoalRun {
	t.Helper()
	runs, err := db.ListGoalRuns(context.Background(), sessionID, 100)
	if err != nil {
		t.Fatal(err)
	}
	return runs
}

func currentGoal(t *testing.T, db *sqlite.DB, sessionID string) storage.Goal {
	t.Helper()
	goal, err := db.CurrentGoal(context.Background(), sessionID)
	if err != nil {
		t.Fatal(err)
	}
	return goal
}

func updateGoalToolCall(callID, status, summary, blocker string) domain.ModelResponse {
	body, _ := json.Marshal(map[string]string{"status": status, "summary": summary, "blocker": blocker})
	return toolResponse(callID, agent.GoalToolUpdate, string(body))
}

func TestGoalRunnerContinuesAndCompletes(t *testing.T) {
	mock := &provider.Mock{Responses: []domain.ModelResponse{
		textResponse("first progress"), textResponse("second progress"),
		updateGoalToolCall("goal_complete", "complete", "criterion: evidence is recorded; evidence: tests pass", ""),
		textResponse("done"),
	}}
	fx := newGoalRunnerFixture(t, mock)
	createRunnerGoal(t, fx.db, fx.ses.ID, 20)

	for i := 0; i < 3; i++ {
		goalTick(t, fx)
		runs := goalRuns(t, fx.db, fx.ses.ID)
		if len(runs) != i+1 {
			t.Fatalf("turn %d links %+v", i+1, runs)
		}
		waitTerminalRun(t, fx.db, runs[i].RunID)
	}
	goalTick(t, fx)
	goal := currentGoal(t, fx.db, fx.ses.ID)
	if goal.Status != storage.GoalStatusComplete || goal.TurnsUsed != 3 {
		t.Fatalf("goal = %+v", goal)
	}
	if !strings.Contains(goal.LastVerdict, "criterion:") {
		t.Fatalf("verdict missing evidence: %q", goal.LastVerdict)
	}
	runs := goalRuns(t, fx.db, fx.ses.ID)
	wantTriggers := []string{storage.GoalTriggerStart, storage.GoalTriggerContinue, storage.GoalTriggerContinue}
	for i, want := range wantTriggers {
		if runs[i].Trigger != want || runs[i].Seq != int64(i+1) || !runs[i].Accounted || runs[i].Outcome != string(domain.RunCompleted) {
			t.Fatalf("link %d = %+v", i, runs[i])
		}
		events, err := fx.db.ListEvents(context.Background(), runs[i].RunID, 0)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, event := range events {
			if event.Type == "goal.turn" && strings.Contains(string(event.Payload), `"trigger":"`+want+`"`) {
				found = true
			}
		}
		if !found {
			t.Fatalf("run %d has no goal.turn event", i)
		}
	}
	if len(mock.Requests) == 0 {
		t.Fatal("mock saw no model requests")
	}
	names := map[string]bool{}
	for _, def := range mock.Requests[0].Tools {
		names[def.Name] = true
	}
	if !names[agent.GoalToolGet] || !names[agent.GoalToolUpdate] {
		t.Fatalf("goal tools not offered: %+v", names)
	}
	events, err := fx.db.ListEvents(context.Background(), runs[2].RunID, 0)
	if err != nil {
		t.Fatal(err)
	}
	foundReport := false
	for _, event := range events {
		foundReport = foundReport || event.Type == "goal.report"
	}
	if !foundReport {
		t.Fatal("no goal.report event")
	}
	before := len(goalRuns(t, fx.db, fx.ses.ID))
	goalTick(t, fx)
	if len(goalRuns(t, fx.db, fx.ses.ID)) != before {
		t.Fatal("completed goal started another turn")
	}
}

func TestGoalRunnerTurnLimitUsesExactlyOneWrapUp(t *testing.T) {
	mock := &provider.Mock{Responses: []domain.ModelResponse{textResponse("one"), textResponse("two"), textResponse("wrap up")}}
	fx := newGoalRunnerFixture(t, mock)
	createRunnerGoal(t, fx.db, fx.ses.ID, 2)
	for i := 0; i < 2; i++ {
		goalTick(t, fx)
		runs := goalRuns(t, fx.db, fx.ses.ID)
		waitTerminalRun(t, fx.db, runs[len(runs)-1].RunID)
	}
	goalTick(t, fx) // accounts turn two and reserves the single wrap-up
	runs := goalRuns(t, fx.db, fx.ses.ID)
	if len(runs) != 3 || runs[2].Trigger != storage.GoalTriggerWrapUp {
		t.Fatalf("links after limit: %+v", runs)
	}
	goal := currentGoal(t, fx.db, fx.ses.ID)
	if goal.Status != storage.GoalStatusBudgetLimited || goal.TurnsUsed != 2 {
		t.Fatalf("goal after limit: %+v", goal)
	}
	waitTerminalRun(t, fx.db, runs[2].RunID)
	goalTick(t, fx)
	goalTick(t, fx)
	runs = goalRuns(t, fx.db, fx.ses.ID)
	goal = currentGoal(t, fx.db, fx.ses.ID)
	if len(runs) != 3 || goal.Status != storage.GoalStatusBudgetLimited || goal.TurnsUsed != 2 {
		t.Fatalf("extra wrap-up or counted turn: runs=%+v goal=%+v", runs, goal)
	}
}

func TestGoalRunnerApprovalWaitsAndNeverAutoApproves(t *testing.T) {
	mock := &provider.Mock{Responses: []domain.ModelResponse{
		toolResponse("write_goal_file", "write_file", `{"path":"goal.txt","content":"done"}`), textResponse("wrote file"),
		updateGoalToolCall("goal_complete_after_approval", "complete", "criterion: evidence is recorded; evidence: goal.txt exists", ""), textResponse("complete"),
	}}
	fx := newGoalRunnerFixture(t, mock)
	createRunnerGoal(t, fx.db, fx.ses.ID, 20)
	goalTick(t, fx)
	runs := goalRuns(t, fx.db, fx.ses.ID)
	run := waitRunPredicate(t, fx.db, runs[0].RunID, func(r storage.Run) bool { return r.Status == domain.RunWaiting })
	if run.WaitReason != domain.WaitApproval {
		t.Fatalf("run wait = %+v", run)
	}
	for i := 0; i < 3; i++ {
		goalTick(t, fx)
	}
	if got := len(goalRuns(t, fx.db, fx.ses.ID)); got != 1 {
		t.Fatalf("waiting ticks started runs: %+v", goalRuns(t, fx.db, fx.ses.ID))
	}
	goal := currentGoal(t, fx.db, fx.ses.ID)
	if goal.Status != storage.GoalStatusWaiting || !strings.Contains(goal.PauseReason, "approval") {
		t.Fatalf("goal waiting state: %+v", goal)
	}
	run = waitRunPredicate(t, fx.db, runs[0].RunID, func(r storage.Run) bool { return r.Status == domain.RunWaiting })
	if _, err := fx.mgr.Resume(context.Background(), run.ID, agent.ResumeInput{Decision: "approve"}); err != nil {
		t.Fatal(err)
	}
	waitTerminalRun(t, fx.db, run.ID)
	goalTick(t, fx) // completes first accounting and starts the continuation
	runs = goalRuns(t, fx.db, fx.ses.ID)
	if len(runs) != 2 {
		t.Fatalf("continuation did not start: %+v", runs)
	}
	waitTerminalRun(t, fx.db, runs[1].RunID)
	goalTick(t, fx)
	goal = currentGoal(t, fx.db, fx.ses.ID)
	if goal.Status != storage.GoalStatusComplete {
		t.Fatalf("goal after approval flow: %+v", goal)
	}
}

func TestGoalRunnerBlockerStreakAndFreshResume(t *testing.T) {
	responses := []domain.ModelResponse{}
	for i := 1; i <= 3; i++ {
		responses = append(responses, updateGoalToolCall("blocked_same_"+string(rune('0'+i)), "blocked", "blocked by network", "Network unavailable"), textResponse("blocked"))
	}
	responses = append(responses, textResponse("resumed progress"))
	mock := &provider.Mock{Responses: responses}
	fx := newGoalRunnerFixture(t, mock)
	createRunnerGoal(t, fx.db, fx.ses.ID, 20)
	for i := 0; i < 3; i++ {
		goalTick(t, fx)
		runs := goalRuns(t, fx.db, fx.ses.ID)
		waitTerminalRun(t, fx.db, runs[len(runs)-1].RunID)
		goalTick(t, fx) // account and possibly start the next turn
	}
	goal := currentGoal(t, fx.db, fx.ses.ID)
	if goal.Status != storage.GoalStatusBlocked || goal.BlockerStreak != 3 || goal.LastBlocker != "network unavailable" {
		t.Fatalf("blocked goal: %+v", goal)
	}
	before := len(goalRuns(t, fx.db, fx.ses.ID))
	goalTick(t, fx)
	if len(goalRuns(t, fx.db, fx.ses.ID)) != before {
		t.Fatal("blocked goal started a turn")
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/sessions/"+fx.ses.ID+"/goal/resume", strings.NewReader(`{"version":`+goalJSONNumber(goal.Version)+`}`))
	req.Header.Set("Content-Type", "application/json")
	(&Server{Manager: fx.mgr}).Handler().ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("resume %d %s", rec.Code, rec.Body)
	}
	goal = currentGoal(t, fx.db, fx.ses.ID)
	if goal.BlockerStreak != 0 || goal.Status != storage.GoalStatusActive {
		t.Fatalf("resume did not reset streak: %+v", goal)
	}
}

func goalJSONNumber(v int64) string {
	out, _ := json.Marshal(v)
	return string(out)
}

func TestGoalRunnerCancelPausesAndFailureBlocks(t *testing.T) {
	mock := slowProvider{Provider: &provider.Mock{}, delay: 300 * time.Millisecond}
	fx := newGoalRunnerFixture(t, mock)
	createRunnerGoal(t, fx.db, fx.ses.ID, 20)
	goalTick(t, fx)
	runs := goalRuns(t, fx.db, fx.ses.ID)
	waitRunPredicate(t, fx.db, runs[0].RunID, func(r storage.Run) bool { return r.Status == domain.RunRunning })
	if _, err := fx.mgr.Cancel(context.Background(), runs[0].RunID); err != nil {
		t.Fatal(err)
	}
	goalTick(t, fx)
	goal := currentGoal(t, fx.db, fx.ses.ID)
	if goal.Status != storage.GoalStatusPaused || goal.PauseReason != "user_stop" {
		t.Fatalf("cancelled goal state: %+v", goal)
	}
	before := len(goalRuns(t, fx.db, fx.ses.ID))
	goalTick(t, fx)
	if len(goalRuns(t, fx.db, fx.ses.ID)) != before {
		t.Fatal("paused goal started another turn")
	}
}

func TestGoalRunnerTokenAndTimeCaps(t *testing.T) {
	t.Run("tokens", func(t *testing.T) {
		mock := &provider.Mock{Responses: []domain.ModelResponse{textResponse("uses tokens"), textResponse("wrap")}}
		fx := newGoalRunnerFixture(t, mock)
		goal := createRunnerGoal(t, fx.db, fx.ses.ID, 20)
		goal.MaxTokens = 10000
		goal.TokensUsed = 9990
		if _, err := fx.db.UpdateGoal(context.Background(), goal, goal.Version); err != nil {
			t.Fatal(err)
		}
		goalTick(t, fx)
		runs := goalRuns(t, fx.db, fx.ses.ID)
		waitTerminalRun(t, fx.db, runs[0].RunID)
		goalTick(t, fx)
		goal = currentGoal(t, fx.db, fx.ses.ID)
		runs = goalRuns(t, fx.db, fx.ses.ID)
		if goal.Status != storage.GoalStatusBudgetLimited || len(runs) != 2 || runs[1].Trigger != storage.GoalTriggerWrapUp {
			t.Fatalf("token cap goal=%+v runs=%+v", goal, runs)
		}
	})
	t.Run("time", func(t *testing.T) {
		fx := newGoalRunnerFixture(t, &provider.Mock{})
		goal := createRunnerGoal(t, fx.db, fx.ses.ID, 20)
		goal.MaxSeconds = 60
		if _, err := fx.db.UpdateGoal(context.Background(), goal, goal.Version); err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC()
		run := storage.Run{ID: domain.NewID("run_"), SessionID: fx.ses.ID, WorkspaceID: "w", ProjectID: "p", Status: domain.RunCompleted,
			FinalAnswer: "finished", CreatedAt: now.Add(-61 * time.Second), UpdatedAt: now, Version: 1}
		if err := fx.db.CreateRun(context.Background(), run); err != nil {
			t.Fatal(err)
		}
		goalTick(t, fx)
		goal = currentGoal(t, fx.db, fx.ses.ID)
		runs := goalRuns(t, fx.db, fx.ses.ID)
		if goal.Status != storage.GoalStatusBudgetLimited || goal.SecondsUsed < 61 || len(runs) != 2 || runs[1].Trigger != storage.GoalTriggerWrapUp {
			t.Fatalf("time cap goal=%+v runs=%+v", goal, runs)
		}
	})
}

func TestGoalRunnerUserRunLinkedCountedAndPlanRejected(t *testing.T) {
	mock := &provider.Mock{Responses: []domain.ModelResponse{textResponse("user work"), textResponse("wrap")}}
	fx := newGoalRunnerFixture(t, mock)
	createRunnerGoal(t, fx.db, fx.ses.ID, 1)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/sessions/"+fx.ses.ID+"/runs", strings.NewReader(`{"message":"plan this","plan":true}`))
	req.Header.Set("Content-Type", "application/json")
	(&Server{Manager: fx.mgr}).Handler().ServeHTTP(rec, req)
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "目标进行中") {
		t.Fatalf("plan rejection %d %s", rec.Code, rec.Body)
	}

	userRun, err := fx.mgr.RunMessage(context.Background(), fx.ses.ID, "user work")
	if err != nil || userRun.Status != domain.RunCompleted {
		t.Fatalf("user run %+v %v", userRun, err)
	}
	runs := goalRuns(t, fx.db, fx.ses.ID)
	if len(runs) != 1 || runs[0].Trigger != storage.GoalTriggerUser || runs[0].RunID != userRun.ID {
		t.Fatalf("user link %+v", runs)
	}
	goalTick(t, fx)
	goal := currentGoal(t, fx.db, fx.ses.ID)
	runs = goalRuns(t, fx.db, fx.ses.ID)
	if goal.TurnsUsed != 1 || goal.Status != storage.GoalStatusBudgetLimited || len(runs) != 2 || runs[1].Trigger != storage.GoalTriggerWrapUp {
		t.Fatalf("user accounting goal=%+v runs=%+v", goal, runs)
	}
}

func TestGoalRunnerAccountingIdempotentAndRestartPaused(t *testing.T) {
	mock := &provider.Mock{Responses: []domain.ModelResponse{textResponse("once")}}
	fx := newGoalRunnerFixture(t, mock)
	createRunnerGoal(t, fx.db, fx.ses.ID, 20)
	goalTick(t, fx)
	runs := goalRuns(t, fx.db, fx.ses.ID)
	waitTerminalRun(t, fx.db, runs[0].RunID)
	goalTick(t, fx)
	first := currentGoal(t, fx.db, fx.ses.ID)
	// The first accounting tick also starts the continuation. Pause before it
	// can finish so no additional accounting depends on the mock response stream.
	goal := first
	goal.Status = storage.GoalStatusPaused
	if _, err := fx.db.UpdateGoal(context.Background(), goal, first.Version); err != nil {
		t.Fatal(err)
	}
	goalTick(t, fx)
	after := currentGoal(t, fx.db, fx.ses.ID)
	if after.TurnsUsed != first.TurnsUsed || after.TokensUsed != first.TokensUsed {
		t.Fatalf("double accounting before=%+v after=%+v", first, after)
	}
	if n, err := fx.db.PauseActiveGoals(context.Background(), "server_restart", time.Now()); err != nil || n != 0 {
		t.Fatalf("restart pause n=%d err=%v", n, err)
	}
	before := len(goalRuns(t, fx.db, fx.ses.ID))
	goalTick(t, fx)
	if len(goalRuns(t, fx.db, fx.ses.ID)) != before {
		t.Fatal("paused restart-safe goal started work")
	}
}

func TestGoalRunnerModelCannotPauseResumeOrChangeLimits(t *testing.T) {
	mock := &provider.Mock{Responses: []domain.ModelResponse{
		toolResponse("bad_pause", agent.GoalToolUpdate, `{"status":"paused","summary":"trying to pause"}`), textResponse("finished"),
	}}
	fx := newGoalRunnerFixture(t, mock)
	goal := createRunnerGoal(t, fx.db, fx.ses.ID, 20)
	goalTick(t, fx)
	runs := goalRuns(t, fx.db, fx.ses.ID)
	run := waitTerminalRun(t, fx.db, runs[0].RunID)
	if run.Status != domain.RunCompleted {
		t.Fatalf("run = %+v", run)
	}
	batches, err := fx.db.LoadBatches(context.Background(), run.ID)
	if err != nil || len(batches) == 0 || len(batches[0].Invocations) == 0 {
		t.Fatalf("batches %+v %v", batches, err)
	}
	inv := batches[0].Invocations[0]
	if inv.Result == nil || inv.Result.Error == nil || !strings.Contains(inv.Result.Error.Message, "complete or blocked") {
		t.Fatalf("bad status was not rejected: %+v", inv.Result)
	}
	goalTick(t, fx)
	after := currentGoal(t, fx.db, fx.ses.ID)
	if after.Status != storage.GoalStatusActive || after.MaxTurns != goal.MaxTurns {
		t.Fatalf("model changed control state: %+v", after)
	}
}

func TestGoalRunnerContinuationFreezesCurrentApprovalMode(t *testing.T) {
	mock := &provider.Mock{Responses: []domain.ModelResponse{textResponse("one"), textResponse("two")}}
	fx := newGoalRunnerFixture(t, mock)
	createRunnerGoal(t, fx.db, fx.ses.ID, 20)
	if err := fx.db.SaveSessionPreferences(context.Background(), storage.SessionPreferences{SessionID: fx.ses.ID, ApprovalMode: "workspace-write", ModelID: "default", ReasoningEffort: "default"}); err != nil {
		t.Fatal(err)
	}
	goalTick(t, fx)
	runs := goalRuns(t, fx.db, fx.ses.ID)
	waitTerminalRun(t, fx.db, runs[0].RunID)
	if err := fx.db.SaveSessionPreferences(context.Background(), storage.SessionPreferences{SessionID: fx.ses.ID, ApprovalMode: "ask", ModelID: "default", ReasoningEffort: "default"}); err != nil {
		t.Fatal(err)
	}
	goalTick(t, fx)
	runs = goalRuns(t, fx.db, fx.ses.ID)
	waitTerminalRun(t, fx.db, runs[1].RunID)
	h := (&Server{Manager: fx.mgr}).Handler()
	modes := make([]string, 0, 2)
	for _, link := range runs[:2] {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/v1/runs/"+link.RunID, nil)
		h.ServeHTTP(rec, req)
		var body view
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		modes = append(modes, body.ApprovalMode)
	}
	if modes[0] != "workspace-write" || modes[1] != "ask" {
		t.Fatalf("frozen modes %+v", modes)
	}
}

func TestGoalRunnerWaitsForQueuedFollowUp(t *testing.T) {
	mock := &provider.Mock{Responses: []domain.ModelResponse{
		toolResponse("ask_before_queue", domain.ToolAskUser, `{"question":"continue?"}`), textResponse("initial done"), textResponse("follow-up done"), textResponse("goal done"),
	}}
	fx := newGoalRunnerFixture(t, mock)
	initial, err := fx.mgr.RunMessage(context.Background(), fx.ses.ID, "initial")
	if err != nil || initial.Status != domain.RunWaiting {
		t.Fatalf("initial %+v %v", initial, err)
	}
	if _, err := fx.mgr.SubmitFollowUp(context.Background(), storage.FollowUp{ID: "queued-next", SessionID: fx.ses.ID, RunID: initial.ID, Mode: "next", Content: "queued work"}); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.mgr.Resume(context.Background(), initial.ID, agent.ResumeInput{Answer: "yes"}); err != nil {
		t.Fatal(err)
	}
	waitTerminalRun(t, fx.db, initial.ID)
	createRunnerGoal(t, fx.db, fx.ses.ID, 20)
	goalTick(t, fx)
	if got := len(goalRuns(t, fx.db, fx.ses.ID)); got != 0 {
		t.Fatalf("goal reserved ahead of queued follow-up: %+v", goalRuns(t, fx.db, fx.ses.ID))
	}
	queueCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go fx.srv.RunFollowUpQueue(queueCtx)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		items, _ := fx.db.ListFollowUps(context.Background(), fx.ses.ID)
		if len(items) == 1 && items[0].Status == "dispatched" {
			waitTerminalRun(t, fx.db, items[0].DispatchedRunID)
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	items, _ := fx.db.ListFollowUps(context.Background(), fx.ses.ID)
	if len(items) != 1 || items[0].Status != "dispatched" {
		t.Fatalf("follow-up not dispatched: %+v", items)
	}
	goalTick(t, fx)
	runs := goalRuns(t, fx.db, fx.ses.ID)
	if len(runs) != 2 || runs[0].Trigger != storage.GoalTriggerUser || runs[0].RunID != items[0].DispatchedRunID || runs[1].Trigger != storage.GoalTriggerContinue {
		t.Fatalf("goal/follow-up link order: %+v", runs)
	}
}

type goalFailingProvider struct{}

func (goalFailingProvider) Name() string { return "goal-fail" }
func (goalFailingProvider) Complete(context.Context, provider.Request) (domain.ModelResponse, error) {
	return domain.ModelResponse{}, domain.E(domain.CodeToolError, "model unavailable")
}

func TestGoalRunnerFailedRunBlocksGoal(t *testing.T) {
	fx := newGoalRunnerFixture(t, goalFailingProvider{})
	createRunnerGoal(t, fx.db, fx.ses.ID, 20)
	goalTick(t, fx)
	runs := goalRuns(t, fx.db, fx.ses.ID)
	run := waitTerminalRun(t, fx.db, runs[0].RunID)
	if run.Status != domain.RunFailed {
		t.Fatalf("run = %+v", run)
	}
	goalTick(t, fx)
	goal := currentGoal(t, fx.db, fx.ses.ID)
	if goal.Status != storage.GoalStatusBlocked || goal.LastBlocker == "" {
		t.Fatalf("failed goal = %+v", goal)
	}
	before := len(goalRuns(t, fx.db, fx.ses.ID))
	goalTick(t, fx)
	if len(goalRuns(t, fx.db, fx.ses.ID)) != before {
		t.Fatal("blocked goal started work")
	}
}

func TestGoalRunnerUsesSessionWorkspaceRoot(t *testing.T) {
	mock := &provider.Mock{Responses: []domain.ModelResponse{
		toolResponse("read_marker", "read_file", `{"path":"marker.txt"}`),
		updateGoalToolCall("goal_complete", "complete", "criterion: evidence is recorded; evidence: marker read", ""),
		textResponse("done"),
	}}
	fx := newGoalRunnerFixture(t, mock)
	ctx := context.Background()
	chosen := t.TempDir()
	if err := os.WriteFile(filepath.Join(chosen, "marker.txt"), []byte("session-workspace-marker"), 0o644); err != nil {
		t.Fatal(err)
	}
	ses, err := fx.mgr.CreateSessionInWorkspace(ctx, chosen)
	if err != nil {
		t.Fatal(err)
	}
	createRunnerGoal(t, fx.db, ses.ID, 20)

	goalTick(t, fx)
	runs := goalRuns(t, fx.db, ses.ID)
	if len(runs) != 1 {
		t.Fatalf("links = %+v", runs)
	}
	run := waitTerminalRun(t, fx.db, runs[0].RunID)
	if run.Status != domain.RunCompleted || filepath.Clean(run.WorkspacePath) != filepath.Clean(chosen) {
		t.Fatalf("goal run did not use the session workspace: status=%s workspace=%q want %q", run.Status, run.WorkspacePath, chosen)
	}
	seen := false
	for _, req := range mock.Requests {
		for _, msg := range req.Messages {
			seen = seen || strings.Contains(msg.Content, "session-workspace-marker")
		}
	}
	if !seen {
		t.Fatal("read_file in the goal turn did not resolve inside the session workspace")
	}
	goalTick(t, fx)
	if goal := currentGoal(t, fx.db, ses.ID); goal.Status != storage.GoalStatusComplete {
		t.Fatalf("goal = %+v", goal)
	}
}
