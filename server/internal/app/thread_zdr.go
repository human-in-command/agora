package app

import (
	"context"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// RunThreadZDRTick writes in each thread the lines of domain/thread_zdr.go that are due:
// a session arrived, or the owner set a mark.
func (s *WorkerService) RunThreadZDRTick(ctx context.Context) (int, error) {
	repo, ok := s.repo.(ports.ThreadZDRNoticeRepository)
	if !ok {
		return 0, nil
	}
	now := s.clock.Now().UTC()
	var events []pendingThreadEvent
	acquired, err := s.withTickLock(ctx, "thread_zdr", lockKeyThreadZDR, func(lockCtx context.Context) error {
		owners, err := repo.ListClientZDROwners(lockCtx)
		if err != nil {
			return err
		}
		for _, owner := range owners {
			posted, err := s.postThreadZDRNotices(lockCtx, repo, owner)
			events = append(events, posted...)
			if err != nil {
				return err
			}
		}
		return nil
	})
	if acquired {
		s.publishThreadEvents(ctx, events, now)
	}
	return len(events), err
}

func (s *WorkerService) postThreadZDRNotices(ctx context.Context, repo ports.ThreadZDRNoticeRepository, ownerUserID int64) ([]pendingThreadEvent, error) {
	state, err := repo.LoadThreadZDR(ctx, ownerUserID, ports.ThreadZDRScope{})
	if err != nil || state == nil {
		return nil, err
	}
	notices := state.Notices()
	if len(notices) == 0 {
		return nil, nil
	}
	var threadIDs []int64
	for _, n := range notices {
		threadIDs = append(threadIDs, n.ThreadID)
	}
	written, err := repo.ListThreadZDRNotices(ctx, threadIDs)
	if err != nil {
		return nil, err
	}
	var events []pendingThreadEvent
	now := s.clock.Now().UTC()
	for _, n := range notices {
		if n.Said(written) {
			continue
		}
		var (
			msgID    int64
			inserted bool
		)
		if err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
			var txErr error
			msgID, inserted, txErr = s.repo.InsertSystemMessage(txCtx, n.ThreadID, n.Line(), "invited", n.EventData(), nil, nil, now)
			return txErr
		}); err != nil {
			return events, err
		}
		if inserted {
			events = append(events, pendingThreadEvent{
				ThreadID:  n.ThreadID,
				EventType: "message_created",
				Payload: map[string]any{
					"thread_id":  n.ThreadID,
					"message_id": msgID,
					"kind":       domain.MessageKindSystem,
				},
			})
		}
	}
	return events, nil
}

// launchThreadWarning warns whoever launches a session into a thread where a client's
// project meets a subscription that is not ZDR.
func (s *OrchestrationService) launchThreadWarning(ctx context.Context, ownerUserID int64, launched domain.ThreadSession) (string, error) {
	repo, ok := s.repo.(ports.ThreadZDRRepository)
	if !ok || launched.ThreadID <= 0 {
		return "", nil
	}
	state, err := repo.LoadThreadZDR(ctx, ownerUserID, ports.ThreadZDRScope{ThreadID: launched.ThreadID})
	if err != nil || state == nil || len(state.Sessions) == 0 {
		return "", err
	}
	state.Sessions = append(state.Sessions, launched)
	return state.ArrivalWarning(launched.ThreadID, true, func(m domain.ThreadSession) bool { return m.SessionID == 0 }), nil
}

// inviteThreadWarning is launchThreadWarning for an invitation, already accepted: a read
// that fails loses the warning, not the line the thread will get.
func (s *MessagingService) inviteThreadWarning(ctx context.Context, actor domain.Actor, thread domain.Thread, invited domain.ThreadParticipant, history bool) string {
	repo, ok := s.repo.(ports.ThreadZDRRepository)
	if !ok || thread.OwnerUserID == nil || *thread.OwnerUserID != actor.UserID {
		return ""
	}
	state, err := repo.LoadThreadZDR(ctx, *thread.OwnerUserID, ports.ThreadZDRScope{ThreadID: thread.ID})
	if err != nil || state == nil {
		if err != nil && s.logger != nil {
			s.logger.Warn("thread ZDR warning not read", "thread_id", thread.ID, "error", err.Error())
		}
		return ""
	}
	return state.ArrivalWarning(thread.ID, history, func(m domain.ThreadSession) bool {
		return m.AgentID == invited.AgentID && (invited.SessionID == nil || *invited.SessionID == m.SessionID)
	})
}

// clientZDRThreads lists the threads of a session where a client's project meets a
// subscription that is not ZDR.
func clientZDRThreads(ctx context.Context, sessions any, ownerUserID, sessionID int64) ([]int64, error) {
	out := []int64{}
	repo, ok := sessions.(ports.ThreadZDRRepository)
	if !ok || ownerUserID <= 0 {
		return out, nil
	}
	state, err := repo.LoadThreadZDR(ctx, ownerUserID, ports.ThreadZDRScope{SessionID: sessionID})
	if err != nil || state == nil {
		return out, err
	}
	for _, n := range state.Notices() {
		if len(out) == 0 || out[len(out)-1] != n.ThreadID {
			out = append(out, n.ThreadID)
		}
	}
	return out, nil
}
