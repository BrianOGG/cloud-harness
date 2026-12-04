package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/security"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/internal/storage/sqlite"
)

func TestRetainClassifiedEventRetentionAndFallback(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "harness.db")
	workspace := filepath.Join(dir, "workspace")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(configPath, []byte(`{"retention_days":5,"sensitive_retention_days":0,"secret_retention_days":2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLOUD_HARNESS_CONFIG", configPath)
	db, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := db.CreateSession(ctx, storage.Session{ID: "ses_retain_class", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateRun(ctx, storage.Run{ID: "run_retain_class", SessionID: "ses_retain_class", Status: domain.RunCompleted, Budget: domain.DefaultBudget(), Version: 1, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	events := []struct {
		id    string
		class security.Classification
		age   time.Duration
	}{
		{"sensitive_old", security.ClassSensitive, 10 * 24 * time.Hour},
		{"sensitive_new", security.ClassSensitive, 24 * time.Hour},
		{"secret_old", security.ClassSecret, 3 * 24 * time.Hour},
		{"secret_new", security.ClassSecret, 24 * time.Hour},
		{"internal_old", security.ClassInternal, 10 * 24 * time.Hour},
	}
	for _, event := range events {
		if _, err := db.AppendEvent(ctx, storage.Event{ID: event.id, RunID: "run_retain_class", Type: "test", Payload: []byte(`{}`), Classification: event.class, CreatedAt: now.Add(-event.age), Persistent: true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.IndexHistory(ctx, storage.HistoryDoc{SourceID: "history_old", SessionID: "ses_retain_class", RawText: "old history", CreatedAt: now.Add(-10 * 24 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	var dryOut, dryErr bytes.Buffer
	if code := MainWithIO([]string{"retain", "--db", dbPath, "--workspace", workspace, "--dry-run"}, nil, &dryOut, &dryErr); code != 0 {
		t.Fatalf("dry-run code=%d stdout=%s stderr=%s", code, dryOut.String(), dryErr.String())
	}
	var dry struct {
		Pruned       int            `json:"pruned"`
		PrunedEvents map[string]int `json:"pruned_events"`
	}
	if err := json.Unmarshal(dryOut.Bytes(), &dry); err != nil {
		t.Fatal(err)
	}
	if dry.Pruned != 1 || dry.PrunedEvents["sensitive"] != 1 || dry.PrunedEvents["secret"] != 1 {
		t.Fatalf("dry-run report = %+v", dry)
	}

	var out, stderr bytes.Buffer
	if code := MainWithIO([]string{"retain", "--db", dbPath, "--workspace", workspace}, nil, &out, &stderr); code != 0 {
		t.Fatalf("retain code=%d stdout=%s stderr=%s", code, out.String(), stderr.String())
	}
	db, err = sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	remaining, err := db.ListEvents(ctx, "run_retain_class", 0)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, event := range remaining {
		ids[event.ID] = true
	}
	if ids["sensitive_old"] || ids["secret_old"] || !ids["sensitive_new"] || !ids["secret_new"] || !ids["internal_old"] {
		t.Fatalf("classified retention result = %#v", ids)
	}
	if _, err := db.GetHistory(ctx, "history_old"); err == nil {
		t.Fatal("history retention fallback did not run")
	}
}
