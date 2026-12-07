package provider

// CatalogModelPrice reads public models.dev pricing for the provider's base URL.
// Explicit process configuration still wins in the agent budget layer.
func CatalogModelPrice(p Provider, model string) (input, output, cached float64, ok bool) {
	if p == nil {
		return 0, 0, 0, false
	}
	if profiled, ok := p.(*ProfileProvider); ok && profiled != nil {
		return CatalogModelPrice(profiled.Provider, model)
	}
	if cached, ok := p.(*PrefixCache); ok && cached != nil {
		return CatalogModelPrice(cached.Inner, model)
	}
	base := ""
	switch value := p.(type) {
	case *OpenAICompatible:
		base = value.BaseURL
	case *OpenAIResponses:
		base = value.BaseURL
	case *Anthropic:
		base = value.BaseURL
	default:
		return 0, 0, 0, false
	}
	return ModelCatalog(p).Price(base, model)
}
