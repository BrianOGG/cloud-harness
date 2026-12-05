package transport

import (
	"context"
	"encoding/json"
	"errors"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/provider"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

type compactionProviderFunc func(context.Context, provider.Request) (domain.ModelResponse, error)

func (f compactionProviderFunc) Name() string { return "compaction-test" }
func (f compactionProviderFunc) Complete(ctx context.Context, req provider.Request) (domain.ModelResponse, error) {
	return f(ctx, req)
}

func compactionText(text string) domain.ModelResponse {
	return domain.ModelResponse{Provider: "compaction-test", Complete: true, Items: []domain.ResponseItem{{
		Ordinal: 0, Kind: domain.ItemText, Text: text,
	}}}
}

func TestCompactionAPIStatusReuseGuardAndConflict(t *testing.T) {
	m, _ := newServer(t)
	m.SkipPlanner = true
	m.DisableAutoCompact = true
	m.Provider = &mockprovider.Mock{Responses: []domain.ModelResponse{compactionText("first answer")}}
	session, err := m.CreateSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.RunMessage(t.Context(), session.ID, "first"); err != nil {
		t.Fatal(err)
	}

	started := make(chan struct{})
	release := make(chan struct{})
	var startedOnce, releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	m.Summarizer = compactionProviderFunc(func(ctx context.Context, _ provider.Request) (domain.ModelResponse, error) {
		startedOnce.Do(func() { close(started) })
		select {
		case <-release:
			return compactionText(`{"confirmed_facts":["fact"],"in_progress":[],"pending":[],"key_files_and_decisions":[]}`), nil
		case <-ctx.Done():
			return domain.ModelResponse{}, ctx.Err()
		}
	})

	const token = "compaction-test-token"
	srv := &Server{Manager: m, Token: token}
	h := srv.Handler()
	request := func(method, path, bearer, origin string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	compactPath := "/v1/sessions/" + session.ID + "/compact"
	if rec := request(http.MethodPost, compactPath, "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing bearer = %d %s", rec.Code, rec.Body)
	}
	if rec := request(http.MethodPost, compactPath, token, "https://evil.example"); rec.Code != http.StatusForbidden {
		t.Fatalf("foreign origin = %d %s", rec.Code, rec.Body)
	}
	rec := request(http.MethodPost, compactPath, token, "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("compact = %d %s", rec.Code, rec.Body)
	}
	var job storage.SummaryJob
	if err := json.Unmarshal(rec.Body.Bytes(), &job); err != nil {
		t.Fatal(err)
	}
	if job.ID == "" || job.SessionID != session.ID || job.Kind != storage.SummaryJobKindCompact || job.Status == storage.SummaryJobDone {
		t.Fatalf("created job = %+v", job)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &fields); err != nil {
		t.Fatal(err)
	}
	wantFields := []string{"id", "session_id", "kind", "status", "attempts", "last_error", "result", "created_at", "updated_at"}
	if len(fields) != len(wantFields) {
		t.Fatalf("response fields = %v", fields)
	}
	for _, field := range wantFields {
		if _, ok := fields[field]; !ok {
			t.Fatalf("response missing %q: %s", field, rec.Body)
		}
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("compaction model was not called")
	}
	reused := request(http.MethodPost, compactPath, token, "")
	if reused.Code != http.StatusAccepted || !strings.Contains(reused.Body.String(), job.ID) {
		t.Fatalf("reuse = %d %s", reused.Code, reused.Body)
	}
	unblock()
	deadline := time.Now().Add(3 * time.Second)
	for {
		rec = request(http.MethodGet, "/v1/compactions/"+job.ID, token, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d %s", rec.Code, rec.Body)
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &job); err != nil {
			t.Fatal(err)
		}
		if job.Status == storage.SummaryJobDone {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("compaction did not finish: %+v", job)
		}
		time.Sleep(time.Millisecond)
	}
	if job.Result == "" || !strings.Contains(job.Result, "fact") {
		t.Fatalf("done job = %+v", job)
	}
	if rec := request(http.MethodGet, "/v1/compactions/missing", token, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("missing compaction = %d %s", rec.Code, rec.Body)
	}

	// A waiting user response is still an active run for compaction purposes.
	m.Summarizer = nil
	m.Provider = &mockprovider.Mock{Responses: []domain.ModelResponse{{
		Provider: "mock", Complete: true, Items: []domain.ResponseItem{{
			Ordinal: 0, Kind: domain.ItemToolCall,
			ToolCall: &domain.ToolCall{ProviderCallID: "ask", Name: domain.ToolAskUser, Arguments: json.RawMessage(`{"question":"continue?"}`)},
		}},
	}}}
	waiting, err := m.RunMessage(t.Context(), session.ID, "second")
	if err != nil || waiting.Status != domain.RunWaiting {
		t.Fatalf("waiting run = %+v, error = %v", waiting, err)
	}
	if rec := request(http.MethodPost, compactPath, token, ""); rec.Code != http.StatusConflict {
		t.Fatalf("active-run compact = %d %s", rec.Code, rec.Body)
	}
	if err := m.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestCompactionAPIValidatesSessionAndHistory(t *testing.T) {
	m, _ := newServer(t)
	h := (&Server{Manager: m}).Handler()
	request := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, nil))
		return rec
	}
	if rec := request("/v1/sessions/missing/compact"); rec.Code != http.StatusNotFound {
		t.Fatalf("missing session = %d %s", rec.Code, rec.Body)
	}
	session, err := m.CreateSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if rec := request("/v1/sessions/" + session.ID + "/compact"); rec.Code != http.StatusBadRequest {
		t.Fatalf("empty history = %d %s", rec.Code, rec.Body)
	}
}

func TestCompactionRetryAPIReschedulesFailedJob(t *testing.T) {
	m, _ := newServer(t)
	m.SkipPlanner = true
	m.DisableAutoCompact = true
	m.Provider = &mockprovider.Mock{Responses: []domain.ModelResponse{compactionText("answer")}}
	session, err := m.CreateSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.RunMessage(t.Context(), session.ID, "question"); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	m.Summarizer = compactionProviderFunc(func(context.Context, provider.Request) (domain.ModelResponse, error) {
		if calls.Add(1) == 1 {
			return domain.ModelResponse{}, errors.New("temporary compaction failure")
		}
		return compactionText(`{"confirmed_facts":["retried"],"in_progress":[],"pending":[],"key_files_and_decisions":[]}`), nil
	})
	h := (&Server{Manager: m}).Handler()
	request := func(method, path string) *httptest.ResponseRecorder {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
		return rec
	}
	rec := request(http.MethodPost, "/v1/sessions/"+session.ID+"/compact")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("compact = %d %s", rec.Code, rec.Body)
	}
	var job storage.SummaryJob
	if err := json.Unmarshal(rec.Body.Bytes(), &job); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for job.Status != storage.SummaryJobFailed {
		rec = request(http.MethodGet, "/v1/compactions/"+job.ID)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d %s", rec.Code, rec.Body)
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &job); err != nil {
			t.Fatal(err)
		}
		if time.Now().After(deadline) {
			t.Fatalf("compaction did not fail: %+v", job)
		}
		time.Sleep(time.Millisecond)
	}
	if job.Attempts != 1 || !strings.Contains(job.LastError, "temporary compaction failure") {
		t.Fatalf("failed job = %+v", job)
	}
	rec = request(http.MethodPost, "/v1/compactions/"+job.ID+"/retry")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("retry = %d %s", rec.Code, rec.Body)
	}
	var retried storage.SummaryJob
	if err := json.Unmarshal(rec.Body.Bytes(), &retried); err != nil {
		t.Fatal(err)
	}
	if retried.ID != job.ID || retried.Status == storage.SummaryJobFailed || retried.Attempts != 1 {
		t.Fatalf("retry response = %+v", retried)
	}
	deadline = time.Now().Add(3 * time.Second)
	for retried.Status != storage.SummaryJobDone {
		rec = request(http.MethodGet, "/v1/compactions/"+job.ID)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d %s", rec.Code, rec.Body)
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &retried); err != nil {
			t.Fatal(err)
		}
		if time.Now().After(deadline) {
			t.Fatalf("retry did not finish: %+v", retried)
		}
		time.Sleep(time.Millisecond)
	}
	if retried.Attempts != 2 || !strings.Contains(retried.Result, "retried") {
		t.Fatalf("retried job = %+v", retried)
	}
	if rec := request(http.MethodPost, "/v1/compactions/"+job.ID+"/retry"); rec.Code != http.StatusConflict {
		t.Fatalf("retry done job = %d %s", rec.Code, rec.Body)
	}
	if err := m.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
}
