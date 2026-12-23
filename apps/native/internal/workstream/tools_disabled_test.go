package workstream

import (
	"slices"
	"testing"
)

func TestOrchestratorDisabledToolsKeepWaitForAvailable(t *testing.T) {
	for _, name := range []string{"Task", "ExitSpecMode", "Edit", "MultiEdit", "Create", "ApplyPatch", "Execute"} {
		if !slices.Contains(OrchestratorDisabledBuiltinTools, name) {
			t.Errorf("%s should stay disabled for the orchestrator", name)
		}
	}
	for _, name := range []string{"TaskOutput", "TaskStop", "WaitFor", "WaitForScript"} {
		if slices.Contains(OrchestratorDisabledBuiltinTools, name) {
			t.Errorf("%s must not be disabled for the orchestrator", name)
		}
	}
}
