package workstream

import "slices"

// IsOrchestrator reports whether sessionID is the orchestrator of a
// Workstream, current or handed off from, and returns that Workstream's id.
func (c *Coordinator) IsOrchestrator(sessionID string) (string, bool) {
	if sessionID == "" {
		return "", false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, w := range c.all {
		if w.OrchestratorID == sessionID || slices.Contains(w.PreviousOrchestratorIDs, sessionID) {
			return w.ID, true
		}
	}
	return "", false
}

// IsAgent reports whether sessionID is an agent of a Workstream, current or
// handed off from, and returns that Workstream's id.
func (c *Coordinator) IsAgent(sessionID string) (string, bool) {
	if sessionID == "" {
		return "", false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, w := range c.all {
		for _, a := range w.Agents {
			if a.SessionID == sessionID || slices.Contains(a.PreviousSessionIDs, sessionID) {
				return w.ID, true
			}
		}
	}
	return "", false
}

// WorkstreamOf returns the Workstream whose orchestrator or agent sessionID
// is, current or handed off from, or "" for none.
func (c *Coordinator) WorkstreamOf(sessionID string) string {
	if wsID, ok := c.IsOrchestrator(sessionID); ok {
		return wsID
	}
	if wsID, ok := c.IsAgent(sessionID); ok {
		return wsID
	}
	return ""
}

// WorkstreamMember reports whether sessionID is the orchestrator or an agent
// of workstreamID, including its previous session ids.
func (c *Coordinator) WorkstreamMember(workstreamID, sessionID string) bool {
	if workstreamID == "" || sessionID == "" {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	w := c.all[workstreamID]
	if w == nil {
		return false
	}
	if w.OrchestratorID == sessionID || slices.Contains(w.PreviousOrchestratorIDs, sessionID) {
		return true
	}
	for _, a := range w.Agents {
		if a.SessionID == sessionID || slices.Contains(a.PreviousSessionIDs, sessionID) {
			return true
		}
	}
	return false
}
