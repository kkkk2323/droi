package app

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/internal/gitprovider"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/host"
)

type fakeGitProviders struct {
	mu      sync.Mutex
	snaps   map[string]gateway.GitPRSnapshot
	queries []gateway.GitPRQuery
}

func (f *fakeGitProviders) PullRequests(_ context.Context, req gateway.GitPullRequestsRequest) (gateway.GitPullRequestsResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, req.Queries...)
	var out []gateway.GitPRSnapshot
	for _, q := range req.Queries {
		if snap, ok := f.snaps[q.URL]; ok {
			out = append(out, snap)
		}
	}
	return gateway.GitPullRequestsResponse{Snapshots: out}, nil
}

func TestPRPanelShowsCodeupGitLabAndLinkOnlyPRs(t *testing.T) {
	w := paymentWorkstream()
	codeupURL := "https://codeup.aliyun.com/org123/team/repo/change/128"
	gitlabURL := "https://gitlab.com/team/repo/-/merge_requests/42"
	corpURL := "https://git.corp.example/team/repo/pull/9"
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{w},
		tasks: []gateway.WorkstreamTask{{
			ID: "TASK-4", Title: "PRs", Status: "in_review",
			Links: []gateway.WorkstreamTaskLink{
				{Type: "pr_url", Value: codeupURL, Label: "!128"},
				{Type: "pr_url", Value: gitlabURL, Label: "!42"},
				{Type: "pr_url", Value: corpURL, Label: "corp"},
			},
		}},
	}
	fgp := &fakeGitProviders{snaps: map[string]gateway.GitPRSnapshot{
		codeupURL: {
			Provider: "codeup", Host: "codeup.aliyun.com", Repo: "org123/team/repo",
			Number: 128, URL: codeupURL, Title: "Add Codeup support", State: "open",
			Checks: "pass", Review: "approved", Conflict: "clean",
		},
	}}
	h := startHarnessGateway(t, workstreamsScenario(), "", "", func(o *gateway.Options) {
		o.Workstreams = fake
		o.GitProviders = fgp
	}, nil)
	closeTransport(t, h)
	var mu sync.Mutex
	var daemonURLs []string
	h.a.workstreams.resolvePRs = func(_ context.Context, p protocol.ResolvePullRequestStatusesParams) (*protocol.ResolvePullRequestStatusesResult, error) {
		var statuses []protocol.DaemonPullRequestStatusResult
		for _, lk := range p.Lookups {
			sv, err := lk.Subject.Value()
			if err != nil {
				continue
			}
			switch s := sv.(type) {
			case *protocol.DaemonPullRequestSubjectURL:
				mu.Lock()
				daemonURLs = append(daemonURLs, s.URL)
				mu.Unlock()
				if strings.Contains(s.URL, "gitlab.com") {
					n := float64(42)
					statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
						Subject: lk.Subject,
						Record: &protocol.DaemonPullRequestRecord{
							State: protocol.DaemonPullRequestStateMerged, URL: s.URL,
							Title: "GitLab change", Number: &n,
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
	h.openOrchestrator()
	h.click("PRs")
	h.until("three provider rows", func() bool {
		return h.hasText("Codeup · Open") && h.hasText("GitLab · Merged") && h.hasText("Link only") &&
			h.hasText("!128 Add Codeup support") && h.hasText("!42 GitLab change") &&
			h.hasText("View on git.corp.example")
	})
	if h.hasText("#42 GitLab change") {
		t.Fatalf("GitLab number still uses #: %q", h.tt.Texts())
	}
	if !h.hasText("Ready") {
		t.Fatalf("Codeup checks/review badge missing: %q", h.tt.Texts())
	}
	// Unknown services are never sent to a provider lookup.
	mu.Lock()
	for _, u := range daemonURLs {
		if strings.Contains(u, "git.corp.example") || strings.Contains(u, "codeup.aliyun.com") {
			t.Fatalf("daemon was asked about %q", u)
		}
	}
	mu.Unlock()
	fgp.mu.Lock()
	if len(fgp.queries) != 1 || fgp.queries[0].URL != codeupURL {
		t.Fatalf("gateway queries = %+v", fgp.queries)
	}
	fgp.mu.Unlock()
	// Link-only rows open only their original link.
	h.click("git.corp.example/team/repo/pull/9, Link only")
	h.frame()
	if got := h.tt.OpenedURLs(); !slices.Equal(got, []string{corpURL}) {
		t.Fatalf("opened URLs = %q", got)
	}
}

func TestPRPanelShowsCodeupNotConnectedWithoutPretendingOpen(t *testing.T) {
	w := paymentWorkstream()
	codeupURL := "https://codeup.aliyun.com/org123/team/repo/change/7"
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{w},
		tasks: []gateway.WorkstreamTask{{
			ID: "TASK-4", Title: "PRs", Status: "in_review",
			Links: []gateway.WorkstreamTaskLink{{Type: "pr_url", Value: codeupURL, Label: "!7"}},
		}},
	}
	fgp := &fakeGitProviders{snaps: map[string]gateway.GitPRSnapshot{
		codeupURL: {
			Provider: "codeup", Host: "codeup.aliyun.com", Repo: "org123/team/repo",
			Number: 7, URL: codeupURL, State: "unavailable", Reason: "not_connected",
		},
	}}
	h := startHarnessGateway(t, workstreamsScenario(), "", "", func(o *gateway.Options) {
		o.Workstreams = fake
		o.GitProviders = fgp
	}, nil)
	closeTransport(t, h)
	h.a.workstreams.resolvePRs = func(_ context.Context, p protocol.ResolvePullRequestStatusesParams) (*protocol.ResolvePullRequestStatusesResult, error) {
		var statuses []protocol.DaemonPullRequestStatusResult
		for _, lk := range p.Lookups {
			statuses = append(statuses, protocol.DaemonPullRequestStatusResult{
				Subject: lk.Subject,
				Record:  &protocol.DaemonPullRequestRecord{State: protocol.DaemonPullRequestStateNone},
			})
		}
		return &protocol.ResolvePullRequestStatusesResult{Statuses: statuses}, nil
	}
	h.openOrchestrator()
	h.click("PRs")
	h.until("not connected row", func() bool { return h.hasText("Codeup · Not connected") })
	if h.hasText("Codeup · Open") || h.hasText("!7, Open") {
		t.Fatalf("not connected Codeup PR looks open: %q", h.tt.Texts())
	}
}

type testSecretStore struct {
	mu sync.Mutex
	m  map[string]string
}

func (s *testSecretStore) Get(service, account string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v, ok := s.m[service+"\x00"+account]; ok {
		return v, nil
	}
	return "", host.ErrSecretNotFound
}
func (s *testSecretStore) Set(service, account, secret string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string]string{}
	}
	s.m[service+"\x00"+account] = secret
	return nil
}
func (s *testSecretStore) Delete(service, account string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, service+"\x00"+account)
	return nil
}
func (s *testSecretStore) Available() bool { return true }

func TestGitSettingsShowsFailedConnectionTest(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	h0 := testHost(t)
	_ = h0.Settings.Update(func(s *host.Settings) { s.APIKey = host.OptString("fk-test") })
	svc := gitprovider.NewService(gitprovider.Config{Settings: h0.Settings, Secrets: &testSecretStore{}, HTTPClient: srv.Client()})
	domain := strings.TrimPrefix(srv.URL, "https://")
	if err := svc.UpdateCodeupSettings(host.CodeupSettings{Edition: "central", Domain: domain, OrganizationID: "org123"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetCodeupToken("pt-bad-token"); err != nil {
		t.Fatal(err)
	}
	h := newHarnessWith(t, oneSession(), "", func(cfg *Config) {
		cfg.Host = h0
		cfg.GitProviders = svc
	})
	h.tt.Resize(refW, 1500)
	h.a.Go(Route{Name: "settings", Tab: "git"})
	h.settle()
	h.until("connected", func() bool { return h.hasText("Connected") })
	h.click("Test connection")
	h.until("failure shown", func() bool { return h.hasText("Sign in needed") || h.hasText("需要重新授权") })
	if h.hasText("pt-bad-token") {
		t.Fatalf("token shown: %q", h.tt.Texts())
	}
}

func TestGitSettingsSavesTokenTestsConnectionAndDisconnects(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-yunxiao-token") != "pt-test-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, `[]`)
	}))
	defer srv.Close()
	h0 := testHost(t)
	_ = h0.Settings.Update(func(s *host.Settings) { s.APIKey = host.OptString("fk-test") })
	svc := gitprovider.NewService(gitprovider.Config{Settings: h0.Settings, Secrets: &testSecretStore{}, HTTPClient: srv.Client()})
	domain := strings.TrimPrefix(srv.URL, "https://")
	if err := svc.UpdateCodeupSettings(host.CodeupSettings{Edition: "central", Domain: domain, OrganizationID: "org123"}); err != nil {
		t.Fatal(err)
	}
	h := newHarnessWith(t, oneSession(), "", func(cfg *Config) {
		cfg.Host = h0
		cfg.GitProviders = svc
	})
	h.tt.Resize(refW, 1500)
	h.a.Go(Route{Name: "settings", Tab: "git"})
	h.settle()
	h.until("git settings", func() bool {
		return h.hasText("Git services") && h.hasText("Codeup") && h.hasText("Not connected")
	})
	h.click("Codeup access token")
	h.tt.Type("pt-test-token")
	h.frame()
	h.click("Save token")
	h.until("connected", func() bool { return h.hasText("Connected") && !h.hasText("Not connected") })
	if h.hasText("pt-test-token") {
		t.Fatalf("token shown in settings: %q", h.tt.Texts())
	}
	h.click("Test connection")
	h.until("test works", func() bool { return h.hasText("Connection works.") })
	h.click("Disconnect")
	h.until("disconnected", func() bool { return h.hasText("Not connected") })
	if st := svc.CodeupStatus(); st.HasToken {
		t.Fatalf("token still stored: %+v", st)
	}
}
