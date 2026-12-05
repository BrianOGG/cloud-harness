package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/config"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/provider"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func waitSummaryJob(t *testing.T, store storage.Store, id string, want string) storage.SummaryJob {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		job, err := store.GetSummaryJob(t.Context(), id)
		if err == nil && job.Status == want {
			return job
		}
		time.Sleep(time.Millisecond)
	}
	job, err := store.GetSummaryJob(t.Context(), id)
	t.Fatalf("job %s did not reach %s: %+v, %v", id, want, job, err)
	return storage.SummaryJob{}
}

func TestSlowSummarizerDoesNotBlockFinalAnswer(t *testing.T) {
	m, db, _ := testManager(t, &provider.Mock{Responses: []domain.ModelResponse{textOnly("visible answer")}})
	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	m.Summarizer = providerFunc(func(context.Context, provider.Request) (domain.ModelResponse, error) {
		close(started)
		<-release
		return textOnly(`{"turn_summary":"background summary","memory_delta":[]}`), nil
	})
	session, err := m.CreateSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		run storage.Run
		err error
	}
	done := make(chan result, 1)
	go func() {
		run, err := m.RunMessage(t.Context(), session.ID, "question")
		done <- result{run: run, err: err}
	}()
	var finished storage.Run
	select {
	case got := <-done:
		if got.err != nil || got.run.Status != domain.RunCompleted || got.run.FinalAnswer != "visible answer" {
			t.Fatalf("run = %+v, error = %v", got.run, got.err)
		}
		finished = got.run
	case <-time.After(time.Second):
		unblock()
		t.Fatal("final answer waited for the slow summarizer")
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		unblock()
		t.Fatal("summarizer was not scheduled")
	}
	jobs, err := db.ListOpenSummaryJobs(t.Context(), session.ID)
	if err != nil || len(jobs) != 1 || jobs[0].Status != storage.SummaryJobRunning {
		t.Fatalf("summary jobs = %+v, error = %v", jobs, err)
	}
	unblock()
	job := waitSummaryJob(t, db, jobs[0].ID, storage.SummaryJobDone)
	if job.Result != "background summary" || job.Attempts != 1 {
		t.Fatalf("completed job = %+v", job)
	}
	if summary, err := db.GetTurnSummary(t.Context(), finished.TurnID); err != nil || summary != "background summary" {
		t.Fatalf("turn summary = %q, error = %v", summary, err)
	}
	if err := m.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestShutdownCancelsAndWaitsForSummaryBeforeStoreCloses(t *testing.T) {
	m, db, _ := testManager(t, &provider.Mock{Responses: []domain.ModelResponse{textOnly("answer")}})
	started := make(chan struct{})
	returned := make(chan struct{})
	m.Summarizer = providerFunc(func(ctx context.Context, _ provider.Request) (domain.ModelResponse, error) {
		close(started)
		<-ctx.Done()
		close(returned)
		return domain.ModelResponse{}, ctx.Err()
	})
	session, err := m.CreateSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.RunMessage(t.Context(), session.ID, "question"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("summarizer was not scheduled")
	}
	jobs, err := db.ListOpenSummaryJobs(t.Context(), session.ID)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("jobs = %+v, error = %v", jobs, err)
	}
	scoped, err := m.scopedWorkspaceManager(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	if scoped.PrepareIdleShutdown() {
		t.Fatal("idle shutdown accepted a manager with an active summary")
	}
	shutdownCtx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := scoped.Shutdown(shutdownCtx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-returned:
	default:
		t.Fatal("Shutdown returned before the summarizer unwound")
	}
	job, err := db.GetSummaryJob(t.Context(), jobs[0].ID)
	if err != nil || job.Status != storage.SummaryJobFailed || job.Attempts != 1 {
		t.Fatalf("job after shutdown = %+v, error = %v", job, err)
	}
}

func TestFailedSummaryRetriesOnNextRun(t *testing.T) {
	m, db, _ := testManager(t, &provider.Mock{Responses: []domain.ModelResponse{textOnly("first answer"), textOnly("second answer")}})
	var calls atomic.Int32
	m.Summarizer = providerFunc(func(context.Context, provider.Request) (domain.ModelResponse, error) {
		if calls.Add(1) == 1 {
			return domain.ModelResponse{}, errors.New("temporary summary failure")
		}
		return textOnly(`{"turn_summary":"retried summary","memory_delta":[]}`), nil
	})
	session, err := m.CreateSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	first, err := m.RunMessage(t.Context(), session.ID, "first")
	if err != nil {
		t.Fatal(err)
	}
	jobs, err := db.ListOpenSummaryJobs(t.Context(), session.ID)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("jobs = %+v, error = %v", jobs, err)
	}
	failed := waitSummaryJob(t, db, jobs[0].ID, storage.SummaryJobFailed)
	if failed.Attempts != 1 || !strings.Contains(failed.LastError, "temporary summary failure") {
		t.Fatalf("failed job = %+v", failed)
	}
	if _, err := m.RunMessage(t.Context(), session.ID, "second"); err != nil {
		t.Fatal(err)
	}
	retried := waitSummaryJob(t, db, failed.ID, storage.SummaryJobDone)
	if retried.Attempts != 2 || retried.Result != "retried summary" {
		t.Fatalf("retried job = %+v", retried)
	}
	if summary, err := db.GetTurnSummary(t.Context(), first.TurnID); err != nil || summary != "retried summary" {
		t.Fatalf("first turn summary = %q, error = %v", summary, err)
	}
	if err := m.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestAutoCompactionUsesOnePersistentJobAtConfiguredThreshold(t *testing.T) {
	finish := func(answer string) domain.ModelResponse {
		args, _ := json.Marshal(map[string]any{"final_answer": answer, "turn_summary": answer})
		return domain.ModelResponse{Provider: "mock", Complete: true, Items: []domain.ResponseItem{{
			Ordinal: 0, Kind: domain.ItemToolCall,
			ToolCall: &domain.ToolCall{ProviderCallID: "finish", Name: domain.ToolFinishTurn, Arguments: args},
		}}}
	}
	m, db, _ := testManager(t, &provider.Mock{Responses: []domain.ModelResponse{finish("one"), finish("two"), finish("three")}})
	m.ModelRouting = &config.ModelRouting{}
	m.AutoCompactTurns = 2
	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	m.Summarizer = providerFunc(func(context.Context, provider.Request) (domain.ModelResponse, error) {
		close(started)
		<-release
		return textOnly(`{"confirmed_facts":["fact"],"in_progress":[],"pending":[],"key_files_and_decisions":[]}`), nil
	})
	session, err := m.CreateSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, message := range []string{"one", "two"} {
		if _, err := m.RunMessage(t.Context(), session.ID, message); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		unblock()
		t.Fatal("automatic compaction was not scheduled")
	}
	jobs, err := db.ListOpenSummaryJobs(t.Context(), session.ID)
	if err != nil || len(jobs) != 1 || jobs[0].Kind != storage.SummaryJobKindCompact {
		t.Fatalf("open jobs = %+v, error = %v", jobs, err)
	}
	compactionID := jobs[0].ID
	if _, err := m.RunMessage(t.Context(), session.ID, "three"); err != nil {
		t.Fatal(err)
	}
	jobs, err = db.ListOpenSummaryJobs(t.Context(), session.ID)
	if err != nil || len(jobs) != 1 || jobs[0].ID != compactionID || jobs[0].Kind != storage.SummaryJobKindCompact {
		t.Fatalf("duplicate open compaction = %+v, error = %v", jobs, err)
	}
	unblock()
	job := waitSummaryJob(t, db, compactionID, storage.SummaryJobDone)
	if job.Result == "" {
		t.Fatalf("compaction result is empty: %+v", job)
	}
	if err := m.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestAutoCompactionSkipsMockWithoutSummarizer(t *testing.T) {
	m, db, _ := testManager(t, &provider.Mock{Responses: []domain.ModelResponse{textOnly("one"), textOnly("two")}})
	m.AutoCompactTurns = 1
	session, err := m.CreateSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, message := range []string{"one", "two"} {
		if _, err := m.RunMessage(t.Context(), session.ID, message); err != nil {
			t.Fatal(err)
		}
	}
	jobs, err := db.ListOpenSummaryJobs(t.Context(), session.ID)
	if err != nil || len(jobs) != 0 {
		t.Fatalf("mock auto compaction left open jobs: %+v, %v", jobs, err)
	}
}

func TestRunningTurnSummaryRecoversOnNextRun(t *testing.T) {
	m, db, _ := testManager(t, &provider.Mock{Responses: []domain.ModelResponse{textOnly("first"), textOnly("second")}})
	session, err := m.CreateSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	first, err := m.RunMessage(t.Context(), session.ID, "first")
	if err != nil {
		t.Fatal(err)
	}
	now := m.now()
	stale := storage.SummaryJob{
		ID: "sumjob_stale", SessionID: session.ID, TurnID: first.TurnID, RunID: first.ID,
		Kind: storage.SummaryJobKindTurn, Status: storage.SummaryJobRunning, Attempts: 1,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := db.SaveSummaryJob(t.Context(), stale); err != nil {
		t.Fatal(err)
	}
	m.Summarizer = providerFunc(func(context.Context, provider.Request) (domain.ModelResponse, error) {
		return textOnly(`{"turn_summary":"recovered","memory_delta":[]}`), nil
	})
	if _, err := m.RunMessage(t.Context(), session.ID, "second"); err != nil {
		t.Fatal(err)
	}
	job := waitSummaryJob(t, db, stale.ID, storage.SummaryJobDone)
	if job.Attempts != 2 || job.Result != "recovered" {
		t.Fatalf("recovered job = %+v", job)
	}
	if err := m.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestRunningCompactionRecoversAfterNextRunFinishes(t *testing.T) {
	m, db, _ := testManager(t, &provider.Mock{Responses: []domain.ModelResponse{textOnly("first"), textOnly("second")}})
	m.ModelRouting = &config.ModelRouting{}
	m.DisableAutoCompact = true
	session, err := m.CreateSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	first, err := m.RunMessage(t.Context(), session.ID, "first")
	if err != nil {
		t.Fatal(err)
	}
	now := m.now()
	stale := storage.SummaryJob{
		ID: "cmpjob_stale", SessionID: session.ID, TurnID: first.TurnID, RunID: first.ID,
		Kind: storage.SummaryJobKindCompact, Status: storage.SummaryJobRunning, Attempts: 1,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := db.SaveSummaryJob(t.Context(), stale); err != nil {
		t.Fatal(err)
	}
	m.Summarizer = providerFunc(func(_ context.Context, req provider.Request) (domain.ModelResponse, error) {
		for _, message := range req.Messages {
			if message.Role == "system" && strings.Contains(message.Content, "compact session memory") {
				return textOnly(`{"confirmed_facts":["recovered compaction"],"in_progress":[],"pending":[],"key_files_and_decisions":[]}`), nil
			}
		}
		return textOnly(`{"turn_summary":"second summary","memory_delta":[]}`), nil
	})
	if _, err := m.RunMessage(t.Context(), session.ID, "second"); err != nil {
		t.Fatal(err)
	}
	job := waitSummaryJob(t, db, stale.ID, storage.SummaryJobDone)
	if job.Attempts != 2 || !strings.Contains(job.Result, "recovered compaction") {
		t.Fatalf("recovered compaction = %+v", job)
	}
	if err := m.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestCompactionRejectsActiveRunEvenWhenJobStartedEarlier(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	m, _, _ := testManager(t, &provider.Mock{})
	m.Provider = providerFunc(func(ctx context.Context, _ provider.Request) (domain.ModelResponse, error) {
		close(started)
		select {
		case <-release:
			return textOnly("answer"), nil
		case <-ctx.Done():
			return domain.ModelResponse{}, ctx.Err()
		}
	})
	session, err := m.CreateSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := m.RunMessage(t.Context(), session.ID, "active")
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("run did not start")
	}
	if _, err := m.CompactSession(t.Context(), session.ID); !domain.IsCode(err, domain.CodeConflict) {
		t.Fatalf("compact during active run error = %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := m.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestCompactionRedactsSummaryBeforeSavingMemory(t *testing.T) {
	const secret = "sk-1234567890abcdefghij123456"
	m, db, _ := testManager(t, &provider.Mock{Responses: []domain.ModelResponse{textOnly("answer")}})
	session, err := m.CreateSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.RunMessage(t.Context(), session.ID, "question"); err != nil {
		t.Fatal(err)
	}
	m.Provider = &provider.Mock{Responses: []domain.ModelResponse{textOnly("compacted " + secret)}}
	summary, err := m.CompactSession(t.Context(), session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(summary, secret) || !strings.Contains(summary, "[REDACTED]") {
		t.Fatalf("compaction summary = %q", summary)
	}
	memory, _, err := db.LatestMemory(t.Context(), session.ID)
	if err != nil || strings.Contains(memory, secret) || !strings.Contains(memory, "[REDACTED]") {
		t.Fatalf("compaction memory = %q, error = %v", memory, err)
	}
}

func TestSummaryAndHistoryPersistenceRedactSeededSecrets(t *testing.T) {
	const secret = "sk-1234567890abcdefghij123456"
	args, _ := json.Marshal(map[string]any{
		"final_answer": "answer with " + secret,
		"turn_summary": "summary with " + secret,
		"memory_delta": []map[string]string{{"op": "ADD", "section": "facts", "text": "api_key=" + secret}},
		"source_refs":  []string{"e1"},
	})
	response := domain.ModelResponse{Provider: "mock", Complete: true, Items: []domain.ResponseItem{{
		Ordinal: 0, Kind: domain.ItemToolCall,
		ToolCall: &domain.ToolCall{ProviderCallID: "finish", Name: domain.ToolFinishTurn, Arguments: args},
	}}}
	m, db, _ := testManager(t, &provider.Mock{Responses: []domain.ModelResponse{response}})
	session, err := m.CreateSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	run, err := m.RunMessage(t.Context(), session.ID, "user supplied "+secret)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(run.FinalAnswer, secret) {
		t.Fatal("test no longer exercised an unredacted raw answer")
	}
	summary, err := db.GetTurnSummary(t.Context(), run.TurnID)
	if err != nil || strings.Contains(summary, secret) || !strings.Contains(summary, "[REDACTED]") {
		t.Fatalf("turn summary = %q, error = %v", summary, err)
	}
	for _, id := range []string{run.TurnID, "ans_" + run.TurnID} {
		doc, err := db.GetHistory(t.Context(), id)
		if err != nil || strings.Contains(doc.RawText, secret) || !strings.Contains(doc.RawText, "[REDACTED]") {
			t.Fatalf("history %s = %+v, error = %v", id, doc, err)
		}
	}
	memory, _, err := db.LatestMemory(t.Context(), session.ID)
	if err != nil || strings.Contains(memory, secret) || !strings.Contains(memory, "[REDACTED]") {
		t.Fatalf("memory = %q, error = %v", memory, err)
	}
}
