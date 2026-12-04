package security

import "testing"

func TestRedactPotentialSecrets(t *testing.T) {
	for _, secret := range []string{
		"sk-1234567890abcdefghij123456",
		"ghp_1234567890abcdefghij1234567890",
		"github_pat_1234567890abcdefghij1234567890",
		"xoxb-1234567890-abcdefghij",
		"AKIA1234567890ABCDEF",
		"Bearer abcdefghijklmnopqrstuvwxyz123456",
		"Bearer shorttoken",
		"api_key=abcdefghijklmnop123456",
		"password=shortpass",
		"password: \"abcdefghijklmnop123456\"",
		"-----BEGIN PRIVATE KEY-----",
	} {
		t.Run(secret, func(t *testing.T) {
			if !ContainsPotentialSecret(secret) {
				t.Fatalf("secret was not detected: %q", secret)
			}
			if got := Redact("before " + secret + " after"); got != "before "+Redacted+" after" {
				t.Fatalf("redacted = %q", got)
			}
		})
	}
}

func TestRedactLeavesOrdinaryTextUnchanged(t *testing.T) {
	for _, text := range []string{
		"",
		"The server listens on port 8080.",
		"Use pnpm and do not commit without asking.",
		"api_key is configured in the environment",
		"token rotation is documented in docs/config.md",
		"sk-short and gh[pousr] are examples, not credentials",
	} {
		if ContainsPotentialSecret(text) {
			t.Errorf("ordinary text was classified as a secret: %q", text)
		}
		if got := Redact(text); got != text {
			t.Errorf("Redact(%q) = %q", text, got)
		}
	}
}

func TestRedactReplacesEveryOccurrence(t *testing.T) {
	got := Redact("sk-1234567890abcdefghij123456 and sk-abcdefghijklmnop123456")
	if got != Redacted+" and "+Redacted {
		t.Fatalf("redacted = %q", got)
	}
}
