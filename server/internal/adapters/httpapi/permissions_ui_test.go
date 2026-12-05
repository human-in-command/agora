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

	if card["type"] != "permission_request" {
		t.Fatalf("type = %v, want permission_request", card["type"])
	}
	if card["kind"] != "tool" {
		t.Fatalf("kind = %v, want tool", card["kind"])
	}
	if gotRole, ok := card["session_role"].(*string); !ok || gotRole == nil || *gotRole != role {
		t.Fatalf("session_role = %v, want %q", card["session_role"], role)
	}
	if card["command"] != "ffmpeg -i in.mp4 out.webm" {
		t.Fatalf("command = %v, want exact bash command", card["command"])
	}
	if card["command_truncated"] != false {
		t.Fatalf("command_truncated = %v, want false", card["command_truncated"])
	}
	if card["description"] != "Render preview" {
		t.Fatalf("description = %v, want Render preview", card["description"])
	}
	if gotInput, ok := card["input"].(string); !ok || gotInput != `{"command":"ffmpeg -i in.mp4 out.webm","description":"Render preview"}` {
		t.Fatalf("input = %#v, want normalized JSON string", card["input"])
	}
	opts, ok := card["options"].([]string)
	if !ok || len(opts) != 2 || opts[0] != "allow" || opts[1] != "deny" {
		t.Fatalf("options = %#v, want [allow deny]", card["options"])
	}
	if card["machine"] != "workstation" {
		t.Fatalf("machine = %v, want workstation", card["machine"])
	}
}
