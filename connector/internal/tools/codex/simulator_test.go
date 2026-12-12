package codex

// The Codex daemon simulator: a fake daemon which answers like the recorded
// 0.167.2 daemon (testdata/: the real error of the probe, the scenario recorded
// on a real daemon with a local fake model, the real hook inputs; hook-perm.json
// follows the hooks documentation, for lack of a command subject to approval on
// the bench). It stands behind `Daemon.compose`, on an in-memory connection in
// place of the daemon's Unix socket. No network, no binary.
//
// heldTimers stands behind `Daemon.timer`: the waits of the reconnection loop
// elapse only when the test says so.

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"sync"
	"testing"
	"time"
)

// realProbe: the error the real daemon returns to an unknown method.
func realProbe(t *testing.T) *RPCError {
	t.Helper()
	b, err := os.ReadFile("testdata/sonde-0.167.2.json")
	if err != nil {
		t.Fatal(err)
	}
	var m Message
	if err := json.Unmarshal(b, &m); err != nil || m.Error == nil {
		t.Fatalf("sonde illisible : %v", err)
	}
	return m.Error
}

// shortFolder: a temporary directory with a short path (a Unix socket fits in
// 108 bytes).
func shortFolder(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("", "cx")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}

// fakeDaemon: what `Daemon.compose` returns to reach the fake daemon — the
// WebSocket handshake, then initialize and the probe (the real error, which lists
// the methods): a client that connects there is joined and complete.
func fakeDaemon(t *testing.T) func() (net.Conn, error) {
	t.Helper()
	probe := realProbe(t)
	return func() (net.Conn, error) {
		client, server := net.Pipe()
		go serveDaemon(server, probe)
		return client, nil
	}
}

// serveDaemon: one connection of the fake daemon, until the client closes it.
func serveDaemon(c net.Conn, probe *RPCError) {
	defer c.Close()
	r := bufio.NewReader(c)
	req, err := http.ReadRequest(r)
	if err != nil {
		return
	}
	_, _ = fmt.Fprintf(c, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"+
		"Sec-WebSocket-Accept: %s\r\n\r\n", wsKey(req.Header.Get("Sec-WebSocket-Key")))
	w := &wsConn{c: c, r: r}
	for {
		raw, err := w.Read()
		if err != nil {
			return
		}
		var m Message
		if json.Unmarshal(raw, &m) != nil || m.ID == nil {
			continue // a notification gets no answer
		}
		reply := Message{ID: m.ID, Result: json.RawMessage(`{}`)}
		if m.Method == probeMethod {
			reply.Result, reply.Error = nil, probe
		}
		b, _ := json.Marshal(reply)
		if serverFrame(c, b) != nil {
			return
		}
	}
}

// serverFrame: a final text frame, unmasked (server to client).
func serverFrame(c net.Conn, text []byte) error {
	head := []byte{0x80 | opText}
	switch n := len(text); {
	case n < 126:
		head = append(head, byte(n))
	case n < 1<<16:
		head = append(head, 126, byte(n>>8), byte(n))
	default:
		var l [8]byte
		binary.BigEndian.PutUint64(l[:], uint64(n))
		head = append(append(head, 127), l[:]...)
	}
	_, err := c.Write(append(head, text...))
	return err
}

// heldTimer: a wait the loop asked for. `elapse` ends it; the loop may give it
// up first (a wake, a stop).
type heldTimer struct {
	wait    time.Duration
	fire    chan time.Time // closed by elapse
	stopped chan struct{}  // closed when the loop gives this timer up
}

func (tm heldTimer) elapse() { close(tm.fire) }

// givenUp: did the loop leave this wait before it elapsed?
func (tm heldTimer) givenUp() bool {
	select {
	case <-tm.stopped:
		return true
	default:
		return false
	}
}

// heldTimers: `Daemon.timer` for tests. The waits are read in the order the
// loop asks them (`next`); none elapses by itself.
type heldTimers struct{ armed chan heldTimer }

func newHeldTimers() *heldTimers {
	return &heldTimers{armed: make(chan heldTimer, 16)}
}

func (h *heldTimers) timer(wait time.Duration) (<-chan time.Time, func()) {
	tm := heldTimer{wait: wait, fire: make(chan time.Time), stopped: make(chan struct{})}
	h.armed <- tm
	return tm.fire, func() { close(tm.stopped) }
}

// next: the wait the loop is in now.
func (h *heldTimers) next(t *testing.T) heldTimer {
	t.Helper()
	select {
	case tm := <-h.armed:
		return tm
	case <-time.After(5 * time.Second):
		t.Fatal("the reconnection loop asked for no wait")
		return heldTimer{}
	}
}

// onJoined: a channel closed the next time the client is joined (its
// initialization is done); a test waits on it.
func onJoined(d *Daemon) <-chan struct{} {
	joined := make(chan struct{})
	var once sync.Once
	d.OnJunction(func() { once.Do(func() { close(joined) }) })
	return joined
}

// await: the event came, within the safety net.
func await(t *testing.T, event <-chan struct{}) {
	t.Helper()
	select {
	case <-event:
	case <-time.After(5 * time.Second):
		t.Fatal("the client was not joined")
	}
}
