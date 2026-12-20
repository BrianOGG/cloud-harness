package transport

import (
	"errors"
	"net/http"
	"strings"

	"github.com/BrianOGG/cloud-harness/internal/config"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/modelconfig"
	"github.com/BrianOGG/cloud-harness/internal/provider"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

type ModelOption struct {
	SupportsImages  bool     `json:"supports_images"`
	ProviderName    string   `json:"provider_name,omitempty"`
	LegacyID        string   `json:"legacy_id,omitempty"`
	Thinking        string   `json:"thinking,omitempty"`
	ReasoningType   string   `json:"reasoning_type,omitempty"`
	ReasoningValues []string `json:"reasoning_values,omitempty"`
	Category        string   `json:"category,omitempty"`
	DisplayName     string   `json:"display_name,omitempty"`
	ContextWindow   int      `json:"context_window,omitempty"`
	MaxOutputTokens int      `json:"max_output_tokens,omitempty"`
	InputModalities []string `json:"input_modalities,omitempty"`
	SpecSource      string   `json:"spec_source,omitempty"`
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Model           string   `json:"model"`
	FallbackModel   string   `json:"fallback_model,omitempty"`
	Provider        string   `json:"provider"`
	ProviderID      string   `json:"provider_id,omitempty"`
}

func (s *Server) sessionSettings(w http.ResponseWriter, r *http.Request) {
	store := s.Manager.Store
	id := r.PathValue("id")
	if _, err := store.GetSession(r.Context(), id); err != nil {
		writeErr(w, err)
		return
	}
	if r.Method == http.MethodGet {
		p, err := store.GetSessionPreferences(r.Context(), id)
		if err != nil {
			writeErr(w, err)
			return
		}
		p.ModelID = s.resolveModelID(p.ModelID)
		writeJSON(w, http.StatusOK, map[string]string{"approval_mode": p.ApprovalMode, "model_id": p.ModelID, "reasoning_effort": p.ReasoningEffort, "work_mode": p.WorkMode})
		return
	}
	var body struct {
		ApprovalMode    string  `json:"approval_mode"`
		ModelID         string  `json:"model_id"`
		ReasoningEffort string  `json:"reasoning_effort"`
		WorkMode        *string `json:"work_mode"`
	}
	if err := decode(r, &body); err != nil {
		writeErr(w, err)
		return
	}
	if body.ApprovalMode != "ask" && body.ApprovalMode != "safe" && body.ApprovalMode != "workspace-write" && body.ApprovalMode != "full-auto" {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "invalid approval mode"))
		return
	}
	if !provider.ValidReasoningEffort(body.ReasoningEffort) {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "无效的思考强度"))
		return
	}
	if body.ReasoningEffort == "" {
		body.ReasoningEffort = "default"
	}
	body.ModelID = s.resolveModelID(body.ModelID)
	if body.ModelID == "" {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "selected model is not configured"))
		return
	}
	if _, ok := s.modelOption(body.ModelID); !ok {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "selected model is not configured"))
		return
	}
	p, err := store.GetSessionPreferences(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	workMode := p.WorkMode
	if body.WorkMode != nil {
		workMode = *body.WorkMode
	}
	if workMode == "" {
		workMode = "normal"
	}
	if workMode != "normal" && workMode != "plan" {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "invalid work mode"))
		return
	}
	p = storage.SessionPreferences{SessionID: id, ApprovalMode: body.ApprovalMode, ModelID: body.ModelID, ReasoningEffort: body.ReasoningEffort, WorkMode: workMode}
	if err := store.SaveSessionPreferences(r.Context(), p); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"approval_mode": p.ApprovalMode, "model_id": p.ModelID, "reasoning_effort": p.ReasoningEffort, "work_mode": p.WorkMode})
}

func (s *Server) configuredModels() []ModelOption {
	if s.Models != nil {
		items := make([]ModelOption, len(s.Models))
		copy(items, s.Models)
		for i := range items {
			if items[i].Thinking == "" {
				items[i].Thinking = modelconfig.ThinkingSupport(items[i].Provider, items[i].Model)
				if s.Manager != nil {
					m := provider.ModelMetadata(s.Manager.Provider, items[i].Model)
					items[i].Thinking = m.Thinking
					items[i].ReasoningType, items[i].ReasoningValues, items[i].Category, items[i].DisplayName = m.ReasoningType, m.ReasoningValues, m.Category, m.DisplayName
					items[i].ContextWindow, items[i].MaxOutputTokens, items[i].InputModalities, items[i].SpecSource = m.ContextWindow, m.MaxOutputTokens, m.InputModalities, m.SpecSource
					if m.DisplayName != "" {
						items[i].Name = strings.TrimSuffix(items[i].Name, items[i].Model) + m.DisplayName
					}
				}
			}
		}
		return filterChatModelOptions(items)
	}
	return []ModelOption{{ID: "default", Name: "默认模型"}}
}

func filterChatModelOptions(items []ModelOption) []ModelOption {
	out := make([]ModelOption, 0, len(items))
	for _, item := range items {
		if modelconfig.ChatModel(modelconfig.Model{ID: item.Model, DisplayName: item.DisplayName, Category: item.Category, InputModalities: item.InputModalities}) {
			out = append(out, item)
		}
	}
	return out
}

func (s *Server) defaultModelID() string {
	if items := s.configuredModels(); len(items) > 0 {
		return items[0].ID
	}
	if s.ProviderSettings.Directory != "" {
		if providers, err := s.ProviderSettings.List(); err == nil {
			for _, p := range providers {
				for _, model := range p.Models {
					if !modelconfig.LikelyNonChatModelID(model) {
						return "custom:" + p.ID + "/" + model
					}
				}
				if p.Model != "" && !modelconfig.LikelyNonChatModelID(p.Model) {
					return "custom:" + p.ID + "/" + p.Model
				}
			}
		}
	}
	return ""
}

func (s *Server) resolveModelID(id string) string {
	if id == "" {
		return s.defaultModelID()
	}
	if id == "default" {
		if _, ok := s.modelOption("default"); !ok {
			return s.defaultModelID()
		}
	}
	return id
}

func (s *Server) models(w http.ResponseWriter, r *http.Request) {
	s.ModelsDev.Refresh(r.Context())
	items := s.configuredModels()
	if s.ProviderSettings.Directory != "" {
		providers, err := s.ProviderSettings.List()
		if err != nil {
			writeErr(w, domain.E("internal", "provider settings could not be read"))
			return
		}
		for _, p := range providers {
			p = s.enrichProvider(p)
			for _, model := range p.Models {
				if !modelconfig.ChatModel(customModelEntry(p, model)) {
					continue
				}
				items = append(items, customModelOption(p, model))
			}
		}
	}
	if s.Manager == nil {
		writeJSON(w, http.StatusOK, items)
		return
	}
	resolved := map[string]provider.Provider{"": s.Manager.Provider}
	for i, item := range items {
		p, ok := resolved[item.ProviderID]
		if !ok && s.Manager.ProviderResolver != nil {
			p, _ = s.Manager.ProviderResolver(item.ProviderID)
			resolved[item.ProviderID] = p
		}
		items[i].SupportsImages = provider.SupportsModelImages(p, item.Model)
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) modelOption(id string) (ModelOption, bool) {
	for _, item := range s.configuredModels() {
		if item.ID == id {
			return item, true
		}
	}
	if strings.HasPrefix(id, "custom:") && s.ProviderSettings.Directory != "" {
		custom, model, err := s.ProviderSettings.ResolveModelID(id)
		if err == nil {
			option := customModelOption(s.enrichProvider(customProviderInfo(custom)), model)
			option.ID = id
			return option, true
		}
	}
	return ModelOption{}, false
}

func (s *Server) customProviders(w http.ResponseWriter, r *http.Request) {
	if s.ProviderSettings.Directory == "" {
		writeErr(w, domain.E("internal", "custom provider settings are unavailable"))
		return
	}
	if r.Method == http.MethodGet {
		rows, err := s.ProviderSettings.List()
		if err != nil {
			writeErr(w, domain.E("internal", "provider settings could not be read"))
			return
		}
		s.ModelsDev.Refresh(r.Context())
		for i := range rows {
			rows[i] = s.enrichProvider(rows[i])
		}
		writeJSON(w, http.StatusOK, rows)
		return
	}
	var input config.CustomProvider
	if err := decode(r, &input); err != nil {
		writeErr(w, err)
		return
	}
	s.ModelsDev.Refresh(r.Context())
	input.Catalog = s.ModelsDev.Enrich(input.BaseURL, input.Protocol, input.Catalog)
	result, err := s.ProviderSettings.Save(input)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.enrichProvider(result))
}

func (s *Server) moveProviderKeyToKeychain(w http.ResponseWriter, r *http.Request) {
	if s.ProviderSettings.Directory == "" {
		writeErr(w, domain.E("internal", "custom provider settings are unavailable"))
		return
	}
	result, err := s.ProviderSettings.MoveKeyToKeychain(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.enrichProvider(result))
}

func (s *Server) deleteCustomProvider(w http.ResponseWriter, r *http.Request) {
	if s.ProviderSettings.Directory == "" {
		writeErr(w, domain.E("internal", "custom provider settings are unavailable"))
		return
	}
	if err := s.ProviderSettings.Delete(r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func customProviderInfo(p config.CustomProvider) config.CustomProviderInfo {
	return config.CustomProviderInfo{ID: p.ID, Name: p.Name, Model: p.Model, Protocol: p.Protocol, Models: p.Models, Catalog: p.Catalog, BaseURL: p.BaseURL}
}
func customModelEntry(p config.CustomProviderInfo, model string) modelconfig.Model {
	entry := modelconfig.Model{ID: model, Thinking: "unknown"}
	for _, candidate := range p.Catalog {
		if candidate.ID == model {
			entry = candidate
			break
		}
	}
	return entry
}

func customModelOption(p config.CustomProviderInfo, model string) ModelOption {
	entry := customModelEntry(p, model)
	option := ModelOption{
		ID:              "custom:" + p.ID + "/" + model,
		Name:            p.Name + " · " + displayModel(entry),
		DisplayName:     entry.DisplayName,
		ReasoningType:   entry.ReasoningType,
		ReasoningValues: entry.ReasoningValues,
		Category:        entry.Category,
		ContextWindow:   entry.ContextWindow,
		MaxOutputTokens: entry.MaxOutputTokens,
		InputModalities: entry.InputModalities,
		SpecSource:      entry.SpecSource,
		Model:           model,
		Provider:        p.Protocol,
		ProviderID:      p.ID,
		ProviderName:    p.Name,
		Thinking:        provider.ReasoningSupport(p.Protocol, "custom:"+p.ID, model, entry.Thinking),
	}
	if model == p.Model {
		option.LegacyID = "custom:" + p.ID
	}
	return option
}

// detectCustomProvider never writes settings or sends an inference request.
func (s *Server) detectCustomProvider(w http.ResponseWriter, r *http.Request) {
	var input struct {
		BaseURL    string `json:"base_url"`
		APIKey     string `json:"api_key"`
		ProviderID string `json:"provider_id"`
		Protocol   string `json:"protocol"`
	}
	if err := decode(r, &input); err != nil {
		writeErr(w, err)
		return
	}
	base, err := modelconfig.NormalizeBaseURL(input.BaseURL)
	if err != nil {
		writeErr(w, domain.E(domain.CodeInvalidArgument, err.Error()))
		return
	}
	if input.Protocol != "" && !modelconfig.ValidProtocol(input.Protocol) {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "无效的模型服务协议"))
		return
	}
	if input.APIKey == "" && input.ProviderID != "" {
		if s.ProviderSettings.Directory == "" {
			writeErr(w, domain.E("internal", "custom provider settings are unavailable"))
			return
		}
		p, err := s.ProviderSettings.Get(input.ProviderID)
		if err != nil {
			writeErr(w, err)
			return
		}
		input.APIKey, err = p.SavedKeyForBase(base)
		if err != nil {
			writeErr(w, err)
			return
		}
	}
	result, err := provider.FetchModelCatalog(r.Context(), base, input.APIKey, input.Protocol)
	if err != nil {
		writeCatalogError(w, err)
		return
	}
	s.ModelsDev.Refresh(r.Context())
	result.Models = modelconfig.FilterChatModels(s.ModelsDev.Enrich(base, result.Protocol, result.Models))
	writeJSON(w, http.StatusOK, result)
}

// enrichCustomModels resolves public models.dev fallback specs for manually
// entered model IDs without making any upstream provider request or saving state.
func (s *Server) enrichCustomModels(w http.ResponseWriter, r *http.Request) {
	var input struct {
		BaseURL  string              `json:"base_url"`
		Protocol string              `json:"protocol"`
		Models   []modelconfig.Model `json:"models"`
	}
	if err := decode(r, &input); err != nil {
		writeErr(w, err)
		return
	}
	if input.Protocol != "" && !modelconfig.ValidProtocol(input.Protocol) {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "无效的模型服务协议"))
		return
	}
	if len(input.Models) > modelconfig.MaxCatalogModels {
		writeErr(w, domain.E(domain.CodeInvalidArgument, "模型列表最多 1000 项"))
		return
	}
	base := ""
	if strings.TrimSpace(input.BaseURL) != "" {
		if normalized, err := modelconfig.NormalizeBaseURL(input.BaseURL); err == nil {
			base = normalized
		}
	}
	protocol := input.Protocol
	if protocol == "" {
		protocol = "openai"
	}
	s.ModelsDev.Refresh(r.Context())
	enriched := s.ModelsDev.Enrich(base, protocol, input.Models)
	writeJSON(w, http.StatusOK, map[string]any{"models": enriched})
}
func writeCatalogError(w http.ResponseWriter, err error) {
	status := 0
	var catalogError *modelconfig.CatalogError
	if errors.As(err, &catalogError) {
		status = catalogError.UpstreamStatus
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": catalogError.Message, "upstream_status": status})
		return
	}
	writeJSON(w, http.StatusBadGateway, map[string]any{"error": "模型列表获取失败，请检查地址、凭据和协议", "upstream_status": status})
}
func (s *Server) refreshCustomProviderModels(w http.ResponseWriter, r *http.Request) {
	if s.ProviderSettings.Directory == "" {
		writeErr(w, domain.E("internal", "custom provider settings are unavailable"))
		return
	}
	p, err := s.ProviderSettings.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	result, err := provider.FetchModelCatalog(r.Context(), p.BaseURL, p.APIKey, p.Protocol)
	if err != nil {
		writeCatalogError(w, err)
		return
	}
	s.ModelsDev.Refresh(r.Context())
	manual := map[string]modelconfig.Model{}
	for _, existing := range p.Catalog {
		if existing.SpecSource == "manual" {
			manual[existing.ID] = existing
		}
	}
	for i := range result.Models {
		if saved, ok := manual[result.Models[i].ID]; ok {
			result.Models[i] = saved
		}
	}
	result.Models = modelconfig.FilterChatModels(s.ModelsDev.Enrich(p.BaseURL, p.Protocol, result.Models))
	info, err := s.ProviderSettings.UpdateCatalog(p, result)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

// Retain the existing read-only connection check for older clients.
func (s *Server) testCustomProvider(w http.ResponseWriter, r *http.Request) {
	if s.ProviderSettings.Directory == "" {
		writeErr(w, domain.E("internal", "custom provider settings are unavailable"))
		return
	}
	p, err := s.ProviderSettings.Get(r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	result, err := provider.FetchModelCatalog(r.Context(), p.BaseURL, p.APIKey, p.Protocol)
	if err != nil {
		writeCatalogError(w, err)
		return
	}
	found := false
	for _, model := range result.Models {
		if model.ID == p.Model {
			found = true
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "model_available": found})
}

func displayModel(m modelconfig.Model) string {
	if m.DisplayName != "" {
		return m.DisplayName
	}
	return m.ID
}
func (s *Server) enrichCatalog(base, protocol string, catalog []modelconfig.Model, enabled []string) []modelconfig.Model {
	rows := append([]modelconfig.Model{}, catalog...)
	seen := map[string]bool{}
	for _, m := range rows {
		seen[m.ID] = true
	}
	for _, id := range enabled {
		if id != "" && !seen[id] {
			rows = append(rows, modelconfig.Model{ID: id})
			seen[id] = true
		}
	}
	return s.ModelsDev.Enrich(base, protocol, rows)
}
func (s *Server) enrichProvider(p config.CustomProviderInfo) config.CustomProviderInfo {
	p.Catalog = s.enrichCatalog(p.BaseURL, p.Protocol, p.Catalog, append([]string{p.Model}, p.Models...))
	return p
}
