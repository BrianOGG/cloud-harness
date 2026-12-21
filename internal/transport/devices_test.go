package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func deviceCall(h http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:12345"
	r.Header.Set("Content-Type", "application/json")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

type pairedDevice struct {
	deviceInfo
	Token string `json:"token"`
}

func pairDevice(t *testing.T, h http.Handler, owner, scope string) pairedDevice {
	t.Helper()
	w := deviceCall(h, "POST", "/v1/devices", owner, `{"name":" 手机 ","scope":"`+scope+`"}`)
	var d pairedDevice
	if w.Code != 201 || w.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(w.Body.Bytes(), &d) != nil ||
		d.ID == "" || d.Name != "手机" || d.Scope != scope || len(d.Token) != len(deviceTokenPrefix)+64 {
		t.Fatalf("invalid %s creation response: HTTP %d", scope, w.Code)
	}
	return d
}

func TestDevicePersistenceAndRevocation(t *testing.T) {
	s := &Server{LoopbackBind: true, StateDir: t.TempDir(), Token: "primary"}
	h := s.Handler()
	id := s.ServiceID()
	if id == "" || id == (&Server{StateDir: t.TempDir()}).ServiceID() {
		t.Fatal("missing or shared service identity")
	}
	if w := deviceCall(h, "GET", "/v1/devices", s.Token, ""); w.Code != 200 || strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatal("expected an empty array")
	}
	client := pairDevice(t, h, s.Token, "client")
	other := pairDevice(t, h, s.Token, "client")
	approval := pairDevice(t, h, s.Token, "approve")
	if client.ID == other.ID || client.Token == other.Token {
		t.Fatal("device name collisions must not reuse credentials")
	}
	path := filepath.Join(s.StateDir, "devices.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm()&0077 != 0 {
		t.Fatal("device storage permissions")
	}
	restarted := &Server{LoopbackBind: true, StateDir: s.StateDir, HTTPToken: "new-primary"}
	if restarted.ServiceID() != id || !restarted.ValidApprovalToken(approval.Token) ||
		restarted.ValidApprovalToken(client.Token) || restarted.ValidApprovalToken("") || restarted.ValidApprovalToken(s.Token) {
		t.Fatal("restarted server lost identity or confused approval credentials")
	}
	list := deviceCall(restarted.Handler(), "GET", "/v1/devices", restarted.HTTPToken, "")
	var entries []map[string]string
	if list.Code != 200 || list.Header().Get("Cache-Control") != "no-store" ||
		json.Unmarshal(list.Body.Bytes(), &entries) != nil || len(entries) != 3 {
		t.Fatal("invalid device listing")
	}
	for i, d := range []pairedDevice{client, other, approval} {
		if len(entries[i]) != 3 || entries[i]["id"] != d.ID || entries[i]["name"] != d.Name || entries[i]["scope"] != d.Scope {
			t.Fatal("listing must expose only device metadata")
		}
		if bytes.Contains(raw, []byte(d.Token)) || !bytes.Contains(raw, []byte(deviceDigest(d.Token))) {
			t.Fatal("device token not stored as a digest")
		}
	}
	for _, d := range []pairedDevice{client, approval} {
		if w := deviceCall(h, "DELETE", "/v1/devices/"+d.ID, s.Token, ""); w.Code != 204 {
			t.Fatalf("revoke: HTTP %d", w.Code)
		}
		if w := deviceCall(h, "DELETE", "/v1/devices/"+d.ID, s.Token, ""); w.Code != 404 {
			t.Fatalf("repeated revoke: HTTP %d", w.Code)
		}
	}
	if restarted.ValidApprovalToken(approval.Token) || restarted.ServiceID() != id {
		t.Fatal("revocation should persist without replacing the service identity")
	}
	for _, check := range []struct {
		token string
		want  int
	}{{client.Token, 401}, {other.Token, 200}, {restarted.HTTPToken, 200}} {
		if w := deviceCall(restarted.Handler(), "GET", "/v1/models", check.token, ""); w.Code != check.want {
			t.Errorf("after revocation: HTTP %d, want %d", w.Code, check.want)
		}
	}
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if s.ServiceID() != "" || deviceCall(h, "GET", "/v1/models", other.Token, "").Code != 401 ||
		deviceCall(h, "POST", "/v1/devices", s.Token, `{"name":"test","scope":"client"}`).Code != 500 {
		t.Fatal("corrupt state was accepted or overwritten")
	}
}

func TestDeviceOwnerOnly(t *testing.T) {
	s := &Server{LoopbackBind: true, Token: "primary"}
	h := s.Handler()
	for _, body := range []string{
		`{"name":" ","scope":"client"}`, `{"name":"test","scope":"owner"}`,
		`{"name":"test","scope":"client","token":"chosen"}`, `{"name":"test"}`,
		`{"name":"test","scope":"client"}{}`,
	} {
		if w := deviceCall(h, "POST", "/v1/devices", s.Token, body); w.Code != 400 {
			t.Errorf("invalid device creation: HTTP %d", w.Code)
		}
	}
	for _, check := range []struct {
		remote, header, value string
	}{
		{"192.0.2.1:1234", "", ""},
		{"127.0.0.1:1234", "X-Forwarded-For", "192.0.2.1"},
		{"127.0.0.1:1234", "Sec-Fetch-Site", "cross-site"},
	} {
		req := httptest.NewRequest("GET", "http://localhost/v1/devices", nil)
		req.RemoteAddr = check.remote
		req.Header.Set("Authorization", "Bearer "+s.Token)
		if check.header != "" {
			req.Header.Set(check.header, check.value)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != 403 {
			t.Errorf("nonlocal owner: HTTP %d", w.Code)
		}
	}
}

func TestDeviceScopesOnTokenlessPrimary(t *testing.T) {
	s := &Server{LoopbackBind: true}
	s.Stats = func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, []any{s.DeviceScope(r), s.DeviceID(r), r.Context().Value(remoteRequestKey{}) == true})
	}
	h := s.Handler()
	client := pairDevice(t, h, "", "client")
	dispatch := pairDevice(t, h, "", "dispatch")
	approval := pairDevice(t, h, "", "approve")
	if s.ValidApprovalToken(dispatch.Token) || !s.ValidApprovalToken(approval.Token) {
		t.Fatal("approval scope confusion")
	}
	for _, tc := range []struct {
		method, path, token string
		want                int
	}{
		{"GET", "/v1/models", client.Token, 200},
		{"GET", "/v1/devices", client.Token, 404},
		{"POST", "/v1/devices", client.Token, 404},
		{"DELETE", "/v1/devices/" + client.ID, client.Token, 404},
		{"GET", "/v1/settings/remote", client.Token, 404},
		{"GET", "/v1/models", approval.Token, 401},
		{"GET", "/v1/models", "legacy", 200},
		{"GET", "/v1/devices", "legacy", 404},
		{"GET", "/v1/models", deviceTokenPrefix + "invalid", 401},
		{"GET", "/v1/models", dispatch.Token, 403},
		{"POST", "/v1/bot", dispatch.Token, 403},
		{"HEAD", "/v1/bot", dispatch.Token, 403},
		{"GET", "/v1/bot/files/file", dispatch.Token, 403},
		{"GET", "/v1/delegations/../models", dispatch.Token, 403},
		{"GET", "/v1/delegations%2Ffoo", dispatch.Token, 403},
		{"GET", "/v1/delegations/%2e%2e/models", dispatch.Token, 403},
	} {
		if w := deviceCall(h, tc.method, tc.path, tc.token, ""); w.Code != tc.want {
			t.Errorf("%s %s: HTTP %d, want %d", tc.method, tc.path, w.Code, tc.want)
		}
	}
	for token, want := range map[string]string{"": `["owner","",false]`, client.Token: `["client","` + client.ID + `",true]`} {
		w := deviceCall(h, "GET", "/v1/stats", token, "")
		if w.Code != 200 || strings.TrimSpace(w.Body.String()) != want {
			t.Fatal("incorrect primary request identity")
		}
	}
	for _, route := range []struct{ method, path string }{{"GET", "/v1/bot"}, {"POST", "/v1/delegations/start"}} {
		req := httptest.NewRequest(route.method, route.path, nil)
		req.Header.Set("Authorization", "Bearer "+dispatch.Token)
		req.Header.Set("X-Approval-Token", approval.Token)
		w := httptest.NewRecorder()
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if s.DeviceScope(r) != "dispatch" || s.DeviceID(r) != dispatch.ID || !s.ValidApprovalToken(r.Header.Get("X-Approval-Token")) {
				t.Fatal("delegation identity or independent approval check failed")
			}
			w.WriteHeader(204)
		})
		if !s.serveDevice(handler, w, req) || w.Code != 204 {
			t.Fatalf("dispatch denied on %s", route.path)
		}
	}
	deviceCall(h, "DELETE", "/v1/devices/"+client.ID, "", "")
	if w := deviceCall(h, "GET", "/v1/models", client.Token, ""); w.Code != 401 {
		t.Fatal("revoked credential fell through to tokenless owner")
	}
}

func TestDeviceConcurrentIssuance(t *testing.T) {
	dir := t.TempDir()
	ids := make(chan string, 10)
	var wg sync.WaitGroup
	for range cap(ids) {
		wg.Go(func() {
			s := &Server{LoopbackBind: true, StateDir: dir}
			ids <- s.ServiceID()
			w := deviceCall(s.Handler(), "POST", "/v1/devices", "", `{"name":"手机","scope":"client"}`)
			if w.Code != 201 {
				t.Errorf("concurrent issue: HTTP %d", w.Code)
			}
		})
	}
	wg.Wait()
	close(ids)
	s := &Server{LoopbackBind: true, StateDir: dir}
	state, err := s.updateDevices(nil)
	if err != nil || len(state.Devices) != cap(ids) {
		t.Fatal("lost a concurrent device update")
	}
	for id := range ids {
		if id == "" || id != state.ServiceID {
			t.Fatal("inconsistent service identity")
		}
	}
}

func TestDeviceRevocationAcrossListeners(t *testing.T) {
	s := &Server{LoopbackBind: true, StateDir: t.TempDir(), Token: "owner", PollInterval: 50 * time.Millisecond}
	var expectedID string
	started := make(chan context.Context, 3)
	s.Stats = func(w http.ResponseWriter, r *http.Request) {
		if s.DeviceScope(r) != "client" || s.DeviceID(r) != expectedID || r.Context().Value(remoteRequestKey{}) != true {
			t.Error("incorrect streaming request identity")
		}
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		started <- r.Context()
		<-r.Context().Done()
	}
	h := s.Handler()
	paired := pairDevice(t, h, s.Token, "client")
	expectedID = paired.ID
	primary := httptest.NewServer(h)
	defer primary.Close()
	defer s.CloseRemote()

	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	cfg, _ := json.Marshal(remoteConfig{Action: "start", Mode: "proxy", Port: port, Address: "https://paired.invalid"})
	if w := deviceCall(h, "POST", "/v1/settings/remote", s.Token, string(cfg)); w.Code != 200 {
		t.Fatalf("start remote listener: HTTP %d", w.Code)
	}
	remote := "http://" + s.remote.active.server.Addr
	approval := pairDevice(t, h, s.Token, "approve")
	dispatch := pairDevice(t, h, s.Token, "dispatch")
	for _, check := range []struct {
		path, token string
		want        int
	}{
		{"/v1/models", paired.Token, 200},
		{"/v1/devices", paired.Token, 404},
		{"/v1/settings/remote", paired.Token, 404},
		{"/v1/models", approval.Token, 401},
		{"/v1/models", dispatch.Token, 403},
		{"/v1/models", s.Token, 401},
	} {
		code, _ := (guardedRequest{method: "GET", path: check.path, token: check.token}).do(t, remote)
		if code != check.want {
			t.Fatalf("secondary %s: HTTP %d, want %d", check.path, code, check.want)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	open := func(base string) context.Context {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, "GET", base+"/v1/stats", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+paired.Token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = resp.Body.Close() })
		if resp.StatusCode != 200 {
			t.Fatalf("open stream: HTTP %d", resp.StatusCode)
		}
		return <-started
	}
	first, second := open(primary.URL), open(remote)
	if w := deviceCall(h, "POST", "/v1/settings/remote", s.Token, `{"action":"rotate"}`); w.Code != 200 || second.Err() != nil {
		t.Fatal("legacy rotation interrupted a paired stream")
	}
	if w := deviceCall(h, "DELETE", "/v1/devices/"+paired.ID, s.Token, ""); w.Code != 204 || first.Err() == nil || second.Err() == nil {
		t.Fatal("revocation must cancel active requests on both listeners")
	}
	if code, _ := (guardedRequest{method: "GET", path: "/v1/models", token: paired.Token}).do(t, remote); code != 401 {
		t.Fatal("revoked client regained remote access")
	}
	paired = pairDevice(t, h, s.Token, "client")
	expectedID = paired.ID
	third := open(remote)
	other := &Server{StateDir: s.StateDir, LoopbackBind: true}
	if w := deviceCall(other.Handler(), "DELETE", "/v1/devices/"+paired.ID, "", ""); w.Code != 204 {
		t.Fatal("revocation from second process failed")
	}
	select {
	case <-third.Done():
	case <-time.After(time.Second):
		t.Fatal("stream survived external revocation")
	}
}
