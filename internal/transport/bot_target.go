package transport

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/agent"
	"github.com/BrianOGG/cloud-harness/internal/domain"
	"github.com/BrianOGG/cloud-harness/internal/security"
	"github.com/BrianOGG/cloud-harness/internal/storage"
)

// The target derives both identifiers from the authenticated dispatch device.
// The caller cannot use a guessed run ID to inspect another device's jobs.
func jobKey(owner, id string) string {
	sum := sha256.Sum256([]byte(owner + "\x00" + id))
	return hex.EncodeToString(sum[:16])
}

type dispatchRequest struct {
	Goal    string `json:"goal"`
	Project string `json:"project"`
}

type jobResult struct {
	Status   domain.RunStatus     `json:"status"`
	Text     string               `json:"text,omitempty"`
	Question string               `json:"question,omitempty"`
	Approval *storage.BotApproval `json:"approval,omitempty"`
	Files    []jobFile            `json:"files,omitempty"`
}

type jobFile struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	Digest string `json:"digest"`
}

type jobAction struct {
	Action     string `json:"action"`
	Text       string `json:"text,omitempty"`
	ApprovalID string `json:"approval_id,omitempty"`
}

func (s *Server) delegationKey(r *http.Request) (string, error) {
	if s.DeviceScope(r) != "dispatch" || s.DeviceID(r) == "" {
		return "", domain.E(domain.CodeAuthDenied, "请使用专用派单凭据")
	}
	return jobKey(s.DeviceID(r), r.PathValue("id")), nil
}

func (s *Server) delegation(w http.ResponseWriter, r *http.Request) {
	key, err := s.delegationKey(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	if r.Method == http.MethodPost {
		var in dispatchRequest
		if err := decode(r, &in); err != nil {
			writeErr(w, err)
			return
		}
		if err := s.acceptJob(r.Context(), key, in, nil); err != nil {
			writeErr(w, err)
			return
		}
	}
	result, err := s.jobResult(r.Context(), key)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, result)
}

// StartMessage returns as soon as the run is durable. Keep a receipt even if
// the user later deletes the session so a delayed retry cannot recreate it.
func (s *Server) acceptJob(ctx context.Context, key string, in dispatchRequest, local *storage.SessionPreferences) error {
	s.bot.accept.Lock()
	defer s.bot.accept.Unlock()
	if strings.TrimSpace(in.Goal) == "" || len(in.Goal) > 64000 {
		return domain.E(domain.CodeInvalidArgument, "任务说明为空或过长")
	}
	store := s.Manager.Store
	runID, sessionID := "run_"+key, "ses_job_"+key
	if _, err := store.GetRun(ctx, runID); err == nil {
		return nil
	} else if !domain.IsCode(err, domain.CodeNotFound) {
		return err
	}
	receipt, err := store.BotSetting(ctx, "accepted:"+key)
	if err != nil {
		return err
	}
	if len(receipt) > 0 {
		return domain.E(domain.CodeConflict, "已接收的任务状态待核实，请在执行机确认")
	}
	root := s.defaultWorkspace()
	if in.Project != "" {
		root, err = s.validateSessionWorkspace(in.Project)
		if err != nil {
			return err
		}
	}
	now := time.Now().UTC()
	session, err := store.GetSession(ctx, sessionID)
	if domain.IsCode(err, domain.CodeNotFound) {
		session = storage.Session{ID: sessionID, WorkspacePath: root, CreatedAt: now, UpdatedAt: now}
		err = store.CreateSession(ctx, session)
	}
	if err != nil {
		return err
	}
	if session.WorkspacePath != root {
		return domain.E(domain.CodeConflict, "目标项目已改变")
	}
	body := runRequest{Message: in.Goal}
	if local != nil {
		body.ApprovalMode = local.ApprovalMode
		body.ModelID = local.ModelID
		body.ReasoningEffort = local.ReasoningEffort
	}
	message, opts, err := s.prepareRunRequest(ctx, sessionID, body)
	if err != nil {
		return err
	}
	opts.ReservedRunID = runID
	ex, err := s.Manager.StartMessage(ctx, sessionID, message, opts)
	if err != nil {
		return err
	}
	s.watchJob(ex)
	return nil
}

func (s *Server) watchJob(ex *agent.Execution) {
	go func() {
		<-ex.Done()
		s.Notify(ex.Run.ID)
	}()
}

func (s *Server) jobResult(ctx context.Context, key string) (jobResult, error) {
	run, err := s.Manager.Store.GetRun(ctx, "run_"+key)
	if err != nil {
		return jobResult{}, err
	}
	out := jobResult{Status: run.Status, Text: run.FinalAnswer}
	if run.Error != nil {
		out.Text = security.Redact(run.Error.Message)
	}
	if run.Status == domain.RunWaiting {
		info, err := s.Manager.WaitInfo(ctx, run)
		if err != nil {
			return out, err
		}
		out.Question = info.Question
		if inv := info.PendingInvocation; inv != nil {
			out.Approval = s.jobApproval(key, inv)
		} else if out.Question == "" {
			out.Text = "请在执行主机查看等待事项 · " + string(run.WaitReason)
		}
	}
	entries, err := s.Manager.Store.BotFeed(ctx, run.SessionID)
	if err != nil {
		return out, err
	}
	for _, item := range entries {
		if item.RunID == run.ID && item.File != nil && item.File.State == "ready" {
			out.Files = append(out.Files, jobFile{item.ID, item.File.Name, item.File.Size, item.Digest})
		}
	}
	return out, nil
}

// Cards are refreshed on the next poll. A decision is valid only for the
// displayed host job, invocation, arguments and current 15-minute window.
func (s *Server) jobApproval(key string, inv *agent.PendingInvocation) *storage.BotApproval {
	window := s.taskNow().Unix() / 900
	details := strings.TrimSpace(strings.Join(inv.Warnings, "\n") + "\n" + inv.Reason + "\n" + string(inv.Arguments))
	id := jobKey(key, fmt.Sprintf("%d\x00%s\x00%s\x00%s", window, inv.InvocationID, inv.Tool, details))
	return &storage.BotApproval{ID: id, Operation: inv.Tool, Details: security.Redact(details)}
}

func (s *Server) delegationAction(w http.ResponseWriter, r *http.Request) {
	key, err := s.delegationKey(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	var action jobAction
	if err = decode(r, &action); err != nil {
		writeErr(w, err)
		return
	}
	if action.Action == "approve" || action.Action == "deny" {
		if !s.ValidApprovalToken(r.Header.Get("X-Approval-Token")) {
			writeErr(w, domain.E(domain.CodeAuthDenied, "请验证执行机审批权限"))
			return
		}
	}
	if err = s.applyJobAction(r.Context(), key, action); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) applyJobAction(ctx context.Context, key string, in jobAction) error {
	runID := "run_" + key
	switch in.Action {
	case "cancel":
		s.bot.accept.Lock()
		defer s.bot.accept.Unlock()
		if _, err := s.Manager.Store.GetRun(ctx, runID); domain.IsCode(err, domain.CodeNotFound) {
			return s.Manager.Store.SaveBotSetting(ctx, "accepted:"+key, []byte("cancelled"))
		}
		_, err := s.Manager.Cancel(ctx, runID)
		return err
	case "append":
		_, err := s.Manager.SubmitFollowUp(ctx, storage.FollowUp{ID: domain.NewID("fu_"), Mode: "steer", Content: in.Text, SessionID: "ses_job_" + key, RunID: runID})
		return err
	case "answer", "approve", "deny":
		run, err := s.Manager.Store.GetRun(ctx, runID)
		if err != nil {
			return err
		}
		if run.Status != domain.RunWaiting {
			return domain.E(domain.CodeConflict, "任务已继续，请刷新")
		}
		var input agent.ResumeInput
		if in.Action == "answer" {
			if run.WaitReason != domain.WaitUser {
				return domain.E(domain.CodeConflict, "当前任务没有等待回答")
			}
			input.Answer = strings.TrimSpace(in.Text)
		} else {
			info, err := s.Manager.WaitInfo(ctx, run)
			if err != nil {
				return err
			}
			inv := info.PendingInvocation
			if run.WaitReason != domain.WaitApproval || inv == nil || s.jobApproval(key, inv).ID != in.ApprovalID {
				return domain.E(domain.CodeConflict, "审批已过期或操作已更改，请刷新")
			}
			input.Decision = in.Action
			input.ExpectedInvocation = inv.InvocationID
		}
		ex, err := s.Manager.StartResume(ctx, runID, input)
		if err != nil {
			return err
		}
		s.watchJob(ex)
		return nil
	default:
		return domain.E(domain.CodeInvalidArgument, "不支持的任务操作")
	}
}

func (s *Server) botRequest(ctx context.Context, endpoint, token, approval string, body, out any) error {
	method := http.MethodGet
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if approval != "" {
		req.Header.Set("X-Approval-Token", approval)
	}
	resp, err := s.bot.client.Do(req)
	if err != nil {
		return domain.E(domain.CodeToolError, "执行机暂时无法连接")
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
		if out == nil {
			return nil
		}
		return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out)
	case http.StatusUnauthorized, http.StatusForbidden:
		return domain.E(domain.CodeAuthDenied, "执行机拒绝授权，请核对凭据")
	case http.StatusNotFound:
		return domain.E(domain.CodeNotFound, "执行机未找到关联任务")
	case http.StatusConflict:
		return domain.E(domain.CodeConflict, "执行机状态已变更，请核实")
	case http.StatusBadRequest:
		return domain.E(domain.CodeInvalidArgument, "执行机拒绝了任务参数，请检查设备设置")
	default:
		return domain.E(domain.CodeToolError, fmt.Sprintf("执行机响应异常（%d）", resp.StatusCode))
	}
}
