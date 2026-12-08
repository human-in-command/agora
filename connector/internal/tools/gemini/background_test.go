package gemini

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agora/connector/internal/contract"
)

func writeFakeProc(t *testing.T, root string, pid int, comm, state string, ppid, ttyNr int, env map[string]string) {
	t.Helper()
	dir := filepath.Join(root, fmt.Sprint(pid))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	stat := fmt.Sprintf("%d (%s) %s %d %d %d %d 0 0 0\n", pid, comm, state, ppid, pid, pid, ttyNr)
	if err := os.WriteFile(filepath.Join(dir, "stat"), []byte(stat), 0o600); err != nil {
		t.Fatal(err)
	}
	if env != nil {
		var parts []string
		for k, v := range env {
			parts = append(parts, k+"="+v)
		}
		payload := strings.Join(parts, "\x00")
		if payload != "" {
			payload += "\x00"
		}
		if err := os.WriteFile(filepath.Join(dir, "environ"), []byte(payload), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestParseProcStat(t *testing.T) {
	state, ppid, ttyNr, ok := parseProcStat("3628199 (my (worker) 1) S 685075 3628199 3628199 34819 3628199 0\n")
	if !ok || state != "S" || ppid != 685075 || ttyNr != 34819 {
		t.Fatalf("unexpected parseProcStat result: state=%q ppid=%d tty=%d ok=%v", state, ppid, ttyNr, ok)
	}
	if _, _, _, ok := parseProcStat("malformed"); ok {
		t.Fatal("expected parseProcStat to reject malformed line")
	}
}

func TestHasLiveBackgroundChild(t *testing.T) {
	const enginePID = 5000
	const convID = "11111111-2222-3333-4444-555555555555"

	t.Run("ignores MCP servers and standing daemons", func(t *testing.T) {
		root := t.TempDir()
		// MCP server child: no ANTIGRAVITY_* env, no PTY.
		writeFakeProc(t, root, 5001, "python3", "S", enginePID, 0, map[string]string{
			"AGORA_SESSION_CODE": "abcde",
		})
		// Standing daemon run_command (IsDaemon: true).
		writeFakeProc(t, root, 5002, "bash", "S", enginePID, 34818, map[string]string{
			"ANTIGRAVITY_CONVERSATION_ID": convID,
			"ANTIGRAVITY_SOURCE_METADATA": `{"tool":{"conversationId":"` + convID + `","toolCall":{"name":"run_command","argumentsJson":"{\"CommandLine\":\"npm run dev\",\"IsDaemon\":true}"}}}`,
		})
		// Zombie child.
		writeFakeProc(t, root, 5003, "python3", "Z", enginePID, 34819, map[string]string{
			"ANTIGRAVITY_CONVERSATION_ID": convID,
		})
		// Unrelated parent.
		writeFakeProc(t, root, 6001, "python3", "S", 9999, 34820, map[string]string{
			"ANTIGRAVITY_CONVERSATION_ID": convID,
		})
		// Different conversation ID.
		writeFakeProc(t, root, 5004, "python3", "S", enginePID, 34821, map[string]string{
			"ANTIGRAVITY_CONVERSATION_ID": "other-conv",
			"ANTIGRAVITY_SOURCE_METADATA": `{"tool":{"conversationId":"other-conv","toolCall":{"name":"run_command","argumentsJson":"{\"IsDaemon\":false}"}}}`,
		})
		if hasLiveBackgroundChild(root, enginePID, convID, true) {
			t.Fatal("expected false when only MCP servers, daemons, zombies, or foreign tasks exist")
		}
	})

	t.Run("detects live non-daemon run_command child", func(t *testing.T) {
		root := t.TempDir()
		writeFakeProc(t, root, 5001, "python3", "S", enginePID, 0, map[string]string{
			"AGORA_SESSION_CODE": "abcde",
		})
		writeFakeProc(t, root, 5010, "python3", "R", enginePID, 34819, map[string]string{
			"ANTIGRAVITY_CONVERSATION_ID": convID,
			"ANTIGRAVITY_SOURCE_METADATA": `{"tool":{"conversationId":"` + convID + `","toolCall":{"name":"run_command","argumentsJson":"{\"CommandLine\":\"python3 train.py\",\"IsDaemon\":false}"}}}`,
		})
		if !hasLiveBackgroundChild(root, enginePID, convID, false) {
			t.Fatal("expected true for live non-daemon run_command child")
		}
	})

	t.Run("PTY fallback only applies when allowed", func(t *testing.T) {
		root := t.TempDir()
		writeFakeProc(t, root, 5020, "bash", "S", enginePID, 34819, map[string]string{})
		if hasLiveBackgroundChild(root, enginePID, convID, false) {
			t.Fatal("expected false when PTY fallback is disabled and no ANTIGRAVITY env is set")
		}
		if !hasLiveBackgroundChild(root, enginePID, convID, true) {
			t.Fatal("expected true when PTY fallback is enabled for a PTY child")
		}
	})
}

func TestTranscriptBackgroundKind(t *testing.T) {
	cases := []struct {
		name  string
		lines []string
		want  string
	}{
		{
			name: "run_command background task",
			lines: []string{
				`{"step_index":1,"type":"USER_INPUT"}`,
				`{"step_index":2,"type":"PLANNER_RESPONSE","tool_calls":[{"name":"run_command"}]}`,
				`{"step_index":3,"type":"GENERIC","status":"RUNNING"}`,
				`{"step_index":4,"type":"PLANNER_RESPONSE","tool_calls":[]}`,
			},
			want: bgKindCommand,
		},
		{
			name: "schedule timer only",
			lines: []string{
				`{"step_index":1,"type":"USER_INPUT"}`,
				`{"step_index":2,"type":"PLANNER_RESPONSE","tool_calls":[{"name":"update_steps"},{"name":"schedule"}]}`,
				`{"step_index":3,"type":"GENERIC","status":"RUNNING"}`,
				`{"step_index":4,"type":"PLANNER_RESPONSE","tool_calls":[]}`,
			},
			want: bgKindTimer,
		},
		{
			name: "run_command alongside schedule timer",
			lines: []string{
				`{"step_index":1,"type":"USER_INPUT"}`,
				`{"step_index":2,"type":"PLANNER_RESPONSE","tool_calls":[{"name":"run_command"},{"name":"schedule"}]}`,
				`{"step_index":3,"type":"PLANNER_RESPONSE","tool_calls":[]}`,
			},
			want: bgKindCommand,
		},
		{
			name: "invoke_subagent",
			lines: []string{
				`{"step_index":1,"type":"USER_INPUT"}`,
				`{"step_index":2,"type":"PLANNER_RESPONSE","tool_calls":[{"name":"invoke_subagent"}]}`,
				`{"step_index":3,"type":"PLANNER_RESPONSE","tool_calls":[]}`,
			},
			want: bgKindSubagent,
		},
		{
			name: "plain response resets after previous turn",
			lines: []string{
				`{"step_index":1,"type":"PLANNER_RESPONSE","tool_calls":[{"name":"run_command"}]}`,
				`{"step_index":2,"type":"USER_INPUT"}`,
				`{"step_index":3,"type":"PLANNER_RESPONSE","tool_calls":[]}`,
			},
			want: bgKindNone,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := transcriptBackgroundKind(strings.Join(tc.lines, "\n"))
			if got != tc.want {
				t.Fatalf("transcriptBackgroundKind() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestReadActivityBackgroundTaskStates(t *testing.T) {
	const convID = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"

	setup := func(t *testing.T, lines []string, inACPTurn bool, hasChild func(int, string, bool) bool) (*Agent, *conversation, *contract.LocalSession) {
		t.Helper()
		a := trialAgent(t)
		a.hasBackgroundChild = hasChild
		path := a.transcriptPath(convID)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		srv := &memoryACPServer{createdSession: convID}
		eng, err := srv.plug(acpConfig{Key: "job-bg"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(eng.Close)
		c := &conversation{
			Key:           "job-bg",
			Job:           "job-bg",
			Conversation:  convID,
			acp:           eng,
			inACPTurn:     inACPTurn,
			promptIDACP:   42,
			acpStepBefore: 1,
			TurnSince:     "2026-12-07T12:00:00Z",
			TurnEnd:       "2026-12-07T12:01:00Z",
			ACPRelay:      &persistedACPRelay{EnginePID: 12345},
		}
		a.mu.Lock()
		a.convs[c.Key] = c
		a.byJob[c.Job] = c
		a.mu.Unlock()
		return a, c, &contract.LocalSession{Key: c.Key}
	}

	t.Run("live non-daemon background task reports working while steering remains open", func(t *testing.T) {
		live := true
		a, c, loc := setup(t, []string{
			`{"step_index":1,"type":"USER_INPUT","created_at":"2026-12-07T12:00:00Z"}`,
			`{"step_index":2,"type":"PLANNER_RESPONSE","created_at":"2026-12-07T12:00:05Z","tool_calls":[{"name":"run_command"}]}`,
			`{"step_index":3,"type":"GENERIC","status":"RUNNING","created_at":"2026-12-07T12:00:10Z"}`,
			`{"step_index":4,"type":"PLANNER_RESPONSE","created_at":"2026-12-07T12:00:12Z","tool_calls":[]}`,
		}, true, func(pid int, cid string, _ bool) bool {
			return live && pid == 12345 && cid == convID
		})

		if inTurn, ok, err := a.ReadTurnState(loc); err != nil || !ok || inTurn {
			t.Fatalf("ReadTurnState during background task = (%v, %v, %v), want (false, true, nil)", inTurn, ok, err)
		}
		act, ok, err := a.ReadActivity(loc)
		if err != nil || !ok || act.State != contract.ActivityWorking || act.Detail != "background" {
			t.Fatalf("ReadActivity during background task = (%+v, %v, %v), want working/background", act, ok, err)
		}

		// Background task exits and ACP prompt closes: returns to idle immediately.
		live = false
		a.mu.Lock()
		c.inACPTurn = false
		a.mu.Unlock()

		act, ok, err = a.ReadActivity(loc)
		if err != nil || !ok || act.State != contract.ActivityIdle {
			t.Fatalf("ReadActivity after background task exit = (%+v, %v, %v), want idle", act, ok, err)
		}
	})

	t.Run("schedule timer without live child reports idle", func(t *testing.T) {
		a, _, loc := setup(t, []string{
			`{"step_index":1,"type":"USER_INPUT","created_at":"2026-12-07T12:00:00Z"}`,
			`{"step_index":2,"type":"PLANNER_RESPONSE","created_at":"2026-12-07T12:00:05Z","tool_calls":[{"name":"schedule"}]}`,
			`{"step_index":3,"type":"GENERIC","status":"RUNNING","created_at":"2026-12-07T12:00:06Z"}`,
			`{"step_index":4,"type":"PLANNER_RESPONSE","created_at":"2026-12-07T12:00:08Z","tool_calls":[]}`,
		}, true, func(int, string, bool) bool { return false })

		act, ok, err := a.ReadActivity(loc)
		if err != nil || !ok || act.State != contract.ActivityIdle {
			t.Fatalf("ReadActivity during timer wait = (%+v, %v, %v), want idle", act, ok, err)
		}
	})

	t.Run("live non-daemon child outside inACPTurn still reports working", func(t *testing.T) {
		live := true
		a, _, loc := setup(t, []string{
			`{"step_index":1,"type":"PLANNER_RESPONSE","created_at":"2026-12-07T12:01:00Z","tool_calls":[]}`,
		}, false, func(pid int, cid string, allowPTY bool) bool {
			return live && pid == 12345 && cid == convID && !allowPTY
		})

		act, ok, err := a.ReadActivity(loc)
		if err != nil || !ok || act.State != contract.ActivityWorking || act.Detail != "background" {
			t.Fatalf("ReadActivity with live child outside inACPTurn = (%+v, %v, %v), want working/background", act, ok, err)
		}

		live = false
		act, ok, err = a.ReadActivity(loc)
		if err != nil || !ok || act.State != contract.ActivityIdle {
			t.Fatalf("ReadActivity after child exit = (%+v, %v, %v), want idle", act, ok, err)
		}
	})

	t.Run("standing daemon outside inACPTurn reports idle", func(t *testing.T) {
		a, _, loc := setup(t, []string{
			`{"step_index":1,"type":"PLANNER_RESPONSE","created_at":"2026-12-07T12:01:00Z","tool_calls":[]}`,
		}, false, func(int, string, bool) bool { return false })

		act, ok, err := a.ReadActivity(loc)
		if err != nil || !ok || act.State != contract.ActivityIdle {
			t.Fatalf("ReadActivity with standing daemon = (%+v, %v, %v), want idle", act, ok, err)
		}
	})
}
