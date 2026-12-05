package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
	"image"
	"image/jpeg"
	"strings"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/browser"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/tools"
)

type screenshotArtifactBrowser struct{ url string }

func validJPEG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1, 1)), &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func (f *screenshotArtifactBrowser) Navigate(_ context.Context, url string) (browser.Page, error) {
	f.url = url
	return browser.Page{URL: url, Title: "fixture", OK: true}, nil
}
func (f *screenshotArtifactBrowser) SubscribeFrames(context.Context) (<-chan browser.Frame, error) {
	ch := make(chan browser.Frame)
	close(ch)
	return ch, nil
}
func (f *screenshotArtifactBrowser) DispatchInput(context.Context, []browser.InputEvent) error {
	return nil
}
func (f *screenshotArtifactBrowser) Status(context.Context) (browser.Status, error) {
	return browser.Status{Ready: true, URL: f.url, Title: "fixture"}, nil
}
func (f *screenshotArtifactBrowser) Close(context.Context) error { return nil }

func registerScreenshotArtifactBrowser(t *testing.T, m *Manager) {
	t.Helper()
	fake := &screenshotArtifactBrowser{}
	jpegBytes := validJPEG(t)
	screenshotManager := browser.NewManagerWithFactory(browser.Options{BaseDir: t.TempDir(), IdleTimeout: time.Hour}, func(context.Context, string, browser.SessionOptions) (browser.Runtime, error) {
		return screenshotArtifactRuntime{fake, jpegBytes}, nil
	})
	t.Cleanup(screenshotManager.Close)
	m.Browser = screenshotManager
	tools.RegisterBrowser(m.Broker, screenshotManager)
}

type screenshotArtifactRuntime struct {
	*screenshotArtifactBrowser
	jpeg []byte
}

func (r screenshotArtifactRuntime) Screenshot(context.Context, bool) (browser.Screenshot, error) {
	return browser.Screenshot{URL: r.url, Title: "fixture", OK: true, Data: r.jpeg, MediaType: "image/jpeg", Width: 1, Height: 1}, nil
}

func TestBrowserScreenshotPersistsArtifactAndSurvivesCheckpointResume(t *testing.T) {
	ctx := context.Background()
	mock := &mockprovider.Mock{Responses: []domain.ModelResponse{
		toolResp(
			domain.ToolCall{ProviderCallID: "nav", Name: tools.BrowserNavigateName, Arguments: json.RawMessage(`{"url":"https://example.com/start"}`)},
			domain.ToolCall{ProviderCallID: "shot", Name: tools.BrowserScreenshotName, Arguments: json.RawMessage(`{}`)},
		),
		toolResp(domain.ToolCall{ProviderCallID: "ask", Name: domain.ToolAskUser, Arguments: json.RawMessage(`{"question":"continue?"}`)}),
	}}
	m, db, _ := testManager(t, mock)
	db.SetToolImageRoot(t.TempDir())
	registerScreenshotArtifactBrowser(t, m)
	m.SkipPlanner = true
	session, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	saveBrowserSessionGrants(t, ctx, db, session.ID)
	run, err := m.RunMessage(ctx, session.ID, "screenshot the page")
	if err != nil || run.Status != domain.RunWaiting || run.WaitReason != domain.WaitUser {
		t.Fatalf("run=%+v err=%v", run, err)
	}
	batches, err := db.LoadBatches(ctx, run.ID)
	if err != nil || len(batches) == 0 || len(batches[0].Invocations) != 2 {
		t.Fatalf("batches=%+v err=%v", batches, err)
	}
	inv := batches[0].Invocations[1]
	if inv.Name != tools.BrowserScreenshotName || inv.Result == nil {
		t.Fatalf("screenshot invocation=%+v", inv)
	}
	var result struct {
		Persisted bool `json:"image_persisted"`
		Artifacts []struct {
			ID        string `json:"id"`
			SHA256    string `json:"sha256"`
			MediaType string `json:"media_type"`
			Width     int    `json:"width"`
			Height    int    `json:"height"`
			SizeBytes int    `json:"size_bytes"`
		} `json:"image_artifacts"`
	}
	if err := json.Unmarshal(inv.Result.Data, &result); err != nil || !result.Persisted || len(result.Artifacts) != 1 {
		t.Fatalf("result metadata=%s err=%v", inv.Result.Data, err)
	}
	artifact := result.Artifacts[0]
	if artifact.ID == "" || artifact.SHA256 == "" || artifact.MediaType != "image/jpeg" || artifact.Width != 1 || artifact.Height != 1 || artifact.SizeBytes == 0 {
		t.Fatalf("artifact metadata=%+v", artifact)
	}
	encoded := base64.StdEncoding.EncodeToString(validJPEG(t))
	if strings.Contains(string(inv.Result.Data), encoded) {
		t.Fatal("result_json embeds screenshot bytes")
	}
	if len(mock.Requests) != 2 || len(mock.Requests[1].Messages) == 0 {
		t.Fatalf("provider requests=%d", len(mock.Requests))
	}
	var sawImage bool
	for _, message := range mock.Requests[1].Messages {
		for _, image := range message.Images {
			if image.SHA256 == artifact.SHA256 && image.Path != "" && image.Width == 1 && image.Height == 1 {
				sawImage = true
			}
		}
	}
	if !sawImage {
		t.Fatalf("vision request did not receive structured screenshot input: %+v", mock.Requests[1].Messages)
	}
	checkpoint, err := db.LatestCheckpoint(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(checkpoint), encoded) || strings.Contains(string(checkpoint), "data:image/") {
		t.Fatalf("checkpoint embeds screenshot bytes: %s", checkpoint)
	}
	meta, bytes, err := db.ReadToolImage(ctx, run.ID, artifact.ID)
	if err != nil || len(bytes) == 0 || meta.ID != artifact.ID {
		t.Fatalf("artifact read meta=%+v bytes=%d err=%v", meta, len(bytes), err)
	}
	restartedProvider := &mockprovider.Mock{}
	restarted := &Manager{Store: db, Provider: restartedProvider, Broker: m.Broker, Workspace: m.Workspace, OwnerID: m.OwnerID, SkipPlanner: true}
	run, err = restarted.Resume(ctx, run.ID, ResumeInput{Answer: "yes"})
	if err != nil || run.Status != domain.RunCompleted || len(restartedProvider.Requests) != 1 {
		t.Fatalf("resume run=%+v err=%v requests=%d", run, err, len(restartedProvider.Requests))
	}
	sawImage = false
	for _, message := range restartedProvider.Requests[0].Messages {
		for _, image := range message.Images {
			if image.SHA256 == artifact.SHA256 && image.Path != "" {
				sawImage = true
			}
		}
	}
	if !sawImage {
		t.Fatal("restarted run did not reload the artifact reference into vision input")
	}
}

type textOnlyMock struct{ mockprovider.Mock }

func (m *textOnlyMock) SupportsImages() bool { return false }

func TestBrowserScreenshotTextOnlyModelGetsMetadataNotImageInput(t *testing.T) {
	ctx := context.Background()
	mock := &textOnlyMock{Mock: mockprovider.Mock{Responses: []domain.ModelResponse{
		toolResp(
			domain.ToolCall{ProviderCallID: "nav", Name: tools.BrowserNavigateName, Arguments: json.RawMessage(`{"url":"https://example.com/start"}`)},
			domain.ToolCall{ProviderCallID: "shot", Name: tools.BrowserScreenshotName, Arguments: json.RawMessage(`{}`)},
		),
	}}}
	m, db, _ := testManager(t, &mockprovider.Mock{})
	db.SetToolImageRoot(t.TempDir())
	m.Provider = mock
	registerScreenshotArtifactBrowser(t, m)
	m.SkipPlanner = true
	session, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	saveBrowserSessionGrants(t, ctx, db, session.ID)
	run, err := m.RunMessage(ctx, session.ID, "screenshot")
	if err != nil || run.Status != domain.RunCompleted {
		t.Fatalf("run=%+v err=%v", run, err)
	}
	if len(mock.Requests) < 2 {
		t.Fatalf("requests=%d", len(mock.Requests))
	}
	for _, message := range mock.Requests[1].Messages {
		if len(message.Images) != 0 {
			t.Fatalf("text-only model received image input: %+v", message.Images)
		}
	}
	batches, err := db.LoadBatches(ctx, run.ID)
	if err != nil || !strings.Contains(string(batches[0].Invocations[1].Result.Data), `"image_persisted":true`) {
		t.Fatalf("text-only result did not keep metadata: %+v err=%v", batches, err)
	}
}
