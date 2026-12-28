package workstream

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestParseLedgerProgressEstimateAcceptsPercent(t *testing.T) {
	ledger, err := parseLedgerJSON("ledgers/official.json", []byte(`{"progressEstimate": 65}`), 0)
	if err != nil {
		t.Fatal(err)
	}
	if ledger.ProgressEstimate == nil || *ledger.ProgressEstimate != 0.65 {
		t.Fatalf("progressEstimate = %v, want 0.65", ledger.ProgressEstimate)
	}
}

// The skill now writes whole numbers from 0 to 100, while ledgers written
// earlier hold ratios. Reading both keeps their meaning unchanged.
func TestParseLedgerProgressEstimateReadsWholeNumbersAndOldRatios(t *testing.T) {
	ratio := func(v float64) *float64 { return &v }
	for _, c := range []struct {
		name string
		body string
		want *float64
	}{
		{"whole 65", `{"progressEstimate": 65}`, ratio(0.65)},
		{"whole 100", `{"progressEstimate": 100}`, ratio(1)},
		{"old ratio 0.65", `{"progressEstimate": 0.65}`, ratio(0.65)},
		{"old 1 still reads as 100%", `{"progressEstimate": 1}`, ratio(1)},
		{"absent", `{"title": "No progress yet"}`, nil},
	} {
		ledger, err := parseLedgerJSON("ledgers/"+c.name+".json", []byte(c.body), 0)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		switch {
		case c.want == nil && ledger.ProgressEstimate != nil:
			t.Errorf("%s: progressEstimate = %v, want absent", c.name, *ledger.ProgressEstimate)
		case c.want != nil && (ledger.ProgressEstimate == nil || *ledger.ProgressEstimate != *c.want):
			t.Errorf("%s: progressEstimate = %v, want %v", c.name, ledger.ProgressEstimate, *c.want)
		}
	}
}

func TestListLedgersReadsLenientlyAndRejectsBadFiles(t *testing.T) {
	f := newFixture(t, fakeScenarioOK())
	made := f.create("", "")
	shared := f.c.SharedFolder(made.WorkstreamID)

	if err := os.MkdirAll(filepath.Join(shared, "ledgers"), 0o755); err != nil {
		t.Fatal(err)
	}
	good := `{
		"title": "Payment gRPC migration",
		"about": "Move checkout to gRPC",
		"promised": true,
		"progressEstimate": 0.65,
		"taskIds": ["TASK-1", "TASK-1", "TASK-2"],
		"documents": [
			{"path": "promises/pay/promise.md", "label": "Promise"},
			{"path": "../escape.md", "label": "Bad"}
		],
		"current": {
			"status": "Porting billing RPCs",
			"summary": "Checkout done.",
			"remainingWork": "Cut over clients.",
			"efforts": [
				{"id": "e1", "title": "Billing", "agents": [{"sessionId": "a1", "assignment": "RPCs"}]},
				{"bad": true}
			]
		},
		"history": [
			{"id": "h1", "title": "Approved promise", "kind": "decision", "recordedAt": "2026-12-18T10:00:00Z"}
		]
	}`
	if err := os.WriteFile(filepath.Join(shared, "ledgers", "pay.json"), append([]byte{0xEF, 0xBB, 0xBF}, []byte(good)...), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shared, "ledgers", "broken.json"), []byte("{not-json"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Symlink must be reported unreadable, never followed.
	secret := filepath.Join(t.TempDir(), "secret.json")
	if err := os.WriteFile(secret, []byte(`{"title":"Secret"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(shared, "ledgers", "link.json")); err != nil {
		t.Fatal(err)
	}

	got, err := f.c.ListLedgers(context.Background(), made.WorkstreamID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Ledgers) != 1 {
		t.Fatalf("ledgers = %+v, want 1", got.Ledgers)
	}
	l := got.Ledgers[0]
	if l.ID != "pay" || l.Title != "Payment gRPC migration" || !l.Promised || l.ProgressEstimate == nil || *l.ProgressEstimate != 0.65 {
		t.Fatalf("unexpected ledger: %+v", l)
	}
	if len(l.Documents) != 1 || l.Documents[0].Path != "promises/pay/promise.md" || l.SkippedDocuments != 1 {
		t.Fatalf("documents = %+v skipped=%d", l.Documents, l.SkippedDocuments)
	}
	if len(l.Efforts) != 1 || l.Efforts[0].ID != "e1" || len(l.Efforts[0].Agents) != 1 {
		t.Fatalf("efforts = %+v", l.Efforts)
	}
	if len(l.History) != 1 || l.History[0].Kind != "decision" {
		t.Fatalf("history = %+v", l.History)
	}
	if len(got.Unreadable) != 2 {
		t.Fatalf("unreadable = %+v, want 2 (broken.json + link.json)", got.Unreadable)
	}
}
