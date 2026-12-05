package tools

import (
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/security"
)

const ToolAskOracle = "ask_oracle"

// OraclePrompt carries the prepared input and the sizes recorded in telemetry.
type OraclePrompt struct {
	Text           string
	QuestionLength int
	CodeBytes      int
}

type oracleKey struct{}

type oracleRun struct {
	runID string
	ask   func(context.Context, OraclePrompt) (string, error)
}

// WithOracle binds a consultation handler to a single run. The broker can be
// shared with other runs and with delegated agents.
func WithOracle(ctx context.Context, runID string, ask func(context.Context, OraclePrompt) (string, error)) context.Context {
	return context.WithValue(ctx, oracleKey{}, oracleRun{runID: runID, ask: ask})
}

func AskOracleSpec() Spec {
	return Spec{
		Name:            ToolAskOracle,
		Description:     "Consult an expert model on a difficult question. Returns advice as text. Include only relevant code (up to 8 KiB) and context (up to 4 KiB). Limited to three consultations per run.",
		Required:        []string{"question"},
		Readonly:        true,
		SideEffectClass: "none",
		EgressScope:     "provider",
		Parameters: json.RawMessage(`{"type":"object","properties":{
			"question":{"type":"string","description":"The specific question for the expert."},
			"code":{"type":"string","description":"Optional code snippet. Truncated at 8 KiB."},
			"context":{"type":"string","description":"Optional background. Truncated at 4 KiB."}
		},"required":["question"],"additionalProperties":false}`),
		Execute: executeAskOracle,
	}
}

func executeAskOracle(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	req, _ := ctx.Value(requestKey).(Request)
	oracle, ok := ctx.Value(oracleKey{}).(oracleRun)
	if !ok || req.RunID != oracle.runID || req.InvocationID == "" {
		return nil, domain.E(domain.CodeAuthDenied, "ask_oracle requires a direct call from the main run")
	}
	var input struct {
		Question string `json:"question"`
		Code     string `json:"code"`
		Context  string `json:"context"`
	}
	decoder := json.NewDecoder(strings.NewReader(string(args)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || strings.TrimSpace(input.Question) == "" {
		return nil, domain.E(domain.CodeInvalidArgument, "ask_oracle requires a non-empty question and string code and context when supplied")
	}
	code := boundedOracleText(input.Code, 8<<10, "\n[code truncated at 8 KiB]")
	background := boundedOracleText(input.Context, 4<<10, "\n[context truncated at 4 KiB]")
	text := "Question:\n" + maskOracleText(input.Question)
	if code != "" {
		text += "\n\nCode snippet:\n" + code
	}
	if background != "" {
		text += "\n\nContext:\n" + background
	}
	answer, err := oracle.ask(ctx, OraclePrompt{
		Text: text, QuestionLength: utf8.RuneCountInString(input.Question), CodeBytes: len(code),
	})
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]string{"answer": answer})
}

func boundedOracleText(text string, limit int, marker string) string {
	masked := maskOracleText(text)
	if len(text) <= limit {
		if len(masked) <= limit {
			return masked
		}
	}
	n := min(len(masked), limit-len(marker))
	if overflow := len(text) - limit; overflow > 0 {
		// Redaction can shrink the text below the cap. Preserve source-length
		// truncation so content beyond the original limit is still omitted.
		n = min(n, len(masked)-overflow)
		if n < 0 {
			n = 0
		}
	}
	for n < len(masked) && !utf8.RuneStart(masked[n]) {
		n--
	}
	return masked[:n] + marker
}

// maskOracleText uses the same central rules as history, hooks, and export.
// Keep the established lowercase marker in consultation prompts.
func maskOracleText(text string) string {
	return strings.ReplaceAll(security.Redact(text), security.Redacted, "[redacted]")
}
