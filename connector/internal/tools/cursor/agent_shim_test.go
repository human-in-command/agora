package cursor

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/tools/turnspine"
)

const agentBin = "/home/emma/.odea/bin/odea"

// agentInTurn: a spawned conversation whose turn runs, its delivery open.
func agentInTurn(t *testing.T) (*Agent, *conversation, *turnspine.Queue[*conversation]) {
	t.Helper()
	d := t.TempDir()
	a := NewAgent(&fakeMachine{name: "linux"}, nil, nil)
	a.FileState, a.attachments, a.cursorFolder = filepath.Join(d, "etat.json"), filepath.Join(d, "jobs"), d
	a.Convs, a.ByJob = map[string]*conversation{}, map[string]*conversation{}
	c := &conversation{
		Record: turnspine.Record{
			Key: "cursor-1-1", Job: "cursor-1-1", Code: "ab2cd", SID: 7, Folder: d,
			Persisted: &persistedTurn{Messages: []string{"40"}},
		},
		Conversation: agentKey,
	}
	c.SetSpineAwaitsFirst(true)
	turnspine.Retain(&a.Core, c)
	l := turnspine.NewQueue(a, c.Key)
	l.SetSID(7)
	a.Queues.Keep(c.Key, l)
	t.Cleanup(a.Jobs.Wait)
	return a, c, l
}

func TestMessagesEnterBetweenTwoTools(t *testing.T) {
	a, _, l := agentInTurn(t)
	for _, m := range []string{"41", "42"} {
		if err := l.Deliver("[msg "+m+"] emma", map[string]any{"id": m, "fil": "3"}); err != nil {
			t.Fatal(err)
		}
	}
	if e := l.Entered(); len(e) != 0 {
		t.Fatalf("read before any tool: %q", e)
	}
	text, hand := a.betweenTools("cursor-1-1", agentKey)
	if strings.Index(text, "msg 41") < 0 || strings.Index(text, "msg 41") > strings.Index(text, "msg 42") ||
		!strings.HasPrefix(text, batchHeader("ab2cd")) {
		t.Fatalf("slipped text %q", text)
	}
	// The message that started the turn is read; the two slipped ones only once
	// the hook confirms them.
	if e := strings.Join(l.Entered(), ","); e != "40" {
		t.Fatalf("entered %q", e)
	}
	a.shimSignal(map[string]any{"key": "cursor-1-1", "source": agentKey, "name": hand}, 0, false)
	if e := strings.Join(l.Entered(), ","); e != "41,42" {
		t.Fatalf("confirmed %q", e)
	}
	if text, _ := a.betweenTools("cursor-1-1", agentKey); text != "" {
		t.Fatalf("delivered twice: %q", text)
	}
}

// The hook never confirms: a batch handed to the turn in flight goes back at
// the head of the queue on the next take, so it is delivered again. The takes
// are direct calls with wait 0 (reclaimable at once) and the queue's timers
// are captured, not fired: no real wait, deterministic.
func TestUnconfirmedMessagesDeliveredAgain(t *testing.T) {
	var tmu sync.Mutex
	var timers []func()
	a, _, l := agentInTurn(t)
	// The queue's timers are captured, not fired: no real wait, deterministic.
	// Injected on this queue alone — no package global is swapped while another
	// test's goroutines may still read it.
	l.SetAfterFunc(func(_ time.Duration, f func()) *time.Timer {
		tmu.Lock()
		timers = append(timers, f)
		tmu.Unlock()
		return nil
	})
	for _, m := range []string{"41", "42"} {
		if err := l.Deliver("[msg "+m+"] emma", map[string]any{"id": m, "fil": "3"}); err != nil {
			t.Fatal(err)
		}
	}
	a.Jobs.Wait() // the pushes requeued everything: the turn is busy by construction
	if p := l.Pending(); p != 2 {
		t.Fatalf("pending %d, want 2", p)
	}
	batch, hand := l.TakeInTurn(0)
	if hand == "" || len(batch) != 2 {
		t.Fatalf("first take: hand=%q batch=%+v, want a hand and the two messages", hand, batch)
	}
	// never confirmed: the next take reclaims the batch, back at the head
	batch2, hand2 := l.TakeInTurn(0)
	if hand2 == hand {
		t.Fatal("the second take handed the same name")
	}
	if len(batch2) != 2 || batch2[0].ID != "41" || batch2[1].ID != "42" {
		t.Fatalf("the unconfirmed batch is delivered again, at the head: %+v", batch2)
	}
	if e := l.Entered(); len(e) != 0 {
		t.Fatalf("entered %q, want nothing (the hook never confirmed)", e)
	}
}

// Before the conversation is known, the first to call may be a cursor-agent
// started by the turn: nothing is delivered nor attached.
func TestUnknownConversationAttachesNothing(t *testing.T) {
	a, c, l := agentInTurn(t)
	c.Conversation = ""
	l.Deliver("x", map[string]any{"id": "41"})
	if text, _ := a.betweenTools("cursor-1-1", agentKey); text != "" || c.Conversation != "" || len(l.Entered()) != 0 {
		t.Fatalf("text %q, conversation %q", text, c.Conversation)
	}
	// Its own sessionStart makes it known.
	var output, errs strings.Builder
	a.Run("start", []byte(cliSessionStart), []string{"ODEA_CURSOR_JOB=cursor-1-1"}, &fakeService{}, &output, &errs)
	if text, _ := a.betweenTools("cursor-1-1", agentKey); !strings.Contains(text, "x") || strings.TrimSpace(output.String()) != "{}" {
		t.Fatalf("text %q, output %q", text, output.String())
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
		if text, _ := a.betweenTools(x[0], x[1]); text != "" {
			t.Errorf("%s: %q", name, text)
		}
	}
	// The turn is over: a late hook. Under the spine lock, as the production
	// writers of awaitsFirst do — an unlocked write races the background
	// push goroutine reading it in PreTurn.
	a.Mu.Lock()
	c.SetSpineAwaitsFirst(false)
	a.Mu.Unlock()
	if text, _ := a.betweenTools("cursor-1-1", agentKey); text != "" || len(l.Entered()) != 0 {
		t.Fatalf("late hook: %q", text)
	}
}

func TestAgentShim(t *testing.T) {
	a := &Agent{Goos: "linux"}
	input := []byte(`{"conversation_id":"` + agentKey + `","hook_event_name":"postToolUse"}`)
	run := func(svc *fakeService, env ...string) string {
		var output, errs strings.Builder
		if code := a.Run("after-tool", input, env, svc, &output, &errs); code != 0 || errs.Len() != 0 {
			t.Fatalf("code %d, %q", code, errs.String())
		}
		return strings.TrimSpace(output.String())
	}
	svc := &fakeService{response: map[string]any{"messages": "hello", "hand": "h1"}}
	if out := run(svc, turnKeyVar+"=cursor-1-1"); pyjson.Str(mustObject(t, out).Get("additional_context")) != "hello" {
		t.Fatalf("output %q", out)
	}
	if len(svc.sentOnes) != 2 || svc.sentOnes[0].Name != "" || svc.sentOnes[1].Name != "h1" || svc.commands[0] != contract.SignalCursorShim || svc.sentOnes[0].Key != "cursor-1-1" ||
		svc.sentOnes[0].Source != agentKey {
		t.Fatalf("signal %q %+v", svc.commands, svc.sentOnes)
	}
	// Not a turn of ours, or Odea off: the service is not even asked.
	svc = &fakeService{response: map[string]any{"messages": "hello"}}
	if out := run(svc); out != "{}" {
		t.Fatalf("outside a turn: %q", out)
	}
	if out := run(svc, turnKeyVar+"=cursor-1-1", "ODEA_OFF=1"); out != "{}" || len(svc.commands) != 0 {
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
