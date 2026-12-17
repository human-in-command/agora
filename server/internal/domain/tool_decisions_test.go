package domain

import "testing"

func TestToolDecisionsStateOf(t *testing.T) {
	choices := []InventoryChoice{
		{Kind: "tool", Key: "opencode", State: "confirmed"},
		{Kind: "outil", Key: "cursor-ide", State: "exclu"},
		{Kind: "repository", Key: "/p/dsh", State: "confirmed"},
	}
	decided := ToolDecisionsOf(choices)
	for tool, want := range map[string]string{
		"opencode": "confirmed", " OpenCode ": "confirmed", "cursor-ide": "excluded",
		"dsh": "detected", "pi": "detected",
	} {
		if got := decided.StateOf(tool); got != want {
			t.Errorf("StateOf(%q) = %q, want %q", tool, got, want)
		}
	}
	if got := ToolDecisionsOf(choices[2:]).StateOf("dsh"); got != "" {
		t.Errorf("no tool decided on the machine: StateOf = %q, want unknown", got)
	}
}
