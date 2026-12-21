package transport

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
	mockprovider "github.com/BrianOGG/cloud-harness/internal/testutil/mock"
)

func enableBotTopic(t *testing.T, s *Server) string {
	t.Helper()
	h := s.Handler()
	modelConfigRequest(t, h, "PATCH", "/v1/bot", map[string]bool{"enabled": true}, 200, "")
	rec := modelConfigRequest(t, h, "POST", "/v1/sessions", map[string]bool{"bot": true}, 201, "")
	var result struct{ ID string }
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result.ID
}

func TestBotPublicationsAndTopicIsolation(t *testing.T) {
	mock := &mockprovider.Mock{Responses: []domain.ModelResponse{
		toolResponse("save", "save_memory", `{"content":"Format amounts to 2 decimals","scope":"global"}`),
		toolResponse("first", "send_message", `{"text":"Delivery one"}`),
		textResponse("Delivery two"),
	}}
	fx := newGoalRunnerFixture(t, mock)
	ctx := t.Context()
	topic := enableBotTopic(t, fx.srv)
	run, err := fx.mgr.RunMessage(ctx, topic, "Remember this preference: format amounts to 2 decimals. private-topic-note")
	if err != nil || run.FinalAnswer != "Delivery two" {
		t.Fatalf("run=%+v err=%v", run, err)
	}
	entries, err := fx.db.BotFeed(ctx, topic)
	if err != nil || len(entries) != 1 || entries[0].Text != "Delivery one" {
		t.Fatalf("entries=%+v err=%v requests=%+v", entries, err, mock.RecordedRequests()[len(mock.RecordedRequests())-1].Messages)
	}
	req := mock.RecordedRequests()[0]
	if !strings.Contains(req.Messages[0].Content, "daily assistant") {
		t.Fatal("missing Bot instructions")
	}
	other := enableBotTopic(t, fx.srv)
	if _, err = fx.mgr.RunMessage(ctx, other, "Hello"); err != nil {
		t.Fatal(err)
	}
	msgs := mock.RecordedRequests()[3].Messages
	raw, _ := json.Marshal(msgs)
	if strings.Contains(string(raw), "private-topic-note") || strings.Contains(string(raw), "Delivery one") || !strings.Contains(string(raw), "Format amounts") {
		t.Fatalf("topic leaked or preference missing: %s", raw)
	}
	if _, err = fx.mgr.RunMessage(ctx, fx.ses.ID, "hello"); err != nil {
		t.Fatal(err)
	}
	for _, spec := range mock.RecordedRequests()[4].Tools {
		if spec.Name == "send_message" || spec.Name == "dispatch_task" {
			t.Fatal("Bot tools leaked into development")
		}
	}
	ref, err := fx.mgr.RunMessage(ctx, other, "请引用其他话题中 Delivery one 的内容")
	if err != nil {
		t.Fatal(err)
	}
	hits, err := fx.db.SearchBotTopics(ctx, ref.ID, "Delivery one")
	if err != nil || len(hits) != 1 || hits[0].SessionID != topic {
		t.Fatalf("topic reference: %+v, %v", hits, err)
	}
	if _, err := fx.db.SearchBotTopics(ctx, ref.ID, "private-topic-note"); !domain.IsCode(err, domain.CodeAuthDenied) {
		t.Fatalf("unrequested reference: %v", err)
	}
}

func TestBotLocalTaskApprovalAndRetry(t *testing.T) {
	fx := newGoalRunnerFixture(t, &mockprovider.Mock{Responses: []domain.ModelResponse{
		toolResponse("dispatch", "dispatch_task", `{"host_id":"local","goal":"write file"}`), textResponse("queued"),
		toolResponse("write", "write_file", `{"path":"sample.txt","content":"complete"}`),
		textResponse("The other answer"),
		textResponse("Saved"),
	}})
	ctx := t.Context()
	topic := enableBotTopic(t, fx.srv)
	if _, err := fx.mgr.RunMessage(ctx, topic, "write file"); err != nil {
		t.Fatal(err)
	}
	items, err := fx.db.PendingBotEntries(ctx)
	if err != nil || len(items) != 1 {
		t.Fatalf("job missing %v %v", items, err)
	}
	task := items[0]
	key := jobKey("local", task.ID)
	fx.srv.syncBotEntry(ctx, task.ID)
	waitRunPredicate(t, fx.db, "run_"+key, func(r storage.Run) bool { return r.Status == domain.RunWaiting })
	// A lost POST acknowledgement must recover the original run.
	if err := fx.srv.acceptJob(ctx, key, dispatchRequest{Goal: task.Job.Goal}, nil); err != nil {
		t.Fatal(err)
	}
	runs, err := fx.db.ListRuns(ctx, "ses_job_"+key)
	if err != nil || len(runs) != 1 {
		t.Fatalf("duplicated task %+v %v", runs, err)
	}
	other, err := fx.mgr.RunMessage(ctx, topic, "Different question")
	if err != nil || other.FinalAnswer != "The other answer" {
		t.Fatalf("side conversation %+v %v", other, err)
	}
	fx.srv.syncBotEntry(ctx, task.ID)
	task, err = fx.db.BotEntry(ctx, task.ID)
	if err != nil || task.Task.Approval == nil {
		t.Fatalf("no approval %+v %v", task.Task, err)
	}
	action := jobAction{Action: "approve", ApprovalID: task.Task.Approval.ID}
	fx.srv.Now = func() time.Time { return time.Now().Add(time.Hour) }
	if err := fx.srv.actOnTask(ctx, task, action, ""); !domain.IsCode(err, domain.CodeConflict) {
		t.Fatalf("expired approval %v", err)
	}
	fx.srv.syncBotEntry(ctx, task.ID)
	updated, err := fx.db.BotEntry(ctx, task.ID)
	if err != nil || updated.Task.Approval == nil {
		t.Fatal("missing refreshed approval")
	}
	action.ApprovalID = updated.Task.Approval.ID
	if err := fx.srv.actOnTask(ctx, updated, action, ""); err != nil {
		t.Fatal(err)
	}
	result := waitTerminalRun(t, fx.db, runs[0].ID)
	if result.FinalAnswer != "Saved" {
		t.Fatalf("job=%+v", result)
	}
	if err := fx.srv.actOnTask(ctx, updated, action, ""); err == nil {
		t.Fatal("duplicate approval")
	}
	fx.srv.syncBotEntry(ctx, task.ID)
	ready, err := os.ReadFile(filepath.Join(fx.mgr.Workspace, "sample.txt"))
	if err != nil || string(ready) != "complete" {
		t.Fatalf("result %s %v", ready, err)
	}
	fx.srv.syncBotEntry(ctx, task.ID)
	if err := fx.mgr.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := fx.db.DeleteSession(ctx, "ses_job_"+key); err != nil {
		t.Fatal(err)
	}
	if err := fx.srv.acceptJob(ctx, key, dispatchRequest{Goal: "write file"}, nil); !domain.IsCode(err, domain.CodeConflict) {
		t.Fatalf("replayed deleted job %v", err)
	}
}

func TestBotCancelOfflineBeforeAcceptance(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	ctx := t.Context()
	fx := newGoalRunnerFixture(t, &mockprovider.Mock{})
	topic := enableBotTopic(t, fx.srv)
	run, err := fx.mgr.RunMessage(ctx, topic, "cancel")
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var action jobAction
		if r.URL.Path != "/v1/delegations/queued/actions" || json.NewDecoder(r.Body).Decode(&action) != nil || action.Action != "cancel" {
			t.Error("queued work submitted after cancellation")
		}
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer server.Close()
	fx.srv.bot.client = server.Client()
	cfg, err := fx.srv.botConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	peer := botPeer{ID: "target", URL: server.URL}
	if err := peer.sealToken(cfg.ID, "fixture"); err != nil {
		t.Fatal(err)
	}
	cfg.Peers = []botPeer{peer}
	raw, _ := json.Marshal(cfg)
	if err := fx.db.SaveBotSetting(ctx, "config", raw); err != nil {
		t.Fatal(err)
	}
	task := storage.BotEntry{BotMessage: storage.BotMessage{ID: "queued", RunID: run.ID, Task: &storage.BotTask{HostID: peer.ID, Status: "OFFLINE"}}, Job: &storage.BotJob{HostID: peer.ID}}
	if err := fx.db.SaveBotEntry(ctx, task); err != nil {
		t.Fatal(err)
	}
	if err := fx.srv.actOnTask(ctx, task, jobAction{Action: "cancel"}, ""); err != nil {
		t.Fatal(err)
	}
	pending, err := fx.db.PendingBotEntries(ctx)
	if err != nil || len(pending) != 1 || !pending[0].Job.CancelRequested {
		t.Fatal("lost cancellation")
	}
	fx.srv.syncBotEntry(ctx, task.ID)
	item, err := fx.db.BotEntry(ctx, task.ID)
	if err != nil || item.Job != nil || item.Task.Status != "CANCELLED" || calls.Load() != 2 {
		t.Fatal("cancellation not confirmed")
	}
}

func TestBotLargeFileResumeAfterReconnect(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	ctx := t.Context()
	fx := newGoalRunnerFixture(t, &mockprovider.Mock{})
	topic := enableBotTopic(t, fx.srv)
	run, err := fx.mgr.RunMessage(ctx, topic, "report")
	if err != nil {
		t.Fatal(err)
	}
	data := strings.Repeat("a", 1<<20) + "end"
	sum := sha256.Sum256([]byte(data))
	digest := hex.EncodeToString(sum[:])
	var requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/delegations/task/files/report" {
			t.Errorf("wrong path %s", r.URL.Path)
		}
		switch requests.Add(1) {
		case 1:
			w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", len(data)-1, len(data)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = io.WriteString(w, data[:1024])
		case 2:
			if r.Header.Get("Range") != "bytes=1024-" {
				t.Errorf("incorrect offset %s", r.Header.Get("Range"))
			}
			http.ServeContent(w, r, "report.pdf", time.Time{}, strings.NewReader(data))
		default:
			t.Error("duplicate request")
		}
	}))
	defer server.Close()
	fx.srv.bot.client = server.Client()
	cfg, err := fx.srv.botConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	peer := botPeer{ID: "target", Name: "Target", URL: server.URL}
	if err := peer.sealToken(cfg.ID, "fixture"); err != nil {
		t.Fatal(err)
	}
	cfg.Peers = []botPeer{peer}
	cfg.AutoFetchMB = 1
	raw, _ := json.Marshal(cfg)
	if err := fx.db.SaveBotSetting(ctx, "config", raw); err != nil {
		t.Fatal(err)
	}
	task := storage.BotEntry{BotMessage: storage.BotMessage{ID: "task", RunID: run.ID, Task: &storage.BotTask{HostID: peer.ID}}, Job: &storage.BotJob{HostID: peer.ID}}
	file := jobFile{ID: "report", Name: "report.pdf", Size: int64(len(data)), Digest: digest}
	for range 2 {
		if err := fx.srv.receiveFileCard(ctx, cfg, task, file); err != nil {
			t.Fatal(err)
		}
	}
	cards, err := fx.db.BotFeed(ctx, topic)
	if err != nil || len(cards) != 1 || cards[0].File.State != "available" {
		t.Fatalf("cards %+v %v", cards, err)
	}
	pending, err := fx.db.PendingBotEntries(ctx)
	if err != nil || len(pending) != 0 {
		t.Fatal("large file was automatically fetched")
	}
	path := "/v1/bot/files/" + cards[0].ID
	modelConfigRequest(t, fx.srv.Handler(), "POST", path, map[string]string{}, 200, "")
	fx.srv.syncBotEntry(ctx, cards[0].ID)
	pending, err = fx.db.PendingBotEntries(ctx)
	if err != nil || len(pending) != 1 || pending[0].File.State != "transferring" {
		t.Fatal("interrupted download not queued")
	}
	modelConfigRequest(t, fx.srv.Handler(), "GET", path, nil, 409, "")
	stop := fx.srv.StartBot(ctx)
	defer stop()
	for deadline := time.Now().Add(4 * time.Second); ; {
		entry, err := fx.db.BotEntry(ctx, cards[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		if entry.File.State == "ready" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not ready: %v", entry.File)
		}
		time.Sleep(10 * time.Millisecond)
	}
	response := modelConfigRequest(t, fx.srv.Handler(), "GET", path, nil, 200, "")
	if response.Body.String() != data || requests.Load() != 2 {
		t.Fatal("download differs")
	}
}

func issueBotCredential(t *testing.T, handler http.Handler, scope string) (string, string) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"name": domain.NewID("test"), "scope": scope})
	r := httptest.NewRequest("POST", "http://localhost/v1/devices", strings.NewReader(string(body)))
	r.RemoteAddr = "127.0.0.1:23999"
	r.Header.Set("Authorization", "Bearer "+approvalTestToken)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	var result struct{ ID, Token string }
	if w.Code/100 != 2 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Token == "" || result.ID == "" {
		t.Fatalf("issue %s credential returned %d", scope, w.Code)
	}
	return result.ID, result.Token
}

func TestBotDispatchAndFileDelivery(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	target := newGoalRunnerFixture(t, &mockprovider.Mock{Responses: []domain.ModelResponse{
		toolResponse("write", "write_file", `{"path":"report.txt","content":"done"}`),
		toolResponse("publish", "send_message", `{"path":"report.txt"}`), textResponse("Ready"),
	}})
	target.srv.LoopbackBind = true
	target.srv.StateDir = t.TempDir()
	target.srv.Token = approvalTestToken
	mux := target.srv.Handler()
	deviceID, dispatch := issueBotCredential(t, mux, "dispatch")
	approvalID, approval := issueBotCredential(t, mux, "approve")
	hostID := target.srv.ServiceID()
	server := httptest.NewTLSServer(mux)
	defer server.Close()
	bot := newGoalRunnerFixture(t, &mockprovider.Mock{Responses: []domain.ModelResponse{
		toolResponse("remote", "dispatch_task", fmt.Sprintf(`{"host_id":%q,"goal":"create report"}`, hostID)), textResponse("queued"),
	}})
	bot.srv.StateDir = t.TempDir()
	bot.srv.bot.client = server.Client()
	topic := enableBotTopic(t, bot.srv)
	ctx := t.Context()
	modelConfigRequest(t, bot.srv.Handler(), "POST", "/v1/bot/peers", map[string]string{"name": "Mac", "url": server.URL, "token": dispatch}, 200, dispatch)
	// A dispatch-only machine can take work, but cannot be the main Bot.
	modelConfigRequest(t, bot.srv.Handler(), "PATCH", "/v1/bot", map[string]string{"main_id": hostID}, 409, dispatch)
	config, err := bot.db.BotSetting(ctx, "config")
	if err != nil || strings.Contains(string(config), dispatch) {
		t.Fatal("peer credential not protected")
	}
	req := httptest.NewRequest("PATCH", "http://localhost/v1/bot", strings.NewReader(`{"enabled":true}`))
	req.Header.Set("Authorization", "Bearer "+dispatch)
	req.Header.Set("Content-Type", "application/json")
	denied := httptest.NewRecorder()
	mux.ServeHTTP(denied, req)
	if denied.Code != 403 {
		t.Fatalf("dispatch changed target settings: %d", denied.Code)
	}
	run, err := bot.mgr.RunMessage(ctx, topic, "Create report on Mac")
	if err != nil || run.Status != domain.RunCompleted {
		t.Fatalf("%+v %v", run, err)
	}
	entries, err := bot.db.PendingBotEntries(ctx)
	if err != nil || len(entries) != 1 {
		t.Fatalf("missing pending job %+v %v", entries, err)
	}
	start := entries[0]
	bot.srv.syncBotEntry(ctx, start.ID)
	waitRunPredicate(t, target.db, "run_"+jobKey(deviceID, start.ID), func(r storage.Run) bool { return r.Status == domain.RunWaiting })
	bot.srv.syncBotEntry(ctx, start.ID)
	card, err := bot.db.BotEntry(ctx, start.ID)
	if err != nil || card.Task.Approval == nil {
		t.Fatal("approval missing")
	}
	decision := jobAction{Action: "approve", ApprovalID: card.Task.Approval.ID}
	if err := bot.srv.actOnTask(ctx, card, decision, dispatch); !domain.IsCode(err, domain.CodeAuthDenied) {
		t.Fatalf("dispatch approved operation: %v", err)
	}
	revoke := httptest.NewRequest("DELETE", "http://localhost/v1/devices/"+approvalID, nil)
	revoke.RemoteAddr = "127.0.0.1:22345"
	revoke.Header.Set("Authorization", "Bearer "+approvalTestToken)
	res := httptest.NewRecorder()
	mux.ServeHTTP(res, revoke)
	if res.Code/100 != 2 {
		t.Fatalf("revoke status %d", res.Code)
	}
	if err := bot.srv.actOnTask(ctx, card, decision, approval); !domain.IsCode(err, domain.CodeAuthDenied) {
		t.Fatalf("revoked approval accepted: %v", err)
	}
	_, fresh := issueBotCredential(t, mux, "approve")
	if err := bot.srv.actOnTask(ctx, card, decision, fresh); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(3 * time.Second); ; {
		task, err := bot.db.BotEntry(ctx, start.ID)
		if err != nil {
			t.Fatal(err)
		}
		if task.Job == nil || task.Task.Status == "WAITING" || time.Now().After(deadline) {
			t.Logf("task=%+v", task.Task)
			break
		}
		time.Sleep(10 * time.Millisecond)
		bot.srv.syncBotEntry(ctx, start.ID)
	}
	if err = target.mgr.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	bot.srv.syncBotEntry(ctx, start.ID)
	entries, err = bot.db.BotFeed(ctx, topic)
	if err != nil || len(entries) != 3 || entries[2].Text != "Ready" || entries[2].ReplyTo != start.ID {
		t.Fatalf("missing result %+v %v", entries, err)
	}
	file := entries[1]
	bot.srv.syncBotEntry(ctx, file.ID)
	server.Close()
	args, _ := json.Marshal(map[string]string{"task_id": start.ID, "action": "status"})
	raw, err := bot.srv.manageBotTask(ctx, topic, args)
	if err != nil {
		t.Fatal(err)
	}
	var status struct {
		Result string
		Files  []struct {
			FileID string `json:"file_id"`
			State  string
		}
	}
	if json.Unmarshal(raw, &status) != nil || status.Result != "Ready" || len(status.Files) != 1 ||
		status.Files[0].FileID != file.ID || status.Files[0].State != "ready" || strings.Contains(string(raw), file.Digest) {
		t.Fatal("status must expose only the published result and public file metadata")
	}
	rec := httptest.NewRecorder()
	bot.srv.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/v1/bot/files/"+file.ID, nil))
	if rec.Code != 200 || rec.Body.String() != "done" {
		t.Fatalf("download %d %s", rec.Code, rec.Body)
	}
	if err := bot.db.SaveBotEntry(ctx, storage.BotEntry{BotMessage: storage.BotMessage{ID: file.ID, RunID: file.RunID, CreatedAt: time.Now()}}); err == nil {
		t.Fatal("overwrote original delivery")
	}
}
