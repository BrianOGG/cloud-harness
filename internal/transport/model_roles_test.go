package transport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/config"
)

func TestModelRolesAPIRoundTripAndRouting(t *testing.T) {
	t.Setenv("CLOUD_HARNESS_CONFIG", filepath.Join(t.TempDir(), "harness.json"))
	m, _ := newServer(t)
	h := (&Server{
		Manager: m,
		Token:   approvalTestToken,
		Models: []ModelOption{
			{ID: "default", Name: "Default", Model: "main", FallbackModel: "main-backup", Provider: "openai"},
			{ID: "profile:brief", Name: "Brief", Model: "brief", Provider: "openai"},
			{ID: "custom:p/fast", Name: "Fast", Model: "fast", ProviderID: "p", Provider: "openai"},
			{ID: "custom:p/backup", Name: "Backup", Model: "backup", ProviderID: "p", Provider: "openai"},
		},
	}).Handler()
	request := func(method string, value any, want int) *httptest.ResponseRecorder {
		t.Helper()
		var body strings.Reader
		if value != nil {
			raw, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			body = *strings.NewReader(string(raw))
		}
		req := httptest.NewRequest(method, "/v1/settings/model-roles", &body)
		req.Header.Set("Authorization", "Bearer "+approvalTestToken)
		if value != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s status=%d want=%d body=%s", method, rec.Code, want, rec.Body.String())
		}
		return rec
	}
	rec := request(http.MethodGet, nil, http.StatusOK)
	var initial config.ModelRoleSettings
	if err := json.Unmarshal(rec.Body.Bytes(), &initial); err != nil || initial.Version != 0 {
		t.Fatalf("initial = %+v, %v", initial, err)
	}
	input := config.ModelRoleSettings{
		Planner:  config.ModelRoleBinding{ModelID: "profile:brief"},
		Executor: config.ModelRoleBinding{ModelID: "default"},
		Fast:     config.ModelRoleBinding{ModelID: "custom:p/fast", FallbackModelID: "custom:p/backup"},
	}
	rec = request(http.MethodPut, input, http.StatusOK)
	var saved config.ModelRoleSettings
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil || saved.Version != 1 || saved.Fast.Model != "fast" {
		t.Fatalf("saved = %+v, %v", saved, err)
	}
	if m.ModelRouting == nil {
		t.Fatal("manager routing was not updated")
	}
	if _, profile, ok := m.ModelRouting.Profile(config.RoleFast); !ok || profile.Model != "fast" || profile.ProviderID != "p" || profile.FallbackModel != "backup" {
		t.Fatalf("fast profile = %+v, %t", profile, ok)
	}
	request(http.MethodPut, input, http.StatusConflict)
	bad := input
	bad.Version = saved.Version
	bad.Fast = config.ModelRoleBinding{ModelID: "missing"}
	request(http.MethodPut, bad, http.StatusBadRequest)
}

func TestModelRolesEndpointRemainsGuarded(t *testing.T) {
	h := (&Server{Token: approvalTestToken}).Handler()
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		req := httptest.NewRequest(method, "/v1/settings/model-roles", nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s escaped token check: %d", method, rec.Code)
		}
	}
}
