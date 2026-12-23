package context

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestCompactionSummaryBoundsManyModerateEntries(t *testing.T) {
	items := make([]string, 200)
	for i := range items {
		items[i] = fmt.Sprintf("%03d %s", i, strings.Repeat("普通事实", 10))
	}
	raw, _ := json.Marshal(map[string][]string{"confirmed_facts": items, "pending": {"保留此项"}})
	got := NormalizeCompactionSummary(string(raw))
	if len(got) > MaxCompactionSummaryBytes || !json.Valid([]byte(got)) ||
		!strings.Contains(got, "保留此项") || !strings.Contains(got, `"truncated":true`) {
		t.Fatalf("unexpected summary size %d", len(got))
	}
	if got != NormalizeCompactionSummary(string(raw)) {
		t.Fatal("summary truncation is not deterministic")
	}
}
