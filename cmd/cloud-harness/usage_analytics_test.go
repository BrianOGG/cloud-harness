package main

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/config"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/internal/storage/sqlite"
	"github.com/BrianOGG/cloud-harness/internal/transport"
)

func TestProviderNamesByModel(t *testing.T) {
	store := config.CustomProviderStore{Directory: t.TempDir()}
	for _, p := range []config.CustomProvider{
		{ID: "stepfun", Name: "StepFun", BaseURL: "https://stepfun.example/v1", Model: "step-5", APIKey: "key-a", Models: []string{"step-5"}},
		{ID: "other", Name: "Other", BaseURL: "https://other.example/v1", Model: "shared", APIKey: "key-b", Models: []string{"shared"}},
		{ID: "third", Name: "Third", BaseURL: "https://third.example/v1", Model: "shared", APIKey: "key-c", Models: []string{"shared"}},
	} {
		if _, err := store.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	names := providerNamesByModel(store)
	if names["step-5"] != "StepFun" {
		t.Fatalf("step-5 provider name = %q", names["step-5"])
	}
	if _, ok := names["shared"]; ok {
		t.Fatal("ambiguous model provider name should be omitted")
	}
}

func TestBuildUsageAnalyticsTimezoneStreaksAndModelFilter(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	records := []sqlite.UsageRecord{
		// 2026-11-30 10:00 UTC -> 2026-11-30 18:00 +08:00 (Day 1 of 2-day earlier streak)
		{
			ID: "r1", Provider: "openai", CreatedAt: time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC),
			Usage: domain.Usage{Model: "gpt-5", InputTokens: 1000, OutputTokens: 200, CachedInputTokens: 500, CacheReported: true, LatencyMS: 2000, CostUSD: 0.01, CostKnown: true},
		},
		// 2026-12-01 09:00 UTC -> 2026-12-01 17:00 +08:00 (Day 2)
		{
			ID: "r2", Provider: "openai", CreatedAt: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC),
			Usage: domain.Usage{Model: "gpt-5", InputTokens: 2000, OutputTokens: 400, CachedInputTokens: 1000, CacheReported: true, LatencyMS: 4000, CostUSD: 0.02, CostKnown: true},
		},
		// 2026-12-02 18:30 UTC -> 2026-12-03 02:30 +08:00 (Crosses UTC midnight into 12-03 in UTC+8!)
		{
			ID: "r3", Provider: "openai", CreatedAt: time.Date(2026, 12, 2, 18, 30, 0, 0, time.UTC),
			Usage: domain.Usage{Model: "step-5", InputTokens: 5000, OutputTokens: 1000, CachedInputTokens: 2500, CacheReported: true, LatencyMS: 10000},
		},
	}

	localNow := now.In(time.FixedZone("client", 480*60))
	start, _ := usageStart(localNow, "", 30)
	got := buildUsageAnalytics(records, start, localNow, "", false)
	if got.EndDate != "2026-12-03" || got.Days != 30 {
		t.Fatalf("range=%s..%s days=%d", got.StartDate, got.EndDate, got.Days)
	}
	if got.Summary.TotalTokens != 9600 || got.Summary.ModelCalls != 3 || got.Summary.ActiveDays != 3 {
		t.Fatalf("summary=%+v", got.Summary)
	}
	if got.Summary.PeakDay != "2026-12-03" || got.Summary.PeakDayTokens != 6000 {
		t.Fatalf("peak day=%s tokens=%d", got.Summary.PeakDay, got.Summary.PeakDayTokens)
	}
	if got.Summary.LongestStreak != 2 || got.Summary.CurrentStreak != 1 {
		t.Fatalf("streaks longest=%d current=%d", got.Summary.LongestStreak, got.Summary.CurrentStreak)
	}
	if got.Summary.CacheHitRate == nil || math.Abs(*got.Summary.CacheHitRate-0.5) > 0.001 {
		t.Fatalf("cache hit rate=%v, want 0.5", got.Summary.CacheHitRate)
	}
	if got.Summary.AvgOutputTokPerSec == nil || math.Abs(*got.Summary.AvgOutputTokPerSec-100.0) > 0.01 {
		t.Fatalf("avg speed=%v, want 100 tok/s", got.Summary.AvgOutputTokPerSec)
	}
	if got.Summary.EstimatedCostUSD != nil {
		t.Fatalf("expected nil cost when step-5 has unknown cost, got %v", *got.Summary.EstimatedCostUSD)
	}
	if len(got.ByModel) != 2 || got.ByModel[0].Model != "step-5" || got.ByModel[1].Model != "gpt-5" {
		t.Fatalf("by_model order=%+v", got.ByModel)
	}

	// Filtering to gpt-5 narrows summary + daily while retaining full by_model catalog.
	filtered := buildUsageAnalytics(records, start, localNow, "gpt-5", false)
	if filtered.Summary.TotalTokens != 3600 || filtered.Summary.ModelCalls != 2 || len(filtered.Daily) != 2 {
		t.Fatalf("filtered summary=%+v daily=%+v", filtered.Summary, filtered.Daily)
	}
	if filtered.Summary.EstimatedCostUSD == nil || math.Abs(*filtered.Summary.EstimatedCostUSD-0.03) > 1e-6 {
		t.Fatalf("filtered cost=%v, want 0.03", filtered.Summary.EstimatedCostUSD)
	}
	if len(filtered.ByModel) != 2 || len(filtered.AvailableModels) != 2 {
		t.Fatalf("filtered should retain full model list: %+v", filtered.ByModel)
	}
}

func TestUsageEndpointHTTPAuthValidationAndReadOnlySQLite(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "usage-http.db")
	db, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	if err := db.CreateSession(ctx, storage.Session{ID: "ses_u", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateRun(ctx, storage.Run{
		ID: "run_u", SessionID: "ses_u", Status: domain.RunCompleted, Budget: domain.DefaultBudget(), Version: 1,
		CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveModelResponse(ctx, storage.StoredResponse{
		ID: "rsp_u1", RunID: "run_u", Provider: "openai", Complete: true, Action: domain.ActionAnswer, CreatedAt: now,
		Usage: domain.Usage{Model: "step-5", InputTokens: 4000, OutputTokens: 800, CachedInputTokens: 2000, CacheReported: true, LatencyMS: 8000},
	}); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	const token = "usage-http-test-token-123456"
	diag := serveDiagnostics{cfg: config.Config{DBPath: dbPath}}
	h := (&transport.Server{Usage: diag.usage, Token: token}).Handler()
	do := func(path, auth string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	if rec := do("/v1/usage", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status=%d", rec.Code)
	}
	if rec := do("/v1/usage?days=999", token); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid days status=%d", rec.Code)
	}
	rec := do("/v1/usage?days=90&tz_offset=480", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("usage status=%d body=%s", rec.Code, rec.Body.String())
	}
	var body usageAnalyticsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Days != 90 || body.Summary.TotalTokens != 4800 || len(body.Daily) != 1 || len(body.ByModel) != 1 || body.ByModel[0].Model != "step-5" {
		t.Fatalf("unexpected usage response: %+v", body)
	}
}

func TestUsageSkippedMidnight(t *testing.T) {
	loc, err := time.LoadLocation("America/Havana")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 3, 8, 23, 45, 0, 0, loc)
	start, ok := usageStart(now, "day", 0)
	if !ok || start.Format("2006-01-02 15:04") != "2026-03-08 01:00" {
		t.Fatalf("start = %v", start)
	}
	records := []sqlite.UsageRecord{{CreatedAt: start.Add(-time.Minute)}, {CreatedAt: start}, {CreatedAt: now}}
	got := buildUsageAnalytics(records, start, now, "", true)
	if got.Days != 1 || got.Summary.ModelCalls != 2 || got.Hourly[1].ModelCalls != 1 || got.Hourly[23].ModelCalls != 1 {
		t.Fatalf("daily report = %+v", got)
	}
	start, _ = usageStart(now, "week", 0)
	got = buildUsageAnalytics(records, start, now, "", false)
	if got.Days != 7 || got.Summary.CurrentStreak != 2 {
		t.Fatalf("weekly report = %+v", got)
	}
}

func TestUsageCalendarPeriods(t *testing.T) {
	now := time.Date(2026, 12, 3, 14, 0, 0, 0, time.FixedZone("client", 8*3600))
	var records []sqlite.UsageRecord
	for _, at := range []time.Time{now.AddDate(-2, 0, 0), now.AddDate(0, 0, -3), now.AddDate(0, 0, -2), now.Add(-14 * time.Hour)} {
		records = append(records, sqlite.UsageRecord{CreatedAt: at.UTC(), Usage: domain.Usage{InputTokens: 3, OutputTokens: 2}})
	}
	for _, tc := range []struct {
		period, first string
		calls         int
	}{
		{"day", "2026-12-03", 1}, {"week", "2026-11-30", 3}, {"month", "2026-12-01", 2}, {"all", "2024-12-03", 4},
	} {
		start, ok := usageStart(now, tc.period, 0)
		got := buildUsageAnalytics(records, start, now, "", tc.period == "day")
		if !ok || got.StartDate != tc.first || got.Summary.ModelCalls != tc.calls {
			t.Fatalf("%s: start=%s calls=%d", tc.period, got.StartDate, got.Summary.ModelCalls)
		}
		if tc.period == "day" && (len(got.Hourly) != 24 || got.Hourly[0].TotalTokens != 5 || got.Hourly[0].ModelCalls != 1) {
			t.Fatalf("hours = %+v", got.Hourly)
		}
	}
}

func TestUsageThroughputExcludesCallsWithoutLatency(t *testing.T) {
	b := newUsageBucket()
	b.add(sqlite.UsageRecord{Usage: domain.Usage{OutputTokens: 100, LatencyMS: 2000}}, "model")
	b.add(sqlite.UsageRecord{Usage: domain.Usage{OutputTokens: 100}}, "model")
	rate := b.tokPerSecPtr()
	if rate == nil || *rate != 50 || b.outputTokens != 200 {
		t.Fatalf("rate=%v all output=%d", rate, b.outputTokens)
	}
	unknown := newUsageBucket()
	unknown.add(sqlite.UsageRecord{Usage: domain.Usage{OutputTokens: 100}}, "model")
	if rate := unknown.tokPerSecPtr(); rate != nil {
		t.Fatalf("expected unmeasured throughput, got %v", *rate)
	}
}
