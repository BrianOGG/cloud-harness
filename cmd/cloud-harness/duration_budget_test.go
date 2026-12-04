package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/internal/storage/sqlite"
)

func TestRunsResumeExtraSecondsExtendsDurationOnly(t *testing.T) {
	setDiagnosticEnv(t, "", "")
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "duration.db")
	root := t.TempDir()
	db, err := sqlite.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	createdAt := now.Add(-20 * time.Second)
	if err := db.CreateSession(ctx, storage.Session{ID: "ses_duration", CreatedAt: createdAt, UpdatedAt: createdAt}); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateTurn(ctx, storage.Turn{ID: "trn_duration", SessionID: "ses_duration", UserInput: "wait", Status: "completed", CreatedAt: createdAt}); err != nil {
		t.Fatal(err)
	}
	budget := domain.DefaultBudget()
	budget.MaxDurationSec = 10
	budget.UsedModelCalls = 1
	run := storage.Run{
		ID: "run_duration", SessionID: "ses_duration", TurnID: "trn_duration",
		Status: domain.RunWaiting, WaitReason: domain.WaitBudget, Budget: budget, Version: 1,
		Error:     domain.E(domain.CodeBudget, "run duration budget exhausted").WithLimitKind(domain.LimitDuration),
		CreatedAt: createdAt, UpdatedAt: createdAt,
	}
	if err := db.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveCheckpoint(ctx, run.ID, 1, []byte(`{"messages":[]}`), createdAt); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	code := Main([]string{"runs", "resume", "--extra-seconds", "30", "--db", dbPath, "--provider", "mock", "--workspace", root, run.ID}, &out, &stderr)
	if code != 0 {
		t.Fatalf("resume code=%d out=%q stderr=%q", code, out.String(), stderr.String())
	}
	var resumed storage.Run
	if err := json.Unmarshal(out.Bytes(), &resumed); err != nil {
		t.Fatal(err)
	}
	if resumed.ID != run.ID || resumed.Status != domain.RunCompleted || resumed.Budget.MaxDurationSec != 40 || resumed.Budget.UsedModelCalls != 2 || !resumed.CreatedAt.Equal(createdAt) {
		t.Fatalf("resumed = %+v", resumed)
	}
}
