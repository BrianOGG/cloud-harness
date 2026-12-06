package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestPreviewProxyDisabledEndpoints(t *testing.T) {
	srv := &Server{}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/v1/preview/ports")
	if err != nil {
		t.Fatalf("GET /v1/preview/ports: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	var status PreviewStatus
	if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if status.Enabled {
		t.Fatalf("expected enabled=false when Preview is nil")
	}

	req, _ := http.NewRequest(http.MethodPut, ts.URL+"/v1/preview/target", bytes.NewBufferString(`{"port":8000}`))
	req.Header.Set("Content-Type", "application/json")
	putResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("PUT /v1/preview/target: %v", err)
	}
	_ = putResp.Body.Close()
	if putResp.StatusCode < 400 {
		t.Fatalf("expected error status when Preview is nil, got %d", putResp.StatusCode)
	}
}

func TestPreviewProxyLifecycleAndForwarding(t *testing.T) {
	var seenHost, seenOrigin, seenURI string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenHost = r.Host
		seenOrigin = r.Header.Get("Origin")
		seenURI = r.URL.RequestURI()
		if r.URL.Path == "/redirect-local" {
			w.Header().Set("Location", "http://127.0.0.1:"+strconv.Itoa(portFromAddr(r.Host))+"/dashboard?tab=1#top")
			w.WriteHeader(http.StatusFound)
			return
		}
		if r.URL.Path == "/redirect-external" {
			w.Header().Set("Location", "https://example.com/out")
			w.WriteHeader(http.StatusFound)
			return
		}
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; script-src 'self'")
		w.Header().Set("Last-Modified", "Wed, 21 Oct 2015 07:28:00 GMT")
		w.Header().Set("ETag", `"v1"`)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "<h1>hello preview</h1>")
	}))
	defer upstream.Close()
	upstreamPort := portFromAddr(strings.TrimPrefix(upstream.URL, "http://"))
	if upstreamPort <= 0 {
		t.Fatalf("failed to parse upstream port from %q", upstream.URL)
	}

	proxy := NewPreviewProxy(PreviewProxyOptions{
		ListenAddr:    "127.0.0.1:19448",
		PublicURL:     "https://preview.example.ts.net:8448/",
		ExcludedPorts: []int{19447},
	})
	proxy.discoverPorts = func(excluded map[int]bool, _ string) []ListeningPort {
		if !excluded[19447] || !excluded[19448] || !excluded[22] {
			t.Errorf("expected excluded ports 19447, 19448, 22; got %v", excluded)
		}
		return []ListeningPort{{Port: upstreamPort, Process: "vite", Address: "127.0.0.1:" + strconv.Itoa(upstreamPort)}}
	}

	previewHTTP := httptest.NewServer(proxy.Handler())
	defer previewHTTP.Close()

	apiSrv := &Server{Preview: proxy}
	apiHTTP := httptest.NewServer(apiSrv.Handler())
	defer apiHTTP.Close()

	// 1. Placeholder when no target port is active.
	res, err := http.Get(previewHTTP.URL + "/")
	if err != nil {
		t.Fatalf("GET preview placeholder: %v", err)
	}
	body, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), "尚未选择预览端口") {
		t.Fatalf("unexpected placeholder response: status=%d body=%s", res.StatusCode, string(body))
	}

	// 2. Reject invalid / excluded / unreachable ports.
	putTarget := func(payload string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(http.MethodPut, apiHTTP.URL+"/v1/preview/target", bytes.NewBufferString(payload))
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("PUT target %s: %v", payload, err)
		}
		return resp
	}

	for _, tc := range []struct {
		name    string
		payload string
		want    int
	}{
		{"negative port", `{"port":-1}`, http.StatusBadRequest},
		{"too large port", `{"port":70000}`, http.StatusBadRequest},
		{"excluded api port", `{"port":19447}`, http.StatusBadRequest},
		{"excluded preview port", `{"port":19448}`, http.StatusBadRequest},
		{"excluded ssh port", `{"port":22}`, http.StatusBadRequest},
		{"invalid full url path", `{"port":` + strconv.Itoa(upstreamPort) + `,"path":"http://evil.com/x"}`, http.StatusBadRequest},
	} {
		resp := putTarget(tc.payload)
		_ = resp.Body.Close()
		if resp.StatusCode != tc.want {
			t.Fatalf("%s: status = %d, want %d", tc.name, resp.StatusCode, tc.want)
		}
	}

	// Pick an unused loopback port by binding then closing immediately.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen temp: %v", err)
	}
	closedPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	resp := putTarget(`{"port":` + strconv.Itoa(closedPort) + `}`)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("unreachable port: status = %d, want 409", resp.StatusCode)
	}

	// 3. Connect to live upstream port with custom path.
	resp = putTarget(`{"port":` + strconv.Itoa(upstreamPort) + `,"path":"app/index.html?v=2"}`)
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		t.Fatalf("connect live port: status = %d body=%s", resp.StatusCode, string(raw))
	}
	var status PreviewStatus
	if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	_ = resp.Body.Close()
	if !status.Enabled || status.ActivePort != upstreamPort {
		t.Fatalf("unexpected status: %+v", status)
	}
	if status.PublicURL != "https://preview.example.ts.net:8448" {
		t.Fatalf("public_url = %q", status.PublicURL)
	}
	if status.PreviewURL != "https://preview.example.ts.net:8448/app/index.html?v=2" {
		t.Fatalf("preview_url = %q", status.PreviewURL)
	}
	if len(status.ListeningPorts) != 1 || status.ListeningPorts[0].Port != upstreamPort {
		t.Fatalf("listening_ports = %+v", status.ListeningPorts)
	}

	// 4. Verify reverse proxy forwarding, Host/Origin rewrite, and frame header stripping.
	req, _ := http.NewRequest(http.MethodGet, previewHTTP.URL+"/assets/main.js?t=123", nil)
	req.Header.Set("Origin", "https://preview.example.ts.net:8448")
	fwdResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("proxied GET: %v", err)
	}
	fwdBody, _ := io.ReadAll(fwdResp.Body)
	_ = fwdResp.Body.Close()
	if fwdResp.StatusCode != http.StatusOK || string(fwdBody) != "<h1>hello preview</h1>" {
		t.Fatalf("proxied response mismatch: status=%d body=%q", fwdResp.StatusCode, string(fwdBody))
	}
	wantHost := "127.0.0.1:" + strconv.Itoa(upstreamPort)
	if seenHost != wantHost {
		t.Fatalf("upstream Host = %q, want %q", seenHost, wantHost)
	}
	if seenOrigin != "http://"+wantHost {
		t.Fatalf("upstream Origin = %q, want %q", seenOrigin, "http://"+wantHost)
	}
	if seenURI != "/assets/main.js?t=123" {
		t.Fatalf("upstream URI = %q", seenURI)
	}
	if got := fwdResp.Header.Get("X-Frame-Options"); got != "" {
		t.Fatalf("expected X-Frame-Options stripped, got %q", got)
	}
	if got := fwdResp.Header.Get("Cache-Control"); !strings.Contains(got, "no-store") {
		t.Fatalf("expected Cache-Control no-store, got %q", got)
	}
	if got := fwdResp.Header.Get("Last-Modified"); got != "" {
		t.Fatalf("expected Last-Modified stripped, got %q", got)
	}
	if got := fwdResp.Header.Get("ETag"); got != "" {
		t.Fatalf("expected ETag stripped, got %q", got)
	}
	if got := fwdResp.Header.Get("Content-Security-Policy"); got != "default-src 'self'; script-src 'self'" {
		t.Fatalf("CSP = %q, want frame-ancestors stripped cleanly", got)
	}

	// 5. Verify loopback Location redirects rewrite to relative paths while external redirects stay intact.
	noRedirectClient := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	redirResp, err := noRedirectClient.Get(previewHTTP.URL + "/redirect-local")
	if err != nil {
		t.Fatalf("GET redirect-local: %v", err)
	}
	_ = redirResp.Body.Close()
	if got := redirResp.Header.Get("Location"); got != "/dashboard?tab=1#top" {
		t.Fatalf("local redirect Location = %q, want /dashboard?tab=1#top", got)
	}

	extRedirResp, err := noRedirectClient.Get(previewHTTP.URL + "/redirect-external")
	if err != nil {
		t.Fatalf("GET redirect-external: %v", err)
	}
	_ = extRedirResp.Body.Close()
	if got := extRedirResp.Header.Get("Location"); got != "https://example.com/out" {
		t.Fatalf("external redirect Location = %q, want https://example.com/out", got)
	}

	// 6. When upstream exits, preview proxy returns friendly 502 HTML.
	upstream.Close()
	downResp, err := http.Get(previewHTTP.URL + "/")
	if err != nil {
		t.Fatalf("GET after upstream down: %v", err)
	}
	downBody, _ := io.ReadAll(downResp.Body)
	_ = downResp.Body.Close()
	if downResp.StatusCode != http.StatusBadGateway || !strings.Contains(string(downBody), "无法连接到") {
		t.Fatalf("expected 502 friendly error, got status=%d body=%s", downResp.StatusCode, string(downBody))
	}

	// 7. Disconnect target with port=0.
	resp = putTarget(`{"port":0}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("disconnect status = %d, want 200", resp.StatusCode)
	}
	var cleared PreviewStatus
	if err := json.NewDecoder(resp.Body).Decode(&cleared); err != nil {
		t.Fatalf("decode cleared: %v", err)
	}
	_ = resp.Body.Close()
	if cleared.ActivePort != 0 || cleared.PreviewURL != "" {
		t.Fatalf("expected cleared target, got %+v", cleared)
	}
}

func TestPreviewProxyHelpers(t *testing.T) {
	if got := stripFrameAncestorsCSP("frame-ancestors 'self'"); got != "" {
		t.Fatalf("strip single directive = %q, want empty", got)
	}
	if got := stripFrameAncestorsCSP("default-src 'self'; FRAME-ANCESTORS https://foo.bar; img-src data:"); got != "default-src 'self'; img-src data:" {
		t.Fatalf("strip mixed case = %q", got)
	}
	if addr, ok := parseLocalBindHex("0100007F", false); !ok || addr != "127.0.0.1" {
		t.Fatalf("parse ipv4 loopback = (%q, %v)", addr, ok)
	}
	if addr, ok := parseLocalBindHex("00000000000000000000000001000000", true); !ok || addr != "[::1]" {
		t.Fatalf("parse ipv6 loopback = (%q, %v)", addr, ok)
	}
	if _, ok := parseLocalBindHex("0200000A", false); ok {
		t.Fatalf("expected non-loopback ipv4 bind to be ignored")
	}
}

func TestDiscoverDarwinListeningPorts(t *testing.T) {
	const output = `p101
f7
n127.0.0.1:3000
f8
n127.0.0.1:3000
p102
cnode
f9
n127.0.0.1:3000
p202
cvite
f10
n*:4000
f11
n*:4000
p303
cpostgres
f12
n[::1]:5432
p404
cMy Server
f13
n[::]:6000
p505
cworker
f14
n192.168.1.20:3001
f15
n127.0.0.2:3002
f16
n127.0.0.1:22
f17
n*:32768
f18
n[::1]:5000
f19
n127.0.0.1:not-a-port
f20
n127.0.0.1:70000
f21
n127.0.0.1:3001->192.168.1.20:5555
`

	calls := 0
	run := func(ctx context.Context, args ...string) ([]byte, error) {
		calls++
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("expected lsof discovery context to have a deadline")
		}
		wantArgs := []string{"-nP", "-iTCP", "-sTCP:LISTEN", "-Fpcn"}
		if !reflect.DeepEqual(args, wantArgs) {
			t.Fatalf("lsof args = %v, want %v", args, wantArgs)
		}
		return []byte(output), nil
	}

	got := discoverDarwinListeningPorts(map[int]bool{22: true, 5000: true}, "", run)
	want := []ListeningPort{
		{Port: 3000, Process: "node", Address: "127.0.0.1:3000"},
		{Port: 4000, Process: "vite", Address: "0.0.0.0:4000"},
		{Port: 5432, Process: "postgres", Address: "[::1]:5432"},
		{Port: 6000, Process: "My Server", Address: "[::]:6000"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("listeners = %+v, want %+v", got, want)
	}
	if calls != 1 {
		t.Fatalf("lsof calls = %d, want 1", calls)
	}
}

func TestDiscoverDarwinListeningPortsWorkspaceFilter(t *testing.T) {
	root := t.TempDir()
	inside := filepath.Join(root, "service")
	outside := root + "-sibling"
	const listenerOutput = `p303
cpostgres
f12
n[::1]:5432
p101
cnode
f7
n127.0.0.1:3000
p202
cvite
f10
n*:4000
p404
cworker
f14
n127.0.0.1:6060
`
	cwdOutput := "p101\nfcwd\nn" + inside + "\n" +
		"p202\nfcwd\nn" + outside + "\n" +
		"p303\nfcwd\nn" + root + "\n"

	calls := 0
	run := func(ctx context.Context, args ...string) ([]byte, error) {
		calls++
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("expected lsof discovery context to have a deadline")
		}
		switch calls {
		case 1:
			wantArgs := []string{"-nP", "-iTCP", "-sTCP:LISTEN", "-Fpcn"}
			if !reflect.DeepEqual(args, wantArgs) {
				t.Fatalf("listener args = %v, want %v", args, wantArgs)
			}
			return []byte(listenerOutput), nil
		case 2:
			wantArgs := []string{"-a", "-p", "101,202,303,404", "-d", "cwd", "-Fpn"}
			if !reflect.DeepEqual(args, wantArgs) {
				t.Fatalf("cwd args = %v, want %v", args, wantArgs)
			}
			return []byte(cwdOutput), nil
		default:
			t.Fatalf("unexpected extra lsof call: %v", args)
			return nil, nil
		}
	}

	got := discoverDarwinListeningPorts(nil, root, run)
	want := []ListeningPort{
		{Port: 3000, Process: "node", Address: "127.0.0.1:3000"},
		{Port: 5432, Process: "postgres", Address: "[::1]:5432"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("workspace listeners = %+v, want %+v", got, want)
	}
	if calls != 2 {
		t.Fatalf("lsof calls = %d, want 2", calls)
	}
}

func TestDiscoverDarwinListeningPortsFailsClosed(t *testing.T) {
	const listenerOutput = `p101
cnode
f7
n127.0.0.1:3000
`

	t.Run("listener command error", func(t *testing.T) {
		run := func(context.Context, ...string) ([]byte, error) {
			return nil, errors.New("lsof failed")
		}
		if got := discoverDarwinListeningPorts(nil, "", run); len(got) != 0 {
			t.Fatalf("listeners on command error = %+v, want empty", got)
		}
	})

	t.Run("workspace command error", func(t *testing.T) {
		calls := 0
		run := func(context.Context, ...string) ([]byte, error) {
			calls++
			if calls == 1 {
				return []byte(listenerOutput), nil
			}
			return nil, errors.New("lsof cwd failed")
		}
		if got := discoverDarwinListeningPorts(nil, t.TempDir(), run); len(got) != 0 {
			t.Fatalf("listeners on cwd error = %+v, want empty", got)
		}
	})

	t.Run("nil runner", func(t *testing.T) {
		if got := discoverDarwinListeningPorts(nil, "", nil); len(got) != 0 {
			t.Fatalf("listeners with nil runner = %+v, want empty", got)
		}
	})
}

func TestPreviewBoundedBuffer(t *testing.T) {
	buffer := previewBoundedBuffer{limit: 5}
	for _, chunk := range []string{"abc", "de"} {
		n, err := buffer.Write([]byte(chunk))
		if err != nil || n != len(chunk) {
			t.Fatalf("Write(%q) = (%d, %v)", chunk, n, err)
		}
	}
	if buffer.exceeded {
		t.Fatal("buffer marked exceeded at exact limit")
	}
	if n, err := buffer.Write([]byte("f")); err != nil || n != 1 {
		t.Fatalf("overflow Write = (%d, %v)", n, err)
	}
	if !buffer.exceeded {
		t.Fatal("expected buffer to mark overflow")
	}
	if got := string(buffer.data); got != "abcde" {
		t.Fatalf("bounded data = %q, want abcde", got)
	}
	if n, err := buffer.Write([]byte("ignored")); err != nil || n != len("ignored") {
		t.Fatalf("post-overflow Write = (%d, %v)", n, err)
	}
	if got := string(buffer.data); got != "abcde" {
		t.Fatalf("data after overflow = %q, want abcde", got)
	}
}

func TestPreviewStatusReusesRecentPortDiscovery(t *testing.T) {
	proxy := NewPreviewProxy(PreviewProxyOptions{})
	calls := 0
	proxy.discoverPorts = func(map[int]bool, string) []ListeningPort {
		calls++
		return []ListeningPort{{Port: 5173}}
	}
	for range 3 {
		if got := proxy.Status("localhost", "http", "").ListeningPorts; len(got) != 1 || got[0].Port != 5173 {
			t.Fatalf("ports = %+v", got)
		}
	}
	if calls != 1 {
		t.Fatalf("discovery ran %d times within the cache window", calls)
	}
	proxy.Status("localhost", "http", t.TempDir())
	proxy.SetListenAddr("127.0.0.1:4000")
	proxy.Status("localhost", "http", "")
	if calls != 3 {
		t.Fatalf("discovery ran %d times, want a rescan per workspace and after the excluded ports change", calls)
	}
}
