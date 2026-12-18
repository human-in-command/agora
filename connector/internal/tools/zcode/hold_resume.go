package zcode

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/state"
)

// launchHold: the first turn of a conversation born held — the instruction goes
// through the live engine, the session key is known from the start. Start only waits
// for the creation of the conversation and the acceptance of the send; the end of the
// first turn (10 to 40 min: it is a real working turn) is awaited in the background —
// otherwise the action is never reported in time (expired at 10 min on the server
// side), the session does not enter its thread. During this turn, the wake-up starts
// no other (firstInFlight: never two turns on the same session). Exhausted plan: the
// instruction waits in the conversation's box, it goes on the first wake-up after the
// resume. First turn failing ordinarily: the instruction waits in the box too — it
// goes on the next wake-up, the holding retried after the pause, never lost.
func (z *ZCode) launchHold(r *launchedConversation, instruction string) (string, error) {
	// set BEFORE creation: as soon as the session exists, its hooks declare it and its
	// delivery opens — the wake-up must send nothing before the instruction.
	z.lmu.Lock()
	r.FirstInFlight, r.followedFirst = true, true
	z.lmu.Unlock()
	fallBack := func() {
		z.lmu.Lock()
		r.FirstInFlight, r.followedFirst = false, false
		r.FirstPID, r.FirstStart = 0, ""
		z.lmu.Unlock()
	}
	mt, orElse, err := z.startHold(r)
	if err != nil {
		fallBack()
		z.lmu.Lock()
		key := r.Key
		z.lmu.Unlock()
		if key == "" {
			return "", fmt.Errorf("%s : %w", orElse, err)
		}
		// the conversation already exists (created, then a subscription failure): it stays
		// with the connector, its instruction waits in its box, the holding retried on the
		// next wake-up after the pause.
		z.holdFailure(r, orElse, err)
		z.pendingInstruction(r, instruction, orElse+" failed")
		return key, nil
	}
	z.lmu.Lock()
	key := r.Key
	z.lmu.Unlock()
	if z.planSuspended() {
		z.pendingInstruction(r, instruction, "GLM plan exhausted")
		fallBack()
		return key, nil
	}
	// the instruction and the engine identity survive the connector while the first turn
	// flies — if a restart cuts it, the instruction is dropped again
	// (recoverLostFirst), once the engine is observed dead.
	z.keepInstruction(key, instruction)
	z.noteFirstEngine(r, mt)
	wait, err := mt.setTurn(key, instruction)
	if err != nil {
		z.firstTurnEnd(r, instruction, err)
		return key, nil // the conversation exists: the instruction waits in its box
	}
	go func() { z.firstTurnEnd(r, instruction, wait()) }()
	return key, nil
}

// firstTurnEnd: the end (or refusal) of the first turn of a conversation born held;
// firstInFlight falls last, once the instruction is put back into the box if need be
// (the wake-up then takes it up).
func (z *ZCode) firstTurnEnd(r *launchedConversation, instruction string, err error) {
	defer func() {
		z.lmu.Lock()
		r.FirstInFlight, r.followedFirst = false, false
		r.FirstPID, r.FirstStart = 0, ""
		key := r.Key
		z.lmu.Unlock()
		z.forgetInstruction(key) // returned, or dropped again into the box: the file is done
	}()
	z.lmu.Lock()
	finished := r.Terminated
	z.lmu.Unlock()
	switch {
	case err == nil:
		z.lmu.Lock()
		r.Turns++
		r.resumeAttempts, r.busySince = 0, time.Time{} // a returned turn, the failure episode is over
		z.persist()
		z.lmu.Unlock()
		z.journal("held conversation %s: first turn completed", r.Key)
	case finished:
		// ended by Odea during its first turn: nothing to take up.
		z.journal("held conversation %s: first turn interrupted by shutdown (%v)", r.Key, contract.JournalCause(err.Error()))
	case z.observePlan(err.Error()):
		z.pendingInstruction(r, instruction, "GLM plan exhausted")
	default:
		// the failure BEFORE the drop: its pause is set when the instruction arrives in the
		// box — no wake-up sends it back into the session the failure closes.
		z.holdFailure(r, "first turn", err)
		z.pendingInstruction(r, instruction, "first turn failed")
	}
}

// pendingInstruction: the welcome instruction dropped into the conversation's box, like
// an Odea message (the wake-up will carry it). `pourquoi`: for the log. Does not
// take lmu: the key is read by the caller.
func (z *ZCode) pendingInstruction(r *launchedConversation, instruction, why string) {
	z.depositInstruction(r.Key, r.Job, instruction, why)
}

// depositInstruction: the drop itself, by key and job (without lmu).
func (z *ZCode) depositInstruction(key, job, instruction, why string) {
	box := filepath.Join(z.mailboxes, key)
	unread, tmp := filepath.Join(box, "unread"), filepath.Join(box, "tmp")
	ident := state.Safe("consigne-" + job)
	name := fmt.Sprintf("%013d-agora-%s.json", time.Now().UnixMilli(), ident)
	err := os.MkdirAll(unread, 0o700)
	if err == nil {
		err = os.MkdirAll(tmp, 0o700)
	}
	if err == nil {
		err = os.WriteFile(filepath.Join(tmp, name), []byte(Envelope(ident, key, instruction, time.Now())), 0o600)
	}
	if err == nil {
		err = os.Rename(filepath.Join(tmp, name), filepath.Join(unread, name))
	}
	if err != nil {
		z.journal("conversation %s: welcome instruction not deposited (%v)", key, err)
		return
	}
	z.journal("conversation %s: %s, welcome instruction waiting in mailbox", key, why)
}

// endHold: close the session in its engine, cut the engine if it no longer
// serves ("zero orphan" criterion). The watcher of a turn in flight is reused before
// closing — the engine says nothing about a session closed in mid-flight, and the
// silent wait counted the conversation dead "in flight" forever (observed).
func (z *ZCode) endHold(key, folder string) error {
	z.holding.mu.Lock()
	mt := z.holding.byFolder[folder]
	z.holding.mu.Unlock()
	if mt != nil && key != "" {
		mt.resolve(key, "echec {\"error\":\"session closed by Odea\"}")
		_, _ = mt.m.Call(context.Background(), "session/close",
			map[string]any{"sessionId": key})
	}
	z.forgetInstruction(key)
	z.closeIfUseless(folder)
	return nil
}
