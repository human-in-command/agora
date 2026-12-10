package cursor

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

const agentBin = "/home/clara/.agora/bin/agora"

// agentInTurn: a spawned conversation whose turn runs, its delivery open.
func agentInTurn(t *testing.T) (*Agent, *conversation, *agentDelivery) {
	t.Helper()
	d := t.TempDir()
	a := NewAgent(&fakeMachine{name: "linux"}, nil, nil)
	a.fileState, a.attachments, a.cursorFolder = filepath.Join(d, "etat.json"), filepath.Join(d, "jobs"), d
	a.convs, a.byJob = map[string]*conversation{}, map[string]*conversation{}
	c := &conversation{Key: "cursor-1-1", Job: "cursor-1-1", Conversation: agentKey, Code: "ab2cd", SID: 7,
		Folder: d, awaitsFirst: true, Persisted: &persistedTurn{Messages: []string{"40"}}}
	a.retain(c)
	l := &agentDelivery{tool: a, key: c.Key, sid: 7, next: time.Now().Add(time.Hour)}
	a.deliveries.Keep(c.Key, l)
	t.Cleanup(a.jobs.Wait)
	return a, c, l
}

func TestMessagesEnterBetweenTwoTools(t *testing.T) {
	a, _, l := agentInTurn(t)
	for _, m := range []string{"41", "42"} {
		if err := l.Deliver("[msg "+m+"] clara", map[string]any{"id": m, "fil": "3"}); err != nil {
			t.Fatal(err)
		}
	}
	if e := l.Entered(); len(e) != 0 {
		t.Fatalf("read before any tool: %q", e)
	}
	text := a.betweenTools("cursor-1-1", agentKey)
	if strings.Index(text, "msg 41") < 0 || strings.Index(text, "msg 41") > strings.Index(text, "msg 42") ||
		!strings.HasPrefix(text, batchHeader("ab2cd")) {
		t.Fatalf("slipped text %q", text)
	}
	// the message that started the turn, then the two slipped ones
	if e := strings.Join(l.Entered(), ","); e != "40,41,42" {
		t.Fatalf("entered %q", e)
	}
	if text := a.betweenTools("cursor-1-1", agentKey); text != "" || len(l.Entered()) != 0 {
		t.Fatalf("delivered twice: %q", text)
	}
}

func TestNothingSlippedOutsideTheTurn(t *testing.T) {
	const other = "ffffffff-aaaa-4bbb-8ccc-0123456789ab"
	a, c, l := agentInTurn(t)
	l.Deliver("x", map[string]any{"id": "41"})
	for name, x := range map[string][2]string{
		"another conversation (a subagent)": {"cursor-1-1", other},
		"unknown session":                   {"cursor-9-9", agentKey},
		"unreadable conversation":           {"cursor-1-1", "../x"},
	} {
		if text := a.betweenTools(x[0], x[1]); text != "" {
			t.Errorf("%s: %q", name, text)
		}
	}
	c.awaitsFirst = false // the turn is over: a late hook
	if text := a.betweenTools("cursor-1-1", agentKey); text != "" || len(l.Entered()) != 0 {
		t.Fatalf("late hook: %q", text)
	}
}

func TestAgentShim(t *testing.T) {
	a := &Agent{goos: "linux"}
	input := []byte(`{"conversation_id":"` + agentKey + `","hook_event_name":"postToolUse"}`)
	run := func(svc *fakeService, env ...string) string {
		var output, errs strings.Builder
		if code := a.Run("after-tool", input, env, svc, &output, &errs); code != 0 || errs.Len() != 0 {
			t.Fatalf("code %d, %q", code, errs.String())
		}
		return strings.TrimSpace(output.String())
	}
	svc := &fakeService{response: map[string]any{"messages": "hello"}}
	if out := run(svc, turnKeyVar+"=cursor-1-1"); pyjson.Str(mustObject(t, out).Get("additional_context")) != "hello" {
		t.Fatalf("output %q", out)
	}
	if len(svc.sentOnes) != 1 || svc.commands[0] != contract.SignalCursorShim || svc.sentOnes[0].Key != "cursor-1-1" ||
		svc.sentOnes[0].Source != agentKey {
		t.Fatalf("signal %q %+v", svc.commands, svc.sentOnes)
	}
	// Not a turn of ours, or Agora off: the service is not even asked.
	svc = &fakeService{response: map[string]any{"messages": "hello"}}
	if out := run(svc); out != "{}" {
		t.Fatalf("outside a turn: %q", out)
	}
	if out := run(svc, turnKeyVar+"=cursor-1-1", "AGORA_OFF=1"); out != "{}" || len(svc.commands) != 0 {
		t.Fatalf("off: %q %q", out, svc.commands)
	}
	// Connector out of reach: nothing blocks.
	if out := run(&fakeService{}, turnKeyVar+"=cursor-1-1"); out != "{}" {
		t.Fatalf("unreachable: %q", out)
	}
}

func mustObject(t *testing.T, s string) *pyjson.Object {
	t.Helper()
	v, err := pyjson.Load([]byte(s))
	if err != nil || pyjson.Obj(v) == nil {
		t.Fatalf("%q is not an object (%v)", s, err)
	}
	return pyjson.Obj(v)
}

// The two tools share one file: confirming or removing one leaves the other's
// entries, and the user's, in place.
func TestAgentHookBesideTheIDE(t *testing.T) {
	d, backup := t.TempDir(), t.TempDir()
	ide, agent := CursorFile(d), AgentFile(d)
	ideHooks, agentHooks := CursorHooks(agentBin, "linux"), AgentHooks(agentBin, "linux")
	for range 2 {
		if _, err := ide.InstallHooks(ideHooks, backup); err != nil {
			t.Fatal(err)
		}
		if _, err := agent.InstallHooks(agentHooks, backup); err != nil {
			t.Fatal(err)
		}
	}
	if s := ide.VerifyHooks(ideHooks) + agent.VerifyHooks(agentHooks); s != "" {
		t.Fatal(s)
	}
	if _, err := ide.InstallHooks(nil, backup); err != nil {
		t.Fatal(err)
	}
	if s := agent.VerifyHooks(agentHooks); s != "" {
		t.Fatalf("removing the IDE's hooks took the CLI's: %s", s)
	}
	if s := ide.VerifyHooks(ideHooks); s == "" {
		t.Fatal("the IDE's hooks should be gone")
	}
}
