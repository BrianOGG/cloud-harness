package transport

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/agent"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	"github.com/BrianOGG/cloud-harness/internal/storage/sqlite"
)

func toolImageFixture(t *testing.T) (*httptest.Server, *sqlite.DB, storage.Run, storage.ToolImageArtifact, []byte) {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "h.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetToolImageRoot(t.TempDir())
	now := time.Now().UTC()
	if err := db.CreateSession(ctx, storage.Session{ID: "ses_img", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	run := storage.Run{ID: "run_img", SessionID: "ses_img", Status: domain.RunCompleted, Budget: domain.DefaultBudget(), Version: 1, CreatedAt: now, UpdatedAt: now}
	if err := db.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	inv := domain.Invocation{ID: "inv_img", Ordinal: 0, ProviderCallID: "call_img", Name: "browser_screenshot", Arguments: json.RawMessage(`{}`), Class: domain.ActionExecute, Status: domain.InvPending}
	if err := db.SaveBatch(ctx, storage.StoredBatch{ID: "bat_img", RunID: run.ID, Status: domain.BatchOpen, Action: domain.ActionExecute, Invocations: []domain.Invocation{inv}}); err != nil {
		t.Fatal(err)
	}
	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGP4z8AAAAMBAQDJ/pLvAAAAAElFTkSuQmCC")
	if err != nil {
		t.Fatal(err)
	}
	artifact, err := db.StageToolImage(ctx, run.ID, inv.ID, storage.ToolImageInput{MediaType: "image/png", Data: png, Width: 1, Height: 1})
	if err != nil {
		t.Fatal(err)
	}
	inv.Status, inv.Dispatched = domain.InvSucceeded, true
	inv.Result = &domain.CallResult{OK: true, Data: json.RawMessage(`{"ok":true,"image_persisted":true}`)}
	if err := db.CommitInvocation(ctx, run.ID, inv, 1, storage.Event{Type: "invocation.SUCCEEDED", Payload: json.RawMessage(`{}`), Persistent: true, CreatedAt: now}, artifact); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer((&Server{Manager: &agent.Manager{Store: db}, Token: "tool-image-test-token"}).Handler())
	t.Cleanup(server.Close)
	return server, db, run, artifact, png
}

func TestToolImageEndpointAuthScopeAndBytes(t *testing.T) {
	server, _, run, artifact, png := toolImageFixture(t)
	url := server.URL + "/v1/runs/" + run.ID + "/tool-images/" + artifact.ID
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status=%d", res.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	req.Header.Set("Authorization", "Bearer wrong")
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong token status=%d", res.StatusCode)
	}
	for _, ref := range []string{artifact.ID, artifact.SHA256} {
		req, _ = http.NewRequest(http.MethodGet, server.URL+"/v1/runs/"+run.ID+"/tool-images/"+ref, nil)
		req.Header.Set("Authorization", "Bearer tool-image-test-token")
		res, err = http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, readErr := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if readErr != nil || res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "image/png" || string(body) != string(png) {
			t.Fatalf("authorized ref=%s status=%d type=%s bytes=%d err=%v", ref, res.StatusCode, res.Header.Get("Content-Type"), len(body), readErr)
		}
	}
	req, _ = http.NewRequest(http.MethodGet, server.URL+"/v1/runs/run_other/tool-images/"+artifact.ID, nil)
	req.Header.Set("Authorization", "Bearer tool-image-test-token")
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("cross-run status=%d", res.StatusCode)
	}
}
