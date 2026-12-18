package app

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
)

// The New Workstream dialog offers six templates: Blank sends neither starter
// nor goal, Research sends the Host's starter, and the other templates send
// their goal as the orchestrator's first message.
func TestNewWorkstreamDialogOffersSixTemplates(t *testing.T) {
	fake := &fakeWorkstreams{made: gateway.WorkstreamCreated{WorkstreamID: "ws-2", OrchestratorID: "orch-1"}}
	h := workstreamsHarness(t, fake, nil)
	h.until("the Session list", func() bool { return h.hasText("Payment migration lead") })

	createWith := func(pick string, nth int) gateway.NewWorkstream {
		t.Helper()
		h.click("New Workstream")
		h.until("the dialog", func() bool { return h.finds("Workstream name") })
		for _, tpl := range workstreamTemplates() {
			if !h.finds(tpl.Label) {
				t.Fatalf("template %q missing: %q", tpl.Label, h.tt.Texts())
			}
		}
		if pick != "" {
			h.click(pick)
			h.frame()
			h.shot("workstream-p1-dialog-" + pick)
		}
		h.click("Workstream name")
		h.tt.Type("Template run " + pick)
		h.frame()
		h.tt.Key(0, ui.KeyEnter)
		h.until("dialog closed", func() bool { return !h.finds("Workstream name") })
		h.until("created", func() bool { c, _, _ := fake.calls(); return len(c) == nth })
		c, _, _ := fake.calls()
		return c[nth-1]
	}

	// Blank is the dialog's first choice: no starter, no goal.
	if in := createWith("", 1); in.Starter != "" || in.Goal != "" {
		t.Fatalf("Blank sent %+v", in)
	}
	// Research keeps the Host's starter and sends no goal of its own.
	if in := createWith("Research", 2); in.Starter != gateway.WorkstreamStarterResearch || in.Goal != "" {
		t.Fatalf("Research sent %+v", in)
	}
	// Reopening after Research returns to Blank.
	if in := createWith("", 3); in.Starter != "" || in.Goal != "" {
		t.Fatalf("reopened dialog kept a template: %+v", in)
	}
	// The other templates send no starter but their goal.
	tpls := workstreamTemplates()
	n := 3
	for _, tpl := range tpls {
		if tpl.ID == starterBlank || tpl.ID == gateway.WorkstreamStarterResearch {
			continue
		}
		n++
		if tpl.Goal == "" {
			t.Fatalf("template %q has no goal", tpl.ID)
		}
		if in := createWith(tpl.Label, n); in.Starter != "" || in.Goal != tpl.Goal {
			t.Fatalf("template %q sent %+v", tpl.ID, in)
		}
	}
}
