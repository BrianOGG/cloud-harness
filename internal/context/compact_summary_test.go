package context

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNormalizeCompactionSummaryAcceptsObjectEntries(t *testing.T) {
	raw := `{
  "confirmed_facts": [{"id":"FACT-01","text":"Port 8080 is reserved","source":"turn-1"}],
  "in_progress": ["streaming"],
  "pending": [{"content":"Run the integration test"}],
  "key_files_and_decisions": [{"path":"internal/server.go","decision":"Keep the health handler"}]
}`
	var got map[string][]string
	if err := json.Unmarshal([]byte(NormalizeCompactionSummary(raw)), &got); err != nil {
		t.Fatal(err)
	}
	if len(got["confirmed_facts"]) != 1 || got["confirmed_facts"][0] != "FACT-01: Port 8080 is reserved [source: turn-1]" {
		t.Fatalf("confirmed_facts = %#v", got["confirmed_facts"])
	}
	if len(got["pending"]) != 1 || got["pending"][0] != "Run the integration test" {
		t.Fatalf("pending = %#v", got["pending"])
	}
	if len(got["key_files_and_decisions"]) != 1 || got["key_files_and_decisions"][0] != "internal/server.go: Keep the health handler" {
		t.Fatalf("key_files_and_decisions = %#v", got["key_files_and_decisions"])
	}
	if strings.Contains(NormalizeCompactionSummary(raw), "notes") {
		t.Fatal("structured object entries were dumped into notes")
	}
}

func TestNormalizeCompactionSummaryKeepsUnknownObjectData(t *testing.T) {
	raw := `{"confirmed_facts":[{"id":"FACT-02","details":{"owner":"platform"}}]}`
	var got map[string][]string
	if err := json.Unmarshal([]byte(NormalizeCompactionSummary(raw)), &got); err != nil {
		t.Fatal(err)
	}
	if len(got["confirmed_facts"]) != 1 || !strings.Contains(got["confirmed_facts"][0], "FACT-02") || !strings.Contains(got["confirmed_facts"][0], "platform") {
		t.Fatalf("unknown object data was lost: %#v", got["confirmed_facts"])
	}
}
