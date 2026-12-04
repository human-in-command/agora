// The automatic lifting of a pause set for a compact. A remote-controlled
// conversation (claude remote-control) never restarts: the SessionStart that
// was to lift the pause does not come back, and the push stayed suspended
// until a manual action. The welcome, which set the pause (PreCompact),
// keeps it in memory and watches the state of the session's turn through the
// tool's adapter (Claude: the registry `sessions/<pid>.json`, "status"); a
// transition after the setting — a turn runs or ends, that is, the compact
// is over — lifts it by a new declaration without pause, the same action as
// SessionStart. The suspensions are persisted in the connector's state: a
// restart in the middle of a compact does not lose them.
package delivery

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"agora/connector/internal/api"
	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/state"
)

// suspension: a push suspended for a compact, to be lifted at the first turn
// after compaction. `vue`: the state of the turn read at the setting ("": no
// reading — the first one happens at the next monitoring).
type suspension struct {
	sig    contract.Signal
	repo   string
	view   string
	placed float64
}

// writtenSuspension: a suspension as a state line (the messaging token does
// not appear in it: lifting declares with the machine's token).
type writtenSuspension struct {
	Tool       string `json:"tool"`
	Key        string `json:"key"`
	PID        int    `json:"pid,omitempty"`
	Cwd        string `json:"cwd,omitempty"`
	Repository string `json:"repository,omitempty"`
	Role       string `json:"role,omitempty"`
	Shell      string `json:"shell,omitempty"`
	View       string `json:"view,omitempty"`
}

// suspend follows the setting of a compact pause (Welcome.Pause): the
// session goes under monitoring, with the state of the turn of the moment as
// reference.
func (a *Welcome) suspend(sig contract.Signal, repo string) {
	s := &suspension{sig: sig, repo: repo, view: a.turnState(sig), placed: a.Clock()}
	a.mu.Lock()
	if a.suspensions == nil {
		a.suspensions = map[string]*suspension{}
	}
	a.suspensions[sig.Key] = s
	a.mu.Unlock()
	a.persistSuspensions()
}

// forgetSuspension: the suspension of a key (the conversation restarted:
// its declaration without pause has already lifted the push).
func (a *Welcome) forgetSuspension(key string) {
	a.mu.Lock()
	_, la := a.suspensions[key]
	delete(a.suspensions, key)
	a.mu.Unlock()
	if la {
		a.persistSuspensions()
	}
}

// removeSuspension: that of a precise session, if it is still the one (a
// more recent pause of the same key is not lifted with the old one).
func (a *Welcome) removeSuspension(s *suspension) {
	a.mu.Lock()
	same := a.suspensions[s.sig.Key] == s
	delete(a.suspensions, s.sig.Key)
	a.mu.Unlock()
	if same {
		a.persistSuspensions()
	}
}

// Monitor: one monitoring step of the suspensions (the welcome's loop,
// every RetakeS).
func (a *Welcome) Monitor() {
	a.mu.Lock()
	var tooOld []*suspension
	suspendedList := make([]*suspension, 0, len(a.suspensions))
	for _, s := range a.suspensions {
		if a.Clock()-s.placed > welcomeWaitMu {
			tooOld = append(tooOld, s)
			continue
		}
		suspendedList = append(suspendedList, s)
	}
	a.mu.Unlock()
	for _, s := range tooOld {
		a.removeSuspension(s)
	}
	if len(tooOld) > 0 {
		// A compact does not last hours: beyond that, resumption goes again
		// through the existing paths (agora reprendre, next start).
		a.journal(fmt.Sprintf("compact pause: %d stale suspension(s) dropped", len(tooOld)))
	}
	for _, s := range suspendedList {
		a.monitor(s)
	}
}

// monitor: one suspension. The state of the session's turn, read by the
// adapter, is compared with the reference of the setting: a transition means
// the compact is over — the suspension is lifted. The reference only follows
// the observed state once the lifting is done: a temporary failure keeps the
// transition pending, for the next step.
func (a *Welcome) monitor(s *suspension) {
	obs := a.turnState(s.sig)
	if obs == "" {
		return // nothing to say: the session keeps its suspension
	}
	a.mu.Lock()
	view := s.view
	a.mu.Unlock()
	if view == "" {
		a.mu.Lock()
		s.view = obs
		a.mu.Unlock()
		a.persistSuspensions() // the first reading becomes the reference
		return
	}
	if view == obs {
		return
	}
	if a.lift(s) {
		a.mu.Lock()
		s.view = obs
		a.mu.Unlock()
	}
}

// lift: the new declaration without pause, the SessionStart action (the
// machine's token is enough). Returns false without touching it when Agora
// is out (unreachable, 5xx): the suspension remains, for the next step.
func (a *Welcome) lift(s *suspension) bool {
	_, err := a.Declare(s.sig, s.repo, false)
	var inj *api.Unreachable
	var rf *api.Refusal
	switch {
	case errors.As(err, &inj), errors.As(err, &rf) && rf.Code >= 500:
		return false
	}
	a.removeSuspension(s)
	if err != nil {
		a.journal(fmt.Sprintf("compact pause (%s…): cannot resume (%T)", contract.Prefix(s.sig.Key, 8), err))
		return false
	}
	a.journal(fmt.Sprintf("compact pause (%s…) lifted: a turn resumed after compact, session is listening again", contract.Prefix(s.sig.Key, 8)))
	return true
}

// turnState: the state of the session's turn through its adapter
// (contract.ReadsTurnState) — "busy", "idle", or "" (unknown, or a tool that
// does not say it).
func (a *Welcome) turnState(sig contract.Signal) string {
	o, ok := a.tool(sig.Tool).(contract.ReadsTurnState)
	if !ok {
		return ""
	}
	inTurn, known, err := measureTurn(o, &contract.LocalSession{Tool: sig.Tool, Key: sig.Key, PID: sig.PID})
	if err != nil || !known {
		return ""
	}
	if inTurn {
		return "busy"
	}
	return "idle"
}

// measureTurn: ReadTurnState without being able to sink the caller (a panic
// of the adapter counts as an unknown measurement).
func measureTurn(o contract.ReadsTurnState, s *contract.LocalSession) (inTurn, known bool, err error) {
	defer func() {
		if r := recover(); r != nil {
			inTurn, known, err = false, false, nil
		}
	}()
	return o.ReadTurnState(s)
}

// persistSuspensions: the state of the suspensions (0600, atomic).
func (a *Welcome) persistSuspensions() {
	if a.SuspensionsFile == "" {
		return
	}
	a.mu.Lock()
	lines := make([]writtenSuspension, 0, len(a.suspensions))
	for _, s := range a.suspensions {
		sig := s.sig
		lines = append(lines, writtenSuspension{Tool: sig.Tool, Key: sig.Key, PID: sig.PID,
			Cwd: sig.Cwd, Repository: s.repo, Role: sig.Role, Shell: sig.Shell, View: s.view})
	}
	a.mu.Unlock()
	b, err := json.MarshalIndent(lines, "", " ")
	if err != nil {
		return
	}
	if err := machine.WriteAtomic(a.SuspensionsFile, b, 0o600); err != nil {
		a.journal(fmt.Sprintf("suspensions state not written (%T)", err))
	}
}

// ResumeSuspensions: at service startup, the persisted suspensions (their
// clock restarts from now).
func (a *Welcome) ResumeSuspensions() {
	if a.SuspensionsFile == "" {
		return
	}
	b, err := os.ReadFile(a.SuspensionsFile)
	if err != nil {
		return
	}
	var l []writtenSuspension
	if state.Unmarshal(b, &l) != nil {
		return
	}
	now := a.Clock()
	a.mu.Lock()
	if a.suspensions == nil {
		a.suspensions = map[string]*suspension{}
	}
	for _, x := range l {
		if x.Tool == "" || x.Key == "" {
			continue
		}
		sig := contract.Signal{Tool: x.Tool, Key: x.Key, PID: x.PID, WithPID: x.PID > 0,
			Cwd: x.Cwd, Repository: x.Repository, Role: x.Role, Shell: x.Shell}
		a.suspensions[x.Key] = &suspension{sig: sig, repo: x.Repository, view: x.View, placed: now}
	}
	n := len(a.suspensions)
	a.mu.Unlock()
	if n > 0 {
		a.journal(fmt.Sprintf("compact pause: %d suspension(s) resumed for monitoring", n))
	}
}
