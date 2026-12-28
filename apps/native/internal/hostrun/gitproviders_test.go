package hostrun

import (
	"testing"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/internal/gitprovider"
)

func TestTargetMatchesTerminalEvent(t *testing.T) {
	target := gitprovider.PollTarget{
		WorkstreamID: "ws-1", OrchestratorID: "orch-1",
		URLs: []string{"https://codeup.aliyun.com/org/repo/change/7"},
		Branches: []gitprovider.BranchQuery{
			{Provider: gitprovider.GitHub, Host: "github.com", Repo: "acme/pay", Branch: "fix/race"},
			{Provider: gitprovider.Codeup, Host: "codeup.aliyun.com", Repo: "org/droi", Branch: "feat/review"},
		},
	}
	target.URLs = []string{"https://codeup.aliyun.com/org/repo/change/7"}
	gh := gitprovider.Ref{Provider: gitprovider.GitHub, Host: "github.com", Repo: "acme/pay", Number: 42}
	if !targetMatchesTerminal(target, gh, automations.PRTerminalEvent{Platform: "github", Repo: "acme/pay", SourceBranch: "fix/race", Number: 42}) {
		t.Fatal("GitHub branch event did not match")
	}
	if targetMatchesTerminal(target, gh, automations.PRTerminalEvent{Platform: "github", Repo: "acme/other", SourceBranch: "fix/race", Number: 42}) {
		t.Fatal("other GitHub repo matched")
	}
	cu := gitprovider.Ref{Provider: gitprovider.Codeup, Host: "codeup.aliyun.com", Repo: "org/repo", Number: 7}
	if !targetMatchesTerminal(target, cu, automations.PRTerminalEvent{Platform: "codeup", Repo: "609042", Number: 7}) {
		t.Fatal("Codeup URL event did not match")
	}
	if !targetMatchesTerminal(target, gitprovider.Ref{Provider: gitprovider.Codeup, Repo: "609042", Number: 9}, automations.PRTerminalEvent{Platform: "codeup", Repo: "609042", RepoName: "droi", SourceBranch: "feat/review", Number: 9}) {
		t.Fatal("Codeup branch/name event did not match")
	}
	other := cu
	other.Number = 8
	if targetMatchesTerminal(target, other, automations.PRTerminalEvent{Platform: "codeup", Repo: "609042", Number: 8}) {
		t.Fatal("different Codeup number matched")
	}
}

func TestMapDaemonReason(t *testing.T) {
	for raw, want := range map[string]gitprovider.Reason{
		"not_authenticated":  gitprovider.ReasonAuthFailed,
		"forbidden":          gitprovider.ReasonForbidden,
		"not_found":          gitprovider.ReasonNotFound,
		"rate_limited":       gitprovider.ReasonRateLimited,
		"timeout":            gitprovider.ReasonTimeout,
		"unsupported_remote": gitprovider.ReasonUnsupportedRemote,
		"lookup_failed":      gitprovider.ReasonLookupFailed,
	} {
		if got := mapDaemonReason(raw); got != want {
			t.Errorf("mapDaemonReason(%q) = %q, want %q", raw, got, want)
		}
	}
}
