package gateway

import (
	"context"
	"net/http"
	"net/url"
)

// GitPullRequestsPath answers read-only pull request lookups on the Host.
// The request names queries, never a token; the answer carries snapshots
// with unknown fields left empty.
const GitPullRequestsPath = "/git/pull-requests"

const (
	maxGitPRBody    = 256 << 10
	maxGitPRQueries = 200
)

// GitPRQuery asks for one pull request by URL or branch.
type GitPRQuery struct {
	Provider string `json:"provider,omitempty"`
	URL      string `json:"url,omitempty"`
	Host     string `json:"host,omitempty"`
	Repo     string `json:"repo,omitempty"`
	Branch   string `json:"branch,omitempty"`
	Number   int    `json:"number,omitempty"`
}

// GitPRSnapshot is a pull request's normalized state. Empty fields are
// unknown; Reason says why a lookup has no state.
type GitPRSnapshot struct {
	Provider           string `json:"provider,omitempty"`
	Host               string `json:"host,omitempty"`
	Repo               string `json:"repo,omitempty"`
	URL                string `json:"url,omitempty"`
	Title              string `json:"title,omitempty"`
	State              string `json:"state,omitempty"`
	Number             int    `json:"number,omitempty"`
	Branch             string `json:"branch,omitempty"`
	BaseBranch         string `json:"baseBranch,omitempty"`
	Checks             string `json:"checks,omitempty"`
	Review             string `json:"review,omitempty"`
	Conflict           string `json:"conflict,omitempty"`
	UnresolvedComments *int   `json:"unresolvedComments,omitempty"`
	Reason             string `json:"reason,omitempty"`
	FetchedAt          string `json:"fetchedAt,omitempty"`
	Stale              bool   `json:"stale,omitempty"`
}

// GitPullRequestsRequest is a batch of lookups.
type GitPullRequestsRequest struct {
	Queries []GitPRQuery `json:"queries"`
}

// GitPullRequestsResponse is the snapshots in the request's order.
type GitPullRequestsResponse struct {
	Snapshots []GitPRSnapshot `json:"snapshots"`
}

// GitProviders answers GitPullRequestsPath. Errors become 500.
type GitProviders interface {
	PullRequests(ctx context.Context, req GitPullRequestsRequest) (GitPullRequestsResponse, error)
}

func (g *Gateway) answerGitPullRequests(w http.ResponseWriter, r *http.Request, q url.Values) (int, any) {
	if g.classify(q.Get(TokenQuery)) == "" {
		return http.StatusUnauthorized, nil
	}
	if r.Method != http.MethodPost {
		return http.StatusMethodNotAllowed, nil
	}
	gp := g.opts.GitProviders
	if gp == nil {
		return http.StatusNotFound, nil
	}
	var in GitPullRequestsRequest
	if status, err := readJSON(w, r, &in, maxGitPRBody); err != nil {
		return status, errorBody{Error: err.Error()}
	}
	if len(in.Queries) > maxGitPRQueries {
		return http.StatusBadRequest, errorBody{Error: "too many pull request queries"}
	}
	ctx, cancel := context.WithTimeout(r.Context(), workstreamTimeout)
	defer cancel()
	out, err := gp.PullRequests(ctx, in)
	if err != nil {
		return http.StatusInternalServerError, errorBody{Error: err.Error()}
	}
	if out.Snapshots == nil {
		out.Snapshots = []GitPRSnapshot{}
	}
	return http.StatusOK, out
}

// GitPullRequests asks the Host's Gateway to look up pull requests on its
// computer. Tokens never cross this call.
func (c *Client) GitPullRequests(ctx context.Context, req GitPullRequestsRequest) (GitPullRequestsResponse, error) {
	var out GitPullRequestsResponse
	err := c.workstreamCall(ctx, requestTimeout+workstreamTimeout, maxGitPRBody, http.MethodPost, GitPullRequestsPath, nil, req, &out)
	return out, err
}
