package app

import (
	"testing"
	"time"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
)

func TestLedgerFractionReadsBothScales(t *testing.T) {
	for _, tc := range []struct {
		estimate float64
		pct      string
		frac     float64
	}{
		{0.65, "65%", 0.65},
		{65, "65%", 0.65},
		{1, "100%", 1},
		{0, "0%", 0},
		{150, "100%", 1},
		{-0.3, "0%", 0},
	} {
		v := tc.estimate
		if got := ledgerPercentText(&v); got != tc.pct {
			t.Errorf("ledgerPercentText(%v) = %q, want %q", tc.estimate, got, tc.pct)
		}
		if got := ledgerFraction(tc.estimate); got != tc.frac {
			t.Errorf("ledgerFraction(%v) = %v, want %v", tc.estimate, got, tc.frac)
		}
	}
	if got := ledgerPercentText(nil); got != "" {
		t.Errorf("ledgerPercentText(nil) = %q", got)
	}
}

func ledgerTestLedgers(fixed time.Time) gateway.WorkstreamLedgers {
	est := 65.0 // the official 0..100 scale reads as 65%
	small := 0.4
	at := func(d time.Duration) string { return fixed.Add(-d).Format(time.RFC3339) }
	return gateway.WorkstreamLedgers{
		Ledgers: []gateway.WorkstreamLedger{
			{
				ID: "pay", Path: "ledgers/pay.json", Title: "Payment gRPC migration",
				Promised: true, State: "open", ProgressEstimate: &est,
				ModifiedAtMs: fixed.Add(-2 * time.Minute).UnixMilli(),
				Status:       "Porting billing RPCs",
				Documents:    []gateway.WorkstreamLedgerDocument{{Path: "promises/pay/promise.md", Label: "Promise"}},
				Efforts: []gateway.WorkstreamLedgerEffort{
					{ID: "eff-1", Title: "Billing endpoints", Description: "Moving charge and refund", TaskIDs: []string{"TASK-1"},
						Agents: []gateway.WorkstreamLedgerAgent{{SessionID: "agent-1", Assignment: "gRPC endpoints"}}},
					{ID: "eff-2", Title: "Client adapter", TaskIDs: []string{"TASK-2"}},
					{ID: "eff-3", Title: "Telemetry rollout", TaskIDs: []string{"TASK-3"}},
					{ID: "eff-4", Title: "Docs sweep"},
				},
				History: []gateway.WorkstreamLedgerHistory{
					{ID: "h1", Title: "Kickoff agreed", Kind: "decision", RecordedAt: at(10 * 24 * time.Hour)},
					{ID: "h2", Title: "Wrote the plan", RecordedAt: at(5 * 24 * time.Hour)},
					{ID: "h3", Title: "Reviewed the rollout", RecordedAt: at(3 * 24 * time.Hour)},
					{ID: "h4", Title: "Chose the zero-downtime strategy", Kind: "decision", RecordedAt: at(24 * time.Hour)},
					{ID: "h5", Title: "Shipped the first slice", RecordedAt: at(6 * time.Hour)},
					{ID: "h6", Title: "Approved the cutover", Kind: "decision", RecordedAt: at(3 * time.Hour)},
					{ID: "h7", Title: "Contract tests added", RecordedAt: at(30 * time.Minute)},
					{ID: "h8", Title: "Billing endpoints landed", RecordedAt: at(5 * time.Minute)},
				},
			},
			{
				ID: "rollout", Path: "ledgers/rollout.json", Title: "Zero-downtime cutover",
				State: "done", ProgressEstimate: &small,
			},
		},
	}
}

func TestLedgerPanelGroupsEffortsTimelineDocumentsAndTasks(t *testing.T) {
	fixed := time.Date(2026, 6, 15, 12, 0, 0, 0, time.Local)
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{paymentWorkstream()},
		tasks: []gateway.WorkstreamTask{
			{ID: "TASK-1", Title: "Port billing RPCs", Status: "in_progress"},
			{ID: "TASK-2", Title: "Move client adapter", Status: "done"},
			{ID: "TASK-3", Title: "Clean up telemetry", Status: "canceled"},
			{ID: "TASK-4", Title: "Run load test", Status: "todo"},
		},
		sharedFiles: []gateway.SharedFileEntry{
			{Path: "plan.md"},
			{Path: "promises/pay/plan.md"},
		},
		sharedData: map[string]gateway.SharedFileContent{
			"promises/pay/promise.md": {Path: "promises/pay/promise.md", Content: "# Promise\nZero downtime.", Encoding: "utf8"},
			"plan.md":                 {Path: "plan.md", Content: "# Plan\nMove to gRPC.", Encoding: "utf8"},
		},
		ledgers: ledgerTestLedgers(fixed),
	}
	h := workstreamsHarness(t, fake, func(cfg *Config) { cfg.Now = func() time.Time { return fixed } })
	// A tall window keeps the whole ledger card, Show more included, on screen.
	h.tt.Resize(refW, 1400)
	h.frame()
	h.openOrchestrator()
	h.click("Ledger")
	h.until("the ledger", func() bool {
		return h.hasText("Payment gRPC migration") && h.hasText("65%") && h.hasText("Updated 2m ago")
	})
	h.shot("workstream-p1-ledger")

	// Efforts grouped Working / Idle / Done / Dropped, each header above its efforts.
	if !h.above("Working", "Billing endpoints") || !h.above("Billing endpoints", "Idle") ||
		!h.above("Idle", "Docs sweep") || !h.above("Docs sweep", "Done") ||
		!h.above("Done", "Client adapter") || !h.above("Client adapter", "Dropped") ||
		!h.above("Dropped", "Telemetry rollout") {
		t.Fatalf("efforts out of order: %q", h.tt.Texts())
	}

	// History is a Today / Yesterday / Earlier timeline, newest six first.
	for _, want := range []string{"Today", "Yesterday", "Earlier", "5m ago", "30m ago", "3h ago", "6h ago", "1d ago", "3d ago"} {
		if !h.hasText(want) {
			t.Fatalf("timeline missing %q: %q", want, h.tt.Texts())
		}
	}
	if !h.above("Today", "Yesterday") || !h.above("Yesterday", "Earlier") {
		t.Fatalf("timeline groups out of order: %q", h.tt.Texts())
	}
	if h.hasText("Kickoff agreed") || h.hasText("Wrote the plan") {
		t.Fatalf("collapsed timeline shows more than six entries: %q", h.tt.Texts())
	}
	if !h.finds("Show more") {
		t.Fatalf("no Show more for a long timeline: %q", h.tt.Texts())
	}
	h.click("Show more")
	h.until("the whole timeline", func() bool {
		return h.hasText("Kickoff agreed") && h.hasText("Wrote the plan") && h.finds("Show less")
	})
	h.click("Show less")
	h.until("collapsed again", func() bool { return !h.hasText("Kickoff agreed") && h.finds("Show more") })

	// Workstream documents: the ledger's document, then plan.md and the nested plan.
	h.until("the Workstream documents block", func() bool {
		return h.hasText("Workstream documents") && h.finds("Open document Promise") &&
			h.finds("Open document plan.md") && h.finds("Open document pay/plan.md")
	})
	h.click("Open document Promise")
	h.until("the promise preview", func() bool {
		return h.hasText("promises/pay/promise.md") && h.hasText("# Promise\nZero downtime.")
	})
	h.click("Close")
	h.until("preview closed", func() bool { return !h.hasText("# Promise\nZero downtime.") })

	// Task summary from the loaded tasks: done and open, canceled left out.
	h.until("the task summary", func() bool { return h.hasText("1 task finished · 2 tasks left open") })

	// The All ledgers switcher shows the other ledger when one is picked.
	if !h.hasText("All ledgers") {
		t.Fatalf("no All ledgers switcher for two ledgers: %q", h.tt.Texts())
	}
	h.click("Zero-downtime cutover")
	h.until("the second ledger", func() bool { return h.hasText("40%") && !h.hasText("Billing endpoints") })
}

// One ledger needs no All ledgers switcher, and a workstream with no tasks or
// documents shows neither block.
func TestLedgerPanelKeepsSingleLedgerSimple(t *testing.T) {
	est := 0.65
	fake := &fakeWorkstreams{
		list: []gateway.Workstream{paymentWorkstream()},
		ledgers: gateway.WorkstreamLedgers{
			Ledgers: []gateway.WorkstreamLedger{{ID: "pay", Path: "ledgers/pay.json", Title: "Payment", ProgressEstimate: &est}},
		},
	}
	h := workstreamsHarness(t, fake, nil)
	h.openOrchestrator()
	h.click("Ledger")
	h.until("the ledger", func() bool { return h.hasText("Payment") && h.hasText("65%") })
	if h.hasText("All ledgers") {
		t.Fatalf("a single ledger shows the switcher: %q", h.tt.Texts())
	}
	for _, absent := range []string{"Workstream documents", "task finished", "tasks left open"} {
		if h.hasText(absent) {
			t.Fatalf("empty ledger shows %q: %q", absent, h.tt.Texts())
		}
	}
}
