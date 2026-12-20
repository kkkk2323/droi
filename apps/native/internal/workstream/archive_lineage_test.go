package workstream

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
	"github.com/kkkk2323/droid-sdk-go/protocol"
)

// Archiving a Workstream whose orchestrator was handed off more than once
// archives every hop, so no earlier hop can come back as its sidebar lead.
func TestArchivingAWorkstreamArchivesEveryOrchestratorHandoffHop(t *testing.T) {
	t.Parallel()
	f := newFixture(t, fakedaemon.Scenario{Turn: reply("ok")})
	made := f.create("", "")
	second := f.handOff(made.OrchestratorID)
	cl, err := f.r.Client()
	if err != nil {
		t.Fatal(err)
	}
	res, err := cl.CompactSession(f.ctx, protocol.CompactSessionParams{SessionID: second, Mode: "handoff"})
	if err != nil {
		t.Fatal(err)
	}
	third := res.NewSessionID
	f.writeTranscriptIn(filepath.Join(f.sessionsDir, "-w-pay"), third, second, false, f.initialized(made.OrchestratorID).Tags)
	if _, err := f.c.List(f.ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.c.Archive(f.ctx, made.WorkstreamID); err != nil {
		t.Fatal(err)
	}
	archived := f.sessionIDs("daemon.archive_session")
	for _, id := range []string{made.OrchestratorID, second, third} {
		if !slices.Contains(archived, id) {
			t.Errorf("%s was not archived: %v", id, archived)
		}
	}
}
