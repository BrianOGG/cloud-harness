package transport

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

type directoryRoundTripper func(*http.Request) (*http.Response, error)

func (f directoryRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCatalogFetchBoundaries(t *testing.T) {
	const endpoint = "https://registry.modelcontextprotocol.io/v0.1/servers"
	status, calls := http.StatusOK, 0
	response := "{}"
	client := catalogClient{
		httpClient: &http.Client{Transport: directoryRoundTripper(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.Method != http.MethodGet || len(r.Header) != 0 || r.URL.Host != "registry.modelcontextprotocol.io" {
				t.Fatalf("unexpected catalog request %s %s with headers %v", r.Method, r.URL, r.Header)
			}
			return &http.Response{StatusCode: status, Header: http.Header{"Retry-After": {"60"}}, Body: io.NopCloser(strings.NewReader(response))}, nil
		})},
		cache: &catalogCache{pages: make(map[string]catalogPage)},
	}
	for _, invalid := range []string{"https://elsewhere.example/v0.1/servers", "http://registry.modelcontextprotocol.io", "https://user@clawhub.ai/"} {
		if _, err := client.get(t.Context(), invalid, nil, 4); err == nil {
			t.Fatal("accepted", invalid)
		}
	}
	q := url.Values{"search": {"abc"}}
	for range 2 {
		data, err := client.get(t.Context(), endpoint, q, 4)
		if string(data) != "{}" || err != nil {
			t.Fatal(string(data), err)
		}
	}
	if calls != 1 {
		t.Fatalf("made %d requests for identical searches", calls)
	}
	q.Set("search", "other")
	response = "large response"
	_, err := client.get(t.Context(), endpoint, q, 4)
	var tooLarge *http.MaxBytesError
	if !errors.As(err, &tooLarge) {
		t.Fatal(err)
	}
	status = 429
	_, err = client.get(t.Context(), endpoint, q, 4)
	w := httptest.NewRecorder()
	catalogError(w, err)
	if w.Code != 429 || w.Header().Get("Retry-After") != "60" {
		t.Fatal(w.Code, w.Header())
	}
}

func TestCatalogRoutesUseWorkspaceBearer(t *testing.T) {
	handler := (&Server{Token: "fixture"}).Handler()
	for _, path := range []string{"/v1/catalog/skills", "/v1/catalog/skills/preview", "/v1/catalog/mcp"} {
		r := httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, nil)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusUnauthorized {
			t.Fatal(path, w.Code)
		}
		r.Header.Set("Authorization", "Bearer fixture")
		w = httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusBadRequest {
			t.Fatal(path, w.Code)
		}
	}
}
