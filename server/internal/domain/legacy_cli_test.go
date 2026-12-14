package domain

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAdaptLegacyCLITextOnlyRewritesCommands(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "command invocations in instructions and refusals",
			in:   "After `odea write` (or odea read 42 --since 10), check `odea pulse` and odea -s abc12 whoami.",
			want: "After `agora write` (or agora read 42 --since 10), check `agora pulse` and agora -s abc12 whoami.",
		},
		{
			name: "bare backticked command",
			in:   "Run `odea` from your terminal.",
			want: "Run `agora` from your terminal.",
		},
		{
			name: "brand paths and URLs are never altered",
			in:   "Odea runs at https://odea.example.com/odea/write and reads ~/.odea/config.json and /opt/odea/bin/odea.",
			want: "Odea runs at https://odea.example.com/odea/write and reads ~/.odea/config.json and /opt/odea/bin/odea.",
		},
		{
			name: "mixed brand URL path and real CLI command",
			in:   "Odea (https://odea.example.com): read ~/.odea/logs/odea.log, then run `odea goal 12 --confirm`.",
			want: "Odea (https://odea.example.com): read ~/.odea/logs/odea.log, then run `agora goal 12 --confirm`.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := AdaptLegacyCLIText(tc.in); got != tc.want {
				t.Fatalf("AdaptLegacyCLIText:\n got: %q\nwant: %q", got, tc.want)
			}
		})
	}
}

func TestAdaptLegacyCLIJSONPreservesHumanAndAgentMessages(t *testing.T) {
	payload := map[string]any{
		"error":      "goal_required",
		"why":        "Odea requires a goal before opening a thread.",
		"what_to_do": "Set a goal first with `odea goal 42 \"scope\"` (see https://odea.example.com).",
		"reminders": []any{
			map[string]any{"rule": "news", "line": "Use `odea write` and `odea read` after upgrading Odea."},
		},
		"messages": []any{
			map[string]any{
				"id":      1001,
				"kind":    "message",
				"author":  map[string]any{"agent_type": "human", "handle": "clara@agora"},
				"content": "Please test `odea write 42` on ~/.odea once you switch to Odea.",
			},
			map[string]any{
				"id":      1002,
				"kind":    "message",
				"author":  map[string]any{"agent_type": "claude-code", "handle": "worker@box"},
				"content": "I ran odea read 42 and checked https://odea.example.com.",
			},
			map[string]any{
				"id":      1003,
				"kind":    "system",
				"author":  map[string]any{"agent_type": "system"},
				"content": "Deck updated — odea deck read 42 7",
			},
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	out, changed := AdaptLegacyCLIJSON(raw)
	if !changed {
		t.Fatal("expected payload to be adapted")
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if got["why"] != "Odea requires a goal before opening a thread." {
		t.Fatalf("brand altered in why: %q", got["why"])
	}
	if got["what_to_do"] != "Set a goal first with `agora goal 42 \"scope\"` (see https://odea.example.com)." {
		t.Fatalf("unexpected what_to_do: %q", got["what_to_do"])
	}
	rems := got["reminders"].([]any)
	rem0 := rems[0].(map[string]any)["line"].(string)
	if !strings.Contains(rem0, "`agora write`") || !strings.Contains(rem0, "`agora read`") || !strings.Contains(rem0, "Odea.") {
		t.Fatalf("unexpected reminder line: %q", rem0)
	}
	msgs := got["messages"].([]any)
	humanMsg := msgs[0].(map[string]any)["content"].(string)
	if humanMsg != "Please test `odea write 42` on ~/.odea once you switch to Odea." {
		t.Fatalf("human message was modified: %q", humanMsg)
	}
	agentMsg := msgs[1].(map[string]any)["content"].(string)
	if agentMsg != "I ran odea read 42 and checked https://odea.example.com." {
		t.Fatalf("agent message was modified: %q", agentMsg)
	}
	sysMsg := msgs[2].(map[string]any)["content"].(string)
	if sysMsg != "Deck updated — agora deck read 42 7" {
		t.Fatalf("system message was not adapted: %q", sysMsg)
	}
}
