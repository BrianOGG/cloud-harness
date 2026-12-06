package transport

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/config"
	"github.com/BrianOGG/cloud-harness/internal/tools"
)

const connectors = "/v1/mcp/servers"

func connectorRequest(t *testing.T, h http.Handler, method, path, body, token, origin string, want int) string {
	t.Helper()
	r := httptest.NewRequest(method, "http://localhost:19421"+path, strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:34567"
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s %s: expected %d, got %d %s", method, path, want, w.Code, w.Body.String())
	}
	return w.Body.String()
}

func TestMCPManageRemoteLifecycle(t *testing.T) {
	var requests atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("Authorization") != "" {
			t.Error("unexpected credentials")
		}
		w.Header().Set("Content-Type", "application/json")
		var f struct {
			ID     int
			Method string
		}
		if err := json.NewDecoder(r.Body).Decode(&f); err != nil {
			t.Error(err)
			return
		}
		switch f.Method {
		case "initialize":
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"protocolVersion":"2025-11-25"}}`, f.ID)
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":{"tools":[{"name":%q,"inputSchema":{"type":"object"}}]}}`, f.ID, strings.TrimPrefix(r.URL.Path, "/"))
		default:
			t.Error("unexpected method")
		}
	}))
	defer remote.Close()
	file := config.MCPFile{Path: filepath.Join(t.TempDir(), "config.json")}
	if err := os.WriteFile(file.Path, []byte(`{"provider":"mock","mcp_servers":[],"max_run_tokens":9007199254740993}`), 0600); err != nil {
		t.Fatal(err)
	}
	broker := tools.NewBroker(nil, nil)
	fork, err := broker.ForkWorkspace(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	start := func() *tools.MCPSet {
		cfg, err := config.Load(file.Path, func(string) string { return "" })
		if err != nil {
			t.Fatal(err)
		}
		if cfg.MaxRunTokens != 9007199254740993 || cfg.Provider != "mock" {
			t.Fatal("lost unrelated config")
		}
		set := tools.StartMCPConnections(t.Context(), broker, cfg.Servers, time.Second, NewRemoteMCPServer)
		t.Cleanup(func() { _ = set.Close() })
		return set
	}
	set := start()
	handler := (&Server{LoopbackBind: true, MCP: set, MCPFile: file}).Handler()
	const origin = "http://localhost:19421"
	call := func(method, path, body string, code int) string {
		t.Helper()
		return connectorRequest(t, handler, method, path, body, "", origin, code)
	}
	input := func(path string) string {
		return fmt.Sprintf(`{"name":"docs","url":%q,"readonly":true}`, remote.URL+"/"+path)
	}
	call("POST", connectors, input("v1"), 204)
	call("POST", connectors, input("v1"), 409)
	if requests.Load() != 0 || !strings.Contains(call("GET", connectors, "", 200), "disconnected") {
		t.Fatal("saving or a duplicate add started discovery")
	}
	if !strings.Contains(call("GET", connectors+"/docs", "", 200), remote.URL+"/v1") {
		t.Fatal("missing editable URL")
	}
	call("POST", connectors+"/docs/connect", "", 204)
	if !fork.Has("mcp.docs.v1") {
		t.Fatal("connection missing from workspace")
	}
	call("PUT", connectors+"/docs", input("v2"), 204)
	if broker.Has("mcp.docs.v1") || fork.Has("mcp.docs.v2") {
		t.Fatal("edit left tools registered")
	}
	call("POST", connectors+"/docs/connect", "", 204)
	call("POST", connectors+"/docs/disconnect", "", 204)
	if fork.Has("mcp.docs.v2") || !strings.Contains(call("GET", connectors+"/docs", "", 200), remote.URL+"/v2") {
		t.Fatal("disconnect did not retain the saved endpoint")
	}
	_ = set.Close()
	set = start()
	handler = (&Server{LoopbackBind: true, MCP: set, MCPFile: file}).Handler()
	if !fork.Has("mcp.docs.v2") || fork.Has("mcp.docs.v1") {
		t.Fatal("restart failed to reload edited endpoint")
	}
	call("DELETE", connectors+"/docs", "", 204)
	if fork.Has("mcp.docs.v2") || len(set.Status()) != 0 {
		t.Fatal("delete left live registrations")
	}
	call("GET", connectors+"/docs", "", 404)
	if len(start().Status()) != 0 {
		t.Fatal("deleted entry survived restart")
	}
	raw, err := os.ReadFile(file.Path)
	if err != nil || strings.Contains(string(raw), `"servers"`) || !strings.Contains(string(raw), `"mcp_servers": []`) {
		t.Fatal("changed CLI configuration alias")
	}
}

func TestMCPManageOAuthWithEmptyScopes(t *testing.T) {
	const origin = "http://localhost:19421"
	const form = `{"name":"docs","url":"https://mcp.invalid","readonly":%t,"oauth":{"issuer":"https://issuer.invalid","client_id":"public","redirect_uri":"http://localhost:19421/v1/mcp/oauth/callback","scopes":[]}}`
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			file := config.MCPFile{Path: filepath.Join(t.TempDir(), "mcp.json"), Dedicated: true}
			set := tools.StartMCPConnections(t.Context(), nil, nil, time.Second, NewRemoteMCPServer)
			defer func() { _ = set.Close() }()
			h := (&Server{MCP: set, MCPFile: file, LoopbackBind: true}).Handler()
			connectorRequest(t, h, http.MethodPost, connectors, fmt.Sprintf(form, false), "", origin, http.StatusNoContent)
			if method == http.MethodPut {
				connectorRequest(t, h, http.MethodPut, connectors+"/docs", fmt.Sprintf(form, true), "", origin, http.StatusNoContent)
			}
			connectorRequest(t, h, http.MethodDelete, connectors+"/docs", "", "", origin, http.StatusNoContent)
		})
	}
}

func TestMCPManageProtectedConfiguration(t *testing.T) {
	const token, origin = "fixture-admin-bearer", "http://localhost:19421"
	file := config.MCPFile{Path: filepath.Join(t.TempDir(), "config.json")}
	secretArg := "opaque-fixture-arg"
	cfgs := []config.MCPServerConfig{
		{Name: "local", Command: filepath.Join(t.TempDir(), "missing-operator-command"), Args: []string{secretArg}},
		{Name: "pinned", URL: "http://127.0.0.1:1/mcp", TokenEnv: "MCP_FIXTURE_UNSET"},
	}
	t.Setenv("MCP_FIXTURE_UNSET", "")
	raw, err := json.Marshal(map[string]any{"servers": cfgs})
	if err != nil || os.WriteFile(file.Path, raw, 0600) != nil {
		t.Fatal("write failed")
	}
	set := tools.StartMCPConnections(t.Context(), nil, cfgs, time.Second, NewRemoteMCPServer)
	defer func() { _ = set.Close() }()
	server := &Server{MCP: set, MCPFile: file, LoopbackBind: true}
	handler := server.Handler()
	manage := func(method, path, body, bearer, source string, want int) string {
		t.Helper()
		out := connectorRequest(t, handler, method, path, body, bearer, source, want)
		for _, private := range []string{secretArg, "missing-operator-command", "MCP_FIXTURE_UNSET", token} {
			if strings.Contains(out, private) {
				t.Fatal("private field in API response")
			}
		}
		return out
	}
	manage("GET", connectors, "", "", "", 200)
	for _, name := range []string{"pinned", "local"} {
		manage("GET", connectors+"/"+name, "", "", "", 200)
		manage("DELETE", connectors+"/"+name, "", "", origin, 403)
	}
	remote := `{"name":"new","url":"https://example.invalid/mcp"}`
	manage("POST", connectors, remote, "", "https://different.invalid", 403)
	manage("POST", connectors, `{"name":"new","url":"http://example.invalid/mcp"}`, "", origin, 400)
	manage("POST", connectors, `{"name":"new","url":"https://example.invalid","token_env":"MCP_FIXTURE_UNSET"}`, "", origin, 400)
	manage("POST", connectors, `{"name":"new","command":"placeholder","args":[]}`, "", origin, 400)
	server.Token = token
	manage("POST", connectors, remote, "", origin, 401)
	manage("POST", connectors, remote, token, "https://different.invalid", 403)
	manage("POST", connectors, `{"name":"new","url":"https://example.invalid","oauth":{"issuer":"https://issuer.invalid","client_id":"public","redirect_uri":"https://other.invalid/v1/mcp/oauth/callback"}}`, token, origin, 400)
	manage("PUT", connectors+"/pinned", `{"name":"pinned","url":"https://other.invalid"}`, token, origin, 403)
	manage("PUT", connectors+"/local", `{"name":"local","args":["replacement"]}`, token, origin, 400)
	manage("PUT", connectors+"/local", `{"name":"local","readonly":true}`, token, origin, 204)
	cfg, err := config.Load(file.Path, func(string) string { return "" })
	if err != nil || !cfg.Servers[0].Readonly || cfg.Servers[0].Command != cfgs[0].Command || cfg.Servers[0].Args[0] != secretArg || cfg.Servers[1].TokenEnv != cfgs[1].TokenEnv || cfg.Servers[1].URL != cfgs[1].URL {
		t.Fatal("operator-approved binding changed")
	}
	manage("DELETE", connectors+"/local", "", token, origin, 204)
	if len(set.Status()) != 1 {
		t.Fatal("deletion affected other servers")
	}
}

func TestMCPManagePreservesExistingOAuthCallback(t *testing.T) {
	const origin = "http://localhost:19421"
	const token = "fixture-desktop"
	const registered = "http://127.0.0.1:19420" + config.MCPOAuthCallbackPath
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) }))
	defer remote.Close()
	old := config.MCPServerConfig{Name: "docs", URL: remote.URL, OAuth: &config.MCPOAuthConfig{Issuer: remote.URL, ClientID: "public", RedirectURI: registered}}
	file := config.MCPFile{Path: filepath.Join(t.TempDir(), "mcp-servers.json"), Dedicated: true}
	if err := file.Change(old.Name, nil, &old); err != nil {
		t.Fatal(err)
	}
	set := tools.StartMCPConnections(t.Context(), nil, []config.MCPServerConfig{old}, time.Second, NewRemoteMCPServer)
	defer func() { _ = set.Close() }()
	handler := (&Server{MCP: set, MCPFile: file, Token: token, LoopbackBind: true}).Handler()
	save := func(method, name, callback string, status int) {
		t.Helper()
		form := mcpForm{Name: name, URL: remote.URL, Readonly: true}
		if callback != "" {
			form.OAuth = &config.MCPOAuthConfig{Issuer: remote.URL, ClientID: "public", RedirectURI: callback}
		}
		body, err := json.Marshal(form)
		if err != nil {
			t.Fatal(err)
		}
		path := connectors
		if method == "PUT" {
			path += "/" + name
		}
		connectorRequest(t, handler, method, path, string(body), token, origin, status)
	}
	save("PUT", "docs", registered, 204)
	save("PUT", "docs", "http://127.0.0.1:19422"+config.MCPOAuthCallbackPath, 400)
	save("POST", "other", registered, 400)
	disk, err := config.Load(file.Path, func(string) string { return "" })
	if err != nil || len(disk.Servers) != 1 || !disk.Servers[0].Readonly || disk.Servers[0].OAuth == nil || disk.Servers[0].OAuth.RedirectURI != registered {
		t.Fatal("readonly edit did not preserve the stored callback")
	}
	save("PUT", "docs", "", 204)
	save("PUT", "docs", registered, 400)
	save("PUT", "docs", origin+config.MCPOAuthCallbackPath, 204)
}

func TestMCPManagePersistenceFailureKeepsLiveRecord(t *testing.T) {
	file := config.MCPFile{Path: filepath.Join(t.TempDir(), "config.json")}
	offline := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	defer offline.Close()
	original := config.MCPServerConfig{Name: "docs", URL: offline.URL}
	if err := os.WriteFile(file.Path, []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := file.Change(original.Name, nil, &original); err != nil {
		t.Fatal(err)
	}
	set := tools.StartMCPConnections(t.Context(), nil, []config.MCPServerConfig{original}, time.Second, NewRemoteMCPServer)
	defer func() { _ = set.Close() }()
	server := (&Server{MCP: set, MCPFile: file, LoopbackBind: true}).Handler()
	if set.Status()[0].State != tools.MCPStateFailed {
		t.Fatal("expected failed connection to remain configured")
	}
	other := original
	other.URL = "https://operator.invalid/mcp"
	if err := file.Change(other.Name, &original, &other); err != nil {
		t.Fatal(err)
	}
	connectorRequest(t, server, "PUT", connectors+"/docs", `{"name":"docs","url":"https://new.invalid/mcp"}`, "", "", 409)
	current, ok := set.Configuration("docs")
	if !ok || current.URL != original.URL || set.Status()[0].State != tools.MCPStateFailed {
		t.Fatal("failed write changed live record")
	}
	disk, err := config.Load(file.Path, func(string) string { return "" })
	if err != nil || disk.Servers[0].URL != other.URL {
		t.Fatal("overwrote operator edit")
	}
}

func TestMCPManageLocalCommandOnlyInDesktop(t *testing.T) {
	const token, origin = "fixture-desktop-bearer", "http://localhost:19421"
	dir := t.TempDir()
	file := config.MCPFile{Path: filepath.Join(dir, "config.json")}
	if err := os.WriteFile(file.Path, []byte(`{"servers":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	executable, plain := filepath.Join(dir, "mcp-server"), filepath.Join(dir, "notes.txt")
	if os.WriteFile(executable, []byte("#!/bin/sh\nexit 0\n"), 0700) != nil || os.WriteFile(plain, nil, 0600) != nil {
		t.Fatal("write failed")
	}
	set := tools.StartMCPConnections(t.Context(), nil, nil, time.Second, NewRemoteMCPServer)
	defer func() { _ = set.Close() }()
	server := &Server{MCP: set, MCPFile: file, LoopbackBind: true, HTTPToken: token}
	handler := server.Handler()
	body := func(command string) string {
		raw, _ := json.Marshal(map[string]any{"name": "local", "command": command, "args": []string{"--stdio"}, "readonly": true})
		return string(raw)
	}
	// A bearer-protected web host still leaves commands to the operator.
	connectorRequest(t, handler, "POST", connectors, body(executable), token, origin, 400)
	if out := connectorRequest(t, handler, "GET", "/v1/mcp/management", "", token, origin, 200); strings.Contains(out, `"can_edit_local":true`) {
		t.Fatal("local commands offered outside the desktop app")
	}

	server.DesktopAddr = "127.0.0.1:19421"
	if out := connectorRequest(t, handler, "GET", "/v1/mcp/management", "", token, origin, 200); !strings.Contains(out, `"can_edit_local":true`) {
		t.Fatalf("desktop management: %s", out)
	}
	for _, bad := range []string{"mcp-server", plain, filepath.Join(dir, "missing")} {
		connectorRequest(t, handler, "POST", connectors, body(bad), token, origin, 400)
	}
	connectorRequest(t, handler, "POST", connectors, body(executable), token, origin, 204)
	if out := connectorRequest(t, handler, "GET", connectors+"/local", "", token, origin, 200); !strings.Contains(out, executable) || !strings.Contains(out, "--stdio") {
		t.Fatalf("the desktop form must return the command for correction: %s", out)
	}
	saved, _ := os.ReadFile(file.Path)
	if !strings.Contains(string(saved), executable) {
		t.Fatalf("command not persisted: %s", saved)
	}
	// Correcting a moved executable replaces only the command.
	moved := filepath.Join(dir, "mcp-server-2")
	if err := os.Rename(executable, moved); err != nil {
		t.Fatal(err)
	}
	connectorRequest(t, handler, "PUT", connectors+"/local", body(moved), token, origin, 204)
	if cfg, ok := set.Configuration("local"); !ok || cfg.Command != moved || !cfg.Readonly {
		t.Fatalf("live configuration: %+v", cfg)
	}
	// An unchanged command saves even after its file is gone.
	if err := os.Remove(moved); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"name": "local", "command": moved, "args": []string{"--stdio"}, "readonly": false})
	connectorRequest(t, handler, "PUT", connectors+"/local", string(raw), token, origin, 204)
	if cfg, ok := set.Configuration("local"); !ok || cfg.Command != moved || cfg.Readonly {
		t.Fatalf("read-only toggle: %+v", cfg)
	}
}
