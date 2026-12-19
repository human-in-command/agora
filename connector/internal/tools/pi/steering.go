package pi

// The Agent's side of mid-turn delivery: the open turns, the argv of a turn behind
// a relay, the handing of waiting messages to a running turn, and the re-plugging
// of a turn the previous connector started.

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"agora/connector/internal/tools/turnspine"
)

// relaysTurns: turns go through a detached relay (mid-turn delivery, survival of
// a connector restart) wherever Unix sockets are; Windows keeps `--mode json`
// and the queue.
func (a *Agent) relaysTurns() bool { return a.Goos != "windows" }

// turnArgvAndPrompt: the command of a turn and the prompt file the relay writes
// to the engine itself ("" outside relay mode: the prompt is in the command).
func (a *Agent) turnArgvAndPrompt(goos, bin string, t Turn, unitHint string) ([]string, string, error) {
	argv, err := PiCommand(goos, bin, t) // validation, and the command of the former mode
	if err != nil || !a.relaysTurns() {
		return argv, "", err
	}
	self, err := os.Executable()
	if err != nil || self == "" {
		return argv, "", nil
	}
	root := a.SpineTurnsRoot()
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, "", err
	}
	prompt := filepath.Join(root, safeName(unitHint)+".prompt")
	if err := os.WriteFile(prompt, []byte(promptLine(t.Invite)+"\n"), 0o600); err != nil {
		return nil, "", err
	}
	engine := append([]string{bin}, rpcArgs(t)...)
	return relayArgv(self, prompt, engine), prompt, nil
}

var unsafeRe = regexp.MustCompile(`[^0-9A-Za-z_.-]`)

func safeName(s string) string { return unsafeRe.ReplaceAllString(s, "_") }

// -- the open turns ----------------------------------------------------------------------

func (a *Agent) registerTurn(t *relayTurn) {
	a.tmu.Lock()
	defer a.tmu.Unlock()
	if a.turns == nil {
		a.turns = map[string]*relayTurn{}
	}
	a.turns[t.out] = t
}

func (a *Agent) forgetTurn(t *relayTurn) {
	a.tmu.Lock()
	defer a.tmu.Unlock()
	if a.turns[t.out] == t {
		delete(a.turns, t.out)
	}
}

func (a *Agent) turnByOut(out string) *relayTurn {
	a.tmu.Lock()
	defer a.tmu.Unlock()
	return a.turns[out]
}

// liveTurn: the relay turn in flight of this conversation, if it still takes input.
func (a *Agent) liveTurn(key string) *relayTurn {
	a.Mu.Lock()
	c := a.Convs[key]
	var out string
	if c != nil && !c.SpineTerminated() {
		if ev := c.SpinePersisted(); ev != nil {
			out = ev.Output
		}
	}
	a.Mu.Unlock()
	if out == "" {
		return nil
	}
	if t := a.turnByOut(out); t != nil && t.takesInput() {
		return t
	}
	return nil
}

// -- steering ----------------------------------------------------------------------------

var markerIDRe = regexp.MustCompile(`^[0-9A-Za-z_.-]+$`)

var steerSpec = turnspine.SteerSpec{
	Header:      batchHeader,
	Text:        steerText,
	MarkerID:    markerIDRe,
	ConfirmWait: steerConfirmWait,
}

// SteerWaiting: turnspine.MidTurnSteerer. The waiting messages are handed to the
// running turn (RPC `steer`: before Pi's next model call); they count as received
// only once they show in the turn's events (the shared mechanics: turnspine/steerflow.go).
func (a *Agent) SteerWaiting(key string) bool {
	t := a.liveTurn(key)
	if t == nil {
		return false
	}
	return turnspine.SteerWaiting(&a.Core, key, t, t.hands, steerSpec)
}

// -- re-plugging after a restart of the connector ----------------------------------------

// SpineWatch: turnspine.Watcher. A turn just started records its relay socket
// (persisted with the turn); a turn found again after a restart is plugged back
// into its relay, which replays what the engine said meanwhile.
func (a *Agent) SpineWatch(c *conversation, ev *turnspine.Persisted) {
	if ev == nil || ev.Output == "" || !a.relaysTurns() {
		return
	}
	if t := a.turnByOut(ev.Output); t != nil {
		if ev.Socket != t.socket {
			a.Mu.Lock()
			ev.Socket = t.socket
			a.Mu.Unlock()
			a.Persist()
		}
		return
	}
	if ev.Socket == "" || strings.TrimSpace(ev.Socket) == "" {
		return
	}
	socket, out, errs, key := ev.Socket, ev.Output, ev.Errors, c.SpineKey()
	a.Mu.Lock()
	hands := make(map[string][]string, len(ev.Steered))
	for h, ids := range ev.Steered {
		hands[h] = append([]string(nil), ids...)
	}
	a.Mu.Unlock()
	a.SpineInBackground(func() {
		if _, err := os.Stat(socket); err != nil && a.dial == nil {
			return
		}
		if _, err := a.plugTurnRestoring(socket, out, errs, key, hands); err != nil {
			a.SpineJournal("turn %s: relay not plugged back (%v)", filepath.Base(out), err)
		}
	})
}

// shutdownEngine: Pi's orderly shutdown (tests replace it).
func (a *Agent) shutdownEngine(pid int) error {
	if a.terminate != nil {
		return a.terminate(pid)
	}
	return terminatePid(pid)
}
