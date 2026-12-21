package security

import (
	"regexp"
	"strings"
	"unicode"
)

// Redacted is the replacement used for a potential credential. The original
// value is deliberately not retained in summaries or searchable history.
const Redacted = "[REDACTED]"

// redactionRule is the single credential rule table used by classification,
// history, hooks, oracle prompts, and exports. Detection is intentionally
// stricter than redaction: source expressions such as APIKey: cfg.APIKey are
// safe to obscure in persisted text, but must not mark a run as secret.
type redactionRule struct {
	pattern     *regexp.Regexp
	replacement string
	detect      func(string) bool
}

var credentialAssignment = regexp.MustCompile(`(?i)((?:^|[^A-Za-z0-9_-])(?:api[_-]?key|apikey|access[_-]?token|refresh[_-]?token|auth[_-]?token|secret[_-]?key|client[_-]?secret|password|passwd|token|secret|authorization)["']?\s*(?::=|[:=])\s*)(["']?)([A-Za-z0-9._~+/=-]+)(["']?)`)

var (
	bearerCredential    = regexp.MustCompile(`(?i)\bBearer\s+([A-Za-z0-9._~+/=-]+)`)
	authorizationHeader = regexp.MustCompile(`(?im)(\bauthorization\s*:\s*)([^\r\n]+)`)

	quotedAuthorizationDouble = regexp.MustCompile(`(?i)(\bauthorization["']?\s*[:=]\s*")([^"]*)(")`)
	quotedAuthorizationSingle = regexp.MustCompile(`(?i)(\bauthorization["']?\s*[:=]\s*')([^']*)(')`)
)

var redactionRules = []redactionRule{
	{
		pattern:     regexp.MustCompile(`chd_[a-f0-9]{64}`),
		replacement: Redacted,
		detect:      func(string) bool { return true },
	},
	{
		pattern:     regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?(?:-----END [A-Z0-9 ]*PRIVATE KEY-----|$)`),
		replacement: "[REDACTED PRIVATE KEY]",
		detect:      func(string) bool { return true },
	},
	{
		pattern:     regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)[^/\s@]+@`),
		replacement: "${1}" + Redacted + "@",
		detect:      func(string) bool { return true },
	},
	{
		pattern:     bearerCredential,
		replacement: "Bearer " + Redacted,
		detect: func(value string) bool {
			matches := bearerCredential.FindStringSubmatch(value)
			return len(matches) == 2 && plausibleBearer(matches[1])
		},
	},
	{
		pattern:     quotedAuthorizationDouble,
		replacement: "${1}" + Redacted + "${3}",
		detect: func(value string) bool {
			matches := quotedAuthorizationDouble.FindStringSubmatch(value)
			return len(matches) == 4 && plausibleAuthorizationValue(matches[2])
		},
	},
	{
		pattern:     quotedAuthorizationSingle,
		replacement: "${1}" + Redacted + "${3}",
		detect: func(value string) bool {
			matches := quotedAuthorizationSingle.FindStringSubmatch(value)
			return len(matches) == 4 && plausibleAuthorizationValue(matches[2])
		},
	},
	{
		pattern:     authorizationHeader,
		replacement: "${1}" + Redacted,
		detect: func(value string) bool {
			matches := authorizationHeader.FindStringSubmatch(value)
			if len(matches) != 3 {
				return false
			}
			return plausibleAuthorizationValue(matches[2])
		},
	},
	{
		pattern:     regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|xox[baprs]-[A-Za-z0-9-]{10,}|AKIA[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{20,})\b`),
		replacement: Redacted,
		detect:      func(string) bool { return true },
	},
	{
		pattern:     regexp.MustCompile(`(?i)\bhsurr:[^\s,;}\])"']+`),
		replacement: Redacted,
		detect:      func(string) bool { return true },
	},
	{
		pattern:     credentialAssignment,
		replacement: "${1}${2}" + Redacted + "${4}",
		detect: func(value string) bool {
			matches := credentialAssignment.FindStringSubmatch(value)
			if len(matches) < 5 {
				return false
			}
			return plausibleCredentialLiteral(matches[3], matches[2] != "")
		},
	},
}

// ContainsPotentialSecret reports whether text contains strong evidence of a
// credential literal. It deliberately ignores ordinary source identifiers,
// documentation words such as "bearer authentication", and configuration
// references; Redact remains broader for data-at-rest sanitization.
func ContainsPotentialSecret(text string) bool {
	for _, rule := range redactionRules {
		for _, match := range rule.pattern.FindAllString(text, -1) {
			if rule.detect == nil || rule.detect(match) {
				return true
			}
		}
	}
	return false
}

// Redact replaces every potential credential in text with [REDACTED]. It is the
// text primitive used by the structured redaction and classification pipeline.
func Redact(text string) string {
	for _, rule := range redactionRules {
		text = rule.pattern.ReplaceAllString(text, rule.replacement)
	}
	return text
}

func plausibleAuthorizationValue(value string) bool {
	value = strings.TrimSpace(value)
	if scheme, token, ok := strings.Cut(value, " "); ok {
		switch {
		case strings.EqualFold(scheme, "bearer"), strings.EqualFold(scheme, "basic"):
			return plausibleBearer(strings.TrimSpace(token))
		default:
			return false
		}
	}
	return plausibleCredentialLiteral(value, false)
}

func plausibleBearer(value string) bool {
	value = strings.Trim(value, `"',;[])`)
	if len(value) < 12 || placeholderCredential(value) {
		return false
	}
	hasDigit := false
	for _, r := range value {
		if unicode.IsDigit(r) {
			hasDigit = true
			break
		}
	}
	return hasDigit || len(value) >= 24
}

func plausibleCredentialLiteral(value string, quoted bool) bool {
	value = strings.TrimSpace(value)
	if value == "" || placeholderCredential(value) {
		return false
	}
	if quoted {
		return !strings.Contains(value, "...") && value != "<token>" && !looksLikeSourceReference(value)
	}
	if len(value) < 8 || looksLikeSourceReference(value) || value == "authentication" {
		return false
	}
	return true
}

func placeholderCredential(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "redacted", "[redacted]", "dummy", "example", "placeholder", "changeme", "change-me", "none", "null", "true", "false", "your_api_key", "your-api-key", "your_token", "your-token":
		return true
	default:
		return false
	}
}

func looksLikeSourceReference(value string) bool {
	if strings.Contains(value, "://") || strings.HasPrefix(value, "$") || strings.HasPrefix(value, "<") || strings.HasSuffix(value, ">") {
		return true
	}
	if strings.Contains(value, ".") {
		for _, part := range strings.Split(value, ".") {
			if part == "" || !identifierStart(rune(part[0])) {
				return false
			}
			for _, r := range part[1:] {
				if !identifierStart(r) && !unicode.IsDigit(r) {
					return false
				}
			}
		}
		return true
	}
	// Lower-camel accessor names (getAPIKey, cfgToken) are source expressions,
	// unlike ordinary literal passwords.
	return len(value) > 3 && value[0] >= 'a' && value[0] <= 'z' && strings.ContainsFunc(value, unicode.IsUpper)
}

func identifierStart(r rune) bool {
	return r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
}
