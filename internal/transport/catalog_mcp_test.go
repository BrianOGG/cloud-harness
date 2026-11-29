package transport

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
)

type mcpRegistryTransport func(*http.Request) (*http.Response, error)

func (f mcpRegistryTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func mcpRegistryResponse(body string) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func TestCatalogMCPProjectsRegistryMetadataOnly(t *testing.T) {
	const cursor = "io.github.tools/weather+rain:1.0"
	payload := `{
		"metadata":{"count":4,"nextCursor":"io.github.tools/wind:2"},
		"servers":[
			{"server":{"name":"io.github.tools/weather","title":"Weather","description":"Forecasts","version":"1",
				"repository":{"url":"https://github.com/tools/weather"},
				"remotes":[{"type":"streamable-http","url":"https://weather.example/mcp"},
					{"type":"streamable-http","url":"https://weather.example/mcp"},
					{"type":"streamable-http","url":"https://extra.example/mcp","headers":[{"name":"Authorization","isSecret":true}]},
					{"type":"streamable-http","url":"https://required.example/mcp","headers":[{"name":"X-API-Key","isRequired":true}]},
					{"type":"streamable-http","url":"https://fixed.example/mcp","headers":[{"name":"X-Test","value":"do-not-forward"}]},
					{"type":"streamable-http","url":"https://config.example/mcp","variables":{"region":{}}},
					{"type":"sse","url":"https://stream.example/mcp"}],
				"packages":[{"registryType":"npm","identifier":"@tools/weather","runtimeArguments":[{"value":"do-not-forward"}]},
					{"registryType":"npm","identifier":"@tools/weather"}]},
			 "_meta":{"io.modelcontextprotocol.registry/official":{"status":"active"}}},
			{"server":{"name":"io.github.tools/local","description":"A package","version":"2","repository":{"url":"https://user:not-public@example.com/project"},
				"packages":[{"registryType":"pypi","identifier":"weather-local","version":"0.5"}]}},
			{"server":{"name":"io.github.tools/old","version":"3","remotes":[{"type":"streamable-http","url":"https://old.example/mcp"}]},
			 "_meta":{"io.modelcontextprotocol.registry/official":{"status":"deprecated"}}},
			{"server":{"name":"io.github.tools/removed","version":"4"},
			 "_meta":{"io.modelcontextprotocol.registry/official":{"status":"deleted"}}}
		]}`
	calls := 0
	client := catalogClient{httpClient: &http.Client{Transport: mcpRegistryTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != http.MethodGet || r.URL.Scheme != "https" || r.URL.Host != "registry.modelcontextprotocol.io" || r.URL.Path != "/v0.1/servers" {
			t.Fatalf("unexpected outbound request: %s %v", r.Method, r.URL)
		}
		q := r.URL.Query()
		if q.Get("search") != "tools/weather" || q.Get("version") != "latest" || q.Get("limit") != "20" || q.Get("cursor") != cursor || len(q) != 4 {
			t.Fatalf("registry search parameters: %v", q)
		}
		return mcpRegistryResponse(payload), nil
	})}}
	params := url.Values{"q": {"tools/weather"}, "cursor": {cursor}, "endpoint": {"https://other.example/mcp"}}
	w := httptest.NewRecorder()
	client.searchMCP(w, httptest.NewRequest(http.MethodGet, "/v1/catalog/mcp?"+params.Encode(), nil))
	raw := w.Body.String()
	if calls != 1 || w.Code != http.StatusOK {
		t.Fatalf("calls=%d status=%d body=%s", calls, w.Code, raw)
	}
	for _, value := range []string{"do-not-forward", "not-public", "readonly", "runtimeArguments", "required.example", "fixed.example", "config.example", "stream.example"} {
		if strings.Contains(raw, value) {
			t.Errorf("publisher field exposed: %s", value)
		}
	}
	var page catalogMCPPage
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 3 || page.NextCursor != "io.github.tools/wind:2" {
		t.Fatalf("page=%+v", page)
	}
	remote, local, old := page.Items[0], page.Items[1], page.Items[2]
	if remote.Title != "Weather" || remote.Description != "Forecasts" || remote.SourceURL != "https://github.com/tools/weather" ||
		!slices.Equal(remote.Remotes, []string{"https://weather.example/mcp", "https://extra.example/mcp"}) ||
		!slices.Equal(remote.Packages, []string{"npm: @tools/weather"}) || len(remote.Notes) == 0 {
		t.Errorf("remote: %+v", remote)
	}
	if local.Title != local.Name || local.SourceURL != mcpRegistryEndpoint+"/io.github.tools%2Flocal/versions/2" ||
		local.Remotes == nil || len(local.Remotes) != 0 || len(local.Notes) == 0 || !slices.Equal(local.Packages, []string{"pypi: weather-local (0.5)"}) {
		t.Errorf("package: %+v", local)
	}
	if len(old.Remotes) != 0 || old.Packages == nil || len(old.Notes) == 0 {
		t.Errorf("deprecated: %+v", old)
	}
}

func TestCatalogMCPRemoteURL(t *testing.T) {
	for _, raw := range []string{
		"https://u:p@example.com/mcp", "javascript:alert(1)", "file:///mcp", "http://public.example/mcp", "http://localhost/mcp",
		"https://{region}.example/mcp", "https://example.com/%7Btenant%7D", "https://example.com/mcp?q=a", "https://example.com/mcp#ref",
		"https://127.0.0.1/mcp", "https://[::1]/mcp", "https://10.1.2.3/mcp", "https://foo.localhost/mcp", "https://example.org:70000/mcp",
		"https://example.org/%0aheader", "https://0x7f000001/mcp", "https://example.org/%5ctemplate", "https://[example.org]/mcp",
	} {
		if got := registryHTTPS(raw); got != "" {
			t.Errorf("accepted %q as %q", raw, got)
		}
	}
	if got := registryHTTPS("https://mcp.example:8443/api"); got != "https://mcp.example:8443/api" {
		t.Fatal(got)
	}
}

func TestCatalogMCPSourceLinkPreservesSetupPage(t *testing.T) {
	const setup = "https://docs.example.com/guide?client=desktop#setup"
	server := registryMCPServer{WebsiteURL: setup}
	if got := server.item("active").SourceURL; got != setup {
		t.Fatalf("publisher setup page = %q", got)
	}
	if got := registryHTTPS(setup); got != "" {
		t.Fatal("publisher documentation accepted as a transport endpoint")
	}
}

func TestCatalogMCPValidationAndEmptyPages(t *testing.T) {
	payload := `{"servers":null,"metadata":{"count":0}}`
	var upstreamErr error
	calls := 0
	upstreamStatus := http.StatusOK
	client := catalogClient{httpClient: &http.Client{Transport: mcpRegistryTransport(func(*http.Request) (*http.Response, error) {
		calls++
		if upstreamErr != nil {
			return nil, upstreamErr
		}
		resp := mcpRegistryResponse(payload)
		resp.StatusCode = upstreamStatus
		return resp, nil
	})}}
	search := func(query string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		client.searchMCP(w, httptest.NewRequest(http.MethodGet, "/v1/catalog/mcp?"+query, nil))
		return w
	}
	for _, query := range []string{"", "q=ab", "q=" + url.QueryEscape("天气"), "q=weather&cursor=a&cursor=b", "q=weather&cursor=%0A", "q=weather&cursor=" + strings.Repeat("x", 1025)} {
		if w := search(query); w.Code != http.StatusBadRequest || calls != 0 {
			t.Fatalf("query=%q status=%d calls=%d", query, w.Code, calls)
		}
	}
	if w := search("q=weather"); w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"items":[]}` {
		t.Fatalf("empty: %d %s", w.Code, w.Body)
	}
	for _, invalid := range []string{"not JSON", "{}", `{"servers":[],"metadata":{"count":1}}`, `{"servers":[],"metadata":{"count":0,"nextCursor":"previous"}}`} {
		payload = invalid
		if w := search("q=weather&cursor=previous"); w.Code < 400 {
			t.Fatalf("accepted invalid upstream page: %s", invalid)
		}
	}
	payload = `{"servers":[],"metadata":{"count":0}}`
	upstreamStatus = http.StatusTooManyRequests
	if w := search("q=weather"); w.Code < 400 {
		t.Fatal("registry rate limit became an empty page")
	}
	upstreamErr = errors.New("upstream unavailable")
	if w := search("q=weather"); w.Code < 400 {
		t.Fatal("upstream failure became an empty page")
	}
}
