package transport

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestRemoteAccess(t *testing.T) {
	s := &Server{LoopbackBind: true, Token: "test-primary"}
	defer s.CloseRemote()
	primary := s.Handler()
	call := func(input remoteConfig, expected int) remoteStatus {
		t.Helper()
		data, _ := json.Marshal(input)
		r := httptest.NewRequest("POST", "http://localhost/v1/settings/remote", bytes.NewReader(data))
		r.Header.Set("Authorization", "Bearer "+s.Token)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		primary.ServeHTTP(w, r)
		if w.Code != expected {
			t.Fatalf("%s: HTTP %d, want %d", input.Action, w.Code, expected)
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("settings must not be cached")
		}
		var state remoteStatus
		if err := json.Unmarshal(w.Body.Bytes(), &state); err != nil {
			t.Fatal(err)
		}
		return state
	}
	occupied, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = occupied.Close() }()
	config := remoteConfig{Action: "start", Mode: "proxy", Port: occupied.Addr().(*net.TCPAddr).Port, Address: "https://test.invalid"}
	call(config, 400)
	if err := occupied.Close(); err != nil {
		t.Fatal(err)
	}
	config.Address = "http://test.invalid"
	call(config, 400)
	config.Address = "https://test.invalid/"
	status := call(config, 200)
	if !status.Enabled || status.Token != "" || status.Address != "https://test.invalid" {
		t.Fatal("unexpected launch state")
	}
	call(config, 400)
	base := "http://" + s.remote.active.server.Addr
	check := func(path, token string, want int) {
		t.Helper()
		r, err := http.NewRequest("GET", base+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		r.Host = "test.invalid"
		r.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != want {
			t.Fatalf("%s: HTTP %d, want %d", path, resp.StatusCode, want)
		}
	}
	token := call(remoteConfig{Action: "token"}, 200).Token
	if len(token) != 64 {
		t.Fatal("expected a separate token")
	}
	check("/v1/models", "", 401)
	check("/v1/models", s.Token, 401)
	check("/v1/models", token, 200)
	check("/v1/settings/remote", token, 404)
	check("/ui", "", 200)
	call(remoteConfig{Action: "rotate"}, 200)
	rotated := call(remoteConfig{Action: "token"}, 200)
	check("/v1/models", token, 401)
	check("/v1/models", rotated.Token, 200)
	if call(remoteConfig{Action: "status"}, 200).Token != "" {
		t.Fatal("unexpected credential in status")
	}
	if call(remoteConfig{Action: "stop"}, 200).Enabled {
		t.Fatal("still enabled")
	}
	if resp, err := http.Get(base + "/ui"); err == nil {
		_ = resp.Body.Close()
		t.Fatal("port still listening")
	}
}

func TestRemoteManagementRequiresLocalOrAuthenticatedOperator(t *testing.T) {
	s := &Server{LoopbackBind: true}
	handler := s.Handler()
	for _, remote := range []string{"127.0.0.1:5000", "192.0.2.3:1234"} {
		req := httptest.NewRequest("GET", "http://localhost/v1/settings/remote", nil)
		req.RemoteAddr = remote
		if remote == "127.0.0.1:5000" {
			req.Header.Set("X-Forwarded-For", "192.0.2.1")
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code < 400 {
			t.Fatal("allowed unauthenticated remote management")
		}
	}
}

func TestRemoteTailscaleLifecycle(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX CLI fixture")
	}
	dir := t.TempDir()
	cli := filepath.Join(dir, "tailscale")
	fixture := `#!/bin/sh
case "$1" in
status) echo '{"BackendState":"Running","Self":{"DNSName":"mac.example.ts.net."}}' ;;
serve)
    [ "$2" = "--https=8443" ] || exit 1
    case "$3" in http://127.0.0.1:*) ;; *) exit 1 ;; esac
    echo "Available within your tailnet:"
    echo "https://mac.example.ts.net:8443/"
    while [ ! -e "$0.stop" ]; do /bin/sleep 0.05; done ;;
esac
`
	if err := os.WriteFile(cli, []byte(fixture), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	s := &Server{}
	defer s.CloseRemote()
	state, err := s.configureRemote(t.Context(), http.NotFoundHandler(), remoteConfig{Action: "start", Mode: "tailscale", Port: 8443})
	if err != nil || state.Address != "https://mac.example.ts.net:8443" {
		t.Fatalf("serve did not start: %v", err)
	}
	if err := os.WriteFile(cli+".stop", nil, 0600); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		state, err = s.configureRemote(t.Context(), nil, remoteConfig{Action: "status"})
		if err == nil && !state.Enabled && state.Message != "" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("Serve exit left access open")
}
