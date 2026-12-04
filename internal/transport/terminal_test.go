package transport

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/workspaceroot"
)

func TestTerminalSessionPTYStreamInputResizeAndReattach(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("PTY test runs on linux")
	}
	ws := canonicalWorkspacePath(t.TempDir())
	terminals := NewTerminalManager()
	defer terminals.Close()

	srv := &Server{
		WorkspaceRoots: &workspaceroot.Roots{Default: ws},
		Terminals:      terminals,
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Create interactive PTY session in workspace.
	createRes, err := http.Post(ts.URL+"/v1/terminal/sessions", "application/json", bytes.NewBufferString(`{"cols":90,"rows":28}`))
	if err != nil {
		t.Fatalf("POST /v1/terminal/sessions: %v", err)
	}
	var view TerminalSessionView
	if err := json.NewDecoder(createRes.Body).Decode(&view); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	_ = createRes.Body.Close()
	if createRes.StatusCode != http.StatusOK || !view.Running || view.ID == "" {
		t.Fatalf("unexpected terminal view: status=%d %+v", createRes.StatusCode, view)
	}
	if view.Workspace != ws || view.Cols != 90 || view.Rows != 28 {
		t.Fatalf("unexpected workspace/size: %+v", view)
	}

	// 2. Open SSE output stream and run `pwd` + marker echo.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	streamReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/v1/terminal/sessions/"+view.ID+"/stream", nil)
	streamRes, err := http.DefaultClient.Do(streamReq)
	if err != nil {
		t.Fatalf("GET stream: %v", err)
	}
	defer func() { _ = streamRes.Body.Close() }()
	if streamRes.StatusCode != http.StatusOK {
		t.Fatalf("stream status = %d", streamRes.StatusCode)
	}

	// Send input command via POST.
	inputRes, err := http.Post(ts.URL+"/v1/terminal/sessions/"+view.ID+"/input", "application/json", bytes.NewBufferString(`{"data":"pwd && echo HARNESS_PTY_OK\r"}`))
	if err != nil {
		t.Fatalf("POST input: %v", err)
	}
	_ = inputRes.Body.Close()
	if inputRes.StatusCode != http.StatusNoContent {
		t.Fatalf("input status = %d, want 204", inputRes.StatusCode)
	}

	var output strings.Builder
	scanner := bufio.NewScanner(streamRes.Body)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var evt struct {
			Data string `json:"data"`
		}
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &evt); err == nil && evt.Data != "" {
			decoded, err := base64.StdEncoding.DecodeString(evt.Data)
			if err == nil {
				output.Write(decoded)
			}
		}
		if strings.Contains(output.String(), ws) && strings.Contains(output.String(), "HARNESS_PTY_OK") {
			break
		}
	}
	if !strings.Contains(output.String(), ws) || !strings.Contains(output.String(), "HARNESS_PTY_OK") {
		t.Fatalf("expected pwd and marker in PTY output, got:\n%s", output.String())
	}
	cancel()

	// 3. Resize terminal.
	resizeRes, err := http.Post(ts.URL+"/v1/terminal/sessions/"+view.ID+"/resize", "application/json", bytes.NewBufferString(`{"cols":120,"rows":36}`))
	if err != nil {
		t.Fatalf("POST resize: %v", err)
	}
	var resized TerminalSessionView
	_ = json.NewDecoder(resizeRes.Body).Decode(&resized)
	_ = resizeRes.Body.Close()
	if resizeRes.StatusCode != http.StatusOK || resized.Cols != 120 || resized.Rows != 36 {
		t.Fatalf("resize failed: status=%d %+v", resizeRes.StatusCode, resized)
	}

	// 4. Reattach returns same running terminal ID.
	reattachRes, err := http.Post(ts.URL+"/v1/terminal/sessions", "application/json", bytes.NewBufferString(`{"cols":120,"rows":36}`))
	if err != nil {
		t.Fatalf("POST reattach: %v", err)
	}
	var reattached TerminalSessionView
	_ = json.NewDecoder(reattachRes.Body).Decode(&reattached)
	_ = reattachRes.Body.Close()
	if reattached.ID != view.ID {
		t.Fatalf("expected reattach to keep ID %q, got %q", view.ID, reattached.ID)
	}

	// 5. Delete terminates terminal cleanly.
	delReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/v1/terminal/sessions/"+view.ID, nil)
	delRes, err := http.DefaultClient.Do(delReq)
	if err != nil {
		t.Fatalf("DELETE terminal: %v", err)
	}
	_ = delRes.Body.Close()
	if delRes.StatusCode != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204", delRes.StatusCode)
	}
}
