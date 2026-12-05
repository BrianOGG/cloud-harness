package provider

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestCatalogModelPriceDoesNotInventZeroCost(t *testing.T) {
	catalog := NewModelsDev("")
	p := &OpenAICompatible{BaseURL: "https://api.stepfun.com/v1"}
	SetModelCatalog(p, catalog)
	if _, _, _, ok := CatalogModelPrice(p, "step-5"); ok {
		t.Fatal("missing price metadata was reported as a known zero cost")
	}
}

func TestCatalogModelPriceUsesCachedCost(t *testing.T) {
	dir := t.TempDir()
	cache := `{
  "schema_version": 2,
  "fetched_at": "2026-12-06T00:00:00Z",
  "providers": {
    "stepfun": {
      "api": "https://api.stepfun.com/v1",
      "models": {
        "step-5": {"id": "step-5", "cost": {"input": 2, "output": 4, "cache_read": 0.5}}
      }
    }
  }
}`
	if err := os.WriteFile(filepath.Join(dir, "models-dev-cache.json"), []byte(cache), 0600); err != nil {
		t.Fatal(err)
	}
	var fixtureCache modelsDevCache
	if err := json.Unmarshal([]byte(cache), &fixtureCache); err != nil || !validModelsDevDocument(fixtureCache.Providers) {
		t.Fatalf("fixture decode err=%v cached=%#v", err, fixtureCache)
	}
	catalog := NewModelsDev(dir)
	p := &OpenAICompatible{BaseURL: "https://api.stepfun.com/v1"}
	SetModelCatalog(p, catalog)
	input, output, cached, ok := CatalogModelPrice(p, "step-5")
	if !ok || input != 2 || output != 4 || cached != 0.5 {
		t.Fatalf("price=%v %v %v ok=%v index=%#v", input, output, cached, ok, catalog.index)
	}
}
