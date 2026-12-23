package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/provider"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
)

type auditMissingHistory struct {
	storage.Store
	id string
}

func (s auditMissingHistory) GetHistory(ctx context.Context, id string) (storage.HistoryDoc, error) {
	if id == s.id {
		return storage.HistoryDoc{}, errors.New("temporary read error")
	}
	return s.Store.GetHistory(ctx, id)
}

func TestCompactionPreservesMemoryOnUnusableInput(t *testing.T) {
	for _, reason := range []string{"empty response", "empty sections", "history read failure"} {
		t.Run(reason, func(t *testing.T) {
			m, db, _ := testManager(t, &mockprovider.Mock{})
			session, err := m.CreateSession(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			var failedID string
			for i := range 7 {
				r, err := m.RunMessage(t.Context(), session.ID, fmt.Sprintf("synthetic note %d", i))
				if err != nil {
					t.Fatal(err)
				}
				if i == 1 {
					failedID = r.TurnID
				}
			}
			before, version, err := db.LatestMemory(t.Context(), session.ID)
			if err != nil {
				t.Fatal(err)
			}
			m.Summarizer = providerFunc(func(context.Context, provider.Request) (domain.ModelResponse, error) {
				if reason == "history read failure" {
					t.Error("summarizer was called with incomplete history")
				}
				if reason == "empty sections" {
					return textOnly(`{"confirmed_facts":[],"in_progress":[],"pending":[],"key_files_and_decisions":[]}`), nil
				}
				return textOnly("  "), nil
			})
			if reason == "history read failure" {
				m.Store = auditMissingHistory{Store: db, id: failedID}
			}
			if _, err := m.CompactSession(t.Context(), session.ID); err == nil {
				t.Fatal("compaction reported success")
			} else if reason == "history read failure" && !strings.Contains(err.Error(), "temporary read error") {
				t.Fatal(err)
			}
			after, newVersion, err := db.LatestMemory(t.Context(), session.ID)
			if err != nil || after != before || newVersion != version {
				t.Fatalf("compaction advanced the cursor: changed=%v version=%d->%d err=%v", after != before, version, newVersion, err)
			}
		})
	}
}
