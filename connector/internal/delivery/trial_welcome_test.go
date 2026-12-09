package delivery

import (
	"testing"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/v3fake"
)

// trialWelcome: a welcome with its tool and the call recorded; returns the
// welcome and the log of declarations.
func trialWelcome(t *testing.T, tool contract.Tool) (*Welcome, *[][]any) {
	t.Helper()
	var journal [][]any
	a := NewWelcome(v3fake.TimedCall(t, func(m, ch string, body any, _ time.Duration, _ int64) (any, error) {
		if m == "POST" && ch == "/v2/sessions" {
			journal = append(journal, []any{m, ch, body})
			return pyjson.O("session_id", 61, "code", "dalor", "identity", pyjson.O("machine", "sentinel",
				"repo", "ops-control", "agent_type", "claude-code", "handle", "ops-control-claude",
				"name", "ops-control-claude"), "wake_mode", "poussee"), nil
		}
		if m == "GET" {
			return pyjson.O("text", "FICHE\n"), nil
		}
		t.Fatalf("appel inattendu %s %s", m, ch)
		return nil, nil
	}), fakeMachine{parents: map[int]int{999: 4242}}, nil)
	a.Tools = []contract.Tool{tool}
	a.Root = func(string) string { return "/home/alice/ops-control" }
	return a, &journal
}

func startSignal() map[string]any {
	return map[string]any{"outil": "claude-code", "cle": "8b0c-1", "pid": 4242,
		"cwd": "/home/alice/ops-control", "mode": "bypassPermissions", "source": "startup",
		"socket": "/tmp/s.sock", "jeton": "j", "role": "pilote", "shell": "/bin/bash"}
}
