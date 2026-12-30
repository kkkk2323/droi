// Package workstream runs Droi's own Workstreams from the Host (ADR 0036):
// an orchestrator Session that splits a long goal among agent Sessions it
// spawns through the droi-workstream tool server, each in a persistent
// worktree of its own, reporting back to it. The Host starts and follows them
// with its own Runner (hostsession) and keeps their records in Droi's data.
package workstream

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/kkkk2323/droid-sdk-go/protocol"
	"github.com/kkkk2323/droid-sdk-go/session"

	"github.com/kkkk2323/droi/apps/native/internal/automations"
	"github.com/kkkk2323/droi/apps/native/internal/automationwork"
	"github.com/kkkk2323/droi/apps/native/internal/hostsession"
	"github.com/kkkk2323/droi/apps/native/internal/ownership"
	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droi/apps/native/pkg/l10n"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
)

// Config is what a Coordinator needs from the Host.
type Config struct {
	// Dir holds the Workstreams' folders: <UserData>/workstreams.
	Dir string
	// SessionsDir is the Daemon's sessions folder, whose transcripts tell
	// which Session was handed off to which; "" follows no handoff.
	SessionsDir string
	// Sessions starts and follows the Workstreams' Sessions.
	Sessions *hostsession.Runner
	// ScriptModels, optional, is where the models that may use Script stand
	// (host.Host.ScriptModelList), for the agents' ScriptCapable.
	ScriptModels func() gateway.ScriptModelList
	Log          func(string)
	Now          func() time.Time
	Wake         WakeConfig
	// VisualCapture reports what droid's visual capture gives the Sessions
	// started here; nil means VisualCaptureDroid.
	VisualCapture func() VisualCapture
	// PauseByTargets, optional, pauses Automations delivering to any of the
	// given Session ids and returns the paused Automations' names.
	PauseByTargets func(targets []string, reason string) []string
}

// visualCapture is what droid's visual capture gives the Sessions started
// now.
func (c *Coordinator) visualCapture() VisualCapture {
	if c.cfg.VisualCapture == nil {
		return VisualCaptureDroid
	}
	return c.cfg.VisualCapture()
}

const childWatchInterval = 2 * time.Second

// maxListenerFailures is how many consecutive RunFailed turns pause an
// unattended listener Agent's Automations.
const maxListenerFailures = 5

// Coordinator keeps the Host's Workstreams: it starts them, carries out
// their tools, and forwards what the orchestrator must hear. Safe for use
// from any goroutine.
type Coordinator struct {
	cfg        Config
	links      *lineage
	ownership  *ownership.Store
	routeRegex routeRegexCache

	// branches is held while a new agent's branch is chosen.
	branches sync.Mutex

	// life ends with Close, which waits for work to finish.
	life        context.Context
	end         context.CancelFunc
	work        sync.WaitGroup
	unsubscribe func()

	mu     sync.Mutex
	closed bool
	all    map[string]*Workstream
	// activity is when the Host last saw each Session do something.
	activity map[string]time.Time
	// queue is the end of each agent's line of work (see serial), by agent:
	// its Session changes when it is handed off.
	queue map[*Agent]chan struct{}
	// news hears of an agent's new settings while moveAgent waits for them.
	news map[string]chan struct{}
	// claimed are the branches of agents being started.
	claimed map[string]bool
	// starting are the agents spawn_agent is making Sessions for.
	starting []*starting
	// archiving tracks Workstreams currently running Archive so concurrent
	// spawn_agent / send_message / SetAgentSettings refuse to mutate them.
	archiving map[string]bool
	// failedTurns counts consecutive failed turns per agent until a turn
	// completes or the agent successfully reports.
	failedTurns map[*Agent]int
	// unattendedFailures counts consecutive RunFailed turns of unattended
	// listener Agents; in memory only, reset on restart and on any other
	// turn outcome.
	unattendedFailures map[*Agent]int

	sharedMu   map[string]*sync.Mutex
	taskMu     map[string]*sync.Mutex
	gates      map[string]*workstreamGate
	childWatch map[*Agent]context.CancelFunc

	// sessionQueue is the end of each orchestrator Session's line of work
	// (see serialSession), by Session id.
	sessionQueue map[string]chan struct{}
	// deliveryQueues are the event deliveries waiting for a busy target, by
	// the stable target key (Workstream orchestrator or Agent), so a handoff
	// never moves or strands them.
	deliveryQueues map[deliveryKey]*deliveryQueue
	// flushPending are targets whose queues are to be flushed; guarded by mu.
	flushPending map[deliveryKey]bool
	// deliveryFlush wakes deliveryLoop; it never blocks a caller.
	deliveryFlush chan struct{}

	// subsMu guards the subscribers of OnChange, which dirty tells to be
	// called.
	subsMu  sync.Mutex
	subs    map[int]func()
	nextSub int
	dirty   chan struct{}
}

// New makes a Coordinator of the Workstreams in cfg.Dir; Start resumes them.
func New(cfg Config) *Coordinator {
	if cfg.Log == nil {
		cfg.Log = func(string) {}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	c := &Coordinator{
		cfg: cfg, links: newLineage(cfg.SessionsDir), ownership: ownership.Open(filepath.Join(cfg.Dir, "ownership.json"), cfg.Now, cfg.Log), all: loadAll(cfg.Dir, cfg.Log), activity: map[string]time.Time{},
		queue: map[*Agent]chan struct{}{}, news: map[string]chan struct{}{}, claimed: map[string]bool{},
		archiving: map[string]bool{}, failedTurns: map[*Agent]int{}, unattendedFailures: map[*Agent]int{},
		sharedMu: map[string]*sync.Mutex{}, taskMu: map[string]*sync.Mutex{},
		gates: map[string]*workstreamGate{}, childWatch: map[*Agent]context.CancelFunc{},
		sessionQueue: map[string]chan struct{}{}, deliveryQueues: map[deliveryKey]*deliveryQueue{},
		flushPending: map[deliveryKey]bool{}, deliveryFlush: make(chan struct{}, deliveryFlushBuffer),
		subs: map[int]func(){}, dirty: make(chan struct{}, 1),
	}
	c.life, c.end = context.WithCancel(context.Background())
	c.unsubscribe = cfg.Sessions.Subscribe(c.hear)
	c.work.Add(1)
	go func() {
		defer c.work.Done()
		c.announce()
	}()
	c.work.Add(1)
	go func() {
		defer c.work.Done()
		c.deliveryLoop()
	}()
	return c
}

// errClosed is work refused by a closed Coordinator.
var errClosed = errors.New("Droi is quitting")

// Close stops the Coordinator: it takes no more work, ends what runs and
// waits for it.
func (c *Coordinator) Close() {
	c.mu.Lock()
	c.closed = true
	for a, cancel := range c.childWatch {
		cancel()
		delete(c.childWatch, a)
	}
	c.mu.Unlock()
	c.stopAllWakeGates()
	c.unsubscribe()
	c.end()
	c.drainDeliveryQueues("failed", "host_stopped")
	c.work.Wait()
}

// begin counts a goroutine Close waits for; false once closed. Called
// without c.mu.
func (c *Coordinator) begin() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return false
	}
	c.work.Add(1)
	return true
}

// Start waits, until ctx ends, for the Runner to reach the Daemon, then
// tells each orchestrator of an agent it waited on that Droi's restart left
// idle.
func (c *Coordinator) Start(ctx context.Context) {
	if !c.begin() {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(c.life, cancel)
	go func() {
		defer c.work.Done()
		defer stop()
		defer cancel()
		for {
			if _, err := c.cfg.Sessions.Client(); err == nil {
				break
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
		}
		c.resume(ctx)
	}()
}

func (c *Coordinator) now() string { return c.cfg.Now().UTC().Format(time.RFC3339) }

// save writes w's record; under c.mu.
func (c *Coordinator) save(w *Workstream) {
	if err := save(c.cfg.Dir, w); err != nil {
		c.cfg.Log("saving workstream " + w.ID + ": " + err.Error())
	}
	c.changed()
}

// update changes w's record under c.mu and saves it.
func (c *Coordinator) update(w *Workstream, fn func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	fn()
	c.save(w)
}

// serial runs fn on a goroutine of its own once the work queued before it
// for the agent a has run, so that an agent's turn ends, messages,
// settings and archiving never overlap; done closes when fn has run, or
// once Close has kept it from running.
func (c *Coordinator) serial(a *Agent, fn func()) (done <-chan struct{}) {
	ch := make(chan struct{})
	if !c.begin() {
		close(ch)
		return ch
	}
	c.mu.Lock()
	prev := c.queue[a]
	c.queue[a] = ch
	c.mu.Unlock()
	go func() {
		defer c.work.Done()
		if prev != nil {
			select {
			case <-prev:
			case <-c.life.Done():
			}
		}
		if c.life.Err() == nil {
			fn()
		}
		c.mu.Lock()
		if c.queue[a] == ch {
			delete(c.queue, a)
		}
		c.mu.Unlock()
		close(ch)
	}()
	return ch
}

// inOrder runs fn in the agent a's line of work and waits for it; fn's
// context also ends with Close.
func (c *Coordinator) inOrder(ctx context.Context, a *Agent, fn func(ctx context.Context) error) error {
	err := errClosed
	<-c.serial(a, func() {
		ctx, cancel := context.WithCancel(ctx)
		defer context.AfterFunc(c.life, cancel)()
		defer cancel()
		err = fn(ctx)
	})
	return err
}

// sessionOf is the agent a's Session now.
func (c *Coordinator) sessionOf(a *Agent) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return a.SessionID
}

// SharedFolder is a Workstream's Shared Folder.
func (c *Coordinator) SharedFolder(id string) string {
	return filepath.Join(c.cfg.Dir, id, SharedDir)
}

// orchestratorOf is the active Workstream whose orchestrator sessionID is.
func (c *Coordinator) orchestratorOf(sessionID string) *Workstream {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, w := range c.all {
		if w.ArchivedAt == "" && !c.archiving[w.ID] && sessionID != "" && w.OrchestratorID == sessionID {
			return w
		}
	}
	return nil
}

// archivedTitle is the title of the archived Workstream whose orchestrator
// sessionID was; "" for none.
func (c *Coordinator) archivedTitle(sessionID string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, w := range c.all {
		if (w.ArchivedAt != "" || c.archiving[w.ID]) && sessionID != "" && w.OrchestratorID == sessionID {
			return w.Title
		}
	}
	return ""
}

// agentOf is the active agent sessionID is, and its Workstream.
func (c *Coordinator) agentOf(sessionID string) (*Workstream, *Agent) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, w := range c.all {
		if w.ArchivedAt != "" {
			continue
		}
		for _, a := range w.Agents {
			if a.ArchivedAt == "" && sessionID != "" && a.SessionID == sessionID {
				return w, a
			}
		}
	}
	return nil, nil
}

func refuse(format string, args ...any) error {
	return &gateway.RefusedRequest{Reason: fmt.Sprintf(format, args...)}
}

// checkTitle is title trimmed, or why it cannot be a Workstream's name.
func checkTitle(title string) (string, error) {
	title = strings.TrimSpace(title)
	switch {
	case title == "":
		return "", refuse("Enter a name.")
	case utf8.RuneCountInString(title) > gateway.MaxWorkstreamTitle:
		return "", refuse("The name is longer than %d characters.", gateway.MaxWorkstreamTitle)
	}
	return title, nil
}

// checkSymbol is symbol trimmed, or why it cannot be a Workstream's symbol.
func checkSymbol(symbol string) (string, error) {
	symbol = strings.TrimSpace(symbol)
	if !gateway.ValidWorkstreamSymbol(symbol) {
		return "", refuse("The symbol must be lowercase letters, digits and dashes, at most 32 characters.")
	}
	return symbol, nil
}

// checkModelSettings is model and effort trimmed, or why they cannot be a
// Workstream's model settings.
func checkModelSettings(model, effort string) (string, string, error) {
	if !gateway.ValidModelID(model) {
		return "", "", refuse("The model name is invalid or too long.")
	}
	if !gateway.ValidReasoningEffort(effort) {
		return "", "", refuse("Unknown reasoning effort.")
	}
	return strings.TrimSpace(model), strings.TrimSpace(effort), nil
}

// Create starts a Workstream: its folders, then its orchestrator in the
// Workspace, which gets the goal as its first message when there is one;
// without, the orchestrator waits for the user's.
func (c *Coordinator) Create(ctx context.Context, in gateway.NewWorkstream) (gateway.WorkstreamCreated, error) {
	title, err := checkTitle(in.Title)
	if err != nil {
		return gateway.WorkstreamCreated{}, err
	}
	symbol, err := checkSymbol(in.Symbol)
	if err != nil {
		return gateway.WorkstreamCreated{}, err
	}
	workspace, goal := strings.TrimSpace(in.Workspace), strings.TrimSpace(in.Goal)
	if workspace == "" {
		return gateway.WorkstreamCreated{}, refuse("Choose a workspace.")
	}
	brief, ok := starterBrief(in.Starter)
	if !ok {
		return gateway.WorkstreamCreated{}, refuse("This Droi has no starter %q.", in.Starter)
	}
	model, effort, err := checkModelSettings(in.Model, in.ReasoningEffort)
	if err != nil {
		return gateway.WorkstreamCreated{}, err
	}
	agentModel, agentEffort, err := checkModelSettings(in.AgentModel, in.AgentReasoningEffort)
	if err != nil {
		return gateway.WorkstreamCreated{}, err
	}
	if info, err := os.Stat(workspace); err != nil || !info.IsDir() {
		return gateway.WorkstreamCreated{}, refuse("%s is not a folder on this computer.", workspace)
	}
	w := &Workstream{
		ID: newID(title), Title: title, Workspace: workspace, Symbol: symbol,
		AgentModel: agentModel, AgentReasoningEffort: agentEffort,
		CreatedAt: c.now(), Agents: []*Agent{},
	}
	shared := c.SharedFolder(w.ID)
	if err := os.MkdirAll(shared, 0o777); err != nil {
		return gateway.WorkstreamCreated{}, err
	}
	opened, err := c.cfg.Sessions.Open(ctx, hostsession.Spec{
		Title:                    title,
		Cwd:                      workspace,
		ModelID:                  model,
		ReasoningEffort:          protocol.ReasoningEffort(effort),
		Tags:                     []protocol.SessionTag{orchestratorTag(w)},
		SystemPrompt:             OrchestratorPrompt(title, workspace, shared, isGitRepo(ctx, workspace), c.visualCapture()),
		DisabledTools:            orchestratorHidden(),
		DisableInactivityTimeout: true,
	})
	if err != nil {
		// The Daemon may have started the orchestrator all the same, say
		// when the bound on Create ended the wait for its answer.
		if opened.SessionID != "" {
			if err := c.cfg.Sessions.Archive(context.WithoutCancel(ctx), opened.SessionID); err != nil {
				c.cfg.Log("archiving the orchestrator " + opened.SessionID + " of workstream " + w.ID + ", which did not start: " + err.Error())
			}
		} else {
			c.cfg.Log("the orchestrator of workstream " + w.ID + " did not start (" + err.Error() + "); a Session tagged with the workstream may be left")
		}
		_ = os.RemoveAll(filepath.Join(c.cfg.Dir, w.ID))
		return gateway.WorkstreamCreated{}, err
	}
	c.mu.Lock()
	w.OrchestratorID = opened.SessionID
	if opened.AutonomyLevel != "" {
		w.AutonomyLevel = string(opened.AutonomyLevel)
	}
	c.all[w.ID] = w
	c.save(w)
	c.mu.Unlock()
	c.noteOrchestratorActivity(w.ID, c.cfg.Now())
	// The starter's brief goes ahead of the first message, the goal's or the
	// user's. The Workstream stands without it: the user can run the
	// skill's command in the orchestrator's Session.
	if brief != "" {
		if err := c.cfg.Sessions.Brief(ctx, opened.SessionID, brief); err != nil {
			c.cfg.Log("the orchestrator " + opened.SessionID + " started but did not get its starter's brief: " + err.Error())
		}
	}
	// Sent once recorded, so that the orchestrator's first tool call finds
	// it. The Workstream stands without it: the user can type the goal in
	// the orchestrator's Session.
	if goal != "" {
		if err := c.sendGoal(ctx, opened.SessionID, goal); err != nil {
			c.cfg.Log("the orchestrator " + opened.SessionID + " started but did not get the goal: " + err.Error())
		}
	}
	return gateway.WorkstreamCreated{WorkstreamID: w.ID, OrchestratorID: opened.SessionID, Starter: strings.TrimSpace(in.Starter)}, nil
}

// goalRetryWait is the pause before the goal is sent a second time.
const goalRetryWait = time.Second

func (c *Coordinator) sendGoal(ctx context.Context, orch, goal string) error {
	err := c.cfg.Sessions.Send(ctx, orch, goal)
	if err == nil {
		return nil
	}
	select {
	case <-ctx.Done():
		return err
	case <-time.After(goalRetryWait):
	}
	return c.cfg.Sessions.Send(ctx, orch, goal)
}

func orchestratorHidden() []string {
	return slices.Concat(automationwork.FactoryAutomationTools, automationwork.FactoryMissionTools, OrchestratorDisabledBuiltinTools, hostToolsSelector(ToolReport))
}

func agentHidden() []string {
	return slices.Concat(automationwork.FactoryAutomationTools, automationwork.FactoryMissionTools, []string{"mcp:" + automationwork.ServerName}, hostToolsSelector(orchestratorOnlyTools...))
}

// agentHiddenTools is the hidden tool set of an Agent's Session: listenerHidden
// for an unattended listener Agent, agentHidden otherwise.
func agentHiddenTools(a *Agent) []string {
	if a != nil && a.Unattended {
		return listenerHidden()
	}
	return agentHidden()
}

// listenerHidden is the tools of an unattended Listener Agent: an agent's
// set without write or Execute tools, the automations tools, shared-folder
// writes or questions to the user; it triages read-only and reports to its
// orchestrator.
func listenerHidden() []string {
	return slices.Concat(agentHidden(), OrchestratorDisabledBuiltinTools, []string{"AskUser"}, hostToolsSelector(ToolWriteSharedFile))
}

// orchestratorTag is w's orchestrator's droi.workstream tag; under c.mu or
// before w is shared.
func orchestratorTag(w *Workstream) protocol.SessionTag {
	md := map[string]string{"workstreamId": w.ID, "role": sessions.WorkstreamOrchestrator}
	if w.AgentModel != "" {
		md["agentModel"] = w.AgentModel
	}
	if w.AgentReasoningEffort != "" {
		md["agentReasoningEffort"] = w.AgentReasoningEffort
	}
	if w.Symbol != "" {
		md["symbol"] = w.Symbol
	}
	return protocol.SessionTag{Name: sessions.WorkstreamTag, Metadata: md}
}

func agentTag(workstreamID, orchestratorID, model, effort string) protocol.SessionTag {
	return agentTagFor(workstreamID, orchestratorID, model, effort, false)
}

func agentTagFor(workstreamID, orchestratorID, model, effort string, unattended bool) protocol.SessionTag {
	md := map[string]string{
		"workstreamId": workstreamID, "role": sessions.WorkstreamAgent, "orchestratorId": orchestratorID,
		"agentModel": model, "agentReasoningEffort": effort,
	}
	if unattended {
		md["unattended"] = "true"
	}
	return protocol.SessionTag{Name: sessions.WorkstreamTag, Metadata: md}
}

// withTag is tags with tag in place of any of its name.
func withTag(tags []protocol.SessionTag, tag protocol.SessionTag) []protocol.SessionTag {
	out := make([]protocol.SessionTag, 0, len(tags)+1)
	for _, t := range tags {
		if t.Name != tag.Name {
			out = append(out, t)
		}
	}
	return append(out, tag)
}

// tagsOf are the tags of a Session the Runner follows; none for another.
func (c *Coordinator) tagsOf(id string) []protocol.SessionTag {
	if s := c.cfg.Sessions.Session(id); s != nil {
		return s.Settings().Tags
	}
	return nil
}

// List is every Workstream, the newest first, with the Sessions their
// Sessions were handed off to.
func (c *Coordinator) List(ctx context.Context) ([]gateway.Workstream, error) {
	c.followHandoffs(ctx)
	var scripts gateway.ScriptModelList
	if c.cfg.ScriptModels != nil {
		scripts = c.cfg.ScriptModels()
	}
	type row struct {
		w        Workstream
		agents   []Agent
		activity map[string]time.Time
		starting []gateway.WorkstreamStarting
	}
	now := c.cfg.Now()
	c.mu.Lock()
	rows := make([]row, 0, len(c.all))
	for _, w := range c.all {
		r := row{w: *w, activity: map[string]time.Time{}}
		for _, a := range w.Agents {
			r.agents = append(r.agents, *a)
			r.activity[a.SessionID] = c.activity[a.SessionID]
		}
		for _, s := range c.starting {
			if s.workstream == w.ID && now.Sub(s.at) < startingMax {
				r.starting = append(r.starting, gateway.WorkstreamStarting{Title: s.title, StartedAt: s.at.UTC().Format(time.RFC3339)})
			}
		}
		rows = append(rows, r)
	}
	c.mu.Unlock()
	if c.ownership != nil {
		views := c.ownershipSnapshot()
		c.syncOwnershipIndex(views)
	}
	out := make([]gateway.Workstream, 0, len(rows))
	for _, r := range rows {
		w := r.w
		g := gateway.Workstream{
			ID: w.ID, Title: w.Title, Workspace: w.Workspace, Symbol: w.Symbol, SharedFolder: c.SharedFolder(w.ID),
			OrchestratorID: w.OrchestratorID, PreviousOrchestratorIDs: slices.Clone(w.PreviousOrchestratorIDs),
			AgentModel: w.AgentModel, AgentReasoningEffort: w.AgentReasoningEffort,
			CreatedAt: w.CreatedAt, ArchivedAt: w.ArchivedAt, Agents: make([]gateway.WorkstreamAgent, 0, len(r.agents)),
			Starting: r.starting, Repositories: c.repositoriesFor(w, r.agents),
		}
		if s := c.cfg.Sessions.Session(w.OrchestratorID); s != nil && w.ArchivedAt == "" {
			// The user may have renamed the orchestrator's Session.
			if title := s.Title(); title != "" {
				g.Title = title
			}
		}
		if w.ArchivedAt == "" {
			mode, _ := c.toolModeOf(w.OrchestratorID, "", "")
			g.OrchestratorToolMode = mode
			g.OrchestratorScriptCapable = scriptCapable(scripts, c.modelOf(w.OrchestratorID, ""))
		}
		for _, a := range r.agents {
			title := a.Title
			if a.ArchivedAt == "" {
				if s := c.cfg.Sessions.Session(a.SessionID); s != nil {
					if live := cleanTitle(s.Title()); live != "" && live != a.Title {
						title = live
						c.syncAgentTitle(w.ID, a.SessionID, live)
					}
				}
			}
			ga := gateway.WorkstreamAgent{
				SessionID: a.SessionID, PreviousSessionIDs: slices.Clone(a.PreviousSessionIDs),
				Title: title, WorktreePath: a.WorktreePath, Branch: a.Branch, BaseBranch: a.BaseBranch,
				Model: a.Model, ReasoningEffort: a.ReasoningEffort, CreatedAt: a.CreatedAt, ArchivedAt: a.ArchivedAt, Awaiting: a.Awaiting,
				Unattended: a.Unattended,
			}
			if r := a.LastReport; r != nil {
				ga.LastReport = &gateway.WorkstreamReport{Kind: r.Kind, Text: r.Text, At: r.At}
			}
			if a.ArchivedAt == "" {
				ga.ToolMode, ga.ToolModeModel = c.toolModeOf(a.SessionID, a.ToolMode, a.ToolModeModel)
				ga.ScriptCapable = scriptCapable(scripts, c.modelOf(a.SessionID, a.Model))
				if t := c.lastActive(a, r.activity[a.SessionID]); !t.IsZero() {
					ga.LastActivityAt = t.UTC().Format(time.RFC3339)
				}
			}
			g.Agents = append(g.Agents, ga)
		}
		out = append(out, g)
	}
	slices.SortFunc(out, func(a, b gateway.Workstream) int {
		return cmp.Or(cmp.Compare(b.CreatedAt, a.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

// toolModeOf is the tool execution mode of the Session id and the model droid
// resolved it for: from its settings file, which has the mode droid chose at
// the last turn's boundary, else the one recorded at its start.
func (c *Coordinator) toolModeOf(id, recorded, recordedModel string) (mode, model string) {
	if s, ok := c.links.sessionSettings(id); ok && s.ToolMode != "" {
		return s.ToolMode, s.ToolModeModel
	}
	return recorded, recordedModel
}

// modelOf is the model the Session id has now: the Session's own, as the
// Runner holds it, else the settings file's, else recorded.
func (c *Coordinator) modelOf(id, recorded string) string {
	if s := c.cfg.Sessions.Session(id); s != nil {
		if m := s.Settings().ModelID; m != "" {
			return m
		}
	}
	if s, ok := c.links.sessionSettings(id); ok && s.Model != "" {
		return s.Model
	}
	return recorded
}

// scriptCapable is whether model may use Script on the computer's Daemon;
// nil when the list is not known and does not have it.
func scriptCapable(list gateway.ScriptModelList, model string) *bool {
	if model == "" {
		return nil
	}
	allowed, known := list.Allows(model)
	if !allowed && !known {
		return nil
	}
	return &allowed
}

// lastActive is when the agent a's Session last did something the Host saw,
// seen being when it last heard of it.
func (c *Coordinator) lastActive(a Agent, seen time.Time) time.Time {
	last := seen
	if s := c.cfg.Sessions.Session(a.SessionID); s != nil && c.cfg.Sessions.Following(a.SessionID) {
		if t := s.WorkingStateChangedAt(); t.After(last) {
			last = t
		}
	}
	for _, at := range []string{a.CreatedAt, reportAt(a.LastReport)} {
		if t, err := time.Parse(time.RFC3339, at); err == nil && t.After(last) {
			last = t
		}
	}
	return last
}

// followHandoffs takes over the Sessions the active Workstreams' Sessions
// were handed off to.
func (c *Coordinator) followHandoffs(ctx context.Context) {
	type link struct {
		w *Workstream
		a *Agent
	}
	var links []link
	c.mu.Lock()
	for _, w := range c.all {
		if w.ArchivedAt != "" {
			continue
		}
		links = append(links, link{w: w})
		for _, a := range w.Agents {
			if a.ArchivedAt == "" {
				links = append(links, link{w, a})
			}
		}
	}
	c.mu.Unlock()
	for _, l := range links {
		c.newest(ctx, l.w, l.a)
	}
}

// find is the Workstream id names, refusing one that is not there or is
// archived.
func (c *Coordinator) find(id string) (*Workstream, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	w := c.all[id]
	switch {
	case w == nil:
		return nil, refuse("There is no workstream %s.", id)
	case w.ArchivedAt != "":
		return nil, refuse("The workstream %s is archived.", w.Title)
	}
	return w, nil
}

// SetAgentSettings changes a Workstream's agent model settings: on the
// orchestrator's tag and the record. Each agent is to take them, with ""
// resolved against the orchestrator's settings now: an idle one now, a
// working one when its turn ends.
func (c *Coordinator) SetAgentSettings(ctx context.Context, s gateway.WorkstreamSettings) error {
	w, err := c.find(s.ID)
	if err != nil {
		return err
	}
	model, effort, err := checkModelSettings(s.AgentModel, s.AgentReasoningEffort)
	if err != nil {
		return err
	}
	c.update(w, func() {
		w.AgentModel, w.AgentReasoningEffort = model, effort
	})
	orch := c.newest(ctx, w, nil)
	c.mu.Lock()
	tag := orchestratorTag(w)
	c.mu.Unlock()
	if _, err := c.follow(ctx, orch, orchestratorHidden()); err != nil {
		return err
	}
	if err := c.cfg.Sessions.UpdateSettings(ctx, protocol.UpdateSessionSettingsParams{SessionID: orch, Tags: withTag(c.tagsOf(orch), tag)}); err != nil {
		return err
	}
	model, effort, err = c.agentSettings(ctx, w)
	if err != nil {
		return err
	}
	var agents []*Agent
	c.mu.Lock()
	if w.ArchivedAt != "" || c.archiving[w.ID] {
		c.mu.Unlock()
		return refuse("This workstream is archived.")
	}
	for _, a := range w.Agents {
		if a.ModelPinned {
			a.PendingModel, a.PendingReasoningEffort = "", ""
			continue
		}
		if a.ArchivedAt == "" {
			a.PendingModel, a.PendingReasoningEffort = model, effort
			agents = append(agents, a)
		}
	}
	c.save(w)
	c.mu.Unlock()
	for _, a := range agents {
		if err := c.inOrder(ctx, a, func(ctx context.Context) error { return c.moveAgent(ctx, w, a) }); err != nil {
			c.cfg.Log("moving agent " + a.Title + " to the workstream's settings: " + err.Error())
		}
	}
	return nil
}

// Edit renames a Workstream or changes its symbol. The name is its
// orchestrator's Session title, which Clients list it by, and is also on the
// record; the symbol is on the record and the orchestrator's tag. The
// prompts of the Sessions started already keep the old name.
func (c *Coordinator) Edit(ctx context.Context, e gateway.WorkstreamEdit) error {
	w, err := c.find(e.ID)
	if err != nil {
		return err
	}
	var title, symbol string
	if e.Title != nil {
		if title, err = checkTitle(*e.Title); err != nil {
			return err
		}
	}
	if e.Symbol != nil {
		if symbol, err = checkSymbol(*e.Symbol); err != nil {
			return err
		}
	}
	orch := c.newest(ctx, w, nil)
	if e.Title != nil {
		cl, err := c.cfg.Sessions.Client()
		if err != nil {
			return err
		}
		if _, err := cl.RenameSession(ctx, protocol.RenameSessionParams{SessionID: orch, Title: title}); err != nil {
			return err
		}
	}
	c.update(w, func() {
		if e.Title != nil {
			w.Title = title
		}
		if e.Symbol != nil {
			w.Symbol = symbol
		}
	})
	if e.Symbol == nil {
		return nil
	}
	c.mu.Lock()
	tag := orchestratorTag(w)
	c.mu.Unlock()
	if _, err := c.follow(ctx, orch, orchestratorHidden()); err != nil {
		return err
	}
	return c.cfg.Sessions.UpdateSettings(ctx, protocol.UpdateSessionSettingsParams{SessionID: orch, Tags: withTag(c.tagsOf(orch), tag)})
}

// follow is a Session the Runner follows, loaded first when it does not
// with hidden, the tools its role does without: a Session handed off hides
// none of its own.
func (c *Coordinator) follow(ctx context.Context, id string, hidden []string) (*session.Session, error) {
	if !c.cfg.Sessions.Following(id) {
		if err := c.cfg.Sessions.Load(ctx, id, hidden...); err != nil {
			return nil, err
		}
	}
	s := c.cfg.Sessions.Session(id)
	if s == nil {
		return nil, fmt.Errorf("session %s is not loaded", id)
	}
	return s, nil
}

// send sends a Session a user message, loading it first as follow does.
// It runs on the Session's line of work, so that a message and an event
// delivery never overlap.
func (c *Coordinator) send(ctx context.Context, id string, hidden []string, text string) error {
	err := errClosed
	<-c.serialSession(id, func() {
		ctx, cancel := context.WithCancel(ctx)
		defer context.AfterFunc(c.life, cancel)()
		defer cancel()
		_, err = c.sendTurn(ctx, id, hidden, text)
	})
	return err
}

func (c *Coordinator) sendTurn(ctx context.Context, id string, hidden []string, text string) (string, error) {
	if _, err := c.follow(ctx, id, hidden); err != nil {
		return "", err
	}
	return c.cfg.Sessions.SendTurn(ctx, id, text)
}

func (c *Coordinator) syncAgentTitle(wsID, sessionID, title string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	w := c.all[wsID]
	if w == nil {
		return
	}
	if a := agentIn(w, sessionID); a != nil && a.Title != title {
		a.Title = title
		a.UserRenamed = true
		c.save(w)
	}
}

func working(s *session.Session) bool {
	if s == nil {
		return false
	}
	ws := s.WorkingState()
	return ws != "" && ws != protocol.DroidWorkingStateIdle
}

// agentSettings are the model and effort w's agents are to have now: the
// user's, else the orchestrator's current ones.
func (c *Coordinator) agentSettings(ctx context.Context, w *Workstream) (model, effort string, err error) {
	c.mu.Lock()
	model, effort = w.AgentModel, w.AgentReasoningEffort
	c.mu.Unlock()
	if model != "" && effort != "" {
		return model, effort, nil
	}
	orch, err := c.follow(ctx, c.newest(ctx, w, nil), orchestratorHidden())
	if err != nil {
		return "", "", err
	}
	set := orch.Settings()
	return cmp.Or(model, set.ModelID), cmp.Or(effort, string(set.ReasoningEffort)), nil
}

// settleWait bounds how long the Host waits for the Daemon to report an
// agent's new settings, and for an agent to go idle after its turn ends.
const settleWait = 3 * time.Second

// moveAgent moves an idle agent to the settings it is to take, unless the
// user switched its model or effort in its own Session; the settings it then
// takes go on its record and tag. Run in the agent's line of work.
func (c *Coordinator) moveAgent(ctx context.Context, w *Workstream, a *Agent) error {
	id := c.newest(ctx, w, a)
	c.mu.Lock()
	if w.ArchivedAt != "" || c.archiving[w.ID] || a.ArchivedAt != "" {
		c.mu.Unlock()
		return nil
	}
	if a.ModelPinned {
		a.PendingModel, a.PendingReasoningEffort = "", ""
		c.mu.Unlock()
		return nil
	}
	if a.PendingModel == "" && a.PendingReasoningEffort == "" {
		c.mu.Unlock()
		return nil
	}
	model, effort, takenModel, takenEffort, orch := a.PendingModel, a.PendingReasoningEffort, a.Model, a.ReasoningEffort, w.OrchestratorID
	c.mu.Unlock()
	s, err := c.follow(ctx, id, agentHiddenTools(a))
	if err != nil {
		return err
	}
	if working(s) {
		return nil
	}
	drop := func() { c.update(w, func() { a.PendingModel, a.PendingReasoningEffort = "", "" }) }
	if set := s.Settings(); set.ModelID != takenModel || string(set.ReasoningEffort) != takenEffort {
		// Switched by hand: the user's pick stays.
		drop()
		return nil
	}
	if model == takenModel && effort == takenEffort {
		drop()
		return nil
	}
	news := make(chan struct{}, 1)
	c.mu.Lock()
	c.news[id] = news
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.news, id)
		c.mu.Unlock()
	}()
	if err := c.cfg.Sessions.UpdateSettings(ctx, protocol.UpdateSessionSettingsParams{SessionID: id, ModelID: model, ReasoningEffort: protocol.ReasoningEffort(effort)}); err != nil {
		return err
	}
	tookModel, tookEffort := settled(ctx, func() (string, string) {
		set := s.Settings()
		return set.ModelID, string(set.ReasoningEffort)
	}, news, takenModel, takenEffort, model, effort, settleWait)
	tookModel, tookEffort = cmp.Or(tookModel, model), cmp.Or(tookEffort, effort)
	c.update(w, func() {
		a.Model, a.ReasoningEffort = tookModel, tookEffort
		a.PendingModel, a.PendingReasoningEffort = "", ""
	})
	return c.cfg.Sessions.UpdateSettings(ctx, protocol.UpdateSessionSettingsParams{SessionID: id, Tags: withTag(s.Settings().Tags, agentTagFor(w.ID, orch, tookModel, tookEffort, a.Unattended))})
}

// settled waits, up to timeout, until current holds model and
// effort, or news of settings other than wasModel and wasEffort, which it
// held before they were asked for, comes; it answers what current holds
// then, which may be an effort the Daemon fitted to the model.
func settled(ctx context.Context, current func() (string, string), news <-chan struct{}, wasModel, wasEffort, model, effort string, timeout time.Duration) (string, string) {
	deadline := time.After(timeout)
	for {
		if m, e := current(); m == model && e == effort {
			return m, e
		}
		select {
		case <-news:
			// News of the settings as they were is of an earlier change.
			if m, e := current(); m != wasModel || e != wasEffort {
				return m, e
			}
		case <-deadline:
			return current()
		case <-ctx.Done():
			return current()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func agentIn(w *Workstream, id string) *Agent {
	for _, a := range w.Agents {
		if a.SessionID == id {
			return a
		}
	}
	return nil
}

func branchClaimKey(repo, name string) string {
	return filepath.Clean(repo) + "\x00" + name
}

func sameRepoScope(wsWorkspace, repo string) bool {
	wsClean := filepath.Clean(wsWorkspace)
	repoClean := filepath.Clean(repo)
	if wsClean == repoClean {
		return true
	}
	return strings.HasPrefix(wsClean, repoClean+string(filepath.Separator))
}

// claimBranch is the branch of a new agent titled title in the repository
// of repoDir: droid/<slug>, numbered when the repository or another agent in
// that repo has it. release frees the claim once recorded or failed.
func (c *Coordinator) claimBranch(ctx context.Context, repoDir, title string) (name string, release func()) {
	c.branches.Lock()
	defer c.branches.Unlock()
	base := "droid/" + cmp.Or(slug(title), "agent")
	for n := 1; ; n++ {
		name = base
		if n > 1 {
			name = fmt.Sprintf("%s-%d", base, n)
		}
		if !c.branchHeld(repoDir, name) && !hasBranch(ctx, repoDir, name) {
			break
		}
	}
	key := branchClaimKey(repoDir, name)
	c.mu.Lock()
	c.claimed[key] = true
	c.mu.Unlock()
	return name, func() {
		c.mu.Lock()
		delete(c.claimed, key)
		c.mu.Unlock()
	}
}

// branchHeld reports that an active or starting agent in repoDir holds name.
func (c *Coordinator) branchHeld(repoDir, name string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.claimed[branchClaimKey(repoDir, name)] {
		return true
	}
	for _, w := range c.all {
		if !sameRepoScope(w.Workspace, repoDir) {
			continue
		}
		for _, a := range w.Agents {
			if a.ArchivedAt == "" && a.Branch == name {
				return true
			}
		}
	}
	return false
}

// spawn starts an agent of w: in a persistent worktree of the Workspace on
// a branch of its own when it is a git repository, on the agent settings,
// at the orchestrator's autonomy, with the task as its first message.
func (c *Coordinator) spawn(ctx context.Context, w *Workstream, title, task string, unattended bool) (*Agent, error) {
	model, effort, err := c.agentSettings(ctx, w)
	if err != nil {
		return nil, err
	}
	orch := c.newest(ctx, w, nil)
	c.mu.Lock()
	if w.ArchivedAt != "" || c.archiving[w.ID] {
		c.mu.Unlock()
		return nil, refuse("The workstream %q is archived.", w.Title)
	}
	wsTitle, workspace, savedAutonomy := w.Title, w.Workspace, w.AutonomyLevel
	c.mu.Unlock()
	var autonomy protocol.AutonomyLevel
	if s := c.cfg.Sessions.Session(orch); s != nil {
		autonomy = s.Settings().AutonomyLevel
	} else if savedAutonomy != "" {
		autonomy = protocol.AutonomyLevel(savedAutonomy)
	} else if s, err := c.follow(ctx, orch, orchestratorHidden()); err == nil {
		autonomy = s.Settings().AutonomyLevel
	}
	if autonomy != "" && string(autonomy) != savedAutonomy {
		c.update(w, func() { w.AutonomyLevel = string(autonomy) })
	}
	at := Place{Workspace: workspace}
	repo := false
	base := ""
	if !unattended {
		repo = isGitRepo(ctx, workspace)
		if repo {
			base = currentBranch(ctx, workspace)
			at.Repository, at.Subfolder = repositoryOf(ctx, workspace)
			repoScope := cmp.Or(at.Repository, workspace)
			var release func()
			at.Branch, release = c.claimBranch(ctx, repoScope, title)
			defer release()
		}
	}
	hidden := agentHidden()
	if unattended {
		hidden = listenerHidden()
	}
	started := c.startAgent(w.ID, title)
	defer started()
	opened, err := c.cfg.Sessions.Open(ctx, hostsession.Spec{
		Title:                    title,
		Cwd:                      workspace,
		ModelID:                  model,
		ReasoningEffort:          protocol.ReasoningEffort(effort),
		AutonomyLevel:            autonomy,
		Tags:                     []protocol.SessionTag{agentTagFor(w.ID, orch, model, effort, unattended)},
		SystemPrompt:             AgentPrompt(title, wsTitle, c.SharedFolder(w.ID), at, c.visualCapture(), unattended),
		Worktree:                 repo && !unattended,
		WorktreeNewBranch:        at.Branch,
		DisabledTools:            hidden,
		DisableInactivityTimeout: true,
	})
	if err != nil {
		if opened.SessionID != "" {
			bg := context.WithoutCancel(ctx)
			if opened.WorktreePath != "" {
				_, _, _ = c.removeWorktree(bg, opened.SessionID, opened.WorktreePath, base, true)
			}
			_ = c.cfg.Sessions.Archive(bg, opened.SessionID)
		}
		return nil, err
	}
	a := &Agent{
		SessionID: opened.SessionID, Title: title, WorktreePath: opened.WorktreePath, Branch: opened.WorktreeBranch,
		Model: cmp.Or(opened.ModelID, model), ReasoningEffort: cmp.Or(opened.ReasoningEffort, effort),
		CreatedAt: c.now(), Awaiting: !unattended, Unattended: unattended,
		ToolMode: opened.ToolMode, ToolModeModel: cmp.Or(opened.ModelID, model),
	}
	if a.WorktreePath != "" {
		a.BaseBranch = base
	}
	id, took, tookEffort := a.SessionID, a.Model, a.ReasoningEffort
	if took != model || tookEffort != effort {
		tags := withTag(c.tagsOf(id), agentTagFor(w.ID, orch, took, tookEffort, unattended))
		if err := c.cfg.Sessions.UpdateSettings(ctx, protocol.UpdateSessionSettingsParams{SessionID: id, Tags: tags}); err != nil {
			c.cfg.Log("tagging agent " + id + ": " + err.Error())
		}
	}
	// Check again under c.mu so an Archive that began while Open ran never leaves
	// an orphan unarchived agent.
	c.mu.Lock()
	if w.ArchivedAt != "" || c.archiving[w.ID] {
		c.mu.Unlock()
		bg := context.WithoutCancel(ctx)
		if a.WorktreePath != "" {
			_, _, _ = c.removeWorktree(bg, id, a.WorktreePath, base, true)
		}
		_ = c.cfg.Sessions.Archive(bg, id)
		return nil, refuse("The workstream %q is archived.", w.Title)
	}
	// Once recorded, a is shared: a handoff may change it.
	w.Agents = append(w.Agents, a)
	c.activity[id] = c.cfg.Now()
	c.save(w)
	c.mu.Unlock()
	started()
	// Recorded first, so that a report in its first turn finds it.
	turnID, err := c.cfg.Sessions.SendTurn(ctx, id, fromOrchestrator(task))
	if err != nil {
		c.update(w, func() { a.Awaiting = false })
		return a, err
	}
	if turnID != "" {
		c.update(w, func() { a.LastTurnID = turnID })
	}
	return a, nil
}

// maxListenerPrompt bounds a Client-supplied listener filtering guide, in
// characters.
const maxListenerPrompt = 4000

// CreateListener implements gateway.WorkstreamListenerCreator. It opens an
// unattended read-only listener Session directly in the Workstream's
// workspace and leaves it idle: no first message is sent, so it spends no
// model turn until the first event arrives. A model or reasoning effort the
// user picked is pinned to this listener, so later Workstream agent changes
// leave it alone.
func (c *Coordinator) CreateListener(ctx context.Context, in gateway.NewWorkstreamListener) (gateway.WorkstreamAgent, error) {
	w, err := c.find(in.WorkstreamID)
	if err != nil {
		return gateway.WorkstreamAgent{}, err
	}
	title := cleanTitle(in.Title)
	switch {
	case title == "":
		return gateway.WorkstreamAgent{}, refuse("Enter a listener name.")
	case utf8.RuneCountInString(title) > maxAgentTitle:
		return gateway.WorkstreamAgent{}, refuse("Listener name is longer than %d characters.", maxAgentTitle)
	}
	instructions := strings.TrimSpace(in.Prompt)
	if utf8.RuneCountInString(instructions) > maxListenerPrompt {
		return gateway.WorkstreamAgent{}, refuse("Listener instructions are longer than %d characters.", maxListenerPrompt)
	}
	model, effort, err := checkModelSettings(in.Model, in.ReasoningEffort)
	if err != nil {
		return gateway.WorkstreamAgent{}, err
	}
	pinned := model != "" || effort != ""
	defaultModel, defaultEffort, err := c.agentSettings(ctx, w)
	if err != nil {
		return gateway.WorkstreamAgent{}, err
	}
	model, effort = cmp.Or(model, defaultModel), cmp.Or(effort, defaultEffort)
	orch := c.newest(ctx, w, nil)
	c.mu.Lock()
	if w.ArchivedAt != "" || c.archiving[w.ID] {
		c.mu.Unlock()
		return gateway.WorkstreamAgent{}, refuse("The workstream %q is archived.", w.Title)
	}
	wsTitle, workspace, savedAutonomy := w.Title, w.Workspace, w.AutonomyLevel
	c.mu.Unlock()
	var autonomy protocol.AutonomyLevel
	if s := c.cfg.Sessions.Session(orch); s != nil {
		autonomy = s.Settings().AutonomyLevel
	} else if savedAutonomy != "" {
		autonomy = protocol.AutonomyLevel(savedAutonomy)
	} else if s, err := c.follow(ctx, orch, orchestratorHidden()); err == nil {
		autonomy = s.Settings().AutonomyLevel
	}
	if autonomy != "" && string(autonomy) != savedAutonomy {
		c.update(w, func() { w.AutonomyLevel = string(autonomy) })
	}
	prompt := AgentPrompt(title, wsTitle, c.SharedFolder(w.ID), Place{Workspace: workspace}, c.visualCapture(), true)
	if instructions != "" {
		prompt += "\n\n# Listener criteria\n\n" + instructions
	}
	started := c.startAgent(w.ID, title)
	defer started()
	opened, err := c.cfg.Sessions.Open(ctx, hostsession.Spec{
		Title:                    title,
		Cwd:                      workspace,
		ModelID:                  model,
		ReasoningEffort:          protocol.ReasoningEffort(effort),
		AutonomyLevel:            autonomy,
		Tags:                     []protocol.SessionTag{agentTagFor(w.ID, orch, model, effort, true)},
		SystemPrompt:             prompt,
		DisabledTools:            listenerHidden(),
		DisableInactivityTimeout: true,
	})
	if err != nil {
		if opened.SessionID != "" {
			_ = c.cfg.Sessions.Archive(context.WithoutCancel(ctx), opened.SessionID)
		}
		return gateway.WorkstreamAgent{}, err
	}
	a := &Agent{
		SessionID: opened.SessionID, Title: title,
		Model: cmp.Or(opened.ModelID, model), ReasoningEffort: cmp.Or(opened.ReasoningEffort, effort),
		CreatedAt: c.now(), Awaiting: false, Unattended: true, ModelPinned: pinned,
		ToolMode: opened.ToolMode, ToolModeModel: cmp.Or(opened.ModelID, model),
	}
	id, took, tookEffort := a.SessionID, a.Model, a.ReasoningEffort
	if took != model || tookEffort != effort {
		tags := withTag(c.tagsOf(id), agentTagFor(w.ID, orch, took, tookEffort, true))
		if err := c.cfg.Sessions.UpdateSettings(ctx, protocol.UpdateSessionSettingsParams{SessionID: id, Tags: tags}); err != nil {
			c.cfg.Log("tagging listener " + id + ": " + err.Error())
		}
	}
	c.mu.Lock()
	if w.ArchivedAt != "" || c.archiving[w.ID] {
		c.mu.Unlock()
		_ = c.cfg.Sessions.Archive(context.WithoutCancel(ctx), id)
		return gateway.WorkstreamAgent{}, refuse("The workstream %q is archived.", w.Title)
	}
	w.Agents = append(w.Agents, a)
	c.activity[id] = c.cfg.Now()
	c.save(w)
	c.mu.Unlock()
	started()
	return gateway.WorkstreamAgent{
		SessionID: a.SessionID, Title: a.Title, Model: a.Model, ReasoningEffort: a.ReasoningEffort,
		CreatedAt: a.CreatedAt, Awaiting: a.Awaiting, Unattended: a.Unattended,
		ToolMode: a.ToolMode, ToolModeModel: a.ToolModeModel,
	}, nil
}

// message sends an agent more work, auto-unarchiving it if its worktree remains
// and moving it to the settings it is to take first. Run in the agent's line of work.
func (c *Coordinator) message(ctx context.Context, w *Workstream, a *Agent, text string) error {
	c.mu.Lock()
	wsArchived := w.ArchivedAt != "" || c.archiving[w.ID]
	agArchived := a.ArchivedAt != ""
	wtPath, title := a.WorktreePath, a.Title
	c.mu.Unlock()
	if wsArchived {
		return fmt.Errorf("The workstream %q is archived.", w.Title)
	}
	c.cancelChildWatch(a)
	id := c.newest(ctx, w, a)
	if agArchived {
		if wtPath != "" {
			if _, err := os.Stat(wtPath); err != nil {
				return fmt.Errorf("Agent %q is archived and its worktree was removed; spawn a new agent instead.", title)
			}
		}
		if err := c.cfg.Sessions.Unarchive(ctx, id); err != nil {
			return fmt.Errorf("Agent %q is archived and could not be restored: %w", title, err)
		}
		if _, err := c.follow(ctx, id, agentHiddenTools(a)); err != nil {
			return fmt.Errorf("Agent %q is archived (%v).", title, err)
		}
		c.update(w, func() { a.ArchivedAt = "" })
	}
	if err := c.moveAgent(ctx, w, a); err != nil {
		c.cfg.Log("moving agent " + id + " to the workstream's settings: " + err.Error())
	}
	c.mu.Lock()
	if w.ArchivedAt != "" || c.archiving[w.ID] || a.ArchivedAt != "" {
		c.mu.Unlock()
		return fmt.Errorf("Agent %q is archived.", a.Title)
	}
	a.ReportedSinceMessage = false
	if !a.Unattended {
		a.Awaiting = true
	}
	c.save(w)
	c.mu.Unlock()
	turnID, err := c.sendTurn(ctx, id, agentHiddenTools(a), fromOrchestrator(text))
	if err != nil {
		c.update(w, func() { a.Awaiting = false })
		return err
	}
	if turnID != "" {
		c.update(w, func() { a.LastTurnID = turnID })
	}
	return nil
}

// report forwards an agent's report to its orchestrator (using the Wake Gate
// to batch non-blocking updates when sibling agents are still running).
func (c *Coordinator) report(ctx context.Context, w *Workstream, a *Agent, kind, text string) error {
	c.mu.Lock()
	if w.ArchivedAt != "" || c.archiving[w.ID] || a.ArchivedAt != "" {
		c.mu.Unlock()
		return fmt.Errorf("Agent %q is archived.", a.Title)
	}
	title, id := a.Title, a.SessionID
	unattended, branch := a.Unattended, a.Branch
	c.mu.Unlock()
	if err := c.deliverAgentMessage(ctx, w, id, kind, false, reportMessage(title, id, kind, text)); err != nil {
		return err
	}
	c.mu.Lock()
	a.LastReport = &Report{Kind: kind, Text: text, At: c.now()}
	a.ReportedSinceMessage = true
	c.activity[id] = c.cfg.Now()
	delete(c.failedTurns, a)
	c.save(w)
	c.mu.Unlock()
	if !unattended {
		c.rememberPRText(w.ID, id, ownership.SourceReport, branch, text)
	}
	return nil
}

// renameAgent changes an agent's title when its area of responsibility
// changes, refusing if the user already renamed it in a client. Run in the
// agent's line of work.
func (c *Coordinator) renameAgent(ctx context.Context, w *Workstream, a *Agent, newTitle string) (string, error) {
	c.mu.Lock()
	archived := w.ArchivedAt != "" || c.archiving[w.ID] || a.ArchivedAt != ""
	c.mu.Unlock()
	if archived {
		return "", fmt.Errorf("Agent %q is archived.", a.Title)
	}
	id := c.newest(ctx, w, a)
	c.mu.Lock()
	oldTitle, userRenamed := a.Title, a.UserRenamed
	c.mu.Unlock()

	s, err := c.follow(ctx, id, agentHiddenTools(a))
	if err != nil {
		if userRenamed {
			return "", fmt.Errorf("The user renamed agent %q (%s), so its title stays.", oldTitle, id)
		}
		if hostsession.IsSessionNotFound(err) {
			return "", fmt.Errorf("Agent %q (%s) is no longer in the Daemon.", oldTitle, id)
		}
		return "", fmt.Errorf("The agent was not renamed: %v", err)
	}
	live := cleanTitle(s.Title())
	if userRenamed || (live != "" && live != oldTitle) {
		currentTitle := cmp.Or(live, oldTitle)
		c.update(w, func() {
			a.Title = currentTitle
			a.UserRenamed = true
		})
		return "", fmt.Errorf("The user renamed agent %q (%s), so its title stays.", currentTitle, id)
	}
	if newTitle == oldTitle {
		return fmt.Sprintf("Agent %q (%s) already has that title.", newTitle, id), nil
	}
	if err := c.cfg.Sessions.Rename(ctx, id, newTitle); err != nil {
		return "", fmt.Errorf("The agent was not renamed: %v", err)
	}
	c.update(w, func() { a.Title = newTitle })
	return fmt.Sprintf("Renamed agent %q (%s) (was %q).", newTitle, id, oldTitle), nil
}

// InterruptAgent implements gateway.WorkstreamAgentController.
func (c *Coordinator) InterruptAgent(ctx context.Context, wsID, agentID string) error {
	w, err := c.find(wsID)
	if err != nil {
		return err
	}
	a, err := c.agentOfWorkstream(w, agentID)
	if err != nil {
		return &gateway.RefusedRequest{Reason: err.Error()}
	}
	return c.inOrder(ctx, a, func(ctx context.Context) error { return c.interrupt(ctx, w, a) })
}

// RenameAgent implements gateway.WorkstreamAgentController.
func (c *Coordinator) RenameAgent(ctx context.Context, wsID, agentID, title string) error {
	w, err := c.find(wsID)
	if err != nil {
		return err
	}
	title = cleanTitle(title)
	if title == "" {
		return refuse("Enter an agent name.")
	}
	if utf8.RuneCountInString(title) > maxAgentTitle {
		return refuse("Agent name is longer than %d characters.", maxAgentTitle)
	}
	a, err := c.agentOfWorkstream(w, agentID)
	if err != nil {
		return &gateway.RefusedRequest{Reason: err.Error()}
	}
	return c.inOrder(ctx, a, func(ctx context.Context) error {
		_, err := c.renameAgent(ctx, w, a, title)
		if err != nil {
			return &gateway.RefusedRequest{Reason: err.Error()}
		}
		return nil
	})
}

// ArchiveAgent implements gateway.WorkstreamAgentController.
func (c *Coordinator) ArchiveAgent(ctx context.Context, wsID, agentID string, force bool) (gateway.WorkstreamAgentArchived, error) {
	w, err := c.find(wsID)
	if err != nil {
		return gateway.WorkstreamAgentArchived{}, err
	}
	a, err := c.agentOfWorkstream(w, agentID)
	if err != nil {
		return gateway.WorkstreamAgentArchived{}, &gateway.RefusedRequest{Reason: err.Error()}
	}
	var out gateway.WorkstreamAgentArchived
	err = c.inOrder(ctx, a, func(ctx context.Context) error {
		removed, kept, err := c.archiveAgentWithOptions(ctx, w, a, force)
		if err != nil {
			return err
		}
		out.Removed = removed
		if kept != "" {
			out.KeptWorktree = a.WorktreePath
			out.Reason = kept
		}
		return nil
	})
	return out, err
}

func (c *Coordinator) interrupt(ctx context.Context, w *Workstream, a *Agent) error {
	c.cancelChildWatch(a)
	c.update(w, func() { a.Awaiting = false })
	return c.cfg.Sessions.Interrupt(ctx, c.newest(ctx, w, a))
}

func (c *Coordinator) agentBusyReason(ctx context.Context, id string) string {
	if s := c.cfg.Sessions.Session(id); s != nil && c.cfg.Sessions.Following(id) {
		if working(s) {
			return "agent is working"
		}
		p, q := c.cfg.Sessions.Pending(id)
		if p > 0 || q > 0 {
			return "agent is waiting on the user"
		}
	}
	opened := c.openedSessions(ctx)
	if o, ok := opened[id]; ok {
		if o.WorkingState != "" && o.WorkingState != protocol.DroidWorkingStateIdle {
			return "agent is working"
		}
		if (o.PendingPermissionRequestCount != nil && *o.PendingPermissionRequestCount > 0) ||
			(o.PendingAskUserRequestCount != nil && *o.PendingAskUserRequestCount > 0) {
			return "agent is waiting on the user"
		}
		if o.BackgroundWorkCount != nil && *o.BackgroundWorkCount > 0 {
			return "agent has background work running"
		}
	}
	for _, o := range opened {
		if o.CallingSessionID != id || o.SessionID == id {
			continue
		}
		if (o.WorkingState != "" && o.WorkingState != protocol.DroidWorkingStateIdle) ||
			(o.PendingPermissionRequestCount != nil && *o.PendingPermissionRequestCount > 0) ||
			(o.PendingAskUserRequestCount != nil && *o.PendingAskUserRequestCount > 0) {
			return "agent has active subagents"
		}
	}
	return ""
}

func (c *Coordinator) archiveAgentWithOptions(ctx context.Context, w *Workstream, a *Agent, force bool) (removed bool, kept string, err error) {
	return c.archiveAgentInternal(ctx, w, a, force, force)
}

func (c *Coordinator) archiveAgentInternal(ctx context.Context, w *Workstream, a *Agent, skipBusyCheck, forceWorktree bool) (removed bool, kept string, err error) {
	c.cancelChildWatch(a)
	id := c.newest(ctx, w, a)
	if !skipBusyCheck {
		if why := c.agentBusyReason(ctx, id); why != "" {
			return false, "", &gateway.ConflictError{
				Code:   "agent_busy",
				Reason: fmt.Sprintf("agent_busy: %s (%s); pass force: true to interrupt and archive", a.Title, why),
			}
		}
	}
	gone, err := c.stopAgent(ctx, w, a)
	if err != nil {
		return false, "", err
	}
	id = c.sessionOf(a)
	c.mu.Lock()
	path, base := a.WorktreePath, a.BaseBranch
	c.mu.Unlock()
	var archivedWith bool
	if path != "" {
		removed, archivedWith, kept = c.removeWorktree(ctx, id, path, base, forceWorktree)
	}
	switch {
	case archivedWith || gone:
		if c.cfg.Sessions.Following(id) {
			if err := c.cfg.Sessions.Close(ctx, id); err != nil {
				c.cfg.Log("closing agent " + id + ": " + err.Error())
			}
		}
	default:
		if err := c.cfg.Sessions.Archive(ctx, id); err != nil && !hostsession.IsSessionNotFound(err) {
			return removed, kept, err
		}
	}
	c.mu.Lock()
	earlier := slices.Clone(a.PreviousSessionIDs)
	c.mu.Unlock()
	if err := c.archiveLinks(ctx, earlier); err != nil {
		return removed, kept, err
	}
	c.update(w, func() {
		a.ArchivedAt = c.now()
		delete(c.failedTurns, a)
		delete(c.unattendedFailures, a)
	})
	c.clearDeliveryKey(deliveryKey{Workstream: w.ID, Agent: a}, "skipped", "target_archived")
	c.pauseAutomationsForTargets(slices.Concat([]string{id}, earlier), l10n.N("The session it delivers to was archived."))
	return removed, kept, nil
}

// stopAgent stops an agent's turn, whose end the orchestrator then no
// longer waits on; gone reports a Session the Daemon no longer has. Run in
// the agent's line of work, so that the end of the stopped turn comes
// after it.
func (c *Coordinator) stopAgent(ctx context.Context, w *Workstream, a *Agent) (gone bool, err error) {
	err = c.cfg.Sessions.StopTurn(ctx, c.newest(ctx, w, a))
	gone = hostsession.IsSessionNotFound(err)
	if err != nil && !gone {
		return false, err
	}
	c.update(w, func() { a.Awaiting = false })
	return gone, nil
}

// archiveLinks archives the Sessions a Session was handed off from; one
// archived already counts as archived.
func (c *Coordinator) archiveLinks(ctx context.Context, ids []string) error {
	for _, id := range ids {
		if err := c.cfg.Sessions.Archive(ctx, id); err != nil && !hostsession.IsSessionNotFound(err) {
			return fmt.Errorf("archiving %s, which was handed off: %w", id, err)
		}
	}
	return nil
}

// removeWorktree has the Daemon remove an agent's worktree and its branch,
// as Settings → Worktrees does, when they hold nothing unmerged (checking
// squash/rebase/PR merged status unless force is set); kept says why they stay.
func (c *Coordinator) removeWorktree(ctx context.Context, id, path, base string, force bool) (removed, archived bool, kept string) {
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return false, false, ""
	}
	if !force {
		held, err := unmergedWork(ctx, path, base)
		if err != nil {
			return false, false, "it could not be checked: " + err.Error()
		}
		if held != "" && !strings.Contains(held, "uncommitted changes") && c.branchPRMerged(ctx, id, path) {
			held = ""
		}
		if held != "" {
			return false, false, held
		}
	}
	cl, err := c.cfg.Sessions.Client()
	if err != nil {
		return false, false, "it could not be removed: " + err.Error()
	}
	yes, no := true, false
	res, err := cl.CleanupWorktree(ctx, protocol.CleanupWorktreeParams{WorktreePath: path, DeleteLocalBranch: &yes, DeleteRemoteBranch: &no})
	switch {
	case err != nil:
		return false, false, "it could not be removed: " + err.Error()
	case !res.WorktreeRemoved:
		return false, slices.Contains(res.ArchivedSessionIDs, id), "the Daemon kept it (" + cmp.Or(string(res.PreservedReason), "no reason given") + ")"
	}
	return true, slices.Contains(res.ArchivedSessionIDs, id), ""
}

func (c *Coordinator) branchPRMerged(ctx context.Context, sessionID, worktreePath string) bool {
	cl, err := c.cfg.Sessions.Client()
	if err != nil {
		return false
	}
	prCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	subj, err := protocol.NewDaemonPullRequestSubject(protocol.DaemonPullRequestSubjectBranch{
		Kind:      protocol.DaemonPullRequestSubjectKindBranch,
		SessionID: sessionID,
		Cwd:       worktreePath,
	})
	if err != nil {
		return false
	}
	res, err := cl.ResolvePullRequestStatuses(prCtx, protocol.ResolvePullRequestStatusesParams{
		Lookups: []protocol.DaemonPullRequestLookup{{Subject: subj}},
	})
	if err != nil {
		return false
	}
	for _, r := range res.Statuses {
		if r.Record != nil && r.Record.State == protocol.DaemonPullRequestStateMerged {
			return true
		}
	}
	return false
}

// Archive archives a Workstream: every agent as archive_agent does, then the
// orchestrator. The Shared Folder stays. It answers the worktrees kept. One
// cut short goes on, when asked again, with what it had not archived; a
// Workstream the record calls archived archives its Sessions again, so that
// Sessions the Daemon still has open are cleaned up instead of leaving an
// archive action that always refuses.
func (c *Coordinator) Archive(ctx context.Context, id string) ([]string, error) {
	c.mu.Lock()
	w := c.all[id]
	if w == nil {
		c.mu.Unlock()
		return nil, refuse("There is no workstream %s.", id)
	}
	if c.archiving[w.ID] {
		c.mu.Unlock()
		return nil, refuse("The workstream %q is already being archived.", w.Title)
	}
	c.archiving[w.ID] = true
	alreadyArchived := w.ArchivedAt != ""
	var agents []*Agent
	// Sessions of agents the record calls archived may still be open in
	// the Daemon, such as one an earlier archive left behind or a Client
	// restored; archive them again when the Workstream is already archived.
	var staleAgentSessions []string
	for _, a := range w.Agents {
		if a.ArchivedAt == "" {
			agents = append(agents, a)
			continue
		}
		if alreadyArchived {
			staleAgentSessions = append(staleAgentSessions, a.SessionID)
			staleAgentSessions = append(staleAgentSessions, a.PreviousSessionIDs...)
		}
	}
	orchestratorID := w.OrchestratorID
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.archiving, w.ID)
		c.mu.Unlock()
	}()
	// Every working agent is stopped at once, so that archiving many of them
	// fits in the time a Gateway request has. One that does not stop is
	// still waited on, should the archive stop before it.
	var wg sync.WaitGroup
	for _, a := range agents {
		wg.Go(func() {
			err := c.inOrder(ctx, a, func(ctx context.Context) error {
				_, err := c.stopAgent(ctx, w, a)
				return err
			})
			if err != nil {
				c.cfg.Log("stopping agent " + a.Title + ": " + err.Error())
			}
		})
	}
	wg.Wait()
	c.stopWakeGate(w.ID)
	kept := []string{}
	for _, a := range agents {
		var why string
		err := c.inOrder(ctx, a, func(ctx context.Context) (err error) {
			_, why, err = c.archiveAgentInternal(ctx, w, a, true, false)
			return err
		})
		if err != nil {
			return kept, fmt.Errorf("archiving agent %q: %w", a.Title, err)
		}
		if why != "" {
			kept = append(kept, a.WorktreePath)
		}
	}
	if err := c.archiveSessions(ctx, staleAgentSessions); err != nil {
		return kept, fmt.Errorf("archiving an agent: %w", err)
	}
	orch := c.newest(ctx, w, nil)
	c.mu.Lock()
	orchestratorSessions := slices.Concat([]string{orchestratorID, orch}, w.PreviousOrchestratorIDs)
	c.mu.Unlock()
	if err := c.archiveSessions(ctx, orchestratorSessions); err != nil {
		return kept, fmt.Errorf("archiving the orchestrator: %w", err)
	}
	c.update(w, func() {
		if w.ArchivedAt == "" {
			w.ArchivedAt = c.now()
		}
	})
	c.clearDeliveryQueuesForWorkstream(w.ID, "skipped", "workstream_archived")
	c.pauseAutomationsForWorkstream(w.ID, l10n.N("Its Workstream was archived."))
	return kept, nil
}

// archiveSessions archives ids in the Daemon; one the Daemon no longer has
// counts as archived. Empty and repeated ids are skipped.
func (c *Coordinator) archiveSessions(ctx context.Context, ids []string) error {
	seen := map[string]bool{}
	for _, id := range ids {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if err := c.cfg.Sessions.Archive(ctx, id); err != nil && !hostsession.IsSessionNotFound(err) {
			return fmt.Errorf("archiving %s: %w", id, err)
		}
	}
	return nil
}

func (c *Coordinator) hear(e hostsession.Event) {
	switch e := e.(type) {
	case hostsession.WorkingChanged:
		c.mu.Lock()
		c.activity[e.SessionID] = c.cfg.Now()
		member := c.memberLocked(e.SessionID)
		c.mu.Unlock()
		if w := c.orchestratorOf(e.SessionID); w != nil {
			c.noteOrchestratorActivity(w.ID, c.cfg.Now())
		}
		if _, a := c.agentOf(e.SessionID); a != nil && e.State != protocol.DroidWorkingStateIdle {
			c.cancelChildWatch(a)
		}
		if member {
			c.changed()
		}
		c.signalFlush(e.SessionID)
	case hostsession.SettingsUpdated:
		c.mu.Lock()
		news := c.news[e.SessionID]
		member := c.memberLocked(e.SessionID)
		c.mu.Unlock()
		if w := c.orchestratorOf(e.SessionID); w != nil {
			if s := c.cfg.Sessions.Session(e.SessionID); s != nil {
				if al := string(s.Settings().AutonomyLevel); al != "" {
					c.mu.Lock()
					if w.AutonomyLevel != al {
						w.AutonomyLevel = al
						c.save(w)
					}
					c.mu.Unlock()
				}
			}
		}
		if member {
			// droid's new tool mode for a changed model comes this way.
			c.changed()
		}
		if news != nil {
			select {
			case news <- struct{}{}:
			default:
			}
		}
		c.signalFlush(e.SessionID)
	case hostsession.TurnEnded:
		if w := c.orchestratorOf(e.SessionID); w != nil {
			c.noteOrchestratorActivity(w.ID, c.cfg.Now())
		}
		if _, a := c.agentOf(e.SessionID); a != nil {
			c.cancelChildWatch(a)
			c.serial(a, func() { c.turnEnded(e) })
		}
		c.signalFlush(e.SessionID)
	}
}

func (c *Coordinator) cancelChildWatch(a *Agent) {
	c.mu.Lock()
	if cancel := c.childWatch[a]; cancel != nil {
		cancel()
		delete(c.childWatch, a)
	}
	c.mu.Unlock()
}

func (c *Coordinator) hasActiveChildSubagents(ctx context.Context, agentSessionID string) bool {
	for _, o := range c.openedSessions(ctx) {
		if o.CallingSessionID != agentSessionID || o.SessionID == agentSessionID {
			continue
		}
		if (o.WorkingState != "" && o.WorkingState != protocol.DroidWorkingStateIdle) ||
			(o.PendingPermissionRequestCount != nil && *o.PendingPermissionRequestCount > 0) ||
			(o.PendingAskUserRequestCount != nil && *o.PendingAskUserRequestCount > 0) {
			return true
		}
	}
	return false
}

func (c *Coordinator) startChildWatch(w *Workstream, a *Agent, e hostsession.TurnEnded) {
	if !c.begin() {
		return
	}
	watchCtx, cancel := context.WithCancel(c.life)
	c.mu.Lock()
	if prev := c.childWatch[a]; prev != nil {
		prev()
	}
	c.childWatch[a] = cancel
	c.mu.Unlock()
	go func() {
		defer c.work.Done()
		defer cancel()
		tick := time.NewTicker(childWatchInterval)
		defer tick.Stop()
		for {
			select {
			case <-watchCtx.Done():
				return
			case <-tick.C:
				if !c.hasActiveChildSubagents(watchCtx, e.SessionID) {
					c.mu.Lock()
					if c.childWatch[a] != nil {
						delete(c.childWatch, a)
					}
					c.mu.Unlock()
					c.serial(a, func() { c.finalizeTurnEnded(w, a, e) })
					return
				}
			}
		}
	}()
}

// turnEnded tells the orchestrator of the end of an agent's turn it waited
// on, unless the agent reported since the last message and the turn
// completed; an agent working again, or still having active child Task
// subagents, stays awaited until settled. An idle agent then takes new settings.
func (c *Coordinator) turnEnded(e hostsession.TurnEnded) {
	w, a := c.agentOf(e.SessionID)
	if a == nil {
		return
	}
	if e.Error == hostsession.SessionGone {
		c.agentGone(w, a, e.SessionID)
		return
	}
	c.mu.Lock()
	c.activity[e.SessionID] = c.cfg.Now()
	c.mu.Unlock()
	for deadline := time.Now().Add(settleWait); working(c.cfg.Sessions.Session(e.SessionID)) && time.Now().Before(deadline); {
		select {
		case <-c.life.Done():
			return
		case <-time.After(20 * time.Millisecond):
		}
	}
	if working(c.cfg.Sessions.Session(e.SessionID)) {
		return
	}
	if !isFailureCompletion(e.Reason) && c.hasActiveChildSubagents(c.life, e.SessionID) {
		c.startChildWatch(w, a, e)
		return
	}
	c.finalizeTurnEnded(w, a, e)
}

func (c *Coordinator) finalizeTurnEnded(w *Workstream, a *Agent, e hostsession.TurnEnded) {
	if working(c.cfg.Sessions.Session(e.SessionID)) {
		return
	}
	c.mu.Lock()
	if w.ArchivedAt != "" || a.ArchivedAt != "" {
		c.mu.Unlock()
		return
	}
	awaiting, reported := a.Awaiting, a.ReportedSinceMessage
	a.Awaiting = false
	failed := isFailureCompletion(e.Reason)
	var advice string
	switch {
	case failed:
		c.failedTurns[a]++
		advice = failureGuidance(e.Reason, c.failedTurns[a])
	case e.Reason == protocol.AgentTurnCompletionReasonCompleted || e.Reason == protocol.AgentTurnCompletionReasonSpecHandoff:
		delete(c.failedTurns, a)
	}
	var listenerPaused []string
	if a.Unattended {
		if status, _ := automationwork.Outcome(e); status == automations.RunFailed {
			n := c.unattendedFailures[a] + 1
			if n >= maxListenerFailures {
				delete(c.unattendedFailures, a)
				listenerPaused = slices.Concat([]string{a.SessionID}, a.PreviousSessionIDs)
			} else {
				c.unattendedFailures[a] = n
			}
		} else {
			delete(c.unattendedFailures, a)
		}
	}
	c.save(w)
	title := a.Title
	unattended := a.Unattended
	agentBranch := a.Branch
	c.mu.Unlock()
	if !unattended && strings.TrimSpace(e.LastReply) != "" {
		c.rememberPRText(w.ID, e.SessionID, ownership.SourceReply, agentBranch, e.LastReply)
	}
	ctx, cancel := context.WithTimeout(c.life, time.Minute)
	defer cancel()
	if len(listenerPaused) > 0 {
		names := c.pauseAutomationsForTargets(listenerPaused, l10n.N("Paused because its listener Agent failed repeatedly."))
		notice := fromAgent(title, e.SessionID) + " It failed " + strconv.Itoa(maxListenerFailures) + " turns in a row."
		if len(names) > 0 {
			notice += " Droi paused its automations. Paused: " + strings.Join(names, ", ") + "."
		} else {
			notice += " Nothing was paused."
		}
		if err := c.deliverAgentMessage(ctx, w, e.SessionID, "update", true, notice); err != nil {
			c.cfg.Log("telling the orchestrator of listener " + e.SessionID + ": " + err.Error())
		}
	}
	if msg := endNotice(title, e.SessionID, turnReason(e), failed, reported, advice, e.LastReply); awaiting && msg != "" {
		if err := c.deliverAgentMessage(ctx, w, e.SessionID, "done", failed, msg); err != nil {
			c.cfg.Log("telling the orchestrator of agent " + e.SessionID + ": " + err.Error())
		}
	} else if other, known := c.otherAgentsWorking(w, e.SessionID); known && other == 0 {
		c.flushWakeGate(w.ID)
	}
	if err := c.moveAgent(ctx, w, a); err != nil {
		c.cfg.Log("moving agent " + e.SessionID + " to the workstream's settings: " + err.Error())
	}
	// Awaiting is cleared above; a queued event may now go. The signal is
	// asynchronous, so it never blocks this line or deadlocks on it.
	c.signalFlush(e.SessionID)
}

// pauseAutomationsForTargets asks the Host to pause Automations delivering
// to any of ids; it returns the paused Automations' names.
func (c *Coordinator) pauseAutomationsForTargets(ids []string, reason string) []string {
	if c.cfg.PauseByTargets == nil {
		return nil
	}
	seen := map[string]bool{}
	var targets []string
	for _, id := range ids {
		if id != "" && !seen[id] {
			seen[id] = true
			targets = append(targets, id)
		}
	}
	if len(targets) == 0 {
		return nil
	}
	return c.cfg.PauseByTargets(targets, reason)
}

// pauseAutomationsForWorkstream pauses Automations delivering to any current
// or previous Session of the Workstream's orchestrator or agents.
func (c *Coordinator) pauseAutomationsForWorkstream(id, reason string) []string {
	c.mu.Lock()
	w := c.all[id]
	var ids []string
	if w != nil {
		ids = append(ids, w.OrchestratorID)
		ids = append(ids, w.PreviousOrchestratorIDs...)
		for _, a := range w.Agents {
			ids = append(ids, a.SessionID)
			ids = append(ids, a.PreviousSessionIDs...)
		}
	}
	c.mu.Unlock()
	return c.pauseAutomationsForTargets(ids, reason)
}

// agentGone records an agent whose Session id the Daemon no longer has,
// such as one archived from a Client, as archived, and notifies the
// orchestrator when it was still active.
func (c *Coordinator) agentGone(w *Workstream, a *Agent, id string) {
	ctx, cancel := context.WithTimeout(c.life, time.Minute)
	defer cancel()
	if c.newest(ctx, w, a) != id {
		return
	}
	var (
		title     string
		wasActive bool
	)
	c.update(w, func() {
		wasActive = a.ArchivedAt == ""
		title = a.Title
		a.Awaiting, a.ArchivedAt = false, c.now()
		delete(c.failedTurns, a)
		delete(c.unattendedFailures, a)
	})
	c.clearDeliveryKey(deliveryKey{Workstream: w.ID, Agent: a}, "skipped", "target_archived")
	c.mu.Lock()
	ids := slices.Clone(a.PreviousSessionIDs)
	ids = append(ids, a.SessionID)
	c.mu.Unlock()
	c.pauseAutomationsForTargets(ids, l10n.N("The session it delivers to was archived."))
	if wasActive {
		_ = c.deliverAgentMessage(ctx, w, id, "done", true, externalArchiveNotice(title, id))
	}
}

// turnReason is why a turn ended, as the orchestrator is told.
func turnReason(e hostsession.TurnEnded) string {
	reason := cmp.Or(string(e.Reason), "unknown")
	if e.Error != "" {
		reason += ": " + e.Error
	}
	return reason
}

// resume tells each orchestrator of the agents it waited on that are idle
// now that Droi has restarted; it follows the working ones, whose turn end
// tells it, and applies any pending agent model settings.
func (c *Coordinator) resume(ctx context.Context) {
	type waiting struct {
		w *Workstream
		a *Agent
	}
	var todo []waiting
	c.mu.Lock()
	for _, w := range c.all {
		if w.ArchivedAt != "" {
			continue
		}
		for _, a := range w.Agents {
			if a.ArchivedAt == "" && (a.Awaiting || a.PendingModel != "" || a.PendingReasoningEffort != "") {
				todo = append(todo, waiting{w, a})
			}
		}
	}
	c.mu.Unlock()
	for _, t := range todo {
		_ = c.inOrder(ctx, t.a, func(ctx context.Context) error {
			c.resumeAgent(ctx, t.w, t.a)
			return nil
		})
	}
}

// resumeAgent checks the recorded turn outcome of one agent the orchestrator
// waited on, notifies the orchestrator accurately, and applies pending settings.
func (c *Coordinator) resumeAgent(ctx context.Context, w *Workstream, a *Agent) {
	id := c.newest(ctx, w, a)
	s, err := c.follow(ctx, id, agentHiddenTools(a))
	switch {
	case hostsession.IsSessionNotFound(err):
		c.agentGone(w, a, id)
		return
	case err != nil:
		c.cfg.Log("following agent " + id + ": " + err.Error())
		s = nil
	case working(s):
		return
	}
	c.mu.Lock()
	still, reported, lastTurnID := a.Awaiting, a.ReportedSinceMessage, a.LastTurnID
	a.Awaiting = false
	title := a.Title
	c.save(w)
	c.mu.Unlock()
	if still {
		orch := c.newest(ctx, w, nil)
		reply := ""
		if s != nil {
			reply = lastReply(s)
		}
		var notice string
		if reason, final, ok := c.cfg.Sessions.TurnOutcome(ctx, id, lastTurnID); ok {
			if final != "" {
				reply = final
			}
			failed := isFailureCompletion(reason)
			var advice string
			if failed {
				c.mu.Lock()
				c.failedTurns[a]++
				advice = failureGuidance(reason, c.failedTurns[a])
				c.mu.Unlock()
			}
			notice = endNotice(title, id, string(reason), failed, reported, advice, reply)
		} else if !reported {
			notice = noReportMessage(title, id, restartReason, "", reply)
		}
		if notice != "" {
			if err := c.send(ctx, orch, orchestratorHidden(), notice); err != nil {
				c.cfg.Log("telling the orchestrator of agent " + id + ": " + err.Error())
			}
		}
	}
	if err := c.moveAgent(ctx, w, a); err != nil {
		c.cfg.Log("moving agent " + id + " to the workstream's settings: " + err.Error())
	}
}

// lastReply is the text of a Session's last assistant message that has any.
func lastReply(s *session.Session) string {
	msgs := s.Messages()
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role != protocol.MessageRoleAssistant {
			continue
		}
		var text strings.Builder
		for _, b := range msgs[i].Content {
			if v, err := b.Value(); err == nil {
				if tb, ok := v.(*protocol.TextBlock); ok {
					text.WriteString(tb.Text)
				}
			}
		}
		if text.Len() > 0 {
			return text.String()
		}
	}
	return ""
}
