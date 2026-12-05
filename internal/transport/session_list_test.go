package transport

import (
	"context"
	"encoding/json"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/agent"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/internal/storage/sqlite"
)

func TestListSessionsAggregatesAndSorts(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	base := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	createTestSession(t, db, "ses_empty", base.Add(-time.Hour), base.Add(-time.Hour))
	createTestSession(t, db, "ses_two", base.Add(-time.Hour), base.Add(-20*time.Minute))
	createTestSession(t, db, "ses_mixed", base.Add(-time.Hour), base)
	firstInput := strings.Repeat("题", 81)
	for i, input := range []string{firstInput, "later turn"} {
		if err := db.CreateTurn(ctx, storage.Turn{ID: strconv.Itoa(i), SessionID: "ses_mixed",
			UserInput: input, CreatedAt: base.Add(time.Duration(i) * time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}

	createTestRun(t, db, "run_two_old", "ses_two", domain.RunRunning, base.Add(-10*time.Minute))
	createTestRun(t, db, "run_two_latest", "ses_two", domain.RunFailed, base.Add(-5*time.Minute))
	createTestRun(t, db, "run_mixed_waiting", "ses_mixed", domain.RunWaiting, base.Add(-4*time.Minute))
	createTestRun(t, db, "run_mixed_completed", "ses_mixed", domain.RunCompleted, base.Add(-2*time.Minute))

	m := &agent.Manager{Store: db, Provider: &mockprovider.Mock{}, OwnerID: "api"}
	h := (&Server{Manager: m}).Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/sessions", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list sessions %d: %s", rec.Code, rec.Body)
	}
	var got []sessionView
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode sessions: %v (%s)", err, rec.Body)
	}
	if len(got) != 3 {
		t.Fatalf("got %d sessions: %+v", len(got), got)
	}
	if got[0].Title != strings.Repeat("题", 80) || got[2].Title != "" {
		t.Fatalf("expected the first persisted input, truncated on a codepoint boundary: %+v", got)
	}
	if got[0].ID != "ses_mixed" || got[1].ID != "ses_two" || got[2].ID != "ses_empty" {
		t.Fatalf("sessions not sorted by updated_at descending: %+v", got)
	}
	if got[0].RunCount != 2 || got[0].LatestRunStatus != domain.RunCompleted || got[0].LatestRunAt == nil || !got[0].LatestRunAt.Equal(base.Add(-2*time.Minute)) {
		t.Fatalf("incorrect mixed session aggregate: %+v", got[0])
	}
	if got[1].RunCount != 2 || got[1].LatestRunStatus != domain.RunFailed || got[1].LatestRunAt == nil || !got[1].LatestRunAt.Equal(base.Add(-5*time.Minute)) {
		t.Fatalf("incorrect two-run aggregate: %+v", got[1])
	}
	if got[2].RunCount != 0 || got[2].LatestRunStatus != "" || got[2].LatestRunAt != nil {
		t.Fatalf("incorrect empty session aggregate: %+v", got[2])
	}
	var wireSessions []map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &wireSessions); err != nil {
		t.Fatal(err)
	}
	if _, ok := wireSessions[2]["latest_run_status"]; ok {
		t.Fatalf("empty session should omit latest_run_status: %s", rec.Body)
	}
	if _, ok := wireSessions[2]["latest_run_at"]; ok {
		t.Fatalf("empty session should omit latest_run_at: %s", rec.Body)
	}
}

func TestListSessionsEmptyReturnsArray(t *testing.T) {
	_, h := newServer(t)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/sessions", nil))
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("empty sessions response = %d %q, want 200 []", rec.Code, rec.Body.String())
	}
}

func TestListSessionRunsUsesRunViewAndIsolatesSessions(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "runs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	base := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	createTestSession(t, db, "ses_target", base, base)
	createTestSession(t, db, "ses_other", base, base)
	first := createTestRun(t, db, "run_target_1", "ses_target", domain.RunCompleted, base.Add(time.Minute))
	second := createTestRun(t, db, "run_target_2", "ses_target", domain.RunFailed, base.Add(2*time.Minute))
	createTestRun(t, db, "run_foreign", "ses_other", domain.RunCompleted, base.Add(90*time.Second))

	m := &agent.Manager{Store: db, Provider: &mockprovider.Mock{}, OwnerID: "api"}
	h := (&Server{Manager: m}).Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/sessions/ses_target/runs", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list runs %d: %s", rec.Code, rec.Body)
	}
	var got []view
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode runs: %v (%s)", err, rec.Body)
	}
	if len(got) != 2 || got[0].ID != first.ID || got[1].ID != second.ID {
		t.Fatalf("runs not isolated and ordered by created_at: %+v", got)
	}
	for i, want := range []storage.Run{first, second} {
		getRec := httptest.NewRecorder()
		h.ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, "/v1/runs/"+want.ID, nil))
		if getRec.Code != http.StatusOK {
			t.Fatalf("get run %s: %d %s", want.ID, getRec.Code, getRec.Body)
		}
		var single view
		if err := json.Unmarshal(getRec.Body.Bytes(), &single); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got[i], single) {
			t.Fatalf("list view for %s differs from GET /v1/runs/{id}: list=%+v single=%+v", want.ID, got[i], single)
		}
	}

	missing := httptest.NewRecorder()
	h.ServeHTTP(missing, httptest.NewRequest(http.MethodGet, "/v1/sessions/ses_missing/runs", nil))
	if missing.Code != http.StatusNotFound || !strings.Contains(missing.Body.String(), `"code":"not_found"`) {
		t.Fatalf("missing session response = %d %s", missing.Code, missing.Body)
	}
}

func TestRunViewNamesParentRun(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "runs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	base := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	createTestSession(t, db, "ses_parent", base, base)
	createTestRun(t, db, "run_parent", "ses_parent", domain.RunCompleted, base.Add(time.Minute))
	child := storage.Run{
		ID: "run_child", SessionID: "ses_parent", ParentRunID: "run_parent", Status: domain.RunCompleted,
		Budget: domain.DefaultBudget(), Version: 1, CreatedAt: base.Add(2 * time.Minute), UpdatedAt: base.Add(2 * time.Minute),
	}
	if err := db.CreateRun(ctx, child); err != nil {
		t.Fatal(err)
	}

	h := (&Server{Manager: &agent.Manager{Store: db, Provider: &mockprovider.Mock{}, OwnerID: "api"}}).Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/sessions/ses_parent/runs", nil))
	var got []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || len(got) != 2 {
		t.Fatalf("list runs %d: %v (%s)", rec.Code, err, rec.Body)
	}
	if _, ok := got[0]["parent_id"]; ok {
		t.Fatalf("top-level run has parent_id: %v", got[0])
	}
	if got[1]["id"] != "run_child" || got[1]["parent_id"] != "run_parent" {
		t.Fatalf("child run does not name its parent: %v", got[1])
	}
}

func TestListSessionRunsEmptyReturnsArray(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "empty-runs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	createTestSession(t, db, "ses_empty_runs", now, now)
	m := &agent.Manager{Store: db, Provider: &mockprovider.Mock{}, OwnerID: "api"}
	h := (&Server{Manager: m}).Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/sessions/ses_empty_runs/runs", nil))
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Fatalf("empty session runs response = %d %q, want 200 []", rec.Code, rec.Body.String())
	}
}

func TestSessionListEndpointsUseBearerAuth(t *testing.T) {
	m, _ := newServer(t)
	session, err := m.CreateSession(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	token := "session-list-token-12345"
	h := (&Server{Manager: m, Token: token}).Handler()
	for _, path := range []string{"/v1/sessions", "/v1/sessions/" + session.ID + "/runs"} {
		for _, tc := range []struct {
			name   string
			header string
			status int
		}{
			{name: "missing", status: http.StatusUnauthorized},
			{name: "wrong", header: "Bearer wrong-session-list-token", status: http.StatusUnauthorized},
			{name: "correct", header: "Bearer " + token, status: http.StatusOK},
		} {
			t.Run(path+"/"+tc.name, func(t *testing.T) {
				rec := httptest.NewRecorder()
				req := httptest.NewRequest(http.MethodGet, path, nil)
				if tc.header != "" {
					req.Header.Set("Authorization", tc.header)
				}
				h.ServeHTTP(rec, req)
				if rec.Code != tc.status {
					t.Fatalf("status %d, want %d: %s", rec.Code, tc.status, rec.Body)
				}
				if tc.status == http.StatusUnauthorized && rec.Header().Get("WWW-Authenticate") != `Bearer realm="cloud-harness"` {
					t.Fatalf("missing Bearer challenge: %v", rec.Header())
				}
			})
		}
	}
}

func TestListSessionRunsReturnsMoreThanInteractiveListLimit(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "many-runs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	createTestSession(t, db, "ses_many", now, now)
	for i := 0; i < 205; i++ {
		createTestRun(t, db, "run_"+strconv.Itoa(i), "ses_many", domain.RunCompleted, now.Add(time.Duration(i)*time.Second))
	}
	m := &agent.Manager{Store: db, Provider: &mockprovider.Mock{}, OwnerID: "api"}
	h := (&Server{Manager: m}).Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/sessions/ses_many/runs", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list runs %d: %s", rec.Code, rec.Body)
	}
	var got []view
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode runs: %v (%s)", err, rec.Body)
	}
	if len(got) != 205 || got[0].ID != "run_0" || got[len(got)-1].ID != "run_204" {
		t.Fatalf("got %d runs, first=%v last=%v", len(got), got[0].ID, got[len(got)-1].ID)
	}
}

func createTestSession(t *testing.T, db *sqlite.DB, id string, createdAt, updatedAt time.Time) {
	t.Helper()
	if err := db.CreateSession(context.Background(), storage.Session{ID: id, CreatedAt: createdAt, UpdatedAt: updatedAt}); err != nil {
		t.Fatal(err)
	}
}

func createTestRun(t *testing.T, db *sqlite.DB, id, sessionID string, status domain.RunStatus, createdAt time.Time) storage.Run {
	t.Helper()
	run := storage.Run{
		ID: id, SessionID: sessionID, Status: status, Budget: domain.DefaultBudget(), Version: 1,
		CreatedAt: createdAt, UpdatedAt: createdAt,
	}
	if err := db.CreateRun(context.Background(), run); err != nil {
		t.Fatal(err)
	}
	return run
}

func TestSessionArchiveAndDeleteAPI(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "sessions-archive.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	now := time.Date(2026, 12, 3, 8, 30, 0, 0, time.UTC)
	createTestSession(t, db, "ses_done", now, now)
	createTestRun(t, db, "run_done", "ses_done", domain.RunCompleted, now)
	createTestSession(t, db, "ses_busy", now, now)
	createTestRun(t, db, "run_busy", "ses_busy", domain.RunRunning, now)

	const token = "session-archive-delete-token-1234"
	m := &agent.Manager{Store: db, Provider: &mockprovider.Mock{}, OwnerID: "api"}
	h := (&Server{Manager: m, Token: token}).Handler()
	do := func(method, path, body, auth string) *httptest.ResponseRecorder {
		var r io.Reader
		if body != "" {
			r = strings.NewReader(body)
		}
		req := httptest.NewRequest(method, path, r)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// Guarded by bearer auth
	if rec := do(http.MethodPatch, "/v1/sessions/ses_done", `{"archived":true}`, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated PATCH = %d", rec.Code)
	}
	if rec := do(http.MethodDelete, "/v1/sessions/ses_done", "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated DELETE = %d", rec.Code)
	}

	// Archive and verify listSessions exposes archived_at
	if rec := do(http.MethodPatch, "/v1/sessions/ses_done", `{"archived":true}`, token); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"archived":true`) {
		t.Fatalf("archive status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec := do(http.MethodGet, "/v1/sessions", "", token)
	var rows []sessionView
	if err := json.Unmarshal(rec.Body.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.ID == "ses_done" && row.ArchivedAt == nil {
			t.Fatalf("archived_at missing in listSessions: %+v", row)
		}
		if row.ID == "ses_busy" && row.ArchivedAt != nil {
			t.Fatalf("unexpected archived_at on active session: %+v", row)
		}
	}

	// Unarchive
	if rec := do(http.MethodPatch, "/v1/sessions/ses_done", `{"archived":false}`, token); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"archived":false`) {
		t.Fatalf("unarchive status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Active run cannot be deleted
	if rec := do(http.MethodDelete, "/v1/sessions/ses_busy", "", token); rec.Code != http.StatusConflict {
		t.Fatalf("delete active session status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Completed session deletes cleanly
	if rec := do(http.MethodDelete, "/v1/sessions/ses_done", "", token); rec.Code != http.StatusNoContent {
		t.Fatalf("delete completed session status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := do(http.MethodDelete, "/v1/sessions/ses_done", "", token); rec.Code != http.StatusNotFound {
		t.Fatalf("second delete status=%d, want 404", rec.Code)
	}
}

func TestRunViewBackfillsHistoricalModelLatencyMS(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "latency-backfill.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	now := time.Date(2026, 12, 3, 11, 0, 0, 0, time.UTC)
	createTestSession(t, db, "ses_lat", now, now)
	b := domain.DefaultBudget().AddUsage(domain.UsageCharge{
		InputTokens: 46264, OutputTokens: 6356, CachedInputTokens: 23296, CacheReported: true,
	})
	if err := db.CreateRun(ctx, storage.Run{
		ID: "run_hist", SessionID: "ses_lat", Status: domain.RunCompleted, Budget: b, Version: 2,
		CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	for i, lat := range []int64{25000, 44572} {
		if err := db.SaveModelResponse(ctx, storage.StoredResponse{
			ID: "rsp_" + strconv.Itoa(i), RunID: "run_hist", Provider: "openai", Complete: true,
			Usage: domain.Usage{OutputTokens: 3000, LatencyMS: lat}, Action: domain.ActionAnswer, CreatedAt: now,
		}); err != nil {
			t.Fatal(err)
		}
	}
	h := (&Server{Manager: &agent.Manager{Store: db, Provider: &mockprovider.Mock{}, OwnerID: "api"}}).Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/sessions/ses_lat/runs", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var got []view
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Budget.UsedModelLatencyMS != 69572 {
		t.Fatalf("expected backfilled latency 69572, got %+v", got)
	}
}
