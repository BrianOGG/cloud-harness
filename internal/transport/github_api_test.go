package transport

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func githubFixtureResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func TestPublicReadsNeverSendCredentialsOrFollowProviderURLs(t *testing.T) {
	client := NewGitHubClient("")
	reads := 0
	client.httpClient.Transport = githubFixture(func(r *http.Request) (*http.Response, error) {
		reads++
		if r.Header.Get("Authorization") != "" || r.URL.Host != "api.github.com" || r.Method != "GET" {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL)
		}
		switch r.URL.Path {
		case "/repos/team/repo/issues/12":
			redirect := githubFixtureResponse(301, "")
			redirect.Header.Set("Location", "https://another.invalid/private")
			return redirect, nil
		case "/repos/team/repo/issues/13":
			return githubFixtureResponse(200, `{"number":13,"title":"PR","pull_request":{}}`), nil
		default:
			t.Fatal(r.URL.Path)
		}
		return nil, nil
	})
	if client.canPublish() {
		t.Fatal("missing credential permits publishing")
	}
	for _, repo := range []string{"../repo", "team/..", "https://other.invalid/repo", "team/a%2Fb", "team/repo?x"} {
		if _, err := client.issue(t.Context(), repo, 12); err == nil {
			t.Fatal("accepted", repo)
		}
	}
	if _, err := client.publish(t.Context(), "team/repo", "dev", "head", "title", 12); err == nil {
		t.Fatal("anonymous publish")
	}
	for _, num := range []int{12, 13} {
		if _, err := client.issue(t.Context(), "team/repo", num); err == nil {
			t.Fatal("accepted", num)
		}
	}
	if reads != 2 {
		t.Fatalf("outbound reads = %d", reads)
	}
}

func TestPublicationUnknownOutcomeAnddefiniteGitHubRejection(t *testing.T) {
	client := NewGitHubClient("fixture")
	publish := func(ctx context.Context) error {
		_, err := client.publish(ctx, "team/repo", "dev", "docs", "Title", 12)
		return err
	}
	for _, status := range []int{422, 403, 503, 408} {
		client.httpClient.Transport = githubFixture(func(*http.Request) (*http.Response, error) {
			return githubFixtureResponse(status, "private diagnostics"), nil
		})
		err := publish(t.Context())
		if err == nil || strings.Contains(err.Error(), "private") || definiteGitHubRejection(err) != (status == 422 || status == 403) {
			t.Fatal(status, err)
		}
	}
	client.httpClient.Transport = githubFixture(func(*http.Request) (*http.Response, error) { return nil, errors.New("private diagnostics") })
	if err := publish(t.Context()); err == nil || definiteGitHubRejection(err) || strings.Contains(err.Error(), "private") {
		t.Fatal(err)
	}
}
