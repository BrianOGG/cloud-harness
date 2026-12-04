package sqlite

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/security"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func TestHistoryReadBoundaryRedactsLegacyRows(t *testing.T) {
	ctx := context.Background()
	db := openTest(t)
	seed := "sk-1234567890abcdefghij123456"
	raw := `{"token":"legacy-history-token","note":"ordinary marker ` + seed + `"}`
	if err := db.IndexHistory(ctx, storage.HistoryDoc{SourceID: "legacy_history", SessionID: "ses", RawText: raw, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	assertSafe := func(label, text string) {
		t.Helper()
		if strings.Contains(text, "legacy-history-token") || strings.Contains(text, seed) || !strings.Contains(text, security.Redacted) {
			t.Fatalf("%s leaked legacy history: %s", label, text)
		}
	}
	hits, err := db.SearchHistory(ctx, "ses", "ordinary", 10)
	if err != nil || len(hits) != 1 {
		t.Fatalf("search = %+v, %v", hits, err)
	}
	assertSafe("search", hits[0].RawText)
	doc, err := db.GetHistory(ctx, "legacy_history")
	if err != nil {
		t.Fatal(err)
	}
	assertSafe("get", doc.RawText)
	catalog, err := db.ListHistoryCatalog(ctx, "ses", 10)
	if err != nil || len(catalog) != 1 {
		t.Fatalf("catalog = %+v, %v", catalog, err)
	}
	assertSafe("catalog", catalog[0].Summary)
}
