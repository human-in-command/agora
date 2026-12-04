package zcode

// A first turn cut by a restart of the connector must not freeze the conversation.
// The FirstInFlight flag is persisted so that a resumed connector re-adopts the turn
// of a detached engine; but when the engine did not survive (never detached: relay
// impossible; or considered dead), nobody watches that turn and the flag never came
// down — handleHold exited silently on each wake-up (observed: three messages
// dropped, no turn). Here: the welcome instruction kept on disk during the first
// turn, the identity of the engine carrying it, and the resume when that engine is
// observed DEAD — never on a mere absence of watcher.

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/state"
)

// scopePrefix: the name of the systemd scopes of the ZCode engine relays.
const scopePrefix = "agora-zcode-"

// instructionPath: the file of the welcome instruction of a conversation during its
// first turn.
func (z *ZCode) instructionPath(key string) string {
	return filepath.Join(z.stateDir, instructionsFolder, state.Safe(key))
}

// keepInstruction: the instruction on disk (0600, atomic) before the first turn
// starts — it only existed in the connector's memory, and a restart that cut the
// turn lost it. A failed write is logged and blocks nothing: the turn starts as
// before.
func (z *ZCode) keepInstruction(key, instruction string) {
	if key == "" || z.stateDir == "" {
		return
	}
	if err := os.MkdirAll(filepath.Join(z.stateDir, instructionsFolder), 0o700); err == nil {
		if err = machine.WriteAtomic(z.instructionPath(key), []byte(instruction), 0o600); err == nil {
			return
		}
	}
	z.journal("conversation %s: welcome instruction not saved to disk — a connector restart during the first turn would lose it", key)
}

// forgetInstruction: the first turn has ended, there is no more reason to keep the
// instruction.
func (z *ZCode) forgetInstruction(key string) {
	if key != "" && z.stateDir != "" {
		_ = os.Remove(z.instructionPath(key))
	}
}

// noteFirstEngine: the identity (pid + start time) of the engine carrying the
// first turn, persisted with the conversation. An engine without pid (a test fake)
// or whose start time is unreadable: nothing noted — the identity stays "unknown",
// and recoverLostFirst then judges from the local database.
func (z *ZCode) noteFirstEngine(r *launchedConversation, mt *heldEngine) {
	p, ok := mt.m.(interface{ PID() int })
	if !ok || p.PID() <= 0 {
		return
	}
	pid := p.PID()
	start, _ := z.machine.ProcessStart(pid)
	if start == "" {
		return
	}
	z.lmu.Lock()
	r.FirstPID, r.FirstStart = pid, start
	z.persist()
	z.lmu.Unlock()
}

// lostFirstMessage: what the conversation receives when its first turn was cut
// and no instruction was kept (conversations spawned before this fix).
const lostFirstMessage = "Your first turn was interrupted by a connector restart (update), " +
	"and your welcome instruction was not saved. Check your threads (agora threads, then agora read <thread>): " +
	"your brief is there. Resume your task from where it left off, and mention in your thread that you were interrupted."

// liveEngineOf: is the directory's engine in the table and alive?
func (z *ZCode) liveEngineOf(folder string) bool {
	z.holding.mu.Lock()
	defer z.holding.mu.Unlock()
	mt := z.holding.byFolder[folder]
	return mt != nil && mt.m.Alive()
}

// lostFirst: is a first turn "in flight" that this process does not watch LOST?
// Yes if the engine that carried it is observed dead (pid + start time). Unknown
// identity (entry from before this fix): yes if the ZCode database says the session
// is "not in a turn" — the criterion of waitVerdict —, never on the mere absence
// of watcher. An engine still alive: the turn is not lost (it will return, or the
// engine will die), the flag stays. Returns the observation and, when negative, what
// to say about it in the log.
func (z *ZCode) lostFirst(key string, pid int, start string) (bool, string) {
	if pid > 0 && start != "" {
		if z.sameEngineAlive(pid, start) {
			return false, "the engine (pid " + strconv.Itoa(pid) + ") holding it is still alive and not readopted: " +
				"conversation en attente de la fin de ce moteur"
		}
		return true, ""
	}
	if m, _ := z.metric(&contract.LocalSession{Tool: Tool, Key: key}); m != nil && m.WithTr && m.InTurn {
		return false, "unknown engine identity and ZCode database still shows the session mid-turn: " +
			"conversation en attente"
	}
	return true, ""
}

// recoverLostFirst: the lost first turn is lowered; the welcome instruction
// kept on disk (failing that, a resume message) is dropped again into the box — the
// wake-up carries it to the conversation, resumed (resume) in a new engine. Returns
// true if it acted. Called at startup (ResumeTurns) and on each wake-up
// (handleHold).
func (z *ZCode) recoverLostFirst(r *launchedConversation) bool {
	z.lmu.Lock()
	if !r.FirstInFlight || r.followedFirst || r.Terminated || r.Abandoned || r.Key == "" {
		z.lmu.Unlock()
		return false
	}
	key, job, pid, start, warned := r.Key, r.Job, r.FirstPID, r.FirstStart, r.firstWarned
	z.lmu.Unlock()
	lost, whyNot := z.lostFirst(key, pid, start)
	if !lost {
		if !warned {
			z.lmu.Lock()
			r.firstWarned = true
			z.lmu.Unlock()
			z.journal("conversation %s: unwatched first turn — %s", key, whyNot)
		}
		return false
	}
	z.lmu.Lock()
	if !r.FirstInFlight || r.followedFirst { // another path settled it in the meantime
		z.lmu.Unlock()
		return false
	}
	r.FirstInFlight = false
	r.FirstPID, r.FirstStart, r.firstWarned = 0, "", false
	z.persist()
	z.lmu.Unlock()
	text, why := lostFirstMessage,
		"first turn lost on connector restart (instruction not saved: recovery message)"
	if b, err := os.ReadFile(z.instructionPath(key)); err == nil && strings.TrimSpace(string(b)) != "" {
		text = "Recovery: your first turn was interrupted by a connector restart. " +
			"Here is your welcome instruction.\n\n" + string(b)
		why = "first turn lost on connector restart (saved instruction redeposited)"
	}
	z.depositInstruction(key, job, text, why)
	z.forgetInstruction(key)
	return true
}

// recoverLostFirsts: after re-adoption, each first turn nobody watches is
// judged (lostFirst) — the engine carrying it did not survive if it was not
// re-adopted (never detached, or considered dead).
func (z *ZCode) recoverLostFirsts() {
	z.lmu.Lock()
	var candidates []*launchedConversation
	for _, r := range z.launchedList {
		if r.FirstInFlight && !r.followedFirst && !r.Terminated && !r.Abandoned {
			candidates = append(candidates, r)
		}
	}
	z.lmu.Unlock()
	for _, r := range candidates {
		z.recoverLostFirst(r)
	}
}

// reportOrphanScopes: one log line for each active agora-zcode-* scope the
// resume did not adopt — a relay without a known engine, or any process left in an
// old scope. We see them instead of silently working around them. `adoptes`: the
// scopes of the re-adopted engines.
func (z *ZCode) reportOrphanScopes(adoptedSet map[string]bool) {
	if z.holding.activeScopes == nil {
		return
	}
	for _, s := range z.holding.activeScopes(scopePrefix) {
		if adoptedSet[s.Name] {
			continue
		}
		contents := "no readable process"
		if len(s.Process) > 0 {
			contents = strings.Join(s.Process, " ; ")
		}
		z.journal("scope %s active without adopted engine (since %s): %s — nothing holds it, investigate",
			s.Name, s.Since, contents)
	}
}
