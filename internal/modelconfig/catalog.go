// Package modelconfig discovers read-only catalogs without running inference.
package modelconfig

import (
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"strings"
	"time"
)

const MaxCatalogBytes = 4 << 20
const MaxCatalogModels = 1000

type Model struct {
	ID              string   `json:"id"`
	DisplayName     string   `json:"display_name,omitempty"`
	Thinking        string   `json:"thinking,omitempty"`
	ReasoningType   string   `json:"reasoning_type,omitempty"`
	ReasoningValues []string `json:"reasoning_values,omitempty"`
	Category        string   `json:"category,omitempty"`
	ContextWindow   int      `json:"context_window,omitempty"`
	MaxOutputTokens int      `json:"max_output_tokens,omitempty"`
	InputModalities []string `json:"input_modalities,omitempty"`
	InputCost       float64  `json:"input_cost,omitempty"`
	OutputCost      float64  `json:"output_cost,omitempty"`
	CachedCost      float64  `json:"cached_cost,omitempty"`
	SpecSource      string   `json:"spec_source,omitempty"`
}
type Detection struct {
	Protocol     string    `json:"protocol"`
	Models       []Model   `json:"models"`
	FetchedAt    time.Time `json:"fetched_at"`
	Alternatives []string  `json:"alternatives,omitempty"`
}
type CatalogError struct {
	Message        string
	UpstreamStatus int
}

func (e *CatalogError) Error() string { return e.Message }
func ValidProtocol(p string) bool     { return p == "openai" || p == "anthropic" || p == "gemini" }

// OfficialProtocol maps well-known hosts before any catalog probe.
func OfficialProtocol(host string) string {
	switch strings.ToLower(host) {
	case "generativelanguage.googleapis.com":
		return "gemini"
	case "api.anthropic.com":
		return "anthropic"
	}
	return ""
}

// NormalizeBaseURL is shared by save and discovery. No credentials in URLs.
func NormalizeBaseURL(base string) (string, error) {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	u, err := url.Parse(base)
	if err != nil {
		return "", errors.New("服务地址必须使用 HTTPS，仅本机回环地址允许 HTTP")
	}
	ip := net.ParseIP(u.Hostname())
	loopback := strings.EqualFold(u.Hostname(), "localhost") || ip != nil && ip.IsLoopback()
	if u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(base, "#") || !(u.Scheme == "https" || u.Scheme == "http" && loopback) {
		return "", errors.New("服务地址必须使用 HTTPS，且不能包含用户信息、查询参数或片段；仅本机回环地址允许 HTTP")
	}
	return base, nil
}

// ThinkingSupport is conservative: unknown models may try the parameter.
func ThinkingSupport(protocol, model string) string {
	m := strings.ToLower(strings.TrimPrefix(model, "models/"))
	for _, prefix := range []string{"gpt-3.5", "gpt-4", "chatgpt-4o", "claude-2", "claude-instant", "claude-3-haiku", "claude-3-sonnet", "claude-3-opus", "claude-3-5", "gemini-1.", "gemini-2.0"} {
		if strings.HasPrefix(m, prefix) {
			return "unsupported"
		}
	}
	for _, prefix := range []string{"o1", "o3", "o4", "gpt-5", "gpt-6", "claude-3-7", "claude-sonnet-4", "claude-opus-4", "claude-haiku-4", "gemini-2.5", "gemini-3"} {
		if strings.HasPrefix(m, prefix) {
			return "supported"
		}
	}
	return "unknown"
}
func parseObject(raw []byte) (map[string]json.RawMessage, error) {
	if len(raw) > MaxCatalogBytes {
		return nil, errors.New("模型列表响应超过 4 MiB")
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil || obj == nil {
		return nil, errors.New("服务未返回有效的模型列表")
	}
	return obj, nil
}

const MaxTokenLimit = 100_000_000

// NormalizeModalities deduplicates, lowercases, and filters input modality tags.
func NormalizeModalities(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	out := make([]string, 0, min(len(items), 8))
	seen := make(map[string]bool, len(items))
	for _, raw := range items {
		v := strings.ToLower(strings.TrimSpace(raw))
		switch v {
		case "file", "document":
			v = "pdf"
		}
		if v == "" || len(v) > 32 || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
		if len(out) == 16 {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func clampTokens(n int) int {
	if n <= 0 || n > MaxTokenLimit {
		return 0
	}
	return n
}

func firstPositive(values ...int) int {
	for _, v := range values {
		if clamped := clampTokens(v); clamped > 0 {
			return clamped
		}
	}
	return 0
}

type capSupport struct {
	Supported *bool
}

func (c *capSupport) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		return nil
	}
	var b bool
	if json.Unmarshal(data, &b) == nil {
		c.Supported = &b
		return nil
	}
	var obj struct {
		Supported *bool `json:"supported"`
		Enabled   *bool `json:"enabled"`
	}
	if json.Unmarshal(data, &obj) == nil {
		c.Supported = obj.Supported
		if c.Supported == nil {
			c.Supported = obj.Enabled
		}
	}
	return nil
}

type thinkingField struct {
	Value string
}

func (t *thinkingField) UnmarshalJSON(data []byte) error {
	var s string
	if json.Unmarshal(data, &s) == nil {
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "supported", "unsupported", "unknown":
			t.Value = strings.ToLower(strings.TrimSpace(s))
		}
		return nil
	}
	var b bool
	if json.Unmarshal(data, &b) == nil {
		if b {
			t.Value = "supported"
		} else {
			t.Value = "unsupported"
		}
		return nil
	}
	var obj struct {
		Supported *bool `json:"supported"`
	}
	if json.Unmarshal(data, &obj) == nil && obj.Supported != nil {
		if *obj.Supported {
			t.Value = "supported"
		} else {
			t.Value = "unsupported"
		}
	}
	return nil
}

type reasoningOption struct {
	Type   string   `json:"type"`
	Values []string `json:"values"`
}

// PickReasoningOption prefers explicit effort levels over a bare toggle when a
// catalog advertises both, while preserving toggle-only models unchanged.
func PickReasoningOption(options []reasoningOption) (string, []string) {
	var fallbackType string
	for _, option := range options {
		switch option.Type {
		case "effort":
			if len(option.Values) > 0 {
				vals := make([]string, 0, min(len(option.Values), 32))
				seen := map[string]bool{}
				for _, v := range option.Values {
					v = strings.ToLower(strings.TrimSpace(v))
					if v != "" && len(v) <= 32 && !seen[v] {
						seen[v] = true
						vals = append(vals, v)
					}
					if len(vals) == 32 {
						break
					}
				}
				if len(vals) > 0 {
					return "effort", vals
				}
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

func parseData(raw []byte, protocol string) ([]Model, error) {
	obj, err := parseObject(raw)
	if err != nil {
		return nil, err
	}
	type catalogRow struct {
		ID                  string            `json:"id"`
		DisplayName         string            `json:"display_name"`
		Name                string            `json:"name"`
		Object              string            `json:"object"`
		Type                string            `json:"type"`
		Thinking            thinkingField     `json:"thinking"`
		Reasoning           capSupport        `json:"reasoning"`
		ReasoningOptions    []reasoningOption `json:"reasoning_options"`
		ContextWindow       int               `json:"context_window"`
		ContextLength       int               `json:"context_length"`
		MaxModelLen         int               `json:"max_model_len"`
		MaxContextLength    int               `json:"max_context_length"`
		MaxInputTokens      int               `json:"max_input_tokens"`
		InputTokenLimit     int               `json:"input_token_limit"`
		MaxOutputTokens     int               `json:"max_output_tokens"`
		MaxCompletionTokens int               `json:"max_completion_tokens"`
		MaxTokens           int               `json:"max_tokens"`
		OutputTokenLimit    int               `json:"output_token_limit"`
		TopProvider         struct {
			ContextLength       int `json:"context_length"`
			MaxCompletionTokens int `json:"max_completion_tokens"`
		} `json:"top_provider"`
		Limit struct {
			Context int `json:"context"`
			Input   int `json:"input"`
			Output  int `json:"output"`
		} `json:"limit"`
		Limits struct {
			Context int `json:"context"`
			Input   int `json:"input"`
			Output  int `json:"output"`
		} `json:"limits"`
		Modalities struct {
			Input []string `json:"input"`
		} `json:"modalities"`
		Architecture struct {
			InputModalities []string `json:"input_modalities"`
		} `json:"architecture"`
		InputModalities     []string   `json:"input_modalities"`
		SupportsVision      capSupport `json:"supports_vision"`
		Vision              capSupport `json:"vision"`
		SupportedParameters []string   `json:"supported_parameters"`
		Capabilities        struct {
			ImageInput capSupport `json:"image_input"`
			Vision     capSupport `json:"vision"`
			VideoInput capSupport `json:"video_input"`
			Video      capSupport `json:"video"`
			AudioInput capSupport `json:"audio_input"`
			Audio      capSupport `json:"audio"`
			PDFInput   capSupport `json:"pdf_input"`
			PDF        capSupport `json:"pdf"`
			Thinking   capSupport `json:"thinking"`
			Effort     struct {
				Supported *bool      `json:"supported"`
				Low       capSupport `json:"low"`
				Medium    capSupport `json:"medium"`
				High      capSupport `json:"high"`
				XHigh     capSupport `json:"xhigh"`
				Max       capSupport `json:"max"`
			} `json:"effort"`
		} `json:"capabilities"`
	}
	var rows []json.RawMessage
	if json.Unmarshal(obj["data"], &rows) != nil || rows == nil {
		return nil, errors.New("服务未返回有效的模型列表")
	}
	out := make([]Model, 0, min(len(rows), MaxCatalogModels))
	seen := map[string]bool{}
	for _, item := range rows {
		// Gateways use incompatible types for optional metadata. encoding/json
		// still decodes the remaining fields after an UnmarshalTypeError.
		var row catalogRow
		if err := json.Unmarshal(item, &row); err != nil {
			var mismatch *json.UnmarshalTypeError
			if !errors.As(err, &mismatch) {
				continue
			}
		}
		row.ID = strings.TrimSpace(row.ID)
		if row.ID == "" || len(row.ID) > 200 || seen[row.ID] {
			continue
		}
		seen[row.ID] = true
		displayName := strings.TrimSpace(row.DisplayName)
		if displayName == "" && row.Name != "" && row.Name != row.ID && len(row.Name) <= 500 {
			displayName = strings.TrimSpace(row.Name)
		}

		ctxWindow := firstPositive(
			row.ContextWindow,
			row.ContextLength,
			row.MaxModelLen,
			row.MaxContextLength,
			row.MaxInputTokens,
			row.InputTokenLimit,
			row.TopProvider.ContextLength,
			row.Limit.Context,
			row.Limit.Input,
			row.Limits.Context,
			row.Limits.Input,
		)
		maxOutput := firstPositive(
			row.MaxOutputTokens,
			row.MaxCompletionTokens,
			row.MaxTokens,
			row.TopProvider.MaxCompletionTokens,
			row.OutputTokenLimit,
			row.Limit.Output,
			row.Limits.Output,
		)

		var modalities []string
		switch {
		case len(row.Modalities.Input) > 0:
			modalities = NormalizeModalities(row.Modalities.Input)
		case len(row.Architecture.InputModalities) > 0:
			modalities = NormalizeModalities(row.Architecture.InputModalities)
		case len(row.InputModalities) > 0:
			modalities = NormalizeModalities(row.InputModalities)
		default:
			var inferred []string
			capDeclared := false
			addIf := func(flag *bool, name string) {
				if flag == nil {
					return
				}
				capDeclared = true
				if *flag {
					inferred = append(inferred, name)
				}
			}
			addIf(row.Capabilities.ImageInput.Supported, "image")
			addIf(row.Capabilities.Vision.Supported, "image")
			addIf(row.SupportsVision.Supported, "image")
			addIf(row.Vision.Supported, "image")
			addIf(row.Capabilities.VideoInput.Supported, "video")
			addIf(row.Capabilities.Video.Supported, "video")
			addIf(row.Capabilities.AudioInput.Supported, "audio")
			addIf(row.Capabilities.Audio.Supported, "audio")
			addIf(row.Capabilities.PDFInput.Supported, "pdf")
			addIf(row.Capabilities.PDF.Supported, "pdf")
			if capDeclared {
				modalities = NormalizeModalities(append([]string{"text"}, inferred...))
			}
		}

		thinking := ThinkingSupport(protocol, row.ID)
		explicitThinking := false
		if row.Thinking.Value != "" {
			thinking = row.Thinking.Value
			explicitThinking = true
		} else if row.Reasoning.Supported != nil {
			explicitThinking = true
			if *row.Reasoning.Supported {
				thinking = "supported"
			} else {
				thinking = "unsupported"
			}
		} else if row.Capabilities.Thinking.Supported != nil {
			explicitThinking = true
			if *row.Capabilities.Thinking.Supported {
				thinking = "supported"
			} else {
				thinking = "unsupported"
			}
		}

		reasoningType, reasoningValues := PickReasoningOption(row.ReasoningOptions)
		if reasoningType == "" && row.Capabilities.Effort.Supported != nil && *row.Capabilities.Effort.Supported {
			var levels []string
			for _, lv := range []struct {
				name string
				sup  *bool
			}{
				{"low", row.Capabilities.Effort.Low.Supported},
				{"medium", row.Capabilities.Effort.Medium.Supported},
				{"high", row.Capabilities.Effort.High.Supported},
				{"xhigh", row.Capabilities.Effort.XHigh.Supported},
				{"max", row.Capabilities.Effort.Max.Supported},
			} {
				if lv.sup != nil && *lv.sup {
					levels = append(levels, lv.name)
				}
			}
			if len(levels) > 0 {
				reasoningType = "effort"
				reasoningValues = levels
				thinking = "supported"
				explicitThinking = true
			}
		}
		if !explicitThinking {
			for _, param := range row.SupportedParameters {
				p := strings.ToLower(strings.TrimSpace(param))
				if p == "reasoning" || p == "include_reasoning" || p == "reasoning_effort" {
					thinking = "supported"
					explicitThinking = true
					break
				}
			}
		}
		if reasoningType != "" {
			thinking = "supported"
			explicitThinking = true
		}

		source := ""
		if ctxWindow > 0 || maxOutput > 0 || len(modalities) > 0 || explicitThinking || reasoningType != "" {
			source = "provider"
		}
		out = append(out, Model{
			ID:              row.ID,
			DisplayName:     displayName,
			Thinking:        thinking,
			ReasoningType:   reasoningType,
			ReasoningValues: reasoningValues,
			ContextWindow:   ctxWindow,
			MaxOutputTokens: maxOutput,
			InputModalities: modalities,
			SpecSource:      source,
		})
		if len(out) == MaxCatalogModels {
			break
		}
	}
	if len(rows) > 0 && len(out) == 0 {
		return nil, errors.New("模型列表中没有有效的模型 ID")
	}
	return out, nil
}
func ParseOpenAIModels(raw []byte) ([]Model, error)    { return parseData(raw, "openai") }
func ParseAnthropicModels(raw []byte) ([]Model, error) { return parseData(raw, "anthropic") }
func ParseGeminiModels(raw []byte) ([]Model, error) {
	obj, err := parseObject(raw)
	if err != nil {
		return nil, err
	}
	var rows []struct {
		Name             string
		DisplayName      string
		Methods          []string `json:"supportedGenerationMethods"`
		InputTokenLimit  int      `json:"inputTokenLimit"`
		OutputTokenLimit int      `json:"outputTokenLimit"`
		Thinking         *bool    `json:"thinking"`
	}
	if data, ok := obj["models"]; !ok || string(data) == "null" || json.Unmarshal(data, &rows) != nil {
		return nil, errors.New("服务未返回有效的 Gemini 模型列表")
	}
	out := make([]Model, 0, min(len(rows), MaxCatalogModels))
	seen := map[string]bool{}
	for _, row := range rows {
		if !strings.HasPrefix(row.Name, "models/") {
			continue
		}
		generates := false
		for _, method := range row.Methods {
			if method == "generateContent" {
				generates = true
			}
		}
		id := strings.TrimPrefix(row.Name, "models/")
		if !generates || id == "" || len(id) > 200 || seen[id] {
			continue
		}
		seen[id] = true
		thinking := ThinkingSupport("gemini", id)
		explicitThinking := false
		if row.Thinking != nil {
			explicitThinking = true
			if *row.Thinking {
				thinking = "supported"
			} else {
				thinking = "unsupported"
			}
		}
		ctxWindow := clampTokens(row.InputTokenLimit)
		maxOutput := clampTokens(row.OutputTokenLimit)
		source := ""
		if ctxWindow > 0 || maxOutput > 0 || explicitThinking {
			source = "provider"
		}
		out = append(out, Model{
			ID:              id,
			DisplayName:     row.DisplayName,
			Thinking:        thinking,
			ContextWindow:   ctxWindow,
			MaxOutputTokens: maxOutput,
			SpecSource:      source,
		})
		if len(out) == MaxCatalogModels {
			break
		}
	}
	return out, nil
}

// DetectProtocol ranks protocol-specific shapes above generic OpenAI data arrays.
func DetectProtocol(raw []byte) (string, []Model, error) {
	obj, err := parseObject(raw)
	if err != nil {
		return "", nil, err
	}
	if _, ok := obj["models"]; ok {
		var rows []struct{ Name string }
		if json.Unmarshal(obj["models"], &rows) == nil && string(obj["models"]) != "null" {
			valid := len(rows) == 0
			for _, row := range rows {
				if strings.HasPrefix(row.Name, "models/") {
					valid = true
				}
			}
			if valid {
				if models, err := ParseGeminiModels(raw); err == nil {
					return "gemini", models, nil
				}
			}
		}
	}
	var rows []map[string]json.RawMessage
	if json.Unmarshal(obj["data"], &rows) != nil || string(obj["data"]) == "null" || obj["data"] == nil {
		return "", nil, errors.New("无法识别模型列表协议")
	}
	_, anthropic := obj["has_more"]
	for _, row := range rows {
		if string(row["type"]) == `"model"` || row["display_name"] != nil {
			anthropic = true
		}
	}
	if anthropic {
		models, err := ParseAnthropicModels(raw)
		return "anthropic", models, err
	}
	if len(rows) > 0 {
		valid := false
		for _, row := range rows {
			if string(row["object"]) == `"model"` || row["id"] != nil {
				valid = true
			}
		}
		if !valid {
			return "", nil, errors.New("无法识别模型列表协议")
		}
	}
	models, err := ParseOpenAIModels(raw)
	return "openai", models, err
}

// LooksLikeOpenAI reports whether raw is an OpenAI-compatible model catalog.
func LooksLikeOpenAI(raw []byte) bool {
	return looksLikeOpenAI(raw, true)
}

func hasOpenAIMarker(raw []byte) bool {
	return looksLikeOpenAI(raw, false)
}

func looksLikeOpenAI(raw []byte, allowBareID bool) bool {
	obj, err := parseObject(raw)
	if err != nil {
		return false
	}
	var rows []json.RawMessage
	if json.Unmarshal(obj["data"], &rows) != nil || rows == nil {
		return false
	}
	if string(obj["object"]) == `"list"` {
		return true
	}
	_, anthropic := obj["has_more"]
	hasID := false
	for _, item := range rows {
		var row map[string]json.RawMessage
		if json.Unmarshal(item, &row) != nil {
			continue
		}
		if string(row["object"]) == `"model"` {
			return true
		}
		anthropic = anthropic || string(row["type"]) == `"model"`
		var id string
		if json.Unmarshal(row["id"], &id) == nil && strings.TrimSpace(id) != "" {
			hasID = true
		}
	}
	return allowBareID && hasID && !anthropic
}

// LooksLikeAnthropic reports whether raw uses the Anthropic models shape.
func LooksLikeAnthropic(raw []byte) bool {
	obj, err := parseObject(raw)
	if err != nil {
		return false
	}
	var rows []map[string]json.RawMessage
	if json.Unmarshal(obj["data"], &rows) != nil || string(obj["data"]) == "null" || obj["data"] == nil {
		return false
	}
	if _, ok := obj["has_more"]; ok {
		return true
	}
	for _, row := range rows {
		if string(row["type"]) == `"model"` || row["display_name"] != nil {
			return true
		}
	}
	return false
}

// LooksLikeGemini reports whether raw uses the Gemini models list shape.
func LooksLikeGemini(raw []byte) bool {
	obj, err := parseObject(raw)
	if err != nil {
		return false
	}
	var rows []struct{ Name string }
	if json.Unmarshal(obj["models"], &rows) != nil || string(obj["models"]) == "null" || obj["models"] == nil {
		return false
	}
	if len(rows) == 0 {
		return true
	}
	for _, row := range rows {
		if strings.HasPrefix(row.Name, "models/") {
			return true
		}
	}
	return false
}

// OpenAIEndpointHint reads supported_endpoint_types from an OpenAI-shaped catalog.
// It only overrides auto-detection when every declared type excludes openai
// and a single known alternative (anthropic or gemini) is present.
func OpenAIEndpointHint(raw []byte) string {
	obj, err := parseObject(raw)
	if err != nil {
		return ""
	}
	var rows []struct {
		Types []string `json:"supported_endpoint_types"`
	}
	if json.Unmarshal(obj["data"], &rows) != nil {
		return ""
	}
	declared := false
	seen := map[string]bool{}
	for _, row := range rows {
		if len(row.Types) == 0 {
			continue
		}
		declared = true
		for _, item := range row.Types {
			seen[strings.ToLower(item)] = true
		}
	}
	if !declared || seen["openai"] {
		return ""
	}
	if seen["anthropic"] && !seen["gemini"] {
		return "anthropic"
	}
	if seen["gemini"] && !seen["anthropic"] {
		return "gemini"
	}
	return ""
}

var protocolPreference = []string{"openai", "anthropic", "gemini"}

// SelectAutoProtocol prefers a valid OpenAI-compatible catalog, then Anthropic, then Gemini.
// hint comes from OpenAIEndpointHint on the OpenAI probe body.
func SelectAutoProtocol(successful map[string][]Model, openAIRaw []byte) (string, []string, []Model) {
	if successful == nil {
		successful = map[string][]Model{}
	}
	hint := OpenAIEndpointHint(openAIRaw)
	pick := ""
	_, hinted := successful[hint]
	_, openaiOK := successful["openai"]
	if hint != "" && (hinted || openaiOK) {
		pick = hint
	} else if _, ok := successful["anthropic"]; ok && openaiOK && LooksLikeAnthropic(openAIRaw) && !hasOpenAIMarker(openAIRaw) {
		pick = "anthropic"
	} else {
		for _, protocol := range protocolPreference {
			if _, ok := successful[protocol]; ok {
				pick = protocol
				break
			}
		}
	}
	if pick == "" {
		return "", nil, nil
	}
	models := successful[pick]
	if models == nil {
		models = successful["openai"]
	}
	var alternatives []string
	for _, protocol := range protocolPreference {
		if protocol != pick {
			if _, ok := successful[protocol]; ok {
				alternatives = append(alternatives, protocol)
			}
		}
	}
	return pick, alternatives, models
}
