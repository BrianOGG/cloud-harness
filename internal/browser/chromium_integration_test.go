package browser

import (
	"bytes"
	"context"
	"fmt"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestChromiumNavigateScreencastAndScreenshot(t *testing.T) {
	t.Run("standard", func(t *testing.T) { testChromiumScreencast(t, 1) })
	t.Run("desktop", func(t *testing.T) { testChromiumScreencast(t, 2) })
}

func testChromiumScreencast(t *testing.T, ratio int) {
	if _, err := FindBinary(""); err != nil {
		t.Skip(err)
	}
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		// Linux scrollbars otherwise reserve 15px of the full-page content width.
		_, _ = fmt.Fprint(w, `<!doctype html><title>Harness browser test</title>
<style>html{scrollbar-width:none}::-webkit-scrollbar{display:none}</style>
<body style="margin:0;background:red"><div style="height:640px">browser</div>
<div style="height:640px;background:blue"></div><script>scrollTo(0,640)</script></body>`)
	}))
	defer page.Close()
	rt, err := StartChromium(context.Background(), "testsession", SessionOptions{BaseDir: t.TempDir(), HighDPI: ratio == 2})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = rt.Close(ctx)
		cancel()
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	frames, err := rt.SubscribeFrames(ctx)
	if err != nil {
		t.Fatal(err)
	}
	navigated, err := rt.Navigate(ctx, page.URL+"/")
	if err != nil {
		t.Fatal(err)
	}
	if !navigated.OK || navigated.URL != page.URL+"/" || navigated.Title != "Harness browser test" {
		t.Fatalf("navigation = %+v", navigated)
	}
	// Starting the screencast can race Chromium's viewport resize: the first frame
	// may describe the initial about:blank surface. Navigate once more to force a
	// repaint, then accept the first frame produced at the configured viewport.
	repainted := false
	deadline := time.After(5 * time.Second)
screencastWait:
	for {
		select {
		case frame := <-frames:
			if frame.ViewportWidth != browserViewportWidth || frame.ViewportHeight != browserViewportHeight {
				t.Fatalf("screencast viewport metadata = %dx%d", frame.ViewportWidth, frame.ViewportHeight)
			}
			if sameAspectRatio(frame.ImageWidth, frame.ImageHeight, browserViewportWidth, browserViewportHeight) {
				break screencastWait
			}
			if !repainted {
				repainted = true
				if _, err := rt.Navigate(ctx, page.URL+"/?repaint"); err != nil {
					t.Fatal(err)
				}
			}
		case <-deadline:
			t.Fatal("timed out waiting for a full-viewport screencast frame")
		}
	}
	viewport, ok := rt.(ViewportRuntime)
	if !ok {
		t.Fatal("chromium runtime does not support viewport resize")
	}
	if err := viewport.SetViewport(ctx, 420, 640); err != nil {
		t.Fatal(err)
	}
	// A metrics-only resize must repaint the live screencast without requiring
	// another navigation; embedded previews resize while the page stays put.
	resizeDeadline := time.After(5 * time.Second)
resizeWait:
	for {
		select {
		case frame := <-frames:
			if frame.ViewportWidth == 420 && frame.ViewportHeight == 640 && frame.ImageWidth == 420*ratio && frame.ImageHeight == 640*ratio {
				break resizeWait
			}
		case <-resizeDeadline:
			t.Fatal("timed out waiting for a resized screencast frame")
		}
	}

	shot, err := rt.Screenshot(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if shot.Width != 420 || shot.Height != 640 {
		t.Fatalf("agent screenshot = %dx%d, want CSS pixels", shot.Width, shot.Height)
	}
	if shot.ViewportWidth != 420 || shot.ViewportHeight != 640 {
		t.Fatalf("input viewport = %dx%d", shot.ViewportWidth, shot.ViewportHeight)
	}
	if !shot.OK || len(shot.Data) == 0 || shot.MediaType != "image/jpeg" || shot.Width <= 0 || shot.Height <= 0 {
		t.Fatalf("screenshot metadata = %+v bytes=%d", shot, len(shot.Data))
	}
	if shot.Data[0] != 0xff || shot.Data[1] != 0xd8 {
		t.Fatal("screenshot is not a JPEG")
	}
	pageShot, err := rt.Screenshot(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	if pageShot.Width != 420 || pageShot.Height != 1280 {
		t.Fatalf("full screenshot = %dx%d", pageShot.Width, pageShot.Height)
	}
	img, err := jpeg.Decode(bytes.NewReader(shot.Data))
	if err != nil {
		t.Fatal(err)
	}
	if red, _, blue, _ := img.At(210, 320).RGBA(); blue <= red {
		t.Fatal("viewport screenshot missed the scrolled blue area")
	}
}

func sameAspectRatio(width, height, referenceWidth, referenceHeight int) bool {
	return width > 0 && height > 0 && width*referenceHeight == height*referenceWidth
}
