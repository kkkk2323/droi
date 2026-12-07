package proxy

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kkkk2323/droi/apps/native/pkg/llmproxy/config"
	"github.com/kkkk2323/droi/apps/native/pkg/llmproxy/diag"
	"github.com/kkkk2323/droi/apps/native/pkg/llmproxy/keys"
)

type mismatchRouter struct{}

func (mismatchRouter) Route(sessionID, presentedKey, model string) (string, string, bool) {
	// Return mismatched wantPool="core" even for a Standard-only model.
	return presentedKey, keys.PoolCore, false
}

func (mismatchRouter) EvictAndSwitch(sessionID, failedKey, model, reason string, evictAll bool) string {
	return ""
}

func TestProxy429CoolsRequestedPoolNotWantPool(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":"rate_limit"}`))
	}))
	defer upstream.Close()

	cfg := config.New()
	k := "fk-pool-key-1111111111"
	rot := keys.NewKeyRotator(cfg, []string{k})
	stdPct := 10.0
	corePct := 10.0
	rot.SetUsageForTest(&keys.KeyUsage{
		Key:             k,
		StandardPercent: &stdPct,
		CorePercent:     &corePct,
	})

	px := NewProxy(upstream.URL, rot, nil)
	px.SetSessionRouter(mismatchRouter{})
	base, err := px.Start("127.0.0.1", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer px.Shutdown(context.Background())

	req, _ := http.NewRequest(http.MethodPost, base+"/api/llm/a/v1/messages", bytes.NewBufferString(`{"model":"claude-sonnet-4-5"}`))
	req.Header.Set("Authorization", "Bearer "+k)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	if rot.CanServePool(k, keys.PoolStandard) {
		t.Fatal("Standard pool should be cooled down after 429 on Standard model")
	}
	if !rot.CanServePool(k, keys.PoolCore) {
		t.Fatal("Core pool was erroneously cooled instead of Standard pool")
	}
}

type staticSessions struct{}

func (staticSessions) ListOpenedSessions(context.Context) ([]OpenedSession, error) {
	return []OpenedSession{{SessionID: "s1", WorkingState: "idle"}}, nil
}

func TestCacheWarmerObserveDoesNotScheduleWhenSetModeOffRaces(t *testing.T) {
	cfg := CacheWarmingConfig{Mode: CacheWarmingIdle, MinTokens: 100, MaxTokens: 1, MaxSessions: 4}
	rot := keys.NewKeyRotator(config.New(), []string{"fk-k1"})
	w := NewCacheWarmer(cfg, rot, staticSessions{}, nil, diag.NewRecorder(16))
	defer w.Stop()

	hdr := http.Header{}
	hdr.Set(sessionIDHeader, "s1")
	wire := []byte(agentRequestJSON)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for range 50 {
			w.Observe(warmCapture{
				sessionID: "s1",
				upstream:  "http://127.0.0.1:1",
				path:      "/v1/messages",
				header:    hdr,
				wire:      wire,
				model:     "claude-sonnet-4-5",
				key:       "fk-k1",
				usage:     diag.TokenUsage{Input: 500, CacheRead: 400},
				sentAt:    time.Now(),
			})
		}
	}()
	go func() {
		defer wg.Done()
		for range 50 {
			_ = w.SetMode(CacheWarmingOff)
			_ = w.SetMode(CacheWarmingIdle)
		}
	}()
	wg.Wait()

	_ = w.SetMode(CacheWarmingOff)
	w.Observe(warmCapture{
		sessionID: "s1",
		upstream:  "http://127.0.0.1:1",
		path:      "/v1/messages",
		header:    hdr,
		wire:      wire,
		model:     "claude-sonnet-4-5",
		key:       "fk-k1",
		usage:     diag.TokenUsage{Input: 500, CacheRead: 400},
		sentAt:    time.Now(),
	})
	if st := w.Status(); st.Mode == CacheWarmingOff && len(st.Sessions) != 0 {
		t.Fatalf("scheduled warm entry while mode=off: %+v", st.Sessions)
	}
}

func TestCacheWarmerFireAndProbeSingleFlight(t *testing.T) {
	entered := make(chan struct{}, 4)
	release := make(chan struct{})
	var inflight atomic.Int32
	var maxInflight atomic.Int32

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := inflight.Add(1)
		for {
			cur := maxInflight.Load()
			if n <= cur || maxInflight.CompareAndSwap(cur, n) {
				break
			}
		}
		defer inflight.Add(-1)
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"usage":{"input_tokens":500,"cache_read_input_tokens":450,"cache_creation_input_tokens":0}}`))
	}))
	defer upstream.Close()

	cfg := CacheWarmingConfig{Mode: CacheWarmingIdle, MinTokens: 100, MaxTokens: 1, MaxSessions: 4}
	rot := keys.NewKeyRotator(config.New(), []string{"fk-k1"})
	w := NewCacheWarmer(cfg, rot, staticSessions{}, nil, diag.NewRecorder(16))
	defer w.Stop()

	hdr := http.Header{}
	hdr.Set(sessionIDHeader, "s1")
	wire := []byte(agentRequestJSON)
	w.Observe(warmCapture{
		sessionID: "s1",
		upstream:  upstream.URL,
		path:      "/v1/messages",
		header:    hdr,
		wire:      wire,
		model:     "claude-opus-5-5",
		key:       "fk-k1",
		usage:     diag.TokenUsage{Input: 500, CacheRead: 400},
		sentAt:    time.Now(),
	})

	w.mu.Lock()
	e := w.entries["s1"]
	w.mu.Unlock()
	if e == nil {
		t.Fatal("Observe did not store warmEntry")
	}
	fireDone := make(chan struct{})
	go func() {
		w.fire(e)
		close(fireDone)
	}()
	<-entered

	_, err := w.Probe(context.Background(), "s1", 1)
	if !errors.Is(err, errWarmInProgress) {
		t.Fatalf("Probe during active fire got err=%v, want %v", err, errWarmInProgress)
	}
	close(release)
	<-fireDone
	if maxInflight.Load() != 1 {
		t.Fatalf("maxInflight=%d, want 1", maxInflight.Load())
	}
}
