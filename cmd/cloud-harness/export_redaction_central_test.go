package main

import (
	"strings"
	"testing"
)

func TestExportRedactionUsesCentralPEMAndURLRules(t *testing.T) {
	got := redactExportText("-----BEGIN PRIVATE KEY-----\nsecret-body\n-----END PRIVATE KEY-----\nhttps://user:pass@example.test/path", "")
	if strings.Contains(got, "secret-body") || strings.Contains(got, "user:pass") || !strings.Contains(got, "https://[REDACTED]@example.test/path") {
		t.Fatalf("export redaction = %q", got)
	}
}
