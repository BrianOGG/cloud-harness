package browser

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/jpeg"
	"reflect"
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
		"format": "jpeg", "quality": 80, "maxWidth": 1280, "maxHeight": 800, "everyNthFrame": 1,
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
