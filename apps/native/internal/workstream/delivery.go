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
	maxDeliveryLineTries = 3
	deliveryFlushBuffer  = 64
	deliveryRetryDelay   = time.Minute
)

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

func notifyDelivery(fn func(status, reason, sessionID string), status, reason, sessionID string) {
	if fn != nil {
		fn(status, reason, sessionID)
	}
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
			cur := c.resolveTarget(d.Target)
			if cur.State != TargetOK {
				st, rs = "skipped", string(cur.State)
				notifyDelivery(d.OnStatus, st, rs, "")
				return
			}
			cur = c.ensureCurrent(ctx, cur)
			if cur.SessionID != key {
				c.migrateDeliveryQueue(key, cur.SessionID)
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
	key := info.SessionID
	if c.queueLen(key) > 0 {
		st, rs := c.enqueueDelivery(key, d)
		if st == "queued" {
			c.signalFlush(key)
		}
		return st, rs
	}
	if c.deliveryBusyReason(ctx, info) != "" {
		return c.enqueueDelivery(key, d)
	}
	st, rs := c.sendDelivery(ctx, info, d)
	notifyDelivery(d.OnStatus, st, rs, info.SessionID)
	return st, rs
}

func (c *Coordinator) queueLen(key string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.deliveryQueues[key])
}

// enqueueDelivery adds d to the target's bounded FIFO queue, by the current
// Session id; the initial status is queued, or skipped when the queue is full.
func (c *Coordinator) enqueueDelivery(key string, d EventDelivery) (string, string) {
	c.mu.Lock()
	q := c.deliveryQueues[key]
	if len(q) >= maxDeliveryQueue {
		c.mu.Unlock()
		notifyDelivery(d.OnStatus, "skipped", "target_queue_full", "")
		return "skipped", "target_queue_full"
	}
	c.deliveryQueues[key] = append(q, &queuedEvent{d: d})
	c.mu.Unlock()
	notifyDelivery(d.OnStatus, "queued", "", "")
	return "queued", ""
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
	hidden := orchestratorHidden()
	if info.Agent != nil {
		hidden = agentHidden()
	}
	if _, err := c.follow(ctx, info.SessionID, hidden); err != nil {
		return c.deliveryError(err)
	}
	mode := d.Mode
	if mode == "" {
		mode = "wake"
	}
	if mode == "notice" {
		if err := c.cfg.Sessions.Notice(ctx, info.SessionID, d.NoticeText); err != nil {
			return c.deliveryError(err)
		}
		return "dispatched", ""
	}
	if _, err := c.cfg.Sessions.SendTurn(ctx, info.SessionID, d.WakeText); err != nil {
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

// signalFlush asks deliveryLoop to flush target's queue; it never blocks.
func (c *Coordinator) signalFlush(target string) {
	if target == "" {
		return
	}
	c.mu.Lock()
	if c.flushPending == nil {
		c.flushPending = map[string]bool{}
	}
	c.flushPending[target] = true
	c.mu.Unlock()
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
			targets := make([]string, 0, len(c.flushPending))
			for t := range c.flushPending {
				targets = append(targets, t)
			}
			c.flushPending = map[string]bool{}
			c.mu.Unlock()
			for _, t := range targets {
				c.flushTarget(t)
			}
		}
	}
}

func (c *Coordinator) scheduleFlushRetry(target string) {
	time.AfterFunc(deliveryRetryDelay, func() { c.signalFlush(target) })
}

func (c *Coordinator) flushTarget(target string) {
	if c.life.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(c.life, time.Minute)
	defer cancel()
	info := c.resolveTarget(target)
	if info.State != TargetOK {
		c.clearDeliveryQueuesFor([]string{target, info.SessionID}, "skipped", string(info.State))
		return
	}
	info = c.ensureCurrent(ctx, info)
	key := info.SessionID
	if target != key {
		c.migrateDeliveryQueue(target, key)
	}
	if info.Agent != nil {
		_ = c.inOrder(ctx, info.Agent, func(ctx context.Context) error {
			c.flushOnLine(ctx, key)
			return nil
		})
		return
	}
	<-c.serialSession(key, func() { c.flushOnLine(ctx, key) })
}

// flushOnLine delivers queued events in order while the target stays idle.
func (c *Coordinator) flushOnLine(ctx context.Context, key string) {
	for {
		info := c.resolveTarget(key)
		if info.State != TargetOK {
			c.clearDeliveryQueuesFor([]string{key, info.SessionID}, "skipped", string(info.State))
			return
		}
		info = c.ensureCurrent(ctx, info)
		if info.SessionID != key {
			c.migrateDeliveryQueue(key, info.SessionID)
			key = info.SessionID
		}
		if c.deliveryBusyReason(ctx, info) != "" {
			return
		}
		c.mu.Lock()
		q := c.deliveryQueues[key]
		if len(q) == 0 {
			delete(c.deliveryQueues, key)
			c.mu.Unlock()
			return
		}
		item := q[0]
		c.mu.Unlock()
		st, rs := c.sendDelivery(ctx, info, item.d)
		if st == "queued" && rs == "daemon_unavailable" {
			item.retries++
			if item.retries < maxDeliveryRetries {
				c.mu.Lock()
				if cur := c.deliveryQueues[key]; len(cur) > 0 && cur[0] == item {
					cur[0] = item
				}
				c.mu.Unlock()
				c.scheduleFlushRetry(key)
				return
			}
			st, rs = "failed", "daemon_unavailable"
		}
		popped := false
		c.mu.Lock()
		if cur := c.deliveryQueues[key]; len(cur) > 0 && cur[0] == item {
			c.deliveryQueues[key] = cur[1:]
			if len(c.deliveryQueues[key]) == 0 {
				delete(c.deliveryQueues, key)
			}
			popped = true
		}
		c.mu.Unlock()
		if !popped {
			// Close's drain already reported this item.
			return
		}
		if c.life.Err() != nil {
			// Close drained the queues before this item was popped; report it
			// here so no delivery stays queued.
			notifyDelivery(item.d.OnStatus, "failed", "host_stopped", "")
			return
		}
		notifyDelivery(item.d.OnStatus, st, rs, info.SessionID)
		if st == "dispatched" || st == "queued" {
			return
		}
	}
}

// migrateDeliveryQueue moves queued events from one Session id to another,
// as a handoff does; older events of prev stay ahead of any of next.
func (c *Coordinator) migrateDeliveryQueue(prev, next string) {
	if prev == "" || next == "" || prev == next {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	q, ok := c.deliveryQueues[prev]
	if !ok {
		return
	}
	c.deliveryQueues[next] = append(q, c.deliveryQueues[next]...)
	delete(c.deliveryQueues, prev)
}

// clearDeliveryQueuesFor drops the queues of any of ids, such as the
// Sessions an archived agent or Workstream had.
func (c *Coordinator) clearDeliveryQueuesFor(ids []string, status, reason string) {
	if len(ids) == 0 {
		return
	}
	var drained []*queuedEvent
	c.mu.Lock()
	for key, q := range c.deliveryQueues {
		if slices.Contains(ids, key) {
			drained = append(drained, q...)
			delete(c.deliveryQueues, key)
		}
	}
	c.mu.Unlock()
	for _, item := range drained {
		notifyDelivery(item.d.OnStatus, status, reason, "")
	}
}

// drainDeliveryQueues drops every queue, on Close.
func (c *Coordinator) drainDeliveryQueues(status, reason string) {
	var drained []*queuedEvent
	c.mu.Lock()
	for key, q := range c.deliveryQueues {
		drained = append(drained, q...)
		delete(c.deliveryQueues, key)
	}
	c.mu.Unlock()
	for _, item := range drained {
		notifyDelivery(item.d.OnStatus, status, reason, "")
	}
}
