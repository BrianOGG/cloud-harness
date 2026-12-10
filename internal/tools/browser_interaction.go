package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"unicode/utf8"

	"github.com/BrianOGG/cloud-harness/internal/browser"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/security"
)

func browserInteractionSpecs(sessions *browser.Manager) []Spec {
	return []Spec{
		browserClickSpec(sessions),
		browserTypeSpec(sessions),
		browserScrollSpec(sessions),
		browserReadDOMSpec(sessions),
	}
}

func decodeBrowserArgs(raw json.RawMessage, out any) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		raw = json.RawMessage(`{}`)
	}
	if raw[0] != '{' {
		return fmt.Errorf("arguments must be a JSON object")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("trailing JSON data")
	}
	return nil
}

func browserArgumentError(err error) error {
	return domain.E(domain.CodeInvalidArgument, "invalid browser arguments: "+security.Redact(err.Error()))
}

// browserToolError preserves structured lease/budget codes while ensuring that
// page- or argument-controlled text cannot enter errors and ordinary logs raw.
func browserToolError(err error) error {
	if err == nil {
		return nil
	}
	structured := asDomain(err)
	copy := *structured
	copy.Message = security.Redact(structured.Message)
	return &copy
}

func browserPageResult(page browser.Page) (json.RawMessage, error) {
	return redactBrowserResult(map[string]any{"ok": page.OK, "url": page.URL, "title": page.Title})
}

// redactBrowserResult applies the M4 structured pipeline before data leaves the
// tool. The original effective class is retained in the result so Broker/loop
// classification does not downgrade a secret merely because it was redacted.
func redactBrowserResult(value any) (json.RawMessage, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	redacted, class, err := security.RedactJSONAndClassify(raw, security.ClassSensitive)
	if err != nil {
		return nil, err
	}
	var object map[string]any
	if err := json.Unmarshal(redacted, &object); err != nil {
		return nil, err
	}
	object["data_classification"] = string(class)
	return json.Marshal(object)
}

func browserRequestOrigin(sessions *browser.Manager, req Request) ([]string, error) {
	origin, err := browserCurrentOrigin(sessions, req.SessionID)
	if err != nil || origin == "" {
		return nil, err
	}
	return []string{origin}, nil
}

type browserClickArgs struct {
	X          *float64 `json:"x"`
	Y          *float64 `json:"y"`
	Button     string   `json:"button"`
	ClickCount int      `json:"click_count"`
}

func parseBrowserClickArgs(raw json.RawMessage) (browser.ClickOptions, error) {
	var args browserClickArgs
	if err := decodeBrowserArgs(raw, &args); err != nil {
		return browser.ClickOptions{}, err
	}
	if args.X == nil || args.Y == nil {
		return browser.ClickOptions{}, fmt.Errorf("x and y are required")
	}
	opts := browser.ClickOptions{X: *args.X, Y: *args.Y, Button: args.Button, ClickCount: args.ClickCount}
	if err := opts.Validate(); err != nil {
		return browser.ClickOptions{}, err
	}
	return opts, nil
}

func browserClickSpec(sessions *browser.Manager) Spec {
	return Spec{
		Name:        BrowserClickName,
		Description: "Click a viewport coordinate in this session's Chromium page. Use browser_screenshot and browser_read_dom to locate the target first. Human takeover pauses agent input. The result contains ok, url, and title.",
		Required:    []string{"x", "y"}, Readonly: false, Idempotent: false,
		SideEffectClass: security.SideReversible, EgressScope: "origin",
		DataClassification: string(security.ClassSensitive),
		Parameters:         json.RawMessage(`{"type":"object","properties":{"x":{"type":"number","minimum":0,"maximum":1280,"description":"Viewport X coordinate in CSS pixels."},"y":{"type":"number","minimum":0,"maximum":1000,"description":"Viewport Y coordinate in CSS pixels."},"button":{"type":"string","enum":["left","right","middle","back","forward"],"default":"left"},"click_count":{"type":"integer","minimum":1,"maximum":3,"default":1}},"required":["x","y"],"additionalProperties":false}`),
		ExtractRequestResources: func(req Request) ([]string, error) {
			if _, err := parseBrowserClickArgs(req.Args); err != nil {
				return nil, browserArgumentError(err)
			}
			return browserRequestOrigin(sessions, req)
		},
		Execute: func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
			opts, err := parseBrowserClickArgs(raw)
			if err != nil {
				return nil, browserArgumentError(err)
			}
			if sessions == nil {
				return nil, browserUnavailable()
			}
			sessionID, err := browserSession(ctx)
			if err != nil {
				return nil, err
			}
			page, err := sessions.AgentClick(ctx, sessionID, opts)
			if err != nil {
				return nil, browserToolError(err)
			}
			return browserPageResult(page)
		},
	}
}

type browserTypeArgs struct {
	Text  *string `json:"text"`
	Clear bool    `json:"clear"`
}

func parseBrowserTypeArgs(raw json.RawMessage) (browser.TypeOptions, error) {
	var args browserTypeArgs
	if err := decodeBrowserArgs(raw, &args); err != nil {
		return browser.TypeOptions{}, err
	}
	if args.Text == nil || *args.Text == "" {
		return browser.TypeOptions{}, fmt.Errorf("text must be a non-empty string")
	}
	opts := browser.TypeOptions{Text: *args.Text, Clear: args.Clear}
	if err := opts.Validate(); err != nil {
		return browser.TypeOptions{}, err
	}
	return opts, nil
}

func browserTypeSpec(sessions *browser.Manager) Spec {
	return Spec{
		Name:        BrowserTypeName,
		Description: "Insert Unicode text into the currently focused control in this session's Chromium page. Focus an input with browser_click first. Set clear to select all and replace the focused value. Text is never echoed in the result. Human takeover pauses agent input.",
		Required:    []string{"text"}, Readonly: false, Idempotent: false,
		SideEffectClass: security.SideReversible, EgressScope: "origin",
		DataClassification: string(security.ClassSensitive),
		Parameters:         json.RawMessage(`{"type":"object","properties":{"text":{"type":"string","minLength":1,"maxLength":4096,"description":"Unicode text to insert into the focused control."},"clear":{"type":"boolean","default":false,"description":"Select the focused editable value and replace it."}},"required":["text"],"additionalProperties":false}`),
		ExtractRequestResources: func(req Request) ([]string, error) {
			if _, err := parseBrowserTypeArgs(req.Args); err != nil {
				return nil, browserArgumentError(err)
			}
			return browserRequestOrigin(sessions, req)
		},
		Execute: func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
			opts, err := parseBrowserTypeArgs(raw)
			if err != nil {
				return nil, browserArgumentError(err)
			}
			if sessions == nil {
				return nil, browserUnavailable()
			}
			sessionID, err := browserSession(ctx)
			if err != nil {
				return nil, err
			}
			page, err := sessions.AgentType(ctx, sessionID, opts)
			if err != nil {
				return nil, browserToolError(err)
			}
			return browserPageResult(page)
		},
	}
}

type browserScrollArgs struct {
	X      *float64 `json:"x"`
	Y      *float64 `json:"y"`
	DeltaX float64  `json:"delta_x"`
	DeltaY *float64 `json:"delta_y"`
}

func parseBrowserScrollArgs(raw json.RawMessage) (browser.ScrollOptions, error) {
	var args browserScrollArgs
	if err := decodeBrowserArgs(raw, &args); err != nil {
		return browser.ScrollOptions{}, err
	}
	if args.DeltaY == nil {
		return browser.ScrollOptions{}, fmt.Errorf("delta_y is required")
	}
	opts := browser.ScrollOptions{DeltaX: args.DeltaX, DeltaY: *args.DeltaY}
	if args.X != nil {
		opts.X = *args.X
	}
	if args.Y != nil {
		opts.Y = *args.Y
	}
	if err := opts.Validate(); err != nil {
		return browser.ScrollOptions{}, err
	}
	return opts, nil
}

func browserScrollSpec(sessions *browser.Manager) Spec {
	return Spec{
		Name:        BrowserScrollName,
		Description: "Scroll this session's Chromium page with one wheel event. delta_y is required and at least one delta must be non-zero; positive Y scrolls down. X/Y default to the viewport center. Human takeover pauses agent input.",
		Required:    []string{"delta_y"}, Readonly: false, Idempotent: false,
		SideEffectClass: security.SideReversible, EgressScope: "origin",
		DataClassification: string(security.ClassSensitive),
		Parameters:         json.RawMessage(`{"type":"object","properties":{"x":{"type":"number","minimum":0,"maximum":1280},"y":{"type":"number","minimum":0,"maximum":1000},"delta_x":{"type":"number","minimum":-3000,"maximum":3000,"default":0},"delta_y":{"type":"number","minimum":-3000,"maximum":3000,"description":"Vertical wheel delta; positive scrolls down."}},"required":["delta_y"],"additionalProperties":false}`),
		ExtractRequestResources: func(req Request) ([]string, error) {
			if _, err := parseBrowserScrollArgs(req.Args); err != nil {
				return nil, browserArgumentError(err)
			}
			return browserRequestOrigin(sessions, req)
		},
		Execute: func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
			opts, err := parseBrowserScrollArgs(raw)
			if err != nil {
				return nil, browserArgumentError(err)
			}
			if sessions == nil {
				return nil, browserUnavailable()
			}
			sessionID, err := browserSession(ctx)
			if err != nil {
				return nil, err
			}
			page, err := sessions.AgentScroll(ctx, sessionID, opts)
			if err != nil {
				return nil, browserToolError(err)
			}
			return browserPageResult(page)
		},
	}
}

type browserReadDOMArgs struct {
	MaxNodes int `json:"max_nodes"`
	MaxBytes int `json:"max_bytes"`
}

func parseBrowserReadDOMArgs(raw json.RawMessage) (browser.DOMOptions, error) {
	var args browserReadDOMArgs
	if err := decodeBrowserArgs(raw, &args); err != nil {
		return browser.DOMOptions{}, err
	}
	return browser.DOMOptions{MaxNodes: args.MaxNodes, MaxBytes: args.MaxBytes}.Normalize()
}

func browserReadDOMSpec(sessions *browser.Manager) Spec {
	return Spec{
		Name:        BrowserReadDOMName,
		Description: "Read a bounded, compact accessibility/text view of this session's current Chromium main frame. Scripts, styles, hidden content, password values, and embedded frame documents are omitted. Returns url, title, text, truncated, nodes, and data_classification; credential-shaped content is redacted. Observation remains available during human control.",
		Required:    nil, Readonly: true, Idempotent: false,
		SideEffectClass: security.SideObservation, EgressScope: "origin",
		DataClassification: string(security.ClassSensitive),
		Parameters:         json.RawMessage(`{"type":"object","properties":{"max_nodes":{"type":"integer","minimum":1,"maximum":1000,"default":200,"description":"Maximum elements visited in the main frame."},"max_bytes":{"type":"integer","minimum":1,"maximum":65536,"default":32768,"description":"Maximum UTF-8 bytes in text."}},"additionalProperties":false}`),
		ExtractRequestResources: func(req Request) ([]string, error) {
			if _, err := parseBrowserReadDOMArgs(req.Args); err != nil {
				return nil, browserArgumentError(err)
			}
			return browserRequestOrigin(sessions, req)
		},
		Execute: func(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
			opts, err := parseBrowserReadDOMArgs(raw)
			if err != nil {
				return nil, browserArgumentError(err)
			}
			if sessions == nil {
				return nil, browserUnavailable()
			}
			sessionID, err := browserSession(ctx)
			if err != nil {
				return nil, err
			}
			snapshot, err := sessions.AgentReadDOM(ctx, sessionID, opts)
			if err != nil {
				return nil, browserToolError(err)
			}
			return browserDOMResult(snapshot, opts)
		},
	}
}

func browserDOMResult(snapshot browser.DOMSnapshot, opts browser.DOMOptions) (json.RawMessage, error) {
	redacted, err := redactBrowserResult(snapshot)
	if err != nil {
		return nil, err
	}
	var object map[string]any
	if err := json.Unmarshal(redacted, &object); err != nil {
		return nil, err
	}
	text, _ := object["text"].(string)
	if len(text) > opts.MaxBytes {
		end := opts.MaxBytes
		for end > 0 && !utf8.RuneStart(text[end]) {
			end--
		}
		object["text"] = text[:end]
		object["truncated"] = true
	}
	if snapshot.Nodes > opts.MaxNodes {
		object["nodes"] = opts.MaxNodes
		object["truncated"] = true
	} else if snapshot.Nodes < 0 {
		object["nodes"] = 0
	}
	return json.Marshal(object)
}
