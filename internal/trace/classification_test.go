package trace

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/security"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func TestPersistentRedactsAndClassifies(t *testing.T) {
	seed := "sk-1234567890abcdefghij123456"
	ev, err := Persistent("run", "tool.result", map[string]any{
		"token": "nested-token-value",
		"text":  seed,
	}, time.Unix(0, 0).UTC(), security.ClassPublic)
	if err != nil {
		t.Fatal(err)
	}
	if ev.Classification != security.ClassSecret {
		t.Fatalf("classification = %q", ev.Classification)
	}
	if strings.Contains(string(ev.Payload), seed) || strings.Contains(string(ev.Payload), "nested-token-value") {
		t.Fatalf("persistent payload leaked: %s", ev.Payload)
	}

	explicit, err := PersistentWithClassification("run", "manual", map[string]any{"note": "ordinary"}, security.ClassSensitive, time.Unix(0, 0).UTC())
	if err != nil || explicit.Classification != security.ClassSensitive {
		t.Fatalf("explicit event = %+v, %v", explicit, err)
	}
	public, err := PersistentWithClassification("run", "public", map[string]any{"note": "ordinary"}, security.ClassPublic, time.Unix(0, 0).UTC())
	if err != nil || public.Classification != security.ClassPublic {
		t.Fatalf("public event = %+v, %v", public, err)
	}
}

func TestWriteSSERedactsLegacyPayload(t *testing.T) {
	seed := "sk-1234567890abcdefghij123456"
	ev := storage.Event{Type: "legacy", Payload: json.RawMessage(`{"text":"` + seed + `"}`), Persistent: true, Seq: 3}
	var out bytes.Buffer
	if err := WriteSSE(&out, ev); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), seed) || !strings.Contains(out.String(), security.Redacted) {
		t.Fatalf("legacy SSE leaked: %s", out.String())
	}
}

func TestAssembleRedactsArgumentsResultsAndErrors(t *testing.T) {
	seed := "sk-1234567890abcdefghij123456"
	run := storage.Run{ID: "run", SessionID: "ses"}
	batch := storage.StoredBatch{ID: "batch", ModelResponseID: "response", Invocations: []domain.Invocation{{
		ID: "inv", Name: "remote", Arguments: json.RawMessage(`{"password":"argument-password","text":"` + seed + `"}`),
		Result: &domain.CallResult{OK: false, Data: json.RawMessage(`{"token":"result-token"}`), Error: &domain.Error{Code: "tool_error", Message: "failed with " + seed}},
	}}}
	view := Assemble(run, []storage.StoredResponse{{ID: "response", RunID: "run"}}, []storage.StoredBatch{batch}, nil)
	call := view.Run.Steps[0].Batches[0].Calls[0]
	encoded, err := json.Marshal(call)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{seed, "argument-password", "result-token"} {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("trace leaked %q: %s", secret, encoded)
		}
	}
	if !strings.Contains(string(encoded), security.Redacted) {
		t.Fatalf("trace missing redaction marker: %s", encoded)
	}
}
