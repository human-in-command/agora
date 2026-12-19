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

// SteerWaiting: turnspine.MidTurnSteerer. The waiting messages are handed to the
// running turn (RPC `steer`: before Pi's next model call); they count as received
// only once they show in the turn's events (relayTurn.confirm).
func (a *Agent) SteerWaiting(key string) bool {
	t := a.liveTurn(key)
	if t == nil {
		return false
	}
	q, ok := a.Queues.ByKey(key).(turnspine.InTurnHandoff)
	if !ok {
		return false
	}
	// A message the turn's recorded events already show (a restart lost its hand,
	// Odea delivers it again): entered, never sent a second time.
	if qq, ok := q.(*turnspine.Queue[*conversation]); ok {
		b, _ := os.ReadFile(t.out)
		if seen := enteredIDs(string(b)); len(seen) > 0 {
			if ids := qq.DropSeen(seen); len(ids) > 0 {
				turnspine.Acknowledge(&a.Core, key, ids)
			}
		}
	}
	// A message already handed to this turn and not yet seen (it enters at the end of
	// the running tool, a restart may have lost the queue's account): never again.
	if qq, ok := q.(*turnspine.Queue[*conversation]); ok {
		if held := t.pendingIDs(); len(held) > 0 {
			qq.DropSeen(held)
		}
	}
	batch, hand := q.TakeInTurn(steerConfirmWait)
	if len(batch) == 0 {
		return true
	}
	a.Mu.Lock()
	name := a.Convs[key].SpineCode()
	if name == "" {
		name = "pi"
	}
	a.Mu.Unlock()
	var ids, texts []string
	for _, e := range batch {
		if e.ID != "" && markerIDRe.MatchString(e.ID) {
			ids = append(ids, e.ID)
		}
		texts = append(texts, e.Text)
	}
	t.mu.Lock()
	t.pending[hand] = &steered{key: key, ids: ids}
	t.mu.Unlock()
	a.recordSteered(key, hand, ids) // persisted before it is sent
	if !t.send(steerLine(hand, steerText(hand, batchHeader(name), ids, texts))) {
		t.mu.Lock()
		delete(t.pending, hand)
		t.mu.Unlock()
		a.recordSteered(key, hand, nil)
		q.ReleaseInTurn(hand)
		return false
	}
	a.SpineJournal("conversation %s: %d message(s) steered into the running turn (hand %s)", key, len(batch), hand)
	return true
}

var markerIDRe = regexp.MustCompile(`^[0-9A-Za-z_.-]+$`)

// confirm: this hand showed in the turn's events — its messages have entered.
func (t *relayTurn) confirm(hand string) {
	t.mu.Lock()
	s := t.pending[hand]
	delete(t.pending, hand)
	t.mu.Unlock()
	if s != nil {
		t.a.handEntered(s, hand)
	}
}

// handEntered: persisted (a restarted connector never delivers them again), then
// the queue's account closed.
func (a *Agent) handEntered(s *steered, hand string) {
	a.recordSteered(s.key, hand, nil)
	turnspine.Acknowledge(&a.Core, s.key, s.ids)
	if q, ok := a.Queues.ByKey(s.key).(turnspine.InTurnHandoff); ok {
		q.ConfirmInTurn(hand)
	}
}

// finishSteers: the turn is over. The recorded events decide for each hand still
// pending — seen: entered; not seen: back in the queue, for the next turn. (The
// events are read before anything is sent again: no duplicate.)
func (t *relayTurn) finishSteers() {
	t.mu.Lock()
	pending := t.pending
	t.pending = map[string]*steered{}
	t.mu.Unlock()
	if len(pending) == 0 {
		return
	}
	b, _ := os.ReadFile(t.out)
	seen := handsIn(string(b))
	for hand, s := range pending {
		if seen[hand] {
			t.a.handEntered(s, hand)
			continue
		}
		t.a.recordSteered(s.key, hand, nil)
		if q, ok := t.a.Queues.ByKey(s.key).(turnspine.InTurnHandoff); ok {
			q.ReleaseInTurn(hand)
		}
	}
}

// pendingIDs: the message ids of the hands sent and not yet seen.
func (t *relayTurn) pendingIDs() map[string]bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := map[string]bool{}
	for _, s := range t.pending {
		for _, id := range s.ids {
			out[id] = true
		}
	}
	return out
}

// recordSteered: the steered-and-unseen state lives in the turn's persisted
// record (ids nil: the hand is settled, out of it).
func (a *Agent) recordSteered(key, hand string, ids []string) {
	a.Mu.Lock()
	c := a.Convs[key]
	var ev *turnspine.Persisted
	if c != nil {
		ev = c.SpinePersisted()
	}
	if ev == nil {
		a.Mu.Unlock()
		return
	}
	if ids == nil {
		if _, ok := ev.Steered[hand]; !ok {
			a.Mu.Unlock()
			return
		}
		delete(ev.Steered, hand)
		if len(ev.Steered) == 0 {
			ev.Steered = nil
		}
	} else {
		if ev.Steered == nil {
			ev.Steered = map[string][]string{}
		}
		ev.Steered[hand] = append([]string(nil), ids...)
	}
	a.Mu.Unlock()
	a.Persist()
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
