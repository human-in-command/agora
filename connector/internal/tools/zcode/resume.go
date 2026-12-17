// The resume of detached engines. The restarted connector (update, service restart)
// finds again the engines its relays kept alive outside its group: it reconnects to
// them, takes up the conversations as they are — their turn in flight carries on and
// returns when it returns —, closes the sessions of ended conversations (zombies are
// not reborn) and cuts the engines that no longer serve anything.
package zcode

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
)

var _ contract.ResumesTurns = (*ZCode)(nil)

// ResumeTurns: called when the connector starts (contract.ResumesTurns, before the
// deliverer judges the pollings). The registry lists the detached engines; the
// machine and the relay banner confirm their identity (pid alive AND same start
// time — a recycled pid is another one).
func (z *ZCode) ResumeTurns() {
	registry := z.readEngines()
	adoptedSet := map[string]bool{} // the scopes of the re-adopted engines
	for folder, ev := range registry {
		if ev == nil || ev.PID <= 0 {
			z.removeEngine(folder)
			continue
		}
		if z.adoptEngine(folder, ev) {
			unit := ev.SystemdUnit
			if unit == "" {
				unit = machine.UnitName(scopePrefix + shortHash(folder)) // the former fixed name
			}
			adoptedSet[unit] = true
		}
	}
	z.holdsFallout()
	z.recoverLostFirsts()
	z.reportOrphanScopes(adoptedSet)
}

// adoptEngine: the triple agreement — the registry, the machine, the banner —
// then the take-over: the engine enters the table, and the conversations whose turn
// flew during the absence get watched BEFORE the replayed stream goes through them
// (the ends that arrived in the meantime are in the relay buffer: a turn returned
// during the installation is counted, a turn still in flight returns when it
// returns). The PERSISTED holding stays: true for the conversations held when the
// connector died (the detached engine keeps their subscriptions), false for those
// in error pause — their resume goes through startHold, on the re-adopted
// engine.
func (z *ZCode) adoptEngine(folder string, ev *persistedEngine) bool {
	alive, _ := z.machine.ProcessAlive(ev.PID, ev.Start)
	if !alive {
		z.journal("engine for %s assumed dead (relay %d exited): will resume on first wake-up", folder, ev.PID)
		z.removeEngine(folder)
		return false
	}
	cut := func() { z.cutRelay(folder, ev.PID, ev.Start) }
	cfg := z.engineConfig(folder)
	cfg.ErrorsFile = ev.Errors
	// A connection failure does not mean the relay is dead (loaded machine: slow
	// banner) — and cutting would kill a healthy engine, turn in flight included. Three
	// attempts one second apart, liveness re-checked each time; the cut only comes at
	// the end (from a review).
	var c *Client
	var banner relayBanner
	var err error
	for trial := 1; ; trial++ {
		c, banner, err = Plug(cfg, ev.Socket, cut)
		if err == nil {
			break
		}
		if trial >= 3 {
			break
		}
		z.journal("connecting to relay for %s: attempt %d/3 failed (%v)", folder, trial, err)
		time.Sleep(time.Second)
		if v, _ := z.machine.ProcessAlive(ev.PID, ev.Start); !v {
			err = fmt.Errorf("relay %d exited between attempts", ev.PID)
			break
		}
	}
	if err != nil {
		z.journal("engine for %s considered dead (socket %s: %v)", folder, ev.Socket, err)
		cut() // the registry designates this relay: it no longer serves anyone
		z.removeEngine(folder)
		return false
	}
	if banner.PID != ev.PID || banner.Start != ev.Start ||
		!z.sameEngineAlive(banner.Engine.PID, banner.Engine.Start) {
		c.Close()
		z.journal("engine for %s considered dead (socket %s belongs to another relay or an exited engine)", folder, ev.Socket)
		z.removeEngine(folder)
		return false
	}
	// the zombies first: an ended conversation whose session is still alive in the
	// engine — closed, never counted "in flight".
	z.lmu.Lock()
	var aliveList, deadOnes []*launchedConversation
	for _, r := range z.launchedList {
		if r.Folder != folder {
			continue
		}
		if r.Terminated {
			deadOnes = append(deadOnes, r)
		} else {
			aliveList = append(aliveList, r)
		}
	}
	z.lmu.Unlock()
	for _, r := range deadOnes {
		if r.Key != "" {
			_, _ = c.Call(context.Background(), "session/close", map[string]any{"sessionId": r.Key})
		}
	}
	if len(aliveList) == 0 {
		c.Close()
		z.removeEngine(folder)
		z.journal("engine for %s stopped on resume: no live conversations left", folder)
		return false
	}
	// the watcher of each turn in flight BEFORE consuming the replayed stream: an end
	// that arrived during the absence goes through suivre() on the replay.
	mt := &heldEngine{m: c, ends: map[string]chan string{}, detached: true}
	inFlight := 0
	for _, r := range aliveList {
		z.lmu.Lock()
		ongoing, first := len(r.Ongoing) > 0, r.FirstInFlight
		z.lmu.Unlock()
		if !ongoing && !first {
			continue
		}
		ch := make(chan string, 1)
		mt.ends[r.Key] = ch
		if first {
			z.lmu.Lock()
			r.followedFirst = true // this process watches this first turn
			z.lmu.Unlock()
		}
		z.followedSet.Add(1)
		go func() {
			defer z.followedSet.Done()
			z.followAdoptedTurn(r, mt, ch)
		}()
		inFlight++
	}
	z.holding.mu.Lock()
	if z.holding.byFolder == nil {
		z.holding.byFolder = map[string]*heldEngine{}
	}
	z.holding.byFolder[folder] = mt
	z.holding.mu.Unlock()
	go mt.follow()
	z.journal("engine for %s readopted (relay %d, engine %d) — %d in-flight turn(s) resumed",
		folder, ev.PID, banner.Engine.PID, inFlight)
	return true
}

// sameEngineAlive: is the engine designated by the banner alive, and does the
// machine report the same start time?
func (z *ZCode) sameEngineAlive(pid int, start string) bool {
	if pid <= 0 || start == "" {
		return false
	}
	v, err := z.machine.ProcessAlive(pid, start)
	if err != nil || !v {
		return false
	}
	seen, _ := z.machine.ProcessStart(pid)
	return seen != "" && seen == start
}

// holdsFallout: the conversations marked held whose engine was not re-adopted
// fall back — the holding is redone on the first wake-up (resume + subscription in a
// new engine), as before detached engines.
func (z *ZCode) holdsFallout() {
	z.holding.mu.Lock()
	adoptedSet := make(map[string]bool, len(z.holding.byFolder))
	for folder := range z.holding.byFolder {
		adoptedSet[folder] = true
	}
	z.holding.mu.Unlock()
	toggle := false
	z.lmu.Lock()
	for _, r := range z.launchedList {
		if r.Hold && !adoptedSet[r.Folder] {
			r.Hold = false
			toggle = true
		}
	}
	if toggle {
		z.persist()
	}
	z.lmu.Unlock()
}

// engineConfig: the SentinelConfig of a directory — that of engineOf.
func (z *ZCode) engineConfig(folder string) SentinelConfig {
	return SentinelConfig{
		Binary: z.Binary(), Folder: folder,
		Builtin: computerBuiltin(), Personal: computerPersonal(),
		Auth:        accountAuthentication, // plan key or OAuth, re-read on each callback
		Journal:     func(s string) { z.journal("%s", s) },
		CallTimeout: 45 * time.Second,
	}
}

// waitVerdict: the end of a re-adopted turn — through the watcher, or the
// observation that it will not come. Engine gone: returned at once. When
// attenteAdoption expires without news, the local database decides: "not in a turn"
// → the end will not come (empty verdict, engine alive); "in a turn" → the wait
// goes on, like that of an ordinary turn (a real turn lasts 10 to 40 minutes).
func (z *ZCode) waitVerdict(r *launchedConversation, mt *heldEngine, ch chan string) (string, bool) {
	for {
		select {
		case verdict := <-ch:
			return verdict, mt.m.Alive()
		case <-time.After(time.Duration(adoptionTimeout.Load())):
			if !mt.m.Alive() {
				return "", false
			}
			if m, _ := z.metric(&contract.LocalSession{Tool: Tool, Key: r.Key}); !(m.WithTr && m.InTurn) {
				return "", true
			}
		}
	}
}

// followAdoptedTurn: the end (or loss) of a turn that was flying at restart.
// Returned: messages to read/, turn counted. Engine gone or trace lost: the
// messages go back to the box — the wake-up will take them up (the former orphan
// path). Failure: the turn.failed payload follows (the engine's "retryable" lives
// there) through holdFailure.
func (z *ZCode) followAdoptedTurn(r *launchedConversation, mt *heldEngine, ch chan string) {
	verdict, liveEngine := z.waitVerdict(r, mt, ch)
	z.lmu.Lock()
	key, ongoing, first := r.Key, append([]string(nil), r.Ongoing...), r.FirstInFlight
	r.Ongoing = nil
	r.FirstInFlight, r.followedFirst = false, false
	r.FirstPID, r.FirstStart = 0, ""
	finished := r.Terminated
	z.lmu.Unlock()
	d := z.inProgressFolder(key)
	unread, read := z.mailboxPaths(key)
	if verdict == "ok" {
		// the end event IS the truth — the engine may die just after emitting it, the turn
		// is returned all the same.
		for _, name := range ongoing {
			_ = move(filepath.Join(d, name), filepath.Join(read, name))
		}
		z.lmu.Lock()
		r.Turns++
		r.resumeAttempts, r.busySince = 0, time.Time{} // a returned turn: the failure episode is over
		z.persist()
		z.lmu.Unlock()
		if first {
			z.journal("held conversation %s: readopted first turn completed", key)
		} else {
			z.journal("held conversation %s: readopted turn completed (%d message(s))", key, len(ongoing))
		}
		return
	}
	for _, name := range ongoing {
		_ = move(filepath.Join(d, name), filepath.Join(unread, name))
	}
	z.lmu.Lock()
	z.persist()
	z.lmu.Unlock()
	if finished {
		return
	}
	if verdict == "" {
		z.journal("held conversation %s: in-flight turn left no output (engine alive: %v) — %d message(s) returned to mailbox, wake-up will retry",
			key, liveEngine, len(ongoing))
		return
	}
	payload := map[string]any{}
	_ = json.Unmarshal([]byte(strings.TrimPrefix(verdict, "echec ")), &payload)
	if first {
		// its welcome instruction lived in the memory of the vanished connector: it is no
		// longer anywhere to drop again — the conversation waits for a message, logged.
		z.journal("held conversation %s: readopted first turn failed — welcome instruction lost with previous connector", key)
		if contract.ModelGone((&errTurn{payload: payload}).Error()) {
			z.TurnGaveUp(key, true, (&errTurn{payload: payload}).Error())
		} else {
			z.TurnFailed(key, true, (&errTurn{payload: payload}).Error())
		}
		return
	}
	z.holdFailure(r, "readopted turn", &errTurn{payload: payload})
}

// mailboxPaths: the unread and read directories of a conversation's box.
func (z *ZCode) mailboxPaths(key string) (string, string) {
	box := filepath.Join(z.mailboxes, key)
	return filepath.Join(box, "unread"), filepath.Join(box, "read")
}
