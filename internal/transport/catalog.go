package transport

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

type catalogClient struct {
	workspace  *string
	root       func(*http.Request) (string, error)
	httpClient *http.Client
	cache      *catalogCache
}

type catalogPage struct {
	body  []byte
	until time.Time
}

type catalogCache struct {
	mu    sync.Mutex
	pages map[string]catalogPage
}

func (s *Server) catalogRoutes(mux *http.ServeMux) {
	c := catalogClient{
		httpClient: &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
		cache: &catalogCache{pages: make(map[string]catalogPage)},
	}
	if s.Manager != nil {
		c.workspace = &s.Manager.Workspace
		c.root = s.settingsWorkspace
	}
	mux.HandleFunc("POST /v1/catalog/skills/install", c.previewSkill)
	mux.HandleFunc("GET /v1/catalog/skills", c.searchSkills)
	mux.HandleFunc("GET /v1/catalog/skills/latest", c.latestSkill)
	mux.HandleFunc("GET /v1/catalog/skills/preview", c.previewSkill)
	mux.HandleFunc("GET /v1/catalog/mcp", c.searchMCP)
}

func catalogQuery(w http.ResponseWriter, r *http.Request) (string, bool) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" || len(q) > 240 {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "请输入搜索词（最多 240 字节）"))
		return "", false
	}
	return q, true
}

type catalogStatus struct {
	code       int
	retryAfter string
}

func (*catalogStatus) Error() string { return "catalog request failed" }

func catalogError(w http.ResponseWriter, err error) {
	status, message := http.StatusBadGateway, "暂时无法读取扩展目录，请重试"
	var upstream *catalogStatus
	if errors.As(err, &upstream) {
		switch upstream.code {
		case http.StatusTooManyRequests:
			status, message = http.StatusTooManyRequests, "目录请求过于频繁，请稍后重试"
			if upstream.retryAfter != "" {
				w.Header().Set("Retry-After", upstream.retryAfter)
			}
		case http.StatusNotFound, http.StatusGone:
			status, message = http.StatusNotFound, "此条目或版本已下架，请重新搜索"
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, status, map[string]*domain.Error{"error": domain.E("catalog_unavailable", message)})
}

// Only the two public directory hosts are contacted. Never pass workspace
// headers, bearer tokens or cookies to a directory.
func (c catalogClient) get(ctx context.Context, endpoint string, params url.Values, limit int64) ([]byte, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil ||
		(u.Host != "clawhub.ai" && u.Host != "registry.modelcontextprotocol.io") {
		return nil, errors.New("invalid catalog endpoint")
	}
	u.RawQuery = params.Encode()
	key := u.String()
	cacheable := c.cache != nil && (u.Path == "/api/v1/packages/search" || u.Path == "/api/v1/search" || u.Path == "/v0.1/servers")
	if cacheable {
		c.cache.mu.Lock()
		page := c.cache.pages[key]
		c.cache.mu.Unlock()
		if time.Now().Before(page.until) {
			return page.body, nil
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, key, nil)
	if err != nil {
		return nil, err
	}
	res, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, &catalogStatus{res.StatusCode, res.Header.Get("Retry-After")}
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, &http.MaxBytesError{Limit: limit}
	}
	if cacheable && json.Valid(body) {
		c.cache.mu.Lock()
		if len(c.cache.pages) >= 16 {
			var oldestKey string
			var oldest time.Time
			for k, page := range c.cache.pages {
				if oldest.IsZero() || page.until.Before(oldest) {
					oldestKey, oldest = k, page.until
				}
			}
			delete(c.cache.pages, oldestKey)
		}
		c.cache.pages[key] = catalogPage{body: body, until: time.Now().Add(5 * time.Minute)}
		c.cache.mu.Unlock()
	}
	return body, nil
}
