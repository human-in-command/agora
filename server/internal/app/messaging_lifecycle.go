package app

// Thread lifecycle: goals, closing and reopening.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

// SetThreadGoal sets or updates a thread's goal. Resubmitting the unchanged
// goal is treated identically to ConfirmThreadGoal.
func (s *MessagingService) SetThreadGoal(
	ctx context.Context,
	actor domain.Actor,
	threadID int64,
	goal string,
	requireOperable bool,
) (domain.ThreadGoalResult, error) {
	return s.applyThreadGoal(ctx, actor, threadID, goal, false, requireOperable)
}

// ConfirmThreadGoal confirms that a thread's current goal still holds without
// rewriting its text, recording an attributed silent system line and resetting
// goal_reviewed_at without bumping last_activity_at.
func (s *MessagingService) ConfirmThreadGoal(
	ctx context.Context,
	actor domain.Actor,
	threadID int64,
	requireOperable bool,
) (domain.ThreadGoalResult, error) {
	return s.applyThreadGoal(ctx, actor, threadID, "", true, requireOperable)
}

// CountGoalMessagesSince returns the number of non-system, non-deleted,
// non-archived messages posted in threadID strictly after since.
func (s *MessagingService) CountGoalMessagesSince(ctx context.Context, threadID int64, since time.Time) (int, error) {
	return s.repo.CountNonSystemMessagesSince(ctx, threadID, since)
}

func (s *MessagingService) applyThreadGoal(
	ctx context.Context,
	actor domain.Actor,
	threadID int64,
	requestedGoal string,
	confirmOnly bool,
	requireOperable bool,
) (domain.ThreadGoalResult, error) {
	if !actor.IsAuthenticated() || actor.Kind == domain.ActorGateway {
		return domain.ThreadGoalResult{}, domain.ErrUnauthorized
	}
	if !confirmOnly {
		if _, err := domain.ValidateGoal(requestedGoal); err != nil {
			return domain.ThreadGoalResult{}, err
		}
	}
	now := s.clock.Now().UTC()
	var (
		res           domain.ThreadGoalResult
		th            domain.Thread
		notifyMach    []int64
		notifyUsers   []int64
		goalAgentID   *int64
		goalSessionID *int64
		goalOwnerID   *int64
	)
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		loaded, err := s.lockAuthorizedThreadForGoal(txCtx, actor, threadID, requireOperable)
		if err != nil {
			return err
		}
		decision, err := domain.DecideGoalUpdate(loaded.ID, loaded.Goal, requestedGoal, confirmOnly)
		if err != nil {
			return err
		}
		ident, err := s.resolveActorIdentity(txCtx, actor, now)
		if err != nil {
			return err
		}
		authorHandle := strings.TrimSpace(ident.handle)
		var causedByAgent *int64
		if ident.agentID > 0 {
			aid := ident.agentID
			causedByAgent = &aid
		}
		content, rawEventData, err := buildThreadGoalEvent(decision, authorHandle)
		if err != nil {
			return err
		}
		sysMsgID, err := s.repo.ApplyThreadGoal(txCtx, ports.ApplyThreadGoalInput{
			ThreadID:         loaded.ID,
			OwnerUserID:      loaded.OwnerUserID,
			TeamID:           loaded.TeamID,
			Goal:             decision.TargetGoal,
			Confirmed:        decision.Confirmed,
			ReviewedAt:       now,
			ReviewedBy:       authorHandle,
			CausedByAgent:    causedByAgent,
			CausedBySession:  ident.sessionID,
			SystemContent:    content,
			SystemEventData:  rawEventData,
			BumpLastActivity: !decision.Confirmed,
		})
		if err != nil {
			return err
		}
		parts, err := s.repo.ListParticipants(txCtx, loaded.ID)
		if err != nil {
			return err
		}
		notifyMach, notifyUsers = collectAudience(loaded, parts)
		th = loaded
		goalAgentID = causedByAgent
		goalSessionID = ident.sessionID
		goalOwnerID = resolveOwnerID(loaded.OwnerUserID, actor.UserID)
		res = domain.ThreadGoalResult{
			ThreadID:        loaded.ID,
			Subject:         loaded.Subject,
			State:           loaded.State,
			Goal:            decision.TargetGoal,
			Confirmed:       decision.Confirmed,
			ReviewedAt:      now,
			ReviewedBy:      authorHandle,
			SystemMessageID: sysMsgID,
		}
		return nil
	})
	if err != nil {
		return domain.ThreadGoalResult{}, err
	}
	s.publishThreadEvent(ctx, th, notifyMach, notifyUsers, "message.created", map[string]any{
		"thread_id":  res.ThreadID,
		"message_id": res.SystemMessageID,
	}, now)
	origin := "set_goal"
	if res.Confirmed {
		origin = "confirm_goal"
	}
	recordGoalConduct(ctx, s.conductRepo, s.logger, res.ThreadID, res.Goal, res.Confirmed, origin, goalAgentID, goalSessionID, goalOwnerID, now)
	return res, nil
}

// lockAuthorizedThreadForGoal locks and loads a thread for a goal update,
// enforcing operability and rejecting archived threads.
func (s *MessagingService) lockAuthorizedThreadForGoal(txCtx context.Context, actor domain.Actor, threadID int64, requireOperable bool) (domain.Thread, error) {
	if err := s.repo.LockThread(txCtx, threadID); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Thread{}, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Thread %d was not found.", threadID),
				"Verify the thread ID and retry.",
			)
		}
		return domain.Thread{}, err
	}
	loaded, _, err := s.loadAuthorizedThread(txCtx, actor, threadID, true)
	if err != nil {
		return domain.Thread{}, err
	}
	if requireOperable && actor.Kind == domain.ActorOperator && !actor.PlatformAdmin {
		operable := false
		switch loaded.Scope {
		case domain.ThreadScopePersonal:
			operable = loaded.OwnerUserID != nil && *loaded.OwnerUserID == actor.UserID
		case domain.ThreadScopeTeam:
			if loaded.TeamID != nil && *loaded.TeamID > 0 {
				isMember, mErr := s.repo.IsTeamMember(txCtx, *loaded.TeamID, actor.UserID)
				if mErr != nil {
					return domain.Thread{}, mErr
				}
				operable = isMember
			}
		}
		if !operable {
			return domain.Thread{}, domain.Forbidden(
				apiv3.CodeThreadNotOperable,
				fmt.Sprintf("Thread %d is not yours: closing, renaming, setting the goal or reopening is reserved to its owner (personal thread) or to the members of its team (team thread).", loaded.ID),
				"Ask its owner or a member of its team.",
			).WithDetails(map[string]any{"thread_id": loaded.ID})
		}
	}
	if loaded.State == domain.ThreadStateArchived {
		return domain.Thread{}, domain.Conflict(
			apiv3.CodeThreadArchived,
			"Archived threads cannot be modified.",
			"Choose an active thread.",
		)
	}
	return loaded, nil
}

// buildThreadGoalEvent builds the goal system line and its event data.
func buildThreadGoalEvent(decision domain.GoalUpdateDecision, authorHandle string) (string, []byte, error) {
	evData := map[string]any{
		"goal": decision.TargetGoal,
		"but":  decision.TargetGoal,
	}
	if authorHandle != "" {
		evData["qui"] = authorHandle
	}
	content := "Thread goal set: " + decision.TargetGoal
	if decision.Confirmed {
		evData["confirmed"] = true
		if authorHandle != "" {
			content = fmt.Sprintf("Thread goal confirmed by %s: %s", authorHandle, decision.TargetGoal)
		} else {
			content = "Thread goal confirmed: " + decision.TargetGoal
		}
	} else if decision.OldGoal != "" {
		evData["ancien"] = decision.OldGoal
		evData["old"] = decision.OldGoal
	}
	rawEventData, err := json.Marshal(evData)
	if err != nil {
		return "", nil, fmt.Errorf("marshal goal event data: %w", err)
	}
	return content, rawEventData, nil
}

// CloseThread closes an open thread with a conclusion, enforcing pre-flight
// confirmation when open requests remain.
func (s *MessagingService) CloseThread(ctx context.Context, actor domain.Actor, in CloseThreadInput) (domain.ThreadDetail, error) {
	if !actor.IsAuthenticated() {
		return domain.ThreadDetail{}, domain.ErrUnauthorized
	}
	now := s.clock.Now().UTC()
	closed, parts, notifyMach, notifyUsers, threadOwnerID, err := s.closeThreadInTx(ctx, actor, in, now)
	if err != nil {
		recordConductGuardrailBlock(ctx, s.conductRepo, s.logger, actor, in.ThreadID, threadOwnerID, "close_thread", now, err)
		return domain.ThreadDetail{}, err
	}
	s.publishThreadEvent(ctx, closed, notifyMach, notifyUsers, "thread_state_changed", map[string]any{
		"thread_id": closed.ID,
		"state":     closed.State,
	}, now)
	return s.buildThreadDetail(ctx, closed, parts)
}

// closeThreadInTx closes a thread and records its conclusion in one transaction.
func (s *MessagingService) closeThreadInTx(ctx context.Context, actor domain.Actor, in CloseThreadInput, now time.Time) (domain.Thread, []domain.ThreadParticipant, []int64, []int64, *int64, error) {
	var (
		closed        domain.Thread
		parts         []domain.ThreadParticipant
		notifyMach    []int64
		notifyUsers   []int64
		threadOwnerID *int64
	)
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		if err := s.repo.LockThread(txCtx, in.ThreadID); err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(
					apiv3.CodeNotFound,
					fmt.Sprintf("Thread %d was not found.", in.ThreadID),
					"Verify the thread ID and retry.",
				)
			}
			return err
		}
		th, _, err := s.loadAuthorizedThread(txCtx, actor, in.ThreadID, true)
		if err != nil {
			return err
		}
		threadOwnerID = th.OwnerUserID
		pending, err := s.repo.CountPendingRequests(txCtx, th.ID)
		if err != nil {
			return err
		}
		conclusion, ref := domain.ValidateThreadClose(th, in.Conclusion, in.Confirm, pending)
		if ref != nil {
			return ref
		}
		ident, err := s.resolveActorIdentity(txCtx, actor, now)
		if err != nil {
			return err
		}
		reason := "voluntary"
		if actor.Kind == domain.ActorOperator {
			reason = "operator"
		}
		updated, err := s.repo.CloseThread(txCtx, th.ID, ident.agentID, reason, conclusion, now)
		if err != nil {
			return err
		}
		var revokedBy *int64
		if actor.UserID > 0 {
			uid := actor.UserID
			revokedBy = &uid
		}
		updated, err = s.recordThreadClose(txCtx, th, updated, ident, actor, revokedBy, conclusion, now)
		if err != nil {
			return err
		}
		allParts, err := s.repo.ListParticipants(txCtx, th.ID)
		if err != nil {
			return err
		}
		closed = updated
		parts = allParts
		notifyMach, notifyUsers = collectAudience(updated, allParts)
		return nil
	})
	if err != nil {
		return domain.Thread{}, nil, nil, nil, threadOwnerID, err
	}
	return closed, parts, notifyMach, notifyUsers, threadOwnerID, nil
}

// recordThreadClose revokes grants, cancels invites, stops wakeups and
// records the close message and decision.
func (s *MessagingService) recordThreadClose(txCtx context.Context, th domain.Thread, updated domain.Thread, ident resolvedActorIdentity, actor domain.Actor, revokedBy *int64, conclusion string, now time.Time) (domain.Thread, error) {
	if err := s.repo.RevokeThreadAgentGrants(txCtx, th.ID, revokedBy, now); err != nil {
		return updated, err
	}
	if err := s.repo.CancelPendingAgentInvitesForThread(txCtx, th.ID, now); err != nil {
		return updated, err
	}
	if err := s.stopWakeupsOnThreadClose(txCtx, th, ident, now); err != nil {
		return updated, err
	}
	sysMsg, err := s.repo.CreateMessage(txCtx, domain.Message{
		ThreadID:        th.ID,
		OwnerUserID:     th.OwnerUserID,
		TeamID:          th.TeamID,
		Kind:            domain.MessageKindSystem,
		CausedByAgent:   &ident.agentID,
		CausedBySession: ident.sessionID,
		Content:         fmt.Sprintf("Thread closed: %s", conclusion),
		Event:           "closed",
		CreatedAt:       now,
	})
	if err != nil {
		return updated, err
	}
	if err := s.repo.UpdateThreadLastActivity(txCtx, th.ID, &sysMsg.ID, now); err != nil {
		return updated, err
	}
	updated.LastMessageID = &sysMsg.ID
	if _, err := s.repo.CreateDecision(txCtx, domain.Decision{
		ThreadID:    th.ID,
		Kind:        "close",
		Text:        conclusion,
		SaidByHuman: actor.Kind == domain.ActorOperator,
		AuthorAgent: &ident.agentID,
		SessionID:   ident.sessionID,
		MessageID:   &sysMsg.ID,
		CreatedAt:   now,
	}); err != nil {
		return updated, err
	}
	return updated, nil
}

// stopWakeupsOnThreadClose stops active wakeups of a closing thread.
func (s *MessagingService) stopWakeupsOnThreadClose(txCtx context.Context, th domain.Thread, ident resolvedActorIdentity, now time.Time) error {
	stopper, ok := s.repo.(threadWakeupStopper)
	if !ok {
		return nil
	}
	stoppedNumbers, err := stopper.StopActiveWakeupsForThread(txCtx, th.ID, "thread_closed", now)
	if err != nil {
		return err
	}
	for _, num := range stoppedNumbers {
		evData, _ := json.Marshal(map[string]any{
			"what":   "stopped",
			"n":      num,
			"reason": "thread_closed",
		})
		if _, err := s.repo.CreateMessage(txCtx, domain.Message{
			ThreadID:        th.ID,
			OwnerUserID:     th.OwnerUserID,
			TeamID:          th.TeamID,
			Kind:            domain.MessageKindSystem,
			CausedByAgent:   &ident.agentID,
			CausedBySession: ident.sessionID,
			Content:         fmt.Sprintf("Wake-up #%d stopped (thread_closed).", num),
			Event:           "wake",
			EventData:       evData,
			CreatedAt:       now,
		}); err != nil {
			return err
		}
	}
	return nil
}

// ReopenThread reopens a closed thread.
func (s *MessagingService) ReopenThread(ctx context.Context, actor domain.Actor, in ReopenThreadInput) (domain.ThreadDetail, error) {
	if !actor.IsAuthenticated() {
		return domain.ThreadDetail{}, domain.ErrUnauthorized
	}
	now := s.clock.Now().UTC()
	reopened, parts, notifyMach, notifyUsers, err := s.reopenThreadInTx(ctx, actor, in, now)
	if err != nil {
		return domain.ThreadDetail{}, err
	}
	s.publishThreadEvent(ctx, reopened, notifyMach, notifyUsers, "thread_state_changed", map[string]any{
		"thread_id": reopened.ID,
		"state":     reopened.State,
	}, now)
	return s.buildThreadDetail(ctx, reopened, parts)
}

// reopenThreadInTx reopens a thread and records its decision in one transaction.
func (s *MessagingService) reopenThreadInTx(ctx context.Context, actor domain.Actor, in ReopenThreadInput, now time.Time) (domain.Thread, []domain.ThreadParticipant, []int64, []int64, error) {
	var (
		reopened    domain.Thread
		parts       []domain.ThreadParticipant
		notifyMach  []int64
		notifyUsers []int64
	)
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		if err := s.repo.LockThread(txCtx, in.ThreadID); err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(
					apiv3.CodeNotFound,
					fmt.Sprintf("Thread %d was not found.", in.ThreadID),
					"Verify the thread ID and retry.",
				)
			}
			return err
		}
		th, _, err := s.loadAuthorizedThread(txCtx, actor, in.ThreadID, true)
		if err != nil {
			return err
		}
		reason, ref := domain.ValidateThreadReopen(th, in.Reason)
		if ref != nil {
			return ref
		}
		ident, err := s.resolveActorIdentity(txCtx, actor, now)
		if err != nil {
			return err
		}
		updated, err := s.repo.ReopenThread(txCtx, th.ID, now)
		if err != nil {
			return err
		}
		updated, err = s.postReopenThreadMessage(txCtx, th, updated, ident, actor, reason, now)
		if err != nil {
			return err
		}
		allParts, err := s.repo.ListParticipants(txCtx, th.ID)
		if err != nil {
			return err
		}
		reopened = updated
		parts = allParts
		notifyMach, notifyUsers = collectAudience(updated, allParts)
		return nil
	})
	if err != nil {
		return domain.Thread{}, nil, nil, nil, err
	}
	return reopened, parts, notifyMach, notifyUsers, nil
}

// postReopenThreadMessage posts the reopened system line and decision.
func (s *MessagingService) postReopenThreadMessage(txCtx context.Context, th domain.Thread, updated domain.Thread, ident resolvedActorIdentity, actor domain.Actor, reason string, now time.Time) (domain.Thread, error) {
	content := "Thread reopened."
	if reason != "" {
		content = fmt.Sprintf("Thread reopened: %s", reason)
	}
	sysMsg, err := s.repo.CreateMessage(txCtx, domain.Message{
		ThreadID:        th.ID,
		OwnerUserID:     th.OwnerUserID,
		TeamID:          th.TeamID,
		Kind:            domain.MessageKindSystem,
		CausedByAgent:   &ident.agentID,
		CausedBySession: ident.sessionID,
		Content:         content,
		Event:           "reopened",
		CreatedAt:       now,
	})
	if err != nil {
		return updated, err
	}
	if err := s.repo.UpdateThreadLastActivity(txCtx, th.ID, &sysMsg.ID, now); err != nil {
		return updated, err
	}
	updated.LastMessageID = &sysMsg.ID
	decisionText := reason
	if decisionText == "" {
		decisionText = "Thread reopened"
	}
	if _, err := s.repo.CreateDecision(txCtx, domain.Decision{
		ThreadID:    th.ID,
		Kind:        "reopen",
		Text:        decisionText,
		SaidByHuman: actor.Kind == domain.ActorOperator,
		AuthorAgent: &ident.agentID,
		SessionID:   ident.sessionID,
		MessageID:   &sysMsg.ID,
		CreatedAt:   now,
	}); err != nil {
		return updated, err
	}
	return updated, nil
}
