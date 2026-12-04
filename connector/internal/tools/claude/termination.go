package claude

// (G2): ending a Claude Code session that the connector did not spawn
// (terminal, desktop application, Remote Control, wake-up by claude --resume).
// The process is found in the LOCAL state of the machine: the registry
// ~/.claude/sessions/<pid>.json (written by Claude Code, with the process start
// time), the connector's conversation table and its deliveries. It is only
// stopped once it has been checked that it does carry this session; never on the
// pid alone (machine.Stop).
//
// What the registry pid carries, measured on a Linux server:
//   - desktop application (`entrypoint` claude-desktop): one process
//     `claude --output-format stream-json …` per conversation, child of the
//     application and in ITS group (pgid ≠ pid) — only that process is stopped,
//     the application stays;
//   - Remote Control (`claude rc`, entrypoint sdk-cli): one process
//     `claude --print --sdk-url … --session-id cse_…` per conversation, child of
//     the `claude rc` server and in the launcher's group — only that process is
//     stopped, the server (the "container" of the remote-watch watchdog) stays
//     up;
//   - terminal, `claude --bg`, `claude --resume -p` wake-up: leader of its
//     group — the group is stopped (the session and its tools).

import (
	"fmt"
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
)

// stopTimeout: SIGTERM, then SIGKILL beyond it (like a zcode turn).
const stopTimeout = 5 * time.Second

// Modes: contract.SubCapabilities — `cle` and `pid` for agora/session.terminate,
// when the machine can read the registry (process alive AND same start) and stop
// a process (machine.ShutdownSupported): Linux. macOS (start not ported) and Windows
// (stop not ported): none.
func (c *Claude) Modes(id string, _ any) []string {
	if id != "agora/session.terminate" || !machine.ShutdownSupported() || !c.hasPrimitive() {
		return nil
	}
	if _, err := c.machine.ProcessStart(0); contract.IsNotSupported(err) {
		return nil
	}
	return []string{contract.ModeKey, contract.ModePID}
}

// stop: machine.Stop, replaceable by tests.
func (c *Claude) stop(pid int, start string) (machine.Shutdown, error) {
	if c.stopProc != nil {
		return c.stopProc(pid, start)
	}
	return machine.Stop(c.machine, pid, start, stopTimeout)
}

// endTarget: a registry process to stop.
type endTarget struct {
	pid        int
	start      string
	key        string
	entrypoint string
}

func targetOf(e *pyjson.Object) endTarget {
	pid, _ := pidOf(e.Get("pid"))
	ep, _ := e.Get("entrypoint").(string)
	return endTarget{pid: pid, start: RegistryStart(e), key: pyjson.Str(pyjson.Or(e.Get("sessionId"), "")), entrypoint: ep}
}

// TerminateOutsideLaunch: contract.TerminatesOutsideLaunch.
func (c *Claude) TerminateOutsideLaunch(f contract.EndOutsideLaunch) (*contract.ReportedEnd, error) {
	if !contract.Contains(c.Modes("agora/session.terminate", nil), f.By) {
		return nil, contract.NewRefusal("mode %q not supported on this machine (%s)", f.By, c.machine.Name())
	}
	registry := c.Registry()
	var targets []endTarget
	key := f.SessionKey
	switch f.By {
	case contract.ModeKey:
		if key == "" {
			return nil, contract.NewRefusal("termination by key without session key")
		}
		for _, e := range registry {
			if pyjson.Equal(e.Get("sessionId"), key) {
				targets = append(targets, targetOf(e))
			}
		}
	case contract.ModePID:
		if f.PID <= 1 {
			return nil, contract.NewRefusal("fin par pid sans pid valide")
		}
		for _, e := range registry {
			if !pyjson.Equal(e.Get("pid"), f.PID) {
				continue
			}
			x := targetOf(e)
			switch {
			case key != "" && x.key != key:
				return nil, contract.NewRefusal("process %d holds another session (%s…, expected %s…): nothing stopped",
					f.PID, contract.Prefix(x.key, 8), contract.Prefix(key, 8))
			case key == "" && f.Cwd == "":
				return nil, contract.NewRefusal("neither key nor folder to verify that process %d belongs to this session: nothing stopped", f.PID)
			case key == "":
				folder, _ := e.Get("cwd").(string)
				if folder != f.Cwd {
					return nil, contract.NewRefusal("process %d runs in another folder (%s, expected %s): different session, nothing stopped",
						f.PID, folder, f.Cwd)
				}
			}
			targets = append(targets, x)
			key = x.key
		}
	default:
		return nil, contract.NewRefusal("unknown termination mode: %s", f.By)
	}
	// Does the open delivery of this key serve another Agora session?
	if liv := c.deliveries.ByKey(key); liv != nil && f.SessionID != 0 && liv.SessionID() != 0 && liv.SessionID() != f.SessionID {
		return nil, contract.NewRefusal("key %s… is served for Agora session %d, not %d: nothing stopped",
			contract.Prefix(key, 8), liv.SessionID(), f.SessionID)
	}
	if len(targets) == 0 {
		// No live process: a conversation the connector wakes (claude --resume) leaves
		// the wake-ups; otherwise, unknown.
		if f.By == contract.ModeKey {
			if r := c.launchedByKey(key); r != nil {
				if c.isFinished(r) {
					return &contract.ReportedEnd{Key: key, Detail: "no live process; conversation " +
						contract.Prefix(key, 8) + "… already ended"}, nil
				}
				c.decideEnd(key)
				c.erase(key)
				return &contract.ReportedEnd{Key: key, Detail: "no live process; conversation " +
					contract.Prefix(key, 8) + "… removed from connector wake-ups"}, nil
			}
		}
		who := "key " + contract.Prefix(key, 8) + "…"
		if f.By == contract.ModePID {
			who = fmt.Sprintf("pid %d", f.PID)
		}
		return nil, contract.NewRefusal("session unknown on this machine (%s): no live process in ~/.claude/sessions", who)
	}
	// The end is decided BEFORE the signal: the delivery polling will not take the
	// death for an observed end, and the connector will no longer wake it.
	cancel := c.decideEnd(key)
	var doneSet []string
	for _, x := range targets {
		r, err := c.stop(x.pid, x.start)
		if err != nil {
			if len(doneSet) == 0 {
				cancel()
			}
			if contract.IsNotSupported(err) {
				return nil, contract.NewRefusal("%v", err)
			}
			if _, ok := err.(*contract.Refusal); ok {
				return nil, err
			}
			if _, ok := err.(*contract.Failure); ok {
				return nil, err
			}
			return nil, contract.NewFailure("stopping process %d: %v", x.pid, err)
		}
		doneSet = append(doneSet, fmt.Sprintf("processus %d%s %s", x.pid, origin(x.entrypoint), r))
	}
	c.erase(key)
	c.journal("session %s… terminated outside spawn (%s): %s", contract.Prefix(key, 8), f.By, strings.Join(doneSet, ", "))
	return &contract.ReportedEnd{Key: key, Detail: "stopped: " + strings.Join(doneSet, ", ")}, nil
}

// origin: where the session comes from, according to the registry.
func origin(entrypoint string) string {
	switch entrypoint {
	case "claude-desktop":
		return " (appli de bureau : sa conversation seule)"
	case "sdk-cli":
		return " (Remote Control : sa conversation seule)"
	case "":
		return ""
	}
	return " (" + entrypoint + ")"
}

func (c *Claude) isFinished(r *launchedConversation) bool {
	c.lmu.Lock()
	defer c.lmu.Unlock()
	return r.Terminated
}

// decideEnd: the conversation of this key is ended by Agora — in the
// connector's table if it is there (persisted: no more wake-up), otherwise in
// memory (read by the polling of its delivery). Returns the cancel function, for
// a stop that fails before any signal.
func (c *Claude) decideEnd(key string) func() {
	// (D): the processes that carry the conversation at this end — the ones being
	// stopped; a signal from them is not a resume.
	carried := c.processOf(key)
	c.lmu.Lock()
	defer c.lmu.Unlock()
	if r := c.byKey(key); r != nil {
		before := r.Terminated
		r.Terminated = true
		r.endPIDs = carried
		c.persist()
		return func() {
			c.lmu.Lock()
			defer c.lmu.Unlock()
			r.Terminated = before
			c.persist()
		}
	}
	if c.decidedEnds == nil {
		c.decidedEnds = map[string]bool{}
	}
	before := c.decidedEnds[key]
	c.decidedEnds[key] = true
	return func() {
		c.lmu.Lock()
		defer c.lmu.Unlock()
		if !before {
			delete(c.decidedEnds, key)
		}
	}
}

// endDecided: has the end of this key, outside the table, been decided?
func (c *Claude) endDecided(key string) bool {
	c.lmu.Lock()
	defer c.lmu.Unlock()
	return c.decidedEnds[key]
}
