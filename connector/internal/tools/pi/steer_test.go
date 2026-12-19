package pi

import (
	"agora/connector/internal/tools/turnspine"
	"encoding/json"
	"strings"
	"testing"
)

func userEvent(typ, text string) string {
	b, _ := json.Marshal(map[string]any{"type": typ, "message": map[string]any{"role": "user",
		"content": []map[string]string{{"type": "text", "text": text}}}})
	return string(b)
}

func TestCommandLines(t *testing.T) {
	var p map[string]string
	if err := json.Unmarshal([]byte(promptLine("hello\nworld")), &p); err != nil || p["type"] != "prompt" || p["message"] != "hello\nworld" {
		t.Fatalf("prompt: %v %v", p, err)
	}
	if strings.Contains(promptLine("a\nb"), "\n") {
		t.Fatal("a command is one line")
	}
	if err := json.Unmarshal([]byte(steerLine("h1", "x")), &p); err != nil || p["type"] != "steer" || p["id"] != "odea-steer-h1" {
		t.Fatalf("steer: %v %v", p, err)
	}
}

func TestMarkerRoundTrip(t *testing.T) {
	text := turnspine.SteerText("17-3", "[batch]", []string{"191977", "191978"}, []string{"one", "two"})
	got := turnspine.MarkersIn(text)
	if len(got) != 1 || got[0].Hand != "17-3" || strings.Join(got[0].IDs, ",") != "191977,191978" {
		t.Fatalf("markers: %+v", got)
	}
	if got := turnspine.MarkersIn(turnspine.SteerText("h", "[b]", nil, []string{"x"})); len(got) != 1 || len(got[0].IDs) != 0 {
		t.Fatalf("no ids: %+v", got)
	}
}

// A message has entered the conversation only when a USER message of the turn's
// events carries its marker — not when the command was accepted (a response), not
// in an assistant message that quotes it.
func TestEnteredOnlyFromUserMessages(t *testing.T) {
	marker := turnspine.HandMarker("h1", []string{"42"})
	out := strings.Join([]string{
		`{"type":"response","command":"steer","success":true,"data":{"disposition":"queued"},"echo":"` + marker + `"}`,
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"` + marker + `"}]}}`,
	}, "\n")
	if len(enteredIDs(out)) != 0 || len(handsIn(out)) != 0 {
		t.Fatal("accepted or quoted is not entered")
	}
	out += "\n" + userEvent("message_start", marker+"\n\nhi")
	if !enteredIDs(out)["42"] || !handsIn(out)["h1"] {
		t.Fatal("a user message with the marker is entered")
	}
}

func TestSettledLine(t *testing.T) {
	if !settledLine(`{"type":"agent_settled","aborted":false}`) {
		t.Fatal("settled")
	}
	for _, l := range []string{`{"type":"agent_end"}`, `{"type":"message_end","text":"agent_settled"}`, `not json agent_settled`, ``} {
		if settledLine(l) {
			t.Errorf("%q is not settled", l)
		}
	}
}

func TestRPCArgsAndRelayArgv(t *testing.T) {
	a := rpcArgs(Turn{SessionID: "s1", SessionDir: "/d", Model: "p/m", Thinking: "high"})
	joined := strings.Join(a, " ")
	if !strings.Contains(joined, "--mode rpc") || strings.Contains(joined, "json") || !strings.Contains(joined, "--session-id s1") {
		t.Fatalf("rpc args: %s", joined)
	}
	argv := relayArgv("/bin/odea", "/p/x.prompt", []string{"pi", "--mode", "rpc"})
	if !isRelayLaunch(argv) || isRelayLaunch([]string{"pi", "--mode", "json"}) {
		t.Fatal("relay launch detection")
	}
	filled, socket := fillRelayPaths(argv, "/t/odea-pi-1.err")
	if !strings.HasSuffix(socket, ".sock") || len(socket) > 100 {
		t.Fatalf("socket: %s", socket)
	}
	j := strings.Join(filled, " ")
	if strings.Contains(j, "{relay-") || !strings.Contains(j, "--erreurs /t/odea-pi-1.err") || !strings.Contains(j, "--journal /t/odea-pi-1.relais.log") ||
		!strings.Contains(j, "--first-line /p/x.prompt -- pi --mode rpc") {
		t.Fatalf("filled: %s", j)
	}
}

func TestPromptRejectedEndsTheTurn(t *testing.T) {
	for line, want := range map[string]bool{
		`{"id":"odea-prompt","type":"response","command":"prompt","success":false,"error":"no model"}`:              true,
		`{"id":"odea-prompt","type":"response","command":"prompt","success":true,"data":{"disposition":"handled"}}`: true,
		`{"id":"odea-prompt","type":"response","command":"prompt","success":true,"data":{"disposition":"started"}}`: false,
		`{"id":"odea-steer-x","type":"response","command":"steer","success":false}`:                                 false,
		`{"type":"agent_start"}`: false,
	} {
		if got := promptRejected(line); got != want {
			t.Errorf("%s: %v", line, got)
		}
	}
}

func TestWatcherIsWired(t *testing.T) {
	t.Parallel()
	a, _ := newTestAgent(t)
	if a.Watch == nil {
		t.Fatal("the relay watcher must be wired on the shared core")
	}
}

// A steered message not yet seen is persisted with the turn; a restarted connector
// plugging back into the relay holds it as pending and never hands it over again.
func TestSteeredStateSurvivesARestart(t *testing.T) {
	a, srv, turn, q, _ := steerBench(t, "")
	defer func() { srv.hangUp(); <-turn.Finished() }()
	if err := q.Deliver("hello there", map[string]any{"id": "191977"}); err != nil {
		t.Fatal(err)
	}
	srv.next(t)
	a.Mu.Lock()
	ev := a.Convs["pi-1766000000-1"].SpinePersisted()
	var saved map[string][]string
	if ev != nil {
		saved = ev.Steered
	}
	a.Mu.Unlock()
	if len(saved) != 1 {
		t.Fatalf("the steered hand must be persisted before it is confirmed: %+v", saved)
	}
	ids := turn.hands.IDs()
	if !ids["191977"] {
		t.Fatalf("pending ids: %v", ids)
	}
	// Odea delivers it again after a restart: it must not be steered a second time.
	if err := q.Deliver("hello there", map[string]any{"id": "191977"}); err != nil {
		t.Fatal(err)
	}
	if q.Pending() != 0 {
		t.Fatalf("a message already handed over stays out of the queue, pending=%d", q.Pending())
	}
}

// The brief message the launch prompt carries is acknowledged at launch: it is
// a later delivery of it is skipped, never steered into the turn.
func TestLaunchBriefIsNotDeliveredAgain(t *testing.T) {
	a, _, _, q, _ := steerBench(t, "")
	a.acknowledgeBrief("pi-1766000000-1", 197746)
	if err := q.Deliver("the brief", map[string]any{"id": "197746"}); err != nil {
		t.Fatal(err)
	}
	if q.Pending() != 0 {
		t.Fatalf("a redelivered brief is skipped, pending=%d", q.Pending())
	}
}
