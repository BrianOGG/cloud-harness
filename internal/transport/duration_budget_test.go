package transport

import (
	"context"
	"encoding/json"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/agent"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/provider"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

type durationHTTPProvider struct {
	*mockprovider.Mock
	after func(int)
}

func (p *durationHTTPProvider) Complete(ctx context.Context, req provider.Request) (domain.ModelResponse, error) {
	resp, err := p.Mock.Complete(ctx, req)
	if p.after != nil {
		p.after(len(p.Mock.Requests))
	}
	return resp, err
}

func newDurationHTTPWait(t *testing.T) (*agent.Manager, http.Handler, *mockprovider.Mock, *time.Time, storage.Run) {
	t.Helper()
	m, h := newServer(t)
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	m.Now = func() time.Time { return now }
	m.SkipPlanner = true
	m.LeaseFor = time.Hour
	m.UseBudget = true
	m.InitialBudget = domain.DefaultBudget()
	m.InitialBudget.MaxDurationSec = 10
	mock := &mockprovider.Mock{Responses: []domain.ModelResponse{
		{Provider: "mock", Complete: true, Items: []domain.ResponseItem{{
			Ordinal: 0, Kind: domain.ItemToolCall,
			ToolCall: &domain.ToolCall{ProviderCallID: "blocked", Name: "retrieve_history", Arguments: json.RawMessage(`{"query":"anything"}`)},
		}}},
		{Provider: "mock", Complete: true, Items: []domain.ResponseItem{{Ordinal: 0, Kind: domain.ItemText, Text: "resumed"}}},
	}}
	m.Provider = &durationHTTPProvider{Mock: mock, after: func(call int) {
		if call == 1 {
			now = now.Add(11 * time.Second)
		}
	}}
	ses, err := m.CreateSession(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	run, err := m.RunMessage(context.Background(), ses.ID, "duration wait")
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != domain.RunWaiting || run.WaitReason != domain.WaitBudget {
		t.Fatalf("initial run = %+v", run)
	}
	return m, h, mock, &now, run
}

func TestDurationWaitJSONAndBudgetRouteExtension(t *testing.T) {
	m, h, mock, _, run := newDurationHTTPWait(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/runs/"+run.ID, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("get run: %d %s", rec.Code, rec.Body)
	}
	var waiting view
	if err := json.Unmarshal(rec.Body.Bytes(), &waiting); err != nil {
		t.Fatal(err)
	}
	if waiting.WaitReason != domain.WaitBudget || waiting.WaitKind != domain.LimitDuration || waiting.LimitKind != domain.LimitDuration ||
		waiting.Budget.MaxDurationSec != 10 || waiting.Error == nil || waiting.Error.LimitKind != domain.LimitDuration {
		t.Fatalf("duration wait JSON = %s", rec.Body)
	}
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/runs/"+run.ID+"/budget?wait=1", strings.NewReader(`{"extra_duration_seconds":5}`))
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("budget extension: %d %s", rec.Code, rec.Body)
	}
	var resumed view
	if err := json.Unmarshal(rec.Body.Bytes(), &resumed); err != nil {
		t.Fatal(err)
	}
	if resumed.ID != run.ID || resumed.Status != domain.RunCompleted || resumed.Budget.MaxDurationSec != 15 || resumed.Budget.UsedModelCalls != 2 || len(mock.Requests) != 2 {
		t.Fatalf("resumed = %+v requests=%d", resumed, len(mock.Requests))
	}
	stored, err := m.Store.GetRun(context.Background(), run.ID)
	if err != nil || stored.Budget.MaxDurationSec != 15 {
		t.Fatalf("stored budget = %+v %v", stored, err)
	}
}

func TestResponsesRouteAcceptsDurationOnlyExtension(t *testing.T) {
	_, h, mock, _, run := newDurationHTTPWait(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/runs/"+run.ID+"/responses?wait=1", strings.NewReader(`{"extra_duration_seconds":5}`))
	req.Header.Set("Content-Type", "application/json")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("responses extension: %d %s", rec.Code, rec.Body)
	}
	var resumed view
	if err := json.Unmarshal(rec.Body.Bytes(), &resumed); err != nil {
		t.Fatal(err)
	}
	if resumed.ID != run.ID || resumed.Status != domain.RunCompleted || resumed.Budget.MaxDurationSec != 15 || resumed.Budget.UsedModelCalls != 2 || len(mock.Requests) != 2 {
		t.Fatalf("resumed = %+v requests=%d", resumed, len(mock.Requests))
	}
}
