package browser

import (
	"context"
	"encoding/json"
	"errors"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func TestInteractionOptionsReuseInputValidation(t *testing.T) {
	click, err := (ClickOptions{X: 10, Y: 20}).events()
	if err != nil {
		t.Fatal(err)
	}
	if len(click) != 3 || click[0].Type != InputMouseMove || click[1].Type != InputMouseDown || click[2].Type != InputMouseUp {
		t.Fatalf("click events = %+v", click)
	}
	if click[1].Button != "left" || click[1].ClickCount != 1 || click[1].Buttons != 1 || click[2].Buttons != 0 {
		t.Fatalf("click defaults = %+v", click[1])
	}

	typed, err := (TypeOptions{Text: "你好", Clear: true}).events()
	if err != nil {
		t.Fatal(err)
	}
	wantTypes := []InputEventType{InputKeyDown, InputKeyDown, InputKeyUp, InputKeyUp, InputKeyDown, InputKeyUp, InputText}
	if len(typed) != len(wantTypes) {
		t.Fatalf("typed events = %+v", typed)
	}
	for i, want := range wantTypes {
		if typed[i].Type != want {
			t.Fatalf("typed event %d = %s, want %s", i, typed[i].Type, want)
		}
	}
	modifierKey, modifierCode, modifier := selectAllChord()
	if typed[0].Key != modifierKey || typed[0].Code != modifierCode || typed[1].Modifiers != modifier || typed[len(typed)-1].Text != "你好" {
		t.Fatalf("typed events lost clear/text semantics: %+v", typed)
	}
	if runtime.GOOS == "darwin" && (len(typed[1].Commands) != 1 || typed[1].Commands[0] != "selectAll") {
		t.Fatalf("macOS clear did not use the selectAll editing command: %+v", typed[1])
	}

	scroll, err := (ScrollOptions{DeltaY: 240}).event()
	if err != nil {
		t.Fatal(err)
	}
	if scroll.X != browserViewportWidth/2 || scroll.Y != browserViewportHeight/2 || scroll.DeltaY != 240 {
		t.Fatalf("scroll defaults = %+v", scroll)
	}

	for _, opts := range []ClickOptions{{X: -1, Y: 1}, {X: browserViewportWidth + 1, Y: 1}, {X: 1, Y: 1, Button: "secondary"}, {X: 1, Y: 1, ClickCount: 4}} {
		if err := opts.Validate(); err == nil {
			t.Fatalf("accepted invalid click %+v", opts)
		}
	}
	for _, opts := range []TypeOptions{{}, {Text: "bad\x00text"}, {Text: strings.Repeat("x", MaxInputTextBytes+1)}} {
		if err := opts.Validate(); err == nil {
			t.Fatalf("accepted invalid type %+v", opts)
		}
	}
	for _, opts := range []ScrollOptions{{}, {DeltaY: maxInputWheelDelta + 1}, {DeltaX: 1, DeltaY: 0, X: -1}} {
		if err := opts.Validate(); err == nil {
			t.Fatalf("accepted invalid scroll %+v", opts)
		}
	}

	dom, err := (DOMOptions{}).Normalize()
	if err != nil || dom.MaxNodes != DefaultDOMMaxNodes || dom.MaxBytes != DefaultDOMMaxBytes {
		t.Fatalf("DOM defaults = %+v, %v", dom, err)
	}
	for _, opts := range []DOMOptions{{MaxNodes: -1}, {MaxNodes: MaxDOMMaxNodes + 1}, {MaxBytes: -1}, {MaxBytes: MaxDOMMaxBytes + 1}} {
		if _, err := opts.Normalize(); err == nil {
			t.Fatalf("accepted invalid DOM options %+v", opts)
		}
	}
}

func TestBoundDOMSnapshotNeverSplitsUTF8(t *testing.T) {
	opts := DOMOptions{MaxNodes: 3, MaxBytes: 6}
	got := boundDOMSnapshot(DOMSnapshot{Text: "你好世界", Nodes: 9}, opts)
	if got.Nodes != 3 || !got.Truncated || len(got.Text) > 6 || !utf8.ValidString(got.Text) {
		t.Fatalf("bounded snapshot = %+v", got)
	}
	if got.Text != "你好" {
		t.Fatalf("truncated text = %q, want two complete runes", got.Text)
	}
}

type interactionCDPConnection struct {
	mu      sync.Mutex
	calls   []fakeCDPCall
	handler func(context.Context, string, string, any, any) error
}

func (f *interactionCDPConnection) call(ctx context.Context, sessionID, method string, params any, out any) error {
	f.mu.Lock()
	f.calls = append(f.calls, fakeCDPCall{sessionID: sessionID, method: method, params: params})
	f.mu.Unlock()
	if f.handler != nil {
		return f.handler(ctx, sessionID, method, params, out)
	}
	return nil
}
func (f *interactionCDPConnection) closeWithError(error) {}
func (f *interactionCDPConnection) Close()               {}

func (f *interactionCDPConnection) reset() {
	f.mu.Lock()
	f.calls = nil
	f.mu.Unlock()
}

func (f *interactionCDPConnection) snapshot() []fakeCDPCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeCDPCall(nil), f.calls...)
}

func interactionPageHandler(_ context.Context, _, method string, _ any, out any) error {
	if method != "Target.getTargetInfo" {
		return nil
	}
	raw := json.RawMessage(`{"targetInfo":{"url":"https://example.com/","title":"fixture"}}`)
	return json.Unmarshal(raw, out)
}

func newInteractionTestRuntime(conn cdpConnection) *chromiumRuntime {
	return &chromiumRuntime{conn: conn, cdpSession: "page-session", done: make(chan struct{}), listeners: map[chan Frame]struct{}{}}
}

func TestChromiumClickTypeScrollUseWhitelistedCDP(t *testing.T) {
	conn := &interactionCDPConnection{handler: interactionPageHandler}
	rt := newInteractionTestRuntime(conn)
	if _, err := rt.Click(context.Background(), ClickOptions{X: 10, Y: 20, Button: "right", ClickCount: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Type(context.Background(), TypeOptions{Text: "hello", Clear: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.Scroll(context.Background(), ScrollOptions{DeltaY: 240}); err != nil {
		t.Fatal(err)
	}
	calls := conn.snapshot()
	if len(calls) == 0 {
		t.Fatal("no CDP calls")
	}
	for _, call := range calls {
		if call.method != "Target.getTargetInfo" && call.sessionID != "page-session" {
			t.Fatalf("wrong CDP session: %+v", call)
		}
		if call.method == "Target.getTargetInfo" && call.sessionID != "" {
			t.Fatalf("target info must use the browser session: %+v", call)
		}
		switch call.method {
		case "Input.dispatchMouseEvent", "Input.dispatchKeyEvent", "Input.insertText", "Target.getTargetInfo":
		default:
			t.Fatalf("unexpected CDP method %q", call.method)
		}
	}
	if calls[0].method != "Input.dispatchMouseEvent" || calls[0].params.(map[string]any)["type"] != "mouseMoved" {
		t.Fatalf("click did not start with mouse move: %+v", calls[0])
	}
	if calls[1].params.(map[string]any)["button"] != "right" || calls[1].params.(map[string]any)["clickCount"] != 2 {
		t.Fatalf("click options were not dispatched: %+v", calls[1])
	}
}

func TestChromiumViewportBoundsInputAndCentersDefaultScroll(t *testing.T) {
	conn := &interactionCDPConnection{handler: interactionPageHandler}
	rt := newInteractionTestRuntime(conn)
	if err := rt.SetViewport(context.Background(), 420, 640); err != nil {
		t.Fatal(err)
	}
	conn.reset()
	if _, err := rt.Scroll(context.Background(), ScrollOptions{DeltaY: 240}); err != nil {
		t.Fatal(err)
	}
	calls := conn.snapshot()
	if len(calls) == 0 || calls[0].method != "Input.dispatchMouseEvent" {
		t.Fatalf("scroll calls = %+v", calls)
	}
	params := calls[0].params.(map[string]any)
	if params["type"] != "mouseWheel" || params["x"] != 210.0 || params["y"] != 320.0 {
		t.Fatalf("default scroll did not target the resized viewport center: %#v", params)
	}
	if err := ValidateInputEvents([]InputEvent{{Type: InputMouseMove, X: 10, Y: 900, Button: "none"}}); err != nil {
		t.Fatalf("global validation rejects a coordinate valid in a tall viewport: %v", err)
	}
	if err := rt.DispatchInput(context.Background(), []InputEvent{{Type: InputMouseMove, X: 10, Y: 641, Button: "none"}}); err == nil {
		t.Fatal("accepted a pointer outside the resized viewport")
	}
	if err := rt.DispatchInput(context.Background(), []InputEvent{{Type: InputMouseMove, X: 10, Y: 639, Button: "none"}}); err != nil {
		t.Fatal(err)
	}
}

func TestChromiumReadDOMBoundsResponseAndHidesExceptions(t *testing.T) {
	conn := &interactionCDPConnection{handler: func(_ context.Context, _, method string, _ any, out any) error {
		if method != "Runtime.evaluate" {
			return nil
		}
		raw := json.RawMessage(`{"result":{"type":"object","value":{"url":"https://example.com/","title":"fixture","text":"你好世界你好世界","truncated":false,"nodes":99}}}`)
		return json.Unmarshal(raw, out)
	}}
	rt := newInteractionTestRuntime(conn)
	got, err := rt.ReadDOM(context.Background(), DOMOptions{MaxNodes: 3, MaxBytes: 5})
	if err != nil {
		t.Fatal(err)
	}
	if got.Nodes != 3 || !got.Truncated || len(got.Text) > 5 || !utf8.ValidString(got.Text) {
		t.Fatalf("ReadDOM = %+v", got)
	}
	calls := conn.snapshot()
	if len(calls) != 1 || calls[0].method != "Runtime.evaluate" {
		t.Fatalf("ReadDOM calls = %+v", calls)
	}
	expression := calls[0].params.(map[string]any)["expression"].(string)
	if !strings.Contains(expression, "const MAX_NODES = 3;") || !strings.Contains(expression, "const MAX_BYTES = 5;") {
		t.Fatalf("extractor did not receive bounds: %s", expression)
	}

	conn.handler = func(_ context.Context, _, method string, _ any, out any) error {
		raw := json.RawMessage(`{"result":{"type":"object","subtype":"error","description":"password=supersecret123456"},"exceptionDetails":{"text":"password=supersecret123456"}}`)
		return json.Unmarshal(raw, out)
	}
	if _, err := rt.ReadDOM(context.Background(), DOMOptions{}); err == nil || strings.Contains(err.Error(), "supersecret") {
		t.Fatalf("exception error leaked page data: %v", err)
	}
}

func TestChromiumReadDOMHonorsContextTimeout(t *testing.T) {
	conn := &interactionCDPConnection{handler: func(ctx context.Context, _, _ string, _ any, _ any) error {
		<-ctx.Done()
		return ctx.Err()
	}}
	rt := newInteractionTestRuntime(conn)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, err := rt.ReadDOM(ctx, DOMOptions{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ReadDOM timeout = %v", err)
	}
}
