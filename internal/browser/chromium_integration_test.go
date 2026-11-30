package browser

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestChromiumNavigateAndScreenshot(t *testing.T) {
	if _, err := FindBinary(""); err != nil {
		t.Skip(err)
	}
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprint(w, `<!doctype html><title>Harness browser test</title><body style="background:#246">browser</body>`)
	}))
	defer page.Close()
	rt, err := StartChromium(context.Background(), "testsession", SessionOptions{BaseDir: t.TempDir()})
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
	navigated, err := rt.Navigate(ctx, page.URL+"/")
	if err != nil {
		t.Fatal(err)
	}
	if !navigated.OK || navigated.URL != page.URL+"/" || navigated.Title != "Harness browser test" {
		t.Fatalf("navigation = %+v", navigated)
	}
	shot, err := rt.Screenshot(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if !shot.OK || len(shot.Data) == 0 || shot.MediaType != "image/jpeg" || shot.Width <= 0 || shot.Height <= 0 {
		t.Fatalf("screenshot metadata = %+v bytes=%d", shot, len(shot.Data))
	}
	if shot.Data[0] != 0xff || shot.Data[1] != 0xd8 {
		t.Fatal("screenshot is not a JPEG")
	}
}
