package hooks

import (
	"strings"
	"testing"
)

func TestHookRedactorUsesCentralPEMAndURLRules(t *testing.T) {
	got := newRedactor()("-----BEGIN PRIVATE KEY-----\nsecret-body\n-----END PRIVATE KEY-----\nhttps://user:pass@example.test/path")
	if strings.Contains(got, "secret-body") || strings.Contains(got, "user:pass") || !strings.Contains(got, "https://[REDACTED]@example.test/path") {
		t.Fatalf("hook redaction = %q", got)
	}
}
