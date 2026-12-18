package app

import (
	"context"
	"encoding/json"

	"time"

	"agora/server/internal/domain"
)

// sweepThreadsWithoutAgent closes the open threads whose agents are all gone
// (domain.ShouldCloseForNoAgent). Each close, in one transaction, re-reads the
// thread's facts, ends its wake-ups, and writes one system line that names the
// wake-ups it cancelled: none is dropped silently.
func (s *WorkerService) sweepThreadsWithoutAgent(ctx context.Context, now time.Time) (int, []pendingThreadEvent, error) {
	candidates, err := s.repo.ListThreadPresenceFacts(ctx, 0)
	if err != nil {
		return 0, nil, err
	}
	var (
		count  int
		events []pendingThreadEvent
	)
	for _, c := range candidates {
		if !domain.ShouldCloseForNoAgent(c.Facts, now, s.cfg.NoAgentCloseAfter) {
			continue
		}
		closed, err := s.closeThreadWithoutAgent(ctx, c.ThreadID, now)
		if err != nil {
			return count, events, err
		}
		if !closed {
			continue
		}
		count++
		events = append(events, pendingThreadEvent{
			ThreadID:  c.ThreadID,
			EventType: "thread." + domain.ThreadEventClosedNoAgent,
			Payload: map[string]any{
				"thread_id": c.ThreadID,
				"state":     domain.ThreadStateClosed,
				"reason":    domain.ThreadClosedReasonNoAgent,
			},
		})
	}
	return count, events, nil
}

func (s *WorkerService) closeThreadWithoutAgent(ctx context.Context, threadID int64, now time.Time) (bool, error) {
	var closed bool
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		fresh, err := s.repo.ListThreadPresenceFacts(txCtx, threadID)
		if err != nil || len(fresh) != 1 || !domain.ShouldCloseForNoAgent(fresh[0].Facts, now, s.cfg.NoAgentCloseAfter) {
			return err
		}
		ok, err := s.repo.CloseThreadNoAgent(txCtx, threadID, now)
		if err != nil || !ok {
			return err
		}
		cancelled, err := s.repo.StopThreadWakeups(txCtx, threadID, "thread_closed", now)
		if err != nil {
			return err
		}
		evData, err := json.Marshal(noAgentCloseEventData(cancelled))
		if err != nil {
			return err
		}
		if _, _, err := s.repo.InsertSystemMessage(txCtx, threadID, domain.NoAgentCloseLine(cancelled), domain.ThreadEventClosedNoAgent, evData, nil, nil, now); err != nil {
			return err
		}
		closed = true
		return nil
	})
	return closed, err
}

func noAgentCloseEventData(cancelled []domain.CancelledWakeup) map[string]any {
	wakeups := make([]map[string]any, 0, len(cancelled))
	for _, w := range cancelled {
		wakeups = append(wakeups, map[string]any{"number": w.Number, "start": domain.WakeupStart(w.Body)})
	}
	return map[string]any{"reason": domain.ThreadClosedReasonNoAgent, "wakeups": wakeups}
}
