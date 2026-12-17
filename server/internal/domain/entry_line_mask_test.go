package domain

// The arrival and departure lines carry the agent's handle, never its role: the
// masking of another owner's agent (#877) keys on the handle and must find it in
// the text. This pins what the composition of those lines relies on (#943).

import (
	"strings"
	"testing"
)

func TestEntryLineHandleIsFoundAndMasked(t *testing.T) {
	eventData := []byte(`{"by":"agent","who":"api-claude@workstation","agent_id":7,"reason":"the picture in msg 42"}`)
	content := "api-claude@workstation came on its own: the picture in msg 42."

	refs := ExtractSystemEventAgentRefs(eventData, content)
	if len(refs.Handles) != 1 || refs.Handles[0] != "api-claude@workstation" {
		t.Fatalf("handles = %v, want the handle of the line", refs.Handles)
	}
	if len(refs.AgentIDs) != 1 || refs.AgentIDs[0] != 7 {
		t.Fatalf("agent ids = %v, want 7", refs.AgentIDs)
	}

	masks := []AgentTextMask{{
		Handle:     "api-claude@workstation",
		Name:       "api-claude",
		PublicName: "Bob API · Claude Code",
	}}
	masked := SanitizeSystemText(content, masks)
	if strings.Contains(masked, "api-claude") || strings.Contains(masked, "workstation") {
		t.Fatalf("masked content = %q, want the public name only", masked)
	}
	if !strings.Contains(masked, "Bob API · Claude Code") || !strings.Contains(masked, "the picture in msg 42") {
		t.Fatalf("masked content = %q, want the public name and the reason", masked)
	}
}

func TestEntryLineRoleIsNotMaskable(t *testing.T) {
	// Why the server stores the handle and not the role: a role carries no handle,
	// so the mask cannot reach it and a foreign viewer would read it (#877).
	content := "Alice API Liaison came on its own: the picture in msg 42."
	refs := ExtractSystemEventAgentRefs([]byte(`{"who":"Alice API Liaison"}`), content)
	if len(refs.Handles) != 0 {
		t.Fatalf("handles = %v, want none from a role", refs.Handles)
	}
	masked := SanitizeSystemText(content, []AgentTextMask{{
		Handle:     "api-claude@workstation",
		Name:       "api-claude",
		PublicName: "Bob API · Claude Code",
	}})
	if masked != content {
		t.Fatalf("masked = %q, want it unchanged: a role is not masked", masked)
	}
}
