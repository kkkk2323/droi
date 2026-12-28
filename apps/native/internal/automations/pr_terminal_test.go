package automations

import (
	"fmt"
	"net/http"
	"testing"
)

func TestParsePRTerminalEventGitHub(t *testing.T) {
	h := http.Header{}
	h.Set("X-GitHub-Event", "pull_request")
	body := []byte(`{"action":"closed","number":42,"pull_request":{"number":42,"title":"Fix the race","html_url":"https://github.com/acme/pay/pull/42","merged":true,"head":{"ref":"fix/race"}},"repository":{"full_name":"acme/pay","name":"pay"}}`)
	ev, ok, err := ParsePRTerminalEvent(WebhookProviderGitHub, h, body)
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if ev.State != "merged" || ev.Number != 42 || ev.Repo != "acme/pay" || ev.SourceBranch != "fix/race" || ev.URL == "" {
		t.Fatalf("event = %+v", ev)
	}
	closed := []byte(`{"action":"closed","number":42,"pull_request":{"number":42,"merged":false},"repository":{"full_name":"acme/pay"}}`)
	ev, ok, err = ParsePRTerminalEvent(WebhookProviderGitHub, h, closed)
	if err != nil || !ok || ev.State != "closed" {
		t.Fatalf("closed = %+v ok=%v err=%v", ev, ok, err)
	}
	reopened := []byte(`{"action":"reopened","number":42,"pull_request":{"number":42},"repository":{"full_name":"acme/pay"}}`)
	ev, ok, err = ParsePRTerminalEvent(WebhookProviderGitHub, h, reopened)
	if err != nil || !ok || ev.State != "open" {
		t.Fatalf("reopened = %+v ok=%v err=%v", ev, ok, err)
	}
	// Other actions are not terminal events.
	if _, ok, _ := ParsePRTerminalEvent(WebhookProviderGitHub, h, []byte(`{"action":"synchronize","pull_request":{"number":1},"repository":{"full_name":"a/b"}}`)); ok {
		t.Fatal("synchronize parsed as terminal")
	}
}

func TestParsePRTerminalEventCodeup(t *testing.T) {
	h := http.Header{}
	h.Set("Codeup-Event", "Merge Request Hook")
	base := `{"object_kind":"merge_request","repository":{"name":"droi"},"object_attributes":{"action":"%s","state":"%s","local_id":247,"project_id":609042,"title":"Fix [x](https://evil.example)","source_branch":"feat/review","url":"https://codeup.aliyun.com/org/droi/change/247"}}`
	for _, tc := range []struct {
		action, state, want string
	}{
		{"merge", "merged", "merged"},
		{"close", "closed", "closed"},
		{"reopen", "opened", "open"},
		{"", "merged", "merged"},
		{"update", "opened", ""},
	} {
		body := []byte(fmt.Sprintf(base, tc.action, tc.state))
		ev, ok, err := ParsePRTerminalEvent(WebhookProviderCodeup, h, body)
		if err != nil {
			t.Fatalf("%s: %v", tc.action, err)
		}
		if tc.want == "" {
			if ok {
				t.Fatalf("%s/%s parsed as terminal: %+v", tc.action, tc.state, ev)
			}
			continue
		}
		if !ok || ev.State != tc.want || ev.Number != 247 || ev.Repo != "609042" || ev.RepoName != "droi" || ev.SourceBranch != "feat/review" {
			t.Fatalf("%s/%s: ok=%v ev=%+v", tc.action, tc.state, ok, ev)
		}
	}
}
