package hostrun

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/internal/automationwork"
	"github.com/kkkk2323/droi/apps/native/internal/hostsession"
	"github.com/kkkk2323/droi/apps/native/internal/hosttools"
	"github.com/kkkk2323/droi/apps/native/internal/keepawake"
	"github.com/kkkk2323/droi/apps/native/internal/ownership"
	"github.com/kkkk2323/droi/apps/native/internal/workstream"
	"github.com/kkkk2323/droi/apps/native/pkg/droidhook"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/host"
	"github.com/kkkk2323/droi/apps/native/pkg/mcpserver"
	"github.com/kkkk2323/droi/apps/native/pkg/sessiontimes"
)

// Services are the Host's own features beside Memory, which the app and
// `droi host` both run: the tool servers Droi carries for them, the
// Sessions the Host starts and follows, and its Workstreams (ADR 0035, ADR
// 0036).
type Services struct {
	// Tools carries the Host features' tool servers; nil when it could not
	// listen. Register them before the Host starts its Daemon.
	Tools *hosttools.Bridge
	// Sessions starts and follows the Host's own Sessions.
	Sessions *hostsession.Runner
	// held answers the Gateway's Automation endpoints.
	held *heldAutomations
	// heldWS answers the Gateway's Workstream endpoints.
	heldWS *heldWorkstreams
	// Workstreams runs the Host's Workstreams (ADR 0036).
	Workstreams *workstream.Coordinator

	// lockTried is whether takeAutomations ran before; it runs first at
	// start, then on the one goroutine that retries.
	lockTried   bool
	wsLockTried bool

	mu        sync.Mutex
	sched     *automationwork.Scheduler
	hidden    []string
	changed   map[int]func()
	wsChanged map[int]func()
	nextSub   int
	stop      context.CancelFunc
	stopAutos func()
	stopWS    func()
	// relayAddress says where the Relay reaches this Host's Gateway, once
	// the Gateway has started; it builds the webhook URLs Automations show.
	relayAddress func() string
}

// SetRelayAddress sets where the Relay reaches this Host's Gateway, for the
// webhook URLs the Automation tools and page answer. Call it after the
// Gateway has started.
func (s *Services) SetRelayAddress(f func() string) {
	s.mu.Lock()
	s.relayAddress = f
	s.mu.Unlock()
}

// relayURL is where the Relay reaches this Host's Gateway, "" without one.
func (s *Services) relayURL() string {
	s.mu.Lock()
	f := s.relayAddress
	s.mu.Unlock()
	if f == nil {
		return ""
	}
	return f()
}

// ResolveRoute implements automationwork.RouteResolver for repository
// routers, reading the Workstreams lazily because the Automations start
// before the Workstreams do.
func (s *Services) ResolveRoute(ctx context.Context, a automations.Automation, ev automations.WebhookEvent) automationwork.RouteDecision {
	ws := s.workstreamsNow()
	if ws == nil {
		return automationwork.RouteDecision{FilteredWhy: automations.RouteReasonOwnershipUnavailable}
	}
	return ws.ResolveRoute(ctx, a, ev)
}

// OwnershipFor implements automationwork.RouteResolver.
func (s *Services) OwnershipFor(ctx context.Context, ev automations.WebhookEvent) automationwork.OwnershipResult {
	ws := s.workstreamsNow()
	if ws == nil {
		return ownership.Decision{Reason: ownership.ReasonOwnershipUnavailable}
	}
	return ws.ResolveWebhookOwnership(ctx, ev)
}

// ValidateRoute implements automationwork.RouteResolver.
func (s *Services) ValidateRoute(ctx context.Context, route automations.RouteConfig) error {
	ws := s.workstreamsNow()
	if ws == nil {
		return errors.New("Workstream sessions are not available yet.")
	}
	return ws.ValidateRoute(ctx, route)
}

// sessionDeliverer delivers an event or prompt into an existing Workstream
// Session through the Coordinator. It reads Services.Workstreams lazily:
// the Automations start before the Workstreams do, and a delivery before
// then asks the Scheduler to retry.
type sessionDeliverer struct{ s *Services }

func (d sessionDeliverer) DeliverEvent(ctx context.Context, e automationwork.EventDelivery) (string, string) {
	d.s.mu.Lock()
	ws := d.s.Workstreams
	d.s.mu.Unlock()
	if ws == nil {
		return string(automations.DeliveryQueued), "daemon_unavailable"
	}
	return ws.DeliverEvent(ctx, workstream.EventDelivery{
		DeliveryID: e.DeliveryID, Target: e.TargetSessionID, Mode: e.Mode,
		WakeText: e.WakeText, NoticeText: e.NoticeText, OnStatus: e.OnStatus,
	})
}

// StartServices starts h's Services, after host.New and before h.Start;
// h's Config reads their Overlay and ClientHiddenTools. Stop them before
// h.Stop.
func StartServices(h *host.Host) *Services {
	s := &Services{
		held:   &heldAutomations{err: gateway.ErrAutomationsElsewhere},
		heldWS: &heldWorkstreams{err: gateway.ErrWorkstreamsElsewhere},
	}
	s.heldWS.onChange = s.OnWorkstreamsChanged
	if b, err := hosttools.New(h.Executable()); err != nil {
		log.Println("droi: host tools:", err)
	} else {
		s.Tools = b
	}
	s.Sessions = hostsession.New(hostsession.Config{
		ResolveURL:           h.WaitForDaemonURL,
		Credential:           h.Credential,
		HasCredential:        h.HasCredential,
		SystemPromptAddition: h.SystemPromptAddition,
		HiddenTools:          h.HiddenTools,
		ToolMode:             func() protocol.ToolExecutionMode { return deviceToolMode(h.ToolMode()) },
		OnChange:             h.OnChange,
		Log:                  func(m string) { log.Println("[host sessions]", m) },
	})
	// Factory's own Automation tools make an Automation that syncs to
	// Factory: Droi's Sessions use Droi's.
	s.HideFromClients(automationwork.FactoryAutomationTools...)
	s.HideFromClients(automationwork.FactoryMissionTools...)
	s.HideFromClients(hosttools.Selector(workstream.ServerName)...)
	ctx, cancel := context.WithCancel(context.Background())
	s.stop = cancel
	s.Sessions.Start(ctx)
	s.startAutomations(ctx, h, filepath.Join(h.UserData(), "automations"))
	s.startWorkstreams(ctx, h, filepath.Join(h.UserData(), "workstreams"))
	return s
}

// deviceToolMode is the mode the Host's Sessions ask the Daemon for: only
// the user's choice of Direct. droid applies an asked mode to the models
// Factory lists only, where it picks Script by itself, so asking for Script
// would change nothing.
func deviceToolMode(mode string) protocol.ToolExecutionMode {
	if protocol.ToolExecutionMode(mode) == protocol.ToolExecutionModeDirectOnly {
		return protocol.ToolExecutionModeDirectOnly
	}
	return ""
}

// runHiddenTools are what an Automation's run leaves out with a droid of
// version: none before 1.2.0, whose initialize_session does not take llm
// ids and MCP selectors in disabledToolIds. A version that cannot be read
// is taken for a newer one, as the Host does for its Clients.
func runHiddenTools(version string) []string {
	readable := droidhook.CompareVersions(version, "0.0.0") >= 0
	if readable && droidhook.CompareVersions(version, "1.2.0") < 0 {
		return nil
	}
	return automationwork.RunHiddenTools()
}

// lockRetry is how often a Droi without the Automations' lock tries to
// take it again.
var lockRetry = time.Minute

// startAutomations registers the Automations' tool server, then runs the
// Automations in dir once this Droi holds their lock: at once, or when
// another Droi that held it quits.
func (s *Services) startAutomations(ctx context.Context, h *host.Host, dir string) {
	if s.Tools != nil {
		s.Tools.Register(automationwork.ServerName, s.automationTools())
	}
	if s.takeAutomations(ctx, h, dir) {
		return
	}
	every := lockRetry
	go func() {
		tick := time.NewTicker(every)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if s.takeAutomations(ctx, h, dir) {
					s.automationsChanged()
					return
				}
			}
		}
	}()
}

// automationTools is the droi-automations server over the Scheduler, which
// says another Droi runs them while this one has none.
func (s *Services) automationTools() hosttools.Server {
	return automationwork.ToolServerOf(s.Scheduler, automationwork.LocalZone)
}

func (s *Services) workstreamsNow() *workstream.Coordinator {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Workstreams
}

// automationToolAccess resolves droi-automations callers and targets through
// the Workstreams' Coordinator when it is up.
func (s *Services) automationToolAccess() automationwork.ToolAccess {
	return automationwork.ToolAccess{
		Caller: func(sessionID string) automationwork.ToolCaller {
			ws := s.workstreamsNow()
			if ws == nil || sessionID == "" {
				return automationwork.ToolCaller{Role: automationwork.CallerUnavailable}
			}
			if wsID, ok := ws.IsOrchestrator(sessionID); ok {
				current, _ := ws.ResolveSession(sessionID)
				return automationwork.ToolCaller{Role: automationwork.CallerOrchestrator, WorkstreamID: wsID, CurrentSessionID: current}
			}
			if wsID, ok := ws.IsAgent(sessionID); ok {
				current, _ := ws.ResolveSession(sessionID)
				return automationwork.ToolCaller{Role: automationwork.CallerAgent, WorkstreamID: wsID, CurrentSessionID: current}
			}
			return automationwork.ToolCaller{Role: automationwork.CallerClient, CurrentSessionID: sessionID}
		},
		Member: func(wsID, sessionID string) bool {
			ws := s.workstreamsNow()
			return ws != nil && ws.WorkstreamMember(wsID, sessionID)
		},
		Resolve: func(sessionID string) (string, string) {
			ws := s.workstreamsNow()
			if ws == nil {
				return "", "unavailable"
			}
			current, state := ws.ResolveSession(sessionID)
			return current, string(state)
		},
		WorkstreamOf: func(sessionID string) string {
			ws := s.workstreamsNow()
			if ws == nil {
				return ""
			}
			return ws.WorkstreamOf(sessionID)
		},
	}
}

// takeAutomations takes the Automations' lock and starts their Scheduler,
// or notes why not; it reports whether it is done trying.
func (s *Services) takeAutomations(ctx context.Context, h *host.Host, dir string) bool {
	release, err := automationwork.Lock(dir)
	if err != nil {
		why := gateway.ErrAutomationsElsewhere
		if !errors.Is(err, automationwork.ErrLocked) {
			why = fmt.Errorf("Droi could not open its automations: %w", err)
		}
		// held starts as ErrAutomationsElsewhere: the first result is
		// logged whatever it is.
		if s.held.set(nil, why) || !s.lockTried {
			if errors.Is(err, automationwork.ErrLocked) {
				log.Println("droi: automations: another Droi holds the Automations folder", dir)
			} else {
				log.Println("droi: automations:", err)
			}
		}
		s.lockTried = true
		return false
	}
	logf := func(m string) { log.Println("[automations]", m) }
	starter := automationwork.NewSessionStarter(s.Sessions, logf)
	sched := automationwork.New(automationwork.Config{
		Dir:     dir,
		Starter: starter,
		Hold:    keepawake.Hold,
		// DroidVersion reads the droid on disk, which the running Daemon
		// differs from only until it restarts.
		HiddenTools:  func() []string { return runHiddenTools(h.DroidVersion()) },
		Changed:      s.automationsChanged,
		RunEnded:     func(run automations.Run) { markAutomationRunEnded(h.Times, run) },
		AutoPaused:   func(a automations.Automation, reason string) { logf("paused " + a.ID + ": " + reason) },
		Deliver:      sessionDeliverer{s: s},
		RelayAddress: s.relayURL,
		Access:       s.automationToolAccess(),
		Ownership: func(ctx context.Context, ev automations.WebhookEvent) ownership.Decision {
			ws := s.workstreamsNow()
			if ws == nil {
				return ownership.Decision{Reason: ownership.ReasonOwnershipUnavailable}
			}
			return ws.ResolveWebhookOwnership(ctx, ev)
		},
		Route: s,
		Log:   logf,
	})
	starter.Attach(sched)
	s.mu.Lock()
	if ctx.Err() != nil {
		// Stopped while the lock was taken.
		s.mu.Unlock()
		starter.Close()
		release()
		return true
	}
	// The Scheduler has its own context so Services.Stop can drain the
	// Workstreams' delivery queues before closing the Scheduler.
	schedCtx, schedCancel := context.WithCancel(context.Background())
	s.sched = sched
	s.stopAutos = func() {
		schedCancel()
		sched.Close()
		starter.Close()
		release()
	}
	s.mu.Unlock()
	s.held.set(&automationwork.GatewayHost{
		Scheduler: sched,
		Log:       logf,
		ResolveTarget: func(id string) (string, string) {
			s.mu.Lock()
			ws := s.Workstreams
			s.mu.Unlock()
			if ws == nil {
				return "", "unavailable"
			}
			current, state := ws.ResolveSession(id)
			return current, string(state)
		},
		Daemon: func() (automationwork.FactoryDaemon, error) {
			cl, err := s.Sessions.Client()
			if err != nil {
				return nil, err
			}
			return cl, nil
		},
	}, nil)
	go sched.Run(schedCtx)
	return true
}

// markAutomationRunEnded records a finished Automation run's Session in the
// Host's Session Times. The run's Session is opened by the Host's own Runner,
// not a Client's Gateway socket, so its turn end never reaches noteTimes;
// marking it working and then ended makes it unread on every Client.
// Historical runs interrupted at startup never reach this callback.
func markAutomationRunEnded(times *sessiontimes.Store, run automations.Run) {
	if times == nil || run.SessionID == "" {
		return
	}
	switch run.Status {
	case automations.RunSucceeded, automations.RunFailed, automations.RunInterrupted:
	default:
		return
	}
	times.Working(run.SessionID)
	times.Ended(run.SessionID)
}

// Scheduler runs the Host's Automations (ADR 0035); nil while another Droi
// runs those of the same data folder.
func (s *Services) Scheduler() *automationwork.Scheduler {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sched
}

// OnAutomationsChanged calls fn, on a goroutine of the Scheduler's, when an
// Automation or a run changes; the returned function unsubscribes.
func (s *Services) OnAutomationsChanged(fn func()) (unsubscribe func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.changed == nil {
		s.changed = map[int]func(){}
	}
	id := s.nextSub
	s.nextSub++
	s.changed[id] = fn
	return func() {
		s.mu.Lock()
		delete(s.changed, id)
		s.mu.Unlock()
	}
}

func (s *Services) automationsChanged() {
	s.mu.Lock()
	fns := make([]func(), 0, len(s.changed))
	for _, fn := range s.changed {
		fns = append(fns, fn)
	}
	s.mu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

// OnWorkstreamsChanged calls fn, on a goroutine of the Workstreams', when
// what the Gateway lists of them changes; the returned function
// unsubscribes.
func (s *Services) OnWorkstreamsChanged(fn func()) (unsubscribe func()) {
	if s == nil {
		return func() {}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.wsChanged == nil {
		s.wsChanged = map[int]func(){}
	}
	id := s.nextSub
	s.nextSub++
	s.wsChanged[id] = fn
	return func() {
		s.mu.Lock()
		delete(s.wsChanged, id)
		s.mu.Unlock()
	}
}

func (s *Services) workstreamsChanged() {
	s.mu.Lock()
	fns := make([]func(), 0, len(s.wsChanged))
	for _, fn := range s.wsChanged {
		fns = append(fns, fn)
	}
	s.mu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

func (s *Services) startWorkstreams(ctx context.Context, h *host.Host, dir string) {
	if s.Tools != nil {
		s.Tools.Register(workstream.ServerName, s.workstreamTools())
	}
	if s.takeWorkstreams(ctx, h, dir) {
		return
	}
	every := lockRetry
	go func() {
		tick := time.NewTicker(every)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if s.takeWorkstreams(ctx, h, dir) {
					s.workstreamsChanged()
					return
				}
			}
		}
	}()
}

func (s *Services) workstreamTools() hosttools.Server {
	srv := (&workstream.Coordinator{}).Server()
	return hosttools.Server{
		Tools:    srv.Tools,
		Autonomy: srv.Autonomy,
		Call: func(ctx context.Context, tool string, args map[string]any, sessionID string) (mcpserver.Result, error) {
			s.mu.Lock()
			ws := s.Workstreams
			s.mu.Unlock()
			if ws == nil {
				return mcpserver.Result{}, errors.New("Another Droi on this computer runs the workstreams.")
			}
			return ws.Call(ctx, tool, args, sessionID)
		},
	}
}

func (s *Services) takeWorkstreams(ctx context.Context, h *host.Host, dir string) bool {
	release, err := workstream.Lock(dir)
	if err != nil {
		why := gateway.ErrWorkstreamsElsewhere
		if !errors.Is(err, workstream.ErrLocked) {
			why = fmt.Errorf("Droi could not open its workstreams: %w", err)
		}
		if s.heldWS.set(nil, why) || !s.wsLockTried {
			if errors.Is(err, workstream.ErrLocked) {
				log.Println("droi: workstreams: another Droi holds the Workstreams folder", dir)
			} else {
				log.Println("droi: workstreams:", err)
			}
		}
		s.wsLockTried = true
		return false
	}
	c := workstream.New(workstream.Config{
		Dir:          dir,
		SessionsDir:  filepath.Join(h.SharedFactoryHome(), "sessions"),
		Sessions:     s.Sessions,
		ScriptModels: h.ScriptModelList,
		Log:          func(m string) { log.Println("[workstreams]", m) },
		VisualCapture: func() workstream.VisualCapture {
			if !h.ProactiveVisualCapture() {
				return workstream.VisualCaptureOff
			}
			if !host.VisualCaptureRules(h.DroidVersion()) {
				return workstream.VisualCaptureLegacy
			}
			return workstream.VisualCaptureDroid
		},
		PauseByTargets: func(targets []string, reason string) []string {
			sched := s.Scheduler()
			if sched == nil {
				return nil
			}
			paused := sched.PauseByTargets(targets, reason)
			names := make([]string, 0, len(paused))
			for _, p := range paused {
				names = append(names, p.Name)
			}
			return names
		},
	})
	unsub := c.OnChange(s.workstreamsChanged)
	s.mu.Lock()
	if ctx.Err() != nil {
		s.mu.Unlock()
		unsub()
		c.Close()
		release()
		return true
	}
	s.Workstreams = c
	s.stopWS = func() {
		unsub()
		c.Close()
		release()
	}
	s.mu.Unlock()
	s.heldWS.set(c, nil)
	c.Start(ctx)
	return true
}

// GatewayAutomations is gateway.Options.Automations: the Automations once
// this Droi runs them; until then, ErrAutomationsElsewhere while another
// Droi does, or why their lock could not be taken.
func (s *Services) GatewayAutomations() gateway.Automations {
	if s == nil {
		return nil
	}
	return s.held
}

// heldAutomations answers the Gateway's Automation endpoints with the
// Automations this Droi runs, or with why it runs none.
type heldAutomations struct {
	mu  sync.Mutex
	au  gateway.Automations
	err error
}

// set reports whether what it answers changed.
func (h *heldAutomations) set(au gateway.Automations, err error) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	same := h.au == au && (h.err == nil) == (err == nil) && (err == nil || h.err.Error() == err.Error())
	h.au, h.err = au, err
	return !same
}

func (h *heldAutomations) get() (gateway.Automations, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.au == nil {
		return nil, h.err
	}
	return h.au, nil
}

func (h *heldAutomations) List(ctx context.Context) ([]gateway.Automation, error) {
	au, err := h.get()
	if err != nil {
		return nil, err
	}
	return au.List(ctx)
}

func (h *heldAutomations) Runs(ctx context.Context, id string, limit int) ([]gateway.AutomationRun, error) {
	au, err := h.get()
	if err != nil {
		return nil, err
	}
	return au.Runs(ctx, id, limit)
}

func (h *heldAutomations) Save(ctx context.Context, a gateway.Automation) (gateway.Automation, error) {
	au, err := h.get()
	if err != nil {
		return gateway.Automation{}, err
	}
	return au.Save(ctx, a)
}

func (h *heldAutomations) SetPaused(ctx context.Context, id string, paused bool) error {
	au, err := h.get()
	if err != nil {
		return err
	}
	return au.SetPaused(ctx, id, paused)
}

func (h *heldAutomations) Run(ctx context.Context, id string) (gateway.AutomationRun, error) {
	au, err := h.get()
	if err != nil {
		return gateway.AutomationRun{}, err
	}
	return au.Run(ctx, id)
}

func (h *heldAutomations) Delete(ctx context.Context, id string) error {
	au, err := h.get()
	if err != nil {
		return err
	}
	return au.Delete(ctx, id)
}

func (h *heldAutomations) Factory(ctx context.Context) ([]gateway.FactoryAutomation, error) {
	au, err := h.get()
	if err != nil {
		return nil, err
	}
	return au.Factory(ctx)
}

func (h *heldAutomations) MoveFactory(ctx context.Context, id string) (gateway.AutomationMoved, error) {
	au, err := h.get()
	if err != nil {
		return gateway.AutomationMoved{}, err
	}
	return au.MoveFactory(ctx, id)
}

func (h *heldAutomations) Zone(ctx context.Context) (string, error) {
	au, err := h.get()
	if err != nil {
		return "", err
	}
	return au.Zone(ctx)
}

func (h *heldAutomations) Deliveries(ctx context.Context, id string, limit int) ([]gateway.AutomationDelivery, error) {
	au, err := h.get()
	if err != nil {
		return nil, err
	}
	return au.Deliveries(ctx, id, limit)
}

func (h *heldAutomations) Deliver(ctx context.Context, id string) (gateway.AutomationDelivery, error) {
	au, err := h.get()
	if err != nil {
		return gateway.AutomationDelivery{}, err
	}
	return au.Deliver(ctx, id)
}

func (h *heldAutomations) TestDelivery(ctx context.Context, id string) (gateway.AutomationDelivery, error) {
	au, err := h.get()
	if err != nil {
		return gateway.AutomationDelivery{}, err
	}
	return au.TestDelivery(ctx, id)
}

var _ gateway.WebhookAutomations = (*heldAutomations)(nil)

func (h *heldAutomations) DeliverWebhook(ctx context.Context, id string, headers http.Header, query url.Values, body []byte) (gateway.WebhookDelivery, int, error) {
	au, err := h.get()
	if err != nil {
		return gateway.WebhookDelivery{}, 0, err
	}
	wa, ok := au.(gateway.WebhookAutomations)
	if !ok {
		return gateway.WebhookDelivery{}, http.StatusNotFound, errors.New("webhooks not supported")
	}
	return wa.DeliverWebhook(ctx, id, headers, query, body)
}

func (h *heldAutomations) RotateWebhookSecret(ctx context.Context, id string) (string, error) {
	au, err := h.get()
	if err != nil {
		return "", err
	}
	wa, ok := au.(gateway.WebhookAutomations)
	if !ok {
		return "", errors.New("webhooks not supported")
	}
	return wa.RotateWebhookSecret(ctx, id)
}

// GatewayWorkstreams is gateway.Options.Workstreams: nil without Services.
func (s *Services) GatewayWorkstreams() gateway.Workstreams {
	if s == nil {
		return nil
	}
	return s.heldWS
}

// The Gateway answers 404 for an optional interface its Workstreams lack,
// which is how a forgotten forwarder would show.
var (
	_ gateway.WorkstreamAgentController = (*heldWorkstreams)(nil)
	_ gateway.WorkstreamListenerCreator = (*heldWorkstreams)(nil)
	_ gateway.WorkstreamTaskEditor      = (*heldWorkstreams)(nil)
	_ gateway.WorkstreamExperimentStore = (*heldWorkstreams)(nil)
	_ gateway.WorkstreamLedgerStore     = (*heldWorkstreams)(nil)
)

type heldWorkstreams struct {
	mu       sync.Mutex
	ws       *workstream.Coordinator
	err      error
	onChange func(func()) func()
}

func (h *heldWorkstreams) set(ws *workstream.Coordinator, err error) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	same := h.ws == ws && (h.err == nil) == (err == nil) && (err == nil || h.err.Error() == err.Error())
	h.ws, h.err = ws, err
	return !same
}

func (h *heldWorkstreams) get() (*workstream.Coordinator, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ws == nil {
		return nil, h.err
	}
	return h.ws, nil
}

func (h *heldWorkstreams) List(ctx context.Context) ([]gateway.Workstream, error) {
	ws, err := h.get()
	if err != nil {
		return nil, err
	}
	return ws.List(ctx)
}

func (h *heldWorkstreams) Create(ctx context.Context, w gateway.NewWorkstream) (gateway.WorkstreamCreated, error) {
	ws, err := h.get()
	if err != nil {
		return gateway.WorkstreamCreated{}, err
	}
	return ws.Create(ctx, w)
}

func (h *heldWorkstreams) SetAgentSettings(ctx context.Context, s gateway.WorkstreamSettings) error {
	ws, err := h.get()
	if err != nil {
		return err
	}
	return ws.SetAgentSettings(ctx, s)
}

func (h *heldWorkstreams) Archive(ctx context.Context, id string) ([]string, error) {
	ws, err := h.get()
	if err != nil {
		return nil, err
	}
	return ws.Archive(ctx, id)
}

func (h *heldWorkstreams) Edit(ctx context.Context, e gateway.WorkstreamEdit) error {
	ws, err := h.get()
	if err != nil {
		return err
	}
	return ws.Edit(ctx, e)
}

func (h *heldWorkstreams) InterruptAgent(ctx context.Context, wsID, agentID string) error {
	ws, err := h.get()
	if err != nil {
		return err
	}
	return ws.InterruptAgent(ctx, wsID, agentID)
}

func (h *heldWorkstreams) RenameAgent(ctx context.Context, wsID, agentID, title string) error {
	ws, err := h.get()
	if err != nil {
		return err
	}
	return ws.RenameAgent(ctx, wsID, agentID, title)
}

func (h *heldWorkstreams) ArchiveAgent(ctx context.Context, wsID, agentID string, force bool) (gateway.WorkstreamAgentArchived, error) {
	ws, err := h.get()
	if err != nil {
		return gateway.WorkstreamAgentArchived{}, err
	}
	return ws.ArchiveAgent(ctx, wsID, agentID, force)
}

func (h *heldWorkstreams) CreateListener(ctx context.Context, in gateway.NewWorkstreamListener) (gateway.WorkstreamAgent, error) {
	ws, err := h.get()
	if err != nil {
		return gateway.WorkstreamAgent{}, err
	}
	return ws.CreateListener(ctx, in)
}

func (h *heldWorkstreams) ListTasks(ctx context.Context, wsID string, statuses []string) ([]gateway.WorkstreamTask, error) {
	ws, err := h.get()
	if err != nil {
		return nil, err
	}
	return ws.ListTasks(ctx, wsID, statuses)
}

func (h *heldWorkstreams) UpdateTask(ctx context.Context, req gateway.UpdateWorkstreamTaskRequest) (gateway.WorkstreamTask, error) {
	ws, err := h.get()
	if err != nil {
		return gateway.WorkstreamTask{}, err
	}
	return ws.UpdateTask(ctx, req)
}

func (h *heldWorkstreams) ListExperiments(ctx context.Context, wsID, taskID string) (gateway.WorkstreamExperiments, error) {
	ws, err := h.get()
	if err != nil {
		return gateway.WorkstreamExperiments{}, err
	}
	return ws.ListExperiments(ctx, wsID, taskID)
}

func (h *heldWorkstreams) ListLedgers(ctx context.Context, wsID string) (gateway.WorkstreamLedgers, error) {
	ws, err := h.get()
	if err != nil {
		return gateway.WorkstreamLedgers{}, err
	}
	return ws.ListLedgers(ctx, wsID)
}

func (h *heldWorkstreams) ListSharedFiles(ctx context.Context, wsID, prefix string) ([]gateway.SharedFileEntry, error) {
	ws, err := h.get()
	if err != nil {
		return nil, err
	}
	return ws.ListSharedFiles(ctx, wsID, prefix)
}

func (h *heldWorkstreams) ReadSharedFile(ctx context.Context, wsID, relPath string) (gateway.SharedFileContent, error) {
	ws, err := h.get()
	if err != nil {
		return gateway.SharedFileContent{}, err
	}
	return ws.ReadSharedFile(ctx, wsID, relPath)
}

func (h *heldWorkstreams) WriteSharedFile(ctx context.Context, req gateway.WriteSharedFileRequest) (gateway.SharedFileMeta, error) {
	ws, err := h.get()
	if err != nil {
		return gateway.SharedFileMeta{}, err
	}
	return ws.WriteSharedFile(ctx, req)
}

func (h *heldWorkstreams) DeleteSharedEntry(ctx context.Context, wsID, relPath string) error {
	ws, err := h.get()
	if err != nil {
		return err
	}
	return ws.DeleteSharedEntry(ctx, wsID, relPath)
}

func (h *heldWorkstreams) OnChange(fn func()) (unsubscribe func()) {
	if h.onChange != nil {
		return h.onChange(fn)
	}
	ws, err := h.get()
	if err != nil {
		return func() {}
	}
	return ws.OnChange(fn)
}

// Overlay is the Runtime Overlay's additions: the Services' tool servers
// and the Workstream skills (ADR 0043), then app's, the app's extensions'.
// Droi's come first, so that an extension's server or skill of the same name
// cannot take their place. The skills need the Workstream tools, so a Host
// without its tool servers carries none.
func (s *Services) Overlay(app host.OverlayOptions) host.OverlayOptions {
	if s == nil || s.Tools == nil {
		return app
	}
	return s.Tools.Overlay().Add(host.OverlayOptions{Skills: workstream.Skills()}).
		Add(host.OverlayOptions{Skills: workstream.BuiltinSkills()}).Add(app)
}

// HideFromClients leaves tools out of every Client's Session (from droid
// 1.2.0): tool ids, llm ids or MCP selectors (hosttools.Selector).
func (s *Services) HideFromClients(ids ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		if !slices.Contains(s.hidden, id) {
			s.hidden = append(s.hidden, id)
		}
	}
}

// ClientHiddenTools is host.Config.ClientHiddenTools: what HideFromClients
// was given.
func (s *Services) ClientHiddenTools() []string {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.hidden)
}

// Stop ends the Workstreams' work, stops the Automations, disconnects the
// Runner and closes the Bridge.
func (s *Services) Stop() {
	if s == nil {
		return
	}
	s.stop()
	s.mu.Lock()
	stopWS := s.stopWS
	s.stopWS = nil
	s.Workstreams = nil
	stopAutos := s.stopAutos
	s.stopAutos = nil
	s.mu.Unlock()
	// Workstreams stop first so their delivery queues drain and report
	// final statuses while the Scheduler still records them. The Scheduler
	// runs on its own context, canceled only in stopAutos, so the shared
	// context cancellation cannot close it before the drain finishes.
	if stopWS != nil {
		stopWS()
	}
	if stopAutos != nil {
		stopAutos()
	}
	if s.Tools != nil {
		_ = s.Tools.Close()
	}
}
