package app

// Worker wakeups, gateways and secrets ticks.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// RunWakeupsTick stops wakeups on closed/archived threads and atomically claims
// and fires all active wakeups whose next_fire_at <= now.
func (s *WorkerService) RunWakeupsTick(ctx context.Context) (int, error) {
	var (
		total          int
		events         []pendingThreadEvent
		firedThreadIDs []int64
	)
	now := s.clock.Now().UTC()

	acquired, err := s.withTickLock(ctx, "wakeups", lockKeyWakeups, func(lockCtx context.Context) error {
		stoppedCount, stoppedEvents, err := s.stopWakeupsOnClosedThreads(lockCtx, now)
		if err != nil {
			return err
		}
		total += stoppedCount
		events = append(events, stoppedEvents...)
		firedCount, firedIDs, firedEvents, err := s.processDueWakeups(lockCtx, now)
		if err != nil {
			return err
		}
		total += firedCount
		firedThreadIDs = append(firedThreadIDs, firedIDs...)
		events = append(events, firedEvents...)
		return nil
	})
	if err != nil || !acquired {
		return 0, err
	}

	s.publishThreadEvents(ctx, events, now)
	s.wakeHibernatedThreadsOnWakeups(ctx, firedThreadIDs)
	return total, nil
}

// stopWakeupsOnClosedThreads stops active wakeups left on closed/archived threads.
func (s *WorkerService) stopWakeupsOnClosedThreads(ctx context.Context, now time.Time) (int, []pendingThreadEvent, error) {
	closedRows, err := s.repo.ListWakeupsOnClosedThreads(ctx)
	if err != nil {
		return 0, nil, err
	}
	total := 0
	var events []pendingThreadEvent
	for _, w := range closedRows {
		reason := "thread_closed"
		if w.ThreadState == domain.ThreadStateArchived {
			reason = "thread_archived"
		}
		var stopped bool
		err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
			ok, err := s.repo.StopWakeup(txCtx, w.ID, domain.WakeupStateStopped, reason, now)
			if err != nil || !ok {
				return err
			}
			stopped = true
			if w.ThreadState != domain.ThreadStateArchived {
				evData, _ := json.Marshal(map[string]any{
					"what":   "stopped",
					"n":      w.Number,
					"reason": reason,
				})
				content := fmt.Sprintf("Wake-up #%d stopped (%s).", w.Number, reason)
				_, _, err = s.repo.InsertSystemMessage(txCtx, w.ThreadID, content, "wake", evData, nil, nil, now)
			}
			return err
		})
		if err != nil {
			return total, events, err
		}
		if stopped {
			total++
			events = append(events, pendingThreadEvent{
				ThreadID:  w.ThreadID,
				EventType: "wakeup.stopped",
				Payload: map[string]any{
					"thread_id": w.ThreadID,
					"wakeup_id": w.ID,
					"number":    w.Number,
					"reason":    reason,
				},
			})
		}
	}
	return total, events, nil
}

// dueWakeupOutcome is the result of processing one due wakeup row.
type dueWakeupOutcome struct {
	totalDelta    int
	event         *pendingThreadEvent
	firedThreadID int64
}

// processDueWakeups atomically claims and processes due wakeups.
func (s *WorkerService) processDueWakeups(ctx context.Context, now time.Time) (int, []int64, []pendingThreadEvent, error) {
	var (
		total          int
		firedThreadIDs []int64
		events         []pendingThreadEvent
	)
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		due, err := s.repo.ClaimDueWakeups(txCtx, now, s.cfg.WakeupBatchLimit)
		if err != nil {
			return err
		}
		for _, w := range due {
			outcome, err := s.processDueWakeup(txCtx, w, now)
			if err != nil {
				return err
			}
			total += outcome.totalDelta
			if outcome.firedThreadID != 0 {
				firedThreadIDs = append(firedThreadIDs, outcome.firedThreadID)
			}
			if outcome.event != nil {
				events = append(events, *outcome.event)
			}
		}
		return nil
	})
	if err != nil {
		return 0, nil, nil, err
	}
	return total, firedThreadIDs, events, nil
}

// processDueWakeup stops or fires one claimed due wakeup row.
func (s *WorkerService) processDueWakeup(txCtx context.Context, w ports.WorkerWakeupRow, now time.Time) (dueWakeupOutcome, error) {
	if w.ThreadState != domain.ThreadStateOpen {
		reason := "thread_closed"
		if w.ThreadState == domain.ThreadStateArchived {
			reason = "thread_archived"
		}
		ok, err := s.repo.StopWakeup(txCtx, w.ID, domain.WakeupStateStopped, reason, now)
		if err != nil {
			return dueWakeupOutcome{}, err
		}
		if ok {
			return dueWakeupOutcome{totalDelta: 1}, nil
		}
		return dueWakeupOutcome{}, nil
	}
	recipients, err := s.repo.CountWakeupRecipients(txCtx, w.ThreadID)
	if err != nil {
		return dueWakeupOutcome{}, err
	}
	if recipients == 0 {
		return s.stopWakeupWithoutRecipients(txCtx, w, now)
	}
	return s.fireDueWakeup(txCtx, w, recipients, now)
}

// stopWakeupWithoutRecipients stops a due wakeup with no recipients left.
func (s *WorkerService) stopWakeupWithoutRecipients(txCtx context.Context, w ports.WorkerWakeupRow, now time.Time) (dueWakeupOutcome, error) {
	const reason = "missing_recipient"
	ok, err := s.repo.StopWakeup(txCtx, w.ID, domain.WakeupStateStopped, reason, now)
	if err != nil {
		return dueWakeupOutcome{}, err
	}
	if !ok {
		return dueWakeupOutcome{}, nil
	}
	evData, _ := json.Marshal(map[string]any{
		"what":   "stopped",
		"n":      w.Number,
		"reason": reason,
	})
	content := fmt.Sprintf("Wake-up #%d stopped (no recipients left to deliver to).", w.Number)
	if _, _, err := s.repo.InsertSystemMessage(txCtx, w.ThreadID, content, "wake", evData, nil, nil, now); err != nil {
		return dueWakeupOutcome{}, err
	}
	return dueWakeupOutcome{
		totalDelta: 1,
		event: &pendingThreadEvent{
			ThreadID:  w.ThreadID,
			EventType: "wakeup.stopped",
			Payload: map[string]any{
				"thread_id": w.ThreadID,
				"wakeup_id": w.ID,
				"number":    w.Number,
				"reason":    reason,
			},
		},
	}, nil
}

// fireDueWakeup delivers one due wakeup occurrence and reschedules or ends it.
func (s *WorkerService) fireDueWakeup(txCtx context.Context, w ports.WorkerWakeupRow, recipients int, now time.Time) (dueWakeupOutcome, error) {
	nextFire := computeNextWakeupFire(w, now, s.cfg.Location)
	newState := domain.WakeupStateActive
	endReason := ""
	if nextFire == nil {
		newState = domain.WakeupStateDone
		endReason = "completed"
	}
	evPayload := map[string]any{
		"what":         "occurrence",
		"n":            w.Number,
		"text":         w.Body,
		"who":          w.SetByHandle,
		"delivered_to": recipients,
	}
	if nextFire != nil {
		evPayload["next_fire_at"] = nextFire.UTC().Format(time.RFC3339)
	}
	evBytes, _ := json.Marshal(evPayload)
	content := fmt.Sprintf("Wake-up #%d (set by %s): %s", w.Number, w.SetByHandle, w.Body)
	msgID, inserted, err := s.repo.InsertSystemMessage(txCtx, w.ThreadID, content, "wake", evBytes, nil, nil, now)
	if err != nil {
		return dueWakeupOutcome{}, err
	}
	if !inserted {
		return dueWakeupOutcome{}, nil
	}
	if err := s.repo.MarkWakeupFired(txCtx, w.ID, msgID, recipients, nextFire, newState, endReason, now); err != nil {
		return dueWakeupOutcome{}, err
	}
	return dueWakeupOutcome{
		totalDelta:    1,
		firedThreadID: w.ThreadID,
		event: &pendingThreadEvent{
			ThreadID:  w.ThreadID,
			EventType: "message.created",
			Payload: map[string]any{
				"thread_id":  w.ThreadID,
				"message_id": msgID,
				"wakeup_id":  w.ID,
				"number":     w.Number,
				"state":      newState,
				"event":      "wake",
			},
		},
	}, nil
}

// wakeHibernatedThreadsOnWakeups wakes hibernated handoffs on fired threads.
func (s *WorkerService) wakeHibernatedThreadsOnWakeups(ctx context.Context, firedThreadIDs []int64) {
	if s.warmHibernate == nil || len(firedThreadIDs) == 0 {
		return
	}
	seenThreads := make(map[int64]struct{}, len(firedThreadIDs))
	for _, tid := range firedThreadIDs {
		if _, dup := seenThreads[tid]; dup {
			continue
		}
		seenThreads[tid] = struct{}{}
		if _, wakeErr := s.warmHibernate.WakeHibernatedHandoffsForThread(ctx, tid, nil); wakeErr != nil {
			s.logger.Warn("wake hibernated handoffs on scheduled wakeup failed",
				slog.Int64("thread_id", tid),
				slog.String("error", wakeErr.Error()),
			)
		}
	}
}

func computeNextWakeupFire(w ports.WorkerWakeupRow, now time.Time, loc *time.Location) *time.Time {
	return domain.ComputeNextWakeupFire(w.FirstFireAt, w.IntervalSeconds, w.Days, w.EndsAt, now, loc)
}

// --- 2. Gateways Loop ---

// RunGatewaysTick posts pre-expiry warnings and expiry closing lines for
// external guest gateways and publishes EventBus notifications.
func (s *WorkerService) RunGatewaysTick(ctx context.Context) (int, error) {
	var (
		count  int
		events []pendingThreadEvent
	)
	now := s.clock.Now().UTC()
	horizon := now.Add(61 * time.Minute)
	since := now.Add(-24 * time.Hour)

	acquired, err := s.withTickLock(ctx, "gateways", lockKeyGateways, func(lockCtx context.Context) error {
		rows, err := s.repo.ListGatewaysToWatch(lockCtx, horizon, since)
		if err != nil {
			return err
		}
		for _, gw := range rows {
			delta, event, err := s.processGatewayRow(lockCtx, gw, now)
			if err != nil {
				return err
			}
			count += delta
			if event != nil {
				events = append(events, *event)
			}
		}
		return nil
	})
	if err != nil || !acquired {
		return 0, err
	}

	s.publishThreadEvents(ctx, events, now)
	return count, nil
}

// processGatewayRow posts the expiry or expiring-soon notice for one gateway.
func (s *WorkerService) processGatewayRow(ctx context.Context, gw ports.WorkerGatewayRow, now time.Time) (int, *pendingThreadEvent, error) {
	remaining := gw.ExpiresAt.Sub(now)
	deadlineStr := gw.ExpiresAt.UTC().Format(time.RFC3339)
	if remaining <= 0 {
		return s.expireGatewayRow(ctx, gw, deadlineStr, now)
	}
	if gw.ActivatedAt != nil && remaining <= gatewayNoticeWindow(gw.CreatedAt, gw.ExpiresAt) {
		return s.warnGatewayRow(ctx, gw, remaining, deadlineStr, now)
	}
	return 0, nil, nil
}

// expireGatewayRow posts the expired closing line for one gateway.
func (s *WorkerService) expireGatewayRow(ctx context.Context, gw ports.WorkerGatewayRow, deadlineStr string, now time.Time) (int, *pendingThreadEvent, error) {
	posted, err := s.repo.GatewayNoticeAlreadyPosted(ctx, gw.ThreadID, gw.ID, "expired", gw.ExpiresAt)
	if err != nil {
		return 0, nil, err
	}
	if posted {
		return 0, nil, nil
	}
	evData, _ := json.Marshal(map[string]any{
		"by":           "gateway",
		"gateway":      gw.ID,
		"who":          gw.Name,
		"stage":        "expired",
		"deadline":     deadlineStr,
		"never_joined": gw.ActivatedAt == nil,
	})
	content := fmt.Sprintf("Guest gateway %q expired.", gw.Name)
	if gw.ActivatedAt == nil {
		content = fmt.Sprintf("Guest gateway %q expired before the guest joined.", gw.Name)
	}
	var msgID int64
	var inserted bool
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var txErr error
		msgID, inserted, txErr = s.repo.InsertSystemMessage(txCtx, gw.ThreadID, content, "removed", evData, &gw.AgentID, nil, now)
		return txErr
	})
	if err != nil {
		return 0, nil, err
	}
	if !inserted {
		return 0, nil, nil
	}
	return 1, &pendingThreadEvent{
		ThreadID:  gw.ThreadID,
		EventType: "gateway.expired",
		Payload: map[string]any{
			"thread_id":  gw.ThreadID,
			"gateway_id": gw.ID,
			"message_id": msgID,
			"state":      "expired",
		},
	}, nil
}

// warnGatewayRow posts the expiring-soon warning for one gateway.
func (s *WorkerService) warnGatewayRow(ctx context.Context, gw ports.WorkerGatewayRow, remaining time.Duration, deadlineStr string, now time.Time) (int, *pendingThreadEvent, error) {
	posted, err := s.repo.GatewayNoticeAlreadyPosted(ctx, gw.ThreadID, gw.ID, "soon", gw.ExpiresAt)
	if err != nil {
		return 0, nil, err
	}
	if posted {
		return 0, nil, nil
	}
	evData, _ := json.Marshal(map[string]any{
		"by":       "gateway",
		"gateway":  gw.ID,
		"who":      gw.Name,
		"stage":    "soon",
		"deadline": deadlineStr,
	})
	mins := max(1, int(math.Round(remaining.Minutes())))
	content := fmt.Sprintf("Guest gateway %q expires in %d min.", gw.Name, mins)
	var msgID int64
	var inserted bool
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var txErr error
		msgID, inserted, txErr = s.repo.InsertSystemMessage(txCtx, gw.ThreadID, content, "invited", evData, &gw.AgentID, nil, now)
		return txErr
	})
	if err != nil {
		return 0, nil, err
	}
	if !inserted {
		return 0, nil, nil
	}
	return 1, &pendingThreadEvent{
		ThreadID:  gw.ThreadID,
		EventType: "gateway.expiring_soon",
		Payload: map[string]any{
			"thread_id":  gw.ThreadID,
			"gateway_id": gw.ID,
			"message_id": msgID,
		},
	}, nil
}

func gatewayNoticeWindow(createdAt, expiresAt time.Time) time.Duration {
	if expiresAt.Sub(createdAt) >= 4*time.Hour {
		return time.Hour
	}
	return 15 * time.Minute
}

// --- 3. Secrets Loop ---

// RunSecretsTick erases secret_plaintexts whose 24 h deadline has passed, whose
// parent message was deleted, or whose recipients have all received or ended.
func (s *WorkerService) RunSecretsTick(ctx context.Context) (int, error) {
	var count int
	now := s.clock.Now().UTC()

	acquired, err := s.withTickLock(ctx, "secrets", lockKeySecrets, func(lockCtx context.Context) error {
		candidates, err := s.repo.ListPendingSecrets(lockCtx)
		if err != nil {
			return err
		}
		for _, c := range candidates {
			reason := secretEraseReason(c, now)
			if reason == "" {
				continue
			}
			var erased bool
			err := s.tx.WithinTx(lockCtx, func(txCtx context.Context) error {
				var txErr error
				erased, txErr = s.repo.EraseSecret(txCtx, c.ID, reason, now)
				return txErr
			})
			if err != nil {
				return err
			}
			if erased {
				count++
			}
		}
		return nil
	})
	if err != nil || !acquired {
		return 0, err
	}
	return count, nil
}

func secretEraseReason(c ports.WorkerSecretCandidate, now time.Time) string {
	if c.MessageDeleted {
		return "message_deleted"
	}
	if !c.ExpiresAt.After(now) {
		return "timeout"
	}
	if c.TotalCount > 0 && c.ReceivedCount >= c.TotalCount {
		return "delivered"
	}
	if c.TotalCount > 0 && c.OpenPending == 0 {
		return "sessions_closed"
	}
	return ""
}

// --- 4. Credit Failover Loop ---
