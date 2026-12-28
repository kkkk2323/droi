package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

type fakeGitProviders struct {
	got GitPullRequestsRequest
}

func (f *fakeGitProviders) PullRequests(_ context.Context, req GitPullRequestsRequest) (GitPullRequestsResponse, error) {
	f.got = req
	return GitPullRequestsResponse{Snapshots: []GitPRSnapshot{{
		Provider: "codeup", Host: "codeup.aliyun.com", Repo: "org/repo", Number: 7,
		URL: "https://codeup.aliyun.com/org/repo/change/7", Title: "Fix", State: "open",
		Checks: "pass", Review: "approved", Conflict: "clean", FetchedAt: "2026-01-02T03:04:05Z",
	}}}, nil
}

func TestGitPullRequestsEndpointAnswersSnapshotsWithoutToken(t *testing.T) {
	fp := &fakeGitProviders{}
	opts := baseOptions(nil)
	opts.GitProviders = fp
	g := startGateway(t, opts)
	c, err := NewClient(daemonURL(g.URL(), testToken))
	if err != nil {
		t.Fatal(err)
	}
	out, err := c.GitPullRequests(context.Background(), GitPullRequestsRequest{Queries: []GitPRQuery{{Provider: "codeup", URL: "https://codeup.aliyun.com/org/repo/change/7"}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(fp.got.Queries) != 1 || fp.got.Queries[0].URL == "" {
		t.Fatalf("queries = %+v", fp.got.Queries)
	}
	if len(out.Snapshots) != 1 || out.Snapshots[0].State != "open" || out.Snapshots[0].Number != 7 || out.Snapshots[0].Checks != "pass" {
		t.Fatalf("snapshots = %+v", out.Snapshots)
	}
	raw, _ := json.Marshal(out)
	if strings.Contains(string(raw), "token") {
		t.Fatalf("response mentions a token: %s", raw)
	}

	// Without a token the endpoint refuses; a GET is not allowed.
	req, _ := http.NewRequest(http.MethodPost, g.URL()+GitPullRequestsPath, strings.NewReader(`{"queries":[]}`))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no token status = %d", resp.StatusCode)
	}
	req, _ = http.NewRequest(http.MethodGet, g.URL()+GitPullRequestsPath+"?"+TokenQuery+"="+testToken, nil)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d", resp.StatusCode)
	}
}
