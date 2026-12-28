package automationwork

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
)

type webhookTestStarter struct {
	mu      sync.Mutex
	started []RunSpec
	ch      chan RunSpec
	err     error
}

func newWebhookTestStarter() *webhookTestStarter {
	return &webhookTestStarter{ch: make(chan RunSpec, 16)}
}

func (b *webhookTestStarter) Start(_ context.Context, run RunSpec) (string, error) {
	b.mu.Lock()
	err := b.err
	if err == nil {
		b.started = append(b.started, run)
	}
	b.mu.Unlock()
	if err != nil {
		return "", err
	}
	b.ch <- run
	return "sess-" + run.RunID, nil
}

func (b *webhookTestStarter) waitStart(t *testing.T) RunSpec {
	t.Helper()
	select {
	case r := <-b.ch:
		return r
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for webhook run to start")
		return RunSpec{}
	}
}

func TestWebhookConcurrencyCoalescingAndDedup(t *testing.T) {
	dir := t.TempDir()
	st := newWebhookTestStarter()
	s := New(Config{Dir: dir, Starter: st, Hold: func() func() { return func() {} }})
	defer s.Close()

	saved, err := s.Save(automations.Automation{
		Name:            "PR Auto-Review",
		TriggerMode:     automations.TriggerModeWebhook,
		WebhookProvider: automations.WebhookProviderGit,
		MaxConcurrency:  2,
		Prompt:          "Review this PR.",
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}

	ev1 := automations.WebhookEvent{
		Platform: "github", EventType: "pull_request", Action: "opened",
		Repo: "org/a", PRNumber: 1, HeadSHA: "sha1",
		PRKey: "github:org/a#1", EventKey: "github:org/a#1@sha1",
		Summary: "github: org/a #1 (opened)",
	}
	ev2 := automations.WebhookEvent{
		Platform: "codeup", EventType: "merge_request", Action: "open",
		Repo: "100", PRNumber: 2, HeadSHA: "sha2",
		PRKey: "codeup:100!2", EventKey: "codeup:100!2@sha2",
		Summary: "codeup: repo !2 (open)",
	}
	ev3 := automations.WebhookEvent{
		Platform: "github", EventType: "pull_request", Action: "opened",
		Repo: "org/c", PRNumber: 3, HeadSHA: "sha3",
		PRKey: "github:org/c#3", EventKey: "github:org/c#3@sha3",
		Summary: "github: org/c #3 (opened)",
	}

	// PR #1 and PR #2 start immediately in parallel (MaxConcurrency=2).
	r1, err := s.TriggerWebhook(saved.ID, ev1)
	if err != nil || r1.Status != "dispatched" {
		t.Fatalf("TriggerWebhook ev1 = (%+v, %v)", r1, err)
	}
	spec1 := st.waitStart(t)
	if !strings.Contains(spec1.Prompt, "platform: github") || !strings.Contains(spec1.Prompt, "Review this PR.") {
		t.Fatalf("unexpected injected prompt:\n%s", spec1.Prompt)
	}

	// Duplicate retry of ev1 while in-flight is deduplicated.
	dup, err := s.TriggerWebhook(saved.ID, ev1)
	if err != nil || dup.Status != "deduped" {
		t.Fatalf("expected duplicate for in-flight ev1, got (%+v, %v)", dup, err)
	}

	r2, err := s.TriggerWebhook(saved.ID, ev2)
	if err != nil || r2.Status != "dispatched" {
		t.Fatalf("TriggerWebhook ev2 = (%+v, %v)", r2, err)
	}
	spec2 := st.waitStart(t)

	// PR #3 exceeds MaxConcurrency=2 and queues.
	r3, err := s.TriggerWebhook(saved.ID, ev3)
	if err != nil || r3.Status != "queued" {
		t.Fatalf("expected ev3 queued, got (%+v, %v)", r3, err)
	}

	// Two rapid pushes on PR #1 while sha1 is still running: sha1b is coalesced
	// and replaced by sha1c so only sha1c runs once sha1 finishes.
	ev1b := ev1
	ev1b.Action, ev1b.HeadSHA, ev1b.EventKey = "synchronize", "sha1b", "github:org/a#1@sha1b"
	ev1c := ev1
	ev1c.Action, ev1c.HeadSHA, ev1c.EventKey = "synchronize", "sha1c", "github:org/a#1@sha1c"
	if q1, err := s.TriggerWebhook(saved.ID, ev1b); err != nil || q1.Status != "queued" {
		t.Fatalf("expected ev1b queued, got (%+v, %v)", q1, err)
	}
	if q2, err := s.TriggerWebhook(saved.ID, ev1c); err != nil || q2.Status != "queued" {
		t.Fatalf("expected ev1c queued, got (%+v, %v)", q2, err)
	}

	// Finish PR #2 -> PR #3 should drain first (PR #1 is still busy).
	s.Finished(spec2.RunID, automations.RunSucceeded, "")
	spec3 := st.waitStart(t)
	if !strings.Contains(spec3.Title, "#3") {
		t.Fatalf("expected PR #3 to drain next, got %q", spec3.Title)
	}

	// Finish PR #1 -> coalesced sha1c drains (sha1b was skipped).
	s.Finished(spec1.RunID, automations.RunSucceeded, "")
	spec1c := st.waitStart(t)
	if !strings.Contains(spec1c.Prompt, "head_sha: sha1c") {
		t.Fatalf("expected coalesced sha1c, got:\n%s", spec1c.Prompt)
	}
	s.Finished(spec3.RunID, automations.RunSucceeded, "")
	s.Finished(spec1c.RunID, automations.RunSucceeded, "")

	// Restart a fresh Scheduler on the same Dir: sha1 is still remembered in seen-events.json.
	s2 := New(Config{Dir: dir, Starter: st, Hold: func() func() { return func() {} }})
	defer s2.Close()
	afterRestart, err := s2.TriggerWebhook(saved.ID, ev1)
	if err != nil || afterRestart.Status != "deduped" {
		t.Fatalf("expected persisted duplicate after restart, got (%+v, %v)", afterRestart, err)
	}

	// Pausing prevents webhook execution.
	if err := s2.SetPaused(saved.ID, true); err != nil {
		t.Fatalf("SetPaused: %v", err)
	}
	ev4 := ev3
	ev4.HeadSHA, ev4.EventKey = "sha4", "github:org/c#3@sha4"
	pausedRes, err := s2.TriggerWebhook(saved.ID, ev4)
	if err != nil || pausedRes.Status != "skipped" {
		t.Fatalf("expected paused status, got (%+v, %v)", pausedRes, err)
	}
}

func TestGatewayHostDeliverWebhookGitHubAndCodeup(t *testing.T) {
	dir := t.TempDir()
	st := newWebhookTestStarter()
	s := New(Config{Dir: dir, Starter: st, Hold: func() func() { return func() {} }})
	defer s.Close()
	gh := &GatewayHost{Scheduler: s}

	saved, err := s.Save(automations.Automation{
		Name:            "Cross-platform Review",
		TriggerMode:     automations.TriggerModeWebhook,
		WebhookProvider: automations.WebhookProviderGit,
		Prompt:          "Review PR.",
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	secret, err := s.WebhookSecret(saved.ID)
	if err != nil || secret == "" {
		t.Fatalf("WebhookSecret: %q %v", secret, err)
	}

	// Bad signature -> 401.
	badHeaders := http.Header{}
	badHeaders.Set("X-GitHub-Event", "pull_request")
	badHeaders.Set("X-Hub-Signature-256", "sha256=0000000000000000000000000000000000000000000000000000000000000000")
	if _, status, err := gh.DeliverWebhook(context.Background(), saved.ID, badHeaders, nil, []byte(`{}`)); err == nil || status != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad signature, got status=%d err=%v", status, err)
	}

	// Valid GitHub opened PR -> 202 accepted.
	ghBody := []byte(`{"action":"opened","number":10,"repository":{"full_name":"a/b","name":"b"},"pull_request":{"number":10,"title":"t","html_url":"https://github.com/a/b/pull/10","draft":false,"head":{"ref":"f","sha":"1111111"},"base":{"ref":"main"}}}`)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(ghBody)
	ghHeaders := http.Header{}
	ghHeaders.Set("X-GitHub-Event", "pull_request")
	ghHeaders.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	deliv, status, err := gh.DeliverWebhook(context.Background(), saved.ID, ghHeaders, nil, ghBody)
	if err != nil || status != http.StatusAccepted || deliv.Status != "dispatched" {
		t.Fatalf("GitHub DeliverWebhook = (%+v, %d, %v)", deliv, status, err)
	}
	specGH := st.waitStart(t)
	s.Finished(specGH.RunID, automations.RunSucceeded, "")

	// Valid Codeup open MR -> 202 accepted on the SAME automation!
	cuBody := []byte(`{"object_kind":"merge_request","repository":{"name":"ops"},"user":{"name":"Clive"},"object_attributes":{"action":"open","work_in_progress":false,"local_id":5,"project_id":88,"title":"fix","source_branch":"fix","target_branch":"main","url":"https://codeup.aliyun.com/org/ops/change/5","last_commit":{"id":"2222222"}}}`)
	cuHeaders := http.Header{}
	cuHeaders.Set("Codeup-Event", "Merge Request Hook")
	cuHeaders.Set("X-Codeup-Token", secret)
	deliv2, status2, err2 := gh.DeliverWebhook(context.Background(), saved.ID, cuHeaders, nil, cuBody)
	if err2 != nil || status2 != http.StatusAccepted || deliv2.Status != "dispatched" {
		t.Fatalf("Codeup DeliverWebhook = (%+v, %d, %v)", deliv2, status2, err2)
	}
	specCU := st.waitStart(t)
	s.Finished(specCU.RunID, automations.RunSucceeded, "")
}
func TestWebhookCommentNotCoalescedByPush(t *testing.T) {
	dir := t.TempDir()
	st := newWebhookTestStarter()
	s := New(Config{Dir: dir, Starter: st, Hold: func() func() { return func() {} }})
	defer s.Close()

	saved, err := s.Save(automations.Automation{
		Name:            "PR Review",
		TriggerMode:     automations.TriggerModeWebhook,
		WebhookProvider: automations.WebhookProviderGit,
		MaxConcurrency:  1,
		Prompt:          "Review.",
	})
	if err != nil {
		t.Fatal(err)
	}

	push1 := automations.WebhookEvent{
		Platform: "github", EventType: "pull_request", Action: "opened",
		Repo: "org/a", PRNumber: 1, HeadSHA: "sha1",
		PRKey: "github:org/a#1", EventKey: "github:org/a#1@sha1",
	}
	comment := automations.WebhookEvent{
		Platform: "github", EventType: "issue_comment", Action: "comment",
		Repo: "org/a", PRNumber: 1, CommentBody: "@droi check error handling",
		PRKey: "github:org/a#1", EventKey: "github:org/a#1#comment-10",
	}
	push2 := automations.WebhookEvent{
		Platform: "github", EventType: "pull_request", Action: "synchronize",
		Repo: "org/a", PRNumber: 1, HeadSHA: "sha2",
		PRKey: "github:org/a#1", EventKey: "github:org/a#1@sha2",
	}

	if _, err := s.TriggerWebhook(saved.ID, push1); err != nil {
		t.Fatal(err)
	}
	spec1 := st.waitStart(t)
	if res, err := s.TriggerWebhook(saved.ID, comment); err != nil || res.Status != "queued" {
		t.Fatalf("comment = (%+v, %v)", res, err)
	}
	if res, err := s.TriggerWebhook(saved.ID, push2); err != nil || res.Status != "queued" {
		t.Fatalf("push2 = (%+v, %v)", res, err)
	}

	// Comment must run next (not overwritten by push2), then push2 runs after comment finishes.
	s.Finished(spec1.RunID, automations.RunSucceeded, "")
	specComment := st.waitStart(t)
	if !strings.Contains(specComment.Prompt, "check error handling") {
		t.Fatalf("expected comment trigger to run, got:\n%s", specComment.Prompt)
	}
	s.Finished(specComment.RunID, automations.RunSucceeded, "")
	specPush2 := st.waitStart(t)
	if !strings.Contains(specPush2.Prompt, "head_sha: sha2") {
		t.Fatalf("expected push2 to run after comment, got:\n%s", specPush2.Prompt)
	}
	s.Finished(specPush2.RunID, automations.RunSucceeded, "")
}

func TestWebhookQueueFullRejectsWith429(t *testing.T) {
	dir := t.TempDir()
	st := newWebhookTestStarter()
	s := New(Config{Dir: dir, Starter: st, Hold: func() func() { return func() {} }})
	defer s.Close()
	gh := &GatewayHost{Scheduler: s}

	saved, err := s.Save(automations.Automation{
		Name:            "PR Review",
		TriggerMode:     automations.TriggerModeWebhook,
		WebhookProvider: automations.WebhookProviderCodeup,
		MaxConcurrency:  1,
		Prompt:          "Review.",
	})
	if err != nil {
		t.Fatal(err)
	}
	secret, err := s.WebhookSecret(saved.ID)
	if err != nil {
		t.Fatal(err)
	}

	// Occupy the single active slot.
	activeEv := automations.WebhookEvent{
		Platform: "codeup", EventType: "merge_request", Action: "open",
		Repo: "1", PRNumber: 1, HeadSHA: "sha-0",
		PRKey: "codeup:1!1", EventKey: "codeup:1!1@sha-0",
	}
	if _, err := s.TriggerWebhook(saved.ID, activeEv); err != nil {
		t.Fatal(err)
	}
	spec0 := st.waitStart(t)

	// Fill all 64 queue slots with distinct PRs.
	for i := 2; i <= maxPendingWebhooks+1; i++ {
		ev := automations.WebhookEvent{
			Platform: "codeup", EventType: "merge_request", Action: "open",
			Repo: "1", PRNumber: i, HeadSHA: "sha",
			PRKey:    "codeup:1!" + strings.Repeat("x", 0) + time.Duration(i).String(),
			EventKey: "codeup:1!ev-" + time.Duration(i).String(),
		}
		res, err := s.TriggerWebhook(saved.ID, ev)
		if err != nil || res.Status != "queued" {
			t.Fatalf("item %d = (%+v, %v)", i, res, err)
		}
	}

	// The 65th distinct PR must be rejected with HTTP 429.
	overflowBody := []byte(`{"object_kind":"merge_request","repository":{"name":"ops"},"user":{"name":"Clive"},"object_attributes":{"action":"open","work_in_progress":false,"local_id":999,"project_id":1,"title":"overflow","source_branch":"f","target_branch":"main","url":"https://codeup.aliyun.com/org/ops/change/999","last_commit":{"id":"overflowsha"}}}`)
	h := http.Header{}
	h.Set("Codeup-Event", "Merge Request Hook")
	h.Set("X-Codeup-Token", secret)
	if _, status, err := gh.DeliverWebhook(context.Background(), saved.ID, h, nil, overflowBody); err == nil || status != http.StatusTooManyRequests {
		t.Fatalf("expected 429 when queue full, got status=%d err=%v", status, err)
	}

	s.Finished(spec0.RunID, automations.RunSucceeded, "")
}

func TestWebhookPausePreservesPendingAndResumeDrains(t *testing.T) {
	dir := t.TempDir()
	st := newWebhookTestStarter()
	s := New(Config{Dir: dir, Starter: st, Hold: func() func() { return func() {} }})
	defer s.Close()

	saved, err := s.Save(automations.Automation{
		Name:            "PR Review",
		TriggerMode:     automations.TriggerModeWebhook,
		WebhookProvider: automations.WebhookProviderGit,
		MaxConcurrency:  1,
		Prompt:          "Review.",
	})
	if err != nil {
		t.Fatal(err)
	}
	ev1 := automations.WebhookEvent{
		Platform: "github", EventType: "pull_request", Action: "opened",
		Repo: "org/a", PRNumber: 1, HeadSHA: "sha1",
		PRKey: "github:org/a#1", EventKey: "github:org/a#1@sha1",
	}
	ev2 := automations.WebhookEvent{
		Platform: "github", EventType: "pull_request", Action: "opened",
		Repo: "org/a", PRNumber: 2, HeadSHA: "sha2",
		PRKey: "github:org/a#2", EventKey: "github:org/a#2@sha2",
	}
	if _, err := s.TriggerWebhook(saved.ID, ev1); err != nil {
		t.Fatal(err)
	}
	spec1 := st.waitStart(t)
	if res, err := s.TriggerWebhook(saved.ID, ev2); err != nil || res.Status != "queued" {
		t.Fatalf("ev2 = (%+v, %v)", res, err)
	}

	// Pause, then finish ev1: ev2 must remain queued and NOT start while paused.
	if err := s.SetPaused(saved.ID, true); err != nil {
		t.Fatal(err)
	}
	s.Finished(spec1.RunID, automations.RunSucceeded, "")
	select {
	case unexpected := <-st.ch:
		t.Fatalf("queued webhook started while paused: %+v", unexpected)
	case <-time.After(100 * time.Millisecond):
	}

	// Resume: ev2 must drain and start immediately.
	if err := s.SetPaused(saved.ID, false); err != nil {
		t.Fatal(err)
	}
	spec2 := st.waitStart(t)
	if !strings.Contains(spec2.Prompt, "head_sha: sha2") {
		t.Fatalf("expected ev2 after resume, got:\n%s", spec2.Prompt)
	}
	s.Finished(spec2.RunID, automations.RunSucceeded, "")
}

func TestWebhookUnavailableRetriesAfterBackoffOnTick(t *testing.T) {
	dir := t.TempDir()
	st := newWebhookTestStarter()
	st.err = ErrUnavailable
	now := time.Date(2026, 4, 20, 10, 0, 0, 0, time.UTC)
	var nowMu sync.Mutex
	s := New(Config{
		Dir:     dir,
		Starter: st,
		Hold:    func() func() { return func() {} },
		Now: func() time.Time {
			nowMu.Lock()
			defer nowMu.Unlock()
			return now
		},
	})
	defer s.Close()

	saved, err := s.Save(automations.Automation{
		Name:            "PR Review",
		TriggerMode:     automations.TriggerModeWebhook,
		WebhookProvider: automations.WebhookProviderGit,
		Prompt:          "Review.",
	})
	if err != nil {
		t.Fatal(err)
	}
	ev := automations.WebhookEvent{
		Platform: "github", EventType: "pull_request", Action: "opened",
		Repo: "org/a", PRNumber: 1, HeadSHA: "sha-retry",
		PRKey: "github:org/a#1", EventKey: "github:org/a#1@sha-retry",
	}
	if _, err := s.TriggerWebhook(saved.ID, ev); err != nil {
		t.Fatal(err)
	}

	// Wait for the initial attempt to hit ErrUnavailable and re-queue.
	deadline := time.Now().Add(2 * time.Second)
	for {
		s.mu.Lock()
		nPend := len(s.pending[saved.ID])
		nAct := len(s.active[saved.ID])
		s.mu.Unlock()
		if nPend == 1 && nAct == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected failed start to requeue, pending=%d active=%d", nPend, nAct)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Daemon recovers; tick before backoff must not start yet.
	st.mu.Lock()
	st.err = nil
	st.mu.Unlock()
	s.tick(context.Background()).Wait()
	select {
	case unexpected := <-st.ch:
		t.Fatalf("retried before backoff elapsed: %+v", unexpected)
	case <-time.After(50 * time.Millisecond):
	}

	// Advance clock by 1 minute and tick -> event retries and starts.
	nowMu.Lock()
	now = now.Add(time.Minute)
	nowMu.Unlock()
	s.tick(context.Background()).Wait()
	spec := st.waitStart(t)
	if !strings.Contains(spec.Prompt, "head_sha: sha-retry") {
		t.Fatalf("unexpected retried spec: %+v", spec)
	}
	s.Finished(spec.RunID, automations.RunSucceeded, "")
}

func TestWebhookUpdateDrainsWhenConcurrencyRaisedAndRunsSortByStartedAt(t *testing.T) {
	dir := t.TempDir()
	st := newWebhookTestStarter()
	base := time.Date(2026, 4, 20, 12, 0, 0, 0, time.UTC)
	var step int
	var clockMu sync.Mutex
	s := New(Config{
		Dir:     dir,
		Starter: st,
		Hold:    func() func() { return func() {} },
		Now: func() time.Time {
			clockMu.Lock()
			defer clockMu.Unlock()
			step++
			return base.Add(time.Duration(step) * time.Second)
		},
	})
	defer s.Close()

	saved, err := s.Save(automations.Automation{
		Name:            "PR Review",
		TriggerMode:     automations.TriggerModeWebhook,
		WebhookProvider: automations.WebhookProviderGit,
		MaxConcurrency:  1,
		Prompt:          "Review.",
	})
	if err != nil {
		t.Fatal(err)
	}
	ev1 := automations.WebhookEvent{
		Platform: "github", EventType: "pull_request", Action: "opened",
		Repo: "org/a", PRNumber: 1, HeadSHA: "sha1",
		PRKey: "github:org/a#1", EventKey: "github:org/a#1@sha1",
	}
	ev2 := automations.WebhookEvent{
		Platform: "github", EventType: "pull_request", Action: "opened",
		Repo: "org/a", PRNumber: 2, HeadSHA: "sha2",
		PRKey: "github:org/a#2", EventKey: "github:org/a#2@sha2",
	}
	if _, err := s.TriggerWebhook(saved.ID, ev1); err != nil {
		t.Fatal(err)
	}
	spec1 := st.waitStart(t)
	if res, err := s.TriggerWebhook(saved.ID, ev2); err != nil || res.Status != "queued" {
		t.Fatalf("ev2 = (%+v, %v)", res, err)
	}

	// Raising MaxConcurrency to 2 via Update must immediately drain ev2.
	if _, err := s.Update(saved.ID, func(old automations.Automation) (automations.Automation, error) {
		old.MaxConcurrency = 2
		return old, nil
	}); err != nil {
		t.Fatal(err)
	}
	spec2 := st.waitStart(t)

	// Wait for both Start calls to finish recording before completing runs out of order.
	s.wg.Wait()
	// Finish ev2 BEFORE ev1 (out-of-order completion).
	s.Finished(spec2.RunID, automations.RunSucceeded, "")
	s.Finished(spec1.RunID, automations.RunSucceeded, "")

	runs, err := s.Runs(saved.ID, 10)
	if err != nil || len(runs) != 2 {
		t.Fatalf("Runs = (%+v, %v)", runs, err)
	}
	if runs[0].RunID != spec2.RunID || runs[1].RunID != spec1.RunID {
		t.Fatalf("Runs not sorted by StartedAt desc: got [%s, %s], want [%s, %s]",
			runs[0].RunID, runs[1].RunID, spec2.RunID, spec1.RunID)
	}
	list, err := s.List()
	if err != nil || len(list) != 1 || list[0].LastRun == nil || list[0].LastRun.RunID != spec2.RunID {
		t.Fatalf("Item.LastRun should be newest by StartedAt (%s), got %+v", spec2.RunID, list)
	}
}
func TestWebhookReusesSessionPerPRAndInvalidatesOnConfigChange(t *testing.T) {
	dir := t.TempDir()
	st := newWebhookTestStarter()
	s := New(Config{Dir: dir, Starter: st, Hold: func() func() { return func() {} }})
	defer s.Close()

	saved, err := s.Save(automations.Automation{
		Name:            "PR Review",
		TriggerMode:     automations.TriggerModeWebhook,
		WebhookProvider: automations.WebhookProviderGit,
		MaxConcurrency:  2,
		Model:           "model-a",
		Prompt:          "Full review prompt.",
	})
	if err != nil {
		t.Fatal(err)
	}

	ev1 := automations.WebhookEvent{
		Platform: "codeup", EventType: "merge_request", Action: "open",
		Repo: "100", PRNumber: 42, HeadSHA: "sha1",
		PRKey: "codeup:100!42", EventKey: "codeup:100!42@sha1",
	}
	if _, err := s.TriggerWebhook(saved.ID, ev1); err != nil {
		t.Fatal(err)
	}
	spec1 := st.waitStart(t)
	if spec1.ResumeSessionID != "" {
		t.Fatalf("first event should open a new session, got ResumeSessionID=%q", spec1.ResumeSessionID)
	}
	s.wg.Wait()
	s.Finished(spec1.RunID, automations.RunSucceeded, "")

	// Follow-up comment on the SAME PR must request resuming spec1's session.
	evComment := automations.WebhookEvent{
		Platform: "codeup", EventType: "note", Action: "comment",
		Repo: "100", PRNumber: 42, HeadSHA: "sha1", CommentBody: "@droi explain line 12",
		PRKey: "codeup:100!42", EventKey: "codeup:100!42#note-1",
	}
	if _, err := s.TriggerWebhook(saved.ID, evComment); err != nil {
		t.Fatal(err)
	}
	spec2 := st.waitStart(t)
	wantSession := "sess-" + spec1.RunID
	if spec2.ResumeSessionID != wantSession {
		t.Fatalf("follow-up ResumeSessionID = %q, want %q", spec2.ResumeSessionID, wantSession)
	}
	if !strings.Contains(spec2.ResumePrompt, "@droi explain line 12") || strings.Contains(spec2.ResumePrompt, "Full review prompt.") {
		t.Fatalf("unexpected follow-up ResumePrompt:\n%s", spec2.ResumePrompt)
	}
	if !strings.Contains(spec2.Prompt, "Full review prompt.") {
		t.Fatalf("fallback full Prompt must still be preserved:\n%s", spec2.Prompt)
	}
	s.wg.Wait()
	s.Finished(spec2.RunID, automations.RunSucceeded, "")

	// A different PR must open a fresh session (no cross-PR contamination).
	evOther := automations.WebhookEvent{
		Platform: "codeup", EventType: "merge_request", Action: "open",
		Repo: "100", PRNumber: 43, HeadSHA: "sha9",
		PRKey: "codeup:100!43", EventKey: "codeup:100!43@sha9",
	}
	if _, err := s.TriggerWebhook(saved.ID, evOther); err != nil {
		t.Fatal(err)
	}
	specOther := st.waitStart(t)
	if specOther.ResumeSessionID != "" {
		t.Fatalf("different PR should not reuse session, got %q", specOther.ResumeSessionID)
	}
	s.wg.Wait()
	s.Finished(specOther.RunID, automations.RunSucceeded, "")

	// After a Scheduler restart, PR #42 still remembers its session from pr-sessions.json.
	s2 := New(Config{Dir: dir, Starter: st, Hold: func() func() { return func() {} }})
	defer s2.Close()
	evPush2 := automations.WebhookEvent{
		Platform: "codeup", EventType: "merge_request", Action: "push_update",
		Repo: "100", PRNumber: 42, HeadSHA: "sha2",
		PRKey: "codeup:100!42", EventKey: "codeup:100!42@sha2",
	}
	if _, err := s2.TriggerWebhook(saved.ID, evPush2); err != nil {
		t.Fatal(err)
	}
	spec3 := st.waitStart(t)
	if spec3.ResumeSessionID != "sess-"+spec2.RunID {
		t.Fatalf("expected persisted session after restart, got %q", spec3.ResumeSessionID)
	}
	s2.wg.Wait()
	s2.Finished(spec3.RunID, automations.RunSucceeded, "")

	// Changing the Automation's Model invalidates session reuse so the new model takes effect.
	if _, err := s2.Update(saved.ID, func(old automations.Automation) (automations.Automation, error) {
		old.Model = "model-b"
		return old, nil
	}); err != nil {
		t.Fatal(err)
	}
	evPush3 := evPush2
	evPush3.HeadSHA, evPush3.EventKey = "sha3", "codeup:100!42@sha3"
	if _, err := s2.TriggerWebhook(saved.ID, evPush3); err != nil {
		t.Fatal(err)
	}
	spec4 := st.waitStart(t)
	if spec4.ResumeSessionID != "" {
		t.Fatalf("expected model change to open a fresh session, got ResumeSessionID=%q", spec4.ResumeSessionID)
	}
	s2.wg.Wait()
	s2.Finished(spec4.RunID, automations.RunSucceeded, "")
}
