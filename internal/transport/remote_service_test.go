package transport

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func mockServeCLI(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	dir := t.TempDir()
	cli := filepath.Join(dir, "tailscale")
	script := `#!/bin/sh
case "$1" in
status)
    if [ -f "$0.offline" ]; then exit 1; fi
    echo '{"BackendState":"Running","Self":{"DNSName":"test.example.ts.net."}}' ;;
serve)
    if [ "$2" = status ]; then
        if [ -f "$0.lost" ]; then echo '{}'; exit 0; fi
        read proxy < "$0.target"
        printf '{"Foreground":{"id":{"Web":{"test.example.ts.net:8443":{"Handlers":{"/":{"Proxy":"%s/"}}}}}}}\n' "$proxy"
        exit 0
    fi
    [ "$2" = "--https=8443" ] || exit 1
    echo "$3" > "$0.target"
    echo "https://test.example.ts.net:8443/"
    exec /bin/sleep 60 ;;
esac
`
	if err := os.WriteFile(cli, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	return cli
}

func serviceCall(t *testing.T, handler http.Handler, method, path, token, body string, want int) remoteStatus {
	t.Helper()
	req := httptest.NewRequest(method, "http://localhost"+remoteSettingsPath+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.RemoteAddr = "127.0.0.1:48000"
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != want {
		t.Fatalf("%s %s got %d want %d", method, path, w.Code, want)
	}
	var state remoteStatus
	if w.Code == 200 {
		if err := json.Unmarshal(w.Body.Bytes(), &state); err != nil {
			t.Fatal(err)
		}
	}
	return state
}

func TestRemoteServiceAutostart(t *testing.T) {
	mockServeCLI(t)
	dir := t.TempDir()
	const token = "test-owner"
	start := func(workspace string) (http.Handler, func()) {
		s := &Server{LoopbackBind: true, Token: token}
		srv := s.NewHTTPServer("127.0.0.1:0")
		stop := s.StartRemoteService(t.Context(), srv, dir, workspace, "db", io.Discard)
		return srv.Handler, func() { stop(); s.CloseRemote() }
	}
	wait := func(handler http.Handler) {
		for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); {
			status := serviceCall(t, handler, "GET", "/service", token, "", 200)
			if status.Enabled && status.Address == "https://test.example.ts.net:8443" && status.Token == "" {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("remote listener did not start")
	}
	h, stop := start("one")
	defer stop()
	serviceCall(t, h, "PUT", "/service", "other", `{"port":8443}`, 403)
	for _, header := range []string{"X-Forwarded-For", "Origin"} {
		req := httptest.NewRequest("DELETE", "http://localhost"+remoteSettingsPath+"/service", nil)
		req.RemoteAddr = "127.0.0.1:48000"
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set(header, "https://example.invalid")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("allowed %s", header)
		}
	}
	serviceCall(t, h, "PUT", "/service", token, `{"port":0}`, 400)
	if serviceCall(t, h, "GET", "/service", token, "", 200).Port != 0 {
		t.Fatal("unrequested autostart")
	}
	serviceCall(t, h, "PUT", "/service", token, `{"port":8443}`, 200)
	wait(h)
	stop()
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 {
		t.Fatalf("unexpected persisted settings: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, files[0].Name()))
	if err != nil || !bytes.Equal(data, []byte("8443\n")) {
		t.Fatal("only the selected port may persist")
	}
	other, stopOther := start("two")
	defer stopOther()
	if serviceCall(t, other, "GET", "/service", token, "", 200).Port != 0 {
		t.Fatal("autostart escaped workspace scope")
	}
	h, stop = start("one")
	defer stop()
	wait(h)
	serviceCall(t, h, "POST", "", token, `{"action":"stop"}`, 200)
	if serviceCall(t, h, "GET", "/service", token, "", 200).Port != 0 {
		t.Fatal("manual stop did not cancel retries")
	}
	if _, err := os.Stat(filepath.Join(dir, files[0].Name())); !os.IsNotExist(err) {
		t.Fatal("manual stop did not clear preference")
	}
}

func TestRemoteServiceReconnect(t *testing.T) {
	cli := mockServeCLI(t)
	s := &Server{Token: "owner", LoopbackBind: true, DesktopAddr: "127.0.0.1:12345"}
	defer s.CloseRemote()
	rs := &remoteService{server: s, primary: s.Handler(), path: filepath.Join(t.TempDir(), "settings")}
	manual := http.HandlerFunc(rs.manual)
	serviceCall(t, manual, "POST", "", s.Token, `{"action":"start","mode":"tailscale","port":8443}`, 200)
	serviceCall(t, manual, "POST", "", s.Token, `{"action":"rotate"}`, 200)
	before := serviceCall(t, manual, "POST", "", s.Token, `{"action":"token"}`, 200)
	if rs.persisted || len(before.Token) != 64 || rs.reconcile(t.Context()) != 15*time.Second {
		t.Fatal("manual connection not healthy")
	}
	for _, suffix := range []string{".lost", ".offline"} {
		if err := os.WriteFile(cli+suffix, nil, 0600); err != nil {
			t.Fatal(err)
		}
		if rs.reconcile(t.Context()) != 3*time.Second {
			t.Fatal("health failure not detected")
		}
		rs.reconcile(t.Context())
		if err := os.Remove(cli + suffix); err != nil {
			t.Fatal(err)
		}
		if rs.reconcile(t.Context()) != 15*time.Second {
			t.Fatal("failed to reconnect")
		}
		after := serviceCall(t, manual, "POST", "", s.Token, `{"action":"token"}`, 200)
		if before.Token != after.Token {
			t.Fatal("lost rotated legacy token")
		}
	}
	s.remote.mu.Lock()
	active := s.remote.active
	s.remote.mu.Unlock()
	serviceCall(t, active.server.Handler, "GET", "/service", before.Token, "", 404)
	s.remote.disconnected(active)
	rs.reconcile(t.Context())
	if !serviceCall(t, manual, "POST", "", s.Token, `{"action":"status"}`, 200).Enabled {
		t.Fatal("failed to restart after Serve exit")
	}
	serviceCall(t, manual, "POST", "", "wrong", `{"action":"stop"}`, 401)
	if rs.port == 0 {
		t.Fatal("unauthorized request disabled retries")
	}
	serviceCall(t, manual, "POST", "", s.Token, `{"action":"stop"}`, 200)
	rs.reconcile(t.Context())
	if serviceCall(t, manual, "POST", "", s.Token, `{"action":"status"}`, 200).Enabled {
		t.Fatal("restart after manual stop")
	}
}
