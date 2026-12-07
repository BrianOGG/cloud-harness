package provider

import (
	"context"
	"encoding/json"
	"github.com/BrianOGG/cloud-harness/internal/modelconfig"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const modelsDevURL = "https://models.dev/api.json"
const modelsDevTTL = 24 * time.Hour
const modelsDevTimeout = 60 * time.Second
const modelsDevRetryBackoff = time.Minute
const maxModelsDevBytes = 32 << 20
const modelsDevCacheVersion = 2

type modelsDevReasoningOption struct {
	Type   string   `json:"type"`
	Values []string `json:"values"`
}

type modelsDevCost struct {
	Input  float64 `json:"input"`
	Output float64 `json:"output"`
	Cached float64 `json:"cache_read"`
}

type modelsDevModel struct {
	ID               string                           `json:"id"`
	Name             string                           `json:"name"`
	Reasoning        bool                             `json:"reasoning"`
	ReasoningOptions []modelsDevReasoningOption       `json:"reasoning_options"`
	Modalities       struct{ Input, Output []string } `json:"modalities"`
	Limit            struct {
		Context int `json:"context"`
		Input   int `json:"input"`
		Output  int `json:"output"`
	} `json:"limit"`
	ToolCall bool           `json:"tool_call"`
	Cost     *modelsDevCost `json:"cost"`
}
type modelsDevProvider struct {
	ID     string                    `json:"id"`
	API    string                    `json:"api"`
	Models map[string]modelsDevModel `json:"models"`
}
type modelsDevDocument map[string]modelsDevProvider
type modelsDevCache struct {
	SchemaVersion int               `json:"schema_version,omitempty"`
	FetchedAt     time.Time         `json:"fetched_at"`
	Providers     modelsDevDocument `json:"providers"`
}
type modelsDevEntry struct {
	provider, api string
	model         modelsDevModel
}

// ModelsDev only fetches a fixed public URL. It never accepts credentials or an
// endpoint from provider configuration. The base URL is used locally for matching.
// A nil catalog still applies offline classification heuristics.
type ModelsDev struct {
	mu          sync.Mutex
	directory   string
	client      *http.Client
	now         func() time.Time
	loaded      bool
	cache       modelsDevCache
	index       map[string][]modelsDevEntry
	retryAfter  time.Time
	refreshing  bool
	refreshDone chan struct{}
	// Fixtures opt into synchronous refreshes; production callers stay non-blocking.
	refreshSync bool
}

func NewModelsDev(directory string) *ModelsDev {
	return &ModelsDev{directory: directory, client: &http.Client{
		Timeout:       modelsDevTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}, now: time.Now}
}

func (c *ModelsDev) path() string { return filepath.Join(c.directory, "models-dev-cache.json") }

func (c *ModelsDev) load() {
	if c.loaded {
		return
	}
	c.loaded = true
	if c.directory == "" {
		return
	}
	f, err := os.Open(c.path())
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	var cached modelsDevCache
	if json.NewDecoder(io.LimitReader(f, maxModelsDevBytes+1)).Decode(&cached) == nil && validModelsDevDocument(cached.Providers) {
		c.cache = cached
		c.reindex()
	}
}
func validModelsDevDocument(doc modelsDevDocument) bool {
	for _, p := range doc {
		if len(p.Models) > 0 {
			return true
		}
	}
	return false
}

func (c *ModelsDev) reindex() {
	c.index = map[string][]modelsDevEntry{}
	for pid, p := range c.cache.Providers {
		for mid, m := range p.Models {
			if m.ID == "" {
				m.ID = mid
			}
			key := modelID(m.ID)
			entry := modelsDevEntry{provider: pid, api: p.API, model: m}
			c.index[key] = append(c.index[key], entry)
		}
	}
	for id := range c.index {
		sort.Slice(c.index[id], func(i, j int) bool {
			a, b := c.index[id][i], c.index[id][j]
			if providerRank(a.provider) != providerRank(b.provider) {
				return providerRank(a.provider) < providerRank(b.provider)
			}
			if a.provider != b.provider {
				return a.provider < b.provider
			}
			return a.model.ID < b.model.ID
		})
	}
}

// Refresh starts a best-effort background refresh and returns immediately. The
// request is detached from the settings request context so a slow ~6.7 MB catalog
// can finish after the UI responds. Failed refreshes retain stale data, and a
// short retry backoff plus single-flight state avoids duplicate requests.
func (c *ModelsDev) Refresh(ctx context.Context) {
	if c == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	c.mu.Lock()
	c.load()
	now := c.now()
	fresh := c.cache.Providers != nil && c.cache.SchemaVersion >= modelsDevCacheVersion && now.Sub(c.cache.FetchedAt) < modelsDevTTL
	if c.refreshing || fresh || now.Before(c.retryAfter) {
		c.mu.Unlock()
		return
	}
	c.retryAfter = now.Add(modelsDevRetryBackoff)
	c.refreshing = true
	done := make(chan struct{})
	c.refreshDone = done
	wait := c.refreshSync
	c.mu.Unlock()

	if wait {
		c.refresh(ctx, done)
		return
	}
	go c.refresh(context.WithoutCancel(ctx), done)
}

// WaitForRefresh waits for an in-flight refresh started by Refresh. It returns
// immediately when no refresh is running or when ctx ends first.
func (c *ModelsDev) WaitForRefresh(ctx context.Context) {
	if c == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	c.mu.Lock()
	done := c.refreshDone
	c.mu.Unlock()
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-ctx.Done():
	}
}

func (c *ModelsDev) refresh(ctx context.Context, done chan struct{}) {
	defer func() {
		c.mu.Lock()
		c.refreshing = false
		close(done)
		c.mu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(ctx, modelsDevTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, modelsDevURL, nil)
	if err != nil {
		return
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "cloud-harness-model-catalog/1")
	res, err := c.client.Do(req)
	if err != nil {
		return
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxModelsDevBytes+1))
	if err != nil || len(raw) > maxModelsDevBytes {
		return
	}
	var doc modelsDevDocument
	if json.Unmarshal(raw, &doc) != nil || !validModelsDevDocument(doc) {
		return
	}

	next := modelsDevCache{SchemaVersion: modelsDevCacheVersion, Providers: doc}
	c.mu.Lock()
	next.FetchedAt = c.now()
	c.cache = next
	c.reindex()
	c.mu.Unlock()
	// Persist outside the lock so settings reads never wait on disk I/O.
	c.persist(next)
}

func (c *ModelsDev) persist(cache modelsDevCache) {
	if c.directory == "" {
		return
	}
	// Persist public data only, with the same atomic-write pattern as settings.
	if os.MkdirAll(c.directory, 0700) != nil {
		return
	}
	f, err := os.CreateTemp(c.directory, ".models-dev-*")
	if err != nil {
		return
	}
	defer func() { _ = os.Remove(f.Name()) }()
	err = json.NewEncoder(f).Encode(cache)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err == nil && closeErr == nil {
		_ = os.Rename(f.Name(), c.path())
	}
}

func modelID(id string) string {
	// Provider namespaces (including nvidia/stepfun-ai/) are transport aliases.
	parts := strings.Split(strings.TrimSpace(id), "/")
	return parts[len(parts)-1]
}
func providerRank(id string) int {
	switch id {
	case "stepfun", "stepfun-ai", "agnes", "openai", "anthropic", "google", "google-vertex", "deepseek", "mistral", "xai", "groq", "cerebras", "cohere", "moonshotai", "zai", "alibaba", "minimax":
		return 0
	case "requesty", "edenai", "opencode", "opencode-go", "llmgateway", "aihubmix", "openrouter":
		return 2
	}
	return 1
}
func apiMatch(base, api string) int {
	b, e1 := url.Parse(base)
	a, e2 := url.Parse(api)
	if e1 != nil || e2 != nil || b.Host == "" || !strings.EqualFold(b.Hostname(), a.Hostname()) {
		return -1
	}
	bp, ap := strings.TrimRight(b.Path, "/"), strings.TrimRight(a.Path, "/")
	if bp == "" {
		return 0
	}
	if bp == ap || strings.HasPrefix(bp, ap+"/") {
		return len(ap) + 1
	}
	return 0
}
func (c *ModelsDev) match(base, id string) (modelsDevModel, bool) {
	key := modelID(id)
	entries := c.index[key]
	if len(entries) == 0 {
		return builtinModelsDevModel(key)
	}
	best, score := entries[0], -1
	for _, e := range entries {
		if s := apiMatch(base, e.api); s > score {
			best, score = e, s
		}
	}
	return best.model, true
}

// matchPrice is stricter than capability enrichment: a price may only come
// from a provider whose API URL matches, or from a globally unique model id.
func (c *ModelsDev) matchPrice(base, id string) (modelsDevModel, bool) {
	key := modelID(id)
	entries := c.index[key]
	if len(entries) == 0 {
		return builtinModelsDevModel(key)
	}
	best, score := entries[0], -1
	matched := false
	for _, e := range entries {
		if s := apiMatch(base, e.api); s > 0 && s > score {
			best, score, matched = e, s, true
		}
	}
	if matched {
		return best.model, true
	}
	if len(entries) == 1 {
		return entries[0].model, true
	}
	return modelsDevModel{}, false
}

// builtinModelsDevModel is a minimal cold-cache snapshot for the StepFun
// models used by the app. Cached or freshly fetched catalog data always wins.
func builtinModelsDevModel(id string) (modelsDevModel, bool) {
	var name string
	var values []string
	switch id {
	case "step-5":
		name, values = "Step 5", []string{"low", "medium", "high", "xhigh", "max"}
	case "step-5-preview":
		name, values = "Step 5 Preview", []string{"low", "medium", "high"}
	default:
		return modelsDevModel{}, false
	}
	model := modelsDevModel{
		ID:               id,
		Name:             name,
		Reasoning:        true,
		ReasoningOptions: []modelsDevReasoningOption{{Type: "effort", Values: values}},
		ToolCall:         true,
	}
	model.Modalities.Input = []string{"text", "image", "video"}
	model.Modalities.Output = []string{"text"}
	return model, true
}

func has(items []string, value string) bool {
	for _, item := range items {
		if item == value {
			return true
		}
	}
	return false
}

func category(m modelsDevModel) string {
	// Router/realtime are special-purpose even when text output is advertised.
	text := strings.ToLower(m.ID + " " + m.Name)
	if strings.Contains(text, "router") || strings.Contains(text, "realtime") || strings.Contains(text, "real-time") {
		return "other"
	}
	if !has(m.Modalities.Output, "text") || len(m.Modalities.Input) == 1 && m.Modalities.Input[0] == "audio" || has(m.Modalities.Input, "audio") && !m.ToolCall {
		return "other"
	}
	return "chat"
}

func pickModelsDevReasoning(found modelsDevModel) (string, []string) {
	var fallbackType string
	for _, option := range found.ReasoningOptions {
		switch option.Type {
		case "effort":
			if len(option.Values) > 0 {
				return "effort", append([]string(nil), option.Values...)
			}
			if fallbackType == "" {
				fallbackType = "effort"
			}
		case "toggle":
			if fallbackType == "" {
				fallbackType = "toggle"
			}
		}
	}
	return fallbackType, nil
}

// Enrich reads the current/stale cache and minimal built-in fallback without
// network I/O. Call Refresh at the settings boundary, never during inference.
// Supplied IDs are always preserved.
// Upstream provider-declared specs win over models.dev fallback, and explicit
// manual overrides are never overwritten.
func (c *ModelsDev) Enrich(base, protocol string, models []modelconfig.Model) []modelconfig.Model {
	out := append([]modelconfig.Model{}, models...)
	if c != nil {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.load()
	}
	for i := range out {
		m := &out[i]
		if m.Category == "" {
			m.Category = modelconfig.ModelCategory(m.ID, m.DisplayName)
		}
		if m.Thinking == "" {
			m.Thinking = modelconfig.ThinkingSupport(protocol, m.ID)
		}
		if c == nil {
			continue
		}
		found, ok := c.match(base, m.ID)
		if !ok {
			continue
		}
		if m.DisplayName == "" && found.Name != "" {
			m.DisplayName = found.Name
		} else if m.SpecSource == "" && found.Name != "" {
			m.DisplayName = found.Name
		}
		m.Category = category(found)
		if m.SpecSource == "manual" {
			continue
		}
		hadProvider := m.SpecSource == "provider" || m.SpecSource == "mixed"
		usedFallback := false
		if m.ContextWindow == 0 {
			ctx := found.Limit.Context
			if ctx <= 0 {
				ctx = found.Limit.Input
			}
			if ctx > 0 && ctx <= modelconfig.MaxTokenLimit {
				m.ContextWindow = ctx
				usedFallback = true
			}
		}
		if m.MaxOutputTokens == 0 && found.Limit.Output > 0 && found.Limit.Output <= modelconfig.MaxTokenLimit {
			m.MaxOutputTokens = found.Limit.Output
			usedFallback = true
		}
		if m.InputCost == 0 && found.Cost != nil && found.Cost.Input > 0 {
			m.InputCost = found.Cost.Input
			usedFallback = true
		}
		if m.OutputCost == 0 && found.Cost != nil && found.Cost.Output > 0 {
			m.OutputCost = found.Cost.Output
			usedFallback = true
		}
		if m.CachedCost == 0 && found.Cost != nil && found.Cost.Cached > 0 {
			m.CachedCost = found.Cost.Cached
			usedFallback = true
		}
		if len(m.InputModalities) == 0 && len(found.Modalities.Input) > 0 {
			if normalized := modelconfig.NormalizeModalities(found.Modalities.Input); len(normalized) > 0 {
				m.InputModalities = normalized
				usedFallback = true
			}
		}
		// Keep explicit provider-supplied reasoning tiers; otherwise apply models.dev.
		if !(hadProvider && m.ReasoningType != "") {
			if !found.Reasoning {
				if !hadProvider || m.Thinking == "" || m.Thinking == "unknown" {
					m.Thinking, m.ReasoningType, m.ReasoningValues = "unsupported", "", nil
					usedFallback = true
				}
			} else {
				m.Thinking = "supported"
				rt, rv := pickModelsDevReasoning(found)
				m.ReasoningType, m.ReasoningValues = rt, rv
				usedFallback = true
			}
		}
		if usedFallback {
			if hadProvider {
				m.SpecSource = "mixed"
			} else {
				m.SpecSource = "models.dev"
			}
		}
	}
	return out
}

// Price returns models.dev per-million-token pricing for a matched model.
func (c *ModelsDev) Price(base, model string) (input, output, cached float64, ok bool) {
	if c == nil {
		return 0, 0, 0, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.load()
	record, found := c.matchPrice(base, model)
	if !found || record.Cost == nil || record.Cost.Input < 0 || record.Cost.Output < 0 || record.Cost.Cached < 0 {
		return 0, 0, 0, false
	}
	return record.Cost.Input, record.Cost.Output, record.Cost.Cached, true
}

func metadataImageInput(metadata map[string]modelconfig.Model, model string) (enabled, known bool) {
	if m, ok := metadata[model]; ok && len(m.InputModalities) > 0 {
		return has(m.InputModalities, "image"), true
	}
	return false, false
}

// imageInput reads known input modalities from the local model catalog.
// Compatible APIs with unknown capabilities still receive actual image blocks.
func (c *ModelsDev) imageInput(base, model string) (enabled, known bool) {
	if c == nil {
		return false, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.load()
	record, ok := c.match(base, model)
	if !ok || len(record.Modalities.Input) == 0 {
		return false, false
	}
	return has(record.Modalities.Input, "image"), true
}
