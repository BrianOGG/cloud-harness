package agent

import (
	"context"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
	"strings"
	"testing"
	"time"

	contextpkg "github.com/BrianOGG/cloud-harness/internal/context"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/provider"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func TestMultiTurnTimeTagsAreDeterministicAndPreservePrefixCache(t *testing.T) {
	origLocal := time.Local
	t.Cleanup(func() { time.Local = origLocal })
	time.Local = time.UTC

	ctx := context.Background()
	mock := &mockprovider.Mock{}
	m, db, _ := testManager(t, mock)
	m.SkipPlanner = true

	clock := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	m.Now = func() time.Time { return clock }

	ses, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// Turn 1: 10:00 UTC
	if run, err := m.RunMessage(ctx, ses.ID, "first check"); err != nil || run.Status != domain.RunCompleted {
		t.Fatalf("turn 1: %+v %v", run, err)
	}
	req1 := mock.Requests[len(mock.Requests)-1]
	prefixHash1 := contextpkg.PrefixHash(toContext(req1.Prefix))
	t1Tag := req1.Messages[len(req1.Messages)-1].TimeTag
	if t1Tag != "[2026-12-03 10:00 UTC]" {
		t.Fatalf("turn 1 tag = %q", t1Tag)
	}

	// Turn 2: 5 minutes later (rapid follow-up, no gap suffix)
	clock = clock.Add(5 * time.Minute)
	if run, err := m.RunMessage(ctx, ses.ID, "quick follow up"); err != nil || run.Status != domain.RunCompleted {
		t.Fatalf("turn 2: %+v %v", run, err)
	}
	req2 := mock.Requests[len(mock.Requests)-1]
	if got := contextpkg.PrefixHash(toContext(req2.Prefix)); got != prefixHash1 {
		t.Fatalf("turn 2 static prefix hash drifted: got=%s want=%s", got, prefixHash1)
	}
	userTags2 := userTimeTags(req2.Messages)
	if len(userTags2) != 2 || userTags2[0] != t1Tag || userTags2[1] != "[2026-12-03 10:05 UTC]" {
		t.Fatalf("turn 2 user time tags = %q", userTags2)
	}

	// Turn 3: 6 hours later (annotated with +6h)
	clock = clock.Add(6 * time.Hour)
	if run, err := m.RunMessage(ctx, ses.ID, "evening check"); err != nil || run.Status != domain.RunCompleted {
		t.Fatalf("turn 3: %+v %v", run, err)
	}
	req3 := mock.Requests[len(mock.Requests)-1]
	if got := contextpkg.PrefixHash(toContext(req3.Prefix)); got != prefixHash1 {
		t.Fatalf("turn 3 static prefix hash drifted")
	}
	userTags3 := userTimeTags(req3.Messages)
	if len(userTags3) != 3 || userTags3[0] != t1Tag || userTags3[1] != userTags2[1] || userTags3[2] != "[2026-12-03 16:05 UTC (+6h)]" {
		t.Fatalf("turn 3 user time tags = %q", userTags3)
	}

	// Turn 4: 3 days later (Turn 3 replay retains exact (+6h) tag; Turn 4 gets (+3d))
	clock = clock.Add(72 * time.Hour)
	if run, err := m.RunMessage(ctx, ses.ID, "three days later"); err != nil || run.Status != domain.RunCompleted {
		t.Fatalf("turn 4: %+v %v", run, err)
	}
	req4 := mock.Requests[len(mock.Requests)-1]
	if got := contextpkg.PrefixHash(toContext(req4.Prefix)); got != prefixHash1 {
		t.Fatalf("turn 4 static prefix hash drifted")
	}
	userTags4 := userTimeTags(req4.Messages)
	if len(userTags4) != 4 ||
		userTags4[0] != userTags3[0] ||
		userTags4[1] != userTags3[1] ||
		userTags4[2] != userTags3[2] ||
		userTags4[3] != "[2026-12-06 16:05 UTC (+3d)]" {
		t.Fatalf("turn 4 user time tags = %q (want byte-identical replay + (+3d))", userTags4)
	}

	// Cross-session project memory includes recorded date ("at":"YYYY-MM-DD").
	projectID, err := m.MemoryProjectID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	runs, err := db.ListRuns(ctx, ses.ID)
	if err != nil || len(runs) == 0 {
		t.Fatalf("list runs: %v", err)
	}
	source := storage.Run{ID: runs[0].ID, SessionID: ses.ID, ProjectID: projectID, Status: domain.RunCompleted, Version: 1}
	if _, err := db.CreateProjectMemory(ctx, projectID, source, "fact", "deploy uses blue-green"); err != nil {
		t.Fatal(err)
	}
	memCtx, err := m.confirmedMemoryContext(ctx, projectID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(memCtx, `"at":"`) || !strings.Contains(memCtx, `"deploy uses blue-green"`) {
		t.Fatalf("project memory context missing date field: %s", memCtx)
	}
}

func userTimeTags(msgs []provider.Message) []string {
	var out []string
	for _, msg := range msgs {
		if msg.Role == "user" {
			out = append(out, msg.TimeTag)
		}
	}
	return out
}
