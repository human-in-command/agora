// Dropping off the hook shim's messages on a thread.
package delivery

import (
	"errors"
	"fmt"

	"agora/connector/internal/contract"
	"agora/connector/internal/incidents"
	"agora/connector/internal/pyjson"
)

// -- drop off --------------------------------------------------------------

func (l *Deliverer) say(s *Served, text string) {
	if err := s.Delivery.Deliver(Prefix+" "+text, nil); err != nil {
		l.journal(fmt.Sprintf("failed to notify session %d (%s)", s.SessionID, err))
	}
}

// Deposit follows `_deposer`: the elements of a page, in order.
func (l *Deliverer) Deposit(s *Served, items []any) {
	tool := l.Tools[s.Tool]
	_, ack, footer := contract.Properties(tool)
	goos := ""
	if l.Machine != nil {
		goos = l.Machine.Name()
	}
	powershell := UnderPowerShell(goos, s.Signal.Shell)
	delivered, skipped, refused := false, false, false
	for _, it := range items {
		if s.closed {
			break
		}
		msg, err := Normalize(pyjson.Obj(it))
		if err != nil {
			l.journal(fmt.Sprintf("unreadable item for session %d: ignored", s.SessionID))
			continue
		}
		if ack && l.pendingAck(s, msg.ID) {
			// Already written, its acknowledgement not yet confirmed: Agora
			// serves it again until then. Writing it again would show the
			// session the same message twice (agora#23).
			skipped = true
			continue
		}
		thread := msg.Thread
		access := s.Signal.Access
		if access == "" {
			access = "api"
		}
		text := FormatFor(msg, !s.seenThreads[thread], footer, access, powershell)
		// awaited BEFORE the drop-off — a reading of the inputs that passed
		// between the drop-off and this line would lose the acknowledgement
		// (Claude Code returns a direct delivery right away).
		if ack {
			l.mu.Lock()
			s.entries[msg.ID] = msg.Cursor
			s.noteDeposited(msg.ID, deposited{thread: thread, le: l.Clock(), message: msg.Kind == "message" && !msg.System})
			l.mu.Unlock()
		}
		if err := s.Delivery.Deliver(text, map[string]any{"id": msg.ID, "fil": thread}); err != nil {
			if ack {
				l.mu.Lock()
				delete(s.entries, msg.ID)
				delete(s.depositedList, msg.ID)
				l.mu.Unlock()
			}
			refused = true
			if errors.Is(err, contract.SessionEndedRefusal) {
				l.ended(s, err.Error())
			} else {
				l.failure(s, err.Error())
			}
			break
		}
		delivered = true
		if thread != "" {
			s.seenThreads[thread] = true
		}
		l.mu.Lock()
		if !ack {
			s.toAck = Further(s.toAck, msg.Cursor)
		}
		s.After = msg.Cursor
		l.mu.Unlock()
		l.journal(fmt.Sprintf("deposited %s (thread %s) session %d", msg.ID, thread, s.SessionID))
		l.restored(s)
	}
	if skipped && !delivered && !refused {
		// Nothing new: only messages awaiting their acknowledgement. The
		// session waits for the next reading of the entries instead of a long
		// poll Agora would answer at once with the same page.
		s.nextTry = l.Clock() + EntriesS
	}
	if delivered {
		l.reportActivity(false)
	}
}

// pendingAck: the message `id` was already written to the session and the
// page in hand may predate its acknowledgement — dropped off and not read
// (entries), read and not acknowledged (acking), or acknowledged after the
// poll that brought this page left (acked, agora#23: Agora answered that poll
// before the receipt existed).
func (l *Deliverer) pendingAck(s *Served, id string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := s.entries[id]; ok {
		return true
	}
	if s.acking[id] {
		return true
	}
	seq, ok := s.acked[id]
	return ok && seq > s.pollSeq
}

func (l *Deliverer) failure(s *Served, detail string) {
	now := l.Clock()
	firstFailure := !s.failingNow
	if firstFailure {
		s.failingNow, s.failingSince = true, now
		incidents.Report(incidents.Incident{
			Kind:        incidents.KindWakeFailure,
			Severity:    incidents.SeverityWarning,
			SessionCode: s.Key,
			Agent:       s.Signal.Name,
			Tool:        s.Tool,
			Message:     fmt.Sprintf("deposit refused for session %d: %s", s.SessionID, detail),
			Details: map[string]any{
				"session_id": s.SessionID,
			},
		})
	}
	l.journal(fmt.Sprintf("deposit refused for session %d: %s; retrying in %.0f s", s.SessionID, detail, s.backoff))
	s.nextTry = now + s.backoff
	s.backoff = min(s.backoff*2, MaxBackoffS)
}

// ended: the deposit crossed the end of the session (agora#23) — no
// wake_failure incident, no failing state: the message stays to deliver, and
// the polling (Pulse) detaches the session. A short retry covers a session
// that comes back (resume) before the polling sees it.
func (l *Deliverer) ended(s *Served, detail string) {
	l.journal(fmt.Sprintf("deposit for session %d not made: %s", s.SessionID, detail))
	s.nextTry = l.Clock() + s.backoff
}

func (l *Deliverer) restored(s *Served) {
	if !s.failingNow {
		return
	}
	duration := int64(l.Clock() - s.failingSince)
	s.failingNow, s.failingSince, s.backoff, s.nextTry = false, 0, 1, 0
	// Like the relay: a refused drop-off cannot be said in the session when
	// it happens; it is said when the drop-off passes again.
	l.say(s, fmt.Sprintf("restored (socket) after %d s.", duration))
}
