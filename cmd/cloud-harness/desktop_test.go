package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/config"
)

func TestDesktopHostStartup(t *testing.T) {
	setDiagnosticEnv(t, "", "")
	root := t.TempDir()
	parent, send := io.Pipe()
	ready, stdout := io.Pipe()
	defer func() { _ = send.Close(); _ = ready.Close() }()
	var stderr bytes.Buffer
	done := make(chan int, 1)
	go func() {
		code := MainWithIO([]string{"serve", "--desktop", "--workspace", root, "--db", filepath.Join(root, "test.db"), "--provider", "mock"}, parent, stdout, &stderr)
		_ = stdout.Close()
		done <- code
	}()
	credential := strings.Repeat("1a", 32)
	if _, err := io.WriteString(send, credential+"\n"); err != nil {
		t.Fatal(err)
	}
	var hello struct {
		URL      string
		Protocol int
	}
	if err := json.NewDecoder(ready).Decode(&hello); err != nil {
		t.Fatal(err)
	}
	base, err := url.Parse(hello.URL)
	if err != nil || hello.Protocol != 1 || base.Scheme != "http" || base.Hostname() != "127.0.0.1" || base.Port() == "" || base.Port() == "0" {
		t.Fatal("invalid private host handshake")
	}
	client := &http.Client{Timeout: 5 * time.Second}
	for _, tc := range []struct {
		path, token string
		status      int
	}{{"/ui/", "", 200}, {"/v1/sessions", "", 401}, {"/v1/sessions", credential, 200}} {
		req, err := http.NewRequest(http.MethodGet, hello.URL+tc.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if tc.token != "" {
			req.Header.Set("Authorization", "Bearer "+tc.token)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != tc.status {
			t.Fatalf("%s status %d, want %d", tc.path, resp.StatusCode, tc.status)
		}
	}
	// An idle switch reserves shutdown on the private control pipe. HTTP
	// remains up until the native parent uses its normal EOF cleanup.
	if _, err := io.WriteString(send, "?"); err != nil {
		t.Fatal(err)
	}
	if line, err := bufio.NewReader(ready).ReadString('\n'); err != nil || line != "idle\n" {
		t.Fatalf("switch reply %q, %v", line, err)
	}
	_ = send.Close()
	select {
	case code := <-done:
		if code != 0 || strings.Contains(stderr.String(), credential) {
			t.Fatal("host failed to stop privately")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("orphaned desktop host after closing parent pipe")
	}
}

func TestDesktopHostRequiresPrivateCredentialAndLoopback(t *testing.T) {
	for _, tc := range []struct{ addr, input string }{
		{"0.0.0.0:0", strings.Repeat("ab", 32) + "\n"},
		{"127.0.0.1:0", ""},
		{"127.0.0.1:0", strings.Repeat("z", 64) + "\n"},
	} {
		cfg := config.Config{ListenAddr: tc.addr}
		err := configureDesktopHost(&cfg, strings.NewReader(tc.input))
		if err == nil || cfg.HTTPToken != "" {
			t.Fatal("invalid desktop configuration accepted")
		}
	}
}
