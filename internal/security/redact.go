package security

import "regexp"

// Redacted is the replacement used for a potential credential. The original
// value is deliberately not retained in summaries or searchable history.
const Redacted = "[REDACTED]"

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`),
	regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|xox[baprs]-[A-Za-z0-9-]{10,}|AKIA[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{20,})\b`),
	regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]{8,}`),
	regexp.MustCompile(`(?i)\b(?:api[_-]?key|access[_-]?token|secret[_-]?key|client[_-]?secret|password|passwd)\s*[:=]\s*["']?[A-Za-z0-9._~+/=-]{8,}["']?`),
}

// ContainsPotentialSecret reports whether text contains a credential shape that
// must not be copied into summaries, searchable history, or durable memory.
func ContainsPotentialSecret(text string) bool {
	for _, re := range secretPatterns {
		if re.MatchString(text) {
			return true
		}
	}
	return false
}

// Redact replaces every potential credential in text with [REDACTED]. It is the
// text primitive used by the structured redaction and classification pipeline.
func Redact(text string) string {
	for _, re := range secretPatterns {
		text = re.ReplaceAllString(text, Redacted)
	}
	return text
}
