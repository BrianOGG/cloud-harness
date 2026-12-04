// Package trace separates durable run facts from disposable stream deltas.
// Only persistent events receive a cursor. Deltas are written to the response
// and then dropped.
package trace

import (
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/security"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

// Persistent builds a durable event. The store assigns the sequence. Payloads
// are marshaled first and then pass through the same structured redaction and
// classification pipeline used by searchable history. The optional explicit
// classification is a floor; credential detection can still upgrade it.
func Persistent(runID, typ string, payload any, now time.Time, classification ...security.Classification) (storage.Event, error) {
	explicit := security.DefaultClassification
	if len(classification) > 0 {
		explicit = classification[0]
	} else {
		switch value := payload.(type) {
		case interface {
			DataClassification() security.Classification
		}:
			explicit = value.DataClassification()
		case interface {
			Classification() security.Classification
		}:
			explicit = value.Classification()
		}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return storage.Event{}, err
	}
	redacted, class, err := security.RedactJSONAndClassify(raw, explicit)
	if err != nil {
		return storage.Event{}, err
	}
	return storage.Event{RunID: runID, Type: typ, Payload: redacted, Classification: class, CreatedAt: now, Persistent: true}, nil
}

// PersistentWithClassification is the explicit-class form of Persistent.
func PersistentWithClassification(runID, typ string, payload any, class security.Classification, now time.Time) (storage.Event, error) {
	return Persistent(runID, typ, payload, now, class)
}

// WriteSSE writes one Server-Sent Event. Persistent events include an id so a
// client can resume with Last-Event-ID. Ephemeral events have no id and must
// not be replayed as facts.
func WriteSSE(w io.Writer, ev storage.Event) error {
	if ev.Persistent && ev.Seq > 0 {
		if _, err := fmt.Fprintf(w, "id: %d\n", ev.Seq); err != nil {
			return err
		}
	}
	payload := ev.Payload
	if len(payload) == 0 {
		payload = json.RawMessage(`{}`)
	}
	// Persisted rows created before M4 may still contain credentials. Redact at
	// the SSE boundary as well as at event creation so replay is safe.
	if redacted, err := security.RedactJSON(payload); err == nil {
		payload = redacted
	} else {
		redacted, _ := security.RedactTextAndClassify(string(payload), security.DefaultClassification)
		payload, _ = json.Marshal(redacted)
	}
	_, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, payload)
	return err
}
