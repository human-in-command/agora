package app

// Worker sweeper handoffs, invitations, availabilities and event publishing.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"odea/server/internal/domain"
	"odea/server/internal/ports"
	"odea/shared/apiv3"
)

func (s *WorkerService) sweepHandoffs(ctx context.Context, now time.Time) (int, []pendingMachineEvent, error) {
	// Handoff-note reminders run before overdue abandonment so the 90s idle
	// fallback (and its one-time due_at grace) can still save a handoff
	// whose deadline is about to expire.
	reminded := s.sweepHandoffNoteReminders(ctx)
	count, err := s.abandonOverdueActiveHandoffs(ctx, now)
	count += reminded
	if err != nil {
		return count, nil, err
	}
	finished, machineEvents, err := s.finishPendingHandoffEnds(ctx, now)
	count += finished
	if err != nil {
		return count, machineEvents, err
	}
	return count, machineEvents, nil
}

// sweepHandoffNoteReminders sends every due handoff-note reminder through
// the orchestration service. A failure is logged and retried next tick; it
// never blocks the overdue sweep that follows.
func (s *WorkerService) sweepHandoffNoteReminders(ctx context.Context) int {
	if s.handoffNoteReminder == nil {
		return 0
	}
	n, err := s.handoffNoteReminder.SweepHandoffNoteReminders(ctx)
	if err != nil {
		s.logger.Warn("handoff note reminder sweep failed",
			slog.Int("sent", n),
			slog.String("error", err.Error()),
		)
		return n
	}
	return n
}

// abandonOverdueActiveHandoffs abandons overdue or broken active handoffs.
func (s *WorkerService) abandonOverdueActiveHandoffs(ctx context.Context, now time.Time) (int, error) {
	activeHandoffs, err := s.repo.ListActiveHandoffs(ctx)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, h := range activeHandoffs {
		reason, silent, skip, rescued := s.activeHandoffAbandonDecision(ctx, h, now)
		if skip {
			if rescued {
				count++
			}
			continue
		}
		if reason == "" {
			continue
		}
		abandoned, err := s.abandonActiveHandoff(ctx, h, reason, silent, now)
		if err != nil {
			return count, err
		}
		if abandoned {
			count++
		}
	}
	return count, nil
}

// activeHandoffAbandonDecision decides why an active handoff is abandoned,
// or that the sweep must skip it after a successful rescue attempt.
func (s *WorkerService) activeHandoffAbandonDecision(ctx context.Context, h ports.WorkerActiveHandoff, now time.Time) (reason string, silent, skip, rescued bool) {
	if h.State == domain.HandoffStateNote && h.SessionEnded {
		// The session is already closed: silently cancel the pending
		// handoff_note handoff without notifying the operator that it
		// "remains in place".
		return "Session ended before depositing its handoff note.", true, false, false
	}
	if h.DueAt != nil && !h.DueAt.After(now) {
		if h.State == domain.HandoffStateNote {
			// A manual handoff still waiting for its note on an open
			// session is rescued with a no-note emergency successor
			// instead of being abandoned; anything else falls through.
			if handled, rescued := s.tryRescueExpiredManualHandoff(ctx, h); handled {
				return "", false, true, rescued
			}
			return "Handoff note deadline expired.", false, false, false
		}
		return "Successor session declaration deadline expired.", false, false, false
	}
	if h.State == domain.HandoffStateLaunch && (h.ActionState == domain.ActionStateFailed || h.ActionState == domain.ActionStateRejected || h.ActionState == domain.ActionStateCancelled) {
		return fmt.Sprintf("Successor launch action ended in state %s.", h.ActionState), false, false, false
	}
	if domain.LaunchCompletedWithoutSession(h.ActionState, h.ActionResult) {
		// A finished launch that declared no successor session left the
		// relay with nothing to wait for: fail it now, not on its deadline.
		return "Successor launch action completed without declaring a session.", false, false, false
	}
	return "", false, false, false
}

// abandonActiveHandoff abandons one active handoff in a transaction.
func (s *WorkerService) abandonActiveHandoff(ctx context.Context, h ports.WorkerActiveHandoff, reason string, silent bool, now time.Time) (bool, error) {
	var abandoned bool
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		if silent {
			ok, err := s.repo.SilentlyCancelHandoff(txCtx, h.ID, reason, now)
			if err != nil || !ok {
				return err
			}
			abandoned = true
			return nil
		}
		ok, err := s.repo.AbandonHandoff(txCtx, h.ID, reason, now)
		if err != nil || !ok {
			return err
		}
		abandoned = true
		if !h.SessionEnded {
			line := fmt.Sprintf("Handoff #%d abandoned: %s", h.ID, reason)
			_, err = s.repo.InsertBreadcrumb(txCtx, h.AgentID, &h.SessionID, nil, domain.BreadcrumbKindSignal, line, nil, now)
		}
		return err
	})
	if err != nil {
		return false, err
	}
	return abandoned, nil
}

// finishPendingHandoffEnds finishes pending gentle ends for completed handoffs.
func (s *WorkerService) finishPendingHandoffEnds(ctx context.Context, now time.Time) (int, []pendingMachineEvent, error) {
	pendingEnds, err := s.repo.ListPendingHandoffEnds(ctx)
	if err != nil {
		return 0, nil, err
	}
	count := 0
	var machineEvents []pendingMachineEvent
	for _, pe := range pendingEnds {
		done, act, err := s.finishPendingHandoffEnd(ctx, pe, now)
		if err != nil {
			return count, machineEvents, err
		}
		if done {
			count++
			if act.ID > 0 {
				machineEvents = append(machineEvents, pendingMachineEvent{
					MachineID: pe.MachineID,
					EventType: "action.created",
					Payload: map[string]any{
						"action_id":  act.ID,
						"machine_id": pe.MachineID,
						"type":       act.Type,
					},
				})
			}
		}
	}
	return count, machineEvents, nil
}

// finishPendingHandoffEnd completes one pending gentle end unless the session
// is still working in its turn.
func (s *WorkerService) finishPendingHandoffEnd(ctx context.Context, pe ports.WorkerPendingHandoffEnd, now time.Time) (bool, domain.Action, error) {
	force := now.Sub(pe.WaitEndsAt) >= s.cfg.HandoffGentleEndMaxWait
	if !pe.SessionEnded && !force && s.ephemeral != nil {
		if pres, err := s.ephemeral.GetPresence(ctx, pe.SessionID); err == nil && pres != nil && pres.InTurn != nil && *pres.InTurn {
			return false, domain.Action{}, nil
		}
	}
	var (
		done bool
		act  domain.Action
	)
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		if pe.SessionEnded {
			ok, err := s.repo.CompletePendingHandoffEnd(txCtx, pe.ID, "closed", nil)
			done = ok
			return err
		}
		if pe.LaunchedByAgora {
			return s.launchPendingHandoffEnd(txCtx, pe, now, &act, &done)
		}
		ok, err := s.repo.CompletePendingHandoffEnd(txCtx, pe.ID, "marked", nil)
		if err != nil || !ok {
			return err
		}
		done = true
		line := fmt.Sprintf("Session handed off (handoff #%d completed).", pe.ID)
		_, err = s.repo.InsertBreadcrumb(txCtx, pe.AgentID, &pe.SessionID, nil, domain.BreadcrumbKindSignal, line, nil, now)
		return err
	})
	if err != nil {
		return false, domain.Action{}, err
	}
	return done, act, nil
}

// launchPendingHandoffEnd terminates a launched-by-Agora predecessor and
// completes its pending gentle end as terminated.
func (s *WorkerService) launchPendingHandoffEnd(txCtx context.Context, pe ports.WorkerPendingHandoffEnd, now time.Time, act *domain.Action, done *bool) error {
	var (
		parentActionID *int64
		spawnActPtr    *domain.Action
	)
	if spawnAct, spawnErr := s.repo.FindSpawnActionForSession(txCtx, pe.SessionID, pe.MachineID, pe.SessionKey); spawnErr == nil {
		pid := spawnAct.ID
		parentActionID = &pid
		spawnCopy := spawnAct
		spawnActPtr = &spawnCopy
	}
	params, pErr := marshalTerminateActionParams(terminatePayloadInput{
		MachineID:  pe.MachineID,
		SessionID:  pe.SessionID,
		Tool:       inferSessionTool(pe.Adapter, pe.AgentType),
		SessionKey: pe.SessionKey,
		Code:       pe.Code,
		PID:        pe.PID,
		CWD:        pe.CWD,
		EndReason:  apiv3.SessionEndHandoff,
		HandoffID:  pe.ID,
		SpawnAct:   spawnActPtr,
	})
	if pErr != nil {
		return pErr
	}
	var txErr error
	*act, txErr = s.repo.CreateWorkerAction(txCtx, domain.Action{
		Type:            domain.ActionTypeSessionTerminate,
		TargetSessionID: &pe.SessionID,
		RequesterKind:   "operator",
		RequesterHandle: "Odea",
		OriginThreadID:  pe.OriginThreadID,
		ParentActionID:  parentActionID,
		Depth:           1,
		State:           domain.ActionStateRequested,
		Parameters:      params,
		RequestedAt:     now,
	})
	if txErr != nil {
		return txErr
	}
	ok, err := s.repo.CompletePendingHandoffEnd(txCtx, pe.ID, "terminated", &act.ID)
	*done = ok
	return err
}

// tryRescueExpiredManualHandoff attempts the no-note emergency rescue of an
// expired manual handoff_note handoff on an open session. handled=true means
// the sweep must skip the handoff entirely: rescued=true when the emergency
// successor launch was requested, rescued=false when a concurrent note deposit
// or session end won the race. handled=false (no rescuer wired, or rescue
// error) means the sweep falls back to abandoning the handoff.
func (s *WorkerService) tryRescueExpiredManualHandoff(ctx context.Context, h ports.WorkerActiveHandoff) (handled, rescued bool) {
	if h.SessionEnded || h.TriggerKind != domain.HandoffTriggerManual || s.handoffRescuer == nil {
		return false, false
	}
	rescued, rErr := s.handoffRescuer.RescueExpiredManualHandoff(ctx, h.ID)
	if rErr == nil {
		return true, rescued
	}
	s.logger.Warn("expired manual handoff rescue failed, abandoning",
		slog.Int64("handoff_id", h.ID),
		slog.String("error", rErr.Error()),
	)
	return false, false
}

func (s *WorkerService) sweepPendingInvitations(ctx context.Context, now time.Time) (int, []pendingThreadEvent, error) {
	due, err := s.repo.ListDuePendingInvitations(ctx, now)
	if err != nil {
		return 0, nil, err
	}
	var (
		count  int
		events []pendingThreadEvent
	)
	for _, inv := range due {
		var expired bool
		err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
			ok, err := s.repo.ExpirePendingInvitation(txCtx, inv.ID, now)
			if err != nil || !ok {
				return err
			}
			expired = true
			if inv.ThreadState != domain.ThreadStateArchived {
				evData, _ := json.Marshal(map[string]any{
					"by":       inv.InvitedByKind,
					"who":      inv.InvitedByLabel,
					"invitee":  inv.AgentHandle,
					"agent_id": inv.AgentID,
					"pending":  "expired",
				})
				content := fmt.Sprintf("Pending invitation for %s expired without a session.", inv.AgentHandle)
				_, _, err = s.repo.InsertSystemMessage(txCtx, inv.ThreadID, content, "invited", evData, nil, nil, now)
			}
			return err
		})
		if err != nil {
			return count, events, err
		}
		if expired {
			count++
			events = append(events, pendingThreadEvent{
				ThreadID:  inv.ThreadID,
				EventType: "invitation.expired",
				Payload: map[string]any{
					"thread_id":     inv.ThreadID,
					"invitation_id": inv.ID,
				},
			})
		}
	}
	return count, events, nil
}

func (s *WorkerService) sweepExpiredAvailabilities(ctx context.Context, now time.Time) (int, []pendingThreadEvent, error) {
	expiredRows, err := s.repo.ListExpiredAvailabilities(ctx, now)
	if err != nil {
		return 0, nil, err
	}
	var (
		count  int
		events []pendingThreadEvent
	)
	for _, av := range expiredRows {
		var (
			tids []int64
			done bool
		)
		err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
			var txErr error
			tids, done, txErr = s.repo.ExpireAvailability(txCtx, av, now)
			return txErr
		})
		if err != nil {
			return count, events, err
		}
		if done {
			count++
			for _, tid := range tids {
				events = append(events, pendingThreadEvent{
					ThreadID:  tid,
					EventType: "availability.expired",
					Payload: map[string]any{
						"thread_id":       tid,
						"availability_id": av.ID,
					},
				})
			}
		}
	}
	return count, events, nil
}

// --- EventBus Fan-Out Helpers ---

func (s *WorkerService) publishThreadEvents(ctx context.Context, events []pendingThreadEvent, at time.Time) {
	if s.bus == nil || len(events) == 0 {
		return
	}
	for _, ev := range events {
		raw, err := json.Marshal(ev.Payload)
		if err != nil || len(raw) > apiv3.EventPayloadMaxBytes {
			continue
		}
		for _, ch := range s.threadEventChannels(ctx, ev.ThreadID) {
			_ = s.bus.Publish(ctx, ch, ports.Event{
				Channel:    ch,
				Type:       ev.EventType,
				Payload:    raw,
				OccurredAt: at,
			})
		}
	}
}

// threadEventChannels returns the thread channel plus its audience channels.
func (s *WorkerService) threadEventChannels(ctx context.Context, threadID int64) []string {
	channels := []string{fmt.Sprintf("thread_%d", threadID)}
	aud, err := s.repo.GetThreadAudience(ctx, threadID)
	if err != nil {
		return channels
	}
	for _, mid := range aud.MachineIDs {
		if mid > 0 {
			channels = append(channels, fmt.Sprintf("machine_%d", mid))
		}
	}
	for _, uid := range aud.UserIDs {
		if uid > 0 {
			channels = append(channels, fmt.Sprintf("user_%d", uid))
		}
	}
	if aud.TeamID != nil && *aud.TeamID > 0 {
		channels = append(channels, fmt.Sprintf("team_%d", *aud.TeamID))
	}
	return channels
}

func (s *WorkerService) publishMachineEvents(ctx context.Context, events []pendingMachineEvent, at time.Time) {
	if s.bus == nil || len(events) == 0 {
		return
	}
	for _, ev := range events {
		if ev.MachineID <= 0 {
			continue
		}
		raw, err := json.Marshal(ev.Payload)
		if err != nil || len(raw) > apiv3.EventPayloadMaxBytes {
			continue
		}
		channels := []string{
			actionChannel(ev.MachineID),
			connectorChannel(ev.MachineID),
		}
		if ev.DeliveryOnly {
			channels = []string{machineDeliveryChannel(ev.MachineID)}
		}
		for _, ch := range channels {
			_ = s.bus.Publish(ctx, ch, ports.Event{
				Channel:    ch,
				Type:       ev.EventType,
				Payload:    raw,
				OccurredAt: at,
			})
		}
	}
}
