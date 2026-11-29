package transport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestMCPDesktopOAuthSettingsRoundTrip(t *testing.T) {
	testMCPOAuthSettingsRoundTrip(t, true, "")
}

func TestMCPDesktopOAuthAfterPortChange(t *testing.T) {
	testMCPOAuthSettingsRoundTrip(t, true, "127.0.0.1:19420")
}

func testDesktopBrowserLaunch(t *testing.T, handler http.Handler, host, savedHost string, first *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	t.Helper()
	const authorize = "/v1/mcp/servers/svc/authorize"
	const bearer = "Bearer local-harness-bearer"
	const desktop = `{"desktop":true}`
	origin := "http://" + host
	call := func(method, target, body, auth string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, target, strings.NewReader(body))
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		r.Header.Set("Authorization", auth)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	launchPath := func(w *httptest.ResponseRecorder) string {
		t.Helper()
		var result struct{ URL string }
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &result) != nil || len(w.Result().Cookies()) != 0 {
			t.Fatal("desktop did not receive a cookieless launch response")
		}
		u, err := url.Parse(result.URL)
		if err != nil || u.Path != mcpLaunchPath || u.Query().Get("ticket") == "" ||
			result.URL != mcpLaunchPath+"?ticket="+url.QueryEscape(u.Query().Get("ticket")) {
			t.Fatal("expected a relative ticket-only launch URL")
		}
		return result.URL
	}
	path := launchPath(first)
	if host != savedHost {
		if w := call("POST", origin+authorize, "", bearer); w.Code != 400 {
			t.Fatal("web authorization accepted a different callback port")
		}
		if w := call("POST", "http://"+savedHost+authorize, desktop, bearer); w.Code != 400 {
			t.Fatal("desktop authorization accepted a Host other than the active listener")
		}
	}
	for _, tc := range []struct {
		method, target, body, auth string
		status                     int
	}{
		{"POST", origin + authorize, desktop, "Bearer invalid", 401},
		{"POST", "http://localhost:19421" + authorize, desktop, bearer, 400},
		{"POST", "https://" + host + authorize, desktop, bearer, 400},
		{"POST", origin + "/v1/mcp/servers/missing/authorize", desktop, bearer, 400},
		{"GET", "http://example.invalid" + path, "", "", 403},
		{"GET", "http://localhost:19421" + path, "", "", 400},
		{"GET", "https://" + host + path, "", "", 400},
		{"GET", origin + mcpLaunchPath, "", "", 400},
		{"GET", origin + mcpLaunchPath + "?ticket=invalid", "", "", 400},
		{"GET", origin + path + "&url=https://example.invalid/", "", "", 400},
		{"GET", origin + path + "&ticket=duplicate", "", "", 400},
		{"HEAD", origin + path, "", "", 401},
		{"POST", origin + path, "", "", 401},
		{"GET", origin + "/v1/mcp/oauth/%6caunch?ticket=invalid", "", "", 401},
	} {
		w := call(tc.method, tc.target, tc.body, tc.auth)
		if w.Code != tc.status || len(w.Result().Cookies()) != 0 || w.Header().Get("Location") != "" {
			t.Errorf("%s %s: expected rejection %d, got %d", tc.method, strings.Split(tc.target, "?")[0], tc.status, w.Code)
		}
	}

	// Restarting a transaction from either client or disconnecting the server
	// must invalidate the ticket before a system browser can set its cookie.
	for _, action := range []struct {
		path, body string
		status     int
	}{
		{origin + authorize, desktop, 200},
		{"http://" + savedHost + authorize, "", 200},
		{origin + "/v1/mcp/servers/svc/disconnect", "", 204},
	} {
		if w := call("POST", action.path, action.body, bearer); w.Code != action.status {
			t.Fatalf("could not change transaction: %d", w.Code)
		}
		if w := call("GET", origin+path, "", ""); w.Code != 400 || len(w.Result().Cookies()) != 0 || w.Header().Get("Location") != "" {
			t.Fatal("cancelled ticket still usable")
		}
		path = launchPath(call("POST", origin+authorize, desktop, bearer))
	}
	w := call("GET", origin+path, "", "")
	if w.Code != http.StatusFound || w.Header().Get("Referrer-Policy") != "no-referrer" || w.Header().Get("Cache-Control") != "no-store" ||
		w.Body.Len() != 0 || len(w.Result().Cookies()) != 1 || strings.Contains(w.Header().Get("Location"), "local-harness-bearer") {
		t.Fatal("invalid system browser handoff")
	}
	if again := call("GET", origin+path, "", ""); again.Code != 400 || len(again.Result().Cookies()) != 0 {
		t.Fatal("replayed launch ticket")
	}
	return w
}

func TestMCPDesktopOAuthRequiresConfiguredBearer(t *testing.T) {
	r := httptest.NewRequest("POST", "http://localhost/v1/mcp/servers/svc/authorize", strings.NewReader(`{"desktop":true}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer unconfigured")
	w := httptest.NewRecorder()
	(&Server{LoopbackBind: true}).Handler().ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("tokenless desktop authorization returned %d", w.Code)
	}
}
