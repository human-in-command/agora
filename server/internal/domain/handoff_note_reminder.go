package domain

import (
	"fmt"
	"strings"
	"time"
)

// Deterministic timing guards for the single dedicated handoff-note reminder
// sent when a session receives the initial handoff signal in a mixed lot, ends
// its turn, and finishes without depositing its note (#858). No heuristic and
// no prompt text is involved: every decision below is a pure comparison of the
// recorded timestamps and presence flags handed in by the caller.
const (
	// HandoffNoteReminderPostAckGuard keeps the post-ack path from firing on
	// the connector's alive_idle acknowledgement racing the start of the turn
	// that carries the signal (~300 ms after deposit, before the turn starts).
	HandoffNoteReminderPostAckGuard = 15 * time.Second
	// HandoffNoteReminderIdleFallback is the sweeper safety net: a session
	// still awaiting its note 90s after the signal acknowledgement is
	// reminded even when no busy observation was recorded.
	HandoffNoteReminderIdleFallback = 90 * time.Second
	// HandoffNoteReminderGraceFloor bounds the due_at extension granted
	// exactly once when the reminder is claimed.
	HandoffNoteReminderGraceFloor = 3 * time.Minute
)

// Decision triggers returned by ShouldRemindHandoffNote.
const (
	HandoffNoteReminderTriggerTurnEnd   = "turn_end_after_ack"
	HandoffNoteReminderTriggerIdleSweep = "idle_fallback"
)

// HandoffNoteReminderInput carries every fact the reminder rule may read. The
// caller stamps Now; the domain never reads a clock.
type HandoffNoteReminderInput struct {
	State             string
	NoteSignalAckedAt *time.Time
	NoteRemindedAt    *time.Time
	LastBusyAt        *time.Time
	Ended             bool
	Held              bool
	CreditPaused      bool
	AccountSuspended  bool
	HasDeliverer      bool
	InTurn            bool
	ActivityState     string // "", "working", "waiting", "idle", "unknown"
	PulseState        string // "", "alive_idle", "alive_busy"
	Now               time.Time
}

// HandoffNoteReminderDecision is the pure verdict of ShouldRemindHandoffNote.
// Trigger names the path that fired ("", "turn_end_after_ack", or
// "idle_fallback"); it is empty when Remind is false.
type HandoffNoteReminderDecision struct {
	Remind  bool
	Trigger string
}

// HandoffNoteReminderCandidate identifies one handoff still eligible for the
// sweeper-side reminder evaluation.
type HandoffNoteReminderCandidate struct {
	HandoffID int64
	SessionID int64
}

// ShouldRemindHandoffNote decides whether the single dedicated handoff-note
// reminder must be sent now.
//
// Invariant 1: only a handoff_note handoff whose initial signal was
// acknowledged (NoteSignalAckedAt set) and that was not reminded yet can fire.
// Invariant 2: an ended, held, credit-paused, suspended, deliverer-less, or
// currently active (in-turn / working / alive_busy) session never fires.
// Invariant 3: two complementary paths — a busy observation at or after the
// acknowledgement followed by the 15s post-ack guard (observed turn end), or
// the 90s idle fallback for sessions that never reported busy.
func ShouldRemindHandoffNote(in HandoffNoteReminderInput) HandoffNoteReminderDecision {
	if in.State != HandoffStateNote || in.NoteRemindedAt != nil || in.NoteSignalAckedAt == nil {
		return HandoffNoteReminderDecision{}
	}
	if in.Ended || in.Held || in.CreditPaused || in.AccountSuspended || !in.HasDeliverer {
		return HandoffNoteReminderDecision{}
	}
	if in.InTurn || in.ActivityState == "working" || in.PulseState == "alive_busy" {
		return HandoffNoteReminderDecision{}
	}
	ackedAt := in.NoteSignalAckedAt
	if in.LastBusyAt != nil && !in.LastBusyAt.Before(*ackedAt) &&
		in.Now.Sub(*ackedAt) >= HandoffNoteReminderPostAckGuard {
		return HandoffNoteReminderDecision{Remind: true, Trigger: HandoffNoteReminderTriggerTurnEnd}
	}
	if in.Now.Sub(*ackedAt) >= HandoffNoteReminderIdleFallback {
		return HandoffNoteReminderDecision{Remind: true, Trigger: HandoffNoteReminderTriggerIdleSweep}
	}
	return HandoffNoteReminderDecision{}
}

// HandoffNoteReminderDueAt returns the due_at granted when the reminder is
// claimed: the current deadline extended to at least now plus the grace
// floor. It is applied exactly once, at claim time.
func HandoffNoteReminderDueAt(currentDueAt, now time.Time) time.Time {
	graceDueAt := now.Add(HandoffNoteReminderGraceFloor)
	if graceDueAt.After(currentDueAt) {
		return graceDueAt
	}
	return currentDueAt
}

// BuildHandoffNoteReminderLine renders the self-contained reminder breadcrumb
// for one handoff trigger kind ("auto", "manual", or "hibernate"; anything
// else renders as manual). The line demands the immediate deposit through
// `odea handoff-note` before dueAt and respects the breadcrumb size limit.
func BuildHandoffNoteReminderLine(triggerKind string, dueAt time.Time) string {
	var line string
	switch strings.TrimSpace(triggerKind) {
	case HandoffTriggerHibernate:
		line = "Warm hibernation reminder: your turn ended without depositing your handoff note. " +
			"Deposit your handoff note now (odea help handoff-note; then odea handoff-note)"
	case HandoffTriggerAuto:
		line = "Auto handoff reminder: your turn ended without depositing your handoff note. " +
			"Deposit your handoff note now (odea help handoff-note; then odea handoff-note)"
	default:
		line = "Handoff reminder: your turn ended without depositing the requested handoff note. " +
			"Deposit your handoff note now (odea help handoff-note; then odea handoff-note)"
	}
	if !dueAt.IsZero() {
		line += fmt.Sprintf(" before %s UTC.", dueAt.UTC().Format("2006-01-02 15:04"))
	} else {
		line += "."
	}
	return TruncateBreadcrumbLine(line)
}
