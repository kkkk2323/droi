package sessionview

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/egoist/mygo/ui"
	droid "github.com/kkkk2323/droid-sdk-go"
	"github.com/kkkk2323/droid-sdk-go/controller"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
	"github.com/kkkk2323/droid-sdk-go/protocol"
	"github.com/kkkk2323/droid-sdk-go/session"

	"github.com/kkkk2323/droi/apps/native/pkg/kit"
	"github.com/kkkk2323/droi/apps/native/pkg/theme"
)

// closingProxy relays between a Controller and the Fake Daemon, and can
// answer daemon.load_session with the Daemon's CONFLICT while a Session is
// closing, as the real Daemon does until its close finishes.
type closingProxy struct {
	url string

	mu      sync.Mutex
	refuse  int
	refused int
}

func startClosingProxy(t *testing.T, target string) *closingProxy {
	t.Helper()
	p := &closingProxy{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		d, _, err := websocket.Dial(r.Context(), target, nil)
		if err != nil {
			return
		}
		defer d.CloseNow()
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		go func() {
			defer cancel()
			for {
				typ, data, err := d.Read(ctx)
				if err != nil {
					return
				}
				if err := c.Write(ctx, typ, data); err != nil {
					return
				}
			}
		}()
		for {
			typ, data, err := c.Read(ctx)
			if err != nil {
				return
			}
			if typ == websocket.MessageText {
				if reply, ok := p.intercept(data); ok {
					if err := c.Write(ctx, websocket.MessageText, reply); err != nil {
						return
					}
					continue
				}
			}
			if err := d.Write(ctx, typ, data); err != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	p.url = "ws" + strings.TrimPrefix(srv.URL, "http") + "/daemon?token=test"
	return p
}

func (p *closingProxy) refuseLoads(n int) {
	p.mu.Lock()
	p.refuse += n
	p.mu.Unlock()
}

func (p *closingProxy) refusals() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.refused
}

func (p *closingProxy) intercept(data []byte) ([]byte, bool) {
	var req struct {
		Type   string          `json:"type"`
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	if json.Unmarshal(data, &req) != nil || req.Type != "request" || req.Method != protocol.MethodLoadSession {
		return nil, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.refuse <= 0 {
		return nil, false
	}
	p.refuse--
	p.refused++
	reply, _ := json.Marshal(map[string]any{
		"jsonrpc":           "2.0",
		"factoryApiVersion": "1.0.0",
		"type":              "response",
		"id":                req.ID,
		"error":             map[string]any{"code": sessionClosingCode, "message": "The session is closing"},
	})
	return reply, true
}

// An Automation closes its run's Session the moment the turn ends, and the
// Daemon tells its Clients before the close finishes. The page reloads the
// Session, which the Daemon refuses with CONFLICT while the close runs: the
// reload must wait for the close and load the Session, not show the error.
func TestASessionClosedWhileClosingStillReloads(t *testing.T) {
	ui.TakeTurn(t)
	theme.RegisterFonts()
	sc := fakedaemon.Scenario{Sessions: []fakedaemon.SessionSpec{{
		Title: "Deploy", Cwd: "/Users/dev/acme-web",
		Messages: []fakedaemon.Message{{Role: "user", Text: "hi"}},
	}}}
	d := fakedaemon.Start(t, sc)
	id := d.Sessions[0].SessionID
	px := startClosingProxy(t, d.URL)
	ctl := controller.New(controller.Config{
		URL:                 px.url,
		Credential:          func(context.Context) (*droid.Credential, error) { return &droid.Credential{APIKey: "fk-test"}, nil },
		DefaultMessageLimit: LoadedMessageLimit,
	})
	t.Cleanup(func() { ctl.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := ctl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	k := kit.New(theme.Parse("light"), theme.FontChoice(""), theme.TextSize(""), 1)
	v := New(id, Env{
		Controller: ctl,
		Ctx:        context.Background(),
		Kit:        func() *kit.Kit { return k },
	})
	v.Open()
	tt := ui.NewTesterWith(func() {
		k.BindTheme()
		v.Build(nil)
	}, 900, 640, ui.TesterOptions{Now: time.Now()})
	t.Cleanup(func() { assertCleanReactive(t, tt) })
	until := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for {
			tt.Frame()
			if ok() {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("never: %s; texts %q", what, tt.Texts())
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	hasText := func(sub string) bool {
		for _, text := range tt.Texts() {
			if strings.Contains(text, sub) {
				return true
			}
		}
		return false
	}
	until("the Session loaded", func() bool { return hasText("hi") })
	px.refuseLoads(1)
	if err := d.Notify(id, map[string]any{"type": "session_closed", "timestamp": time.Now().UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	until("the Session loaded again after the close", func() bool {
		return px.refusals() == 1 && ctl.Store().LoadState(id) == session.Loaded && hasText("hi")
	})
	if hasText("The session is closing") {
		t.Fatalf("the page showed the closing error; texts %q", tt.Texts())
	}
}
