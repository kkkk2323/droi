package automationwork

import (
	"slices"
	"testing"
)

func TestFactoryMissionToolsHideTheCloudOrganizationTool(t *testing.T) {
	const tool = "ReadChangedOrganizationWorkstreams"
	if !slices.Contains(FactoryMissionTools, tool) {
		t.Errorf("FactoryMissionTools lacks %s", tool)
	}
	if !slices.Contains(RunHiddenTools(), tool) {
		t.Errorf("RunHiddenTools lacks %s", tool)
	}
}
