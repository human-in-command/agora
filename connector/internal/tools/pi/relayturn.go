package pi

// A Pi turn behind a detached relay: the relay holds Pi's pipes (so the turn
// outlives a restart of the connector), the connector plugs into its Unix
// socket, copies the engine's event lines to the turn's output file — the file
// the shared base folds in, whether the turn is followed live or readopted — and
// hands steering messages to the engine. The turn ends when Pi says
// `agent_settled`: the connector then asks Pi for its orderly shutdown (SIGTERM,
// the relay follows), so nothing stays in memory after the turn.

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"agora/connector/internal/tools/turnspine"
)

// relayBanner: the first line the relay writes on a connection.
type relayBanner struct {
	Relay  int    `json:"relais"`
	PID    int    `json:"pid"`
	Start  string `json:"debut"`
	Engine struct {
		PID   int    `json:"pid"`
		Start string `json:"debut"`
	} `json:"moteur"`
}

// Bounds of the relay start (tests shorten them).
var (
	relaySocketWait = 10 * time.Second
	relaySocketStep = 50 * time.Millisecond
)

// relayTurn: contract turnspine.Turn over a relay.
type relayTurn struct {
	a      *Agent
	banner relayBanner
	socket string
	out    string
	errs   string

	mu      sync.Mutex
	conn    net.Conn
	settled bool
	hands   *turnspine.HandBook // hands sent, not yet seen in the events
	done    chan struct{}
}

func (t *relayTurn) Finished() <-chan struct{} { return t.done }
func (t *relayTurn) Active() bool              { return !turnspine.Done(t) }
func (t *relayTurn) Fingerprint() (int, string, string) {
	return t.banner.PID, t.out, t.errs
}

func (t *relayTurn) Result() (string, error) {
	<-t.done
	b, _ := os.ReadFile(t.out)
	return string(b), nil
}

func (t *relayTurn) Errors() string {
	b, _ := os.ReadFile(t.errs)
	return string(b)
}

// Stop: the relay and its engine, at once (terminate, or a turn that must not go on).
func (t *relayTurn) Stop() error {
	if t.banner.Engine.PID > 0 {
		_ = turnspine.StopPid(t.banner.Engine.PID)
	}
	if t.banner.PID > 0 {
		_ = turnspine.StopPid(t.banner.PID)
	}
	select {
	case <-t.done:
	case <-time.After(5 * time.Second):
	}
	return nil
}

// launchTurnFile: the LaunchFile hook of the shared base. A command carrying
// `--socket` is a relay launch; anything else (Windows, the former mode) runs as a
// plain process on files.
func (a *Agent) launchTurnFile(argv []string, folder string, env []string, output, errs string) (turnspine.Turn, error) {
	if !isRelayLaunch(argv) {
		return turnspine.StartOnFiles(argv, folder, env, output, errs)
	}
	argv, socket := fillRelayPaths(argv, errs)
	if f, err := os.OpenFile(output, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|os.O_APPEND, 0o600); err != nil {
		return nil, err
	} else {
		_ = f.Close()
	}
	_ = os.Remove(socket)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir, cmd.Env = folder, env
	turnspine.Prepare(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go func() { _ = cmd.Wait() }()
	t, err := a.plugTurn(socket, output, errs)
	if err != nil {
		_ = turnspine.StopPid(cmd.Process.Pid)
		return nil, err
	}
	return t, nil
}

// plugTurn: waits for the relay socket, reads its banner and starts pumping.
func (a *Agent) plugTurn(socket, output, errs string) (*relayTurn, error) {
	return a.plugTurnRestoring(socket, output, errs, "", nil)
}

// plugTurnRestoring: plugTurn for a turn found again after a restart, whose
// steered-but-unseen hands (hand → message ids, of conversation `key`) are
// expected back in its events.
func (a *Agent) plugTurnRestoring(socket, output, errs, key string, hands map[string][]string) (*relayTurn, error) {
	if a.dial != nil {
		conn, err := a.dial(socket)
		if err != nil {
			return nil, err
		}
		return a.plugConn(conn, socket, output, errs, key, hands)
	}
	end := time.Now().Add(relaySocketWait)
	for {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		if time.Now().After(end) {
			return nil, errors.New("pi relay socket did not appear")
		}
		time.Sleep(relaySocketStep)
	}
	conn, err := net.DialTimeout("unix", socket, 5*time.Second)
	if err != nil {
		return nil, err
	}
	return a.plugConn(conn, socket, output, errs, key, hands)
}

// plugConn: reads the relay's banner on an open connection and starts pumping.
func (a *Agent) plugConn(conn net.Conn, socket, output, errs, key string, hands map[string][]string) (*relayTurn, error) {
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	r := bufio.NewReaderSize(conn, 1<<20)
	line, err := r.ReadBytes('\n')
	var b relayBanner
	if err != nil || json.Unmarshal(line, &b) != nil || b.Relay != 1 {
		_ = conn.Close()
		return nil, fmt.Errorf("unreadable pi relay banner")
	}
	_ = conn.SetReadDeadline(time.Time{})
	t := &relayTurn{a: a, banner: b, socket: socket, out: output, errs: errs, conn: conn,
		hands: turnspine.NewHandBook(), done: make(chan struct{})}
	t.hands.Restore(key, hands)
	a.registerTurn(t)
	go t.pump(r)
	return t, nil
}

// pump: the engine's lines into the output file, until the relay closes.
func (t *relayTurn) pump(r *bufio.Reader) {
	defer func() {
		t.mu.Lock()
		_ = t.conn.Close()
		t.mu.Unlock()
		turnspine.FinishSteers(&t.a.Core, t.hands, t)
		t.a.forgetTurn(t)
		close(t.done)
	}()
	f, err := os.OpenFile(t.out, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	for {
		line, err := r.ReadString('\n')
		if line != "" {
			_, _ = f.WriteString(line)
			t.seen(strings.TrimRight(line, "\r\n"))
		}
		if err != nil {
			return
		}
	}
}

// seen: one engine line — a hand entering, or the end of the turn.
func (t *relayTurn) seen(line string) {
	if userMessageLine(line) {
		for _, h := range turnspine.MarkersIn(line) {
			turnspine.ConfirmHand(&t.a.Core, t.hands, h.Hand)
		}
	}
	if settledLine(line) || promptRejected(line) {
		t.mu.Lock()
		first := !t.settled
		t.settled = true
		t.mu.Unlock()
		if first && t.banner.Engine.PID > 0 {
			// orderly shutdown (Pi finishes pending work, then exits; the relay follows)
			_ = t.a.shutdownEngine(t.banner.Engine.PID)
		}
	}
}

// send: a command line to the engine; false when the turn no longer takes input.
func (t *relayTurn) send(line string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.settled || t.conn == nil {
		return false
	}
	_ = t.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err := t.conn.Write([]byte(line + "\n"))
	return err == nil
}

func (t *relayTurn) takesInput() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return !t.settled
}

// Send, EnteredIDs, EnteredHands: turnspine.SteerPort over the relay.
func (t *relayTurn) Send(hand, text string) bool { return t.send(steerLine(hand, text)) }

func (t *relayTurn) EnteredIDs() map[string]bool {
	b, _ := os.ReadFile(t.out)
	return enteredIDs(string(b))
}

func (t *relayTurn) EnteredHands() map[string]bool {
	b, _ := os.ReadFile(t.out)
	return handsIn(string(b))
}
