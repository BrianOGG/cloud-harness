package transport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func TestFollowUpHTTPPinAndDecisionBoundary(t *testing.T) {
	m, _ := newServer(t)
	h := (&Server{Manager: m, Token: approvalTestToken}).Handler()
	ctx := t.Context()
	session, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	run := storage.Run{ID: "root", SessionID: session.ID, Version: 1, Status: domain.RunWaiting, WaitReason: domain.WaitApproval}
	if err := m.Store.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	child := run
	child.ID = "child"
	child.ParentRunID = run.ID
	child.Status = domain.RunRunning
	if err := m.Store.CreateRun(ctx, child); err != nil {
		t.Fatal(err)
	}
	prefix := "/v1/sessions/" + session.ID
	endpoint := prefix + "/runs/root/follow-ups"
	body := map[string]string{"id": "retry", "mode": "next", "content": "continue"}
	modelConfigRequest(t, h, "POST", prefix+"/runs/child/follow-ups", body, 404, "")
	modelConfigRequest(t, h, "POST", "/v1/sessions/other/runs/root/follow-ups", body, 404, "")
	body["mode"] = "steer"
	modelConfigRequest(t, h, "POST", endpoint, body, 409, "")
	body["mode"] = "next"
	body["decision"] = "approve"
	modelConfigRequest(t, h, "POST", endpoint, body, 400, "")
	delete(body, "decision")
	modelConfigRequest(t, h, "POST", endpoint, body, 200, "")
	modelConfigRequest(t, h, "POST", endpoint, body, 200, "")
	modelConfigRequest(t, h, "PUT", endpoint+"/retry", map[string]any{"revision": 1, "content": "updated"}, 200, "")
	modelConfigRequest(t, h, "DELETE", endpoint+"/retry", map[string]int{"revision": 1}, 409, "")
	modelConfigRequest(t, h, "DELETE", endpoint+"/retry", map[string]int{"revision": 2}, 200, "")
	got, _ := m.Store.GetRun(ctx, run.ID)
	if got.Status != domain.RunWaiting || got.WaitReason != domain.WaitApproval || got.Version != 1 {
		t.Fatalf("follow-up resolved decision: %+v", got)
	}
	rec := modelConfigRequest(t, h, "GET", prefix+"/follow-ups", nil, 200, "")
	var list []storage.FollowUp
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list) != 1 || list[0].Status != "cancelled" {
		t.Fatalf("listing: %s", rec.Body)
	}
	unauth := httptest.NewRecorder()
	h.ServeHTTP(unauth, httptest.NewRequest(http.MethodGet, prefix+"/follow-ups", nil))
	if unauth.Code != 401 {
		t.Fatalf("unauthenticated read %d", unauth.Code)
	}
}
