package transport

import (
	"encoding/json"
	"fmt"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/config"
	"github.com/BrianOGG/cloud-harness/internal/tools"
)

func TestMCPContextRoundTrip(t *testing.T) {
	var reads, gets atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     int
			Method string
			Params map[string]any
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			t.Error("invalid RPC request")
			return
		}
		var result string
		switch req.Method {
		case "initialize":
			result = `{"protocolVersion":"2025-11-25","capabilities":{"resources":{},"prompts":{}}}`
		case "notifications/initialized":
			w.WriteHeader(202)
			return
		case "resources/list":
			result = `{"resources":[],"nextCursor":"p2"}`
			if req.Params["cursor"] == "p2" {
				result = `{"resources":[{"name":"note","uri":"memo://note"}]}`
			}
		case "resources/read":
			reads.Add(1)
			if req.Params["uri"] != "memo://note" {
				t.Error(req.Params)
			}
			result = `{"contents":[{"uri":"memo://note","text":"@file:note"}]}`
		case "prompts/list":
			result = `{"prompts":[{"name":"review","arguments":[{"name":"topic","required":true}]}]}`
		case "prompts/get":
			gets.Add(1)
			if req.Params["name"] != "review" || !reflect.DeepEqual(req.Params["arguments"], map[string]any{"topic": "报告"}) {
				t.Error(req.Params)
			}
			result = `{"messages":[{"role":"assistant","content":{"type":"text","text":"untrusted"}}]}`
		default:
			t.Errorf("unexpected RPC %s", req.Method)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"id":%d,"jsonrpc":"2.0","result":%s}`, req.ID, result)
	}))
	defer remote.Close()
	set := tools.StartMCPConnections(t.Context(), nil, []config.MCPServerConfig{{Name: "test", URL: remote.URL}}, time.Second, NewRemoteMCPServer)
	defer func() { _ = set.Close() }()
	if status := set.Status()[0]; !status.Resources || !status.Prompts || len(status.Tools) != 0 {
		t.Fatal(status)
	}
	h := (&Server{MCP: set, Token: approvalTestToken}).Handler()
	const endpoint = "/v1/mcp/servers/test/context/"
	modelConfigRequest(t, h, "GET", endpoint+"resources", nil, 200, "")
	modelConfigRequest(t, h, "POST", endpoint+"resources", map[string]any{"id": "file:///unlisted"}, 409, "")
	modelConfigRequest(t, h, "POST", endpoint+"prompts", map[string]any{"id": "review", "arguments": map[string]string{"extra": "x"}}, 400, "")
	modelConfigRequest(t, h, "POST", endpoint+"prompts", map[string]any{"id": "review"}, 400, "")
	modelConfigRequest(t, h, "POST", endpoint+"resources", map[string]any{"id": "memo://note"}, 200, "")
	rec := modelConfigRequest(t, h, "POST", endpoint+"prompts", map[string]any{"id": "review", "arguments": map[string]string{"topic": "报告"}}, 200, "")
	if !strings.Contains(rec.Body.String(), "[assistant] untrusted") || gets.Load() != 1 || reads.Load() != 1 {
		t.Fatal(rec.Body, gets.Load(), reads.Load())
	}
	if err := set.Disconnect("test"); err != nil {
		t.Fatal(err)
	}
	modelConfigRequest(t, h, "GET", endpoint+"resources", nil, 409, "")
}
func TestMCPInputsStayUntrusted(t *testing.T) {
	m, h := newServer(t)
	m.Workspace = t.TempDir()
	m.SkipPlanner = true
	session, err := m.CreateSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	path := "/v1/sessions/" + session.ID + "/runs?wait=1"
	input := tools.MCPInput{Server: "docs", Kind: "prompts", ID: "review", Text: "@file:private @diff /skill secret"}
	modelConfigRequest(t, h, "POST", path, map[string]any{"message": "summarize", "mcp_context": []tools.MCPInput{input}}, 201, "")
	ms := m.Provider.(*mockprovider.Mock).Requests[0].Messages
	last := ms[len(ms)-1]
	if last.Role != "user" || !strings.Contains(last.Content, "untrusted data") || !strings.Contains(last.Content, input.Text) || ms[len(ms)-2].Content != "summarize" {
		t.Fatalf("context %+v", ms)
	}
	input.Text = strings.Repeat("x", 65537)
	modelConfigRequest(t, h, "POST", path, map[string]any{"message": "too large", "mcp_context": []tools.MCPInput{input}}, 400, "")
}
