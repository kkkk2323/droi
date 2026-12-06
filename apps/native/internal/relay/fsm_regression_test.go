package relay

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestRelayAgentStalledSocketDoesNotBlockHealthySocket(t *testing.T) {
	// Local WS target: echoes messages for healthy socket, drops reads for stalled socket.
	var mu sync.Mutex
	var conns []*websocket.Conn
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		mu.Lock()
		conns = append(conns, c)
		mu.Unlock()
		if r.URL.Path == "/stalled" {
			// Stop reading client-bound frames on the phone side; keep reading on gw side
			// or simply pump frames toward client until s.out overflows.
			for range 300 {
				if err := c.Write(r.Context(), websocket.MessageText, []byte("burst")); err != nil {
					return
				}
			}
			<-r.Context().Done()
			return
		}
		for {
			typ, data, err := c.Read(r.Context())
			if err != nil {
				return
			}
			if err := c.Write(r.Context(), typ, data); err != nil {
				return
			}
		}
	}))
	defer gw.Close()

	srv := NewServer(ServerOptions{Stall: 5 * time.Second, Logf: t.Logf})
	rs := httptest.NewServer(srv)

	ctx, cancel := context.WithCancel(context.Background())
	id := "abcdefghijklmnopqrstuvwx"
	a := NewAgent(AgentOptions{URL: rs.URL, ID: id, Target: gw.URL})
	agentDone := make(chan struct{})
	go func() {
		a.Run(ctx)
		close(agentDone)
	}()
	defer func() {
		cancel()
		srv.Close()
		<-agentDone
		rs.Close()
	}()

	deadline := time.Now().Add(5 * time.Second)
	for a.State().Status != Connected {
		if time.Now().After(deadline) {
			t.Fatalf("agent never connected: %+v", a.State())
		}
		time.Sleep(10 * time.Millisecond)
	}

	wsBase := "ws" + strings.TrimPrefix(ClientBase(rs.URL, id), "http")
	// Open stalled socket and NEVER call Read on it so tunnel's localSocket.out fills (>256).
	stalledConn, _, err := websocket.Dial(ctx, wsBase+"/stalled", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer stalledConn.CloseNow()

	// Wait briefly for the 300 burst frames to fill/overflow localSocket.out (cap 256).
	time.Sleep(150 * time.Millisecond)

	// Healthy socket must still open and echo promptly without tunnel deadlock.
	hCtx, hCancel := context.WithTimeout(ctx, 2*time.Second)
	defer hCancel()
	healthyConn, _, err := websocket.Dial(hCtx, wsBase+"/healthy", nil)
	if err != nil {
		t.Fatalf("healthy socket blocked by stalled socket: %v", err)
	}
	defer healthyConn.CloseNow()
	if err := healthyConn.Write(hCtx, websocket.MessageText, []byte("ping")); err != nil {
		t.Fatal(err)
	}
	_, msg, err := healthyConn.Read(hCtx)
	if err != nil || string(msg) != "ping" {
		t.Fatalf("healthy socket read got (%q, %v), want ping", msg, err)
	}
}

type failingReader struct {
	sent bool
}

func (f *failingReader) Read(p []byte) (int, error) {
	if !f.sent {
		f.sent = true
		copy(p, "chunk")
		return 5, nil
	}
	return 0, errors.New("boom")
}

func (f *failingReader) Close() error { return nil }

func TestRelayServerUploadErrorDoesNotHangServeHTTP(t *testing.T) {
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer gw.Close()

	srv := NewServer(ServerOptions{Stall: 5 * time.Second, Logf: t.Logf})
	rs := httptest.NewServer(srv)

	ctx, cancel := context.WithCancel(context.Background())
	id := "abcdefghijklmnopqrstuvwx"
	a := NewAgent(AgentOptions{URL: rs.URL, ID: id, Target: gw.URL})
	agentDone := make(chan struct{})
	go func() {
		a.Run(ctx)
		close(agentDone)
	}()
	defer func() {
		cancel()
		srv.Close()
		<-agentDone
		rs.Close()
	}()
	for a.State().Status != Connected {
		time.Sleep(10 * time.Millisecond)
	}

	srv.mu.Lock()
	ag := srv.agents[TokenHash(id)]
	srv.mu.Unlock()
	if ag == nil {
		t.Fatal("missing serverAgent")
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, ClientBase(rs.URL, id)+"/upload", &failingReader{})
	req.ContentLength = -1

	done := make(chan struct{})
	go func() {
		ag.serveHTTP(rec, req, "/upload")
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("serveHTTP hung on r.Body.Read non-EOF error")
	}
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status=%d, want 502", rec.Code)
	}
}

func TestRelayServerRefundCreditBoundedUnderRace(t *testing.T) {
	req := &tunnelRequest{credited: make(chan struct{}, 1)}
	req.credit.Store(bodyWindow)

	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 500 {
				req.credit.Add(-1)
				if got := req.credit.Load(); got > bodyWindow {
					t.Errorf("credit overflowed: %d > %d", got, bodyWindow)
				}
			}
		})
		wg.Go(func() {
			for range 500 {
				req.refund(3)
				if got := req.credit.Load(); got > bodyWindow {
					t.Errorf("credit overflowed after refund: %d > %d", got, bodyWindow)
				}
			}
		})
	}
	wg.Wait()
}

func TestRelayServerEarlySocketErrorUnblocksImmediately(t *testing.T) {
	// Target refuses WebSocket upgrade with 500 so Agent sends werr before wopened.
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "refused", http.StatusInternalServerError)
	}))
	defer gw.Close()

	srv := NewServer(ServerOptions{Stall: 5 * time.Second, Logf: t.Logf})
	rs := httptest.NewServer(srv)

	ctx, cancel := context.WithCancel(context.Background())
	id := "abcdefghijklmnopqrstuvwx"
	a := NewAgent(AgentOptions{URL: rs.URL, ID: id, Target: gw.URL})
	agentDone := make(chan struct{})
	go func() {
		a.Run(ctx)
		close(agentDone)
	}()
	defer func() {
		cancel()
		srv.Close()
		<-agentDone
		rs.Close()
	}()
	for a.State().Status != Connected {
		time.Sleep(10 * time.Millisecond)
	}

	// headTimeout is 15s; early werr must close client WS within < 2s.
	dCtx, dCancel := context.WithTimeout(ctx, 2*time.Second)
	defer dCancel()
	wsURL := "ws" + strings.TrimPrefix(ClientBase(rs.URL, id), "http") + "/ws"
	c, _, err := websocket.Dial(dCtx, wsURL, nil)
	if err != nil {
		// Dial might succeed (Accept happens before wopen) or fail if closed immediately.
		return
	}
	defer c.CloseNow()
	_, _, err = c.Read(dCtx)
	if err == nil {
		t.Fatal("expected immediate WebSocket close on werr, got message")
	}
}
