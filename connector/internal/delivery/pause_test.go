package delivery

// The automatic lifting of a compact pause — the pause is set (PreCompact),
// the session is monitored, and a transition of the turn state after the
// setting (a turn runs or ends) lifts it by a new declaration without pause.

import (
	"agora/connector/internal/v3fake"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"agora/connector/internal/api"
	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

// fakeTurnTool: a tool that says the turn state of its sessions
// (contract.ReadsTurnState), at the test's command.
type fakeTurnTool struct {
	*fakeTool
	mu           sync.Mutex
	currentState string // "busy", "idle" or "": unknown
}

func (o *fakeTurnTool) ReadTurnState(*contract.LocalSession) (bool, bool, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.currentState == "" {
		return false, false, nil
	}
	return o.currentState == "busy", true, nil
}

func (o *fakeTurnTool) ReadTurnStateCondition(*contract.LocalSession) string { return "" }

func (o *fakeTurnTool) setState(e string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.currentState = e
}

// welcomePause: a welcome with its tool that says the turn state, and the
// call recorded; returns the welcome and the log of declarations.
func welcomePause(t *testing.T, tool contract.Tool) (*Welcome, *[][]any) {
	t.Helper()
	var journal [][]any
	a := NewWelcome(v3fake.TimedCall(t, func(m, ch string, body any, _ time.Duration, _ int64) (any, error) {
		if m == "POST" && ch == "/v2/sessions" {
			journal = append(journal, []any{m, ch, body})
			return pyjson.O("session_id", 61, "code", "dalor", "identity", pyjson.O("machine", "sentinel",
				"repo", "sentinel-control", "agent_type", "claude-code", "handle", "sentinel-control-claude",
				"name", "sentinel-control-claude"), "wake_mode", "poussee"), nil
		}
		if m == "GET" {
			return pyjson.O("text", "FICHE\n"), nil
		}
		t.Fatalf("appel inattendu %s %s", m, ch)
		return nil, nil
	}), fakeMachine{parents: map[int]int{999: 4242}}, nil)
	a.Tools = []contract.Tool{tool}
	a.Root = func(string) string { return "/home/alice/sentinel-control" }
	return a, &journal
}

func pauseSignal() map[string]any {
	return map[string]any{"outil": "claude-code", "cle": "8b0c-1", "pid": 4242,
		"cwd": "/home/alice/sentinel-control", "mode": "bypassPermissions", "source": "startup",
		"socket": "/tmp/s.sock", "jeton": "j", "role": "pilote", "shell": "/bin/bash"}
}

// declarationLines: the declarations with pause (the setting), then without
// pause (the lifting) — in log order.
func declarationLines(j *[][]any) (with, without int) {
	for _, x := range *j {
		body := pyjson.Obj(x[2])
		if pyjson.Truthy(body.Get("push_paused")) {
			with++
		} else {
			without++
		}
	}
	return with, without
}

func setPause(t *testing.T, a *Welcome) {
	t.Helper()
	r := a.Pause(pauseSignal(), 999, true)
	if r == nil {
		t.Fatal("pause : réponse nulle")
	}
	if code, _ := pyjson.Int(r.Get("code")); code != 0 {
		t.Fatalf("pause refusée : %s", pyjson.Dumps(r, -1))
	}
}

// TestCompactPauseLiftedAtFirstTurn: the pause set during a compact (busy),
// the compact over (idle), the monitoring lifts — new declaration without
// pause, and the session leaves monitoring.
func TestCompactPauseLiftedAtFirstTurn(t *testing.T) {
	tool := &fakeTurnTool{fakeTool: &fakeTool{name: "claude-code"}, currentState: "busy"}
	a, j := welcomePause(t, tool)
	setPause(t, a)
	if with, without := declarationLines(j); with != 1 || without != 0 {
		t.Fatalf("après la pose : %d avec pause, %d sans", with, without)
	}
	tool.setState("idle")
	a.Monitor() // the compact is over: the lifting leaves at once
	if with, without := declarationLines(j); with != 1 || without != 1 {
		t.Fatalf("après le compact : %d avec pause, %d sans (la levée attendue : 1)", with, without)
	}
	a.mu.Lock()
	n := len(a.suspensions)
	a.mu.Unlock()
	if n != 0 {
		t.Fatalf("la suspension levée reste (%d)", n)
	}
}

// TestCompactPauseWithoutTransition: without a transition of the turn state,
// the suspension holds (the compact is still going, or the tool says
// nothing).
func TestCompactPauseWithoutTransition(t *testing.T) {
	tool := &fakeTurnTool{fakeTool: &fakeTool{name: "claude-code"}, currentState: "busy"}
	a, j := welcomePause(t, tool)
	setPause(t, a)
	a.Monitor() // still busy: nothing
	tool.setState("")
	a.Monitor() // unknown: nothing
	if with, without := declarationLines(j); with != 1 || without != 0 {
		t.Fatalf("sans transition : %d avec pause, %d sans (rien attendu)", with, without)
	}
	a.mu.Lock()
	n := len(a.suspensions)
	a.mu.Unlock()
	if n != 1 {
		t.Fatalf("la suspension ne tient pas (%d)", n)
	}
}

// TestCompactPauseFirstPollAfterResume: without a reading at the
// setting (unknown state), the first reading becomes the reference — lifting
// waits for the next transition, it does not follow the first state that
// comes.
func TestCompactPauseFirstPollAfterResume(t *testing.T) {
	tool := &fakeTurnTool{fakeTool: &fakeTool{name: "claude-code"}}
	a, j := welcomePause(t, tool)
	setPause(t, a) // unknown state at the setting
	tool.setState("busy")
	a.Monitor() // first reading: the reference, not the lifting
	if with, without := declarationLines(j); with != 1 || without != 0 {
		t.Fatalf("premier relevé : %d avec pause, %d sans (rien attendu)", with, without)
	}
	tool.setState("idle") // the turn ends: the lifting leaves
	a.Monitor()
	if with, without := declarationLines(j); with != 1 || without != 1 {
		t.Fatalf("après la transition : %d avec pause, %d sans (la levée attendue : 1)", with, without)
	}
}

// TestCompactPauseStartLifts: a conversation that restarts lifts the
// suspension by its own declaration — no double lifting afterwards.
func TestCompactPauseStartLifts(t *testing.T) {
	tool := &fakeTurnTool{fakeTool: &fakeTool{name: "claude-code"}, currentState: "busy"}
	a, j := welcomePause(t, tool)
	setPause(t, a)
	if r := a.Start(pauseSignal(), 999, true); r == nil {
		t.Fatal("demarrer : réponse nulle")
	}
	if with, without := declarationLines(j); with != 1 || without != 1 {
		t.Fatalf("après démarrage : %d avec pause, %d sans (sa déclaration : 1)", with, without)
	}
	tool.setState("idle")
	a.Monitor() // nothing left to lift
	if with, without := declarationLines(j); with != 1 || without != 1 {
		t.Fatalf("surveillance après démarrage : %d avec pause, %d sans (rien attendu)", with, without)
	}
}

// TestCompactPausePersists: the state of the suspensions survives a restart
// of the connector — the successor reads the reference again, and lifts at
// its transition.
func TestCompactPausePersists(t *testing.T) {
	tool := &fakeTurnTool{fakeTool: &fakeTool{name: "claude-code"}, currentState: "busy"}
	a, _ := welcomePause(t, tool)
	file := filepath.Join(t.TempDir(), "suspensions.json")
	a.SuspensionsFile = file
	setPause(t, a)
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("état non écrit : %v", err)
	}
	var readOnes []writtenSuspension
	if json.Unmarshal(b, &readOnes) != nil || len(readOnes) != 1 || readOnes[0].Key != "8b0c-1" || readOnes[0].View != "busy" {
		t.Fatalf("état illisible : %s", b)
	}
	// The connector restarts; the compact ends during the stop.
	a2, j2 := welcomePause(t, tool)
	a2.SuspensionsFile = file
	a2.ResumeSuspensions()
	tool.setState("idle")
	a2.Monitor() // the reference read (busy) differs from the observed: the lifting
	if with, without := declarationLines(j2); with != 0 || without != 1 {
		t.Fatalf("levée après reprise : %d avec pause, %d sans (attendu : 0, 1)", with, without)
	}
}

// TestCompactPauseLiftRetried: an Agora breakdown at the time of lifting
// does not consume the transition — the suspension holds, the lifting leaves
// at the next step.
func TestCompactPauseLiftRetried(t *testing.T) {
	tool := &fakeTurnTool{fakeTool: &fakeTool{name: "claude-code"}, currentState: "busy"}
	var journal [][]any
	outage := true
	a := NewWelcome(v3fake.TimedCall(t, func(m, ch string, body any, _ time.Duration, _ int64) (any, error) {
		if m == "POST" && ch == "/v2/sessions" {
			if !pyjson.Truthy(pyjson.Obj(body).Get("push_paused")) && outage {
				return nil, api.NewRefusal(503, map[string]any{"error": "bof"})
			}
			journal = append(journal, []any{m, ch, body})
			return pyjson.O("session_id", 61, "code", "dalor", "identity", pyjson.O("machine", "sentinel",
				"repo", "sentinel-control", "agent_type", "claude-code", "handle", "sentinel-control-claude",
				"name", "sentinel-control-claude"), "wake_mode", "poussee"), nil
		}
		if m == "GET" {
			return pyjson.O("text", "FICHE\n"), nil
		}
		t.Fatalf("appel inattendu %s %s", m, ch)
		return nil, nil
	}), fakeMachine{parents: map[int]int{999: 4242}}, nil)
	a.Tools = []contract.Tool{tool}
	a.Root = func(string) string { return "/home/alice/sentinel-control" }
	j := &journal
	setPause(t, a)
	tool.setState("idle")
	a.Monitor() // Agora down: nothing leaves, nothing is lost
	if with, without := declarationLines(j); with != 1 || without != 0 {
		t.Fatalf("pendant la panne : %d avec pause, %d sans (rien attendu)", with, without)
	}
	a.mu.Lock()
	n := len(a.suspensions)
	a.mu.Unlock()
	if n != 1 {
		t.Fatalf("la suspension ne tient pas pendant la panne (%d)", n)
	}
	outage = false
	a.Monitor() // Agora back: the transition still waits for its lifting
	if with, without := declarationLines(j); with != 1 || without != 1 {
		t.Fatalf("après le retour d'Agora : %d avec pause, %d sans (la levée attendue : 1)", with, without)
	}
}
