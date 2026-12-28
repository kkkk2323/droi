package workstream

import (
	"context"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/kkkk2323/droi/apps/native/internal/hostsession"
	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
)

// TargetState says what a Session id names for event delivery.
type TargetState string

const (
	TargetOK                 TargetState = ""
	TargetNotFound           TargetState = "not_found"
	TargetArchived           TargetState = "target_archived"
	TargetWorkstreamArchived TargetState = "workstream_archived"
)

// EventDelivery is one event or prompt to deliver into an existing Session.
type EventDelivery struct {
	DeliveryID string
	Target     string
	// Mode is "wake" (the default) or "notice".
	Mode       string
	WakeText   string
	NoticeText string
	// OnStatus reports queued, dispatched, skipped and failed. It is called
	// on the caller's goroutine or the delivery loop, never while c.mu is
	// held; it must not block.
	OnStatus func(status, reason, sessionID string)
}

const (
	maxDeliveryQueue     = 32
	maxDeliveryRetries   = 3
	maxDeliveryLineTries = 8
	deliveryFlushBuffer  = 64
	deliveryRetryDelay   = time.Minute
)

// deliveryKey is the target an event belongs to, independent of the Session
// a handoff moves it to: a Workstream's orchestrator, or one of its Agents.
type deliveryKey struct {
	Workstream string
	Agent      *Agent // nil for the orchestrator
}

// targetInfo is what an id names: a Workstream's orchestrator or agent,
// with the Session it is now.
type targetInfo struct {
	Workstream *Workstream
	Agent      *Agent
	SessionID  string
	State      TargetState
}

type queuedEvent struct {
	d       EventDelivery
	retries int
}

// deliveryQueue holds the waiting events of one deliveryKey. The head is
// moved to inFlight under c.mu before it is sent, so a concurrent handoff
// or flush can never send the same event twice or strand it under an old
// Session id. clearedStatus records why waiting events were taken away
// while inFlight was sending, for a retriable result that must not requeue.
type deliveryQueue struct {
	items         []*queuedEvent
	inFlight      []*queuedEvent
	clearedStatus string
	clearedReason string
}

func notifyDelivery(fn func(status, reason, sessionID string), status, reason, sessionID string) {
	if fn != nil {
		fn(status, reason, sessionID)
	}
}

func deliveryKeyFor(info targetInfo) deliveryKey {
	return deliveryKey{Workstream: info.Workstream.ID, Agent: info.Agent}
}

// resolveTarget finds the Workstream Session id names, including a Session
// it was handed off from, and follows the handoff chain read-only. It never
// mutates a record; DeliverEvent takes over nothing.
func (c *Coordinator) resolveTarget(id string) targetInfo {
	id = strings.TrimSpace(id)
	if id == "" {
		return targetInfo{State: TargetNotFound}
	}
	var (
		w    *Workstream
		a    *Agent
		role string
	)
	c.mu.Lock()
	for _, x := range c.all {
		if x.OrchestratorID == id || slices.Contains(x.PreviousOrchestratorIDs, id) {
			w, role = x, sessions.WorkstreamOrchestrator
			break
		}
		for _, ag := range x.Agents {
			if ag.SessionID == id || slices.Contains(ag.PreviousSessionIDs, id) {
				w, a, role = x, ag, sessions.WorkstreamAgent
				break
			}
		}
		if w != nil {
			break
		}
	}
	c.mu.Unlock()
	if w == nil {
		// A Session handed off to before the record took it over: its
		// transcript's parent chain reaches one the record knows.
		w, a, role = c.pendingHandoff(id)
		if w == nil || (role == sessions.WorkstreamAgent && a == nil) {
			return targetInfo{State: TargetNotFound}
		}
	}
	c.mu.Lock()
	archivedW := w.ArchivedAt != "" || c.archiving[w.ID]
	archivedA := a != nil && a.ArchivedAt != ""
	current := w.OrchestratorID
	if role == sessions.WorkstreamAgent {
		current = a.SessionID
	}
	c.mu.Unlock()
	if archivedW {
		return targetInfo{Workstream: w, Agent: a, SessionID: current, State: TargetWorkstreamArchived}
	}
	if archivedA {
		return targetInfo{Workstream: w, Agent: a, SessionID: current, State: TargetArchived}
	}
	if next, _ := c.newestLink(w.ID, current, role); next != current {
		current = next
	}
	return targetInfo{Workstream: w, Agent: a, SessionID: current, State: TargetOK}
}

// targetForKey resolves a stable deliveryKey to its Workstream record and
// current Session id, following a pending handoff read-only.
func (c *Coordinator) targetForKey(key deliveryKey) targetInfo {
	c.mu.Lock()
	w := c.all[key.Workstream]
	if w == nil {
		c.mu.Unlock()
		return targetInfo{State: TargetNotFound}
	}
	a := key.Agent
	if a != nil && !slices.Contains(w.Agents, a) {
		c.mu.Unlock()
		return targetInfo{Workstream: w, State: TargetArchived}
	}
	archivedW := w.ArchivedAt != "" || c.archiving[w.ID]
	archivedA := a != nil && a.ArchivedAt != ""
	current := w.OrchestratorID
	role := sessions.WorkstreamOrchestrator
	if a != nil {
		current, role = a.SessionID, sessions.WorkstreamAgent
	}
	c.mu.Unlock()
	if archivedW {
		return targetInfo{Workstream: w, Agent: a, SessionID: current, State: TargetWorkstreamArchived}
	}
	if archivedA {
		return targetInfo{Workstream: w, Agent: a, SessionID: current, State: TargetArchived}
	}
	if next, _ := c.newestLink(w.ID, current, role); next != current {
		current = next
	}
	return targetInfo{Workstream: w, Agent: a, SessionID: current, State: TargetOK}
}

// pendingHandoff finds the Workstream, agent (nil for an orchestrator) and
// role of a Session handed off to that the records do not name yet, by
// walking its transcript's parents to a Session they do. It is read-only.
func (c *Coordinator) pendingHandoff(id string) (*Workstream, *Agent, string) {
	md, ok := c.links.tag(id)
	if !ok {
		return nil, nil, ""
	}
	role := md["role"]
	if role != sessions.WorkstreamOrchestrator && role != sessions.WorkstreamAgent {
		return nil, nil, ""
	}
	c.mu.Lock()
	w := c.all[md["workstreamId"]]
	c.mu.Unlock()
	if w == nil {
		return nil, nil, ""
	}
	prev := id
	for range maxLinks {
		if prev = c.links.parent(prev); prev == "" {
			return nil, nil, ""
		}
		c.mu.Lock()
		if role == sessions.WorkstreamOrchestrator {
			if w.OrchestratorID == prev || slices.Contains(w.PreviousOrchestratorIDs, prev) {
				c.mu.Unlock()
				return w, nil, role
			}
		} else {
			for _, ag := range w.Agents {
				if ag.SessionID == prev || slices.Contains(ag.PreviousSessionIDs, prev) {
					c.mu.Unlock()
					return w, ag, role
				}
			}
		}
		c.mu.Unlock()
	}
	return nil, nil, ""
}

// ensureCurrent records a handoff of the target's Session before a delivery
// uses it, so the Workstream's records follow the Session it now is. It runs
// on the target's line of work.
func (c *Coordinator) ensureCurrent(ctx context.Context, info targetInfo) targetInfo {
	if info.State != TargetOK || info.Workstream == nil {
		return info
	}
	c.mu.Lock()
	w := c.all[info.Workstream.ID]
	a := info.Agent
	if a != nil {
		if x := agentIn(w, a.SessionID); x != nil {
			a = x
		}
	}
	c.mu.Unlock()
	if w == nil {
		return info
	}
	if cur := c.newest(ctx, w, a); cur != "" {
		info.SessionID = cur
	}
	return info
}

func (c *Coordinator) isArchiving(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.archiving[id]
}

// ResolveSession is the current Session id of the Workstream orchestrator or
// agent id names, with why it cannot take a delivery. It is read-only.
func (c *Coordinator) ResolveSession(id string) (string, TargetState) {
	info := c.resolveTarget(id)
	return info.SessionID, info.State
}

// DeliverEvent is the only way an event reaches an existing Session. A
// busy target (working, waiting on the user, awaiting a report) gets the
// event queued, never sent into the running turn; a queued event is
// flushed asynchronously when the target is idle.
func (c *Coordinator) DeliverEvent(ctx context.Context, d EventDelivery) (status, reason string) {
	info := c.resolveTarget(d.Target)
	if info.State != TargetOK {
		status, reason = "skipped", string(info.State)
		notifyDelivery(d.OnStatus, status, reason, "")
		return
	}
	if info.Agent != nil {
		var st, rs string
		err := c.inOrder(ctx, info.Agent, func(ctx context.Context) error {
			cur := c.resolveTarget(d.Target)
			if cur.State != TargetOK {
				st, rs = "skipped", string(cur.State)
				notifyDelivery(d.OnStatus, st, rs, "")
				return nil
			}
			cur = c.ensureCurrent(ctx, cur)
			st, rs = c.deliverOnLine(ctx, cur, d)
			return nil
		})
		if errors.Is(err, errClosed) {
			st, rs = "failed", "host_stopped"
			notifyDelivery(d.OnStatus, st, rs, "")
		} else if err != nil {
			st, rs = c.deliveryError(err)
			notifyDelivery(d.OnStatus, st, rs, "")
		}
		return st, rs
	}
	// An orchestrator is serialised by Session id. A handoff may move it to
	// a new Session while this waits for the line, so it tries again on the
	// new Session's line.
	for range maxDeliveryLineTries {
		info := c.resolveTarget(d.Target)
		if info.State != TargetOK {
			st, rs := "skipped", string(info.State)
			notifyDelivery(d.OnStatus, st, rs, "")
			return st, rs
		}
		key := info.SessionID
		var st, rs string
		var moved bool
		<-c.serialSession(key, func() {
			ctx, cancel := context.WithCancel(ctx)
			defer cancel()
			defer context.AfterFunc(c.life, cancel)()
			if c.life.Err() != nil || ctx.Err() != nil {
				return
			}
			cur := c.resolveTarget(d.Target)
			if cur.State != TargetOK {
				st, rs = "skipped", string(cur.State)
				notifyDelivery(d.OnStatus, st, rs, "")
				return
			}
			cur = c.ensureCurrent(ctx, cur)
			if cur.SessionID != key {
				moved = true
				return
			}
			st, rs = c.deliverOnLine(ctx, cur, d)
		})
		if moved {
			continue
		}
		if st == "" && rs == "" {
			st, rs = "failed", "host_stopped"
			notifyDelivery(d.OnStatus, st, rs, "")
		}
		return st, rs
	}
	status, reason = "failed", "host_stopped"
	notifyDelivery(d.OnStatus, status, reason, "")
	return status, reason
}

// deliverOnLine runs on the target Session's line of work, with info
// resolved to its current Session. Older queued events go first: a new
// event joins the queue and asks for a flush, so it never overtakes them.
func (c *Coordinator) deliverOnLine(ctx context.Context, info targetInfo, d EventDelivery) (string, string) {
	key := deliveryKeyFor(info)
	c.mu.Lock()
	if c.queueBusyLocked(key) {
		st, rs := c.enqueueLocked(key, d)
		if st == "queued" {
			c.signalFlushKeyLocked(key)
		}
		c.mu.Unlock()
		notifyDelivery(d.OnStatus, st, rs, "")
		return st, rs
	}
	c.mu.Unlock()
	if c.deliveryBusyReason(ctx, info) != "" {
		// The target may have gone idle between the busy check and this
		// enqueue; always signal after queueing so that wakeup is not lost.
		return c.enqueueDelivery(key, d)
	}
	item := &queuedEvent{d: d}
	c.mu.Lock()
	if c.closed || c.life.Err() != nil {
		c.mu.Unlock()
		notifyDelivery(d.OnStatus, "failed", "host_stopped", "")
		return "failed", "host_stopped"
	}
	if c.queueBusyLocked(key) {
		st, rs := c.enqueueLocked(key, d)
		if st == "queued" {
			c.signalFlushKeyLocked(key)
		}
		c.mu.Unlock()
		notifyDelivery(d.OnStatus, st, rs, "")
		return st, rs
	}
	q := c.queueLocked(key)
	q.inFlight = []*queuedEvent{item}
	c.mu.Unlock()
	st, rs := c.sendDelivery(ctx, info, d)
	c.mu.Lock()
	notifyStatus, notifyReason := st, rs
	if q = c.deliveryQueues[key]; q != nil && len(q.inFlight) == 1 && q.inFlight[0] == item {
		q.inFlight = nil
		if q.clearedStatus != "" && st == "queued" {
			notifyStatus, notifyReason = q.clearedStatus, q.clearedReason
		}
		if len(q.items) > 0 {
			c.signalFlushKeyLocked(key)
		}
		c.cleanupQueueLocked(key, q)
	}
	c.mu.Unlock()
	notifyDelivery(d.OnStatus, notifyStatus, notifyReason, info.SessionID)
	return notifyStatus, notifyReason
}

func (c *Coordinator) queueLocked(key deliveryKey) *deliveryQueue {
	q := c.deliveryQueues[key]
	if q == nil {
		q = &deliveryQueue{}
		c.deliveryQueues[key] = q
	}
	return q
}

func (c *Coordinator) queueBusyLocked(key deliveryKey) bool {
	q := c.deliveryQueues[key]
	return q != nil && (len(q.items) > 0 || len(q.inFlight) > 0)
}

func (c *Coordinator) enqueueLocked(key deliveryKey, d EventDelivery) (string, string) {
	if c.closed || c.life.Err() != nil {
		return "failed", "host_stopped"
	}
	if q := c.deliveryQueues[key]; q != nil && len(q.items) >= maxDeliveryQueue {
		return "skipped", "target_queue_full"
	}
	q := c.queueLocked(key)
	q.items = append(q.items, &queuedEvent{d: d})
	return "queued", ""
}

// enqueueDelivery queues d and always signals a flush after a successful
// enqueue, so an idle/handoff signal that raced the busy check is not lost.
func (c *Coordinator) enqueueDelivery(key deliveryKey, d EventDelivery) (string, string) {
	c.mu.Lock()
	st, rs := c.enqueueLocked(key, d)
	if st == "queued" {
		c.signalFlushKeyLocked(key)
	}
	c.mu.Unlock()
	notifyDelivery(d.OnStatus, st, rs, "")
	return st, rs
}

func (c *Coordinator) cleanupQueueLocked(key deliveryKey, q *deliveryQueue) {
	if len(q.inFlight) == 0 && len(q.items) == 0 && c.deliveryQueues[key] == q {
		delete(c.deliveryQueues, key)
	}
}

// waitingItems reports whether key has events waiting (not in flight).
func (c *Coordinator) waitingItems(key deliveryKey) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	q := c.deliveryQueues[key]
	return q != nil && len(q.items) > 0 && len(q.inFlight) == 0
}

func (c *Coordinator) deliveryBusyReason(ctx context.Context, info targetInfo) string {
	if why := c.agentBusyReason(ctx, info.SessionID); why != "" {
		return why
	}
	if info.Agent != nil {
		c.mu.Lock()
		awaiting := info.Agent.Awaiting
		c.mu.Unlock()
		if awaiting {
			return "agent is awaiting a report"
		}
	}
	return ""
}

// sendDelivery follows the target with its role's hidden tools, then sends
// a wake turn or a notice. It never goes through SessionStarter, Hold or
// the PR sessions map.
func (c *Coordinator) sendDelivery(ctx context.Context, info targetInfo, d EventDelivery) (string, string) {
	return c.sendDeliveryBatch(ctx, info, []*queuedEvent{{d: d}})
}

// deliveryMode is d's effective mode: wake unless notice.
func deliveryMode(d EventDelivery) string {
	if d.Mode == "notice" {
		return "notice"
	}
	return "wake"
}

// sendDeliveryBatch sends one or more queued events in one turn. Only an
// unattended listener's contiguous wake events are batched; every event's
// text is kept whole, so each <droi-event-data> block keeps its own bounds.
func (c *Coordinator) sendDeliveryBatch(ctx context.Context, info targetInfo, items []*queuedEvent) (string, string) {
	hidden := orchestratorHidden()
	if info.Agent != nil {
		hidden = agentHiddenTools(info.Agent)
	}
	if _, err := c.follow(ctx, info.SessionID, hidden); err != nil {
		return c.deliveryError(err)
	}
	if len(items) == 0 {
		return "dispatched", ""
	}
	mode := deliveryMode(items[0].d)
	if mode == "notice" {
		if err := c.cfg.Sessions.Notice(ctx, info.SessionID, items[0].d.NoticeText); err != nil {
			return c.deliveryError(err)
		}
		return "dispatched", ""
	}
	texts := make([]string, 0, len(items))
	for _, item := range items {
		texts = append(texts, item.d.WakeText)
	}
	if _, err := c.cfg.Sessions.SendTurn(ctx, info.SessionID, strings.Join(texts, "\n\n")); err != nil {
		return c.deliveryError(err)
	}
	return "dispatched", ""
}

// deliveryError says what a failed send means for its delivery: a Session
// the Daemon does not know is skipped, a Daemon that cannot be reached is
// retried, and anything else fails at once.
func (c *Coordinator) deliveryError(err error) (string, string) {
	switch {
	case err == nil:
		return "dispatched", ""
	case hostsession.IsSessionNotFound(err):
		return "skipped", "target_not_found"
	case errors.Is(err, errClosed), c.life.Err() != nil:
		return "failed", "host_stopped"
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return "queued", "daemon_unavailable"
	}
	var ne net.Error
	if errors.As(err, &ne) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return "queued", "daemon_unavailable"
	}
	msg := strings.ToLower(err.Error())
	for _, s := range []string{"daemon", "connection", "connect", "dial", "refused", "eof", "unavailable", "not running", "no client", "not loaded"} {
		if strings.Contains(msg, s) {
			return "queued", "daemon_unavailable"
		}
	}
	return "failed", "delivery_failed"
}

// serialSession runs fn once the work queued before it for Session id has
// run, so that messages and event deliveries to an orchestrator never
// overlap. done closes when fn has run, or at once when Close keeps it from
// running.
func (c *Coordinator) serialSession(id string, fn func()) <-chan struct{} {
	ch := make(chan struct{})
	if !c.begin() {
		close(ch)
		return ch
	}
	c.mu.Lock()
	prev := c.sessionQueue[id]
	c.sessionQueue[id] = ch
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
		if c.sessionQueue[id] == ch {
			delete(c.sessionQueue, id)
		}
		c.mu.Unlock()
		close(ch)
	}()
	return ch
}

// keyForSessionLocked maps a current or previous Session id to its target.
// c.mu is held.
func (c *Coordinator) keyForSessionLocked(id string) (deliveryKey, bool) {
	if id == "" {
		return deliveryKey{}, false
	}
	for _, w := range c.all {
		if w.OrchestratorID == id || slices.Contains(w.PreviousOrchestratorIDs, id) {
			return deliveryKey{Workstream: w.ID}, true
		}
		for _, a := range w.Agents {
			if a.SessionID == id || slices.Contains(a.PreviousSessionIDs, id) {
				return deliveryKey{Workstream: w.ID, Agent: a}, true
			}
		}
	}
	return deliveryKey{}, false
}

// signalFlush asks deliveryLoop to flush a target's queue only when that
// target actually has waiting events; it never resolves or takes over a
// target with an empty queue and never blocks.
func (c *Coordinator) signalFlush(id string) {
	if id == "" {
		return
	}
	c.mu.Lock()
	if len(c.deliveryQueues) == 0 {
		c.mu.Unlock()
		return
	}
	if key, ok := c.keyForSessionLocked(id); ok {
		c.signalFlushKeyLocked(key)
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()
	// A Session handed off to before its record took it over still names a
	// target; resolving it is read-only and never takes over.
	info := c.resolveTarget(id)
	if info.Workstream == nil {
		return
	}
	key := deliveryKeyFor(info)
	c.mu.Lock()
	c.signalFlushKeyLocked(key)
	c.mu.Unlock()
}

func (c *Coordinator) signalFlushKey(key deliveryKey) {
	c.mu.Lock()
	c.signalFlushKeyLocked(key)
	c.mu.Unlock()
}

// signalFlushKeyLocked queues a flush only when key has waiting items.
// c.mu is held.
func (c *Coordinator) signalFlushKeyLocked(key deliveryKey) {
	if c.closed || c.life.Err() != nil {
		return
	}
	q := c.deliveryQueues[key]
	if q == nil || len(q.items) == 0 {
		return
	}
	if c.flushPending == nil {
		c.flushPending = map[deliveryKey]bool{}
	}
	c.flushPending[key] = true
	select {
	case c.deliveryFlush <- struct{}{}:
	default:
	}
}

// deliveryLoop flushes delivery queues away from the Runner's event
// goroutine and away from an agent's serial line.
func (c *Coordinator) deliveryLoop() {
	for {
		select {
		case <-c.life.Done():
			return
		case <-c.deliveryFlush:
			c.mu.Lock()
			targets := make([]deliveryKey, 0, len(c.flushPending))
			for t := range c.flushPending {
				targets = append(targets, t)
			}
			c.flushPending = map[deliveryKey]bool{}
			c.mu.Unlock()
			for _, t := range targets {
				c.flushTarget(t)
			}
		}
	}
}

func (c *Coordinator) scheduleFlushRetry(key deliveryKey) {
	time.AfterFunc(deliveryRetryDelay, func() { c.signalFlushKey(key) })
}

// flushTarget flushes key's waiting events. An empty queue returns at once
// without resolving or taking over the target; an orchestrator's
// ensureCurrent runs inside its Session's serial line and a handoff
// re-enters the new Session's line.
func (c *Coordinator) flushTarget(key deliveryKey) {
	if c.life.Err() != nil || !c.waitingItems(key) {
		return
	}
	ctx, cancel := context.WithTimeout(c.life, time.Minute)
	defer cancel()
	if info := c.targetForKey(key); info.Workstream == nil || info.State != TargetOK {
		c.clearDeliveryKey(key, "skipped", string(info.State))
		return
	}
	if key.Agent != nil {
		_ = c.inOrder(ctx, key.Agent, func(ctx context.Context) error {
			if c.life.Err() != nil || !c.waitingItems(key) {
				return nil
			}
			cur := c.targetForKey(key)
			if cur.Workstream == nil || cur.State != TargetOK {
				c.clearDeliveryKey(key, "skipped", string(cur.State))
				return nil
			}
			if c.deliveryBusyReason(ctx, cur) != "" {
				return nil
			}
			cur = c.ensureCurrent(ctx, cur)
			if cur.State != TargetOK {
				c.clearDeliveryKey(key, "skipped", string(cur.State))
				return nil
			}
			c.flushOnLine(ctx, key, cur, false)
			return nil
		})
		return
	}
	for {
		if c.life.Err() != nil || !c.waitingItems(key) {
			return
		}
		info := c.targetForKey(key)
		if info.Workstream == nil || info.State != TargetOK {
			c.clearDeliveryKey(key, "skipped", string(info.State))
			return
		}
		lineKey := info.SessionID
		var moved, done bool
		<-c.serialSession(lineKey, func() {
			if c.life.Err() != nil || ctx.Err() != nil {
				done = true
				return
			}
			if !c.waitingItems(key) {
				done = true
				return
			}
			cur := c.targetForKey(key)
			if cur.Workstream == nil || cur.State != TargetOK {
				c.clearDeliveryKey(key, "skipped", string(cur.State))
				done = true
				return
			}
			if cur.SessionID != lineKey {
				moved = true
				return
			}
			if c.deliveryBusyReason(ctx, cur) != "" {
				done = true
				return
			}
			cur = c.ensureCurrent(ctx, cur)
			if cur.State != TargetOK {
				c.clearDeliveryKey(key, "skipped", string(cur.State))
				done = true
				return
			}
			if cur.SessionID != lineKey {
				moved = true
				return
			}
			if c.flushOnLine(ctx, key, cur, true) {
				moved = true
				return
			}
			done = true
		})
		if moved {
			continue
		}
		if done || !moved {
			return
		}
	}
}

// reserveBatch moves the next event or batch to inFlight and returns it. A
// listener Agent's consecutive wake events are taken together so one turn
// handles them; an Orchestrator, an ordinary Agent and every notice keep one
// event per turn.
func (c *Coordinator) reserveBatch(key deliveryKey) []*queuedEvent {
	c.mu.Lock()
	defer c.mu.Unlock()
	q := c.deliveryQueues[key]
	if q == nil || len(q.items) == 0 || len(q.inFlight) > 0 {
		return nil
	}
	n := 1
	if key.Agent != nil && key.Agent.Unattended && deliveryMode(q.items[0].d) == "wake" {
		for n < len(q.items) && deliveryMode(q.items[n].d) == "wake" {
			n++
		}
	}
	batch := append([]*queuedEvent(nil), q.items[:n]...)
	q.items = q.items[n:]
	q.inFlight = batch
	return batch
}

// flushOnLine delivers queued events in order while the target stays idle.
// The head is moved to inFlight before sending, so every event is sent and
// reported exactly once even if a handoff happens while it is in flight.
// It reports true when an orchestrator handoff means the caller must
// re-enter the new Session's serial line.
func (c *Coordinator) flushOnLine(ctx context.Context, key deliveryKey, info targetInfo, reenterOnMove bool) bool {
	for {
		if !c.waitingItems(key) {
			return false
		}
		cur := c.targetForKey(key)
		if cur.Workstream == nil || cur.State != TargetOK {
			c.clearDeliveryKey(key, "skipped", string(cur.State))
			return false
		}
		if cur.SessionID != info.SessionID {
			if reenterOnMove {
				return true
			}
			info = cur
		}
		if c.life.Err() != nil || ctx.Err() != nil {
			return false
		}
		if c.deliveryBusyReason(ctx, info) != "" {
			return false
		}
		batch := c.reserveBatch(key)
		if len(batch) == 0 {
			return false
		}
		st, rs := c.sendDeliveryBatch(ctx, info, batch)
		var (
			requeued bool
			notify   bool
			status   string
			reason   string
		)
		c.mu.Lock()
		q := c.deliveryQueues[key]
		if q != nil && len(q.inFlight) == len(batch) && q.inFlight[0] == batch[0] {
			q.inFlight = nil
			first := batch[0]
			retry := st == "queued" && rs == "daemon_unavailable"
			switch {
			case retry && first.retries+1 < maxDeliveryRetries && c.life.Err() == nil && q.clearedStatus == "":
				for _, item := range batch {
					item.retries++
				}
				q.items = append(batch, q.items...)
				requeued = true
			case retry && q.clearedStatus != "":
				notify, status, reason = true, q.clearedStatus, q.clearedReason
			case retry && c.life.Err() != nil:
				notify, status, reason = true, "failed", "host_stopped"
			case retry:
				notify, status, reason = true, "failed", "daemon_unavailable"
			default:
				notify, status, reason = true, st, rs
			}
			if !requeued {
				c.cleanupQueueLocked(key, q)
			}
		} else {
			notify, status, reason = true, st, rs
			if st == "queued" && rs == "daemon_unavailable" {
				status, reason = "failed", "daemon_unavailable"
			}
		}
		c.mu.Unlock()
		if requeued {
			c.scheduleFlushRetry(key)
			return false
		}
		if notify {
			for _, item := range batch {
				notifyDelivery(item.d.OnStatus, status, reason, info.SessionID)
			}
		}
		if status == "dispatched" {
			// A notice starts no turn; another queued notice can follow at once.
			if deliveryMode(batch[0].d) == "notice" {
				continue
			}
			return false
		}
		if status == "queued" {
			return false
		}
	}
}

// clearDeliveryKey drops key's waiting events with status and reason. An
// event already in flight keeps its own final status; if it would requeue
// after a retriable failure, it is finished with the cleared status instead.
func (c *Coordinator) clearDeliveryKey(key deliveryKey, status, reason string) {
	var drained []*queuedEvent
	c.mu.Lock()
	q := c.deliveryQueues[key]
	if q == nil {
		c.mu.Unlock()
		return
	}
	drained = q.items
	q.items = nil
	if len(q.inFlight) > 0 {
		q.clearedStatus, q.clearedReason = status, reason
	} else {
		delete(c.deliveryQueues, key)
	}
	c.mu.Unlock()
	for _, item := range drained {
		notifyDelivery(item.d.OnStatus, status, reason, "")
	}
}

// clearDeliveryQueuesForWorkstream drops every target's queue in a
// Workstream, such as when it is archived.
func (c *Coordinator) clearDeliveryQueuesForWorkstream(id, status, reason string) {
	var keys []deliveryKey
	c.mu.Lock()
	for key := range c.deliveryQueues {
		if key.Workstream == id {
			keys = append(keys, key)
		}
	}
	c.mu.Unlock()
	for _, key := range keys {
		c.clearDeliveryKey(key, status, reason)
	}
}

// drainDeliveryQueues drops every waiting queue, on Close. Events in flight
// report their own final status when Close cancels them.
func (c *Coordinator) drainDeliveryQueues(status, reason string) {
	var drained []*queuedEvent
	c.mu.Lock()
	for key, q := range c.deliveryQueues {
		drained = append(drained, q.items...)
		q.items = nil
		if len(q.inFlight) > 0 {
			q.clearedStatus, q.clearedReason = status, reason
		} else {
			delete(c.deliveryQueues, key)
		}
	}
	c.mu.Unlock()
	for _, item := range drained {
		notifyDelivery(item.d.OnStatus, status, reason, "")
	}
}
