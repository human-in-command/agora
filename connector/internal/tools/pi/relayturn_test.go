package pi

import (
	"bufio"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/tools/turnspine"
)

// fakeRelay: the relay's end of an in-memory connection — banner first, then the
// engine's lines; what the connector writes comes back on `got`. No socket, no
// process.
type fakeRelay struct {
	conn net.Conn
	got  chan string
}

func newFakeRelay(t *testing.T, a *Agent, replay string) *fakeRelay {
	t.Helper()
	client, server := net.Pipe()
	f := &fakeRelay{conn: server, got: make(chan string, 16)}
	a.dial = func(string) (net.Conn, error) {
		go func() {
			_, _ = server.Write([]byte(`{"relais":1,"pid":111,"debut":"1","moteur":{"pid":222,"debut":"2"}}` + "\n" + replay))
			sc := bufio.NewScanner(server)
			sc.Buffer(make([]byte, 1<<20), 1<<20)
			for sc.Scan() {
				f.got <- sc.Text()
			}
		}()
		return client, nil
	}
	t.Cleanup(func() { _ = server.Close() })
	return f
}

func (f *fakeRelay) send(line string) { _, _ = f.conn.Write([]byte(line + "\n")) }
func (f *fakeRelay) hangUp()          { _ = f.conn.Close() }

func (f *fakeRelay) next(t *testing.T) string {
	t.Helper()
	select {
	case l := <-f.got:
		return l
	case <-time.After(5 * time.Second):
		t.Fatal("nothing written to the relay")
		return ""
	}
}

// eventually: yields until the condition holds (no sleeping, no real wait).
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	end := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(end) {
			t.Fatalf("never: %s", what)
		}
		runtime.Gosched()
	}
}

// steerBench: an agent with one conversation, a turn plugged into a fake relay and
// the conversation's queue open.
func steerBench(t *testing.T, replay string) (*Agent, *fakeRelay, *relayTurn, *turnspine.Queue[*conversation], string) {
	t.Helper()
	a, _ := newTestAgent(t)
	key := "pi-1766000000-1"
	c := testConv(key, "/repo")
	a.retain(c)
	if err := os.MkdirAll(a.TurnsFolder, 0o700); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(a.TurnsFolder, "s.out")
	srv := newFakeRelay(t, a, replay)
	turn, err := a.plugTurn("fake", out, out+".err")
	if err != nil {
		t.Fatal(err)
	}
	c.Persisted = &persistedTurn{PID: 111, Output: out}
	if _, err := turnspine.OpenDelivery(&a.Core, a, &contract.LocalSession{Key: key}, contract.Signal{}); err != nil {
		t.Fatal(err)
	}
	q := a.Queues.ByKey(key).(*turnspine.Queue[*conversation])
	q.SetAfterFunc(func(time.Duration, func()) *time.Timer { return nil })
	a.PrepareTurn = func(string, []turnspine.Entry) (turnspine.TurnPrep[*conversation], int, bool) {
		return turnspine.TurnPrep[*conversation]{}, turnspine.TurnWaiting, false
	}
	a.terminate = func(int) error { return nil }
	return a, srv, turn, q, out
}

// A message posted during a turn is steered into it, and counts as received only
// once a user message of the turn's events carries its marker.
func TestSteerEntersOnlyWhenTheEventsShowIt(t *testing.T) {
	_, srv, turn, q, out := steerBench(t, "")
	if err := q.Deliver("hello there", map[string]any{"id": "191977"}); err != nil {
		t.Fatal(err)
	}
	line := srv.next(t)
	if !strings.Contains(line, `"type":"steer"`) || !strings.Contains(line, "hello there") {
		t.Fatalf("steer command: %s", line)
	}
	if got := q.Entered(); len(got) != 0 {
		t.Fatalf("accepted is not received: %v", got)
	}
	marker := turnspine.MarkersIn(line)
	if len(marker) != 1 || marker[0].IDs[0] != "191977" {
		t.Fatalf("marker: %v", marker)
	}
	srv.send(`{"type":"response","command":"steer","success":true,"data":{"disposition":"queued"}}`)
	srv.send(userEvent("message_start", turnspine.HandMarker(marker[0].Hand, marker[0].IDs)+"\n\nhello there"))
	var entered []string
	eventually(t, "message entered", func() bool { entered = append(entered, q.Entered()...); return len(entered) > 0 })
	if entered[0] != "191977" {
		t.Fatalf("entered: %v", entered)
	}
	srv.send(`{"type":"agent_settled","aborted":false}`)
	srv.hangUp()
	<-turn.Finished()
	b, _ := os.ReadFile(out)
	if !strings.Contains(string(b), "hello there") || !strings.Contains(string(b), "agent_settled") {
		t.Fatalf("output file: %s", b)
	}
}

// The turn ends before the engine showed the message: it goes back to the queue,
// for the next turn.
func TestSteerNotSeenGoesBackToTheQueue(t *testing.T) {
	_, srv, turn, q, _ := steerBench(t, "")
	_ = q.Deliver("late", map[string]any{"id": "7"})
	srv.next(t)
	srv.hangUp()
	<-turn.Finished()
	eventually(t, "message back in the queue", func() bool { return q.Pending() == 1 })
	if got := q.Entered(); len(got) != 0 {
		t.Fatalf("never seen, never entered: %v", got)
	}
}

// Pi said agent_settled: the engine is asked to shut down, and a message arriving
// after that is no longer steered (it waits for the next turn).
func TestSettledShutsTheEngineDownAndStopsSteering(t *testing.T) {
	a, srv, turn, q, _ := steerBench(t, "")
	var mu sync.Mutex
	var terminated []int
	a.terminate = func(pid int) error { mu.Lock(); terminated = append(terminated, pid); mu.Unlock(); return nil }
	srv.send(`{"type":"agent_settled","aborted":false}`)
	eventually(t, "engine shutdown asked", func() bool { mu.Lock(); defer mu.Unlock(); return len(terminated) == 1 })
	mu.Lock()
	if terminated[0] != 222 || turn.takesInput() {
		t.Fatalf("terminated: %v", terminated)
	}
	mu.Unlock()
	_ = q.Deliver("after the end", map[string]any{"id": "8"})
	eventually(t, "message waits for the next turn", func() bool { return q.Pending() == 1 })
	if len(srv.got) != 0 {
		t.Fatal("written after the end of the turn")
	}
	srv.hangUp()
	<-turn.Finished()
}

// A message sent at the moment the turn finishes: the events decide, once the
// turn is over — seen: entered, never delivered again.
func TestSteerSentAtTheEndIsDecidedByTheEvents(t *testing.T) {
	_, srv, turn, q, _ := steerBench(t, "")
	_ = q.Deliver("at the wire", map[string]any{"id": "9"})
	m := turnspine.MarkersIn(srv.next(t))
	srv.send(userEvent("message_end", turnspine.HandMarker(m[0].Hand, m[0].IDs)))
	srv.hangUp() // the connector may not have read the marker line yet
	<-turn.Finished()
	var entered []string
	eventually(t, "entered", func() bool { entered = append(entered, q.Entered()...); return len(entered) > 0 })
	if q.Pending() != 0 {
		t.Fatal("entered messages are not queued again")
	}
}

// A connector restart: the turn found again plugs back into its relay, which
// replays what the engine said meanwhile; the output file gets it.
func TestReplugAfterRestartReadsTheReplay(t *testing.T) {
	a, _ := newTestAgent(t)
	if err := os.MkdirAll(a.TurnsFolder, 0o700); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(a.TurnsFolder, "r.out")
	if err := os.WriteFile(out, []byte(`{"type":"agent_start"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := newFakeRelay(t, a, `{"type":"agent_settled","aborted":false}`+"\n")
	c := testConv("pi-1766000000-2", "/repo")
	a.retain(c)
	a.terminate = func(int) error { return nil }
	a.SpineWatch(c, &persistedTurn{PID: 111, Output: out, Errors: out + ".err", Socket: "fake"})
	eventually(t, "replay in the output file", func() bool {
		b, _ := os.ReadFile(out)
		return strings.Contains(string(b), "agent_settled") && strings.Contains(string(b), "agent_start")
	})
	srv.hangUp()
}

// A message the previous connector steered, delivered again by Odea after the
// restart: the events show it entered, so it is not sent a second time.
func TestRedeliveryAfterRestartIsNotSteeredAgain(t *testing.T) {
	_, srv, turn, q, out := steerBench(t, "")
	seen := userEvent("message_start", turnspine.HandMarker("old-1", []string{"55"})+"\n\nalready there") + "\n"
	if err := os.WriteFile(out, []byte(seen), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = q.Deliver("already there", map[string]any{"id": "55"})
	if len(srv.got) != 0 {
		t.Fatal("sent a second time")
	}
	var entered []string
	eventually(t, "reported entered", func() bool { entered = append(entered, q.Entered()...); return len(entered) > 0 })
	if q.Pending() != 0 {
		t.Fatal("still queued")
	}
	srv.hangUp()
	<-turn.Finished()
}
