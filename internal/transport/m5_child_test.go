package transport

import (
	"context"
	"encoding/json"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/tools"
)

func TestM5ApprovalQueueLinksChildAndResponseResumesParent(t *testing.T) {
	ctx := context.Background()
	m, h := newServer(t)
	m.Workspace = t.TempDir()
	m.DisableSnapshots = true
	m.Broker = tools.NewBroker(m.Store, m.Store)
	if err := tools.RegisterLocal(m.Broker, m.Workspace); err != nil {
		t.Fatal(err)
	}
	m.Provider = &mockprovider.Mock{Responses: []domain.ModelResponse{
		{
			Provider: "mock", Complete: true,
			Items: []domain.ResponseItem{{Ordinal: 0, Kind: domain.ItemToolCall, ToolCall: &domain.ToolCall{
				ProviderCallID: "d1", Name: domain.ToolDelegateTask,
				Arguments: json.RawMessage(`{"goal":"http approval child","allowed_tools":["write_file"],"max_model_calls":4,"max_tool_calls":4}`),
			}}},
		},
		{
			Provider: "mock", Complete: true,
			Items: []domain.ResponseItem{{Ordinal: 0, Kind: domain.ItemToolCall, ToolCall: &domain.ToolCall{
				ProviderCallID: "w1", Name: "write_file", Arguments: json.RawMessage(`{"path":"http-child.txt","content":"ok"}`),
			}}},
		},
		{Provider: "mock", Complete: true, Items: []domain.ResponseItem{{Ordinal: 0, Kind: domain.ItemText, Text: "http-child-done"}}},
		{Provider: "mock", Complete: true, Items: []domain.ResponseItem{{Ordinal: 0, Kind: domain.ItemText, Text: "http-parent-done"}}},
	}}
	session, err := m.CreateSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	parent, err := m.RunMessage(ctx, session.ID, "delegate over HTTP")
	if err != nil || parent.Status != domain.RunWaiting || parent.WaitReason != domain.WaitChild {
		t.Fatalf("parent = %+v, %v", parent, err)
	}
	runs, _ := m.Store.ListRuns(ctx, session.ID)
	var childID, invocationID string
	for _, run := range runs {
		if run.ParentRunID == parent.ID {
			childID = run.ID
			invocationID = run.ParentInvocationID
		}
	}
	if childID == "" || invocationID == "" {
		t.Fatalf("child link missing: %+v", runs)
	}
	rec := modelConfigRequest(t, h, http.MethodGet, "/v1/approvals", nil, http.StatusOK, "")
	var queue []approvalView
	if err := json.Unmarshal(rec.Body.Bytes(), &queue); err != nil {
		t.Fatal(err)
	}
	if len(queue) != 1 || queue[0].RunID != childID || queue[0].ParentRunID != parent.ID || queue[0].ParentInvocationID != invocationID || queue[0].WaitReason != "approval" {
		t.Fatalf("approval queue = %s", rec.Body)
	}
	rec = modelConfigRequest(t, h, http.MethodPost, "/v1/runs/"+childID+"/responses", map[string]string{"decision": "approve"}, http.StatusOK, "")
	if !strings.Contains(rec.Body.String(), childID) {
		t.Fatalf("child response = %s", rec.Body)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		finished, err := m.Store.GetRun(ctx, parent.ID)
		if err != nil {
			t.Fatal(err)
		}
		if finished.Status == domain.RunCompleted {
			if finished.FinalAnswer != "http-parent-done" {
				t.Fatalf("parent answer = %q", finished.FinalAnswer)
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("child approval response did not wake and complete the parent")
}
