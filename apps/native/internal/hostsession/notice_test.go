package hostsession

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
)

func TestNoticeAndBriefWriteWithoutStartingATurn(t *testing.T) {
	d := fakedaemon.Start(t, fakedaemon.Scenario{
		Sessions: []fakedaemon.SessionSpec{{Title: "Workstream", Cwd: repo}},
		Turn:     &fakedaemon.Turn{Kind: "reply", Deltas: []string{"reply"}},
	})
	r, seen := start(t, d, "")
	ctx := testContext(t)
	id := d.Sessions[0].SessionID
	notice := "<droi-pr-notice>{\"provider\":\"codeup\",\"number\":7,\"title\":\"Fix\",\"state\":\"merged\",\"url\":\"https://codeup.aliyun.com/org/repo/change/7\"}</droi-pr-notice>\nPR !7 merged: Fix"
	if err := r.Notice(ctx, id, notice); err != nil {
		t.Fatal(err)
	}
	if err := r.Brief(ctx, id, "A pull request linked to this Workstream was merged."); err != nil {
		t.Fatal(err)
	}
	if _, err := d.WaitForRequest("daemon.add_user_message", 2); err != nil {
		t.Fatal(err)
	}
	reqs, err := d.Requests()
	if err != nil {
		t.Fatal(err)
	}
	var adds []struct {
		Text          string `json:"text"`
		Role          string `json:"role"`
		Visibility    string `json:"visibility"`
		SkipAgentLoop bool   `json:"skipAgentLoop"`
	}
	for _, q := range reqs {
		if q.Method != "daemon.add_user_message" {
			continue
		}
		var p struct {
			Text          string `json:"text"`
			Role          string `json:"role"`
			Visibility    string `json:"visibility"`
			SkipAgentLoop bool   `json:"skipAgentLoop"`
		}
		if err := json.Unmarshal(q.Params, &p); err != nil {
			t.Fatal(err)
		}
		adds = append(adds, p)
	}
	if len(adds) != 2 {
		t.Fatalf("adds = %+v", adds)
	}
	if adds[0].Role != "system" || adds[0].Visibility != "user_only" || !adds[0].SkipAgentLoop || !strings.Contains(adds[0].Text, "droi-pr-notice") {
		t.Fatalf("notice params = %+v", adds[0])
	}
	if adds[1].Visibility != "llm_only" || !adds[1].SkipAgentLoop || !strings.Contains(adds[1].Text, "system-reminder") {
		t.Fatalf("brief params = %+v", adds[1])
	}
	if n := seen.count(isTurnEnd); n != 0 {
		t.Fatalf("notice started %d turns", n)
	}
}
