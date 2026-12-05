package provider

import (
	"strings"
	"testing"
)

func TestScrubUsesCentralCredentialRules(t *testing.T) {
	input := "-----BEGIN PRIVATE KEY-----\nBODYSECRET123\n-----END PRIVATE KEY----- https://user:pass@example.com/path Authorization: Bearer abcdefghijklmnop1234 exact-key-value"
	got := scrub(input, "exact-key-value")
	for _, secret := range []string{"BODYSECRET123", "user:pass", "abcdefghijklmnop1234", "exact-key-value"} {
		if strings.Contains(got, secret) {
			t.Fatalf("scrub leaked %q: %s", secret, got)
		}
	}
	if !strings.Contains(got, "[redacted") {
		t.Fatalf("scrub did not redact credentials: %s", got)
	}
}
