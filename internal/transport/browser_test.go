package transport

import (
	"bytes"
	"context"
	"encoding/json"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/agent"
	"github.com/BrianOGG/cloud-harness/internal/browser"
	"github.com/BrianOGG/cloud-harness/internal/storage/sqlite"
)

type browserAPIRuntime struct {
	mu     sync.Mutex
	inputs [][]browser.InputEvent
}

func (r *browserAPIRuntime) Navigate(_ context.Context, url string) (browser.Page, error) {
	return browser.Page{URL: url, Title: "fixture", OK: true}, nil
}
func (r *browserAPIRuntime) Screenshot(context.Context, bool) (browser.Screenshot, error) {
	return browser.Screenshot{OK: true}, nil
}
func (r *browserAPIRuntime) SubscribeFrames(context.Context) (<-chan browser.Frame, error) {
	ch := make(chan browser.Frame)
	close(ch)
	return ch, nil
}
func (r *browserAPIRuntime) DispatchInput(_ context.Context, events []browser.InputEvent) error {
	r.mu.Lock()
	r.inputs = append(r.inputs, append([]browser.InputEvent(nil), events...))
	r.mu.Unlock()
	return nil
}
func (r *browserAPIRuntime) Status(context.Context) (browser.Status, error) {
	return browser.Status{Ready: true, URL: "https://example.com/", Title: "fixture"}, nil
}
func (r *browserAPIRuntime) Close(context.Context) error { return nil }
func (r *browserAPIRuntime) inputCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.inputs)
}

func browserAPIFixture(t *testing.T) (*agent.Manager, *browserAPIRuntime, http.Handler, string) {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "h.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	m := &agent.Manager{Store: db, Provider: &mockprovider.Mock{}, OwnerID: "api"}
	runtime := &browserAPIRuntime{}
	browserManager := browser.NewManagerWithFactory(browser.Options{
		BaseDir: t.TempDir(), IdleTimeout: time.Hour, JanitorInterval: time.Hour,
	}, func(context.Context, string, browser.SessionOptions) (browser.Runtime, error) { return runtime, nil })
	t.Cleanup(browserManager.Close)
	m.Browser = browserManager
	session, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return m, runtime, (&Server{Manager: m}).Handler(), session.ID
}

func browserAPIRequest(t *testing.T, h http.Handler, method, path, body string) (int, map[string]any) {
	t.Helper()
	var reader *bytes.Reader
	if body == "" {
		reader = bytes.NewReader(nil)
	} else {
		reader = bytes.NewReader([]byte(body))
	}
	req := httptest.NewRequest(method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var decoded map[string]any
	if len(rec.Body.Bytes()) != 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &decoded); err != nil {
			t.Fatalf("%s %s status %d non-JSON body %q", method, path, rec.Code, rec.Body.String())
		}
	}
	return rec.Code, decoded
}

func TestBrowserControlAndInputAPI(t *testing.T) {
	_, runtime, h, sessionID := browserAPIFixture(t)
	base := "/v1/sessions/" + sessionID + "/browser"

	status, body := browserAPIRequest(t, h, http.MethodGet, base, "")
	if status != http.StatusOK || body["active"] != false {
		t.Fatalf("initial status=%d body=%v", status, body)
	}
	control, _ := body["control"].(map[string]any)
	if control["owner"] != "agent" {
		t.Fatalf("initial control owner = %v", body["control"])
	}

	status, _ = browserAPIRequest(t, h, http.MethodPost, base+"/control/acquire", "")
	if status != http.StatusConflict {
		t.Fatalf("acquire before live browser status = %d", status)
	}
	status, _ = browserAPIRequest(t, h, http.MethodGet, base+"/frames", "")
	if status != http.StatusConflict {
		t.Fatalf("frames before live browser status = %d", status)
	}

	status, _ = browserAPIRequest(t, h, http.MethodPost, base+"/navigate", `{"url":"https://example.com/"}`)
	if status != http.StatusOK {
		t.Fatalf("navigate status = %d", status)
	}
	status, acquire := browserAPIRequest(t, h, http.MethodPost, base+"/control/acquire", "")
	if status != http.StatusOK {
		t.Fatalf("acquire status = %d body=%v", status, acquire)
	}
	token, _ := acquire["control_token"].(string)
	if token == "" || acquire["owner"] != "user" {
		t.Fatalf("acquire body = %v", acquire)
	}
	rawAcquire, _ := json.Marshal(acquire)
	for _, forbidden := range []string{"devtools", "target_id", "targetId", "websocket", "port"} {
		if strings.Contains(strings.ToLower(string(rawAcquire)), strings.ToLower(forbidden)) {
			t.Fatalf("control response leaks CDP detail %s: %s", forbidden, rawAcquire)
		}
	}

	inputBody := `{"control_token":` + strconvQ(token) + `,"events":[{"type":"mouse_move","x":20,"y":30},{"type":"text","text":"hello"}]}`
	status, accepted := browserAPIRequest(t, h, http.MethodPost, base+"/input", inputBody)
	if status != http.StatusOK || accepted["accepted"] != float64(2) {
		t.Fatalf("input status=%d body=%v", status, accepted)
	}
	if runtime.inputCount() != 1 {
		t.Fatalf("runtime input batches = %d", runtime.inputCount())
	}

	badInput := `{"control_token":` + strconvQ(token) + `,"events":[{"type":"text","text":"x","method":"Runtime.evaluate"}]}`
	status, _ = browserAPIRequest(t, h, http.MethodPost, base+"/input", badInput)
	if status != http.StatusBadRequest {
		t.Fatalf("unknown input field status = %d", status)
	}
	if runtime.inputCount() != 1 {
		t.Fatal("rejected input batch reached the runtime")
	}

	staleInput := `{"control_token":"stale-token","events":[{"type":"mouse_move","x":20,"y":30}]}`
	status, _ = browserAPIRequest(t, h, http.MethodPost, base+"/input", staleInput)
	if status != http.StatusConflict {
		t.Fatalf("stale token input status = %d", status)
	}
	status, body = browserAPIRequest(t, h, http.MethodGet, base, "")
	if status != http.StatusOK {
		t.Fatalf("status after stale token = %d", status)
	}
	control, _ = body["control"].(map[string]any)
	if control["owner"] != "agent" {
		t.Fatalf("stale token did not release lease: %v", body["control"])
	}
}

func TestBrowserControlHeartbeatAndReleaseAPI(t *testing.T) {
	_, _, h, sessionID := browserAPIFixture(t)
	base := "/v1/sessions/" + sessionID + "/browser"
	status, _ := browserAPIRequest(t, h, http.MethodPost, base+"/navigate", `{"url":"https://example.com/"}`)
	if status != http.StatusOK {
		t.Fatalf("navigate status = %d", status)
	}
	status, acquire := browserAPIRequest(t, h, http.MethodPost, base+"/control/acquire", "")
	if status != http.StatusOK {
		t.Fatalf("acquire status = %d", status)
	}
	token, _ := acquire["control_token"].(string)
	status, heartbeat := browserAPIRequest(t, h, http.MethodPost, base+"/control/heartbeat", `{"control_token":`+strconvQ(token)+`}`)
	if status != http.StatusOK || heartbeat["owner"] != "user" {
		t.Fatalf("heartbeat status=%d body=%v", status, heartbeat)
	}
	if _, exists := heartbeat["control_token"]; exists {
		t.Fatal("heartbeat echoed the control token")
	}
	status, release := browserAPIRequest(t, h, http.MethodPost, base+"/control/release", `{"control_token":`+strconvQ(token)+`}`)
	if status != http.StatusOK || release["owner"] != "agent" {
		t.Fatalf("release status=%d body=%v", status, release)
	}
	status, _ = browserAPIRequest(t, h, http.MethodPost, base+"/control/heartbeat", `{"control_token":`+strconvQ(token)+`}`)
	if status != http.StatusConflict {
		t.Fatalf("heartbeat after release status = %d", status)
	}
}

func TestBrowserNavigationMessages(t *testing.T) {
	_, _, h, sessionID := browserAPIFixture(t)
	status, body := browserAPIRequest(t, h, http.MethodPost, "/v1/sessions/"+sessionID+"/browser/navigate", `{"url":"http://127.0.0.1:99999/"}`)
	data, _ := json.Marshal(body)
	if status != http.StatusBadRequest || !strings.Contains(string(data), "1–65535") {
		t.Fatalf("invalid port: %d %s", status, data)
	}
	rec := httptest.NewRecorder()
	writeBrowserErr(rec, browser.NavigationError("net::ERR_UNSAFE_PORT"))
	if !strings.Contains(rec.Body.String(), "禁止访问此端口") || strings.Contains(rec.Body.String(), "ERR_UNSAFE_PORT") {
		t.Fatal(rec.Body.String())
	}
}

func TestBrowserAPIAgentNavigatePausedDuringLease(t *testing.T) {
	m, _, h, sessionID := browserAPIFixture(t)
	base := "/v1/sessions/" + sessionID + "/browser"
	status, _ := browserAPIRequest(t, h, http.MethodPost, base+"/navigate", `{"url":"https://example.com/"}`)
	if status != http.StatusOK {
		t.Fatalf("navigate status = %d", status)
	}
	status, acquire := browserAPIRequest(t, h, http.MethodPost, base+"/control/acquire", "")
	if status != http.StatusOK {
		t.Fatalf("acquire status = %d", status)
	}
	if _, err := m.Browser.Navigate(context.Background(), sessionID, "https://agent.example/"); err == nil || !strings.Contains(err.Error(), "你正在控制，Agent 暂停操作") {
		t.Fatalf("agent navigate during lease = %v", err)
	}
	token, _ := acquire["control_token"].(string)
	status, _ = browserAPIRequest(t, h, http.MethodPost, base+"/control/release", `{"control_token":`+strconvQ(token)+`}`)
	if status != http.StatusOK {
		t.Fatalf("release status = %d", status)
	}
	if _, err := m.Browser.Navigate(context.Background(), sessionID, "https://agent.example/"); err != nil {
		t.Fatalf("agent navigate after release = %v", err)
	}
}
