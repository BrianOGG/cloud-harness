package browser

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDevToolsPathFromListeningLine(t *testing.T) {
	stderr := &tailBuffer{}
	_, _ = stderr.Write([]byte("noise\nDevTools listening on ws://127.0.0.1:43593/devtools/browser/e87133a0-a681-44e3-8129-9d6a988b0c6f\nmore\n"))
	path, ok := devToolsPathFromListeningLine(stderr, 43593)
	if !ok || path != "/devtools/browser/e87133a0-a681-44e3-8129-9d6a988b0c6f" {
		t.Fatalf("path=%q ok=%v", path, ok)
	}
	if _, ok := devToolsPathFromListeningLine(stderr, 1234); ok {
		t.Fatal("accepted a DevTools URL for a different port")
	}
	foreign := &tailBuffer{}
	_, _ = foreign.Write([]byte("DevTools listening on ws://192.168.1.1:43593/devtools/browser/abcd\n"))
	if _, ok := devToolsPathFromListeningLine(foreign, 43593); ok {
		t.Fatal("accepted a non-loopback DevTools URL")
	}
}

type fakeCDPCall struct {
	sessionID string
	method    string
	params    any
}

type fakeCDPConnection struct {
	mu    sync.Mutex
	calls []fakeCDPCall
}

var _ cdpConnection = (*fakeCDPConnection)(nil)

func (f *fakeCDPConnection) call(_ context.Context, sessionID, method string, params any, _ any) error {
	f.mu.Lock()
	f.calls = append(f.calls, fakeCDPCall{sessionID: sessionID, method: method, params: params})
	f.mu.Unlock()
	return nil
}

func (f *fakeCDPConnection) closeWithError(error) {}

func (f *fakeCDPConnection) Close() {}

func (f *fakeCDPConnection) waitForCall(t *testing.T, method string) fakeCDPCall {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		f.mu.Lock()
		for _, call := range f.calls {
			if call.method == method {
				f.mu.Unlock()
				return call
			}
		}
		f.mu.Unlock()
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for CDP call %s", method)
	return fakeCDPCall{}
}

func newScreencastTestRuntime(conn *fakeCDPConnection) *chromiumRuntime {
	return &chromiumRuntime{
		conn: conn, cdpSession: "page-session", done: make(chan struct{}), listeners: map[chan Frame]struct{}{},
	}
}

func TestSubscribeFramesStartsScreencastAtViewportSize(t *testing.T) {
	conn := &fakeCDPConnection{}
	rt := newScreencastTestRuntime(conn)
	ctx, cancel := context.WithCancel(context.Background())
	frames, err := rt.SubscribeFrames(ctx)
	if err != nil {
		t.Fatal(err)
	}
	call := conn.waitForCall(t, "Page.startScreencast")
	if call.sessionID != "page-session" {
		t.Fatalf("screencast session = %q", call.sessionID)
	}
	want := map[string]any{
		"format": "jpeg", "quality": 80, "maxWidth": 1280, "maxHeight": 1000, "everyNthFrame": 1,
	}
	if !reflect.DeepEqual(call.params, want) {
		t.Fatalf("startScreencast params = %#v, want %#v", call.params, want)
	}
	cancel()
	conn.waitForCall(t, "Page.stopScreencast")
	select {
	case _, ok := <-frames:
		if ok {
			t.Fatal("frame channel received an unexpected frame")
		}
	case <-time.After(time.Second):
		t.Fatal("frame channel was not closed after unsubscribe")
	}
}

func TestSetViewportAppliesBoundedMetricsOverride(t *testing.T) {
	conn := &fakeCDPConnection{}
	rt := newScreencastTestRuntime(conn)
	if err := rt.SetViewport(context.Background(), 420, 640); err != nil {
		t.Fatal(err)
	}
	call := conn.waitForCall(t, "Emulation.setDeviceMetricsOverride")
	want := map[string]any{"width": 420, "height": 640, "deviceScaleFactor": 1, "mobile": false}
	if call.sessionID != "page-session" || !reflect.DeepEqual(call.params, want) {
		t.Fatalf("viewport override = %#v session %q, want %#v", call.params, call.sessionID, want)
	}
	if err := rt.SetViewport(context.Background(), 120, 640); err == nil {
		t.Fatal("accepted an undersized viewport")
	}
	if err := rt.SetViewport(context.Background(), 420, 1400); err == nil {
		t.Fatal("accepted an oversized viewport")
	}
}

func testJPEG(t *testing.T, width, height int) []byte {
	t.Helper()
	var encoded bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	if err := jpeg.Encode(&encoded, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return encoded.Bytes()
}

func screencastEventParams(t *testing.T, sessionID int, data []byte, deviceWidth, deviceHeight int) json.RawMessage {
	t.Helper()
	params, err := json.Marshal(map[string]any{
		"sessionId": sessionID,
		"data":      base64.StdEncoding.EncodeToString(data),
		"metadata":  map[string]any{"deviceWidth": deviceWidth, "deviceHeight": deviceHeight},
	})
	if err != nil {
		t.Fatal(err)
	}
	return params
}

func TestScreencastFrameSeparatesViewportAndEncodedImageSize(t *testing.T) {
	conn := &fakeCDPConnection{}
	rt := newScreencastTestRuntime(conn)
	ch := make(chan Frame, 1)
	rt.listeners[ch] = struct{}{}
	encoded := testJPEG(t, 8, 5)
	rt.handleEvent(cdpEvent{
		Method: "Page.screencastFrame", SessionID: "page-session",
		Params: screencastEventParams(t, 7, encoded, 1280, 800),
	})
	select {
	case frame := <-ch:
		if !bytes.Equal(frame.Data, encoded) || frame.MediaType != "image/jpeg" {
			t.Fatalf("frame image data/media type = %d bytes %q", len(frame.Data), frame.MediaType)
		}
		if frame.ViewportWidth != 1280 || frame.ViewportHeight != 800 {
			t.Fatalf("viewport metadata = %dx%d", frame.ViewportWidth, frame.ViewportHeight)
		}
		if frame.ImageWidth != 8 || frame.ImageHeight != 5 {
			t.Fatalf("encoded image metadata = %dx%d", frame.ImageWidth, frame.ImageHeight)
		}
	case <-time.After(time.Second):
		t.Fatal("screencast frame was not forwarded")
	}
	ack := conn.waitForCall(t, "Page.screencastFrameAck")
	params, ok := ack.params.(map[string]any)
	if !ok || params["sessionId"] != 7 {
		t.Fatalf("screencast ack params = %#v", ack.params)
	}
}

func TestScreencastFrameDropsInvalidImage(t *testing.T) {
	conn := &fakeCDPConnection{}
	rt := newScreencastTestRuntime(conn)
	ch := make(chan Frame, 1)
	rt.listeners[ch] = struct{}{}
	rt.handleEvent(cdpEvent{
		Method: "Page.screencastFrame", SessionID: "page-session",
		Params: screencastEventParams(t, 8, []byte("not a jpeg"), 1280, 800),
	})
	select {
	case frame := <-ch:
		t.Fatalf("invalid image was forwarded: %+v", frame)
	default:
	}
	conn.waitForCall(t, "Page.screencastFrameAck")
}

func TestDispatchInputUsesOnlyWhitelistedCDPInputCommands(t *testing.T) {
	conn := &fakeCDPConnection{}
	rt := newScreencastTestRuntime(conn)
	events := []InputEvent{
		{Type: InputMouseMove, X: 10.5, Y: 20, Button: "none", Buttons: 1, Modifiers: 8},
		{Type: InputMouseDown, X: 10.5, Y: 20, Button: "left", Buttons: 1, ClickCount: 2, Modifiers: 8},
		{Type: InputWheel, X: 100, Y: 120, DeltaX: -12.5, DeltaY: 240, Modifiers: 2},
		{Type: InputKeyDown, Key: "a", Code: "KeyA"},
		{Type: InputKeyUp, Key: "Enter", Code: "Enter"},
		{Type: InputText, Text: "你好"},
	}
	if err := rt.DispatchInput(context.Background(), events); err != nil {
		t.Fatal(err)
	}
	conn.mu.Lock()
	calls := append([]fakeCDPCall(nil), conn.calls...)
	conn.mu.Unlock()
	if len(calls) != len(events) {
		t.Fatalf("CDP calls = %d, want %d: %#v", len(calls), len(events), calls)
	}
	for i, method := range []string{
		"Input.dispatchMouseEvent", "Input.dispatchMouseEvent", "Input.dispatchMouseEvent",
		"Input.dispatchKeyEvent", "Input.dispatchKeyEvent", "Input.insertText",
	} {
		if calls[i].method != method || calls[i].sessionID != "page-session" {
			t.Fatalf("call %d = %s session %q", i, calls[i].method, calls[i].sessionID)
		}
	}
	move := calls[0].params.(map[string]any)
	if move["type"] != "mouseMoved" || move["x"] != 10.5 || move["y"] != 20.0 || move["button"] != "none" || move["buttons"] != 1 || move["modifiers"] != 8 {
		t.Fatalf("mouse move params = %#v", move)
	}
	down := calls[1].params.(map[string]any)
	if down["type"] != "mousePressed" || down["clickCount"] != 2 || down["button"] != "left" {
		t.Fatalf("mouse down params = %#v", down)
	}
	wheel := calls[2].params.(map[string]any)
	if wheel["type"] != "mouseWheel" || wheel["deltaX"] != -12.5 || wheel["deltaY"] != 240.0 {
		t.Fatalf("wheel deltas were not dispatched exactly: %#v", wheel)
	}
	keyDown := calls[3].params.(map[string]any)
	if keyDown["type"] != "rawKeyDown" || keyDown["key"] != "a" || keyDown["code"] != "KeyA" || keyDown["windowsVirtualKeyCode"] != 65 {
		t.Fatalf("key down params = %#v", keyDown)
	}
	if _, present := keyDown["nativeVirtualKeyCode"]; present {
		t.Fatalf("key down mirrored the Windows code into nativeVirtualKeyCode: %#v", keyDown)
	}
	keyUp := calls[4].params.(map[string]any)
	if keyUp["type"] != "keyUp" || keyUp["key"] != "Enter" || keyUp["windowsVirtualKeyCode"] != 13 {
		t.Fatalf("key up params = %#v", keyUp)
	}
	text := calls[5].params.(map[string]any)
	if len(text) != 1 || text["text"] != "你好" {
		t.Fatalf("insertText params = %#v", text)
	}
}

func TestDispatchInputValidatesWholeBatchBeforeSending(t *testing.T) {
	conn := &fakeCDPConnection{}
	rt := newScreencastTestRuntime(conn)
	err := rt.DispatchInput(context.Background(), []InputEvent{
		{Type: InputMouseMove, X: 1, Y: 1, Button: "none"},
		{Type: InputMouseMove, X: browserViewportWidth + 1, Y: 1, Button: "none"},
	})
	if err == nil {
		t.Fatal("accepted invalid coordinates")
	}
	conn.mu.Lock()
	defer conn.mu.Unlock()
	if len(conn.calls) != 0 {
		t.Fatalf("invalid batch was partially dispatched: %#v", conn.calls)
	}
}

func TestResolveRuntimeBaseDirForSnapChromium(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skip("no home directory")
	}
	base, relocated := resolveRuntimeBaseDir("/snap/bin/chromium", filepath.Join(home, ".config", "cloud-harness", "browser"))
	wantPrefix := filepath.Join(home, "snap", "chromium", "common", "cloud-harness-browser-")
	if !strings.HasPrefix(base, wantPrefix) || relocated != base {
		t.Fatalf("snap relocation = (%q, %q), want prefix %q", base, relocated, wantPrefix)
	}
	// Already inside ~/snap/chromium/common is kept as-is.
	already := filepath.Join(home, "snap", "chromium", "common", "custom")
	if got, rel := resolveRuntimeBaseDir("/snap/bin/chromium", already); got != already || rel != "" {
		t.Fatalf("already-inside-snap = (%q, %q), want (%q, \"\")", got, rel, already)
	}
	// Non-snap binary keeps configuredBaseDir untouched.
	nonSnap := filepath.Join(t.TempDir(), "google-chrome")
	if err := os.WriteFile(nonSnap, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfgDir := filepath.Join(home, ".config", "cloud-harness", "browser")
	if got, rel := resolveRuntimeBaseDir(nonSnap, cfgDir); got != cfgDir || rel != "" {
		t.Fatalf("non-snap = (%q, %q), want (%q, \"\")", got, rel, cfgDir)
	}
	// Wrapper script calling /snap/bin/chromium is detected as Snap.
	wrapper := filepath.Join(t.TempDir(), "chromium-browser")
	if err := os.WriteFile(wrapper, []byte("#!/bin/sh\nexec /snap/bin/chromium \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if name, ok := snapPackageName(wrapper); !ok || name != "chromium" {
		t.Fatalf("wrapper snapPackageName = (%q, %v), want (chromium, true)", name, ok)
	}
}
