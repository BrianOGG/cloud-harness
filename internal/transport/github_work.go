package transport

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/BrianOGG/cloud-harness/internal/domain"

	"github.com/BrianOGG/cloud-harness/internal/storage"
)

func (s *Server) gitHubRoutes(mux *http.ServeMux) {
	const path = "/v1/tasks/github"
	mux.HandleFunc("GET "+path+"/issue", s.previewIssue)
	mux.HandleFunc("GET "+path+"/work", s.listOrImportWork)
	mux.HandleFunc("POST "+path+"/work", s.listOrImportWork)
	mux.HandleFunc("POST "+path+"/work/{id}/run", s.reviewedWorkRun)
	mux.HandleFunc("POST "+path+"/work/{id}/publish", s.publishWork)
	mux.HandleFunc("PUT "+path+"/work/{id}/pr", s.linkPull)
	mux.HandleFunc("GET "+path+"/work/{id}/pr", s.workPull)
}

func (s *Server) githubClient() *GitHubClient {
	if s.GitHub != nil {
		return s.GitHub
	}
	return NewGitHubClient("")
}

type workStore struct {
	storage.GitHubWorkStore
	scope string
}

func (s *Server) workStore(w http.ResponseWriter) (workStore, bool) {
	scope, err := s.taskScope()
	if err != nil {
		writeErr(w, err)
		return workStore{}, false
	}
	db, ok := s.Manager.Store.(storage.GitHubWorkStore)
	if !ok {
		writeErr(w, domain.E("unavailable", "工作请求存储不可用"))
		return workStore{}, false
	}
	w.Header().Set("Cache-Control", "no-store")
	return workStore{db, scope}, true
}
func invalid(w http.ResponseWriter, msg string) {
	writeErr(w, domain.E(domain.CodeInvalidArgument, msg))
}
func (s *Server) previewIssue(w http.ResponseWriter, r *http.Request) {
	repo := r.URL.Query().Get("repo")
	issue, err := strconv.Atoi(r.URL.Query().Get("issue"))
	if !validGitHubRepo(repo) || err != nil || issue <= 0 {
		invalid(w, "请输入仓库与 Issue 编号")
		return
	}
	p, err := s.githubClient().issue(r.Context(), repo, issue)
	if err != nil {
		invalid(w, "无法读取此 Issue，请在 GitHub 核对权限与编号，或手动关联")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, p)
}

func (s *Server) listOrImportWork(w http.ResponseWriter, r *http.Request) {
	db, ok := s.workStore(w)
	if !ok {
		return
	}
	if r.Method == "GET" {
		list, err := db.ListGitHubWork(r.Context(), db.scope)
		if err != nil {
			writeErr(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"items": list, "can_publish": s.githubClient().canPublish()})
		return
	}
	var b struct {
		Repo  string `json:"repo"`
		Issue int    `json:"issue"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, err)
		return
	}
	repo := strings.ToLower(strings.TrimSpace(b.Repo))
	if !validGitHubRepo(repo) || b.Issue <= 0 {
		invalid(w, "请输入仓库与 Issue 编号")
		return
	}
	item, err := db.ImportGitHubWork(r.Context(), db.scope, repo, b.Issue)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 201, item)
}

func (s *Server) reviewedWorkRun(w http.ResponseWriter, r *http.Request) {
	db, ok := s.workStore(w)
	if !ok {
		return
	}
	var b struct {
		Approved bool   `json:"approved"`
		Message  string `json:"message"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, err)
		return
	}
	b.Message = strings.TrimSpace(b.Message)
	if !b.Approved || b.Message == "" || utf8.RuneCountInString(b.Message) > 4000 {
		invalid(w, "请输入并确认工作要求（最多 4000 字）")
		return
	}
	ctx := r.Context()
	item, err := db.ClaimGitHubWork(ctx, db.scope, r.PathValue("id"), s.taskNow())
	if err != nil {
		writeErr(w, err)
		return
	}
	// Titles, bodies, review comments and URLs never enter the prompt.
	if err = s.Manager.IsolateTaskSession(ctx, item.SessionID); err == nil {
		err = s.startTask(ctx, item.SessionID, item.RunID, runRequest{Message: b.Message})
	}
	if err != nil {
		if cleanup := db.ReleaseGitHubWork(context.WithoutCancel(ctx), db.scope, item.ID, item.RunID); cleanup != nil {
			writeErr(w, cleanup)
			return
		}
		writeErr(w, err)
		return
	}
	writeJSON(w, 201, item)
}

func (s *Server) publishWork(w http.ResponseWriter, r *http.Request) {
	db, ok := s.workStore(w)
	if !ok {
		return
	}
	var b struct {
		Approved bool   `json:"approved"`
		Base     string `json:"base"`
		Head     string `json:"head"`
		Title    string `json:"title"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, err)
		return
	}
	b.Title = strings.TrimSpace(b.Title)
	if !b.Approved || !validGitHubBranch(b.Base) || !validGitHubBranch(b.Head) || b.Base == b.Head || b.Title == "" || utf8.RuneCountInString(b.Title) > 200 {
		invalid(w, "请确认 PR 标题、来源分支和目标分支")
		return
	}
	client := s.githubClient()
	if !client.canPublish() {
		invalid(w, "未配置 GitHub 凭据，请手动发布并关联 PR")
		return
	}
	ctx := r.Context()
	item, err := db.GetGitHubWork(ctx, db.scope, r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	if err = db.ClaimPublication(ctx, db.scope, item.ID); err != nil {
		writeErr(w, err)
		return
	}
	pr, err := client.publish(ctx, item.Repo, b.Base, b.Head, b.Title, item.Issue)
	persist := context.WithoutCancel(ctx)
	if err != nil {
		if definiteGitHubRejection(err) {
			if err = db.SetWorkPR(persist, db.scope, item.ID, 0); err != nil {
				writeErr(w, err)
				return
			}
			invalid(w, "GitHub 拒绝发布，请检查权限、分支与现有 PR")
		} else {
			writeErr(w, domain.E(domain.CodeConflict, "发布结果待核对。请在 GitHub 查看并关联已有 PR"))
		}
		return
	}
	if err = db.SetWorkPR(persist, db.scope, item.ID, pr); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 201, map[string]int{"pr": pr})
}

func (s *Server) linkPull(w http.ResponseWriter, r *http.Request) {
	db, ok := s.workStore(w)
	if !ok {
		return
	}
	var b struct {
		PR       int `json:"pr"`
		Previous int `json:"previous_pr"`
	}
	if err := decode(r, &b); err != nil {
		writeErr(w, err)
		return
	}
	if b.PR <= 0 {
		invalid(w, "请输入当前仓库的 PR 编号")
		return
	}
	if err := db.LinkWorkPR(r.Context(), db.scope, r.PathValue("id"), b.PR, b.Previous); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) workPull(w http.ResponseWriter, r *http.Request) {
	db, ok := s.workStore(w)
	if !ok {
		return
	}
	item, err := db.GetGitHubWork(r.Context(), db.scope, r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	if item.PR <= 0 {
		invalid(w, "请先关联 PR")
		return
	}
	p, err := s.githubClient().pull(r.Context(), item.Repo, item.PR)
	if err != nil {
		invalid(w, "无法读取 PR，请在 GitHub 核对编号或查看详情")
		return
	}
	writeJSON(w, 200, p)
}
