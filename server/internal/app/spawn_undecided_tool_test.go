package app

import (
	"testing"

	"agora/server/internal/domain"
)

// A tool the owner has not accepted yet is never picked for a launch.
func TestFilterAvailableInstallationsLeavesUndecidedToolOut(t *testing.T) {
	insts := []domain.Installation{{Tool: "opencode"}, {Tool: "dsh"}, {Tool: "cursor-ide"}}
	choices := []domain.InventoryChoice{
		{Kind: "tool", Key: "opencode", State: "confirmed"},
		{Kind: "tool", Key: "cursor-ide", State: "excluded"},
	}
	declared, available, names := filterAvailableInstallations(insts, choices)
	if len(declared) != 3 || len(available) != 1 || len(names) != 1 || names[0] != "opencode" {
		t.Fatalf("declared=%d available=%v names=%v, want only opencode available", len(declared), available, names)
	}
}
