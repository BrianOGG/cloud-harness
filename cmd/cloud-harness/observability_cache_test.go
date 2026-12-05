package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/config"
)

func TestDoctorCacheServesFreshSnapshot(t *testing.T) {
	diag := serveDiagnostics{
		cfg:       config.Config{DBPath: filepath.Join(t.TempDir(), "missing.db")},
		workspace: t.TempDir(),
		doctorCache: &doctorCache{
			updated: time.Now(),
			items:   []doctorItem{{Name: "cached", Status: "ok", Detail: "cache hit"}},
		},
	}
	recorder := httptest.NewRecorder()
	diag.doctor(recorder, httptest.NewRequest(http.MethodGet, "/v1/doctor", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d", recorder.Code)
	}
	var items []doctorItem
	if err := json.Unmarshal(recorder.Body.Bytes(), &items); err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Name != "cached" || items[0].Detail != "cache hit" {
		t.Fatalf("cache response = %+v", items)
	}
}
