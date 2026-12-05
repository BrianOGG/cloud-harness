package tools

import (
	"strings"
	"testing"
)

func TestOracleMaskUsesCentralPEMAndURLRedaction(t *testing.T) {
	input := "APIKey: cfg.OpenAIAPIKey\n-----BEGIN PRIVATE KEY-----\nsecret-body\n-----END PRIVATE KEY-----\nhttps://user:pass@example.test/path"
	got := maskOracleText(input)
	for _, secret := range []string{"secret-body", "user:pass"} {
		if strings.Contains(got, secret) {
			t.Fatalf("oracle mask leaked %q: %q", secret, got)
		}
	}
	if !strings.Contains(got, "APIKey: [redacted]") || !strings.Contains(got, "https://[redacted]@example.test/path") {
		t.Fatalf("oracle mask lost source context or URL shape: %q", got)
	}
}
