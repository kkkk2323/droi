package workstream

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kkkk2323/droi/apps/native/pkg/gateway"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
)

func fakeScenarioOK() fakedaemon.Scenario {
	return fakedaemon.Scenario{Turn: reply("ok")}
}

func (f *fixture) lastSentText(sessionID string) string {
	msgs := f.messages(sessionID)
	if len(msgs) == 0 {
		return ""
	}
	return msgs[len(msgs)-1]
}

func TestUnmergedWorkDetectsSquashAndRebaseMerges(t *testing.T) {
	ctx := context.Background()

	t.Run("squash merge", func(t *testing.T) {
		repo := t.TempDir()
		run(t, repo, "init", "-b", "main")
		run(t, repo, "config", "user.name", "Test")
		run(t, repo, "config", "user.email", "test@invalid")
		_ = os.WriteFile(filepath.Join(repo, "a.txt"), []byte("base\n"), 0o644)
		run(t, repo, "add", ".")
		run(t, repo, "commit", "-m", "base")

		wt := filepath.Join(t.TempDir(), "wt")
		run(t, repo, "worktree", "add", "-b", "droid/feat", wt)
		_ = os.WriteFile(filepath.Join(wt, "feat.txt"), []byte("hello\n"), 0o644)
		run(t, wt, "add", ".")
		run(t, wt, "commit", "-m", "c1")
		_ = os.WriteFile(filepath.Join(wt, "feat2.txt"), []byte("world\n"), 0o644)
		run(t, wt, "add", ".")
		run(t, wt, "commit", "-m", "c2")

		// Before squash merge: unmerged.
		held, err := unmergedWork(ctx, wt, "main")
		if err != nil || held == "" {
			t.Fatalf("expected unmerged before squash, got %q (%v)", held, err)
		}

		// Squash-merge on main.
		run(t, repo, "merge", "--squash", "droid/feat")
		run(t, repo, "commit", "-m", "feat squash")

		held, err = unmergedWork(ctx, wt, "main")
		if err != nil || held != "" {
			t.Fatalf("expected clean after squash merge, got %q (%v)", held, err)
		}
	})

	t.Run("rebase merge", func(t *testing.T) {
		repo := t.TempDir()
		run(t, repo, "init", "-b", "main")
		run(t, repo, "config", "user.name", "Test")
		run(t, repo, "config", "user.email", "test@invalid")
		_ = os.WriteFile(filepath.Join(repo, "a.txt"), []byte("base\n"), 0o644)
		run(t, repo, "add", ".")
		run(t, repo, "commit", "-m", "base")

		wt := filepath.Join(t.TempDir(), "wt")
		run(t, repo, "worktree", "add", "-b", "droid/rebase", wt)
		_ = os.WriteFile(filepath.Join(wt, "r.txt"), []byte("rebase\n"), 0o644)
		run(t, wt, "add", ".")
		run(t, wt, "commit", "-m", "rebased change")

		// Apply same patch directly on main with a different commit SHA.
		_ = os.WriteFile(filepath.Join(repo, "r.txt"), []byte("rebase\n"), 0o644)
		run(t, repo, "add", ".")
		run(t, repo, "commit", "-m", "cherry-picked")

		held, err := unmergedWork(ctx, wt, "main")
		if err != nil || held != "" {
			t.Fatalf("expected clean after rebase/cherry, got %q (%v)", held, err)
		}
	})
}

func TestArchiveAgentBusyGuardAndForce(t *testing.T) {
	f := newFixture(t, fakedaemon.Scenario{Turn: long(10)})
	made := f.create("", "")
	id := f.spawn(made.OrchestratorID, "API", "Move /pay.")
	ag := f.agent(made.WorkstreamID, id)
	f.addWorktree(ag)
	_ = os.WriteFile(filepath.Join(ag.WorktreePath, "api.go"), []byte("package api\n"), 0o644)
	run(t, ag.WorktreePath, "add", ".")
	run(t, ag.WorktreePath, "commit", "-q", "-m", "wip")

	f.waitFor("agent working", func() bool { return working(f.r.Session(id)) })

	// 1. Archiving a working agent without force refuses with agent_busy.
	if _, err := f.call(ToolArchiveAgent, map[string]any{"agent_id": id}, made.OrchestratorID); err == nil || !strings.Contains(err.Error(), "agent_busy") {
		t.Fatalf("expected agent_busy refusal, got %v", err)
	}

	// 2. Archiving with force: true succeeds and forces worktree removal.
	out, err := f.call(ToolArchiveAgent, map[string]any{"agent_id": id, "force": true}, made.OrchestratorID)
	if err != nil || !strings.Contains(out, "Archived agent") {
		t.Fatalf("force archive failed: %q, %v", out, err)
	}
}

func TestAutoUnarchiveOnSendMessage(t *testing.T) {
	wtDir := t.TempDir()
	f := newFixture(t, fakedaemon.Scenario{
		Sessions: []fakedaemon.SessionSpec{
			{Title: "Payments", Cwd: "/w/pay", Messages: []fakedaemon.Message{{Role: "user", Text: "Goal"}}},
			{Title: "Web", Cwd: wtDir, Messages: []fakedaemon.Message{{Role: "user", Text: "Build UI"}, {Role: "assistant", Text: "WIP"}}},
		},
		Turn: reply("ok"),
	})
	orch := f.d.Sessions[0].SessionID
	id := f.d.Sessions[1].SessionID
	run(t, f.repo, "worktree", "add", "-q", "-b", "droid/web", filepath.Join(wtDir, "wt"))
	wtPath := filepath.Join(wtDir, "wt")
	_ = os.WriteFile(filepath.Join(wtPath, "web.go"), []byte("package web\n"), 0o644)

	w := &Workstream{
		ID: "payments-unarch1", Title: "Payments", Workspace: f.repo, OrchestratorID: orch, CreatedAt: "2026-12-07T10:00:00Z",
		Agents: []*Agent{{SessionID: id, Title: "Web", WorktreePath: wtPath, Branch: "droid/web", BaseBranch: "main", CreatedAt: "2026-12-07T10:01:00Z"}},
	}
	if err := os.MkdirAll(filepath.Join(f.dir, w.ID), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := save(f.dir, w); err != nil {
		t.Fatal(err)
	}
	f.start()

	out, err := f.call(ToolArchiveAgent, map[string]any{"agent_id": id}, orch)
	if err != nil || !strings.Contains(out, "Kept its worktree") {
		t.Fatalf("expected kept worktree archive: %q, %v", out, err)
	}
	// send_message restores the archived agent because its worktree still exists.
	if _, err := f.call(ToolSendMessage, map[string]any{"agent_id": id, "message": "Resume work."}, orch); err != nil {
		t.Fatalf("expected auto-unarchive on send_message: %v", err)
	}
	if f.agent(w.ID, id).ArchivedAt != "" {
		t.Fatal("expected ArchivedAt cleared after auto-unarchive")
	}
}

func TestPerRepoBranchIsolationAndSpawnTitleCap(t *testing.T) {
	repo2 := t.TempDir()
	run(t, repo2, "init", "-b", "main")
	run(t, repo2, "config", "user.name", "Test")
	run(t, repo2, "config", "user.email", "test@invalid")
	_ = os.WriteFile(filepath.Join(repo2, "README.md"), []byte("# Repo 2\n"), 0o644)
	run(t, repo2, "add", ".")
	run(t, repo2, "commit", "-m", "init")

	f := newFixture(t, fakedaemon.Scenario{
		Turn: reply("ok"),
		Input: map[string]any{
			"gitRepos": map[string]any{
				repo2: map[string]any{"currentBranch": "main", "branches": []string{"main"}},
			},
		},
	})
	made1 := f.create("", "")
	made2, err := f.c.Create(f.ctx, gateway.NewWorkstream{Title: "Other", Workspace: repo2})
	if err != nil {
		t.Fatal(err)
	}

	a1 := f.spawn(made1.OrchestratorID, "API", "Task 1")
	a2 := f.spawn(made2.OrchestratorID, "API", "Task 2")
	if f.agent(made1.WorkstreamID, a1).Branch != "droid/api" || f.agent(made2.WorkstreamID, a2).Branch != "droid/api" {
		t.Fatalf("branches should not collide across repos: %q vs %q", f.agent(made1.WorkstreamID, a1).Branch, f.agent(made2.WorkstreamID, a2).Branch)
	}

	if _, err := f.call(ToolSpawnAgent, map[string]any{"title": strings.Repeat("x", maxAgentTitle+1), "prompt": "Too long"}, made1.OrchestratorID); err == nil {
		t.Fatal("expected spawn_agent title length cap")
	}
}

func TestResumeAgentChecksTurnOutcome(t *testing.T) {
	f := newFixture(t, fakedaemon.Scenario{
		Turn: &fakedaemon.Turn{Kind: "reply", Deltas: []string{"Implemented ", "and tested."}, DelayMs: 120},
	})
	made := f.create("", "")
	api := f.spawn(made.OrchestratorID, "API", "Move /pay.")
	f.waitFor("LastTurnID recorded while working", func() bool {
		return f.agent(made.WorkstreamID, api).LastTurnID != ""
	})
	// Stop the Coordinator while the agent turn is still running in Fake Daemon.
	f.c.Close()
	// Let Fake Daemon finish the turn while Droi is down.
	time.Sleep(400 * time.Millisecond)

	// Start a fresh Coordinator on the same data directory and Fake Daemon.
	f.start()
	want := `[From agent "API" (` + api + `)] Its turn ended without a report (completed). The start of its last reply:` + "\nImplemented and tested."
	f.waitFor("turn outcome notice", func() bool {
		for _, m := range f.messages(made.OrchestratorID) {
			if m == want {
				return true
			}
		}
		return false
	})
}
