package transport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"sync"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

// StartBot reconciles durable outbox entries even with no chat client present.
// A disabled Bot drains earlier work. Each task has at most one active worker.
func (s *Server) StartBot(ctx context.Context) func() {
	s.initBot()
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	// On fast restarts a crashed worker's lease can still be valid during
	// startup recovery. Recheck after expiry without replaying side effects.
	wg.Go(func() {
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				_ = s.RecoverExpired(ctx)
			}
		}
	})
	slots := make(chan struct{}, 8)
	wg.Go(func() {
		tick := time.NewTicker(3 * time.Second)
		defer tick.Stop()
		for {
			pending, err := s.Manager.Store.PendingBotEntries(ctx)
			if err == nil {
				for _, item := range pending {
					if _, busy := s.bot.workers.LoadOrStore(item.ID, true); busy {
						continue
					}
					select {
					case slots <- struct{}{}:
					case <-ctx.Done():
						s.bot.workers.Delete(item.ID)
						return
					}
					wg.Go(func() {
						defer func() { <-slots; s.bot.workers.Delete(item.ID) }()
						s.syncBotEntry(ctx, item.ID)
					})
				}
			}
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	})
	return func() { cancel(); wg.Wait() }
}

func (s *Server) syncBotEntry(ctx context.Context, id string) {
	item, err := s.Manager.Store.BotEntry(ctx, id)
	if err != nil || item.Job == nil {
		return
	}
	cfg, err := s.botConfig(ctx)
	if err != nil {
		return
	}
	peer, err := cfg.jobPeer(item.Job)
	if item.File != nil {
		if item.File.State != "transferring" {
			return
		}
		if err == nil {
			err = s.receiveFile(ctx, cfg, peer, &item)
		}
		if err != nil {
			if !permanentJobError(err) {
				return
			}
			item.File.State = "failed"
		}
		_ = s.Manager.Store.SaveBotEntry(ctx, item)
		return
	}
	if item.Task == nil {
		return
	}
	var result jobResult
	if err == nil {
		result, err = s.syncJob(ctx, cfg, peer, item)
	}
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		if permanentJobError(err) {
			item.Task.Status = "FAILED"
			item.Text = err.Error()
			item.Job = nil
		} else {
			if item.Job.CancelRequested || item.Task.Status == "OFFLINE" {
				return
			}
			item.Task.Status = "OFFLINE"
		}
		item.Task.Approval = nil
		item.Task.Question = ""
		_ = s.Manager.Store.SaveBotEntry(ctx, item)
		return
	}
	for _, file := range result.Files {
		if err := s.receiveFileCard(ctx, cfg, item, file); err != nil {
			return
		}
	}
	before := *item.Task
	item.Job.Accepted = true
	item.Task.Status = string(result.Status)
	item.Task.Approval = result.Approval
	item.Task.Question = result.Question
	if domain.TerminalRun(result.Status) {
		if s.Manager.Store.CompleteBotTask(ctx, item, result.Text) == nil {
			s.Manager.NotifyBotTask(item)
		}
		return
	}
	if result.Text != "" {
		item.Text = result.Text
	}
	if reflect.DeepEqual(before, *item.Task) {
		return
	}
	if s.Manager.Store.SaveBotEntry(ctx, item) == nil && item.Task.Status == string(domain.RunWaiting) && before.Status != item.Task.Status {
		s.Manager.NotifyBotTask(item)
	}
}

func permanentJobError(err error) bool {
	return domain.IsCode(err, domain.CodeAuthDenied) || domain.IsCode(err, domain.CodeNotFound) || domain.IsCode(err, domain.CodeInvalidArgument) || domain.IsCode(err, domain.CodeConflict)
}

func (s *Server) syncJob(ctx context.Context, cfg botConfig, peer botPeer, item storage.BotEntry) (jobResult, error) {
	var result jobResult
	if item.Job.CancelRequested {
		err := s.sendJobAction(ctx, cfg, peer, item.ID, jobAction{Action: "cancel"}, "")
		if err == nil && !item.Job.Accepted {
			return jobResult{Status: domain.RunCancelled}, nil
		}
		if err != nil && !domain.IsCode(err, domain.CodeConflict) {
			return result, err
		}
		// The target may have finished before the cancellation arrived.
		// Only read its status, never re-submit the original goal.
		item.Job.Accepted = true
	}
	in := dispatchRequest{Goal: item.Job.Goal, Project: item.Job.Project}
	if peer.ID == "local" {
		key := jobKey("local", item.ID)
		if !item.Job.Accepted {
			if err := s.acceptJob(ctx, key, in, item.Job.LocalPreferences); err != nil {
				return result, err
			}
		}
		return s.jobResult(ctx, key)
	}
	token, err := peer.token(cfg.ID)
	if err != nil {
		return result, err
	}
	var body any
	if !item.Job.Accepted {
		body = in
	}
	err = s.botRequest(ctx, peer.URL+"/v1/delegations/"+url.PathEscape(item.ID), token, "", body, &result)
	return result, err
}

func (s *Server) botAction(w http.ResponseWriter, r *http.Request) {
	var in jobAction
	if err := decode(r, &in); err != nil {
		writeErr(w, err)
		return
	}
	item, err := s.Manager.Store.BotEntry(r.Context(), r.PathValue("id"))
	if err == nil {
		err = s.actOnTask(r.Context(), item, in, r.Header.Get("X-Approval-Token"))
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) actOnTask(ctx context.Context, item storage.BotEntry, in jobAction, approval string) error {
	if item.Task == nil || item.Job == nil {
		return domain.E(domain.CodeConflict, "任务已结束")
	}
	if _, busy := s.bot.workers.LoadOrStore(item.ID, true); busy {
		return domain.E(domain.CodeConflict, "任务正在同步，请稍后再试")
	}
	defer s.bot.workers.Delete(item.ID)
	current, err := s.Manager.Store.BotEntry(ctx, item.ID)
	if err != nil {
		return err
	}
	if current.Job == nil {
		return domain.E(domain.CodeConflict, "任务已结束")
	}
	if in.Action == "cancel" {
		current.Job.CancelRequested = true
		current.Task.Status = "CANCELLING"
		current.Task.Approval = nil
		current.Task.Question = ""
		if err := s.Manager.Store.SaveBotEntry(ctx, current); err != nil {
			return err
		}
		s.syncBotEntry(ctx, item.ID)
		return nil
	}
	if current.Job.CancelRequested {
		return domain.E(domain.CodeConflict, "正在取消任务")
	}
	if in.Action == "approve" || in.Action == "deny" {
		if current.Task.Approval == nil || in.ApprovalID != current.Task.Approval.ID {
			return domain.E(domain.CodeConflict, "审批内容已更新")
		}
	} else {
		approval = ""
	}
	cfg, err := s.botConfig(ctx)
	if err != nil {
		return err
	}
	peer, err := cfg.jobPeer(current.Job)
	if err != nil {
		return err
	}
	if err := s.sendJobAction(ctx, cfg, peer, item.ID, in, approval); err != nil {
		return err
	}
	s.syncBotEntry(ctx, item.ID)
	return nil
}

func (s *Server) sendJobAction(ctx context.Context, cfg botConfig, peer botPeer, id string, in jobAction, approval string) error {
	if peer.ID == "local" {
		return s.applyJobAction(ctx, jobKey("local", id), in)
	}
	token, err := peer.token(cfg.ID)
	if err != nil {
		return err
	}
	return s.botRequest(ctx, peer.URL+"/v1/delegations/"+url.PathEscape(id)+"/actions", token, approval, in, nil)
}

func (s *Server) manageBotTask(ctx context.Context, session string, args json.RawMessage) (json.RawMessage, error) {
	var in struct {
		jobAction
		TaskID string `json:"task_id"`
		FileID string `json:"file_id"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return nil, err
	}
	item, err := s.Manager.Store.BotEntry(ctx, in.TaskID)
	if err != nil {
		return nil, err
	}
	run, err := s.Manager.Store.GetRun(ctx, item.RunID)
	if err != nil || run.SessionID != session || item.Task == nil {
		return nil, domain.E(domain.CodeAuthDenied, "只能跟进当前话题的任务")
	}
	switch in.Action {
	case "status":
		return s.botTaskStatus(ctx, item)
	case "append", "cancel":
		err = s.actOnTask(ctx, item, in.jobAction, "")
	case "fetch":
		file, e := s.Manager.Store.BotEntry(ctx, in.FileID)
		if e != nil || file.RunID != item.RunID || file.ReplyTo != item.ID || file.File == nil {
			return nil, domain.E(domain.CodeNotFound, "找不到任务文件")
		}
		err = s.requestFile(ctx, file)
	default:
		return nil, domain.E(domain.CodeAuthDenied, "该决定需要用户操作")
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]string{"accepted": in.Action})
}

// The task card holds the original request. Its published result and file
// cards are separate entries, even when the same turn dispatched several jobs.
func (s *Server) botTaskStatus(ctx context.Context, item storage.BotEntry) (json.RawMessage, error) {
	entries, err := s.Manager.Store.BotRunEntries(ctx, item.RunID)
	if err != nil {
		return nil, err
	}
	type delivery struct {
		FileID string `json:"file_id"`
		*storage.BotFile
	}
	status := struct {
		storage.BotMessage
		Result string     `json:"result,omitempty"`
		Files  []delivery `json:"files"`
	}{BotMessage: item.BotMessage, Files: []delivery{}}
	status.Task.Approval = nil
	for _, entry := range entries {
		if entry.ReplyTo != item.ID {
			continue
		}
		if entry.ID == "reply_"+item.ID {
			status.Result = entry.Text
		} else if entry.File != nil {
			status.Files = append(status.Files, delivery{entry.ID, entry.File})
		}
	}
	return json.Marshal(status)
}
