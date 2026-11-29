package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

var (
	githubRepoName   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9_.-]{1,100}$`)
	githubBranchName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._/-]{0,180}$`)
	githubFullSHA    = regexp.MustCompile(`^[0-9a-f]{40}$`)
	githubLastPage   = regexp.MustCompile(`[?&]page=([0-9]+)[^>]*>; rel="last"`)
)

func validGitHubRepo(s string) bool {
	_, name, _ := strings.Cut(s, "/")
	return githubRepoName.MatchString(s) && name != "." && name != ".."
}
func validGitHubBranch(s string) bool {
	if !githubBranchName.MatchString(s) || strings.Contains(s, "..") || strings.HasSuffix(s, ".") {
		return false
	}
	for _, part := range strings.Split(s, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return true
}

// GitHubClient exchanges user-selected Issue and pull request metadata only with api.github.com.
type GitHubClient struct {
	token string
	// Tests replace the transport, never the API host.
	httpClient *http.Client
}

func NewGitHubClient(token string) *GitHubClient {
	return &GitHubClient{token: token, httpClient: &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func (c *GitHubClient) canPublish() bool { return c.token != "" }

type githubResponseError struct{ status int }

func (e githubResponseError) Error() string { return fmt.Sprintf("GitHub HTTP %d", e.status) }

// A 4xx response is a known rejection. Do not retry an ambiguous remote write.
func definiteGitHubRejection(err error) bool {
	var e githubResponseError
	return errors.As(err, &e) && e.status >= 400 && e.status < 500 && e.status != 408
}

func (c *GitHubClient) request(ctx context.Context, repo, path string, body, out any) (http.Header, error) {
	if !validGitHubRepo(repo) {
		return nil, domain.E(domain.CodeInvalidArgument, "仓库格式应为 owner/repo")
	}
	method := http.MethodGet
	var payload io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		payload = bytes.NewReader(data)
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, "https://api.github.com/repos/"+repo+path, payload)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, errors.New("GitHub 连接失败")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, githubResponseError{resp.StatusCode}
	}
	const maxBytes = 4 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil || len(data) > maxBytes {
		return nil, errors.New("GitHub 响应无法读取")
	}
	if err = json.Unmarshal(data, out); err != nil {
		return nil, errors.New("GitHub 响应格式无效")
	}
	return resp.Header, nil
}

type githubIssue struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	State string `json:"state"`
}

func (c *GitHubClient) issue(ctx context.Context, repo string, number int) (githubIssue, error) {
	var raw struct {
		githubIssue
		Number      int
		PullRequest json.RawMessage `json:"pull_request"`
	}
	_, err := c.request(ctx, repo, "/issues/"+strconv.Itoa(number), nil, &raw)
	if err == nil && (number < 1 || raw.Number != number || len(raw.PullRequest) > 0) {
		err = errors.New("请选择 Issue 编号")
	}
	return raw.githubIssue, err
}

type githubCheck struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
}
type githubReview struct {
	State string `json:"state"`
	User  struct {
		Login string `json:"login"`
	} `json:"user"`
}
type githubPull struct {
	State              string         `json:"state"`
	Title              string         `json:"title"`
	Merged             bool           `json:"merged"`
	Draft              bool           `json:"draft"`
	Checks             []githubCheck  `json:"checks"`
	CheckCount         int            `json:"check_count"`
	Reviews            []githubReview `json:"reviews"`
	ChecksUnavailable  bool           `json:"checks_unavailable"`
	ReviewsUnavailable bool           `json:"reviews_unavailable"`
}

func (c *GitHubClient) pull(ctx context.Context, repo string, pr int) (githubPull, error) {
	path := "/pulls/" + strconv.Itoa(pr)
	var raw struct {
		State         string
		Title         string
		Merged, Draft bool
		Number        int
		Head          struct{ SHA string }
	}
	_, err := c.request(ctx, repo, path, nil, &raw)
	if err != nil {
		return githubPull{}, err
	}
	if raw.Number != pr || !githubFullSHA.MatchString(raw.Head.SHA) {
		return githubPull{}, errors.New("PR 元数据无法验证")
	}
	p := githubPull{State: raw.State, Title: raw.Title, Merged: raw.Merged, Draft: raw.Draft, Checks: []githubCheck{}, Reviews: []githubReview{}}
	var checks struct {
		Rows  []githubCheck `json:"check_runs"`
		Total int           `json:"total_count"`
	}
	if _, err = c.request(ctx, repo, "/commits/"+raw.Head.SHA+"/check-runs?per_page=30", nil, &checks); err != nil {
		p.ChecksUnavailable = true
	} else {
		if checks.Rows != nil {
			p.Checks = checks.Rows
		}
		p.CheckCount = checks.Total
	}
	// GitHub returns reviews oldest first. Use only the numeric last page
	// from its Link header, keeping the request on this repository and host.
	path += "/reviews?per_page=30"
	headers, err := c.request(ctx, repo, path, nil, &p.Reviews)
	if err == nil {
		if match := githubLastPage.FindStringSubmatch(headers.Get("Link")); len(match) == 2 {
			_, err = c.request(ctx, repo, path+"&page="+match[1], nil, &p.Reviews)
		}
	}
	p.ReviewsUnavailable = err != nil
	return p, nil
}

func (c *GitHubClient) publish(ctx context.Context, repo, base, head, title string, issue int) (int, error) {
	if !c.canPublish() || !validGitHubBranch(base) || !validGitHubBranch(head) || head == base || title == "" || issue <= 0 {
		return 0, domain.E(domain.CodeInvalidArgument, "请确认仓库、分支与标题")
	}
	// POST /repos/{owner}/{repo}/pulls. Only publish an explicitly approved
	// draft against an existing same-repository branch. Never push or merge.
	body := map[string]any{"title": title, "base": base, "head": head, "draft": true, "body": fmt.Sprintf("Refs #%d", issue)}
	var raw struct{ Number int }
	_, err := c.request(ctx, repo, "/pulls", body, &raw)
	if err == nil && raw.Number <= 0 {
		err = errors.New("GitHub 未返回 PR 编号")
	}
	return raw.Number, err
}
