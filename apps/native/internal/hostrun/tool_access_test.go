package hostrun

import (
	"testing"

	"github.com/kkkk2323/droi/apps/native/internal/automationwork"
)

func TestAutomationToolAccessFailsClosedWithoutWorkstreams(t *testing.T) {
	s := &Services{}
	access := s.automationToolAccess()
	for _, id := range []string{"", "session-1"} {
		c := access.Caller(id)
		if c.Role != automationwork.CallerUnavailable || c.CurrentSessionID != "" || c.WorkstreamID != "" {
			t.Errorf("Caller(%q) = %+v, want unavailable", id, c)
		}
	}
	if cur, state := access.Resolve("session-1"); cur != "" || state != "unavailable" {
		t.Errorf("Resolve without Workstreams = (%q, %q)", cur, state)
	}
}
