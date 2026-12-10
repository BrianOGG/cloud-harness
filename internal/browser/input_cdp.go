package browser

import (
	"context"
	"fmt"
	"strings"
)

// DispatchInput injects one ordered batch through the target's CDP input
// domain. Validation happens before any event is sent so an invalid batch is
// never partially applied. This method is the reusable executor that later
// agent-side click/type/scroll tools must share rather than calling raw CDP.
func (r *chromiumRuntime) DispatchInput(ctx context.Context, events []InputEvent) error {
	if err := ValidateInputEvents(events); err != nil {
		return err
	}
	r.opMu.Lock()
	defer r.opMu.Unlock()
	return r.dispatchInputLocked(ctx, events)
}

// dispatchInputLocked is shared by human input and the agent interaction
// methods. The caller must hold opMu so a multi-event agent action and its
// post-action page read stay ordered with navigation, screenshots, and input.
func (r *chromiumRuntime) dispatchInputLocked(ctx context.Context, events []InputEvent) error {
	width, height := r.viewportSize()
	if err := validateInputEvents(events, width, height); err != nil {
		return err
	}
	if err := r.failure(); err != nil {
		return err
	}
	for _, event := range events {
		method, params, err := inputCDPCommand(event)
		if err != nil {
			return err
		}
		if err := r.conn.call(ctx, r.cdpSession, method, params, nil); err != nil {
			return fmt.Errorf("dispatch browser input: %w", err)
		}
	}
	return nil
}

func inputCDPCommand(event InputEvent) (string, map[string]any, error) {
	switch event.Type {
	case InputMouseMove, InputMouseDown, InputMouseUp:
		method := "Input.dispatchMouseEvent"
		eventType := "mouseMoved"
		if event.Type == InputMouseDown {
			eventType = "mousePressed"
		} else if event.Type == InputMouseUp {
			eventType = "mouseReleased"
		}
		params := map[string]any{
			"type": eventType, "x": event.X, "y": event.Y,
			"button": event.Button, "buttons": event.Buttons, "modifiers": event.Modifiers,
		}
		if event.Type != InputMouseMove {
			params["clickCount"] = event.ClickCount
		}
		return method, params, nil
	case InputWheel:
		return "Input.dispatchMouseEvent", map[string]any{
			"type": "mouseWheel", "x": event.X, "y": event.Y,
			"deltaX": event.DeltaX, "deltaY": event.DeltaY, "modifiers": event.Modifiers,
		}, nil
	case InputKeyDown, InputKeyUp:
		eventType := "rawKeyDown"
		if event.Type == InputKeyUp {
			eventType = "keyUp"
		}
		params := map[string]any{
			"type": eventType, "key": event.Key, "code": event.Code, "modifiers": event.Modifiers,
		}
		keyCode := event.WindowsVirtualKeyCode
		if keyCode == 0 {
			keyCode = deriveVirtualKeyCode(event.Key, event.Code)
		}
		if keyCode != 0 {
			params["windowsVirtualKeyCode"] = keyCode
			// nativeVirtualKeyCode is platform-specific, unlike the Windows code;
			// omit it rather than sending a value Chromium may interpret as a stuck key.
		}
		if len(event.Commands) != 0 {
			params["commands"] = event.Commands
		}
		return "Input.dispatchKeyEvent", params, nil
	case InputText:
		// insertText is intentionally separate from dispatchKeyEvent: it accepts
		// arbitrary Unicode text (including paste and completed CJK compositions)
		// without inventing a key sequence or exposing IME composition state.
		return "Input.insertText", map[string]any{"text": event.Text}, nil
	default:
		return "", nil, fmt.Errorf("unsupported browser input event type %q", event.Type)
	}
}

func deriveVirtualKeyCode(key, code string) int {
	if len(key) == 1 {
		c := key[0]
		switch {
		case c >= 'a' && c <= 'z':
			return int(c - 'a' + 65)
		case c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
			return int(c)
		case c == ' ':
			return 32
		}
		if punctuation, ok := punctuationVirtualKeyCodes[c]; ok {
			return punctuation
		}
	}
	if strings.HasPrefix(code, "Numpad") && len(code) == len("Numpad")+1 && code[len(code)-1] >= '0' && code[len(code)-1] <= '9' {
		return 96 + int(code[len(code)-1]-'0')
	}
	if vk, ok := namedVirtualKeyCodes[strings.ToLower(key)]; ok {
		return vk
	}
	if strings.HasPrefix(strings.ToLower(key), "f") {
		var number int
		if n, err := fmt.Sscanf(strings.ToLower(key), "f%d", &number); err == nil && n == 1 && number >= 1 && number <= 12 {
			return 111 + number
		}
	}
	return 0
}

var punctuationVirtualKeyCodes = map[byte]int{
	';': 186, '=': 187, ',': 188, '-': 189, '.': 190, '/': 191, '`': 192,
	'[': 219, '\\': 220, ']': 221, '\'': 222,
}

var namedVirtualKeyCodes = map[string]int{
	"backspace": 8, "tab": 9, "enter": 13, "shift": 16, "control": 17, "alt": 18,
	"pause": 19, "capslock": 20, "escape": 27, "pageup": 33, "pagedown": 34,
	"end": 35, "home": 36, "arrowleft": 37, "arrowup": 38, "arrowright": 39, "arrowdown": 40,
	"printscreen": 44, "insert": 45, "delete": 46, "meta": 91, "contextmenu": 93,
	"numlock": 144, "scrolllock": 145,
}
