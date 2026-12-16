package app

// Dedicated handoff-note reminder (#858): when a session receives the initial
// handoff signal inside a mixed lot, works through its turn, and finishes
// without depositing its note, exactly one autonomous reminder breadcrumb is
// sent. The decision is the pure domain rule; this service only gathers the
// durable handoff state, the delivery state, and the ephemeral presence,
// claims the reminder atomically in PostgreSQL, and wakes the machine's
// delivery channel after the claim commits.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// handoffNoteReminderRepository is the narrow persistence surface the
// reminder needs, implemented by the PostgreSQL orchestration repository.
// It is asserted on the service repository (like the other optional
// providers) so test doubles that never exercise reminders keep working.
type handoffNoteReminderRepository interface {
	RecordHandoffNoteSignal(ctx context.Context, handoffID, breadcrumbID int64) error
	ListHandoffNoteReminderCandidates(ctx context.Context) ([]domain.HandoffNoteReminderCandidate, error)
	ClaimHandoffNoteReminder(ctx context.Context, handoffID int64, now, graceDueAt time.Time) (domain.Handoff, bool, error)
}

// HandoffNoteReminderSweeper is the worker-facing sweep entry point executed
// on every sweeper tick, before overdue handoffs are abandoned.
type HandoffNoteReminderSweeper interface {
	SweepHandoffNoteReminders(ctx context.Context) (int, error)
}

// markSessionPresenceBusy records a busy observation on the presence,
// monotonically: an out-of-order older report never moves LastBusyAt back.
func markSessionPresenceBusy(p *ports.SessionPresence, now time.Time) {
	if p.LastBusyAt == nil || now.After(*p.LastBusyAt) {
		t := now.UTC()
		p.LastBusyAt = &t
	}
}

// MaybeSendHandoffNoteReminder evaluates the pure reminder rule for the
// session's active handoff and, when it fires, atomically claims the single
// reminder, inserts its breadcrumb in the same transaction, and wakes the
// machine delivery channel after the commit. Concurrent callers (metrics,
// activity, connector wait, sweeper) produce exactly one reminder: the
// losers observe the claim stamp and stay silent.
func (s *OrchestrationService) MaybeSendHandoffNoteReminder(ctx context.Context, sessionID int64) (bool, error) {
	reminderRepo, ok := s.handoffReminderRepo()
	if !ok || sessionID <= 0 {
		return false, nil
	}
	h, err := s.repo.GetActiveHandoffBySession(ctx, sessionID)
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	now := time.Now().UTC()
	if s.clock != nil {
		now = s.clock.Now().UTC()
	}
	input, st, err := s.handoffNoteReminderInput(ctx, h, now)
	if err != nil {
		return false, err
	}
	if !domain.ShouldRemindHandoffNote(input).Remind {
		return false, nil
	}
	return s.claimAndSendHandoffNoteReminder(ctx, reminderRepo, h, st.MachineID, now)
}

// SweepHandoffNoteReminders evaluates every acknowledged handoff still
// waiting for its note and sends the due reminders. It is the worker
// sweeper's safety net for sessions whose turn end was never observed.
func (s *OrchestrationService) SweepHandoffNoteReminders(ctx context.Context) (int, error) {
	reminderRepo, ok := s.handoffReminderRepo()
	if !ok {
		return 0, nil
	}
	candidates, err := reminderRepo.ListHandoffNoteReminderCandidates(ctx)
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, c := range candidates {
		one, err := s.MaybeSendHandoffNoteReminder(ctx, c.SessionID)
		if err != nil {
			return sent, err
		}
		if one {
			sent++
		}
	}
	return sent, nil
}

func (s *OrchestrationService) handoffReminderRepo() (handoffNoteReminderRepository, bool) {
	if s == nil || s.repo == nil {
		return nil, false
	}
	repo, ok := s.repo.(handoffNoteReminderRepository)
	return repo, ok
}

// handoffNoteReminderInput gathers the durable delivery state and the live
// presence facts the pure rule reads.
func (s *OrchestrationService) handoffNoteReminderInput(ctx context.Context, h domain.Handoff, now time.Time) (domain.HandoffNoteReminderInput, domain.DeliverySessionState, error) {
	st, err := s.repo.GetDeliverySessionState(ctx, h.SessionID)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.HandoffNoteReminderInput{}, st, nil
	}
	if err != nil {
		return domain.HandoffNoteReminderInput{}, st, err
	}
	if st.SessionID == 0 {
		// Unknown session: the rule must not fire on partial facts. The
		// zero input carries no acknowledgement, so it never reminds.
		return domain.HandoffNoteReminderInput{Now: now}, st, nil
	}
	var presence ports.SessionPresence
	if s.ephemeral != nil {
		p, err := s.ephemeral.GetPresence(ctx, h.SessionID)
		if err != nil {
			return domain.HandoffNoteReminderInput{}, st, err
		}
		if p != nil {
			presence = *p
		}
	}
	inTurn := presence.InTurn != nil && *presence.InTurn
	return domain.HandoffNoteReminderInput{
		State:             h.State,
		NoteSignalAckedAt: h.NoteSignalAckedAt,
		NoteRemindedAt:    h.NoteRemindedAt,
		LastBusyAt:        presence.LastBusyAt,
		Ended:             st.EndedAt != nil,
		Held:              st.HeldAt != nil,
		CreditPaused:      st.CreditPaused,
		AccountSuspended:  st.Suspended,
		HasDeliverer:      st.Deliverer == "connector",
		InTurn:            inTurn,
		ActivityState:     presence.ActivityState,
		PulseState:        presence.PulseState,
		Now:               now,
	}, st, nil
}

// claimAndSendHandoffNoteReminder performs the atomic claim plus breadcrumb
// insert in one transaction, then wakes the machine delivery channel.
func (s *OrchestrationService) claimAndSendHandoffNoteReminder(ctx context.Context, reminderRepo handoffNoteReminderRepository, h domain.Handoff, machineID int64, now time.Time) (bool, error) {
	if h.DueAt == nil || s.tx == nil {
		return false, nil
	}
	graceDueAt := domain.HandoffNoteReminderDueAt(*h.DueAt, now)
	line := domain.BuildHandoffNoteReminderLine(h.TriggerKind, graceDueAt)
	claimed := false
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var err error
		var one domain.Handoff
		one, claimed, err = reminderRepo.ClaimHandoffNoteReminder(txCtx, h.ID, now, graceDueAt)
		if err != nil || !claimed {
			return err
		}
		sid := one.SessionID
		_, err = s.repo.InsertSessionBreadcrumb(txCtx, one.AgentID, &sid, domain.BreadcrumbKindSignal, line, now)
		return err
	})
	if err != nil {
		return false, fmt.Errorf("send handoff note reminder for handoff %d: %w", h.ID, err)
	}
	if !claimed {
		return false, nil
	}
	s.publishHandoffNoteReminder(ctx, machineID, h.ID, h.SessionID, now)
	return true, nil
}

func (s *OrchestrationService) publishHandoffNoteReminder(ctx context.Context, machineID, handoffID, sessionID int64, now time.Time) {
	if s.bus == nil || machineID <= 0 {
		return
	}
	raw, _ := json.Marshal(map[string]any{
		"handoff_id": handoffID,
		"session_id": sessionID,
	})
	_ = s.bus.Publish(ctx, machineDeliveryChannel(machineID), ports.Event{
		Type:       "handoff.note_reminder",
		Payload:    raw,
		OccurredAt: now,
	})
}
