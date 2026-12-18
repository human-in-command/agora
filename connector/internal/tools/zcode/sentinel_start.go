package zcode

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"runtime"
	"time"
)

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
		return nil, relayBanner{}, fmt.Errorf("relay: %w", err)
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
