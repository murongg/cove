package main

import (
	"testing"

	coveui "cove/internal/ui"
)

func TestWorkspaceMenuAvailability(t *testing.T) {
	app := coveui.NewApp()
	app.DisableLiveTerminal()
	defer app.Close()
	for _, remoteMode := range []bool{false, true} {
		menu := buildMenu(app, "en", remoteMode)
		for _, id := range []string{"settings", "setupGuide", "checkAgentUpdates", "renameTab", "terminal", "commandPalette"} {
			item := menu.ItemByID(id)
			if item == nil || item.Disabled != remoteMode {
				t.Errorf("%s unavailable state for remote=%t", id, remoteMode)
			}
		}
	}
}
