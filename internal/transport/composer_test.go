package transport

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/provider"
	"github.com/BrianOGG/cloud-harness/internal/tools"
)

const composerPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGP4z8AAAAMBAQDJ/pLvAAAAAElFTkSuQmCC"

func readComposerResponse[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(rec.Body.Bytes(), &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func TestComposerContextAndApprovedPlan(t *testing.T) {
	ctx := t.Context()
	m, h := newServer(t)
	m.Workspace = t.TempDir()
	m.SkipPlanner, m.DisableSnapshots = true, true
	m.Broker = tools.NewBroker(m.Store, m.Store)
	if err := tools.RegisterLocal(m.Broker, m.Workspace); err != nil {
		t.Fatal(err)
	}
	configDir := t.TempDir()
	t.Setenv("CLOUD_HARNESS_CONFIG", filepath.Join(configDir, "config.json"))
	if err := os.WriteFile(filepath.Join(configDir, "policy.json"), []byte(`{"rules":[{"tool":"read_file","path_glob":"private.txt","effect":"deny"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	installSkill(t, m.Workspace, "review", "fixture", "review skill body")
	for name, data := range map[string]string{"note file.txt": strings.Repeat("x", (8<<10)-1) + "世界TAIL", ".env": "secret", "private.txt": "denied"} {
		if err := os.WriteFile(filepath.Join(m.Workspace, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(m.Workspace, ".env"), filepath.Join(m.Workspace, "alias.txt")); err != nil {
		t.Fatal(err)
	}
	files := readComposerResponse[tools.ProjectFiles](t, modelConfigRequest(t, h, "GET", "/v1/project-files?q=.txt", nil, 200, ""))
	if !slices.Equal(files.Files, []string{"note file.txt"}) {
		t.Fatal(files)
	}
	session, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	other, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	base := "/v1/sessions/" + session.ID
	otherBase := "/v1/sessions/" + other.ID
	post := func(path string, body any, status int) *httptest.ResponseRecorder {
		t.Helper()
		return modelConfigRequest(t, h, "POST", path, body, status, "")
	}
	for _, path := range []string{".env", "private.txt", "../parent", "alias.txt", ".cloud-harness/config.json"} {
		post(base+"/runs", map[string]any{"files": []string{path}}, 403)
	}
	data, err := base64.StdEncoding.DecodeString(composerPNG)
	if err != nil {
		t.Fatal(err)
	}
	id := readComposerResponse[map[string]string](t, post(base+"/images", imageChunk{Size: len(data), Data: data[:16]}, 200))["id"]
	use := map[string]any{"image_ids": []string{id}}
	post(base+"/runs", use, 400)
	rest := imageChunk{ID: id, Size: len(data), Offset: 16, Data: data[16:]}
	post(otherBase+"/images", rest, 404)
	duplicate := rest
	duplicate.Offset = 0
	post(base+"/images", duplicate, 409)
	post(base+"/images", rest, 200)
	post(otherBase+"/runs", use, 400)
	mock := m.Provider.(*mockprovider.Mock)
	mock.Responses = []domain.ModelResponse{{Complete: true, Items: []domain.ResponseItem{{Kind: domain.ItemText, Text: "已核对，先补测试"}}}}
	plan := readComposerResponse[view](t, post(base+"/runs?wait=1", map[string]any{"plan": true, "files": []string{"note file.txt"}, "image_ids": []string{id}, "skill": "review", "message": "检查"}, 201))
	if !plan.PlanMode || plan.Status != domain.RunCompleted || plan.Budget.UsedToolCalls != 1 {
		t.Fatalf("plan=%+v", plan)
	}
	post(base+"/runs", use, 400)
	req := mock.Requests[0]
	for _, tool := range req.Tools {
		if slices.Contains([]string{"write_file", "run_command", "delegate_task", "execute_program"}, tool.Name) {
			t.Fatal(tool.Name)
		}
	}
	var combined string
	var image provider.Image
	for _, msg := range req.Messages {
		combined += msg.Content + "\n"
		if len(msg.Images) > 0 {
			image = msg.Images[0]
		}
	}
	if !strings.Contains(combined, "review skill body") || !strings.Contains(combined, strings.Repeat("x", (8<<10)-1)) || strings.Contains(combined, "世界TAIL") || !strings.Contains(combined, "[truncated at 8KiB]") || !image.Uploaded || image.Width != 1 || image.SizeBytes != len(data) {
		t.Fatal("missing or unbounded context")
	}
	stored, err := m.Store.RunImage(ctx, plan.ID, image.SHA256)
	if err != nil || !bytes.Equal(data, stored) {
		t.Fatal("run image persistence", err)
	}
	cp, err := m.Store.LatestCheckpoint(ctx, plan.ID)
	if err != nil || bytes.Contains(cp, []byte(composerPNG)) {
		t.Fatal("checkpoint", err)
	}
	post(otherBase+"/runs", map[string]string{"plan_run_id": plan.ID}, 400)
	post(base+"/runs", map[string]any{"plan": true, "plan_run_id": plan.ID}, 400)
	impl := readComposerResponse[view](t, post(base+"/runs?wait=1", map[string]any{"plan_run_id": plan.ID, "approval_mode": "ask"}, 201))
	if impl.PlanMode || impl.PlanSourceRunID != plan.ID || impl.Status != domain.RunCompleted || impl.ApprovalMode != "ask" {
		t.Fatalf("implementation=%+v", impl)
	}
	last := mock.Requests[len(mock.Requests)-1].Messages
	if !strings.Contains(last[len(last)-1].Content, plan.FinalAnswer) {
		t.Fatal("approved plan missing from current message")
	}
	post(base+"/runs", map[string]string{"plan_run_id": impl.ID}, 400)
	for _, run := range []view{plan, impl} {
		rec := modelConfigRequest(t, h, "GET", "/v1/runs/"+run.ID+"/trace", nil, 200, "")
		var trace struct{ Run view }
		if err := json.Unmarshal(rec.Body.Bytes(), &trace); err != nil || trace.Run.PlanMode != run.PlanMode || trace.Run.PlanSourceRunID != run.PlanSourceRunID {
			t.Fatalf("trace=%s", rec.Body)
		}
	}
}

func TestUploadedImageSelectedModelAndVisionWire(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model    string
			Messages []struct {
				Role    string
				Content json.RawMessage
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		var blocks []struct {
			Type  string
			Image struct{ URL string } `json:"image_url"`
		}
		if req.Model != "gpt-4o" || json.Unmarshal(req.Messages[len(req.Messages)-1].Content, &blocks) != nil || len(blocks) == 0 || blocks[len(blocks)-1].Image.URL != "data:image/png;base64,"+composerPNG {
			t.Error("vision payload missing or wrong model")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"seen"},"finish_reason":"stop"}]}`)
	}))
	defer upstream.Close()
	m, _ := newServer(t)
	m.Provider = &provider.OpenAICompatible{BaseURL: upstream.URL, Model: "gpt-3.5-turbo", APIKey: "fixture", Client: upstream.Client()}
	m.SkipPlanner = true
	h := (&Server{Manager: m, Models: []ModelOption{{ID: "default", Model: "gpt-3.5-turbo"}, {ID: "profile:vision", Model: "gpt-4o"}}}).Handler()
	models := readComposerResponse[[]ModelOption](t, modelConfigRequest(t, h, "GET", "/v1/models", nil, 200, ""))
	if models[0].SupportsImages || !models[1].SupportsImages {
		t.Fatal(models)
	}
	s, err := m.CreateSession(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	base := "/v1/sessions/" + s.ID
	data, _ := base64.StdEncoding.DecodeString(composerPNG)
	rec := modelConfigRequest(t, h, "POST", base+"/images", imageChunk{Size: len(data), Data: data}, 200, "")
	id := readComposerResponse[map[string]string](t, rec)["id"]
	for _, model := range models {
		want := 400
		if model.SupportsImages {
			want = 201
		}
		rec = modelConfigRequest(t, h, "POST", base+"/runs?wait=1", map[string]any{"image_ids": []string{id}, "model_id": model.ID}, want, "")
		if want == 201 && readComposerResponse[view](t, rec).FinalAnswer != "seen" {
			t.Fatal(rec.Body)
		}
	}
}

func TestImageStagingRejectsInvalidBytesAndEnforcesAggregateLimit(t *testing.T) {
	var uploads imageUploads
	for _, chunk := range []imageChunk{{Size: 1, Data: []byte{0}}, {Size: provider.MaxImageBytes + 1, Data: []byte{0}}, {Size: 2, Offset: 1, Data: []byte{0}}} {
		if _, err := uploads.append("a", chunk); !domain.IsCode(err, domain.CodeInvalidArgument) {
			t.Fatalf("invalid chunk: %v", err)
		}
	}
	chunk := imageChunk{Size: provider.MaxImageBytes, Data: []byte{0}}
	first, err := uploads.append("a", chunk)
	if err != nil {
		t.Fatal(err)
	}
	second, err := uploads.append("a", chunk)
	if err != nil {
		t.Fatal(err)
	}
	defer uploads.remove("a", second)
	if _, err := uploads.append("a", chunk); !domain.IsCode(err, domain.CodeInvalidArgument) {
		t.Fatalf("aggregate limit: %v", err)
	}
	uploads.remove("b", first)
	if uploads.items[first] == nil {
		t.Fatal("foreign discard removed upload")
	}
	uploads.remove("a", first)
	if _, _, err := uploads.reserve("a", []string{first}); !domain.IsCode(err, domain.CodeInvalidArgument) {
		t.Fatal(err)
	}
}
