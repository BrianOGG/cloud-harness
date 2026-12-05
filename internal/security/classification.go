package security

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// Classification is the handling class attached to tool data and persistent
// events. The zero value is normalized to ClassInternal at compatibility
// boundaries so older callers and databases fail closed to the existing rules.
type Classification string

const (
	ClassPublic           Classification = "public"
	ClassInternal         Classification = "internal"
	ClassSensitive        Classification = "sensitive"
	ClassSecret           Classification = "secret"
	DefaultClassification                = ClassInternal
)

var classificationRank = map[Classification]int{
	ClassPublic:    0,
	ClassInternal:  1,
	ClassSensitive: 2,
	ClassSecret:    3,
}

// NormalizeClassification validates a classification. Empty means internal for
// backwards compatibility; unknown values are rejected instead of silently
// weakening the handling policy.
func NormalizeClassification(value string) (Classification, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return DefaultClassification, nil
	}
	class := Classification(value)
	if _, ok := classificationRank[class]; !ok {
		return "", fmt.Errorf("invalid data classification %q: want public, internal, sensitive, or secret", value)
	}
	return class, nil
}

// ValidClassification reports whether value is a supported non-empty class.
func ValidClassification(value string) bool {
	_, ok := classificationRank[Classification(value)]
	return ok
}

// HighestClassification returns the more restrictive of two classes.
func HighestClassification(classes ...Classification) Classification {
	highest := ClassPublic
	seen := false
	for _, class := range classes {
		normalized, err := NormalizeClassification(string(class))
		if err != nil {
			return ClassSecret
		}
		seen = true
		if classificationRank[normalized] > classificationRank[highest] {
			highest = normalized
		}
	}
	if !seen {
		return DefaultClassification
	}
	return highest
}

var sensitiveTextPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b[A-Z0-9._%+-]+@[A-Z0-9.-]+\.[A-Z]{2,}\b`),
	regexp.MustCompile(`\b\d{3}-\d{2}-\d{4}\b`),
	regexp.MustCompile(`(?i)\b(?:confidential|restricted|sensitive)\s+(?:data|information|document|content|file|record|material)\b`),
	regexp.MustCompile(`(?i)\b(?:personally identifiable information|personal data|pii data)\b`),
	regexp.MustCompile(`敏感|机密|个人隐私`),
}

func detectText(text string) Classification {
	if ContainsPotentialSecret(text) {
		return ClassSecret
	}
	for _, re := range sensitiveTextPatterns {
		if re.MatchString(text) {
			return ClassSensitive
		}
	}
	return ClassPublic
}

// ClassifyText classifies unmarshalled text. Credential shapes always classify
// as secret; common personal/confidential markers classify as sensitive; other
// text defaults to internal. Public is only selected by an explicit declaration.
func ClassifyText(text string) Classification {
	detected := detectText(text)
	if detected == ClassPublic {
		return DefaultClassification
	}
	return detected
}

// ClassifyTextAs applies an explicit default and then upgrades it when the text
// itself contains stronger evidence. An explicit public label cannot hide a
// credential or sensitive marker.
func ClassifyTextAs(explicit Classification, text string) Classification {
	declared, err := NormalizeClassification(string(explicit))
	if err != nil {
		declared = ClassSecret
	}
	return HighestClassification(declared, detectText(text))
}

// RedactTextAndClassify is the shared text pipeline used by searchable history.
// JSON-shaped documents use the structured pipeline so credential field names
// are redacted even when their values do not match a token shape.
func RedactTextAndClassify(text string, explicit Classification) (string, Classification) {
	trimmed := strings.TrimSpace(text)
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		if redacted, class, err := RedactJSONAndClassify([]byte(text), explicit); err == nil {
			return string(redacted), class
		}
	}
	class := ClassifyTextAs(explicit, text)
	return Redact(text), class
}

var sensitiveKeyPattern = regexp.MustCompile(`(?i)(?:^|[_-])(?:api[_-]?key|apikey|access[_-]?token|refresh[_-]?token|auth[_-]?token|token|secret|secret[_-]?key|client[_-]?secret|password|passwd|authorization|credential|credentials|private[_-]?key)(?:$|[_-])`)

// IsSensitiveKey reports whether a structured field name denotes credential
// material. Plural token counters such as input_tokens do not match.
func IsSensitiveKey(key string) bool {
	return sensitiveKeyPattern.MatchString(strings.TrimSpace(key))
}

func classificationFromMap(value map[string]any) Classification {
	highest := ClassPublic
	for _, key := range []string{"classification", "data_classification"} {
		if raw, ok := value[key].(string); ok {
			if class, err := NormalizeClassification(raw); err == nil {
				highest = HighestClassification(highest, class)
			} else {
				highest = HighestClassification(highest, ClassSecret)
			}
		}
	}
	return highest
}

func detectStructured(value any) Classification {
	highest := ClassPublic
	switch item := value.(type) {
	case string:
		return detectText(item)
	case []any:
		for _, child := range item {
			highest = HighestClassification(highest, detectStructured(child))
		}
	case map[string]any:
		highest = classificationFromMap(item)
		for key, child := range item {
			if IsSensitiveKey(key) && structuredCredentialValue(child) {
				highest = HighestClassification(highest, ClassSecret)
			}
			highest = HighestClassification(highest, detectStructured(child))
		}
	}
	return highest
}

func structuredCredentialValue(value any) bool {
	if text, ok := value.(string); ok {
		return plausibleCredentialLiteral(text, true) && !looksLikeSourceReference(text)
	}
	return !emptyStructuredValue(value)
}

func emptyStructuredValue(value any) bool {
	switch item := value.(type) {
	case nil:
		return true
	case string:
		return item == "" || item == Redacted
	}
	return false
}

func decodeStructured(raw []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, fmt.Errorf("expected exactly one JSON value")
	}
	return value, nil
}

// ClassifyJSON classifies a JSON document using explicit classification fields,
// credential-shaped field names, and text detection.
func ClassifyJSON(raw []byte, explicit Classification) (Classification, error) {
	value, err := decodeStructured(raw)
	if err != nil {
		return DefaultClassification, err
	}
	declared, err := NormalizeClassification(string(explicit))
	if err != nil {
		return DefaultClassification, err
	}
	if object, ok := value.(map[string]any); ok {
		declared = HighestClassification(declared, classificationFromMap(object))
	}
	return HighestClassification(declared, detectStructured(value)), nil
}

// RedactValue recursively redacts strings and credential fields in an already
// decoded JSON value. Numbers and unrelated structure are preserved.
func RedactValue(value any) any {
	switch item := value.(type) {
	case string:
		return Redact(item)
	case []any:
		for i := range item {
			item[i] = RedactValue(item[i])
		}
		return item
	case map[string]any:
		for key, child := range item {
			if IsSensitiveKey(key) && !emptyStructuredValue(child) {
				if text, ok := child.(string); ok {
					item[key] = Redact(text)
					if item[key] == Redacted {
						continue
					}
				}
				if _, scalar := child.(map[string]any); !scalar {
					if _, array := child.([]any); !array {
						item[key] = Redacted
						continue
					}
				}
			}
			item[key] = RedactValue(child)
		}
		return item
	default:
		return value
	}
}

// RedactJSON parses and redacts a JSON document. It returns an error for invalid
// JSON rather than emitting a partially sanitized document.
func RedactJSON(raw []byte) ([]byte, error) {
	value, err := decodeStructured(raw)
	if err != nil {
		return nil, err
	}
	return json.Marshal(RedactValue(value))
}

// RedactJSONAndClassify classifies the original document before redaction and
// returns the redacted JSON plus its effective handling class.
func RedactJSONAndClassify(raw []byte, explicit Classification) ([]byte, Classification, error) {
	class, err := ClassifyJSON(raw, explicit)
	if err != nil {
		return nil, DefaultClassification, err
	}
	redacted, err := RedactJSON(raw)
	if err != nil {
		return nil, class, err
	}
	return redacted, class, nil
}
