package claude

import (
	"bytes"
	"strings"
	"testing"
)

// Cursor runs Claude Code's hooks (compatibility); the hook shim must not
// declare a fake claude-code session there.

const cursorLine = "hook ignored: Claude hook launched by Cursor"

// cursorEntry: a realistic standard input of a sessionStart hook run by
// Cursor — session_id is common to both.
const cursorEntry = `{"conversation_id":"6f1c2a1e-0d3b-4c55-9a52-3f0b7d1e8a10","session_id":"6f1c2a1e-0d3b-4c55-9a52-3f0b7d1e8a10",` +
	`"generation_id":"b2d0f5c4-1111-4222-8333-944455556666","hook_event_name":"sessionStart","cursor_version":"3.19.7",` +
	`"workspace_roots":["c:\\Sources\\acme\\projet"],"transcript_path":"C:\\Users\\x\\.cursor\\projects\\c-Sources-acme-projet\\agent-transcripts\\6f1c.jsonl",` +
	`"user_email":"x@example.com","cwd":"c:\\Sources\\acme\\projet"}`

// realClaudeJSON: a real Claude Code SessionStart input.
const realClaudeJSON = `{"session_id":"abc123","transcript_path":"/home/x/.claude/projects/p/abc123.jsonl","cwd":"/home/x/p",` +
	`"hook_event_name":"SessionStart","source":"startup","model":"claude-opus-4"}`

func TestCursorShimIgnoresEveryEvent(t *testing.T) {
	cases := []struct {
		name    string
		stdin   string
		environ []string
	}{
		{"stdin Cursor", cursorEntry, []string{"CLAUDE_PID=4242"}},
		{"conversation_id seul", `{"session_id":"s","conversation_id":"c"}`, []string{"CLAUDE_PID=4242"}},
		{"cursor_version seul", `{"session_id":"s","cursor_version":"3.19.7"}`, []string{"CLAUDE_PID=4242"}},
	}
	for _, evt := range []string{"demarrer", "pause", "avant-outil"} {
		for _, c := range cases {
			svc := &trialService{response: map[string]any{"code": 0, "output": "Agora — fiche"}}
			var output, errs bytes.Buffer
			cl := &Claude{machine: machineWithoutAncestry{}}
			if code := cl.Run(evt, []byte(c.stdin), c.environ, svc, &output, &errs); code != 0 {
				t.Errorf("%s/%s : code %d", evt, c.name, code)
			}
			if len(svc.sentOnes) != 0 || output.Len() != 0 {
				t.Errorf("%s/%s : rien ne devait être déclaré ni dit (envoyés %d, sortie %q)", evt, c.name, len(svc.sentOnes), output.String())
			}
			if evt == "demarrer" && (len(svc.journal) != 1 || svc.journal[0] != cursorLine) {
				t.Errorf("%s/%s : journal %q", evt, c.name, svc.journal)
			}
		}
	}
}

func TestCursorShimRealClaudeInputUnchanged(t *testing.T) {
	svc := &trialService{response: map[string]any{"code": 0, "output": "Agora — fiche"}}
	var output, errs bytes.Buffer
	cl := &Claude{machine: machineWithoutAncestry{}}
	cl.Run("demarrer", []byte(realClaudeJSON), []string{"CLAUDE_PID=4242", "HOME=/home/x"}, svc, &output, &errs)
	if len(svc.sentOnes) != 1 || svc.sentOnes[0].Key != "abc123" || svc.sentOnes[0].Tool != "claude-code" {
		t.Fatalf("déclaration attendue, envoyés %+v", svc.sentOnes)
	}
	for _, l := range svc.journal {
		if strings.Contains(l, "Cursor") {
			t.Errorf("journal : %q", l)
		}
	}
}

// A real Claude Code started in Cursor's integrated terminal inherits
// CURSOR_VERSION: the environment alone is not enough to rule it out.
func TestCursorShimEnvAloneNotEnough(t *testing.T) {
	svc := &trialService{response: map[string]any{"code": 0, "output": "Agora — fiche"}}
	var output, errs bytes.Buffer
	cl := &Claude{machine: machineWithoutAncestry{}}
	cl.Run("demarrer", []byte(realClaudeJSON), []string{"CLAUDE_PID=4242", "CURSOR_VERSION=3.19.7"}, svc, &output, &errs)
	if len(svc.sentOnes) != 1 || svc.sentOnes[0].Key != "abc123" || svc.sentOnes[0].Tool != "claude-code" {
		t.Fatalf("déclaration attendue, envoyés %+v", svc.sentOnes)
	}
	for _, l := range svc.journal {
		if strings.Contains(l, "Cursor") {
			t.Errorf("journal : %q", l)
		}
	}
}

func TestLaunchedByCursor(t *testing.T) {
	no := []map[string]any{
		{}, {"session_id": "s", "cwd": "/d", "source": "startup", "permission_mode": "default", "agent_id": "a"},
		{"session_id": "s", "conversation_id": ""}, {"session_id": "s", "cursor_version": ""},
	}
	yes := []map[string]any{{"cursor_version": "3.19.7"}, {"conversation_id": "c"}}
	for _, d := range yes {
		if !launchedByCursor(d) {
			t.Errorf("%v pas pris pour Cursor", d)
		}
	}
	for _, d := range no {
		if launchedByCursor(d) {
			t.Errorf("%v pris pour Cursor", d)
		}
	}
}

// The PreCompact hook of an older installation still runs until the settings
// are repaired: it says nothing, sends nothing and never fails.
func TestFormerPauseShimDoesNothing(t *testing.T) {
	svc := &trialService{response: map[string]any{"code": 0, "output": "Agora — fiche"}}
	var output, errs bytes.Buffer
	cl := &Claude{machine: machineWithoutAncestry{}}
	code := cl.Run("pause", []byte(realClaudeJSON), []string{"CLAUDE_PID=4242", "HOME=/home/x"}, svc, &output, &errs)
	if code != 0 || len(svc.sentOnes) != 0 || output.Len() != 0 || errs.Len() != 0 {
		t.Fatalf("code %d, envoyés %d, sortie %q, erreurs %q", code, len(svc.sentOnes), output.String(), errs.String())
	}
}
