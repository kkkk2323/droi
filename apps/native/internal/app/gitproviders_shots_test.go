package app

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/internal/gitprovider"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/host"
	"github.com/kkkk2323/droi/apps/native/pkg/transcript"
)

func gitShot(t *testing.T) {
	t.Helper()
	if os.Getenv("DROI_GIT_SHOTS") == "" {
		t.Skip("set DROI_GIT_SHOTS=1 and DROI_NATIVE_SHOTS to write Git provider screenshots")
	}
}

func prShotsScenario() (fakedaemon.Scenario, *fakeWorkstreams, *fakeGitProviders, []string) {
	w := paymentWorkstream()
	codeupOpen := "https://codeup.aliyun.com/org123/team/repo/change/128"
	codeupOff := "https://codeup.aliyun.com/org123/team/repo/change/9"
	codeupFail := "https://codeup.aliyun.com/org123/team/repo/change/10"
	gitlabURL := "https://gitlab.com/team/repo/-/merge_requests/42"
	corpURL := "https://git.corp.example/team/repo/pull/9"
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{w},
		tasks: []gateway.WorkstreamTask{{
			ID: "TASK-4", Title: "PRs", Status: "in_review",
			Links: []gateway.WorkstreamTaskLink{
				{Type: "pr_url", Value: codeupOpen, Label: "!128"},
				{Type: "pr_url", Value: gitlabURL, Label: "!42"},
				{Type: "pr_url", Value: codeupOff, Label: "!9"},
				{Type: "pr_url", Value: codeupFail, Label: "!10"},
				{Type: "pr_url", Value: corpURL, Label: "corp"},
			},
		}},
	}
	fgp := &fakeGitProviders{snaps: map[string]gateway.GitPRSnapshot{
		codeupOpen: {
			Provider: "codeup", Host: "codeup.aliyun.com", Repo: "org123/team/repo",
			Number: 128, URL: codeupOpen, Title: "Add Codeup pull request panel", State: "open",
			Checks: "pass", Review: "approved", Conflict: "clean",
		},
		codeupOff: {
			Provider: "codeup", Host: "codeup.aliyun.com", Repo: "org123/team/repo",
			Number: 9, URL: codeupOff, State: "unavailable", Reason: "not_connected",
		},
		codeupFail: {
			Provider: "codeup", Host: "codeup.aliyun.com", Repo: "org123/team/repo",
			Number: 10, URL: codeupFail, State: "unavailable", Reason: "lookup_failed",
		},
	}}
	return workstreamsScenario(), fake, fgp, []string{gitlabURL}
}

func installPRShotsResolve(h *harness, gitlabURL string) {
	h.a.workstreams.resolvePRs = func(_ context.Context, p protocol.ResolvePullRequestStatusesParams) (*protocol.ResolvePullRequestStatusesResult, error) {
		var statuses []protocol.DaemonPullRequestStatusResult
		for _, lk := range p.Lookups {
			sv, err := lk.Subject.Value()
			if err != nil {
				continue
			}
			switch s := sv.(type) {
			case *protocol.DaemonPullRequestSubjectURL:
				if s.URL == gitlabURL {
					n := float64(42)
					statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
						Subject: lk.Subject,
						Record: &protocol.DaemonPullRequestRecord{
							State: protocol.DaemonPullRequestStateMerged, URL: s.URL,
							Title: "Switch client adapter", Number: &n,
						},
					})
				}
			case *protocol.DaemonPullRequestSubjectBranch:
				statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
					Subject: lk.Subject,
					Record:  &protocol.DaemonPullRequestRecord{State: protocol.DaemonPullRequestStateNone},
				})
			}
		}
		return &protocol.ResolvePullRequestStatusesResult{Statuses: statuses}, nil
	}
}

func TestGitProviderPRPanelShots(t *testing.T) {
	gitShot(t)
	for _, themeName := range []string{"light", "dark"} {
		themeName := themeName
		t.Run(themeName, func(t *testing.T) {
			sc, fake, fgp, urls := prShotsScenario()
			gitlabURL := urls[0]
			h := startHarnessGateway(t, sc, themeName, "", func(o *gateway.Options) {
				o.Workstreams = fake
				o.GitProviders = fgp
			}, nil)
			closeTransport(t, h)
			installPRShotsResolve(h, gitlabURL)
			// GitLab row: checks failed and changes requested.
			h.tt.Resize(refW, 900)
			h.openOrchestrator()
			h.click("PRs")
			h.until("rows", func() bool {
				return h.hasText("Codeup · Open") && h.hasText("GitLab · Merged") &&
					h.hasText("Codeup · Not connected") && h.hasText("Codeup · Lookup failed") &&
					h.hasText("Link only") && h.hasText("!128 Add Codeup pull request panel")
			})
			h.shot("codeup-pr-panel-" + themeName)
		})
	}
}

func TestGitProviderSettingsShots(t *testing.T) {
	gitShot(t)
	// Not connected: no token yet.
	t.Run("not-connected", func(t *testing.T) {
		h := settingsShotHarness(t, nil, false)
		h.shot("codeup-settings-not-connected")
	})
	// Connected: a token saved and the test connection working.
	t.Run("connected", func(t *testing.T) {
		srv := codeupShotServer(t, 200)
		defer srv.Close()
		h := settingsShotHarness(t, srv, true)
		h.click("Test connection")
		h.until("test works", func() bool { return h.hasText("Connection works.") })
		h.shot("codeup-settings")
	})
	// Test failed: HTTP 401 from the endpoint.
	t.Run("test-failed", func(t *testing.T) {
		srv := codeupShotServer(t, 401)
		defer srv.Close()
		h := settingsShotHarness(t, srv, true)
		h.click("Test connection")
		h.until("test failed", func() bool {
			return h.hasText("Sign in needed") || h.hasText("需要重新授权") || h.hasText("(HTTP 401)")
		})
		h.shot("codeup-settings-test-failed")
	})
}

func codeupShotServer(t *testing.T, status int) *httptest.Server {
	t.Helper()
	return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if status != 200 {
			w.WriteHeader(status)
			return
		}
		if r.Header.Get("x-yunxiao-token") != "pt-shot-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, `[]`)
	}))
}

func settingsShotHarness(t *testing.T, srv *httptest.Server, withToken bool) *harness {
	t.Helper()
	h0 := testHost(t)
	_ = h0.Settings.Update(func(s *host.Settings) { s.APIKey = host.OptString("fk-test") })
	cfg := gitprovider.Config{Settings: h0.Settings, Secrets: &testSecretStore{}}
	domain := gitprovider.CodeupDefaultDomain
	if srv != nil {
		cfg.HTTPClient = srv.Client()
		domain = strings.TrimPrefix(srv.URL, "https://")
	}
	svc := gitprovider.NewService(cfg)
	if err := svc.UpdateCodeupSettings(host.CodeupSettings{Edition: "central", Domain: domain, OrganizationID: "org123"}); err != nil {
		t.Fatal(err)
	}
	if withToken {
		if _, err := svc.SetCodeupToken("pt-shot-token"); err != nil {
			t.Fatal(err)
		}
	}
	h := newHarnessWith(t, oneSession(), "", func(c *Config) {
		c.Host = h0
		c.GitProviders = svc
	})
	h.tt.Resize(refW, 1500)
	h.a.Go(Route{Name: "settings", Tab: "git"})
	h.settle()
	if withToken {
		h.until("connected", func() bool { return h.hasText("Connected") })
	} else {
		h.until("not connected", func() bool { return h.hasText("Not connected") })
	}
	return h
}

func TestGitProviderPRNoticeShots(t *testing.T) {
	gitShot(t)
	for _, themeName := range []string{"light", "dark"} {
		themeName := themeName
		t.Run(themeName, func(t *testing.T) {
			sc := fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{
				Title: "Payment migration lead", Cwd: "/Users/dev/pay",
				Messages: []fakedaemon.Message{
					{Role: "user", Text: "Ship the Codeup integration."},
					{Role: "assistant", Text: "Opened the pull request and started the checks."},
				},
			}}}
			h := startHarnessGateway(t, sc, themeName, "", nil, nil)
			closeTransport(t, h)
			id := h.d.Sessions[0].SessionID
			h.a.Go(Route{Name: "session", SessionID: id})
			h.until("reply", func() bool { return h.hasText("Opened the pull request and started the checks.") })
			n := transcript.PRNotice{
				Provider: "codeup", Number: 128,
				Title: "Add Codeup pull request panel",
				State: "merged",
				URL:   "https://codeup.aliyun.com/org123/team/repo/change/128",
			}
			if err := h.d.Notify(id, map[string]any{"type": "create_message", "message": map[string]any{
				"id": "n1", "role": "system", "visibility": "user_only",
				"content":   []any{map[string]any{"type": "text", "text": transcript.FormatPRNotice(n)}},
				"createdAt": float64(time.Now().UnixMilli()), "updatedAt": float64(time.Now().UnixMilli()),
			}}); err != nil {
				t.Fatal(err)
			}
			h.until("notice", func() bool {
				return h.hasText("!128") && (h.hasText("Merged") || h.hasText("已合并")) &&
					h.hasText("Add Codeup pull request panel")
			})
			h.shot("pr-merged-notice-" + themeName)
		})
	}
}
