package browser

import (
	"strings"
	"testing"
)

func TestParseInputBatchAcceptsWhitelistedEvents(t *testing.T) {
	token, events, err := ParseInputBatch([]byte(`{
		"control_token":"0123456789abcdef",
		"events":[
			{"type":"mouse_move","x":10.5,"y":20,"buttons":1,"modifiers":8},
			{"type":"mouse_down","x":10.5,"y":20,"button":"left","buttons":1,"click_count":1,"modifiers":8},
			{"type":"mouse_up","x":10.5,"y":20,"button":"left","buttons":0,"click_count":1},
			{"type":"wheel","x":100,"y":100,"delta_x":0,"delta_y":240},
			{"type":"key_down","key":"Enter","code":"Enter","windows_virtual_key_code":13},
			{"type":"key_up","key":"Enter","code":"Enter","windows_virtual_key_code":13},
			{"type":"text","text":"你好，world"}
		]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if token != "0123456789abcdef" || len(events) != 7 {
		t.Fatalf("token=%q events=%d", token, len(events))
	}
	if events[0].Type != InputMouseMove || events[0].X != 10.5 || events[0].Y != 20 || events[0].Modifiers != 8 {
		t.Fatalf("mouse move = %+v", events[0])
	}
	if events[3].Type != InputWheel || events[3].DeltaY != 240 {
		t.Fatalf("wheel = %+v", events[3])
	}
	if events[6].Type != InputText || events[6].Text != "你好，world" {
		t.Fatalf("text = %+v", events[6])
	}
}

func TestParseInputBatchRejectsUnknownFieldsAndCDPMethods(t *testing.T) {
	for name, body := range map[string]string{
		"top_level_unknown": `{"control_token":"token","events":[],"method":"Runtime.evaluate"}`,
		"event_unknown":     `{"control_token":"token","events":[{"type":"text","text":"x","method":"Runtime.evaluate"}]}`,
		"event_cdp_params":  `{"control_token":"token","events":[{"type":"text","text":"x","params":{"expression":"1"}}]}`,
		"irrelevant_field":  `{"control_token":"token","events":[{"type":"text","text":"x","x":1}]}`,
		"unknown_type":      `{"control_token":"token","events":[{"type":"runtime_evaluate","expression":"1"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := ParseInputBatch([]byte(body)); err == nil {
				t.Fatal("accepted a non-whitelisted input batch")
			}
		})
	}
}

func TestInputValidationBoundaries(t *testing.T) {
	validMouse := func() InputEvent {
		return InputEvent{Type: InputMouseDown, X: 1, Y: 1, Button: "left", Buttons: 1, ClickCount: 1}
	}
	for name, mutate := range map[string]func(*InputEvent){
		"negative_x":      func(e *InputEvent) { e.X = -0.1 },
		"x_beyond_width":  func(e *InputEvent) { e.X = browserMaxViewportWidth + 0.1 },
		"negative_y":      func(e *InputEvent) { e.Y = -1 },
		"y_beyond_height": func(e *InputEvent) { e.Y = browserMaxViewportHeight + 1 },
		"bad_button":      func(e *InputEvent) { e.Button = "secondary" },
		"bad_buttons":     func(e *InputEvent) { e.Buttons = 32 },
		"bad_click_count": func(e *InputEvent) { e.ClickCount = 4 },
		"bad_modifier":    func(e *InputEvent) { e.Modifiers = 16 },
	} {
		t.Run(name, func(t *testing.T) {
			event := validMouse()
			mutate(&event)
			if err := ValidateInputEvents([]InputEvent{event}); err == nil {
				t.Fatalf("accepted %+v", event)
			}
		})
	}

	for name, event := range map[string]InputEvent{
		"wheel_cap":      {Type: InputWheel, X: 1, Y: 1, DeltaY: maxInputWheelDelta + 1},
		"wheel_zero":     {Type: InputWheel, X: 1, Y: 1},
		"long_key":       {Type: InputKeyDown, Key: strings.Repeat("a", maxInputKeyBytes+1)},
		"bad_vk":         {Type: InputKeyDown, Key: "Enter", WindowsVirtualKeyCode: 256},
		"long_text":      {Type: InputText, Text: strings.Repeat("x", MaxInputTextBytes+1)},
		"nul_text":       {Type: InputText, Text: "bad\x00text"},
		"empty_text":     {Type: InputText},
		"unknown_action": {Type: InputEventType("evaluate")},
	} {
		t.Run(name, func(t *testing.T) {
			if err := ValidateInputEvents([]InputEvent{event}); err == nil {
				t.Fatalf("accepted %+v", event)
			}
		})
	}

	if err := ValidateInputEvents([]InputEvent{}); err == nil {
		t.Fatal("accepted an empty batch")
	}
	if err := ValidateInputEvents(make([]InputEvent, MaxInputEventsPerBatch+1)); err == nil {
		t.Fatal("accepted an oversized batch")
	}
	if err := ValidateInputEvents([]InputEvent{
		{Type: InputText, Text: strings.Repeat("x", MaxInputTextBytes)},
		{Type: InputText, Text: strings.Repeat("x", MaxInputTextBytes)},
		{Type: InputText, Text: "x"},
	}); err == nil {
		t.Fatal("accepted oversized cumulative text")
	}
}

func TestParseInputEventDefaults(t *testing.T) {
	_, events, err := ParseInputBatch([]byte(`{"control_token":"token","events":[{"type":"mouse_down","x":1,"y":1},{"type":"mouse_move","x":1,"y":1}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if events[0].Button != "left" || events[0].ClickCount != 1 {
		t.Fatalf("mouse down defaults = %+v", events[0])
	}
	if events[1].Button != "none" {
		t.Fatalf("mouse move default = %+v", events[1])
	}
}
