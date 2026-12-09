package browser

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func waitForDOMText(t *testing.T, rt Runtime, ctx context.Context, needle string) DOMSnapshot {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		snapshot, err := rt.(InteractionRuntime).ReadDOM(ctx, DOMOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(snapshot.Text, needle) {
			return snapshot
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(25 * time.Millisecond):
		}
	}
	t.Fatalf("DOM never contained %q", needle)
	return DOMSnapshot{}
}

func TestChromiumAgentInteractionsAndDOMProjection(t *testing.T) {
	if _, err := FindBinary(""); err != nil {
		t.Skip(err)
	}
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/large":
			_, _ = fmt.Fprint(w, `<!doctype html><title>Large DOM</title><body>`)
			for i := 0; i < 300; i++ {
				_, _ = fmt.Fprintf(w, `<div class="item">item %d %s</div>`, i, strings.Repeat("x", 40))
			}
			_, _ = fmt.Fprint(w, `</body>`)
		case "/iframe":
			_, _ = fmt.Fprint(w, `<!doctype html><title>Frame DOM</title><body><p>parent visible</p><iframe srcdoc="&lt;p&gt;IFRAME_SENTINEL&lt;/p&gt;"></iframe></body>`)
		case "/popup":
			_, _ = fmt.Fprint(w, `<!doctype html><title>Popup DOM</title><body><button style="position:fixed;left:20px;top:20px;width:140px;height:40px" onclick="window.open('about:blank','_blank')">Open popup</button></body>`)
		default:
			_, _ = fmt.Fprint(w, `<!doctype html><html><head><title>M6 interactions</title>
<style>body{margin:0}#click{position:fixed;left:20px;top:20px;width:140px;height:40px}#input{position:fixed;left:20px;top:100px;width:300px;height:40px}#scroll{position:fixed;left:20px;top:160px}.spacer{height:3000px}</style>
<script>document.addEventListener('scroll',()=>{document.getElementById('scroll').textContent='scroll:'+Math.round(window.scrollY)});</script></head><body>
<button id="click" onclick="document.getElementById('result').textContent='clicked'">Submit</button>
<input id="input" value="old">
<div id="result">ready</div><div id="scroll">scroll:0</div><div class="spacer"></div>
<div hidden>HIDDEN_SENTINEL</div><div aria-hidden="true">ARIA_SENTINEL</div>
<script>SCRIPT_SENTINEL</script><style>.hidden-style{content:"STYLE_SENTINEL"}</style>
<input type="password" value="PASSWORD_SENTINEL">
</body></html>`)
		}
	}))
	defer page.Close()

	rt, err := StartChromium(context.Background(), "m6interactions", SessionOptions{BaseDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = rt.Close(ctx)
		cancel()
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	interactions := rt.(InteractionRuntime)
	if _, err := rt.Navigate(ctx, page.URL+"/"); err != nil {
		t.Fatal(err)
	}

	initial, err := interactions.ReadDOM(ctx, DOMOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if initial.URL != page.URL+"/" || initial.Title != "M6 interactions" || initial.Truncated || initial.Nodes == 0 {
		t.Fatalf("initial DOM metadata = %+v", initial)
	}
	for _, want := range []string{"button: Submit", "textbox: old", "password value omitted"} {
		if !strings.Contains(initial.Text, want) {
			t.Fatalf("initial DOM missing %q: %s", want, initial.Text)
		}
	}
	for _, forbidden := range []string{"HIDDEN_SENTINEL", "ARIA_SENTINEL", "SCRIPT_SENTINEL", "STYLE_SENTINEL", "PASSWORD_SENTINEL"} {
		if strings.Contains(initial.Text, forbidden) {
			t.Fatalf("DOM leaked filtered content %q: %s", forbidden, initial.Text)
		}
	}

	if _, err := interactions.Click(ctx, ClickOptions{X: 60, Y: 40}); err != nil {
		t.Fatal(err)
	}
	waitForDOMText(t, rt, ctx, "clicked")
	if _, err := interactions.Click(ctx, ClickOptions{X: 100, Y: 120}); err != nil {
		t.Fatal(err)
	}
	if _, err := interactions.Type(ctx, TypeOptions{Text: "hello 世界", Clear: true}); err != nil {
		t.Fatal(err)
	}
	typed := waitForDOMText(t, rt, ctx, "textbox: hello 世界")
	if strings.Contains(typed.Text, "textbox: old") {
		t.Fatalf("clear/type left the old value: %s", typed.Text)
	}

	if _, err := interactions.Scroll(ctx, ScrollOptions{DeltaY: 600}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(4 * time.Second)
	scrolled := false
	for time.Now().Before(deadline) && !scrolled {
		snapshot, err := interactions.ReadDOM(ctx, DOMOptions{})
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(snapshot.Text, "\n") {
			if value, ok := strings.CutPrefix(line, "scroll:"); ok {
				parsed, err := strconv.Atoi(value)
				if err == nil && parsed > 0 {
					scrolled = true
					break
				}
			}
		}
		if !scrolled {
			time.Sleep(25 * time.Millisecond)
		}
	}
	if !scrolled {
		t.Fatal("wheel input did not scroll the page")
	}

	if _, err := rt.Navigate(ctx, page.URL+"/large"); err != nil {
		t.Fatal(err)
	}
	large, err := interactions.ReadDOM(ctx, DOMOptions{MaxNodes: 5, MaxBytes: 128})
	if err != nil {
		t.Fatal(err)
	}
	if !large.Truncated || large.Nodes > 5 || len(large.Text) > 128 || !utf8.ValidString(large.Text) {
		t.Fatalf("large DOM bounds = %+v", large)
	}

	if _, err := rt.Navigate(ctx, page.URL+"/iframe"); err != nil {
		t.Fatal(err)
	}
	frame, err := interactions.ReadDOM(ctx, DOMOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(frame.Text, "parent visible") || strings.Contains(frame.Text, "IFRAME_SENTINEL") || !strings.Contains(frame.Text, "embedded document omitted") || !frame.Truncated {
		t.Fatalf("iframe projection = %+v", frame)
	}

	if _, err := rt.Navigate(ctx, page.URL+"/popup"); err != nil {
		t.Fatal(err)
	}
	if _, err := interactions.Click(ctx, ClickOptions{X: 60, Y: 40}); err != nil {
		t.Fatalf("popup-triggering click failed: %v", err)
	}
	popup, err := interactions.ReadDOM(ctx, DOMOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if popup.URL != page.URL+"/popup" || !strings.Contains(popup.Text, "button: Open popup") {
		t.Fatalf("popup changed the supervised main target: %+v", popup)
	}
}

func TestChromiumManualSelectAllCommandReplacesInput(t *testing.T) {
	if _, err := FindBinary(""); err != nil {
		t.Skip(err)
	}
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprint(w, `<!doctype html><input id="input" style="position:fixed;left:20px;top:20px;width:300px;height:40px" value="">`)
	}))
	defer page.Close()

	rt, err := StartChromium(context.Background(), "manualselectall", SessionOptions{BaseDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = rt.Close(ctx)
		cancel()
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	interactions := rt.(InteractionRuntime)
	if _, err := rt.Navigate(ctx, page.URL+"/"); err != nil {
		t.Fatal(err)
	}
	if _, err := interactions.Click(ctx, ClickOptions{X: 80, Y: 40}); err != nil {
		t.Fatal(err)
	}
	if err := rt.DispatchInput(ctx, []InputEvent{{Type: InputText, Text: "abc"}}); err != nil {
		t.Fatal(err)
	}
	body := `{"control_token":"0123456789abcdef","events":[` +
		`{"type":"key_down","key":"a","code":"KeyA","windows_virtual_key_code":65,"modifiers":4,"commands":["selectAll"]},` +
		`{"type":"key_up","key":"a","code":"KeyA","windows_virtual_key_code":65,"modifiers":4},` +
		`{"type":"text","text":"xyz"}]}`
	_, events, err := ParseInputBatch([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if err := rt.DispatchInput(ctx, events); err != nil {
		t.Fatal(err)
	}
	waitForDOMText(t, rt, ctx, "textbox: xyz")
}
