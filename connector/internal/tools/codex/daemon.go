package codex

// The Codex daemon client: a persistent WebSocket connection on its Unix socket
// (`$CODEX_HOME/app-server-control/app-server-control.sock`), held by the
// connector alone (never by a hook shim: a hook must stay brief). The daemon
// updates itself (`pid-update-loop`, `daemon update` "may interrupt running
// work"): the connection is remade by itself, with a growing delay (1 s, then up
// to 30 s), and the status cache is emptied on each cut (it is re-read on demand).
// A wait ends at once when Wake is called (the daemon's socket is there and
// someone waits for the client): the delay then starts over from 1 s.
//
// After `initialize` (experimentalApi capability: thread/queue/* only exists with
// it), a probe checks that the methods delivery depends on exist
// (RequiredMethods); if one is missing, or the probe says nothing: the daemon is
// "incomplete", delivery falls back to end of turn only.
//
// The thread/status/changed notifications arrive for all the daemon's threads
// without subscription (measured): they maintain the status cache. No
// subscription (thread/resume) is taken: it would keep the thread loaded and
// prevent the end of a session at rest (SessionEnd after 30 min with no client
// open, hooks documentation).

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// The client's delays.
const (
	connectTimeout = 3 * time.Second
	requestTimeout = 10 * time.Second
	minWait        = 1 * time.Second
	maxWait        = 30 * time.Second
	clientVersion  = "1"
	clientName     = "agora-connecteur"
	maxCacheSize   = 4096
)

// ErrDaemonMissing: no connection to the daemon (socket absent, refusal, cut).
var ErrDaemonMissing = errors.New("Codex daemon unreachable")

// DaemonSocket: the daemon's control socket for `codexHome`.
func DaemonSocket(codexHome string) string {
	return filepath.Join(codexHome, "app-server-control", "app-server-control.sock")
}

type threadState struct {
	status ThreadStatus
	since  time.Time
}

// Daemon: the client. Zero value: unusable, build it with NewDaemon.
type Daemon struct {
	socket  string
	compose func() (net.Conn, error)
	journal func(string)

	// timer: a timer of the given wait, and what stops it, between two tries;
	// tests hold them to drive the loop without waiting.
	timer func(wait time.Duration) (timeout <-chan time.Time, stop func())
	wake  chan struct{} // Wake: one token is enough

	mu          sync.Mutex
	conn        *wsConn
	ready       bool
	complete    bool
	missingOnes []string
	reason      string // why not ready or not complete (one line)
	statuses    map[string]threadState
	waits       map[int64]chan Message
	next        int64
	started     bool
	shutdown    chan struct{}
	listeners   []func(Message)
	junction    func() // on each join (initialize done), in the background
}

// OnJunction: `f` is called, in the background, each time the daemon is joined
// (first connection and reconnections), once initialize is done.
func (d *Daemon) OnJunction(f func()) {
	d.mu.Lock()
	d.junction = f
	d.mu.Unlock()
}

// NewDaemon: the client of the daemon whose socket is `socket`. `journal`: a
// line in the machine log (nil: silent).
func NewDaemon(socket string, journal func(string)) *Daemon {
	d := &Daemon{socket: socket, journal: journal, statuses: map[string]threadState{},
		waits: map[int64]chan Message{}, shutdown: make(chan struct{}), wake: make(chan struct{}, 1),
		reason: "not connected yet"}
	d.compose = func() (net.Conn, error) {
		return net.DialTimeout("unix", d.socket, connectTimeout)
	}
	d.timer = func(wait time.Duration) (<-chan time.Time, func()) {
		t := time.NewTimer(wait)
		return t.C, func() { t.Stop() }
	}
	return d
}

func (d *Daemon) say(m string) {
	if d.journal != nil {
		d.journal("codex : " + m)
	}
}

// Start: starts the connection loop (once).
func (d *Daemon) Start() {
	d.mu.Lock()
	if d.started {
		d.mu.Unlock()
		return
	}
	d.started = true
	d.mu.Unlock()
	go d.loop()
}

// Stop: cuts the connection and the loop.
func (d *Daemon) Stop() {
	d.mu.Lock()
	select {
	case <-d.shutdown:
	default:
		close(d.shutdown)
	}
	c := d.conn
	d.mu.Unlock()
	if c != nil {
		_ = c.Close()
	}
}

func (d *Daemon) stopped() bool {
	select {
	case <-d.shutdown:
		return true
	default:
		return false
	}
}

func (d *Daemon) loop() {
	waiting := minWait
	for !d.stopped() {
		c, err := d.connect()
		if err != nil {
			d.mu.Lock()
			changed := d.reason != err.Error()
			d.reason = err.Error()
			d.mu.Unlock()
			if changed {
				d.say("daemon unreachable (" + err.Error() + ")")
			}
		} else {
			waiting = minWait
			go func() {
				if err := d.initialize(c); err != nil {
					d.mu.Lock()
					d.reason = err.Error()
					d.mu.Unlock()
					d.say("initialization refused (" + err.Error() + ")")
					_ = c.Close()
				}
			}()
			d.read(c) // until the cut
		}
		woken, stopped := d.pause(waiting)
		if stopped {
			return
		}
		// A wake says the daemon is back: the backoff starts over.
		if woken {
			waiting = minWait
		} else if waiting *= 2; waiting > maxWait {
			waiting = maxWait
		}
	}
}

// pause: the wait between two tries. It ends by itself, or at once when the
// client is woken or stopped; the timer is stopped in every case.
func (d *Daemon) pause(wait time.Duration) (woken, stopped bool) {
	timeout, stop := d.timer(wait)
	defer stop()
	select {
	case <-d.shutdown:
		return false, true
	case <-d.wake:
		return true, false
	case <-timeout:
		return false, false
	}
}

// Wake: asks the loop to try again at once, instead of at the end of the wait
// it is in — the daemon's socket is there and someone waits for the client,
// while the backoff may hold it for up to maxWait. Never blocks, and calls
// closer together than one try count for one.
func (d *Daemon) Wake() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// connect: the connection and the WebSocket handshake; initialize and the
// probe follow (initialiser), while `lire` receives their responses.
func (d *Daemon) connect() (*wsConn, error) {
	if _, err := os.Stat(d.socket); err != nil {
		return nil, fmt.Errorf("daemon socket missing (%s): daemon stopped, or Codex started with --no-daemon", d.socket)
	}
	nc, err := d.compose()
	if err != nil {
		return nil, fmt.Errorf("connection to daemon socket refused (%v)", err)
	}
	c, err := openWS(nc, connectTimeout)
	if err != nil {
		nc.Close()
		return nil, err
	}
	d.mu.Lock()
	d.conn = c
	d.statuses = map[string]threadState{}
	d.mu.Unlock()
	return c, nil
}

// initialize: initialize + initialized, then the probe of the methods.
func (d *Daemon) initialize(c *wsConn) error {
	params := map[string]any{
		"clientInfo":   map[string]any{"name": clientName, "title": "Agora", "version": clientVersion},
		"capabilities": map[string]any{"experimentalApi": true},
	}
	if _, err := d.callOn(c, InitializeMethod, params, requestTimeout); err != nil {
		return fmt.Errorf("initialize : %v", err)
	}
	if err := d.notifyOn(c, "initialized", map[string]any{}); err != nil {
		return err
	}
	_, err := d.callOn(c, probeMethod, map[string]any{}, requestTimeout)
	var e *RPCError
	knownOnes := map[string]bool(nil)
	if errors.As(err, &e) {
		knownOnes = ProbeMethods(e)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.ready = true
	switch {
	case knownOnes == nil:
		d.complete, d.missingOnes = false, nil
		d.reason = "daemon does not list its methods (protocol changed?): end-of-turn delivery only"
	default:
		d.missingOnes = MissingOnes(knownOnes)
		d.complete = len(d.missingOnes) == 0
		d.reason = ""
		if !d.complete {
			d.reason = fmt.Sprintf("missing daemon methods: %v: end-of-turn delivery only", d.missingOnes)
		}
	}
	if d.complete {
		d.say("daemon connected (" + d.socket + ")")
	} else {
		d.say(d.reason)
	}
	if f := d.junction; f != nil {
		go f()
	}
	return nil
}

// read: dispatches messages until the cut.
func (d *Daemon) read(c *wsConn) {
	for {
		raw, err := c.Read()
		if err != nil {
			break
		}
		var m Message
		if json.Unmarshal(raw, &m) != nil {
			continue
		}
		d.receive(m)
	}
	_ = c.Close()
	d.mu.Lock()
	if d.conn == c {
		d.conn, d.ready, d.complete = nil, false, false
		d.reason = "daemon connection dropped (daemon update?): reconnecting"
		d.statuses = map[string]threadState{}
	}
	waits := d.waits
	d.waits = map[int64]chan Message{}
	d.mu.Unlock()
	for _, ch := range waits {
		close(ch)
	}
	d.say("connection dropped; reconnecting")
}

func (d *Daemon) receive(m Message) {
	if m.ID != nil && m.Method == "" {
		d.mu.Lock()
		ch := d.waits[*m.ID]
		delete(d.waits, *m.ID)
		d.mu.Unlock()
		if ch != nil {
			ch <- m
		}
		return
	}
	switch m.Method {
	case "thread/status/changed":
		var s StatusChanged
		if json.Unmarshal(m.Params, &s) == nil && s.ThreadID != "" {
			d.setStatus(s.ThreadID, s.Status)
		}
	case "thread/closed":
		var f ThreadClosed
		if json.Unmarshal(m.Params, &f) == nil && f.ThreadID != "" {
			d.setStatus(f.ThreadID, ThreadStatus{Type: NotLoadedStatus})
		}
	}
	d.mu.Lock()
	ec := append([]func(Message){}, d.listeners...)
	d.mu.Unlock()
	for _, f := range ec {
		f(m)
	}
}

func (d *Daemon) setStatus(thread string, s ThreadStatus) {
	d.mu.Lock()
	defer d.mu.Unlock()
	before, ok := d.statuses[thread]
	if ok && before.status.Type == s.Type && sameFlags(before.status.ActiveFlags, s.ActiveFlags) {
		return
	}
	if len(d.statuses) >= maxCacheSize {
		d.statuses = map[string]threadState{}
	}
	d.statuses[thread] = threadState{status: s, since: time.Now()}
}

func sameFlags(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// Listen: a listener of all received messages (tests, context work item);
// called in the reading goroutine: brief, without blocking.
func (d *Daemon) Listen(f func(Message)) {
	d.mu.Lock()
	d.listeners = append(d.listeners, f)
	d.mu.Unlock()
}

func (d *Daemon) notifyOn(c *wsConn, method string, params any) error {
	b, err := json.Marshal(Notification{Method: method, Params: params})
	if err != nil {
		return err
	}
	return c.Send(b)
}

// callOn: a request on `c`, its response (result) or its error.
func (d *Daemon) callOn(c *wsConn, method string, params any, timeout time.Duration) (json.RawMessage, error) {
	d.mu.Lock()
	d.next++
	id := d.next
	ch := make(chan Message, 1)
	d.waits[id] = ch
	d.mu.Unlock()
	b, err := json.Marshal(Request{ID: id, Method: method, Params: params})
	if err == nil {
		err = c.Send(b)
	}
	if err != nil {
		d.mu.Lock()
		delete(d.waits, id)
		d.mu.Unlock()
		return nil, fmt.Errorf("%w (%v)", ErrDaemonMissing, err)
	}
	select {
	case m, ok := <-ch:
		if !ok {
			return nil, fmt.Errorf("%w (connection dropped during %s)", ErrDaemonMissing, method)
		}
		if m.Error != nil {
			return nil, m.Error
		}
		return m.Result, nil
	case <-time.After(timeout):
		d.mu.Lock()
		delete(d.waits, id)
		d.mu.Unlock()
		return nil, fmt.Errorf("%s: no response from daemon within %s", method, timeout)
	}
}

// Do: a request to the ready daemon.
func (d *Daemon) Do(method string, params any, timeout time.Duration) (json.RawMessage, error) {
	d.mu.Lock()
	c, ready := d.conn, d.ready
	d.mu.Unlock()
	if c == nil || !ready {
		return nil, ErrDaemonMissing
	}
	return d.callOn(c, method, params, timeout)
}

// State: (ready, complete, reason). Ready: connected and initialized; complete:
// the delivery methods are all there. Reason: "" if complete.
func (d *Daemon) State() (bool, bool, string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.ready, d.complete, d.reason
}

// KnownStatus: the cached status, without a request.
func (d *Daemon) KnownStatus(thread string) (ThreadStatus, time.Time, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	e, ok := d.statuses[thread]
	return e.status, e.since, ok
}

// Status: the thread's status, read from the cache, otherwise through
// thread/read (then kept: the notifications keep it up to date).
func (d *Daemon) Status(thread string) (ThreadStatus, time.Time, error) {
	if s, since, ok := d.KnownStatus(thread); ok {
		return s, since, nil
	}
	f, err := d.ReadThread(thread)
	if err != nil {
		return ThreadStatus{}, time.Time{}, err
	}
	d.mu.Lock()
	if _, ok := d.statuses[thread]; !ok {
		d.statuses[thread] = threadState{status: f.Status}
	}
	e := d.statuses[thread]
	d.mu.Unlock()
	return e.status, e.since, nil
}

// ReadThread: thread/read (without the turns).
func (d *Daemon) ReadThread(thread string) (*Thread, error) {
	r, err := d.Do(ReadMethod, map[string]any{"threadId": thread}, requestTimeout)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Thread Thread `json:"thread"`
	}
	if err := json.Unmarshal(r, &resp); err != nil {
		return nil, fmt.Errorf("thread/read: unreadable response (%v)", err)
	}
	return &resp.Thread, nil
}

// currentTurn: the id of the thread's turn in progress, "" if there is none.
func (d *Daemon) currentTurn(thread string) (string, error) {
	r, err := d.Do(TurnsListMethod, map[string]any{"threadId": thread, "limit": 1}, requestTimeout)
	if err != nil {
		return "", err
	}
	var resp struct {
		Data []Turn `json:"data"`
	}
	if err := json.Unmarshal(r, &resp); err != nil {
		return "", fmt.Errorf("thread/turns/list: unreadable response (%v)", err)
	}
	if len(resp.Data) > 0 && resp.Data[0].Status == "inProgress" {
		return resp.Data[0].ID, nil
	}
	return "", nil
}

// The two paths of a drop.
const (
	QueueLane = "file"  // thread/queue/add
	SteerLane = "steer" // turn/steer
)

// Deposit: delivers `texte` to thread `fil`, under the client identifier
// `client` (the daemon returns it in the userMessage item, `clientId`). In the
// middle of a turn: turn/steer on the current turn (the message enters at the next
// model request); at rest, or if steering fails (the turn has just ended):
// thread/queue/add (at rest, a turn starts at once; during a turn, the message
// waits for its end). Returns the path taken.
//
// `model`/`effort`: the model and reasoning effort asked at the spawn of the
// thread (its launch record, models.go `spawnModelEffort`); when known, the
// queued turn that follows carries them, so each turn of the session serves
// the spawn's choice — a daemon that refuses them (an older protocol) gets
// the message again without them: the thread's own settings serve the turn.
func (d *Daemon) Deposit(thread, client, text, model, effort string) (string, error) {
	ready, complete, reason := d.State()
	if !ready {
		return "", ErrDaemonMissing
	}
	if !complete {
		return "", fmt.Errorf("%w (%s)", ErrDaemonMissing, reason)
	}
	st, _, err := d.Status(thread)
	if err != nil {
		return "", err
	}
	switch st.Type {
	case NotLoadedStatus:
		return "", fmt.Errorf("thread %s unloaded from daemon (session closed)", thread)
	case ActiveStatus:
		if turn, err := d.currentTurn(thread); err == nil && turn != "" {
			_, err := d.Do(SteerMethod, map[string]any{"threadId": thread, "expectedTurnId": turn,
				"clientUserMessageId": client, "input": inputText(text)}, requestTimeout)
			if err == nil {
				return SteerLane, nil
			}
			if errors.Is(err, ErrDaemonMissing) {
				return "", err
			}
			// the turn ended in the meantime: the queue
		}
	}
	queue := map[string]any{"threadId": thread, "clientUserMessageId": client, "input": inputText(text)}
	if model != "" {
		queue["model"] = model
	}
	if effort != "" {
		queue["effort"] = effort
	}
	_, err = d.Do(QueueAddMethod, queue, requestTimeout)
	if err != nil && (model != "" || effort != "") && !errors.Is(err, ErrDaemonMissing) {
		// The overrides refused: the message still goes, without them.
		_, err = d.Do(QueueAddMethod, map[string]any{"threadId": thread, "clientUserMessageId": client,
			"input": inputText(text)}, requestTimeout)
	}
	if err != nil {
		return "", err
	}
	return QueueLane, nil
}
