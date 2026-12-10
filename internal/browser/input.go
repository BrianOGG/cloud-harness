package browser

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strings"
	"unicode/utf8"
)

const (
	// Input batching is deliberately small: input is interactive and a client
	// should never be able to queue an unbounded amount of work in one POST.
	MaxInputEventsPerBatch = 64
	MaxInputTextBytes      = 4096
	MaxInputBatchTextBytes = 8192
	maxInputKeyBytes       = 64
	maxInputCodeBytes      = 64
	maxInputTokenBytes     = 128
	maxInputWheelDelta     = 3000
)

type InputEventType string

const (
	InputMouseMove InputEventType = "mouse_move"
	InputMouseDown InputEventType = "mouse_down"
	InputMouseUp   InputEventType = "mouse_up"
	InputWheel     InputEventType = "wheel"
	InputKeyDown   InputEventType = "key_down"
	InputKeyUp     InputEventType = "key_up"
	InputText      InputEventType = "text"
)

// InputEvent is the backend's narrow, whitelisted representation of one user
// input event. It intentionally has no CDP method field: the executor alone
// chooses Input.dispatchMouseEvent, Input.dispatchKeyEvent, or Input.insertText.
type InputEvent struct {
	Type                  InputEventType
	X                     float64
	Y                     float64
	Button                string
	Buttons               int
	ClickCount            int
	Modifiers             int
	DeltaX                float64
	DeltaY                float64
	Key                   string
	Code                  string
	WindowsVirtualKeyCode int
	Text                  string
	// Commands carries whitelisted CDP editing commands for key events.
	Commands []string
}

type inputBatchWire struct {
	ControlToken string            `json:"control_token"`
	Events       []json.RawMessage `json:"events"`
}

type inputEventWire struct {
	Type                  string   `json:"type"`
	X                     *float64 `json:"x"`
	Y                     *float64 `json:"y"`
	Button                string   `json:"button"`
	Buttons               *int     `json:"buttons"`
	ClickCount            *int     `json:"click_count"`
	Modifiers             *int     `json:"modifiers"`
	DeltaX                *float64 `json:"delta_x"`
	DeltaY                *float64 `json:"delta_y"`
	Key                   string   `json:"key"`
	Code                  string   `json:"code"`
	WindowsVirtualKeyCode *int     `json:"windows_virtual_key_code"`
	Text                  string   `json:"text"`
	Commands              []string `json:"commands"`
}

var inputEventFields = map[InputEventType]map[string]bool{
	InputMouseMove: {"type": true, "x": true, "y": true, "button": true, "buttons": true, "modifiers": true},
	InputMouseDown: {"type": true, "x": true, "y": true, "button": true, "buttons": true, "click_count": true, "modifiers": true},
	InputMouseUp:   {"type": true, "x": true, "y": true, "button": true, "buttons": true, "click_count": true, "modifiers": true},
	InputWheel:     {"type": true, "x": true, "y": true, "delta_x": true, "delta_y": true, "modifiers": true},
	InputKeyDown:   {"type": true, "key": true, "code": true, "windows_virtual_key_code": true, "modifiers": true, "commands": true},
	InputKeyUp:     {"type": true, "key": true, "code": true, "windows_virtual_key_code": true, "modifiers": true},
	InputText:      {"type": true, "text": true},
}

// ParseInputBatch decodes and validates the authenticated browser input POST
// body. Validation is intentionally strict: unknown top-level or event fields,
// including anything resembling a caller-selected CDP method, are rejected.
func ParseInputBatch(data []byte) (string, []InputEvent, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var body inputBatchWire
	if err := decoder.Decode(&body); err != nil {
		return "", nil, fmt.Errorf("invalid browser input body: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return "", nil, fmt.Errorf("invalid browser input body: trailing JSON data")
	}
	if err := validateControlTokenBody(body.ControlToken); err != nil {
		return "", nil, err
	}
	if len(body.Events) == 0 {
		return "", nil, fmt.Errorf("browser input batch contains no events")
	}
	if len(body.Events) > MaxInputEventsPerBatch {
		return "", nil, fmt.Errorf("browser input batch exceeds %d events", MaxInputEventsPerBatch)
	}
	events := make([]InputEvent, 0, len(body.Events))
	for _, raw := range body.Events {
		event, err := parseInputEvent(raw)
		if err != nil {
			return "", nil, err
		}
		events = append(events, event)
	}
	if err := ValidateInputEvents(events); err != nil {
		return "", nil, err
	}
	return body.ControlToken, events, nil
}

func validateControlTokenBody(token string) error {
	if token == "" {
		return fmt.Errorf("browser input requires a control token")
	}
	if len(token) > maxInputTokenBytes || strings.IndexFunc(token, func(r rune) bool { return r <= ' ' || r == 0x7f }) >= 0 {
		return fmt.Errorf("invalid browser control token")
	}
	return nil
}

func parseInputEvent(raw json.RawMessage) (InputEvent, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return InputEvent{}, fmt.Errorf("invalid browser input event: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var wire inputEventWire
	if err := decoder.Decode(&wire); err != nil {
		return InputEvent{}, fmt.Errorf("invalid browser input event: %w", err)
	}
	eventType := InputEventType(wire.Type)
	allowed, ok := inputEventFields[eventType]
	if !ok {
		return InputEvent{}, fmt.Errorf("unsupported browser input event type %q", wire.Type)
	}
	for name := range fields {
		if !allowed[name] {
			return InputEvent{}, fmt.Errorf("field %q is not valid for browser input event %q", name, wire.Type)
		}
	}
	event := InputEvent{Type: eventType, Button: wire.Button, Key: wire.Key, Code: wire.Code, Text: wire.Text, Commands: wire.Commands}
	if wire.X != nil {
		event.X = *wire.X
	}
	if wire.Y != nil {
		event.Y = *wire.Y
	}
	if wire.Buttons != nil {
		event.Buttons = *wire.Buttons
	}
	if wire.ClickCount != nil {
		event.ClickCount = *wire.ClickCount
	}
	if wire.Modifiers != nil {
		event.Modifiers = *wire.Modifiers
	}
	if wire.DeltaX != nil {
		event.DeltaX = *wire.DeltaX
	}
	if wire.DeltaY != nil {
		event.DeltaY = *wire.DeltaY
	}
	if wire.WindowsVirtualKeyCode != nil {
		event.WindowsVirtualKeyCode = *wire.WindowsVirtualKeyCode
	}

	switch eventType {
	case InputMouseMove, InputMouseDown, InputMouseUp, InputWheel:
		if wire.X == nil || wire.Y == nil {
			return InputEvent{}, fmt.Errorf("browser input event %q requires x and y", eventType)
		}
	case InputKeyDown, InputKeyUp:
		if wire.Key == "" {
			return InputEvent{}, fmt.Errorf("browser input event %q requires key", eventType)
		}
	case InputText:
		if wire.Text == "" {
			return InputEvent{}, fmt.Errorf("browser input text event requires text")
		}
	}
	if eventType == InputMouseDown || eventType == InputMouseUp {
		if event.ClickCount == 0 {
			event.ClickCount = 1
		}
		if event.Button == "" {
			event.Button = "left"
		}
	}
	if eventType == InputMouseMove && event.Button == "" {
		event.Button = "none"
	}
	return event, nil
}

// ValidateInputEvents checks the typed representation before dispatch. It is
// exported so future agent-side input tools reuse exactly the same executor
// and validation path as human input.
func ValidateInputEvents(events []InputEvent) error {
	return validateInputEvents(events, browserMaxViewportWidth, browserMaxViewportHeight)
}

func validateInputEvents(events []InputEvent, viewportWidth, viewportHeight int) error {
	if len(events) == 0 {
		return fmt.Errorf("browser input batch contains no events")
	}
	if len(events) > MaxInputEventsPerBatch {
		return fmt.Errorf("browser input batch exceeds %d events", MaxInputEventsPerBatch)
	}
	totalText := 0
	for _, event := range events {
		if event.Modifiers < 0 || event.Modifiers > 0x0f {
			return fmt.Errorf("browser input modifier bits are out of range")
		}
		if len(event.Commands) != 0 && event.Type != InputKeyDown {
			return fmt.Errorf("browser input editing command is not allowed")
		}
		switch event.Type {
		case InputMouseMove, InputMouseDown, InputMouseUp, InputWheel:
			if !finite(event.X) || !finite(event.Y) || event.X < 0 || event.Y < 0 || event.X > float64(viewportWidth) || event.Y > float64(viewportHeight) {
				return fmt.Errorf("browser input coordinates are outside the viewport")
			}
		}
		switch event.Type {
		case InputMouseMove, InputMouseDown, InputMouseUp:
			if !validMouseButton(event.Button) {
				return fmt.Errorf("browser input mouse button %q is not allowed", event.Button)
			}
			if event.Buttons < 0 || event.Buttons > 0x1f {
				return fmt.Errorf("browser input mouse buttons bitmask is out of range")
			}
			if event.ClickCount < 0 || event.ClickCount > 3 {
				return fmt.Errorf("browser input click count is out of range")
			}
			if event.Type != InputMouseMove && (event.ClickCount < 1 || event.Button == "none") {
				return fmt.Errorf("browser mouse click requires a button and click count")
			}
		case InputWheel:
			if !finite(event.DeltaX) || !finite(event.DeltaY) || math.Abs(event.DeltaX) > maxInputWheelDelta || math.Abs(event.DeltaY) > maxInputWheelDelta {
				return fmt.Errorf("browser input wheel delta is out of range")
			}
			if event.DeltaX == 0 && event.DeltaY == 0 {
				return fmt.Errorf("browser input wheel event requires a non-zero delta")
			}
		case InputKeyDown, InputKeyUp:
			if len(event.Commands) != 0 && (event.Type != InputKeyDown || len(event.Commands) != 1 || event.Commands[0] != "selectAll") {
				return fmt.Errorf("browser input editing command is not allowed")
			}
			if event.Key == "" || len(event.Key) > maxInputKeyBytes || len(event.Code) > maxInputCodeBytes || !utf8.ValidString(event.Key) || !utf8.ValidString(event.Code) {
				return fmt.Errorf("browser input key or code is invalid")
			}
			if strings.IndexFunc(event.Key, func(r rune) bool { return r == 0 }) >= 0 || strings.IndexFunc(event.Code, func(r rune) bool { return r == 0 }) >= 0 {
				return fmt.Errorf("browser input key or code is invalid")
			}
			if event.WindowsVirtualKeyCode < 0 || event.WindowsVirtualKeyCode > 255 {
				return fmt.Errorf("browser input virtual key code is out of range")
			}
		case InputText:
			if event.Text == "" || len(event.Text) > MaxInputTextBytes || !utf8.ValidString(event.Text) || strings.IndexByte(event.Text, 0) >= 0 {
				return fmt.Errorf("browser input text is invalid")
			}
			totalText += len(event.Text)
		default:
			return fmt.Errorf("unsupported browser input event type %q", event.Type)
		}
	}
	if totalText > MaxInputBatchTextBytes {
		return fmt.Errorf("browser input batch text exceeds %d bytes", MaxInputBatchTextBytes)
	}
	return nil
}

func finite(value float64) bool { return !math.IsNaN(value) && !math.IsInf(value, 0) }

func validMouseButton(button string) bool {
	switch button {
	case "none", "left", "right", "middle", "back", "forward":
		return true
	default:
		return false
	}
}
