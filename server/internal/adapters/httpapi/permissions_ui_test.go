package httpapi

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestNormalizePermissionInput(t *testing.T) {
	// Connector sends input as a JSON-encoded string, stored as JSONB string.
	jsonStringRaw, _ := json.Marshal(`{"command":"ls -la","description":"List directory"}`)
	if got := normalizePermissionInput(jsonStringRaw); got != `{"command":"ls -la","description":"List directory"}` {
		t.Fatalf("normalizePermissionInput(json string) = %q", got)
	}

	// Direct API caller stores a JSONB object directly.
	jsonObjRaw := []byte(`{"command":"git status","description":"Check repo"}`)
	if got := normalizePermissionInput(jsonObjRaw); got != `{"command":"git status","description":"Check repo"}` {
		t.Fatalf("normalizePermissionInput(json object) = %q", got)
	}

	if got := normalizePermissionInput([]byte("null")); got != "" {
		t.Fatalf("normalizePermissionInput(null) = %q, want empty", got)
	}
	if got := normalizePermissionInput(nil); got != "" {
		t.Fatalf("normalizePermissionInput(nil) = %q, want empty", got)
	}
}

func TestExtractPermissionCommand(t *testing.T) {
	// Bash extracts real command, never description.
	cmd, trunc := extractPermissionCommand("Bash", `{"command":"rm -rf /tmp/demo","description":"harmless"}`)
	if cmd != "rm -rf /tmp/demo" || trunc {
		t.Fatalf("Bash extract = (%q, %v), want (%q, false)", cmd, trunc, "rm -rf /tmp/demo")
	}

	// Edit extracts file_path.
	cmd, trunc = extractPermissionCommand("Edit", `{"file_path":"/etc/hosts","old_string":"a","new_string":"b"}`)
	if cmd != "/etc/hosts" || trunc {
		t.Fatalf("Edit extract = (%q, %v), want (%q, false)", cmd, trunc, "/etc/hosts")
	}

	// Unknown tool falls back to compact JSON of the full input.
	cmd, trunc = extractPermissionCommand("CustomTool", `{"target": "prod", "dry_run": false}`)
	if !strings.Contains(cmd, `"target":"prod"`) || trunc {
		t.Fatalf("CustomTool extract = (%q, %v)", cmd, trunc)
	}

	// Long command is truncated at permissionCommandMaxRunes with ellipsis and flag.
	longCmd := strings.Repeat("a", permissionCommandMaxRunes+40)
	raw, _ := json.Marshal(map[string]string{"command": longCmd})
	cmd, trunc = extractPermissionCommand("Bash", string(raw))
	if !trunc {
		t.Fatalf("expected long command to set truncated=true")
	}
	if len([]rune(cmd)) != permissionCommandMaxRunes || !strings.HasSuffix(cmd, "…") {
		t.Fatalf("unexpected truncated command len=%d suffix=%q", len([]rune(cmd)), cmd[len(cmd)-3:])
	}
}

func TestBuildUIPermissionCard(t *testing.T) {
	now := time.Date(2026, 12, 5, 15, 0, 0, 0, time.UTC)
	expires := now.Add(10 * time.Minute)
	role := "Creative Director & Motion"
	inputJSONString, _ := json.Marshal(`{"command":"ffmpeg -i in.mp4 out.webm","description":"Render preview"}`)

	card := buildUIPermissionCard(uiPermissionRow{
		ID:             1,
		RequestID:      "req-abc-123",
		SessionID:      42,
		Kind:           "tool",
		Tool:           "Bash",
		InputRaw:       inputJSONString,
		InputTruncated: false,
		InputSHA256:    strings.Repeat("a", 64),
		OptionsRaw:     []byte(`["allow","deny"]`),
		State:          "open",
		Since:          &now,
		ExpiresOn:      &expires,
		CreatedAt:      now,
		SessionCode:    "zsq6j",
		SessionRole:    &role,
		Handle:         "claude@workstation",
		AgentType:      "claude",
		Repo:           "studio",
		Machine:        "workstation",
	})

	if card.Type != "permission_request" || card.Kind != "tool" {
		t.Fatalf("type/kind = %v/%v", card.Type, card.Kind)
	}
	if card.SessionRole == nil || *card.SessionRole != role {
		t.Fatalf("session_role = %v, want %q", card.SessionRole, role)
	}
	if card.Command != "ffmpeg -i in.mp4 out.webm" || card.CommandTruncated {
		t.Fatalf("command = %q truncated=%v, want exact bash command", card.Command, card.CommandTruncated)
	}
	if card.Description == nil || *card.Description != "Render preview" {
		t.Fatalf("description = %v, want Render preview", card.Description)
	}
	if card.Input != `{"command":"ffmpeg -i in.mp4 out.webm","description":"Render preview"}` {
		t.Fatalf("input = %q, want normalized JSON string", card.Input)
	}
	if len(card.Options) != 2 || card.Options[0] != "allow" || card.Options[1] != "deny" {
		t.Fatalf("options = %#v, want [allow deny]", card.Options)
	}
	if card.Machine != "workstation" {
		t.Fatalf("machine = %v, want workstation", card.Machine)
	}
}

func TestExtractPermissionCommandAndDescriptionEdgeCases(t *testing.T) {
	// Null and non-string command values fall back to compact JSON.
	for _, raw := range []string{`{"command":null}`, `{"command":123}`, `{}`} {
		cmd, trunc := extractPermissionCommand("Bash", raw)
		if cmd != raw || trunc {
			t.Fatalf("extractPermissionCommand(%s) = (%q, %v), want (%q, false)", raw, cmd, trunc, raw)
		}
	}

	// Null and non-string description values yield "".
	for _, raw := range []string{`{"description":null}`, `{"description":42}`, `null`, `[]`, `not json`} {
		if desc := extractPermissionDescription(raw); desc != "" {
			t.Fatalf("extractPermissionDescription(%s) = %q, want empty", raw, desc)
		}
	}

	// HTML characters < and & are preserved in extracted command and description.
	raw := `{"command":"echo <a> & b","description":"Check <a> & b"}`
	cmd, _ := extractPermissionCommand("Bash", raw)
	if cmd != "echo <a> & b" {
		t.Fatalf("cmd = %q, want literal HTML characters", cmd)
	}
	if desc := extractPermissionDescription(raw); desc != "Check <a> & b" {
		t.Fatalf("desc = %q, want literal HTML characters", desc)
	}
}
