package app

// Thread wakeups.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// CreateWakeup schedules a durable reminder on a thread.
func (s *MessagingService) CreateWakeup(ctx context.Context, actor domain.Actor, in CreateWakeupInput) (CreateWakeupResult, error) {
	if !actor.IsAuthenticated() {
		return CreateWakeupResult{}, domain.ErrUnauthorized
	}
	body, ref := domain.ValidateWakeupBody(in.Body)
	if ref != nil {
		return CreateWakeupResult{}, ref
	}
	now := s.clock.Now().UTC()
	sched, ref := domain.ParseWakeupScheduleSpec(domain.WakeupScheduleSpec{
		In:            in.In,
		To:            in.To,
		At:            in.At,
		Every:         in.Every,
		EveryInterval: in.EveryInterval,
		Until:         in.Until,
		Times:         in.Times,
		Location:      s.location,
	}, now)
	if ref != nil {
		return CreateWakeupResult{}, ref
	}
	firstFire := sched.FirstFireAt
	intervalSec := sched.IntervalSeconds
	endsAt := sched.EndsAt

	var (
		thread      domain.Thread
		created     domain.Wakeup
		sysMsgID    int64
		notifyMach  []int64
		notifyUsers []int64
	)

	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		th, _, err := s.loadAuthorizedThread(txCtx, actor, in.ThreadID, true)
		if err != nil {
			return err
		}
		if th.State == domain.ThreadStateClosed {
			return domain.Conflict(
				apiv3.CodeThreadClosed,
				"Cannot schedule a wakeup on a closed thread.",
				"Reopen the thread first.",
			)
		}
		if th.State == domain.ThreadStateArchived {
			return domain.Conflict(
				apiv3.CodeThreadArchived,
				"Cannot schedule a wakeup on an archived thread.",
				"Open a new thread instead.",
			)
		}

		ident, err := s.resolveActorIdentity(txCtx, actor, now)
		if err != nil {
			return err
		}

		nextFire := firstFire
		wk, err := s.repo.CreateWakeup(txCtx, domain.Wakeup{
			ThreadID:        th.ID,
			Body:            body,
			FirstFireAt:     firstFire,
			IntervalSeconds: intervalSec,
			Days:            sched.Days,
			EndsAt:          endsAt,
			NextFireAt:      &nextFire,
			SetByAgent:      ident.agentID,
			SetBySession:    ident.sessionID,
			SetAt:           now,
			State:           domain.WakeupStateActive,
		})
		if err != nil {
			return err
		}

		sysMsg, err := s.repo.CreateMessage(txCtx, domain.Message{
			ThreadID:        th.ID,
			OwnerUserID:     th.OwnerUserID,
			TeamID:          th.TeamID,
			Kind:            domain.MessageKindSystem,
			CausedByAgent:   &ident.agentID,
			CausedBySession: ident.sessionID,
			Content:         fmt.Sprintf("Wakeup #%d scheduled for %s.", wk.Number, wk.FirstFireAt.UTC().Format(time.RFC3339)),
			Event:           "wake",
			CreatedAt:       now,
		})
		if err != nil {
			return err
		}
		if err := s.repo.UpdateThreadLastActivity(txCtx, th.ID, &sysMsg.ID, now); err != nil {
			return err
		}

		parts, err := s.repo.ListParticipants(txCtx, th.ID)
		if err != nil {
			return err
		}
		thread = th
		created = wk
		sysMsgID = sysMsg.ID
		notifyMach, notifyUsers = collectAudience(th, parts)
		return nil
	})
	if err != nil {
		return CreateWakeupResult{}, err
	}

	s.publishThreadEvent(ctx, thread, notifyMach, notifyUsers, "wakeup_scheduled", map[string]any{
		"thread_id": thread.ID,
		"number":    created.Number,
	}, now)

	return CreateWakeupResult{
		Wakeup:          created,
		SystemMessageID: sysMsgID,
	}, nil
}

// ListWakeups returns active (or all) wakeups on a thread.
func (s *MessagingService) ListWakeups(ctx context.Context, actor domain.Actor, threadID int64, includeAll bool) ([]domain.Wakeup, error) {
	th, _, err := s.loadAuthorizedThread(ctx, actor, threadID, false)
	if err != nil {
		return nil, err
	}
	return s.repo.ListWakeups(ctx, th.ID, includeAll)
}

// DeleteWakeup withdraws an active wakeup by its thread-local number.
func (s *MessagingService) DeleteWakeup(ctx context.Context, actor domain.Actor, threadID int64, number int) (DeleteWakeupResult, error) {
	if !actor.IsAuthenticated() {
		return DeleteWakeupResult{}, domain.ErrUnauthorized
	}
	if number <= 0 {
		return DeleteWakeupResult{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Wakeup number must be a positive integer.",
			"Provide a valid wakeup number.",
			apiv3.FieldProblem{Name: "number", Problem: "must be a positive integer"},
		)
	}
	now := s.clock.Now().UTC()
	var (
		thread      domain.Thread
		sysMsgID    int64
		notifyMach  []int64
		notifyUsers []int64
	)

	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		th, _, err := s.loadAuthorizedThread(txCtx, actor, threadID, true)
		if err != nil {
			return err
		}
		ident, err := s.resolveActorIdentity(txCtx, actor, now)
		if err != nil {
			return err
		}

		if _, err := s.repo.WithdrawWakeup(txCtx, th.ID, number, "withdrawn", now); err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(
					apiv3.CodeNotFound,
					fmt.Sprintf("Wakeup #%d was not found in thread %d.", number, th.ID),
					"List active wakeups to verify the wakeup number.",
				)
			}
			if errors.Is(err, domain.ErrConflict) {
				return domain.Conflict(
					apiv3.CodeWakeFinished,
					fmt.Sprintf("Wakeup #%d is already finished or withdrawn.", number),
					"No further action is needed.",
				)
			}
			return err
		}

		sysMsg, err := s.repo.CreateMessage(txCtx, domain.Message{
			ThreadID:        th.ID,
			OwnerUserID:     th.OwnerUserID,
			TeamID:          th.TeamID,
			Kind:            domain.MessageKindSystem,
			CausedByAgent:   &ident.agentID,
			CausedBySession: ident.sessionID,
			Content:         fmt.Sprintf("Wakeup #%d withdrawn.", number),
			Event:           "wake",
			CreatedAt:       now,
		})
		if err != nil {
			return err
		}
		if err := s.repo.UpdateThreadLastActivity(txCtx, th.ID, &sysMsg.ID, now); err != nil {
			return err
		}

		parts, err := s.repo.ListParticipants(txCtx, th.ID)
		if err != nil {
			return err
		}
		thread = th
		sysMsgID = sysMsg.ID
		notifyMach, notifyUsers = collectAudience(th, parts)
		return nil
	})
	if err != nil {
		return DeleteWakeupResult{}, err
	}

	s.publishThreadEvent(ctx, thread, notifyMach, notifyUsers, "wakeup_withdrawn", map[string]any{
		"thread_id": thread.ID,
		"number":    number,
	}, now)

	return DeleteWakeupResult{
		ThreadID:        thread.ID,
		Number:          number,
		SystemMessageID: sysMsgID,
	}, nil
}
