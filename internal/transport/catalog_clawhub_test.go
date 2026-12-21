package transport

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	skills "github.com/BrianOGG/cloud-harness/internal/context"
)

type clawHubTransport func(*http.Request) (*http.Response, error)

func (f clawHubTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type clawHubReply struct {
	path   string
	query  url.Values
	status int
	body   string
}

// Assert the complete sequence, including that rejected manifests never
// result in a file request. No test contacts the public catalog.
func clawHubFixture(t *testing.T, replies ...clawHubReply) catalogClient {
	t.Helper()
	next := 0
	t.Cleanup(func() {
		if next != len(replies) {
			t.Errorf("made %d requests, wanted %d", next, len(replies))
		}
	})
	return catalogClient{httpClient: &http.Client{Transport: clawHubTransport(func(r *http.Request) (*http.Response, error) {
		t.Helper()
		if next >= len(replies) {
			t.Fatalf("unexpected request %s", r.URL)
		}
		reply := replies[next]
		next++
		if r.Method != http.MethodGet || r.URL.Scheme != "https" || r.URL.Host != "clawhub.ai" || r.URL.Path != reply.path || !reflect.DeepEqual(r.URL.Query(), reply.query) {
			t.Fatalf("got %s %s, wanted GET https://clawhub.ai%s?%s", r.Method, r.URL, reply.path, reply.query.Encode())
		}
		return &http.Response{StatusCode: reply.status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(reply.body))}, nil
	})}}
}

func TestClawHubSearch(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want []clawHubSkillItem
	}{
		{"same slug from two owners", `{"results":[
			{"package":{"family":"skill","name":"weather","displayName":"Weather","ownerHandle":"steipete","latestVersion":"1.0.0","summary":"Forecast"}},
			{"package":{"family":"skill","name":"weather","ownerHandle":"thcjp","latestVersion":"1.0.1"}},
			{"package":{"family":"skill","name":"early","ownerHandle":"thcjp","latestVersion":null}},
			{"package":{"family":"skill","name":"missing-owner"}},
			{"package":{"family":"template","name":"weather","ownerHandle":"other"}}
		]}`, []clawHubSkillItem{
			{"Weather", "steipete", "weather", "1.0.0", "Forecast", "https://clawhub.ai/steipete/skills/weather"},
			{"weather", "thcjp", "weather", "1.0.1", "", "https://clawhub.ai/thcjp/skills/weather"},
			{"early", "thcjp", "early", "", "", "https://clawhub.ai/thcjp/skills/early"},
		}},
		{"empty", `{"results":[]}`, []clawHubSkillItem{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			query := url.Values{"q": {"weather & air"}, "family": {"skill"}, "limit": {"20"}}
			c := clawHubFixture(t, clawHubReply{"/api/v1/packages/search", query, 200, tc.body})
			w := httptest.NewRecorder()
			c.searchSkills(w, httptest.NewRequest(http.MethodGet, "/v1/catalog/skills?q=weather+%26+air", nil))
			var result struct{ Items []clawHubSkillItem }
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || !reflect.DeepEqual(result.Items, tc.want) {
				t.Fatalf("unexpected search response %d %s", w.Code, w.Body.String())
			}
		})
	}
}

const (
	clawHubManifestPath   = "/api/v1/skills/weather/versions/1.0.0"
	clawHubPreviewRequest = "/v1/catalog/skills/preview?owner=steipete&slug=weather&version=1.0.0"
	clawHubExample        = "---\r\nname: forecast\r\ndescription: 今日の予報\r\n---\r\nBody\r\n"
)

func clawHubManifestReply(files []map[string]any) clawHubReply {
	body, err := json.Marshal(map[string]any{
		"skill":   map[string]string{"slug": "weather"},
		"version": map[string]any{"version": "1.0.0", "files": files},
	})
	if err != nil {
		panic(err)
	}
	return clawHubReply{clawHubManifestPath, url.Values{"ownerHandle": {"steipete"}}, 200, string(body)}
}

func clawHubEntry(doc string) map[string]any {
	return map[string]any{"path": "SKILL.md", "size": len(doc), "sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(doc))), "contentType": "text/markdown; charset=utf-8"}
}

func clawHubFileReply(doc string) clawHubReply {
	return clawHubReply{"/api/v1/skills/weather/file", url.Values{"ownerHandle": {"steipete"}, "version": {"1.0.0"}, "path": {"SKILL.md"}}, 200, doc}
}

func TestClawHubPreview(t *testing.T) {
	maxDoc := clawHubExample + strings.Repeat("x", skills.MaxSkillBytes-len(clawHubExample))
	for _, tc := range []struct {
		name            string
		doc             string
		amend           func(map[string]any)
		wantFileRequest bool
		wantReason      string
	}{
		{"plain document", clawHubExample, nil, true, ""},
		{"exact byte limit", maxDoc, nil, true, ""},
		{"optional MIME absent", clawHubExample, func(f map[string]any) { delete(f, "contentType") }, true, ""},
		{"generic upload MIME", clawHubExample, func(f map[string]any) { f["contentType"] = "application/octet-stream" }, true, ""},
		{"unsupported MIME", clawHubExample, func(f map[string]any) { f["contentType"] = "application/zip" }, false, "Markdown"},
		{"oversize manifest", maxDoc + "x", nil, false, "64 KiB"},
		{"oversize response", maxDoc + "x", func(f map[string]any) { f["size"] = skills.MaxSkillBytes }, true, "64 KiB"},
		{"missing size", clawHubExample, func(f map[string]any) { delete(f, "size") }, false, "大小"},
		{"missing digest", clawHubExample, func(f map[string]any) { delete(f, "sha256") }, false, "SHA-256"},
		{"malformed digest", clawHubExample, func(f map[string]any) { f["sha256"] = strings.Repeat("z", 64) }, false, "SHA-256"},
		{"wrong digest", clawHubExample, func(f map[string]any) { f["sha256"] = strings.Repeat("0", 64) }, true, "SHA-256"},
		{"incorrect size", clawHubExample, func(f map[string]any) { f["size"] = 1 }, true, "大小"},
		{"invalid UTF8", clawHubExample + "\xff", nil, true, "UTF-8"},
		{"binary body", clawHubExample + "\x00", nil, true, "控制字符"},
		{"incompatible frontmatter", "---\nname: x\n---\nbody", nil, true, "description"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entry := clawHubEntry(tc.doc)
			if tc.amend != nil {
				tc.amend(entry)
			}
			replies := []clawHubReply{clawHubManifestReply([]map[string]any{entry})}
			if tc.wantFileRequest {
				replies = append(replies, clawHubFileReply(tc.doc))
			}
			w := httptest.NewRecorder()
			c := clawHubFixture(t, replies...)
			c.previewSkill(w, httptest.NewRequest(http.MethodGet, clawHubPreviewRequest, nil))
			var result struct {
				Files           []string
				Content, Reason *string
			}
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || !slices.Equal(result.Files, []string{"SKILL.md"}) {
				t.Fatalf("unexpected preview response %d %s", w.Code, w.Body.String())
			}
			if tc.wantReason == "" {
				if result.Reason != nil || result.Content == nil || *result.Content != tc.doc {
					t.Fatal("expected original file bytes only")
				}
			} else if result.Content != nil || result.Reason == nil || !strings.Contains(*result.Reason, tc.wantReason) {
				t.Errorf("expected only an incompatibility reason containing %q, got %s", tc.wantReason, w.Body.String())
			}
		})
	}
}

func TestClawHubIncompatibleManifest(t *testing.T) {
	for _, paths := range [][]string{{}, {"SKILL.md", "skill-card.md"}, {"docs/SKILL.md"}} {
		t.Run(strings.Join(paths, ","), func(t *testing.T) {
			var files []map[string]any
			for _, path := range paths {
				files = append(files, map[string]any{"path": path})
			}
			w := httptest.NewRecorder()
			c := clawHubFixture(t, clawHubManifestReply(files))
			c.previewSkill(w, httptest.NewRequest(http.MethodGet, clawHubPreviewRequest, nil))
			var result struct {
				Files   []string
				Content *string
				Reason  string
			}
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || !reflect.DeepEqual(result.Files, paths) || result.Content != nil || result.Reason == "" {
				t.Fatalf("unexpected manifest-only response %d %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestClawHubInvalidParameters(t *testing.T) {
	c := clawHubFixture(t)
	for _, q := range []string{"", "?q=" + strings.Repeat("x", 4096)} {
		w := httptest.NewRecorder()
		c.searchSkills(w, httptest.NewRequest(http.MethodGet, "/v1/catalog/skills"+q, nil))
		if w.Code != 400 {
			t.Errorf("expected invalid search to fail, got %d", w.Code)
		}
	}
	for _, q := range []string{"slug=s&version=1.0.0", "owner=o&slug=s", "owner=o&slug=..&version=1.0.0", "owner=o&slug=a%2Fb&version=1.0.0", "owner=o&slug=s&version=latest"} {
		w := httptest.NewRecorder()
		c.previewSkill(w, httptest.NewRequest(http.MethodGet, "/v1/catalog/skills/preview?"+q, nil))
		if w.Code != 400 {
			t.Errorf("expected invalid preview %q to fail, got %d", q, w.Code)
		}
	}
}

func TestClawHubUpstreamErrors(t *testing.T) {
	manifest := clawHubManifestReply([]map[string]any{clawHubEntry(clawHubExample)})
	for _, tc := range []struct {
		name    string
		replies []clawHubReply
	}{
		{"rate limited", []clawHubReply{{manifest.path, manifest.query, 429, "slow down"}}},
		{"unavailable", []clawHubReply{{manifest.path, manifest.query, 503, "outage"}}},
		{"malformed JSON", []clawHubReply{{manifest.path, manifest.query, 200, "{"}}},
		{"switched version", []clawHubReply{{manifest.path, manifest.query, 200, strings.ReplaceAll(manifest.body, "1.0.0", "2.0.0")}}},
		{"switched slug", []clawHubReply{{manifest.path, manifest.query, 200, strings.ReplaceAll(manifest.body, "weather", "other")}}},
		{"file removed", []clawHubReply{manifest, {"/api/v1/skills/weather/file", clawHubFileReply("").query, 404, "unavailable"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := clawHubFixture(t, tc.replies...)
			w := httptest.NewRecorder()
			c.previewSkill(w, httptest.NewRequest(http.MethodGet, clawHubPreviewRequest, nil))
			if w.Code < 400 || !json.Valid(w.Body.Bytes()) {
				t.Fatalf("expected a catalog error, got %d %s", w.Code, w.Body.String())
			}
			if tc.name == "rate limited" && w.Code != 429 {
				t.Errorf("rate-limit status %d", w.Code)
			}
		})
	}
}

func TestClawHubVettedBundle(t *testing.T) {
	doc := clawHubExample
	asset := strings.Repeat("\x00\xff", 107230) + "x"
	entry := clawHubEntry(asset)
	entry["path"] = "refs/a.bin"
	entry["contentType"] = "application/octet-stream"
	file := clawHubFileReply(asset)
	file.query.Set("path", "refs/a.bin")
	fixture := []clawHubReply{clawHubManifestReply([]map[string]any{clawHubEntry(doc), entry}), clawHubFileReply(doc), file}
	root := t.TempDir()
	c := clawHubFixture(t, append(fixture, fixture...)...)
	c.workspace = &root
	w := httptest.NewRecorder()
	endpoint := clawHubPreviewRequest + "&scope=project"
	c.previewSkill(w, httptest.NewRequest("GET", endpoint, nil))
	var p clawHubPreview
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &p) != nil || p.Plan == nil || len(p.Plan.Changes) != 2 || p.Reason != "" {
		t.Fatalf("preview %s", w.Body)
	}
	w = httptest.NewRecorder()
	c.previewSkill(w, httptest.NewRequest("POST", endpoint, strings.NewReader(`{"digest":"`+p.Plan.Digest+`"}`)))
	if w.Code != 200 {
		t.Fatalf("install %s", w.Body)
	}
	data, err := os.ReadFile(filepath.Join(root, ".agents/skills/forecast/refs/a.bin"))
	if err != nil || string(data) != asset {
		t.Fatal(err, data)
	}
}
func TestClawHubRefusesUnsafeManifest(t *testing.T) {
	for _, cases := range []struct {
		key   string
		value any
	}{
		{"type", "symlink"}, {"mode", "120777"}, {"mode", 41471}, {"path", "../external"}, {"path", "SKILL.md"}, {"path", "docs\\ref"}, {"size", skills.MaxBundleBytes}, {"target", "external"},
	} {
		f := clawHubEntry("extra")
		f["path"] = "extra.md"
		f[cases.key] = cases.value
		c := clawHubFixture(t, clawHubManifestReply([]map[string]any{clawHubEntry(clawHubExample), f}))
		p, _, err := c.fetchBundle(t.Context(), skills.SkillOrigin{Owner: "steipete", Slug: "weather", Version: "1.0.0"})
		if cases.key == "size" && (!strings.Contains(p.Reason, "extra.md") || !strings.Contains(p.Reason, "512 KiB")) {
			t.Errorf("missing size diagnostic: %s", p.Reason)
		}
		if err != nil || p.Reason == "" || p.Content != "" {
			t.Errorf("accepted invalid file %v, %+v", f, p)
		}
	}
}

func TestClawHubLatestOwner(t *testing.T) {
	for _, owner := range []string{"team", "other"} {
		c := clawHubFixture(t, clawHubReply{"/api/v1/skills/review", url.Values{"ownerHandle": {"team"}}, 200, `{"skill":{"slug":"review"},"owner":{"handle":"` + owner + `"},"latestVersion":{"version":"2.0"}}`})
		w := httptest.NewRecorder()
		c.latestSkill(w, httptest.NewRequest("GET", "/v1/catalog/skills/latest?owner=team&slug=review", nil))
		var origin skills.SkillOrigin
		if owner == "team" {
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &origin) != nil || origin.Version != "2.0" {
				t.Fatal(w.Code, w.Body)
			}
		} else if w.Code != 502 {
			t.Fatal(w.Code, w.Body)
		}
	}
}

func TestClawHubFlaggedVersion(t *testing.T) {
	reply := clawHubManifestReply([]map[string]any{clawHubEntry(clawHubExample)})
	reply.body = strings.Replace(reply.body, `"files":`, `"security":{"status":"suspicious"},"files":`, 1)
	p, _, err := clawHubFixture(t, reply).fetchBundle(t.Context(), skills.SkillOrigin{Owner: "steipete", Slug: "weather", Version: "1.0.0"})
	if err != nil || p.Reason == "" || p.Content != "" {
		t.Fatal(p, err)
	}
}
