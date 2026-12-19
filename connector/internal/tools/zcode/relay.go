package zcode

// The detached relay of a ZCode engine. The engine (`zcode app-server --stdio`)
// only speaks over pipes — a pipe cannot be reconnected — and it dies from the
// closing of its parent's pipes (the in-place restart of an update) or of the
// service group (systemd, KillMode=control-group). The relay holds the pipes FOR
// ITSELF: it starts the engine as a child, listens on a Unix socket under the
// connector state, and pumps the JSON-RPC line by line both ways. Started in a
// systemd scope (machine.OutsideService), it survives a restart of the connector; the
// resumed connector reconnects to it (Plug) and re-adopts the engine, its
// sessions, and the turn in flight that carries on.
//
// The socket protocol: the first line is an identity BANNER (relay and engine: pid +
// start time), then the engine's JSON-RPC stream, as is. One client at a time: the
// new connector EVICTS the old one (the in-place restart connects before the old one
// is quite dead). The engine→connector lines that arrived without a client are
// buffered and replayed on return — nothing is lost — within tailleTamponRelais:
// beyond it, the relay cleanly cuts its engine (turn lost, logged) rather than
// growing without end (condition from a review).
//
// BOUNDED PATIENCE: without a client for patienceRelais (a rollback of the connector
// that cannot read the registry), the relay shuts down with its engine — no lasting
// orphan. The engine's standard error (the plan's 429) goes to a bounded file that
// the connector reads from the tail (Client.LastError); the relay's own words
// go to a separate log — never mixed with the former.
//
// Entry: `agora __relais-zcode --socket P --erreurs E [--journal J] --
// <engine argv>` (the dispatch of cmd/agora/main.go, limited there to these lines).
// Linux (in a systemd scope) and Windows (detached, without a console:
// startRelay); elsewhere, the previous behaviour holds.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"agora/connector/internal/contract"
)

// setting: a duration (or size) adjustable on the fly — atomic, because tests change
// it while relays are alive.
func setting(d time.Duration) *atomic.Int64 {
	v := new(atomic.Int64)
	v.Store(int64(d))
	return v
}

// The bounds of the relay and of the resume (tests shorten them).
var (
	maxBuffer    = setting(64 << 20)       // the ceiling of the buffer during absence
	maxPatience  = setting(24 * time.Hour) // without a client: shutdown
	patienceStep = setting(30 * time.Second)
	cutTimeout   = setting(3 * time.Second) // SIGTERM→SIGKILL of a relay
)

// The error log kept by the relay: only the last keptErrors bytes (the tail is
// what the connector reads).
const (
	maxErrors  = 256 << 10
	keptErrors = errSize
)

// RelayMain: the relay process, from start to the death of the engine. Only returns
// when the engine is gone (or has been cut).
func RelayMain(m contract.Machine, argv []string) int {
	o, engine, err := readRelayArgs(argv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "zcode relay:", err)
		return 2
	}
	r, err := setRelay(m, o, engine)
	if err != nil {
		fmt.Fprintln(os.Stderr, "zcode relay:", err)
		return 1
	}
	return r.hold()
}

// relayOptions: the relay files, under the connector state.
type relayOptions struct {
	socket, errs, journal string
	// firstLine: a file whose content is written to the engine as soon as it
	// starts (one protocol line: the turn's prompt) — the relay delivers it
	// itself, so a turn started by a connector that dies at once still runs.
	firstLine string
}

// readRelayArgs: --socket, --erreurs, --journal, then "--" and the engine argv
// (never empty).
func readRelayArgs(argv []string) (relayOptions, []string, error) {
	var o relayOptions
	var engine []string
	for i := 0; i < len(argv); i++ {
		switch argv[i] {
		case "--socket", "--erreurs", "--journal", "--first-line":
			if i+1 >= len(argv) {
				return o, nil, errors.New(argv[i] + ": missing path")
			}
			i++
			switch argv[i-1] {
			case "--socket":
				o.socket = argv[i]
			case "--erreurs":
				o.errs = argv[i]
			case "--journal":
				o.journal = argv[i]
			case "--first-line":
				o.firstLine = argv[i]
			}
		case "--":
			engine = argv[i+1:]
			i = len(argv)
		default:
			return o, nil, errors.New("unknown argument: " + argv[i])
		}
	}
	if o.socket == "" || o.errs == "" || len(engine) == 0 {
		return o, nil, errors.New(`requires --socket, --erreurs and engine argv after "--"`)
	}
	if o.journal == "" {
		o.journal = strings.TrimSuffix(o.errs, ".err") + ".relais.log"
	}
	return o, engine, nil
}

// relay: the state of the relay in flight.
type relay struct {
	m      contract.Machine
	o      relayOptions
	engine []string

	proc  *exec.Cmd
	stdin io.WriteCloser
	pid   int
	start string

	ln      net.Listener
	signals chan os.Signal
	exited  chan struct{} // closed when reading the engine output ends

	mu         sync.Mutex
	buffer     []byte   // the undelivered lines (no client when they arrived)
	client     net.Conn // the current client (the new one evicts the old one)
	lastClient time.Time

	muE       sync.Mutex // writes to the engine, one at a time
	muJournal sync.Mutex
}

// setRelay: the socket, the files, the engine started.
func setRelay(m contract.Machine, o relayOptions, engine []string) (*relay, error) {
	if err := os.MkdirAll(filepath.Dir(o.socket), 0o700); err != nil {
		return nil, err
	}
	_ = os.Remove(o.socket) // the socket of a dead relay bothers nobody
	ln, err := net.Listen("unix", o.socket)
	if err != nil {
		return nil, err
	}
	if !m.ACLProtection() { // on Windows, the ACL inherited from the directory (like odea.sock)
		if err := os.Chmod(o.socket, 0o600); err != nil {
			_ = ln.Close()
			return nil, err
		}
	}
	errF, err := os.OpenFile(o.errs, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		_ = ln.Close()
		return nil, err
	}
	r := &relay{m: m, o: o, engine: engine, lastClient: time.Now()}
	cmd := exec.Command(engine[0], engine[1:]...)
	newGroup(cmd)
	cmd.Env = os.Environ()
	cmd.Stderr = &boundedWriter{f: errF}
	if r.stdin, err = cmd.StdinPipe(); err != nil {
		_ = ln.Close()
		return nil, err
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		_ = ln.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = ln.Close()
		return nil, err
	}
	r.proc, r.pid, r.ln = cmd, cmd.Process.Pid, ln
	if o.firstLine != "" {
		r.writeFirstLine(o.firstLine)
	}
	r.start, _ = m.ProcessStart(r.pid)
	if r.start == "" {
		r.noteDown("unreadable engine start time (pid %d): adoption will treat it as dead", r.pid)
	}
	r.signals = make(chan os.Signal, 1)
	signal.Notify(r.signals, syscall.SIGTERM, os.Interrupt)
	r.exited = make(chan struct{})
	go func() { // the engine output: delivered, buffered, then "sorti"
		r.pump(output)
		close(r.exited)
	}()
	go func() { _ = cmd.Wait() }() // reap: no zombie
	go func() {                    // the socket: one client at a time, the new one evicts the old one
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go r.serve(conn)
		}
	}()
	return r, nil
}

// writeFirstLine: the engine's first protocol line, from its file (one line,
// newline added when missing). A failure is logged: the engine then idles and the
// connector, which sees no event, ends the turn.
func (r *relay) writeFirstLine(path string) {
	b, err := os.ReadFile(path)
	if err != nil {
		r.noteDown("first line unreadable (%v)", err)
		return
	}
	if len(b) == 0 || b[len(b)-1] != '\n' {
		b = append(b, '\n')
	}
	r.muE.Lock()
	defer r.muE.Unlock()
	if _, err := r.stdin.Write(b); err != nil {
		r.noteDown("first line not written (%v)", err)
	}
}

// hold: the main loop — until the engine exits, a signal arrives, patience runs out
// or the buffer overflows (the pumper has then already cut the engine; exiting here
// follows it).
func (r *relay) hold() int {
	tick := time.NewTicker(time.Duration(patienceStep.Load()))
	defer tick.Stop()
	for {
		select {
		case <-r.exited:
			r.noteDown("engine exited (pid %d): relay shutting down", r.pid)
			r.closeSocket()
			return 0
		case s := <-r.signals:
			r.noteDown("signal %s: stopping engine (pid %d)", s, r.pid)
			r.cutEngine()
			r.closeSocket()
			return 0
		case <-tick.C:
			r.mu.Lock()
			last := r.lastClient
			r.mu.Unlock()
			if patience := time.Duration(maxPatience.Load()); time.Since(last) > patience {
				r.noteDown("no connector for %s: shutting down (timeout reached)", patience)
				r.cutEngine()
				r.closeSocket()
				return 0
			}
		}
	}
}

// closeSocket: the socket and its file go together.
func (r *relay) closeSocket() {
	if r.ln != nil {
		_ = r.ln.Close()
	}
	_ = os.Remove(r.o.socket)
}

// cutEngine: like Client.Close — the pipe first, the group after (children may
// survive their parent; never an orphan).
func (r *relay) cutEngine() {
	if r.stdin != nil {
		_ = r.stdin.Close()
	}
	if v, _ := r.m.ProcessAlive(r.pid, r.start); !v {
		return
	}
	<-time.After(time.Duration(cutTimeout.Load()))
	if v, _ := r.m.ProcessAlive(r.pid, r.start); v {
		killGroupOf(r.pid)
	}
}

// pump: the engine→connector stream, in chunks — splitting into lines is the
// client's business, the relay delivers the bytes as is. (Line-by-line pumping would
// be bypassed by a stream without newlines: the bound would see nothing before the
// end of the stream.)
func (r *relay) pump(f io.Reader) {
	b := make([]byte, 32*1024)
	for {
		n, err := f.Read(b)
		if n > 0 {
			if !r.deliver(b[:n]) {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// deliver: a chunk from the engine to its recipient. Client connected: delivered
// directly; without a client (or write lost): buffered for the return, within the
// limit. False: the buffer overflowed, the engine was cut — pumping stops.
func (r *relay) deliver(chunk []byte) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.client != nil {
		if _, err := r.client.Write(chunk); err == nil {
			return true
		}
		_ = r.client.Close()
		r.client = nil // the chunk stays, buffered for the next one
	}
	if int64(len(r.buffer))+int64(len(chunk)) > maxBuffer.Load() {
		r.noteDown("buffer full (%d B without connector): stopping engine — turn lost",
			len(r.buffer)+len(chunk))
		go r.cutEngine()
		return false
	}
	r.buffer = append(r.buffer, chunk...)
	return true
}

// serve: a client that connects — banner, buffer replayed, then its lines go to the
// engine until it leaves or is evicted.
func (r *relay) serve(conn net.Conn) {
	b, _ := json.Marshal(relayBanner{Relay: 1,
		processIdentity: selfIdentity(r.m),
		Engine:          processIdentity{PID: r.pid, Start: r.start}})
	r.mu.Lock()
	old := r.client
	_, err := conn.Write(append(b, '\n'))
	if err == nil && len(r.buffer) > 0 {
		_, err = conn.Write(r.buffer)
	}
	if err != nil {
		_ = conn.Close()
		r.mu.Unlock()
		return
	}
	r.buffer = nil
	r.client = conn
	r.lastClient = time.Now()
	r.mu.Unlock()
	if old != nil {
		_ = old.Close() // evicted: the new one holds the place
	}
	buf := make([]byte, 32*1024)
	for {
		n, err := conn.Read(buf)
		if n > 0 {
			r.muE.Lock()
			_, werr := r.stdin.Write(buf[:n])
			r.muE.Unlock()
			if werr != nil {
				_ = conn.Close()
				return
			}
		}
		if err != nil {
			_ = conn.Close()
			r.mu.Lock()
			if r.client == conn {
				r.client = nil
			}
			r.mu.Unlock()
			return
		}
	}
}

// selfIdentity: the identity of the relay itself.
func selfIdentity(m contract.Machine) processIdentity {
	d, _ := m.ProcessStart(os.Getpid())
	return processIdentity{PID: os.Getpid(), Start: d}
}

// noteDown: a line in the relay log (separate file, timestamped). muJournal is a leaf —
// calling noter with r.mu held cannot interlock anything.
func (r *relay) noteDown(format string, a ...any) {
	l := time.Now().Format("2006-01-02 15:04:05") + " " + fmt.Sprintf(format, a...)
	r.muJournal.Lock()
	defer r.muJournal.Unlock()
	if f, err := os.OpenFile(r.o.journal, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
		_, _ = io.WriteString(f, l+"\n")
		_ = f.Close()
	}
}

// boundedWriter: the engine's standard error into a file, bounded — beyond
// maxErrors, only the last keptErrors bytes remain.
type boundedWriter struct {
	f    *os.File
	size int64
}

func (e *boundedWriter) Write(p []byte) (int, error) {
	n, err := e.f.Write(p)
	e.size += int64(n)
	if err == nil && e.size > maxErrors {
		_ = e.shrink() // bounded as well as possible: an error there does not kill the engine
	}
	return n, err
}

// shrink: keep the tail of the file, throw away the head.
func (e *boundedWriter) shrink() error {
	if _, err := e.f.Seek(-keptErrors, io.SeekEnd); err != nil {
		return err
	}
	queue, err := io.ReadAll(io.LimitReader(e.f, keptErrors))
	if err != nil {
		return err
	}
	if err := e.f.Truncate(0); err != nil {
		return err
	}
	if _, err := e.f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	_, err = e.f.Write(queue)
	e.size = int64(len(queue))
	return err
}

// shortHash: a short file name for a directory — the address of a Unix socket holds
// in ~108 characters and the connector state may live deep; a piece of sha256 is
// enough and does not collide in practice (the registry states the directory in
// clear).
func shortHash(folder string) string {
	s := sha256.Sum256([]byte(folder))
	return hex.EncodeToString(s[:])[:16]
}
