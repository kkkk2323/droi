package automationwork

// CallerRole classifies the Session calling a droi-automations tool.
type CallerRole string

const (
	CallerClient       CallerRole = "client"
	CallerOrchestrator CallerRole = "orchestrator"
	CallerAgent        CallerRole = "agent"
	// CallerUnavailable is a caller whose Workstream role cannot be read:
	// the Coordinator is not ready or the call has no session id.
	CallerUnavailable CallerRole = "unavailable"
)

// ToolCaller is a tool call's caller as the Host knows it.
type ToolCaller struct {
	Role CallerRole
	// WorkstreamID is the caller's Workstream for orchestrator and agent
	// callers.
	WorkstreamID string
	// CurrentSessionID is the caller's current Session id: the Workstream's
	// current orchestrator Session for an orchestrator, or the calling
	// Client Session.
	CurrentSessionID string
}

// ToolAccess resolves a tool caller's role, a target's Workstream membership
// and target resolution. hostrun fills it from the Workstream Coordinator;
// nil callbacks treat every caller as a Client and every target as
// unresolved.
type ToolAccess struct {
	Caller       func(sessionID string) ToolCaller
	Member       func(workstreamID, sessionID string) bool
	Resolve      func(sessionID string) (current, state string)
	WorkstreamOf func(sessionID string) string
}

func (s *Scheduler) toolCaller(sessionID string) ToolCaller {
	if s.cfg.Access.Caller != nil {
		c := s.cfg.Access.Caller(sessionID)
		if c.Role == "" {
			c.Role = CallerUnavailable
		}
		if c.CurrentSessionID == "" && c.Role == CallerClient {
			c.CurrentSessionID = sessionID
		}
		return c
	}
	return ToolCaller{Role: CallerClient, CurrentSessionID: sessionID}
}

func (s *Scheduler) targetWorkstream(sessionID string) string {
	if sessionID == "" || s.cfg.Access.WorkstreamOf == nil {
		return ""
	}
	return s.cfg.Access.WorkstreamOf(sessionID)
}

func (s *Scheduler) targetInWorkstream(workstreamID, sessionID string) bool {
	if workstreamID == "" || sessionID == "" {
		return false
	}
	if s.cfg.Access.WorkstreamOf != nil {
		return s.cfg.Access.WorkstreamOf(sessionID) == workstreamID
	}
	if s.cfg.Access.Member != nil {
		return s.cfg.Access.Member(workstreamID, sessionID)
	}
	return false
}

func (s *Scheduler) resolveTarget(sessionID string) (current, state string) {
	if s.cfg.Access.Resolve == nil {
		return sessionID, ""
	}
	return s.cfg.Access.Resolve(sessionID)
}
