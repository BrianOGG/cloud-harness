package security

import (
	"strings"
	"testing"
)

func TestRedactPotentialSecrets(t *testing.T) {
	for _, tc := range []struct{ secret, want string }{
		{"sk-1234567890abcdefghij123456", Redacted},
		{"ghp_1234567890abcdefghij1234567890", Redacted},
		{"github_pat_1234567890abcdefghij1234567890", Redacted},
		{"xoxb-1234567890-abcdefghij", Redacted},
		{"AKIA1234567890ABCDEF", Redacted},
		{"Bearer abcdefghijklmnopqrstuvwxyz123456", "Bearer " + Redacted},
		{"api_key=abcdefghijklmnop123456", "api_key=" + Redacted},
		{"password=shortpass123", "password=" + Redacted},
		{`password: "abcdefghijklmnop123456"`, `password: "` + Redacted + `"`},
		{"-----BEGIN PRIVATE KEY-----\nsecret-body\n-----END PRIVATE KEY-----", "[REDACTED PRIVATE KEY]"},
		{"https://user:pass@example.test/path", "https://" + Redacted + "@example.test/path"},
		{"Authorization: Basic AbCdEfGh123456", "Authorization: " + Redacted},
		{"hsurr:simulated-substitute-secret", Redacted},
	} {
		t.Run(tc.secret, func(t *testing.T) {
			if !ContainsPotentialSecret(tc.secret) {
				t.Fatalf("secret was not detected: %q", tc.secret)
			}
			if got := Redact("before " + tc.secret + "\nafter"); got != "before "+tc.want+"\nafter" {
				t.Fatalf("redacted = %q, want %q", got, "before "+tc.want+"\nafter")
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
		"Bearer authentication is documented in docs/api.md",
		"Authorization: Basic authentication",
		"Bearer shorttoken",
		`APIKey: cfg.OpenAIAPIKey,`,
		`APIKey: p.APIKey,`,
		`api_key = getAPIKey()`,
		`password = os.Getenv("APP_PASSWORD")`,
		`{"APIKey":"cfg.OpenAIAPIKey","input_tokens":42,"output_tokens":7}`,
	} {
		if ContainsPotentialSecret(text) {
			t.Errorf("ordinary text was classified as a secret: %q", text)
		}
		if got := ClassifyText(text); got != ClassInternal {
			t.Errorf("ordinary text classification = %q: %q", got, text)
		}
	}
}

func TestRedactReplacesEveryOccurrence(t *testing.T) {
	got := Redact("sk-1234567890abcdefghij123456 and sk-abcdefghijklmnop123456")
	if got != Redacted+" and "+Redacted {
		t.Fatalf("redacted = %q", got)
	}
}

func TestRedactRemovesEntirePEMBlock(t *testing.T) {
	for _, pemType := range []string{"PRIVATE KEY", "RSA PRIVATE KEY", "OPENSSH PRIVATE KEY"} {
		block := "-----BEGIN " + pemType + "-----\nMIIEowIBAAKCAQEAsecretBody123\nlineTwoSecret456\n-----END " + pemType + "-----\nafter"
		got := Redact(block)
		if strings.Contains(got, "secretBody") || strings.Contains(got, "lineTwoSecret") || !strings.HasSuffix(got, "after") {
			t.Fatalf("PEM body leaked for %s: %q", pemType, got)
		}
		if !ContainsPotentialSecret(block) {
			t.Fatalf("PEM block was not detected for %s", pemType)
		}
	}
}

func TestRedactURLUserInfo(t *testing.T) {
	input := "proxy https://user:p%40ss@example.test/path and postgres://user:@db.test/db"
	got := Redact(input)
	if strings.Contains(got, "user:") || strings.Contains(got, "p%40ss") || !strings.Contains(got, "https://"+Redacted+"@example.test/path") {
		t.Fatalf("URL userinfo was not redacted: %q", got)
	}
	if !ContainsPotentialSecret(input) {
		t.Fatal("URL userinfo was not detected")
	}
}

func TestSensitiveMarkersRequireDataContext(t *testing.T) {
	for _, text := range []string{
		"var sensitive = true; var restricted = false",
		"var personallyIdentifiableInformation = true",
		"The PII field stores a category, not a person's data",
	} {
		if got := ClassifyText(text); got != ClassInternal {
			t.Errorf("source identifier classified as %q: %q", got, text)
		}
	}
	if got := ClassifyText("this file contains sensitive data"); got != ClassSensitive {
		t.Fatalf("sensitive data = %q", got)
	}
}
