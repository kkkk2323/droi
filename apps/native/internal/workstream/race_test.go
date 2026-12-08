package workstream

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	droid "github.com/kkkk2323/droid-sdk-go"
	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
	"github.com/kkkk2323/droid-sdk-go/protocol"

	"github.com/kkkk2323/droi/apps/native/pkg/sessions"
)

func TestReportSendFailurePreservesReportedSinceMessageAndEndNotice(t *testing.T) {
	f := newFixture(t, fakedaemon.Scenario{Turn: &fakedaemon.Turn{Kind: "reply", Deltas: []string{"Agent finished without report reaching orch."}}})
	made := f.create("", "")
	f.quietAgents(made.OrchestratorID)

	if _, err := f.call(ToolSpawnAgent, map[string]any{"title": "Auth", "prompt": "Build auth."}, made.OrchestratorID); err != nil {
		t.Fatalf("spawn: %v", err)
	}
	w, err := f.c.find(made.WorkstreamID)
	if err != nil {
		t.Fatal(err)
	}
	a := w.Agents[0]
	beforeMsgs := len(f.messages(made.OrchestratorID))

	// Force sending report to orchestrator to fail.
	f.setRefuse(func(method, sid string) *droid.RPCError {
		if method == "daemon.add_user_message" && sid == made.OrchestratorID {
			return &droid.RPCError{Code: -32000, Message: "orch temporarily unreachable"}
		}
		return nil
	})

	res, err := f.c.Call(f.ctx, ToolReport, map[string]any{"kind": "done", "message": "all green"}, a.SessionID)
	if err == nil && !res.IsError {
		t.Fatal("expected report to fail when orchestrator send fails")
	}

	f.c.mu.Lock()
	reported := a.ReportedSinceMessage
	f.c.mu.Unlock()
	if reported {
		t.Fatal("ReportedSinceMessage set true despite c.send(orch) failure")
	}

	// Now allow orchestrator messages again; when turnEnded runs, it must still
	// notify the orchestrator via endNotice because ReportedSinceMessage is false.
	f.setRefuse(nil)

	if err := f.d.Notify(a.SessionID, turnCompleted("completed")); err != nil {
		t.Fatal(err)
	}
	if err := f.d.Notify(a.SessionID, map[string]any{"type": "droid_working_state_changed", "newState": "idle"}); err != nil {
		t.Fatal(err)
	}
	f.waitFor("endNotice sent to orchestrator", func() bool {
		return len(f.messages(made.OrchestratorID)) > beforeMsgs
	})
}

func TestArchivePreventsConcurrentSpawnAndSendMessage(t *testing.T) {
	f := newFixture(t, fakedaemon.Scenario{Turn: reply("ok")})
	made := f.create("", "")

	if _, err := f.call(ToolSpawnAgent, map[string]any{"title": "API", "prompt": "Work."}, made.OrchestratorID); err != nil {
		t.Fatalf("spawn: %v", err)
	}
	w, err := f.c.find(made.WorkstreamID)
	if err != nil {
		t.Fatal(err)
	}
	a := w.Agents[0]
	f.idle(a.SessionID)

	archiveStarted := make(chan struct{})
	archiveContinue := make(chan struct{})
	var once sync.Once
	f.mu.Lock()
	f.swallow = func(method, sid string) bool {
		if method == "daemon.archive_session" && sid == a.SessionID {
			once.Do(func() {
				f.mu.Unlock()
				close(archiveStarted)
				<-archiveContinue
				f.mu.Lock()
			})
		}
		return false
	}
	f.mu.Unlock()

	var wg sync.WaitGroup
	var archiveErr error
	wg.Go(func() {
		_, archiveErr = f.c.Archive(f.ctx, made.WorkstreamID)
	})
	<-archiveStarted

	// While Archive is in progress, spawn_agent must be refused.
	spawnRes, spawnErr := f.c.Call(f.ctx, ToolSpawnAgent, map[string]any{"title": "Late", "prompt": "Late work."}, made.OrchestratorID)
	if spawnErr == nil && !spawnRes.IsError {
		t.Fatal("spawn_agent succeeded while Archive was in progress")
	}

	// Queued message must also refuse after Archive marks the agent archived.
	msgErrCh := make(chan error, 1)
	wg.Go(func() {
		msgErrCh <- f.c.inOrder(f.ctx, a, func(ctx context.Context) error {
			return f.c.message(ctx, w, a, "more work")
		})
	})
	time.Sleep(20 * time.Millisecond)
	close(archiveContinue)
	wg.Wait()

	if archiveErr != nil {
		t.Fatalf("Archive failed: %v", archiveErr)
	}
	if err := <-msgErrCh; err == nil {
		t.Fatal("queued message mutated an archived agent")
	}
	f.c.mu.Lock()
	defer f.c.mu.Unlock()
	if len(w.Agents) != 1 || w.Agents[0].ArchivedAt == "" || w.Agents[0].Awaiting {
		t.Fatalf("inconsistent workstream agents after Archive: %+v", w.Agents)
	}
}

func TestAdoptMultiHopRetainsIntermediateHopsForArchive(t *testing.T) {
	f := newFixture(t, fakedaemon.Scenario{
		Sessions: []fakedaemon.SessionSpec{{Title: "Worker", Cwd: "/w"}},
		Turn:     &fakedaemon.Turn{Kind: "reply", Deltas: []string{"ok"}},
	})
	made := f.create("", "")

	if _, err := f.call(ToolSpawnAgent, map[string]any{"title": "Worker", "prompt": "Go."}, made.OrchestratorID); err != nil {
		t.Fatalf("spawn: %v", err)
	}
	w, err := f.c.find(made.WorkstreamID)
	if err != nil {
		t.Fatal(err)
	}
	a := w.Agents[0]
	s1 := a.SessionID

	// Write a 2-hop handoff chain S1 -> S2 -> S3 in SessionsDir.
	s2, s3 := "handoff-s2", f.d.Sessions[0].SessionID
	tag := agentTag(w.ID, made.OrchestratorID, a.Model, a.ReasoningEffort)
	f.writeTranscript(s2, s1, []protocol.SessionTag{tag})
	f.writeTranscript(s3, s2, []protocol.SessionTag{tag})

	if !f.c.adopt(f.ctx, s3, sessions.WorkstreamAgent) {
		t.Fatal("adopt did not claim s3 across 2 hops")
	}
	f.c.mu.Lock()
	prev := slices.Clone(a.PreviousSessionIDs)
	cur := a.SessionID
	f.c.mu.Unlock()
	if cur != s3 || !slices.Contains(prev, s1) || !slices.Contains(prev, s2) {
		t.Fatalf("lineage incomplete: cur=%q prev=%v", cur, prev)
	}
}
