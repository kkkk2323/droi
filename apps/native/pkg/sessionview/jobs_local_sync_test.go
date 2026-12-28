//go:build !windows

package sessionview

import (
	"os/exec"
	"strconv"
	"testing"
	"time"

	"github.com/kkkk2323/droid-sdk-go/fakedaemon"
)

// A local background process that exits without the Daemon's process list
// reporting it must still update jobsSig and re-cut the cached Thinking State.
func TestLocalGoneProcessUpdatesJobsSignalAndStopsJobMarkTimer(t *testing.T) {
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})
	started := "Background process started (PID: " + strconv.Itoa(cmd.Process.Pid) + ")\nCommand: sleep 60\nOutput: /tmp/sleep.out\nStatus: Running in background"
	sc := thinkingScenario(
		fakedaemon.Message{Role: "user", Text: "Start"},
		fakedaemon.Message{Role: "assistant", Content: []map[string]any{
			{"type": "tool_use", "id": "toolu_bg", "name": "Execute", "input": map[string]any{
				"summary": "Sleep", "command": "sleep 60", "fireAndForget": true,
			}},
		}},
		fakedaemon.Message{Role: "tool", Content: []map[string]any{
			{"type": "tool_result", "toolUseId": "toolu_bg", "content": started},
		}},
		fakedaemon.Message{Role: "assistant", Text: "Sleeping."},
	)
	localCalls := 0
	h := newHarnessWithEnv(t, sc, func(env *Env) {
		env.Local = func() bool {
			localCalls++
			return true
		}
	})
	h.until("the running job", func() bool {
		return h.hasText("Sleeping.") && len(h.v.Jobs()) == 1 && !h.v.Jobs()[0].Done
	})
	if procs := h.ctl.Store().Session(h.v.ID()).BackgroundProcesses(); len(procs) != 0 {
		t.Fatalf("background processes = %+v, want empty so withProcesses keeps js.list", procs)
	}
	h.until("the Thinking State header", func() bool { return h.hasText("Ran 1 command") })
	h.clickPrefix("Ran 1 command")
	h.until("the running step and jobMark timer", func() bool {
		return h.hasText("Steps") && h.hasText("Running in background · ")
	})

	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_, _ = cmd.Process.Wait()
	h.v.jobs.checked = time.Time{}
	beforeRowsGen := h.v.rowsGen
	h.v.syncJobs(false)
	h.frame()

	if h.v.rowsGen <= beforeRowsGen {
		t.Fatalf("rowsGen did not increase after the process exited: %d -> %d", beforeRowsGen, h.v.rowsGen)
	}
	if job := h.v.Jobs()[0]; !job.Done {
		t.Fatalf("job not marked done: %+v", job)
	}
	if got := len(h.v.BackgroundTasks()); got != 0 {
		t.Fatalf("background tasks = %d, want 0", got)
	}
	groups := activitySummaryRows(h.v.rowCache.rows)
	if len(groups) != 1 {
		t.Fatalf("Thinking States = %+v", groups)
	}
	var step *thinkingStep
	for i := range groups[0].steps {
		if groups[0].steps[i].background {
			step = &groups[0].steps[i]
		}
	}
	if step == nil || step.status == stepRunningStatus {
		t.Fatalf("background step still running: %+v", step)
	}
	h.until("the finished step", func() bool {
		return h.hasText("Finished") && !h.hasText("Running in background")
	})

	// jobMark's 1-second timer calls syncJobs through local() while running;
	// after completion it must stop.
	beforeCalls := localCalls
	h.tt.Advance(3 * time.Second)
	h.frame()
	if localCalls != beforeCalls {
		t.Fatalf("jobMark timer kept calling syncJobs after completion: local calls %d -> %d", beforeCalls, localCalls)
	}
}
