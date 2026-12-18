package workstream

import "testing"

func TestParseLink(t *testing.T) {
	cases := []struct {
		raw    string
		kind   string
		target string
		wantOK bool
	}{
		{"agent://agent-1", LinkAgent, "agent-1", true},
		{"agent:///agent-1/", LinkAgent, "agent-1", true},
		{"agent://bad/id", "", "", false},
		{"agent://bad id", "", "", false},
		{"agent://", "", "", false},
		{"document://notes/plan.md", LinkDocument, "notes/plan.md", true},
		{"document://./notes/plan%20v2.md?raw=1#x", LinkDocument, "notes/plan v2.md", true},
		{"document://../secret", "", "", false},
		{"document://a//b", "", "", false},
		{"document://a\\b", "", "", false},
		{"task://TASK-7", LinkTask, "TASK-7", true},
		{"task:// task-7 ", "", "", false},
		{"https://example.com", "", "", false},
		{"", "", "", false},
	}
	for _, c := range cases {
		kind, target, ok := ParseLink(c.raw)
		if kind != c.kind || target != c.target || ok != c.wantOK {
			t.Errorf("ParseLink(%q) = (%q, %q, %v), want (%q, %q, %v)", c.raw, kind, target, ok, c.kind, c.target, c.wantOK)
		}
	}
}

func TestTaskCodeLink(t *testing.T) {
	if dest, ok := TaskCodeLink(" TASK-12 "); !ok || dest != "task://TASK-12" {
		t.Errorf("TaskCodeLink(TASK-12) = (%q, %v)", dest, ok)
	}
	for _, bad := range []string{"TASK-", "task-7", "TASK-x", "TASK-7x", ""} {
		if dest, ok := TaskCodeLink(bad); ok {
			t.Errorf("TaskCodeLink(%q) = (%q, true), want false", bad, dest)
		}
	}
}
