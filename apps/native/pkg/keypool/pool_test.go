package keypool

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kkkk2323/droi/apps/native/pkg/llmproxy/diag"
)

const usageBody = `{"usesTokenRateLimitsBilling": true, "limits": {
	"standard": {"fiveHour": {"usedPercent": 10, "windowEnd": "2099-06-19T15:00:00Z"}},
	"core": {"fiveHour": {"usedPercent": 5, "windowEnd": "2099-06-19T15:00:00Z"}}}}`

type factory struct {
	mu   sync.Mutex
	seen []string
	*httptest.Server
}

func (f *factory) auth() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.seen...)
}

// newFactory answers billing for every key but fk-bad, and LLM requests
// with 402 for fk-spent.
func newFactory(t *testing.T) *factory {
	f := &factory{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		switch {
		case strings.HasPrefix(r.URL.Path, "/billing"):
			if strings.Contains(auth, "fk-bad") {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			io.WriteString(w, usageBody)
		case strings.HasPrefix(r.URL.Path, "/api/llm/"):
			f.mu.Lock()
			f.seen = append(f.seen, auth)
			f.mu.Unlock()
			if auth == "Bearer fk-spent-0000000000" {
				w.WriteHeader(http.StatusPaymentRequired)
				io.WriteString(w, `{"detail":"limit"}`)
				return
			}
			io.WriteString(w, `{"usage":{"input_tokens":1,"output_tokens":1}}`)
		default:
			io.WriteString(w, `{}`)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

// private is a file only its owner reads. Windows has no mode bits; the
// user's profile folder keeps other users out.
func private(info os.FileInfo) bool {
	return runtime.GOOS == "windows" || info.Mode().Perm() == 0o600
}

func openTestPool(t *testing.T, f *factory) *Pool {
	t.Helper()
	p := Open(Options{Dir: filepath.Join(t.TempDir(), "llm"), Upstream: f.URL, UsageURL: f.URL + "/billing"})
	t.Cleanup(p.Stop)
	return p
}

func TestAddChecksTheKey(t *testing.T) {
	p := openTestPool(t, newFactory(t))
	ctx := context.Background()
	if err := p.Add(ctx, "sk-not-factory"); err == nil {
		t.Fatal("accepted a key that is not a Factory key")
	}
	if err := p.Add(ctx, "fk-bad-0000000000"); err == nil {
		t.Fatal("accepted a key Factory rejects")
	}
	if err := p.Add(ctx, "fk-good-0000000000"); err != nil {
		t.Fatal(err)
	}
	if err := p.Add(ctx, "fk-good-0000000000"); err == nil {
		t.Fatal("accepted the same key twice")
	}
	info, err := os.Stat(p.poolFile())
	if err != nil || !private(info) {
		t.Fatalf("keys.json: %v %v", info, err)
	}
	b, _ := os.ReadFile(p.poolFile())
	if !strings.Contains(string(b), "fk-good-0000000000") {
		t.Fatalf("keys.json = %s", b)
	}
	reopened := Open(Options{Dir: p.opts.Dir})
	if reopened.Len() != 1 {
		t.Fatalf("reopened pool has %d keys", reopened.Len())
	}
	if st := reopened.State(); strings.Contains(st.Keys[0].Masked, "0000000000") {
		t.Fatalf("State shows the key: %+v", st.Keys[0])
	}
	if id := KeyID(" fk-good-0000000000 "); id != reopened.State().Keys[0].ID {
		t.Fatalf("KeyID %q, State's id %q", id, reopened.State().Keys[0].ID)
	}
}

func TestStartWritesTheKeyFileAndForwards(t *testing.T) {
	f := newFactory(t)
	p := openTestPool(t, f)
	if _, err := p.Start(); err != ErrNoKeys {
		t.Fatalf("empty pool started: %v", err)
	}
	ctx := context.Background()
	for _, k := range []string{"fk-spent-0000000000", "fk-fresh-0000000000"} {
		if err := p.Add(ctx, k); err != nil {
			t.Fatal(err)
		}
	}
	base, err := p.Start()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(p.KeyFile())
	info, _ := os.Stat(p.KeyFile())
	if err != nil || string(b) != "fk-spent-0000000000" || !private(info) {
		t.Fatalf("key file %q %v %v", b, info.Mode(), err)
	}

	post := func(key string) int {
		req, _ := http.NewRequest("POST", base+"/api/llm/a/v1/messages", strings.NewReader(`{"model":"claude-opus-5-5"}`))
		req.Header.Set("Authorization", "Bearer "+key)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if got := post("fk-spent-0000000000"); got != http.StatusTooManyRequests {
		t.Fatalf("exhausted key answered %d", got)
	}
	b, _ = os.ReadFile(p.KeyFile())
	if string(b) != "fk-fresh-0000000000" {
		t.Fatalf("key file after the 402 = %q", b)
	}
	if got := post("fk-fresh-0000000000"); got != 200 {
		t.Fatalf("retry answered %d", got)
	}
	if seen := f.auth(); len(seen) != 2 || seen[0] != "Bearer fk-spent-0000000000" || seen[1] != "Bearer fk-fresh-0000000000" {
		t.Fatalf("Factory saw %v", seen)
	}
	// The request log, which the Observe page reads.
	logged := 0
	deadline := time.Now().Add(2 * time.Second)
	reader := diag.NewLogReader(p.RequestLog())
	for logged < 2 {
		if err := reader.Read(func(diag.RequestRecord) { logged++ }); err != nil {
			t.Fatal(err)
		}
		if logged < 2 && time.Now().After(deadline) {
			t.Fatalf("the request log holds %d requests", logged)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if st := p.State(); !st.Running || st.Keys[1].ID != st.CurrentID {
		t.Fatalf("state = %+v", st)
	}
}

// Scheduled opening is off until it is turned on, and stays as it was set.
func TestScheduledOpeningIsKept(t *testing.T) {
	f := newFactory(t)
	p := openTestPool(t, f)
	if err := p.Add(context.Background(), "fk-good-0000000000"); err != nil {
		t.Fatal(err)
	}
	if st := p.State(); st.ScheduledOpening || st.Opening != nil {
		t.Fatalf("a new pool: %+v", st)
	}
	if err := p.SetScheduledOpening(true); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Start(); err != nil {
		t.Fatal(err)
	}
	if st := p.State(); !st.ScheduledOpening || st.Opening == nil || st.Opening.DailyOpens == 0 {
		t.Fatalf("running: %+v", st)
	}
	if !Open(Options{Dir: p.opts.Dir}).State().ScheduledOpening {
		t.Fatal("the setting was not kept")
	}
	if err := p.SetScheduledOpening(false); err != nil {
		t.Fatal(err)
	}
	if Open(Options{Dir: p.opts.Dir}).State().ScheduledOpening {
		t.Fatal("turning it off was not kept")
	}
}

func TestManualModeKeepsTheKey(t *testing.T) {
	f := newFactory(t)
	p := openTestPool(t, f)
	ctx := context.Background()
	for _, k := range []string{"fk-spent-0000000000", "fk-fresh-0000000000"} {
		if err := p.Add(ctx, k); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.SetMode(Manual); err != nil {
		t.Fatal(err)
	}
	base, err := p.Start()
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest("POST", base+"/api/llm/a/v1/messages", strings.NewReader(`{"model":"claude-opus-5-5"}`))
	req.Header.Set("Authorization", "Bearer fk-spent-0000000000")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusPaymentRequired {
		t.Fatalf("manual mode answered %d", resp.StatusCode)
	}
	if b, _ := os.ReadFile(p.KeyFile()); string(b) != "fk-spent-0000000000" {
		t.Fatalf("key file = %q", b)
	}
	if err := p.Use(p.State().Keys[1].ID); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p.KeyFile()); string(b) != "fk-fresh-0000000000" {
		t.Fatalf("key file after Use = %q", b)
	}
	if err := p.Remove(p.State().Keys[1].ID); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p.KeyFile()); string(b) != "fk-spent-0000000000" {
		t.Fatalf("key file after removing the current key = %q", b)
	}
	if err := p.Remove(p.State().Keys[0].ID); err == nil {
		t.Fatal("removed the last key while running")
	}
}

// A key whose check is still under way when the pool starts must reach the
// rotator Start made, not only keys.json: an app that adds the company's
// keys while it opens starts the pool at the same time.
func TestAddWhileThePoolStarts(t *testing.T) {
	checking, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	f := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/billing") && strings.Contains(r.Header.Get("Authorization"), "fk-late") {
			once.Do(func() { close(checking) })
			<-release
		}
		if strings.HasPrefix(r.URL.Path, "/billing") {
			io.WriteString(w, usageBody)
			return
		}
		io.WriteString(w, `{}`)
	}))
	t.Cleanup(f.Close)
	p := Open(Options{Dir: filepath.Join(t.TempDir(), "llm"), Upstream: f.URL, UsageURL: f.URL + "/billing"})
	t.Cleanup(p.Stop)
	ctx := context.Background()
	if err := p.Add(ctx, "fk-first-0000000000"); err != nil {
		t.Fatal(err)
	}
	added := make(chan error, 1)
	go func() { added <- p.Add(ctx, "fk-late-0000000000") }()
	<-checking
	if _, err := p.Start(); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-added; err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	r := p.rotator
	p.mu.Unlock()
	if !r.Has("fk-late-0000000000") {
		t.Fatalf("the running rotator has %d keys, without the one added while it started", len(r.Keys()))
	}
	if st := p.State(); len(st.Keys) != 2 || st.Keys[1].State.Status != "ok" {
		t.Fatalf("state = %+v", st.Keys)
	}
}

func TestPlanPersistsAcrossRestartAndLogsLookupFailure(t *testing.T) {
	var failOrg bool
	var mu sync.Mutex
	f := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/billing"):
			io.WriteString(w, usageBody)
		case r.URL.Path == "/api/cli/whoami":
			io.WriteString(w, `{"orgId":"org-1"}`)
		case r.URL.Path == "/api/organization":
			mu.Lock()
			down := failOrg
			mu.Unlock()
			if down {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			io.WriteString(w, `{"organization":{"subscription":{"factoryTier":"max"}}}`)
		default:
			io.WriteString(w, `{}`)
		}
	}))
	t.Cleanup(f.Close)

	dir := filepath.Join(t.TempDir(), "llm")
	p := Open(Options{Dir: dir, Upstream: f.URL, UsageURL: f.URL + "/billing"})
	if err := p.Add(context.Background(), "fk-max-0000000000"); err != nil {
		t.Fatal(err)
	}
	if st := p.State(); len(st.Keys) != 1 || st.Keys[0].State.Plan != "max" {
		t.Fatalf("after Add: %+v", st.Keys)
	}
	b, err := os.ReadFile(p.poolFile())
	if err != nil || !strings.Contains(string(b), `"plan": "max"`) {
		t.Fatalf("keys.json did not persist plan: %v %s", err, b)
	}
	p.Stop()

	// Reopen with /api/organization failing: the persisted plan survives and
	// the failure is recorded as a diagnostic event.
	mu.Lock()
	failOrg = true
	mu.Unlock()
	reopened := Open(Options{Dir: dir, Upstream: f.URL, UsageURL: f.URL + "/billing"})
	t.Cleanup(reopened.Stop)
	if st := reopened.State(); len(st.Keys) != 1 || st.Keys[0].State.Plan != "max" {
		t.Fatalf("before Start, State lost persisted plan: %+v", st.Keys)
	}
	if _, err := reopened.Start(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		st := reopened.State()
		var sawEvent bool
		for _, ev := range st.Events {
			if ev.Kind == "plan_lookup_failed" && ev.Status == http.StatusBadGateway {
				sawEvent = true
				break
			}
		}
		if sawEvent {
			if st.Keys[0].State.Plan != "max" {
				t.Fatalf("failed startup org lookup dropped persisted plan: %+v", st.Keys[0].State)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for plan_lookup_failed event; events=%+v", st.Events)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
