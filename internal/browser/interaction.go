package browser

import (
	"fmt"
	"runtime"
	"time"
	"unicode/utf8"
)

const (
	DefaultDOMMaxNodes = 200
	MaxDOMMaxNodes     = 1000
	DefaultDOMMaxBytes = 32 << 10
	MaxDOMMaxBytes     = 64 << 10
	domReadTimeout     = 5 * time.Second
)

// Validate applies click defaults and reuses the human-input validator so the
// agent cannot broaden coordinates, buttons, or click counts.
func (o ClickOptions) Validate() error {
	opts := o
	if opts.Button == "" {
		opts.Button = "left"
	}
	if opts.ClickCount == 0 {
		opts.ClickCount = 1
	}
	_, err := opts.events()
	return err
}

func (o ClickOptions) events() ([]InputEvent, error) {
	opts := o
	if opts.Button == "" {
		opts.Button = "left"
	}
	if opts.ClickCount == 0 {
		opts.ClickCount = 1
	}
	pressed := 0
	switch opts.Button {
	case "left":
		pressed = 1
	case "right":
		pressed = 2
	case "middle":
		pressed = 4
	case "back":
		pressed = 8
	case "forward":
		pressed = 16
	}
	events := []InputEvent{
		{Type: InputMouseMove, X: opts.X, Y: opts.Y, Button: "none"},
		{Type: InputMouseDown, X: opts.X, Y: opts.Y, Button: opts.Button, Buttons: pressed, ClickCount: opts.ClickCount},
		{Type: InputMouseUp, X: opts.X, Y: opts.Y, Button: opts.Button, Buttons: 0, ClickCount: opts.ClickCount},
	}
	if err := ValidateInputEvents(events); err != nil {
		return nil, err
	}
	return events, nil
}

// Validate applies type defaults and validates the complete ordered batch,
// including optional select-all/backspace, before any CDP command is sent.
func (o TypeOptions) Validate() error {
	_, err := o.events()
	return err
}

func selectAllChord() (key, code string, modifiers int) {
	if runtime.GOOS == "darwin" {
		return "Meta", "MetaLeft", 4
	}
	return "Control", "ControlLeft", 2
}

func (o TypeOptions) events() ([]InputEvent, error) {
	events := make([]InputEvent, 0, 8)
	if o.Clear {
		modifierKey, modifierCode, modifier := selectAllChord()
		selectAll := InputEvent{Type: InputKeyDown, Key: "a", Code: "KeyA", Modifiers: modifier}
		if runtime.GOOS == "darwin" {
			// Chromium does not synthesize the macOS select-all editing command from
			// injected modifier state alone. CDP exposes it explicitly for macOS.
			selectAll.Commands = []string{"selectAll"}
		}
		events = append(events,
			InputEvent{Type: InputKeyDown, Key: modifierKey, Code: modifierCode},
			selectAll,
			InputEvent{Type: InputKeyUp, Key: "a", Code: "KeyA", Modifiers: modifier},
			InputEvent{Type: InputKeyUp, Key: modifierKey, Code: modifierCode},
			InputEvent{Type: InputKeyDown, Key: "Backspace", Code: "Backspace"},
			InputEvent{Type: InputKeyUp, Key: "Backspace", Code: "Backspace"},
		)
	}
	events = append(events, InputEvent{Type: InputText, Text: o.Text})
	if err := ValidateInputEvents(events); err != nil {
		return nil, err
	}
	return events, nil
}

// Validate applies scroll defaults and enforces the same per-event bounds as
// authenticated human wheel input.
func (o ScrollOptions) Validate() error {
	_, err := o.event()
	return err
}

func (o ScrollOptions) event() (InputEvent, error) {
	opts := o
	if opts.X == 0 && opts.Y == 0 {
		opts.X, opts.Y = browserViewportWidth/2, browserViewportHeight/2
	}
	event := InputEvent{Type: InputWheel, X: opts.X, Y: opts.Y, DeltaX: opts.DeltaX, DeltaY: opts.DeltaY}
	if err := ValidateInputEvents([]InputEvent{event}); err != nil {
		return InputEvent{}, err
	}
	return event, nil
}

// Normalize fills DOM defaults without allowing callers to raise the caps.
func (o DOMOptions) Normalize() (DOMOptions, error) {
	if o.MaxNodes == 0 {
		o.MaxNodes = DefaultDOMMaxNodes
	}
	if o.MaxBytes == 0 {
		o.MaxBytes = DefaultDOMMaxBytes
	}
	if o.MaxNodes < 1 || o.MaxNodes > MaxDOMMaxNodes {
		return DOMOptions{}, fmt.Errorf("max_nodes must be between 1 and %d", MaxDOMMaxNodes)
	}
	if o.MaxBytes < 1 || o.MaxBytes > MaxDOMMaxBytes {
		return DOMOptions{}, fmt.Errorf("max_bytes must be between 1 and %d", MaxDOMMaxBytes)
	}
	return o, nil
}

// boundDOMSnapshot is a defense-in-depth Go boundary around Runtime.evaluate.
// It keeps a malformed or compromised CDP response from bypassing the advertised
// node/UTF-8 byte limits and never splits a rune.
func boundDOMSnapshot(snapshot DOMSnapshot, opts DOMOptions) DOMSnapshot {
	if snapshot.Nodes < 0 {
		snapshot.Nodes = 0
	}
	if snapshot.Nodes > opts.MaxNodes {
		snapshot.Nodes = opts.MaxNodes
		snapshot.Truncated = true
	}
	if len(snapshot.Text) <= opts.MaxBytes {
		return snapshot
	}
	text := snapshot.Text
	end := opts.MaxBytes
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	snapshot.Text = text[:end]
	snapshot.Truncated = true
	return snapshot
}
