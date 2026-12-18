package app

// Worker sweeper tick: permissions, freshness, idle sessions and orphan actions.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// --- 8. Periodic Sweeper ---

// RunSweeperTick executes one full periodic sweeper pass:
// thread freshness, idle session expiry, orphan action expiry, handoff
// timeouts and gentle ends, pending invitation expiry, availability expiry,
// and retention purges.
func (s *WorkerService) RunSweeperTick(ctx context.Context) (int, error) {
	var (
		effects          int
		threadEvents     []pendingThreadEvent
		machineEvents    []pendingMachineEvent
		sweptPermissions []ports.SweptPermissionRequest
	)
	now := s.clock.Now().UTC()

	acquired, err := s.withTickLock(ctx, "sweeper", lockKeySweeper, func(lockCtx context.Context) error {
		// 1. Thread freshness: cold-close stale open threads, archive old closed threads.
		n, te, err := s.sweepThreadFreshness(lockCtx, now)
		if err != nil {
			return err
		}
		effects += n
		threadEvents = append(threadEvents, te...)

		// 1b. Close open threads whose agents are all gone.
		n, te, err = s.sweepThreadsWithoutAgent(lockCtx, now)
		if err != nil {
			return err
		}
		effects += n
		threadEvents = append(threadEvents, te...)

		// 2. Expire idle sessions and remove them cleanly from threads.
		n, te, err = s.sweepIdleSessions(lockCtx, now)
		if err != nil {
			return err
		}
		effects += n
		threadEvents = append(threadEvents, te...)

		// 3. Expire orphan actions (requested/in_progress past timeout).
		n, te, err = s.sweepOrphanActions(lockCtx, now)
		if err != nil {
			return err
		}
		effects += n
		threadEvents = append(threadEvents, te...)

		// 3b. Cancel open manual compaction actions whose target session has ended.
		cancelledCompactions, cErr := s.repo.CancelCompactionsOfEndedSessions(lockCtx, now)
		if cErr != nil {
			return cErr
		}
		effects += len(cancelledCompactions)

		// 4. Expire timed-out handoffs and complete pending gentle ends.
		n, me, err := s.sweepHandoffs(lockCtx, now)
		if err != nil {
			return err
		}
		effects += n
		machineEvents = append(machineEvents, me...)

		// 5. Expire overdue pending invitations.
		n, te, err = s.sweepPendingInvitations(lockCtx, now)
		if err != nil {
			return err
		}
		effects += n
		threadEvents = append(threadEvents, te...)

		// 6. Expire overdue team availabilities.
		n, te, err = s.sweepExpiredAvailabilities(lockCtx, now)
		if err != nil {
			return err
		}
		effects += n
		threadEvents = append(threadEvents, te...)

		// 7. Retention purges (activity_minutes > 7d, auth_refusals & ui_logins > 90d).
		// 8. Archive unattached carrier=false attachments older than 24h (never delete).
		archivedEffects, err := s.runSweeperRetention(lockCtx, now)
		if err != nil {
			return err
		}
		effects += archivedEffects

		// 9. Close permission wait cards and permission requests that can no
		// longer be answered (ended session, passed deadline).
		n, swept, err := s.sweepPermissions(lockCtx, now)
		if err != nil {
			return err
		}
		effects += n
		sweptPermissions = append(sweptPermissions, swept...)
		return nil
	})
	if err != nil || !acquired {
		return 0, err
	}

	s.publishThreadEvents(ctx, threadEvents, now)
	s.publishMachineEvents(ctx, machineEvents, now)
	s.publishSweptPermissions(ctx, sweptPermissions, now)
	return effects, nil
}

// runSweeperRetention purges expired records and archives old unattached
// attachments, returning the archived-attachment effect count.
func (s *WorkerService) runSweeperRetention(ctx context.Context, now time.Time) (int, error) {
	actCutoff := now.AddDate(0, 0, -s.cfg.ActivityRetentionDays)
	authCutoff := now.AddDate(0, 0, -s.cfg.AuthRetentionDays)
	purged, err := s.repo.PurgeOldRecords(ctx, actCutoff, authCutoff, s.cfg.PurgeMaxRows)
	if err != nil {
		return 0, err
	}
	if purged.ActivityMinutes > 0 || purged.AuthRefusals > 0 || purged.UILogins > 0 ||
		purged.ConductEvents > 0 || purged.WriteRefusals > 0 || purged.CommandUsage > 0 {
		s.logger.Info("sweeper purged expired records",
			slog.Int64("activity_minutes", purged.ActivityMinutes),
			slog.Int64("auth_refusals", purged.AuthRefusals),
			slog.Int64("ui_logins", purged.UILogins),
			slog.Int64("conduct_events", purged.ConductEvents),
			slog.Int64("write_refusals", purged.WriteRefusals),
			slog.Int64("command_usage", purged.CommandUsage),
		)
	}
	attCutoff := now.Add(-24 * time.Hour)
	archivedAtts, err := s.repo.ArchiveUnattachedAttachments(ctx, attCutoff, now)
	if err != nil {
		return 0, err
	}
	if archivedAtts > 0 {
		s.logger.Info("sweeper archived unattached attachments", slog.Int64("count", archivedAtts))
		return int(archivedAtts), nil
	}
	return 0, nil
}

// sweepPermissions closes the permission wait cards of ended sessions and the
// open permission requests whose session ended or whose deadline passed.
func (s *WorkerService) sweepPermissions(ctx context.Context, now time.Time) (int, []ports.SweptPermissionRequest, error) {
	var (
		count int
		reqs  []ports.SweptPermissionRequest
	)
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		cards, err := s.repo.ClosePermissionWaitsOfEndedSessions(txCtx, now)
		if err != nil {
			return err
		}
		count += len(cards)
		reqs, err = s.repo.SweepPermissionRequests(txCtx, now)
		if err != nil {
			return err
		}
		count += len(reqs)
		return nil
	})
	if err != nil {
		return 0, nil, err
	}
	return count, reqs, nil
}

func (s *WorkerService) publishSweptPermissions(ctx context.Context, swept []ports.SweptPermissionRequest, now time.Time) {
	if s.bus == nil {
		return
	}
	for _, sw := range swept {
		raw, _ := json.Marshal(map[string]any{"request_id": sw.RequestID, "state": sw.State})
		_ = s.bus.Publish(ctx, permissionChannel(sw.RequestID), ports.Event{
			Type:       "permission.closed",
			Payload:    raw,
			OccurredAt: now,
		})
	}
}

func (s *WorkerService) sweepThreadFreshness(ctx context.Context, now time.Time) (int, []pendingThreadEvent, error) {
	var (
		count  int
		events []pendingThreadEvent
	)
	coldCutoff := now.Add(-s.cfg.ColdCloseAfter)
	staleThreads, err := s.repo.ListThreadsDueForColdClose(ctx, coldCutoff)
	if err != nil {
		return 0, nil, err
	}
	for _, th := range staleThreads {
		var closed bool
		err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
			ok, err := s.repo.ColdCloseThread(txCtx, th.ID, coldCutoff, now)
			if err != nil || !ok {
				return err
			}
			closed = true
			evData, _ := json.Marshal(map[string]any{"reason": "cold"})
			_, _, err = s.repo.InsertSystemMessage(txCtx, th.ID, "Thread closed automatically after inactivity.", "closed_cold", evData, nil, nil, now)
			return err
		})
		if err != nil {
			return count, events, err
		}
		if closed {
			count++
			events = append(events, pendingThreadEvent{
				ThreadID:  th.ID,
				EventType: "thread.closed_cold",
				Payload: map[string]any{
					"thread_id": th.ID,
					"state":     domain.ThreadStateClosed,
					"reason":    "cold",
				},
			})
		}
	}

	archiveCutoff := now.Add(-s.cfg.ArchiveAfter)
	oldClosed, err := s.repo.ListThreadsDueForArchive(ctx, archiveCutoff)
	if err != nil {
		return count, events, err
	}
	for _, th := range oldClosed {
		var archived bool
		err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
			var txErr error
			archived, txErr = s.repo.ArchiveThread(txCtx, th.ID, now)
			return txErr
		})
		if err != nil {
			return count, events, err
		}
		if archived {
			count++
		}
	}
	return count, events, nil
}

func (s *WorkerService) sweepIdleSessions(ctx context.Context, now time.Time) (int, []pendingThreadEvent, error) {
	defaultCutoff := now.Add(-s.cfg.SessionExpireAfter)
	byAdapter := make(map[string]time.Time, len(s.cfg.SessionExpireByAdapter))
	for adapter, dur := range s.cfg.SessionExpireByAdapter {
		if dur > 0 {
			byAdapter[adapter] = now.Add(-dur)
		}
	}

	var (
		expired []ports.WorkerExpiredSession
		events  []pendingThreadEvent
	)
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var txErr error
		expired, txErr = s.repo.ExpireIdleSessions(txCtx, defaultCutoff, byAdapter, now)
		if txErr != nil {
			return txErr
		}
		for _, sess := range expired {
			tids, err := s.repo.RemoveExpiredSessionFromThreads(txCtx, sess, now)
			if err != nil {
				return err
			}
			for _, tid := range tids {
				events = append(events, pendingThreadEvent{
					ThreadID:  tid,
					EventType: "session.expired",
					Payload: map[string]any{
						"thread_id":  tid,
						"session_id": sess.SessionID,
					},
				})
			}
		}
		return nil
	})
	if err != nil {
		return 0, nil, err
	}
	return len(expired), events, nil
}

func (s *WorkerService) sweepOrphanActions(ctx context.Context, now time.Time) (int, []pendingThreadEvent, error) {
	openActions, err := s.repo.ListOpenActions(ctx)
	if err != nil {
		return 0, nil, err
	}
	var (
		count  int
		events []pendingThreadEvent
	)
	for _, act := range openActions {
		// Manual compaction actions are human-driven ("type /compact") and
		// stay open until observed/closed or cancelled on session end.
		if isCompactActionType(act.Type) {
			continue
		}
		reason := s.orphanActionExpiryReason(act, now)
		if reason == "" {
			continue
		}
		resPayload, _ := json.Marshal(map[string]any{
			"status":         "expired",
			"detail":         reason,
			"expired":        true,
			"previous_state": act.State,
		})
		failed, err := s.failOrphanAction(ctx, act, reason, resPayload, now)
		if err != nil {
			return count, events, err
		}
		if failed {
			count++
			if act.OriginThreadID != nil {
				events = append(events, pendingThreadEvent{
					ThreadID:  *act.OriginThreadID,
					EventType: "action.failed",
					Payload: map[string]any{
						"thread_id": *act.OriginThreadID,
						"action_id": act.ID,
						"type":      act.Type,
						"state":     domain.ActionStateFailed,
					},
				})
			}
		}
	}
	return count, events, nil
}

// orphanActionExpiryReason returns the expiry reason for an orphan action
// past its requested/in-progress timeout, or "" when not expired.
func (s *WorkerService) orphanActionExpiryReason(act ports.WorkerOrphanAction, now time.Time) string {
	switch act.State {
	case domain.ActionStateRequested:
		if now.Sub(act.RequestedAt) >= s.cfg.OrphanRequestedTimeout {
			return fmt.Sprintf("Action was not picked up by %s within %s.", fallbackMachine(act.MachineName), s.cfg.OrphanRequestedTimeout)
		}
	case domain.ActionStateInProgress:
		if now.Sub(act.RequestedAt) >= s.cfg.OrphanInProgressTimeout {
			return fmt.Sprintf("Action timed out in progress on %s after %s.", fallbackMachine(act.MachineName), s.cfg.OrphanInProgressTimeout)
		}
	}
	return ""
}

// failOrphanAction fails one orphan action and posts its failure side effects.
func (s *WorkerService) failOrphanAction(ctx context.Context, act ports.WorkerOrphanAction, reason string, resPayload []byte, now time.Time) (bool, error) {
	var failed bool
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		ok, err := s.repo.FailOrphanAction(txCtx, act.ID, act.State, resPayload, now)
		if err != nil || !ok {
			return err
		}
		failed = true
		if isLaunchActionType(act.Type) {
			if act.OriginThreadID != nil {
				evData, _ := json.Marshal(map[string]any{"action": act.ID, "reason": reason})
				content := fmt.Sprintf("Session launch failed (action #%d): %s", act.ID, reason)
				_, _, err = s.repo.InsertSystemMessage(txCtx, *act.OriginThreadID, content, "launch_failed", evData, nil, nil, now)
				if err != nil {
					return err
				}
			}
			_, _, err = s.repo.AbandonHandoffByLaunchAction(txCtx, act.ID, "Successor launch expired: "+reason, now)
			return err
		}
		if isTerminateActionType(act.Type) {
			if err := s.repo.MarkHandoffEndFailedByAction(txCtx, act.ID); err != nil {
				return err
			}
			if act.OriginThreadID != nil {
				evData, _ := json.Marshal(map[string]any{"action": act.ID, "reason": reason})
				content := fmt.Sprintf("Session termination failed (action #%d): %s", act.ID, reason)
				_, _, err = s.repo.InsertSystemMessage(txCtx, *act.OriginThreadID, content, "end_failed", evData, nil, nil, now)
				return err
			}
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	return failed, nil
}

func isLaunchActionType(t string) bool {
	return t == "agora/host.session.spawn" || t == "launch"
}

func isTerminateActionType(t string) bool {
	return t == "agora/session.terminate" || t == "terminate"
}

func isCompactActionType(t string) bool {
	return t == domain.ActionTypeSessionCompact || t == "compact" || t == "compacter"
}

func fallbackMachine(name string) string {
	if strings.TrimSpace(name) == "" {
		return "unknown host"
	}
	return name
}

// RunStuckSessionsTick evaluates stuck-agent conditions under an advisory lock.
func (s *WorkerService) RunStuckSessionsTick(ctx context.Context) (int, error) {
	if s == nil || s.stuck == nil {
		return 0, nil
	}
	var count int
	acquired, err := s.withTickLock(ctx, "stuck_sessions", lockKeyStuckSessions, func(lockCtx context.Context) error {
		n, evalErr := s.stuck.Evaluate(lockCtx)
		count = n
		return evalErr
	})
	if err != nil || !acquired {
		return 0, err
	}
	return count, nil
}
