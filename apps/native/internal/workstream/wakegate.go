package workstream

import (
	"context"
	"sync"
	"time"
)

const (
	defaultWakeMaxDeferral       = 30 * time.Second
	defaultWakeMaxDeferred       = 4
	defaultWakeCacheTTL          = 5 * time.Minute
	defaultWakeCacheExpiryMargin = 60 * time.Second
)

// WakeConfig tunes the deterministic Wake Gate. Zero values use defaults.
type WakeConfig struct {
	MaxDeferral       time.Duration
	MaxDeferred       int
	CacheTTL          time.Duration
	CacheExpiryMargin time.Duration
}

func (wc WakeConfig) withDefaults() WakeConfig {
	if wc.MaxDeferral <= 0 {
		wc.MaxDeferral = defaultWakeMaxDeferral
	}
	if wc.MaxDeferred <= 0 {
		wc.MaxDeferred = defaultWakeMaxDeferred
	}
	if wc.CacheTTL <= 0 {
		wc.CacheTTL = defaultWakeCacheTTL
	}
	if wc.CacheExpiryMargin <= 0 {
		wc.CacheExpiryMargin = defaultWakeCacheExpiryMargin
	}
	return wc
}

type deferredNotice struct {
	agentID string
	kind    string
	text    string
	at      time.Time
}

type workstreamGate struct {
	mu         sync.Mutex
	lastOrchAt time.Time
	deferred   []deferredNotice
	timer      *time.Timer
	oldestAt   time.Time
}

func (c *Coordinator) gateFor(wsID string) *workstreamGate {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gates == nil {
		c.gates = map[string]*workstreamGate{}
	}
	g := c.gates[wsID]
	if g == nil {
		g = &workstreamGate{}
		c.gates[wsID] = g
	}
	return g
}

func (c *Coordinator) noteOrchestratorActivity(wsID string, at time.Time) {
	if wsID == "" {
		return
	}
	g := c.gateFor(wsID)
	g.mu.Lock()
	if at.After(g.lastOrchAt) {
		g.lastOrchAt = at
	}
	g.mu.Unlock()
}

// deliverAgentMessage applies droid 1.27.0's deterministic Wake Gate rules to
// decide whether to wake the orchestrator immediately (flushing any deferred
// update notices) or buffer a non-blocking "update" while sibling agents work.
func (c *Coordinator) deliverAgentMessage(ctx context.Context, w *Workstream, agentID, kind string, failed bool, text string) error {
	if text == "" {
		return nil
	}
	cfg := c.cfg.Wake.withDefaults()
	now := c.cfg.Now()
	immediate := failed || kind == "blocked" || kind == "done"
	g := c.gateFor(w.ID)

	// Rule 2: if no other agents are working (or count unknown), wake immediately.
	var (
		otherWorking int
		known        bool
	)
	if !immediate {
		otherWorking, known = c.otherAgentsWorking(w, agentID)
		if !known || otherWorking == 0 {
			immediate = true
		}
	}

	g.mu.Lock()
	// Rule 1 & 2 already computed into immediate.

	// Rule 5 (before buffering): exact duplicate already buffered -> Silent.
	if !immediate {
		for _, d := range g.deferred {
			if d.agentID == agentID && d.kind == kind && d.text == text {
				g.mu.Unlock()
				return nil
			}
		}
	}

	// Rule 3 & 4: check deferral cap and deadline (including prompt cache expiry margin).
	if !immediate && len(g.deferred)+1 >= cfg.MaxDeferred {
		immediate = true
	}
	if !immediate && len(g.deferred) > 0 {
		dl := deferralDeadline(g.oldestAt, g.lastOrchAt, cfg)
		if !now.Before(dl) {
			immediate = true
		}
	}

	if immediate {
		var batch []string
		for _, d := range g.deferred {
			batch = append(batch, d.text)
		}
		batch = append(batch, text)
		g.deferred = nil
		g.oldestAt = time.Time{}
		if g.timer != nil {
			g.timer.Stop()
			g.timer = nil
		}
		g.mu.Unlock()
		orch := c.newest(ctx, w, nil)
		for _, m := range batch {
			if err := c.send(ctx, orch, orchestratorHidden(), m); err != nil {
				return err
			}
		}
		return nil
	}

	// Buffer the update and arm a timer for the oldest deferred entry's deadline.
	if len(g.deferred) == 0 {
		g.oldestAt = now
	}
	g.deferred = append(g.deferred, deferredNotice{agentID: agentID, kind: kind, text: text, at: now})
	if g.timer == nil {
		dl := deferralDeadline(g.oldestAt, g.lastOrchAt, cfg)
		wait := max(0, dl.Sub(now))
		wsID := w.ID
		g.timer = time.AfterFunc(wait, func() {
			c.flushWakeGate(wsID)
		})
	}
	g.mu.Unlock()
	return nil
}

func deferralDeadline(oldestAt, lastOrchAt time.Time, cfg WakeConfig) time.Time {
	dl := oldestAt.Add(cfg.MaxDeferral)
	if !lastOrchAt.IsZero() {
		cacheExpires := lastOrchAt.Add(cfg.CacheTTL)
		if cacheExpires.After(oldestAt) {
			cacheWake := cacheExpires.Add(-cfg.CacheExpiryMargin)
			if cacheWake.Before(oldestAt) {
				cacheWake = oldestAt
			}
			if cacheWake.Before(dl) {
				dl = cacheWake
			}
		}
	}
	return dl
}

// (buffered notices are sent in order on wake so each keeps its [From agent ...] header)

func (c *Coordinator) flushWakeGate(wsID string) {
	if !c.begin() {
		return
	}
	defer c.work.Done()
	c.mu.Lock()
	w := c.all[wsID]
	archived := w == nil || w.ArchivedAt != "" || c.archiving[wsID]
	c.mu.Unlock()
	g := c.gateFor(wsID)
	g.mu.Lock()
	var batch []string
	for _, d := range g.deferred {
		batch = append(batch, d.text)
	}
	g.deferred = nil
	g.oldestAt = time.Time{}
	if g.timer != nil {
		g.timer.Stop()
		g.timer = nil
	}
	g.mu.Unlock()
	if archived || len(batch) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(c.life, time.Minute)
	defer cancel()
	orch := c.newest(ctx, w, nil)
	for _, m := range batch {
		if err := c.send(ctx, orch, orchestratorHidden(), m); err != nil {
			c.cfg.Log("flushing deferred agent updates for " + wsID + ": " + err.Error())
			return
		}
	}
}

func (c *Coordinator) stopWakeGate(wsID string) {
	g := c.gateFor(wsID)
	g.mu.Lock()
	g.deferred = nil
	g.oldestAt = time.Time{}
	if g.timer != nil {
		g.timer.Stop()
		g.timer = nil
	}
	g.mu.Unlock()
}

func (c *Coordinator) stopAllWakeGates() {
	c.mu.Lock()
	gates := make([]*workstreamGate, 0, len(c.gates))
	for _, g := range c.gates {
		gates = append(gates, g)
	}
	c.mu.Unlock()
	for _, g := range gates {
		g.mu.Lock()
		if g.timer != nil {
			g.timer.Stop()
			g.timer = nil
		}
		g.deferred = nil
		g.mu.Unlock()
	}
}

// otherAgentsWorking reports how many active agents besides excludeID are
// currently working or awaiting a reply. Returns known=false if the roster
// is unavailable.
func (c *Coordinator) otherAgentsWorking(w *Workstream, excludeID string) (count int, known bool) {
	if w == nil {
		return 0, false
	}
	c.mu.Lock()
	var ids []string
	for _, a := range w.Agents {
		if a.ArchivedAt == "" && a.SessionID != excludeID {
			ids = append(ids, a.SessionID)
		}
	}
	startingCount := 0
	now := c.cfg.Now()
	for _, st := range c.starting {
		if st.workstream == w.ID && now.Sub(st.at) < startingMax {
			startingCount++
		}
	}
	c.mu.Unlock()
	count += startingCount
	if len(ids) == 0 {
		return count, true
	}
	for _, id := range ids {
		s := c.cfg.Sessions.Session(id)
		if s == nil {
			// Check whether agent has Awaiting recorded.
			c.mu.Lock()
			ag := agentIn(w, id)
			awaiting := ag != nil && ag.Awaiting
			c.mu.Unlock()
			if awaiting {
				count++
			}
			continue
		}
		if working(s) {
			count++
		}
	}
	return count, true
}
