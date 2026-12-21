package main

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

	"github.com/BrianOGG/cloud-harness/internal/config"
)

func TestAdminCLI(t *testing.T) {
	setDiagnosticEnv(t, "", "")
	const owner = "test-primary-credential"
	t.Setenv("CLOUD_HARNESS_HTTP_TOKEN", owner)
	t.Setenv("XDG_RUNTIME_DIR", "")
	cases := []struct {
		args, method, path, input, output string
	}{
		{"bot enable", "PATCH", "/v1/bot", `{"enabled":true}`, `{"enabled":true,"token":"hidden"}`},
		{"bot disable", "PATCH", "/v1/bot", `{"enabled":false}`, `{"enabled":false}`},
		{"bot configure --auto-fetch-mb 1", "PATCH", "/v1/bot", `{"auto_fetch_mb":1}`, `{"auto_fetch_mb":1}`},
		{"bot configure --main-id=", "PATCH", "/v1/bot", `{"main_id":""}`, `{}`},
		{"bot configure --main-id server --auto-fetch-mb 10", "PATCH", "/v1/bot", `{"auto_fetch_mb":10,"main_id":"server"}`, `{}`},
		{"bot status", "GET", "/v1/bot", "", `{"peers":[{"id":"peer","token":"hidden"}]}`},
		{"devices issue --name phone", "POST", "/v1/devices", `{"name":"phone","scope":"client"}`, `{"id":"a","token":"once"}`},
		{"devices issue --name mac --scope dispatch", "POST", "/v1/devices", `{"name":"mac","scope":"dispatch"}`, `{"id":"b","token":"once"}`},
		{"devices issue --name pad --scope approve", "POST", "/v1/devices", `{"name":"pad","scope":"approve"}`, `{"id":"c","token":"once"}`},
		{"devices list", "GET", "/v1/devices", "", `[{"name":"pad","token":"hidden"}]`},
		{"devices revoke c", "DELETE", "/v1/devices/c", "", ""},
		{"remote enable --port 443", "PUT", "/v1/settings/remote/service", `{"port":443}`, `{"autostart":true}`},
		{"remote status", "GET", "/v1/settings/remote/service", "", `{"token":"hidden"}`},
		{"remote disable", "DELETE", "/v1/settings/remote/service", "", `{}`},
	}
	for _, tc := range cases {
		t.Run(tc.args, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer "+owner || r.Header.Get("Content-Type") != "application/json" {
					t.Error("missing authentication or JSON content type")
				}
				body, err := io.ReadAll(r.Body)
				if err != nil || r.Method != tc.method || r.URL.Path != tc.path || string(body) != tc.input {
					t.Errorf("unexpected request %s %s %s (%v)", r.Method, r.URL.Path, body, err)
				}
				if tc.output == "" {
					w.WriteHeader(http.StatusNoContent)
				} else {
					_, _ = io.WriteString(w, tc.output)
				}
			}))
			defer server.Close()
			t.Setenv("CLOUD_HARNESS_ADDR", server.Listener.Addr().String())
			var out, stderr bytes.Buffer
			if code := Main(strings.Fields(tc.args), &out, &stderr); code != 0 {
				t.Fatalf("exit %d: %s", code, stderr.String())
			}
			if strings.Contains(out.String(), "hidden") || strings.Contains(out.String(), owner) || stderr.Len() != 0 ||
				strings.Contains(out.String(), "once") != strings.Contains(tc.args, "issue") {
				t.Fatal("unexpected credential handling")
			}
			if tc.output != "" && !json.Valid(out.Bytes()) {
				t.Error("missing JSON result")
			}
		})
	}
}

func TestAdminCLIRejectsUnsafeRequests(t *testing.T) {
	setDiagnosticEnv(t, "", "")
	t.Setenv("CLOUD_HARNESS_HTTP_TOKEN", "test-admin-credential")
	t.Setenv("XDG_RUNTIME_DIR", "")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/bot" {
			t.Error("followed redirect or sent invalid command")
		}
		w.Header().Set("Location", "/forbidden")
		http.Error(w, "sensitive error", http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	t.Setenv("CLOUD_HARNESS_ADDR", server.Listener.Addr().String())
	for _, args := range []string{"bot status", "bot enable --addr example.org:1234", "bot configure --auto-fetch-mb -1", "devices issue --name bad --scope root", "devices revoke ../bot", "remote enable --port 65536"} {
		var out, stderr bytes.Buffer
		if Main(strings.Fields(args), &out, &stderr) == 0 || out.Len() != 0 || strings.Contains(stderr.String(), "sensitive") {
			t.Errorf("unexpected result for %s", args)
		}
	}
}

func TestServicePrivateAdmin(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("systemd user service")
	}
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	cfg := config.Config{ListenAddr: "127.0.0.1:0"}
	if err := configureUserService(&cfg, false); err != nil || cfg.HTTPToken == "" {
		t.Fatalf("service token: %v", err)
	}
	primary := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/bot" || r.Header.Get("Authorization") != "Bearer "+cfg.HTTPToken {
			t.Error("unexpected bridge request")
		}
		_, _ = io.WriteString(w, `{"id":"local-service"}`)
	})}
	dir := filepath.Dir(adminSocket())
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	stop, err := startServiceAdmin(primary, cfg.HTTPToken)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	var out bytes.Buffer
	if code := Main([]string{"bot", "status"}, &out, io.Discard); code != 0 || !strings.Contains(out.String(), "local-service") {
		t.Fatal("service discovery failed")
	}
	client, err := newLocalAdmin("")
	if err != nil {
		t.Fatal(err)
	}
	if client.do("GET", "/v1/sessions", nil, nil) == nil {
		t.Fatal("unexpected route exposed")
	}
}
