// The acknowledgement on actual entry (contract.Entered) and the turn in
// progress (contract.CurrentTurn) of a served Claude Code session.
//
// A message dropped into the live channel enters at once (attested in the
// transcript). A message put on hold on the machine (claude-attente/, dead
// conversation or one busy with a resume turn) only enters when it reaches the
// session: the successful end of the turn that carried it (turnEnd), the
// successful background wake-up, or vider (the channel came back). Until then, it
// stays "delivered, not read" in Agora: the acknowledgement has not been sent.
package claude

import (
	"fmt"
	"path/filepath"
	"time"

	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
)

// noteEntered: the messages of these waiting files have just reached the
// conversation `cle`.
func (c *Claude) noteEntered(key string, files []string) {
	var idents []string
	for _, f := range files {
		if i := identFromName(filepath.Base(f)); i != "" {
			idents = append(idents, i)
		}
	}
	if len(idents) == 0 {
		return
	}
	c.emu.Lock()
	defer c.emu.Unlock()
	if c.entered == nil {
		c.entered = map[string][]string{}
	}
	c.entered[key] = append(c.entered[key], idents...)
}

// takeEntered: the identifiers (file names) that entered since the last call.
func (c *Claude) takeEntered(key string) []string {
	c.emu.Lock()
	defer c.emu.Unlock()
	out := c.entered[key]
	delete(c.entered, key)
	return out
}

// messageIdent: the Agora identifier of a delivered message ("": a notice).
func messageIdent(msg map[string]any) string {
	if msg == nil {
		return ""
	}
	if v, ok := msg["id"]; ok && pyjson.Truthy(v) {
		return pyjson.Str(v)
	}
	return ""
}

// noteDelivered: `id` went into the channel (direct) or waits on the machine.
func (l *claudeDelivery) noteDelivered(id string, direct bool) {
	if id == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if direct {
		l.directs = append(l.directs, id)
		return
	}
	if l.expectedSet == nil {
		l.expectedSet = map[string]string{}
	}
	l.expectedSet[state.Safe(id)] = id
}

// Entered: the messages that entered the session since the last call
// (contract.Entered) — delivered to the channel, or moved out of waiting.
func (l *claudeDelivery) Entered() []string {
	idents := l.tool.takeEntered(l.key)
	l.mu.Lock()
	defer l.mu.Unlock()
	out := l.directs
	l.directs = nil
	for _, i := range idents {
		if id, ok := l.expectedSet[i]; ok {
			delete(l.expectedSet, i)
			out = append(out, id)
			continue
		}
		// Dropped before a restart of the connector: the file name carries the
		// identifier (state.Safe does not change a number).
		out = append(out, i)
	}
	return out
}

// CurrentTurn: is the conversation busy with a live resume turn
// (`claude --resume -p`)? (contract.CurrentTurn)
func (l *claudeDelivery) CurrentTurn() (string, time.Time, bool) {
	c := l.tool
	c.lmu.Lock()
	r := c.byKey(l.key)
	if r == nil || r.Terminated || r.PID == 0 {
		c.lmu.Unlock()
		return "", time.Time{}, false
	}
	pid, start := r.PID, r.Start
	if r.turnAt.IsZero() {
		r.turnAt = time.Now() // turn from before a restart of the connector
	}
	at := r.turnAt
	c.lmu.Unlock()
	if !c.alive(pid, start) {
		return "", time.Time{}, false
	}
	return fmt.Sprintf("%d:%s", pid, start), at, true
}
