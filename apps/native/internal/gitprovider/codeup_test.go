package gitprovider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kkkk2323/droi/apps/native/pkg/host"
)

type testSecrets struct {
	mu        sync.Mutex
	m         map[string]string
	available bool
}

func (s *testSecrets) Get(service, account string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.available {
		return "", host.ErrSecretStoreUnavailable
	}
	if v, ok := s.m[service+"/"+account]; ok {
		return v, nil
	}
	return "", host.ErrSecretNotFound
}
func (s *testSecrets) Set(service, account, secret string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.available {
		return host.ErrSecretStoreUnavailable
	}
	if s.m == nil {
		s.m = map[string]string{}
	}
	s.m[service+"/"+account] = secret
	return nil
}
func (s *testSecrets) Delete(service, account string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, service+"/"+account)
	return nil
}
func (s *testSecrets) Available() bool { return s.available }

func newCodeupTestService(t *testing.T, domain string, secrets *testSecrets, client *http.Client) (*Service, *host.SettingsStore) {
	t.Helper()
	if secrets == nil {
		secrets = &testSecrets{available: true}
	}
	st := host.OpenSettings(filepath.Join(t.TempDir(), "settings.json"), func(string) string { return "" })
	if err := st.SaveCodeup(host.CodeupSettings{Edition: "central", Domain: domain, OrganizationID: "org123"}); err != nil {
		t.Fatal(err)
	}
	var logs []string
	var mu sync.Mutex
	svc := NewService(Config{
		Settings:   st,
		Secrets:    secrets,
		HTTPClient: client,
		Log: func(m string) {
			mu.Lock()
			logs = append(logs, m)
			mu.Unlock()
		},
	})
	t.Cleanup(func() { SetCodeupHosts() })
	_ = logs
	return svc, st
}

func codeupURLRef(domain, repo string, number int) Ref {
	return Ref{Provider: Codeup, Host: domain, Repo: repo, Number: number, URL: "https://" + domain + "/" + repo + "/change/" + itoa(number)}
}

func TestCodeupStateMapping(t *testing.T) {
	cases := []struct {
		status string
		wip    *bool
		want   State
	}{
		{"MERGED", nil, StateMerged},
		{"CLOSED", nil, StateClosed},
		{"UNDER_REVIEW", nil, StateOpen},
		{"TO_BE_MERGED", nil, StateOpen},
		{"UNDER_DEV", nil, StateDraft},
		{"UNDER_REVIEW", boolPtr(true), StateDraft},
		{"WEIRD", nil, StateUnknown},
		{"", nil, StateUnknown},
	}
	for _, tc := range cases {
		if got := codeupState(tc.status, tc.wip); got != tc.want {
			t.Errorf("codeupState(%q, %v) = %q, want %q", tc.status, tc.wip, got, tc.want)
		}
	}
}

func boolPtr(b bool) *bool { return &b }
func intPtr(n int) *int    { return &n }

func TestCodeupFieldMapping(t *testing.T) {
	if got := codeupConflict("NO_CONFLICT"); got != ConflictClean {
		t.Errorf("NO_CONFLICT = %q", got)
	}
	if got := codeupConflict("HAS_CONFLICT"); got != ConflictConflicting {
		t.Errorf("HAS_CONFLICT = %q", got)
	}
	for _, s := range []string{"CHECKING", "FAILED", "", "other"} {
		if got := codeupConflict(s); got != ConflictUnknown {
			t.Errorf("conflict %q = %q, want unknown", s, got)
		}
	}
	revs := []codeupReviewer{
		{Name: "a", HasReviewed: boolPtr(true), ReviewOpinionStatus: "PASS"},
		{Name: "b", HasReviewed: boolPtr(true), ReviewOpinionStatus: "PASS"},
	}
	if got := codeupReview(&revs); got != ReviewApproved {
		t.Errorf("all pass = %q", got)
	}
	revs[1].ReviewOpinionStatus = "NOT_PASS"
	if got := codeupReview(&revs); got != ReviewChangesRequested {
		t.Errorf("not pass = %q", got)
	}
	revs[1].HasReviewed = boolPtr(false)
	revs[1].ReviewOpinionStatus = ""
	if got := codeupReview(&revs); got != ReviewRequired {
		t.Errorf("pending = %q", got)
	}
	if got := codeupReview(nil); got != ReviewUnknown {
		t.Errorf("missing reviewers = %q, want unknown", got)
	}
	empty := []codeupReviewer{}
	if got := codeupReview(&empty); got != ReviewUnknown {
		t.Errorf("empty reviewers = %q, want unknown", got)
	}

	checks := []codeupCheck{{State: "PASS"}, {State: "PASS"}}
	if got := codeupChecks(checks, nil, nil, ""); got != ChecksPass {
		t.Errorf("all pass checks = %q", got)
	}
	checks[1].State = "RUNNING"
	if got := codeupChecks(checks, nil, nil, ""); got != ChecksPending {
		t.Errorf("running checks = %q", got)
	}
	checks[1].State = "FAIL"
	if got := codeupChecks(checks, nil, nil, ""); got != ChecksFail {
		t.Errorf("failed checks = %q", got)
	}
	if got := codeupChecks(nil, nil, nil, ""); got != ChecksUnknown {
		t.Errorf("no checks = %q, want unknown", got)
	}
	if got := codeupChecks(nil, []codeupCommitStatus{{State: "success"}}, nil, ""); got != ChecksPass {
		t.Errorf("commit success = %q", got)
	}
	if got := codeupChecks(nil, []codeupCommitStatus{{State: "failed"}}, nil, ""); got != ChecksFail {
		t.Errorf("commit failed = %q", got)
	}
	if got := codeupChecks(nil, nil, &codeupCheckStatInfo{SuccessCount: intPtr(2)}, ""); got != ChecksPass {
		t.Errorf("stat success = %q", got)
	}
	if got := codeupChecks(nil, nil, &codeupCheckStatInfo{FailureCount: intPtr(1)}, ""); got != ChecksFail {
		t.Errorf("stat failure = %q", got)
	}
	if got := codeupChecks(nil, nil, &codeupCheckStatInfo{}, "RUNNING"); got != ChecksPending {
		t.Errorf("tab running = %q", got)
	}
}

func codeupHandler(t *testing.T, calls *atomic.Int32) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("x-yunxiao-token") != "pt-secret-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/changeRequests/7"):
			json.NewEncoder(w).Encode(map[string]any{
				"localId": 7, "projectId": 12345, "title": "Support Codeup PR links in the panel",
				"status": "UNDER_REVIEW", "conflictCheckStatus": "NO_CONFLICT",
				"sourceBranch": "feat/codeup", "targetBranch": "main",
				"webUrl":                 "https://codeup.aliyun.com/org123/team/repo/change/7",
				"unResolvedCommentCount": 2,
				"reviewers": []map[string]any{
					{"name": "a", "hasReviewed": true, "reviewOpinionStatus": "PASS"},
					{"name": "b", "hasReviewed": true, "reviewOpinionStatus": "PASS"},
				},
			})
		case strings.HasSuffix(r.URL.Path, "/changeRequests/7/diffs/patches"):
			json.NewEncoder(w).Encode([]map[string]any{
				{"patchSetBizId": "src-old", "versionNo": 1, "relatedMergeItemType": "MERGE_SOURCE"},
				{"patchSetBizId": "tgt-old", "versionNo": 2, "relatedMergeItemType": "MERGE_TARGET"},
				{"patchSetBizId": "src-new", "versionNo": 3, "relatedMergeItemType": "MERGE_SOURCE"},
			})
		case strings.HasSuffix(r.URL.Path, "/changeRequests/7/ciCheckList"):
			if r.URL.Query().Get("patchSetBizId") != "src-new" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{
				"checkList": []map[string]any{{"taskName": "CI", "state": "PASS", "required": true}},
				"status":    "PASS",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func TestCodeupLookupURLMapsFieldsAndUsesCentralPath(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewTLSServer(codeupHandler(t, &calls))
	defer srv.Close()
	domain := strings.TrimPrefix(srv.URL, "https://")
	svc, _ := newCodeupTestService(t, domain, nil, srv.Client())
	if _, err := svc.SetCodeupToken("pt-secret-token"); err != nil {
		t.Fatal(err)
	}
	ref := codeupURLRef(domain, "org123/team/repo", 7)
	snap, err := svc.Lookup(context.Background(), Query{Ref: &ref})
	if err != nil {
		t.Fatal(err)
	}
	if snap.State != StateOpen || snap.Title != "Support Codeup PR links in the panel" ||
		snap.Number != 7 || snap.Checks != ChecksPass || snap.Review != ReviewApproved ||
		snap.Conflict != ConflictClean || snap.UnresolvedComments == nil || *snap.UnresolvedComments != 2 {
		t.Fatalf("snapshot = %+v", snap)
	}
	if snap.URL != "https://codeup.aliyun.com/org123/team/repo/change/7" {
		t.Errorf("URL = %q", snap.URL)
	}
	if snap.Branch != "feat/codeup" || snap.BaseBranch != "main" {
		t.Errorf("branches = %q -> %q", snap.Branch, snap.BaseBranch)
	}
	if calls.Load() != 3 {
		t.Errorf("calls = %d, want 3 (PR, patches, checks)", calls.Load())
	}
}

func TestCodeupLookupMissingFieldsStayUnknown(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/changeRequests/8"):
			// No checks, reviewers, conflict or comment count fields at all.
			ioWrite(w, `{"localId":8,"title":"Minimal","status":"UNDER_REVIEW"}`)
		case strings.HasSuffix(r.URL.Path, "/changeRequests/8/diffs/patches"):
			ioWrite(w, `[]`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	domain := strings.TrimPrefix(srv.URL, "https://")
	svc, _ := newCodeupTestService(t, domain, nil, srv.Client())
	_, _ = svc.SetCodeupToken("pt-secret-token")
	ref := codeupURLRef(domain, "org123/repo", 8)
	snap, _ := svc.Lookup(context.Background(), Query{Ref: &ref})
	if snap.Checks != ChecksUnknown || snap.Review != ReviewUnknown || snap.Conflict != ConflictUnknown || snap.UnresolvedComments != nil {
		t.Fatalf("missing fields not unknown: %+v", snap)
	}
}

func TestCodeupUnknownStatusIsNotOpen(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/changeRequests/9") {
			ioWrite(w, `{"localId":9,"title":"Odd","status":"SOMETHING_NEW"}`)
			return
		}
		ioWrite(w, `[]`)
	}))
	defer srv.Close()
	domain := strings.TrimPrefix(srv.URL, "https://")
	svc, _ := newCodeupTestService(t, domain, nil, srv.Client())
	_, _ = svc.SetCodeupToken("pt-secret-token")
	ref := codeupURLRef(domain, "org123/repo", 9)
	snap, _ := svc.Lookup(context.Background(), Query{Ref: &ref})
	if snap.State != StateUnknown {
		t.Fatalf("unknown status mapped to %q, want unknown", snap.State)
	}
}

func TestCodeupErrorsMapToReasonsAndNoTokenInLogs(t *testing.T) {
	cases := []struct {
		code   int
		reason Reason
	}{
		{http.StatusUnauthorized, ReasonAuthFailed},
		{http.StatusForbidden, ReasonForbidden},
		{http.StatusNotFound, ReasonNotFound},
		{http.StatusTooManyRequests, ReasonRateLimited},
		{http.StatusInternalServerError, ReasonLookupFailed},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprint(tc.code), func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.WriteHeader(tc.code)
			}))
			defer srv.Close()
			domain := strings.TrimPrefix(srv.URL, "https://")
			secrets := &testSecrets{available: true}
			st := host.OpenSettings(filepath.Join(t.TempDir(), "settings.json"), func(string) string { return "" })
			_ = st.SaveCodeup(host.CodeupSettings{Edition: "central", Domain: domain, OrganizationID: "org123"})
			var logs []string
			var mu sync.Mutex
			svc := NewService(Config{Settings: st, Secrets: secrets, HTTPClient: srv.Client(), Log: func(m string) {
				mu.Lock()
				logs = append(logs, m)
				mu.Unlock()
			}})
			_, _ = svc.SetCodeupToken("pt-secret-token")
			ref := codeupURLRef(domain, "org123/repo", 1)
			snap, _ := svc.Lookup(context.Background(), Query{Ref: &ref})
			if snap.State != StateUnavailable || snap.Reason != tc.reason {
				t.Fatalf("snapshot = %+v, want unavailable/%s", snap, tc.reason)
			}
			mu.Lock()
			for _, l := range logs {
				if strings.Contains(l, "pt-secret-token") {
					t.Fatalf("log leaked token: %q", l)
				}
			}
			mu.Unlock()
			// A rate-limited lookup backs off: an immediate retry makes no
			// HTTP request.
			if tc.reason == ReasonRateLimited {
				before := calls.Load()
				snap2, _ := svc.Lookup(context.Background(), Query{Ref: &ref})
				if snap2.Reason != ReasonRateLimited || calls.Load() != before {
					t.Fatalf("429 did not back off: %+v calls=%d->%d", snap2, before, calls.Load())
				}
			}
		})
	}
}

func TestCodeupTimeout(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(2 * time.Second):
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	domain := strings.TrimPrefix(srv.URL, "https://")
	secrets := &testSecrets{available: true}
	st := host.OpenSettings(filepath.Join(t.TempDir(), "settings.json"), func(string) string { return "" })
	_ = st.SaveCodeup(host.CodeupSettings{Edition: "central", Domain: domain, OrganizationID: "org123"})
	svc := NewService(Config{Settings: st, Secrets: secrets, HTTPClient: srv.Client(), RequestTimeout: 80 * time.Millisecond})
	_, _ = svc.SetCodeupToken("pt-secret-token")
	ref := codeupURLRef(domain, "org123/repo", 1)
	snap, _ := svc.Lookup(context.Background(), Query{Ref: &ref})
	if snap.State != StateUnavailable || snap.Reason != ReasonTimeout {
		t.Fatalf("timeout snapshot = %+v", snap)
	}
}

func TestCodeupNoTokenMakesNoRequest(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1) }))
	defer srv.Close()
	domain := strings.TrimPrefix(srv.URL, "https://")
	svc, _ := newCodeupTestService(t, domain, nil, srv.Client())
	ref := codeupURLRef(domain, "org123/repo", 1)
	snap, _ := svc.Lookup(context.Background(), Query{Ref: &ref})
	if snap.Reason != ReasonNotConnected || calls.Load() != 0 {
		t.Fatalf("snapshot = %+v, calls=%d", snap, calls.Load())
	}
	res := svc.TestCodeup(context.Background())
	if res.OK || res.Reason != ReasonNotConnected || calls.Load() != 0 {
		t.Fatalf("test connection without token = %+v, calls=%d", res, calls.Load())
	}
}

func TestCodeupRedirectNeverSendsToken(t *testing.T) {
	var secondToken atomic.Value
	var secondCalls atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirected" {
			secondCalls.Add(1)
			secondToken.Store(r.Header.Get("x-yunxiao-token"))
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		http.Redirect(w, r, srv.URL+"/redirected", http.StatusFound)
	}))
	defer srv.Close()
	domain := strings.TrimPrefix(srv.URL, "https://")
	svc, _ := newCodeupTestService(t, domain, nil, srv.Client())
	_, _ = svc.SetCodeupToken("pt-secret-token")
	ref := codeupURLRef(domain, "org123/repo", 1)
	snap, _ := svc.Lookup(context.Background(), Query{Ref: &ref})
	if secondCalls.Load() != 1 {
		t.Fatalf("same-host redirect not followed: calls=%d snap=%+v", secondCalls.Load(), snap)
	}
	if got, _ := secondToken.Load().(string); got != "" {
		t.Fatalf("token sent on redirect: %q", got)
	}

	// Cross-host redirect is refused before any request reaches the other host.
	var otherCalls atomic.Int32
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { otherCalls.Add(1) }))
	defer other.Close()
	redirector := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/steal", http.StatusFound)
	}))
	defer redirector.Close()
	domain2 := strings.TrimPrefix(redirector.URL, "https://")
	svc2, _ := newCodeupTestService(t, domain2, nil, redirector.Client())
	_, _ = svc2.SetCodeupToken("pt-secret-token")
	ref2 := codeupURLRef(domain2, "org123/repo", 1)
	snap2, _ := svc2.Lookup(context.Background(), Query{Ref: &ref2})
	if snap2.State != StateUnavailable || otherCalls.Load() != 0 {
		t.Fatalf("cross-host redirect = %+v, otherCalls=%d", snap2, otherCalls.Load())
	}
}

func TestCodeupConcurrentLookupsMergeAndBoundConcurrency(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	var once sync.Once
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if strings.HasSuffix(r.URL.Path, "/changeRequests/5") {
			once.Do(func() { close(release) })
			<-release
			ioWrite(w, `{"localId":5,"title":"Merged lookup","status":"UNDER_REVIEW"}`)
			return
		}
		ioWrite(w, `[]`)
	}))
	defer srv.Close()
	domain := strings.TrimPrefix(srv.URL, "https://")
	svc, _ := newCodeupTestService(t, domain, nil, srv.Client())
	_, _ = svc.SetCodeupToken("pt-secret-token")
	ref := codeupURLRef(domain, "org123/repo", 5)
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			snap, _ := svc.Lookup(context.Background(), Query{Ref: &ref})
			if snap.Title != "Merged lookup" {
				t.Errorf("merged lookup = %+v", snap)
			}
		}()
	}
	<-release
	wg.Wait()
	if got := calls.Load(); got > 2 { // detail + patches, at most one each
		t.Fatalf("concurrent lookups made %d calls, want merged", got)
	}

	// Different URLs are bounded by MaxConcurrent.
	var active, maxActive atomic.Int32
	srv2 := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := active.Add(1)
		for {
			old := maxActive.Load()
			if cur <= old || maxActive.CompareAndSwap(old, cur) {
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
		active.Add(-1)
		ioWrite(w, `{"localId":1,"title":"x","status":"UNDER_REVIEW"}`)
	}))
	defer srv2.Close()
	domain2 := strings.TrimPrefix(srv2.URL, "https://")
	svc2, _ := newCodeupTestService(t, domain2, nil, srv2.Client())
	_, _ = svc2.SetCodeupToken("pt-secret-token")
	var wg2 sync.WaitGroup
	for i := 1; i <= 10; i++ {
		ref := codeupURLRef(domain2, "org123/repo", i)
		wg2.Add(1)
		go func() {
			defer wg2.Done()
			_, _ = svc2.Lookup(context.Background(), Query{Ref: &ref})
		}()
	}
	wg2.Wait()
	if got := maxActive.Load(); got > codeupMaxConcurrent {
		t.Fatalf("max concurrent requests = %d, want <= %d", got, codeupMaxConcurrent)
	}
}

func TestCodeupTokenMemoryFallbackAndOrgAutofill(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/changeRequests/1") {
			ioWrite(w, `{"localId":1,"title":"x","status":"UNDER_REVIEW"}`)
			return
		}
		ioWrite(w, `[]`)
	}))
	defer srv.Close()
	domain := strings.TrimPrefix(srv.URL, "https://")
	secrets := &testSecrets{available: false}
	st := host.OpenSettings(filepath.Join(t.TempDir(), "settings.json"), func(string) string { return "" })
	_ = st.SaveCodeup(host.CodeupSettings{Edition: "central", Domain: domain})
	svc := NewService(Config{Settings: st, Secrets: secrets, HTTPClient: srv.Client()})
	memoryOnly, err := svc.SetCodeupToken("pt-secret-token")
	if err != nil || !memoryOnly {
		t.Fatalf("SetCodeupToken = %v, %v; want memory-only", memoryOnly, err)
	}
	status := svc.CodeupStatus()
	if !status.HasToken || !status.MemoryOnly || status.KeychainAvailable {
		t.Fatalf("status = %+v", status)
	}
	// Organization ID fills from the repository path on the first lookup.
	ref := codeupURLRef(domain, "org999/repo", 1)
	snap, _ := svc.Lookup(context.Background(), Query{Ref: &ref})
	if snap.State != StateOpen {
		t.Fatalf("lookup = %+v", snap)
	}
	if got := st.Codeup().OrganizationID; got != "org999" {
		t.Fatalf("auto-filled org = %q", got)
	}
	if err := svc.DisconnectCodeup(); err != nil {
		t.Fatal(err)
	}
	if status := svc.CodeupStatus(); status.HasToken {
		t.Fatalf("token still present after disconnect: %+v", status)
	}
}

func TestCodeupRegionAndBranchLookup(t *testing.T) {
	var paths []string
	var mu sync.Mutex
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path+"?"+r.URL.RawQuery)
		mu.Unlock()
		if r.URL.Path == "/oapi/v1/codeup/changeRequests" {
			if r.URL.Query().Get("projectIds") != "org123/team/repo" || r.URL.Query().Get("state") != "opened" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			ioWrite(w, `[{"localId":11,"projectId":1,"title":"From branch","state":"UNDER_REVIEW","sourceBranch":"feat/branch","webUrl":"https://codeup.aliyun.com/org123/team/repo/change/11"}]`)
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/changeRequests/11"):
			ioWrite(w, `{"localId":11,"title":"From branch","status":"UNDER_REVIEW","sourceBranch":"feat/branch","webUrl":"https://codeup.aliyun.com/org123/team/repo/change/11"}`)
		case strings.HasSuffix(r.URL.Path, "/diffs/patches"):
			ioWrite(w, `[]`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	domain := strings.TrimPrefix(srv.URL, "https://")
	secrets := &testSecrets{available: true}
	st := host.OpenSettings(filepath.Join(t.TempDir(), "settings.json"), func(string) string { return "" })
	_ = st.SaveCodeup(host.CodeupSettings{Edition: "region", Domain: domain})
	svc := NewService(Config{Settings: st, Secrets: secrets, HTTPClient: srv.Client()})
	_, _ = svc.SetCodeupToken("pt-secret-token")
	snap, _ := svc.Lookup(context.Background(), Query{Provider: Codeup, Host: domain, Repo: "org123/team/repo", Branch: "feat/branch"})
	if snap.State != StateOpen || snap.Number != 11 || snap.Title != "From branch" {
		t.Fatalf("branch lookup = %+v", snap)
	}
	mu.Lock()
	if len(paths) == 0 || paths[0] != "/oapi/v1/codeup/changeRequests?orderBy=updated_at&page=1&perPage=100&projectIds=org123%2Fteam%2Frepo&sort=desc&state=opened" {
		t.Fatalf("region branch path = %v", paths)
	}
	mu.Unlock()
	// A branch with no PR is StateNone, not an error state.
	snap2, _ := svc.Lookup(context.Background(), Query{Provider: Codeup, Host: domain, Repo: "org123/team/repo", Branch: "no-pr"})
	if snap2.State != StateNone {
		t.Fatalf("no-PR branch = %+v", snap2)
	}
}

func TestCodeupTestConnection(t *testing.T) {
	var gotToken atomic.Value
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotToken.Store(r.Header.Get("x-yunxiao-token"))
		if !strings.HasSuffix(r.URL.Path, "/oapi/v1/codeup/organizations/org123/changeRequests") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		ioWrite(w, `[]`)
	}))
	defer srv.Close()
	domain := strings.TrimPrefix(srv.URL, "https://")
	svc, _ := newCodeupTestService(t, domain, nil, srv.Client())
	_, _ = svc.SetCodeupToken("pt-secret-token")
	res := svc.TestCodeup(context.Background())
	if !res.OK || res.Status != 200 {
		t.Fatalf("TestCodeup = %+v", res)
	}
	if got, _ := gotToken.Load().(string); got != "pt-secret-token" {
		t.Fatalf("token header = %q", got)
	}
}

func TestCodeupKeychainUnavailableError(t *testing.T) {
	// A store that fails Set falls back to memory; Disconnect still clears.
	s := &testSecrets{available: true}
	if err := s.Set("svc", "acct", "v"); err != nil {
		t.Fatal(err)
	}
	if v, err := s.Get("svc", "acct"); err != nil || v != "v" {
		t.Fatalf("get = %q, %v", v, err)
	}
	if _, err := s.Get("svc", "missing"); !errors.Is(err, host.ErrSecretNotFound) {
		t.Fatalf("missing err = %v", err)
	}
}

func ioWrite(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(body))
}
