package zcode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// defaultBuiltin: the built-in file with the highest `revision` of the ZCode
// runtime, any platform (in headless CLI mode, ZCode writes under `0.0.0-dev` while a
// past graphical opening may have left an older `3.14.4` directory — the JSON
// revision decides before the path).
func defaultBuiltin() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	candidates, _ := filepath.Glob(filepath.Join(
		home, ".zcode/v2/runtime/provider/*/*", "endpoint-*", "zcode-builtin.json"))
	if len(candidates) == 0 {
		return ""
	}
	revOf := func(p string) int {
		b, err := os.ReadFile(p)
		if err != nil {
			return -1
		}
		var header struct {
			Revision int `json:"revision"`
		}
		if json.Unmarshal(b, &header) != nil {
			return -1
		}
		return header.Revision
	}
	sort.Slice(candidates, func(i, j int) bool {
		ri, rj := revOf(candidates[i]), revOf(candidates[j])
		if ri != rj {
			return ri > rj
		}
		return candidates[i] > candidates[j]
	})
	return candidates[0]
}

// handleHold: the wake-up of a spawned conversation (called by piloter). Everything
// goes through here: a failure keeps the messages in the box and sets the pause
// (holdFailure); the next wake-up retries the holding.
func (z *ZCode) handleHold(r *launchedConversation, l *zcodeDelivery) {
	z.returnOrphanedTurn(r, l)
	// a first turn "in flight" that this process does not watch and whose engine is dead
	// is a leftover of a vanished connector — lowered here, otherwise the next test would
	// freeze the conversation at each wake-up, without a word.
	z.recoverLostFirst(r)
	z.lmu.Lock()
	first := r.FirstInFlight
	z.lmu.Unlock()
	if first || z.adoptedTurnInFlight(r) {
		return // the first turn is still flying, only one turn at
		// a time — a re-adopted turn too (its watcher waits for the end in the detached
		// engine).
	}
	if time.Now().Before(r.nextTry) {
		return // error pause: delivery is not doubled
	}
	if z.planSuspended() {
		return // plan exhausted, the messages wait in the box
	}
	if !z.ensureHeldEngine(r) {
		return
	}
	msgs := agoraMessages(l.unread)
	if len(msgs) == 0 {
		return
	}
	text, taken := ResumeText(msgs)
	if len(taken) == 0 {
		return
	}
	z.deliverTaken(r, l, text, taken)
}

// returnOrphanedTurn: a leftover "encours" on entry can only be orphaned (turn cut by
// a restart of the connector): its messages go back into the box.
func (z *ZCode) returnOrphanedTurn(r *launchedConversation, l *zcodeDelivery) {
	z.lmu.Lock()
	leftovers := append([]string(nil), r.Ongoing...)
	z.lmu.Unlock()
	if len(leftovers) == 0 || z.adoptedTurnInFlight(r) {
		return
	}
	// handleHold is the only writer and it is synchronous: a leftover "encours" on entry
	// can only be orphaned (turn cut by a restart of the connector). Its messages go back
	// into the box — this wake-up takes them up. Except if the turn is re-adopted — the
	// watcher set at resume waits for its end in the detached engine that survived;
	// returning the messages now would make two turns of the same conversation.
	d := z.inProgressFolder(r.Key)
	var renderedSet int
	for _, name := range leftovers {
		if move(filepath.Join(d, name), filepath.Join(l.unread, name)) == nil {
			renderedSet++
		}
	}
	z.lmu.Lock()
	r.Ongoing = nil
	z.persist()
	z.lmu.Unlock()
	if renderedSet > 0 {
		z.journal("conversation %s: %d message(s) returned to mailbox (turn in flight interrupted by restart)",
			r.Key, renderedSet)
	}
}

// ensureHeldEngine: the take (re)starts from the LIVE engine — a conversation still
// marked held whose engine is dead (cut, crash) has it restarted here, the session is
// resumed there; without this check, the wake-up would send into a gone engine and
// burn a pause for nothing. False when the engine does not start.
func (z *ZCode) ensureHeldEngine(r *launchedConversation) bool {
	z.holding.mu.Lock()
	mt := z.holding.byFolder[r.Folder]
	alive := mt != nil && mt.m.Alive()
	z.holding.mu.Unlock()
	if r.Hold && alive {
		return true
	}
	if _, orElse, err := z.startHold(r); err != nil {
		// an engine that does not start (ZCode update, protocol changed): logged, resumed
		// when the pause expires.
		z.holdFailure(r, orElse, err)
		return false
	}
	return true
}

// deliverTaken: sends the taken messages as one turn and files them as read, or back
// into the box on failure.
func (z *ZCode) deliverTaken(r *launchedConversation, l *zcodeDelivery, text string, taken []string) {
	d := z.inProgressFolder(r.Key)
	if err := os.MkdirAll(d, 0o700); err != nil {
		return
	}
	var names []string
	for _, f := range taken {
		if move(f, filepath.Join(d, filepath.Base(f))) == nil {
			names = append(names, filepath.Base(f))
		}
	}
	// persisted BEFORE the send — a connector restarted in the middle of a turn (update)
	// must read this turn "in flight" on disk to re-adopt it: without that, no watcher
	// ("0 turn(s) in flight resumed"), the session shell is no longer recognized by
	// ancestry (ProcessSessions reads the watchers) and the wake-up sends a turn
	// into a busy engine ("A prompt is already running") — found in acceptance testing
	// on Windows.
	z.lmu.Lock()
	r.Ongoing = names
	z.persist()
	z.lmu.Unlock()
	if err := z.sendHold(r, text); err != nil {
		z.lmu.Lock()
		r.Ongoing = nil
		z.lmu.Unlock()
		for _, name := range names {
			_ = move(filepath.Join(d, name), filepath.Join(l.unread, name))
		}
		if z.observePlan(err.Error()) {
			// the plan, not the holding — no failure, the conversation stays in its engine; the
			// wake-ups wait.
			return
		}
		z.holdFailure(r, "tour", err)
		return
	}
	for _, name := range names {
		_ = move(filepath.Join(d, name), filepath.Join(l.read, name))
	}
	z.lmu.Lock()
	r.Ongoing = nil
	r.Turns++
	r.resumeAttempts, r.busySince = 0, time.Time{} // a returned turn, the failure episode is over
	z.persist()
	z.lmu.Unlock()
	z.TurnSucceeded(r.Key)
	z.journal("held conversation %s: turn returned (%d message(s))", r.Key, len(names))
}

// adoptedTurnInFlight: does the conversation have a turn in flight in a re-adopted engine
// (a watcher set by ResumeTurns)? Then its "encours" are not orphaned: the turn is
// still alive, its end is awaited.
func (z *ZCode) adoptedTurnInFlight(r *launchedConversation) bool {
	if r == nil || r.Key == "" {
		return false
	}
	z.holding.mu.Lock()
	mt := z.holding.byFolder[r.Folder]
	z.holding.mu.Unlock()
	if mt == nil {
		return false
	}
	mt.mu.Lock()
	defer mt.mu.Unlock()
	_, inFlight := mt.ends[r.Key]
	return inFlight
}
