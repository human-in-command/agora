// Changing the reasoning level of a held conversation on the fly: the contract's
// SetsReasoning action, applied on the live engine between two turns. The effect
// shows on the next turn — the `variant` measurement only moves when a turn
// returns.
package zcode

import (
	"agora/connector/internal/contract"
)

// notHeld: the reason to refuse the action on the fly — the conversation is not in
// the table of spawned ones, or no longer held (adopted by a hook, ended): the
// engine of an adopted conversation is not with Agora.
const notHeld = "conversation not held by Agora: effort cannot be changed live here"

// SetReasoningCondition: contract.SetsReasoning. A nil session (declaration
// of an installation: the capability has installation scope) says nothing — the
// action is offered there, its refusals are met when performing it.
func (z *ZCode) SetReasoningCondition(s *contract.LocalSession) string {
	if s == nil || s.Key == "" {
		return ""
	}
	if !z.heldByAgora(s.Key) {
		return notHeld
	}
	return ""
}

// heldByAgora: the conversation of this key is in the table of spawned ones and
// held (link.go: `Hold && !Terminated`).
func (z *ZCode) heldByAgora(key string) bool {
	z.lmu.Lock()
	defer z.lmu.Unlock()
	r := z.byKey(key)
	return r != nil && r.Hold && !r.Terminated
}

// SetReasoning: contract.SetsReasoning — session/setThoughtLevel on the live
// engine of the conversation (setLevel, the creation action taken out of
// setModel, hold.go). Refusals: conversation not held; turn in flight (the
// engine may refuse it in the middle of a turn, and the level would only serve the
// next turn anyway). The engine's error (level not allowed by the served model)
// goes up in its cause: on the fly, the settings returned by session/create are no
// longer there to judge before calling (reasoning.go) — and if the engine is
// gone, the one engineOf starts has not resumed the session: its refusal says so.
func (z *ZCode) SetReasoning(s *contract.LocalSession, level string) error {
	if s == nil || s.Key == "" {
		return contract.NewRefusal("ZCode session without key: effort cannot be changed live here")
	}
	z.lmu.Lock()
	r := z.byKey(s.Key)
	held := r != nil && r.Hold && !r.Terminated
	var folder string
	var firstInFlight bool
	if held {
		folder, firstInFlight = r.Folder, r.FirstInFlight
	}
	z.lmu.Unlock()
	if !held {
		return contract.NewRefusal("%s", notHeld)
	}
	if firstInFlight || z.turnInFlightIn(folder, s.Key) {
		return contract.NewRefusal("turn in flight (up to ~40 min): retry afterwards")
	}
	mt, err := z.engineOf(folder)
	if err != nil {
		return contract.NewFailure("moteur ZCode indisponible : %v", err)
	}
	if err := setLevel(mt.m, s.Key, level); err != nil {
		return contract.NewFailure("moteur ZCode : %v", err)
	}
	return nil
}

// turnInFlightIn: is an end watcher waiting for this conversation in the engine of
// the directory (heldEngine.fins)? TurnsInFlight (inflight.go), targeted at a single key.
func (z *ZCode) turnInFlightIn(folder, key string) bool {
	z.holding.mu.Lock()
	mt := z.holding.byFolder[folder]
	z.holding.mu.Unlock()
	if mt == nil {
		return false
	}
	mt.mu.Lock()
	defer mt.mu.Unlock()
	_, inFlight := mt.ends[key]
	return inFlight
}
