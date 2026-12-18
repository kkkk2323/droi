package app

import "testing"

func TestParseWorkstreamLink(t *testing.T) {
	cases := []struct {
		raw        string
		wantKind   string
		wantTarget string
		wantOK     bool
	}{
		{"agent://agent-1", "agent", "agent-1", true},
		{"agent://agent-1/", "agent", "agent-1", true},
		{"agent://", "", "", false},
		{"agent://a/b", "", "", false},
		{"document://plan.md", "document", "plan.md", true},
		{"document:///reports/perf%20v2.md#summary", "document", "reports/perf v2.md", true},
		{"document://./evidence/home.png?v=1", "document", "evidence/home.png", true},
		{"document://../secret.txt", "", "", false},
		{"document://a//b.md", "", "", false},
		{"document://a\\b.md", "", "", false},
		{"task://TASK-12", "task", "TASK-12", true},
		{"task://TASK-x", "", "", false},
		{"https://example.com", "", "", false},
	}
	for _, tc := range cases {
		kind, target, ok := parseWorkstreamLink(tc.raw)
		if kind != tc.wantKind || target != tc.wantTarget || ok != tc.wantOK {
			t.Errorf("parseWorkstreamLink(%q) = (%q, %q, %v), want (%q, %q, %v)",
				tc.raw, kind, target, ok, tc.wantKind, tc.wantTarget, tc.wantOK)
		}
	}
}

func TestWorkstreamCodeLink(t *testing.T) {
	if dest, ok := workstreamCodeLink("TASK-7"); !ok || dest != "task://TASK-7" {
		t.Fatalf("workstreamCodeLink(TASK-7) = (%q, %v)", dest, ok)
	}
	for _, bad := range []string{"TASK-", "TASK-1a", "task-1", "foo TASK-1"} {
		if dest, ok := workstreamCodeLink(bad); ok {
			t.Fatalf("workstreamCodeLink(%q) = (%q, true), want false", bad, dest)
		}
	}
}
