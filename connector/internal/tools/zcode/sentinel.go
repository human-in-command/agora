package zcode

// The ZCode Protocol client over stdio (v2 after an expert review).
//
// The machine's sentinel talks to the engine (`zcode app-server --stdio --surface
// desktop`) in JSON-RPC, one line per object. This module is the reusable core:
// start the process (environment FILTERED through LaunchEnv, own process group
// through Setsid, error kept in bounded memory), call, receive the events, answer
// the callbacks:
//
//   - `session/requestRuntimePreferences`: the fixed answer of the test bench;
//   - `interaction/requestProviderRuntimeHeaders`: the vault key, RE-READ on each
//     callback — rotation is free; without a key, `headersApplied:false` and the
//     caller decides on the fallback;
//   - everything else: -32601.
//
// REAL form of the events (checked on the real engine, test bench log — v1 read an
// `event` key that does not exist):
//
// 	{"method":"session/event","params":{"type":"turn.completed",
// 	 "payload":{…},"sessionId":…,"turnId":…}}
//
// `type` and `payload` are FLAT in `params`. Events are NEVER lost (unbounded queue
// — a lost end of turn would leave the session "in a turn" forever).

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"time"
)

// Headers: where the execution key comes from (former form). Injected for tests; in
// production, reads the vault (never logged by the caller).
type Headers func() (string, error)

// ProviderAuth: the complete execution authentication of an
// `interaction/requestProviderRuntimeHeaders` callback — the callback params as
// input, the engine's `requestAuth` map as output (strict form: apiKey, apiKeyId,
// accountScope, headers), or an error: it answers headersApplied:false with its
// message, in a few words.
type ProviderAuth func(params map[string]any) (map[string]any, error)

// SentinelConfig: what is needed to start an engine.
type SentinelConfig struct {
	Binary      string
	Folder      string
	Builtin     string       // ZCODE_BUILTIN_PROVIDER_CONFIG_FILE
	Personal    string       // ZCODE_PERSONAL_PROVIDER_CONFIG_FILE
	Headers     Headers      // former form: a key, requestAuth.apiKey
	Auth        ProviderAuth // OAuth and plan key, with params
	Journal     func(string)
	CallTimeout time.Duration // 60 s by default
	// ErrorsFile: relay mode — the engine's standard error is read there from the
	// tail (the relay writes it there), instead of the pipe.
	ErrorsFile string
}

// Event: a `session/event` notification of the engine.
type Event struct {
	Type      string
	SessionID string
	Payload   map[string]any
}

// Client: the conversation with an engine — through pipes (Start) or through the
// detached relay that holds them for it (Plug).
type Client struct {
	cfg   SentinelConfig
	proc  *exec.Cmd
	stdin io.WriteCloser
	mu    sync.Mutex
	muW   sync.Mutex
	calls map[string]chan map[string]any

	// unbounded event queue: nothing is thrown away (from an expert review — a lost end
	// of turn leaves the session "in a turn" forever).
	evMu     sync.Mutex
	evFile   []Event
	evReveil chan struct{}

	errMu     sync.Mutex
	errBounds []byte // the last ~16 KB of the engine's standard error

	pid int // kept at start: with Setsid, the pgid IS the pid

	// relay: true when the engine is reached through the socket of a detached relay;
	// killing cuts the relay (and its engine with it), errFile replaces the error
	// pipe.
	relay   bool
	kill    func()
	errFile string

	done   chan struct{}
	closed bool
}

const errSize = 16 * 1024

// PID: the engine process (to recognize the shell of its sessions by ancestry).
func (c *Client) PID() int { return c.pid }

// Start: starts the engine (filtered environment, own group) and the reading
// loop. The execution key may be absent at start: it is read on each callback of the
// engine, not here.
func Start(cfg SentinelConfig) (*Client, error) {
	if cfg.Binary == "" || cfg.Folder == "" || cfg.Builtin == "" || cfg.Personal == "" {
		return nil, errors.New("sentinel: binary, folder, builtin and home required")
	}
	if cfg.CallTimeout == 0 {
		cfg.CallTimeout = 60 * time.Second
	}
	if cfg.Journal == nil {
		cfg.Journal = func(string) {}
	}
	c := &Client{cfg: cfg, calls: map[string]chan map[string]any{},
		evReveil: make(chan struct{}, 1), done: make(chan struct{})}
	// the embedded app (ZCode.exe, /opt/ZCode/zcode) takes its CLI script as first
	// argument — cliLine.
	argv := cliLine(cfg.Binary, scriptCLI(cfg.Binary), runtime.GOOS)
	var args []string
	args = append(args, argv[1:]...)
	args = append(args, "app-server", "--stdio", "--surface", "desktop")
	c.proc = exec.Command(argv[0], args...)
	c.proc.Dir = cfg.Folder
	c.proc.Env = LaunchEnv(os.Environ(), map[string]string{
		"ZCODE_BUILTIN_PROVIDER_CONFIG_FILE":  cfg.Builtin,
		"ZCODE_PERSONAL_PROVIDER_CONFIG_FILE": cfg.Personal,
	}, "")
	var err error
	if c.stdin, err = c.proc.StdinPipe(); err != nil {
		return nil, err
	}
	output, err := c.proc.StdoutPipe()
	if err != nil {
		return nil, err
	}
	errPipe, err := c.proc.StderrPipe()
	if err != nil {
		return nil, err
	}
	// Own process group: the engine AND its children (MCP, node_repl) stop together;
	// never a zombie (from an expert review).
	newGroup(c.proc)
	if err := c.proc.Start(); err != nil {
		return nil, err
	}
	c.pid = c.proc.Process.Pid
	c.kill = c.killGroup
	// Wait closes the pipes: it is only started once the reads are done, otherwise the
	// last lines (the last event, the 429) are lost (from an expert review). When the
	// engine exits, the GROUP is killed IN ALL CASES — children may survive their
	// parent.
	endOutput, endError := make(chan struct{}), make(chan struct{})
	go func() { c.read(bufio.NewReader(output)); close(endOutput) }()
	go func() { c.keepError(errPipe); close(endError) }()
	c.waitOutput(endOutput, endError)
	return c, nil
}

// waitOutput: at the end of the reads, Wait (if applicable) then the cut of the
// group of the engine started here. In relay mode, NO cut: the socket closes when the
// relay dies (nothing to cut) or when another connector takes it (evicted) — and
// cutting then would kill the engine the new one has just re-adopted. On Windows,
// the restart of an update starts the new version BEFORE the old one exits: the old
// one, evicted, cut the relay (found in acceptance testing). Only Close, a
// deliberate action, cuts a relay.
func (c *Client) waitOutput(endOutput, endError chan struct{}) {
	go func() {
		<-endOutput
		<-endError
		if c.proc != nil {
			_ = c.proc.Wait()
		}
		if c.kill != nil && !c.relay {
			c.kill()
		}
		close(c.done)
	}()
}

// processIdentity: a process designated by its pid AND its start time (the form of
// machine.ProcessStart) — never the pid alone (a pid is reused).
type processIdentity struct {
	PID   int    `json:"pid"`
	Start string `json:"debut"`
}

// relayBanner: the first line the detached relay writes to each client that
// connects — the relay identity (flat) and that of the engine it holds (under
// "moteur"). The connector cross-checks these statements with its registry and the
// machine: triple agreement before adopting.
type relayBanner struct {
	Relay int `json:"relais"`
	processIdentity
	Engine processIdentity `json:"moteur"`
}

// Plug: reach through its socket an engine a detached relay holds for the
// connector — the banner first, then the JSON-RPC stream as is. `couper`: the action
// that stops the relay (and its engine with it), called when the client closes.
func Plug(cfg SentinelConfig, address string, cut func()) (*Client, relayBanner, error) {
	conn, err := net.DialTimeout("unix", address, 5*time.Second)
	if err != nil {
		return nil, relayBanner{}, fmt.Errorf("relais : %w", err)
	}
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		_ = conn.Close()
		return nil, relayBanner{}, err
	}
	l := bufio.NewReader(conn)
	line, err := l.ReadBytes('\n')
	if err != nil {
		_ = conn.Close()
		return nil, relayBanner{}, fmt.Errorf("relay: missing banner: %w", err)
	}
	var b relayBanner
	if json.Unmarshal(line, &b) != nil || b.Relay != 1 {
		_ = conn.Close()
		return nil, relayBanner{}, fmt.Errorf("relay: unreadable banner: %s", line)
	}
	if err := conn.SetReadDeadline(time.Time{}); err != nil {
		_ = conn.Close()
		return nil, relayBanner{}, err
	}
	if cfg.CallTimeout == 0 {
		cfg.CallTimeout = 60 * time.Second
	}
	if cfg.Journal == nil {
		cfg.Journal = func(string) {}
	}
	c := &Client{cfg: cfg, stdin: conn, calls: map[string]chan map[string]any{},
		evReveil: make(chan struct{}, 1), done: make(chan struct{}),
		relay: true, kill: cut, errFile: cfg.ErrorsFile, pid: b.Engine.PID}
	endOutput, endError := make(chan struct{}), make(chan struct{})
	go func() { c.read(l); close(endOutput) }()
	close(endError) // no error pipe in relay mode: the file replaces it
	c.waitOutput(endOutput, endError)
	return c, b, nil
}

// Detached: does this engine live through a relay outside the service group? A turn
// in flight survives a restart of the connector there — the update does not wait for
// it (it re-adopts it).
func (c *Client) Detached() bool { return c.relay }

// killGroup: SIGKILL to the whole group (engine + MCP + node_repl), idempotent.
// With Setsid the pgid IS the pid, kept at start: after Wait the process no longer
// exists (Getpgid would fail), the group may still have children (from an expert
// review).
func (c *Client) killGroup() {
	if c.pid == 0 {
		return
	}
	killGroupOf(c.pid)
	if c.proc.Process != nil {
		_ = c.proc.Process.Kill()
	}
}

// keepError: the engine's standard error, bounded in memory — that is where the
// 429 of the exhausted plan lives (it has to be read).
func (c *Client) keepError(r io.ReadCloser) {
	b := make([]byte, 4096)
	for {
		n, err := r.Read(b)
		if n > 0 {
			c.errMu.Lock()
			c.errBounds = append(c.errBounds, b[:n]...)
			if len(c.errBounds) > errSize {
				c.errBounds = c.errBounds[len(c.errBounds)-errSize:]
			}
			c.errMu.Unlock()
		}
		if err != nil {
			return
		}
	}
}

// LastError: the end of the engine's standard error (bounded). In relay mode,
// it lives in a file the relay keeps bounded — only the tail is read.
func (c *Client) LastError() string {
	if c.errFile != "" {
		return queueFile(c.errFile, errSize)
	}
	c.errMu.Lock()
	defer c.errMu.Unlock()
	return string(c.errBounds)
}

// read: the reading loop — responses, server requests, notifications.
func (c *Client) read(r *bufio.Reader) {
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			c.handle(line)
		}
		if err != nil {
			return
		}
	}
}

func (c *Client) handle(line []byte) {
	var d map[string]any
	if json.Unmarshal(line, &d) != nil {
		return // rendering smudge: ignore
	}
	if _, ok := d["result"]; ok {
		c.resolve(d)
		return
	}
	if _, ok := d["error"]; ok {
		c.resolve(d)
		return
	}
	if d["method"] == nil {
		return
	}
	if id, ok := d["id"].(string); ok && id != "" { // a request FROM the server
		c.reply(id, d)
		return
	}
	if d["method"] == "session/event" {
		p, _ := d["params"].(map[string]any)
		if p == nil {
			return
		}
		ev := Event{SessionID: str(p["sessionId"])}
		// Real form: type and payload FLAT in params. The "event" fallback covers a future
		// variant without breaking the driver.
		if t, ok := p["type"]; ok {
			ev.Type = str(t)
			ev.Payload, _ = p["payload"].(map[string]any)
		} else if e, _ := p["event"].(map[string]any); e != nil {
			ev.Type = str(e["type"])
			ev.Payload = e
		} else {
			return
		}
		if ev.Type == "" {
			return
		}
		c.evMu.Lock()
		c.evFile = append(c.evFile, ev)
		c.evMu.Unlock()
		select {
		case c.evReveil <- struct{}{}:
		default:
		}
	}
}

// Events: the event stream — the internal queue is unbounded, this channel
// catches up with everything without throwing any away.
func (c *Client) Events() <-chan Event {
	output := make(chan Event, 64)
	go func() {
		seen := 0
		for {
			c.evMu.Lock()
			if seen >= len(c.evFile) {
				c.evMu.Unlock()
				select {
				case <-c.evReveil:
					continue
				case <-c.done:
					c.evMu.Lock()
					remaining := append([]Event(nil), c.evFile[seen:]...)
					c.evMu.Unlock()
					for _, ev := range remaining {
						select {
						case output <- ev:
						case <-time.After(5 * time.Second):
						}
					}
					close(output)
					return
				}
			}
			ev := c.evFile[seen]
			seen++
			c.evMu.Unlock()
			select {
			case output <- ev:
			case <-c.done:
				return
			}
		}
	}()
	return output
}

// resolve: deliver a response to the waiting caller.
func (c *Client) resolve(d map[string]any) {
	id, ok := d["id"].(string)
	if !ok {
		return
	}
	c.mu.Lock()
	ch := c.calls[id]
	delete(c.calls, id)
	c.mu.Unlock()
	if ch != nil {
		ch <- d
	}
}

// reply: the engine's callbacks — preferences, execution headers, the rest.
func (c *Client) reply(id string, d map[string]any) {
	method, _ := d["method"].(string)
	switch method {
	case "session/requestRuntimePreferences":
		c.write(map[string]any{"id": id, "result": map[string]any{
			"nativeSearchEnhancementsEnabled":      false,
			"memoryEnabled":                        false,
			"askUserQuestionAutoResolutionEnabled": true,
			"modelContextBudgetStrategy":           "preflight-v1"}})
	case "interaction/requestProviderRuntimeHeaders":
		params, _ := d["params"].(map[string]any)
		if c.cfg.Auth != nil {
			// the OAuth form (exchanged project token) or the plan key — re-read on EACH
			// callback, rotation stays free.
			auth, err := c.cfg.Auth(params)
			if err != nil || len(auth) == 0 {
				c.write(map[string]any{"id": id, "result": map[string]any{
					"headersApplied": false,
					"errorMessage":   "sentinel: authentication unavailable (" + errString(err) + ")"}})
				return
			}
			c.write(map[string]any{"id": id, "result": map[string]any{
				"headersApplied": true,
				"requestAuth":    auth}})
			return
		}
		if c.cfg.Headers == nil {
			c.write(map[string]any{"id": id, "result": map[string]any{
				"headersApplied": false,
				"errorMessage":   "sentinel: key reader not wired"}})
			return
		}
		key, err := c.cfg.Headers() // re-read on EACH callback: free rotation
		if err != nil || key == "" {
			c.write(map[string]any{"id": id, "result": map[string]any{
				"headersApplied": false,
				"errorMessage":   "sentinel: key unavailable (" + errString(err) + ")"}})
			return
		}
		c.write(map[string]any{"id": id, "result": map[string]any{
			"headersApplied": true,
			"requestAuth":    map[string]any{"apiKey": key}}})
	default:
		c.write(map[string]any{"id": id, "error": map[string]any{
			"code": -32601, "message": "sentinel: not implemented"}})
	}
}

// Call: a request to the engine, response expected.
func (c *Client) Call(ctx context.Context, method string, params map[string]any) (map[string]any, error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, errors.New("sentinel: client closed")
	}
	var id string
	for i := 0; ; i++ {
		id = fmt.Sprintf("s%d-%d", time.Now().UnixNano(), i)
		if c.calls[id] == nil {
			break
		}
	}
	ch := make(chan map[string]any, 1)
	c.calls[id] = ch
	c.mu.Unlock()
	body := map[string]any{"id": id, "method": method, "params": params}
	if params == nil {
		body["params"] = map[string]any{}
	}
	if err := c.write(body); err != nil {
		c.mu.Lock()
		delete(c.calls, id)
		c.mu.Unlock()
		return nil, err
	}
	timeout := c.cfg.CallTimeout
	if dl, ok := ctx.Deadline(); ok {
		if rest := time.Until(dl); rest < timeout {
			timeout = rest
		}
	}
	select {
	case resp := <-ch:
		if e, ok := resp["error"].(map[string]any); ok {
			return nil, fmt.Errorf("sentinel: %s → %v", method, e["message"])
		}
		r, _ := resp["result"].(map[string]any)
		return r, nil
	case <-time.After(timeout):
		c.mu.Lock()
		delete(c.calls, id)
		c.mu.Unlock()
		return nil, fmt.Errorf("sentinel: %s timed out after %s", method, timeout)
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.calls, id)
		c.mu.Unlock()
		return nil, ctx.Err()
	case <-c.done:
		return nil, fmt.Errorf("sentinel: engine exited during %s", method)
	}
}

// Alive: does the engine still answer?
func (c *Client) Alive() bool {
	select {
	case <-c.done:
		return false
	default:
		return true
	}
}

// Close: stop of the WHOLE GROUP (the engine and its tools), SIGTERM then SIGKILL
// — never an orphan (from an expert review). In relay mode, closing the connection
// is not enough (the relay would keep the engine for a return): the cut goes to the
// relay, which takes its engine with it.
func (c *Client) Close() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	c.mu.Unlock()
	_ = c.stdin.Close()
	if c.relay {
		if c.kill != nil {
			c.kill()
		}
		select {
		case <-c.done:
		case <-time.After(10 * time.Second): // cut refused: the dead socket will close the reads
		}
		return
	}
	// A child that inherits the pipes prevents the reads from ending (hence Wait, hence
	// fini): the group is killed BEFORE waiting, not only after.
	select {
	case <-c.done: // outputs drained, Wait done, group killed
		return
	case <-time.After(3 * time.Second):
		c.killGroup()
		<-c.done
	}
}

// queueFile: the end of the file, at most max bytes; absent: "".
func queueFile(path string, max int) string {
	if path == "" {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return ""
	}
	off := int64(0)
	if max > 0 && st.Size() > int64(max) {
		off = st.Size() - int64(max)
	}
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		return ""
	}
	b, err := io.ReadAll(io.LimitReader(f, int64(max)+1))
	if err != nil && len(b) == 0 {
		return ""
	}
	return string(b)
}

func (c *Client) write(obj map[string]any) error {
	b, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	c.muW.Lock()
	defer c.muW.Unlock()
	_, err = c.stdin.Write(append(b, '\n'))
	return err
}

func str(v any) string { s, _ := v.(string); return s }

func errString(err error) string {
	if err == nil {
		return "no key"
	}
	return err.Error()
}
