package app

// Message lists, requests and reactions.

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

// ListMessages reads paginated messages from a thread and updates the caller's read receipt.
func (s *MessagingService) ListMessages(ctx context.Context, actor domain.Actor, in ListMessagesInput) (MessagePage, error) {
	thread, part, err := s.loadAuthorizedThread(ctx, actor, in.ThreadID, false)
	if err != nil {
		return MessagePage{}, err
	}
	readsFrom := int64(0)
	if part != nil {
		readsFrom = part.ReadsFrom
	}
	limit := domain.ClampPageLimit(in.Limit)
	msgs, total, err := s.repo.ListMessages(ctx, domain.MessageFilter{
		ThreadID:      thread.ID,
		ReadsFrom:     readsFrom,
		IncludeHidden: in.IncludeHidden,
		Limit:         limit + 1,
		AfterID:       in.AfterID,
		BeforeID:      in.BeforeID,
	})
	if err != nil {
		return MessagePage{}, err
	}
	msgs, hasMore := trimMessagePage(msgs, limit, in.BeforeID)
	if err := s.enrichMessages(ctx, msgs); err != nil {
		return MessagePage{}, err
	}
	receivedUpto, err := s.recordListMessagesReceipt(ctx, actor, thread, part, msgs)
	if err != nil {
		return MessagePage{}, err
	}
	return MessagePage{
		Items:        msgs,
		Total:        total,
		HasMore:      hasMore,
		NextCursor:   listMessagesNextCursor(msgs, hasMore, in.BeforeID),
		ReadsFrom:    readsFrom,
		ReceivedUpto: receivedUpto,
	}, nil
}

// trimMessagePage trims an over-limit page, returning whether more remains.
func trimMessagePage(msgs []domain.Message, limit int, beforeID int64) ([]domain.Message, bool) {
	if len(msgs) <= limit {
		return msgs, false
	}
	if beforeID > 0 {
		return msgs[len(msgs)-limit:], true
	}
	return msgs[:limit], true
}

// listMessagesNextCursor computes the pagination cursor of a message page.
func listMessagesNextCursor(msgs []domain.Message, hasMore bool, beforeID int64) string {
	if !hasMore || len(msgs) == 0 {
		return ""
	}
	if beforeID > 0 {
		return fmt.Sprintf("%d", msgs[0].ID)
	}
	return fmt.Sprintf("%d", msgs[len(msgs)-1].ID)
}

// recordListMessagesReceipt upserts the caller's poll receipt and publishes
// the receipt event, unless the session was push-delivered.
func (s *MessagingService) recordListMessagesReceipt(ctx context.Context, actor domain.Actor, thread domain.Thread, part *domain.ThreadParticipant, msgs []domain.Message) (int64, error) {
	if len(msgs) == 0 || actor.Kind != domain.ActorSession || actor.SessionID <= 0 || part == nil {
		return 0, nil
	}
	now := s.clock.Now().UTC()
	live, lErr := s.sessionLiveness(ctx, actor.SessionID)
	if lErr == nil && live.IsPushDelivered(now) {
		return 0, nil
	}
	receivedUpto := msgs[len(msgs)-1].ID
	if err := s.repo.UpsertThreadReceipt(ctx, domain.ThreadReceipt{
		SessionID:    actor.SessionID,
		ThreadID:     thread.ID,
		ReceivedUpto: receivedUpto,
		ReceivedAt:   now,
		Mode:         "poll",
	}); err != nil {
		return 0, err
	}
	var reqIDs []int64
	for _, m := range msgs {
		if m.Kind == domain.MessageKindRequest {
			reqIDs = append(reqIDs, m.ID)
		}
	}
	if len(reqIDs) > 0 {
		if err := s.repo.MarkRequestStatusesReceived(ctx, actor.AgentID, actor.SessionID, reqIDs, "poll", now); err != nil {
			return 0, err
		}
	}
	if s.bus != nil {
		raw, _ := json.Marshal(map[string]any{
			"thread_id":     thread.ID,
			"session_id":    actor.SessionID,
			"received_upto": receivedUpto,
		})
		ev := ports.Event{
			Type:       "receipt.updated",
			Payload:    raw,
			OccurredAt: now,
		}
		if thread.OwnerUserID != nil && *thread.OwnerUserID > 0 {
			ch := fmt.Sprintf("user_%d", *thread.OwnerUserID)
			ev.Channel = ch
			_ = s.bus.Publish(ctx, ch, ev)
		}
		if thread.TeamID != nil && *thread.TeamID > 0 {
			ch := fmt.Sprintf("team_%d", *thread.TeamID)
			ev.Channel = ch
			_ = s.bus.Publish(ctx, ch, ev)
		}
	}
	return receivedUpto, nil
}

// ListThreadRequests lists request messages in a thread filtered by state ("open" or "all").
func (s *MessagingService) ListThreadRequests(ctx context.Context, actor domain.Actor, threadID int64, state string, limit int, afterID, beforeID int64) (MessagePage, error) {
	thread, part, err := s.loadAuthorizedThread(ctx, actor, threadID, false)
	if err != nil {
		return MessagePage{}, err
	}
	readsFrom := int64(0)
	if part != nil {
		readsFrom = part.ReadsFrom
	}
	limit = domain.ClampPageLimit(limit)
	msgs, total, err := s.repo.ListThreadRequests(ctx, thread.ID, readsFrom, state, limit+1, afterID, beforeID)
	if err != nil {
		return MessagePage{}, err
	}
	hasMore := len(msgs) > limit
	if hasMore {
		if beforeID > 0 {
			msgs = msgs[len(msgs)-limit:]
		} else {
			msgs = msgs[:limit]
		}
	}
	if err := s.enrichMessages(ctx, msgs); err != nil {
		return MessagePage{}, err
	}
	var nextCursor string
	if hasMore && len(msgs) > 0 {
		if beforeID > 0 {
			nextCursor = fmt.Sprintf("%d", msgs[0].ID)
		} else {
			nextCursor = fmt.Sprintf("%d", msgs[len(msgs)-1].ID)
		}
	}
	return MessagePage{
		Items:      msgs,
		Total:      total,
		HasMore:    hasMore,
		NextCursor: nextCursor,
		ReadsFrom:  readsFrom,
	}, nil
}

// MyRequestPage is a paginated slice of requests targeting the caller.
type MyRequestPage struct {
	Items      []domain.MyRequestItem
	Total      int
	HasMore    bool
	NextCursor string
	AgentID    int64
	SessionID  *int64
}

// ListMyRequests lists request messages targeting the caller's session or whole agent
// across all threads within their scope, filtered by state ("open" or "all").
func (s *MessagingService) ListMyRequests(ctx context.Context, actor domain.Actor, state string, limit int, afterID, beforeID int64) (MyRequestPage, error) {
	if !actor.IsAuthenticated() {
		return MyRequestPage{}, domain.ErrUnauthorized
	}
	state = strings.TrimSpace(state)
	if state == "" {
		state = "open"
	}
	if state != "open" && state != "all" {
		return MyRequestPage{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Invalid request state filter.",
			"Use state=open or state=all.",
			apiv3.FieldProblem{Name: "state", Problem: "must be open or all"},
		)
	}

	id, err := s.resolveActorIdentity(ctx, actor, s.clock.Now().UTC())
	if err != nil {
		return MyRequestPage{}, err
	}

	var teamIDs []int64
	if actor.UserID > 0 {
		teamIDs, err = s.repo.ListUserTeamIDs(ctx, actor.UserID)
		if err != nil {
			return MyRequestPage{}, err
		}
	}

	limit = domain.ClampPageLimit(limit)
	items, total, err := s.repo.ListMyRequests(ctx, domain.MyRequestFilter{
		AgentID:       id.agentID,
		SessionID:     id.sessionID,
		OwnerUserID:   actor.UserID,
		TeamIDs:       teamIDs,
		PlatformAdmin: actor.CanAdmin(),
		State:         state,
		Limit:         limit + 1,
		AfterID:       afterID,
		BeforeID:      beforeID,
	})
	if err != nil {
		return MyRequestPage{}, err
	}

	hasMore := len(items) > limit
	if hasMore {
		if beforeID > 0 {
			items = items[len(items)-limit:]
		} else {
			items = items[:limit]
		}
	}

	if len(items) > 0 {
		msgs := make([]domain.Message, len(items))
		for i := range items {
			msgs[i] = items[i].Message
		}
		if err := s.enrichMessages(ctx, msgs); err != nil {
			return MyRequestPage{}, err
		}
		for i := range items {
			items[i].Message = msgs[i]
		}
	}

	var nextCursor string
	if hasMore && len(items) > 0 {
		if beforeID > 0 {
			nextCursor = fmt.Sprintf("%d", items[0].Message.ID)
		} else {
			nextCursor = fmt.Sprintf("%d", items[len(items)-1].Message.ID)
		}
	}

	return MyRequestPage{
		Items:      items,
		Total:      total,
		HasMore:    hasMore,
		NextCursor: nextCursor,
		AgentID:    id.agentID,
		SessionID:  id.sessionID,
	}, nil
}

// UpdateRequestStatus transitions the caller's request status to in_progress or done.
func (s *MessagingService) UpdateRequestStatus(ctx context.Context, actor domain.Actor, in UpdateRequestStatusInput) (UpdateRequestStatusResult, error) {
	if !actor.IsAuthenticated() {
		return UpdateRequestStatusResult{}, domain.ErrUnauthorized
	}
	now := s.clock.Now().UTC()
	thread, updated, allStatuses, notifyMach, notifyUsers, err := s.updateRequestStatusInTx(ctx, actor, in, now)
	if err != nil {
		return UpdateRequestStatusResult{}, err
	}
	s.publishThreadEvent(ctx, thread, notifyMach, notifyUsers, "request_status_changed", map[string]any{
		"thread_id":  thread.ID,
		"request_id": in.MessageID,
		"state":      updated.State(),
	}, now)
	return UpdateRequestStatusResult{
		ThreadID:  thread.ID,
		RequestID: in.MessageID,
		Status:    updated,
		All:       allStatuses,
	}, nil
}

// updateRequestStatusInTx transitions a request status in one transaction.
func (s *MessagingService) updateRequestStatusInTx(ctx context.Context, actor domain.Actor, in UpdateRequestStatusInput, now time.Time) (domain.Thread, domain.RequestStatus, []domain.RequestStatus, []int64, []int64, error) {
	var (
		thread      domain.Thread
		updated     domain.RequestStatus
		allStatuses []domain.RequestStatus
		notifyMach  []int64
		notifyUsers []int64
	)
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		msg, th, _, current, err := s.loadRequestStatusForUpdate(txCtx, actor, in, now)
		if err != nil {
			return err
		}
		targetState, cleanResult, ref := domain.ValidateRequestTransition(current, in.State, in.Result, in.ETAMinutes)
		if ref != nil {
			return ref
		}
		var (
			doneAt    *time.Time
			resultPtr *string
		)
		startedAt := &now
		if targetState == domain.RequestStateDone {
			doneAt = &now
			resultPtr = &cleanResult
		}
		upd, err := s.repo.UpdateRequestStatus(txCtx, current.ID, startedAt, in.ETAMinutes, doneAt, resultPtr)
		if err != nil {
			return err
		}
		upd.AgentName = current.AgentName
		upd.MachineName = current.MachineName
		upd.SessionCode = current.SessionCode
		byMsg, err := s.repo.ListRequestStatusesByMessages(txCtx, []int64{msg.ID})
		if err != nil {
			return err
		}
		parts, err := s.repo.ListParticipants(txCtx, th.ID)
		if err != nil {
			return err
		}
		thread = th
		updated = upd
		allStatuses = byMsg[msg.ID]
		notifyMach, notifyUsers = collectAudience(th, parts)
		return nil
	})
	if err != nil {
		return domain.Thread{}, domain.RequestStatus{}, nil, nil, nil, err
	}
	return thread, updated, allStatuses, notifyMach, notifyUsers, nil
}

// loadRequestStatusForUpdate loads the request message, thread, identity and
// the caller's current request status.
func (s *MessagingService) loadRequestStatusForUpdate(txCtx context.Context, actor domain.Actor, in UpdateRequestStatusInput, now time.Time) (domain.Message, domain.Thread, resolvedActorIdentity, domain.RequestStatus, error) {
	msg, err := s.repo.GetMessage(txCtx, in.MessageID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Message{}, domain.Thread{}, resolvedActorIdentity{}, domain.RequestStatus{}, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Request %d was not found.", in.MessageID),
				"Verify the request message ID and retry.",
			)
		}
		return domain.Message{}, domain.Thread{}, resolvedActorIdentity{}, domain.RequestStatus{}, err
	}
	if msg.Kind != domain.MessageKindRequest {
		return domain.Message{}, domain.Thread{}, resolvedActorIdentity{}, domain.RequestStatus{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Message %d is not a request.", in.MessageID),
			"Provide the ID of a request message.",
		)
	}
	th, _, err := s.loadAuthorizedThread(txCtx, actor, msg.ThreadID, true)
	if err != nil {
		return domain.Message{}, domain.Thread{}, resolvedActorIdentity{}, domain.RequestStatus{}, err
	}
	ident, err := s.resolveActorIdentity(txCtx, actor, now)
	if err != nil {
		return domain.Message{}, domain.Thread{}, resolvedActorIdentity{}, domain.RequestStatus{}, err
	}
	current, err := s.repo.GetRequestStatusForActor(txCtx, msg.ID, ident.agentID, ident.sessionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Message{}, domain.Thread{}, resolvedActorIdentity{}, domain.RequestStatus{}, domain.Forbidden(
				apiv3.CodeAccessDenied,
				"You are not a recipient of this request.",
				"Only designated recipients can update the status of a request.",
			)
		}
		return domain.Message{}, domain.Thread{}, resolvedActorIdentity{}, domain.RequestStatus{}, err
	}
	return msg, th, ident, current, nil
}

// AddReaction adds an emoji reaction from the caller to a thread message.
func (s *MessagingService) AddReaction(ctx context.Context, actor domain.Actor, in ReactionInput) (ReactionResult, error) {
	return s.mutateReaction(ctx, actor, in, true)
}

// RemoveReaction removes an emoji reaction placed by the caller on a thread message.
func (s *MessagingService) RemoveReaction(ctx context.Context, actor domain.Actor, in ReactionInput) (ReactionResult, error) {
	return s.mutateReaction(ctx, actor, in, false)
}

func (s *MessagingService) mutateReaction(ctx context.Context, actor domain.Actor, in ReactionInput, add bool) (ReactionResult, error) {
	if !actor.IsAuthenticated() {
		return ReactionResult{}, domain.ErrUnauthorized
	}
	emoji, ref := domain.ValidateEmoji(in.Emoji)
	if ref != nil {
		return ReactionResult{}, ref
	}
	now := s.clock.Now().UTC()
	thread, changed, groups, notifyMach, notifyUsers, err := s.mutateReactionInTx(ctx, actor, in, emoji, add, now)
	if err != nil {
		return ReactionResult{}, err
	}
	if changed {
		s.publishThreadEvent(ctx, thread, notifyMach, notifyUsers, "reaction_changed", map[string]any{
			"thread_id":  thread.ID,
			"message_id": in.MessageID,
			"emoji":      emoji,
			"set":        add,
		}, now)
	}
	return ReactionResult{
		ThreadID:  thread.ID,
		MessageID: in.MessageID,
		Emoji:     emoji,
		Set:       add,
		Changed:   changed,
		Groups:    groups,
	}, nil
}

// mutateReactionInTx applies or removes a reaction in one transaction.
func (s *MessagingService) mutateReactionInTx(ctx context.Context, actor domain.Actor, in ReactionInput, emoji string, add bool, now time.Time) (domain.Thread, bool, []domain.ReactionGroup, []int64, []int64, error) {
	var (
		thread      domain.Thread
		changed     bool
		groups      []domain.ReactionGroup
		notifyMach  []int64
		notifyUsers []int64
	)
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		th, msg, ident, err := s.loadReactionTarget(txCtx, actor, in, now)
		if err != nil {
			return err
		}
		isOwnMsg, err := checkOwnMessageReaction(actor, ident, msg, th)
		if err != nil {
			return err
		}
		changedValue, err := s.applyReactionMutation(txCtx, th, msg, ident, isOwnMsg, emoji, add, now)
		if err != nil {
			return err
		}
		changed = changedValue
		byMsg, err := s.repo.ListReactionsByMessages(txCtx, []int64{msg.ID})
		if err != nil {
			return err
		}
		parts, err := s.repo.ListParticipants(txCtx, th.ID)
		if err != nil {
			return err
		}
		thread = th
		groups = domain.GroupReactions(byMsg[msg.ID], actor)
		notifyMach, notifyUsers = collectAudience(th, parts)
		return nil
	})
	if err != nil {
		return domain.Thread{}, false, nil, nil, nil, err
	}
	return thread, changed, groups, notifyMach, notifyUsers, nil
}

// loadReactionTarget loads the authorized thread, message and caller identity.
func (s *MessagingService) loadReactionTarget(txCtx context.Context, actor domain.Actor, in ReactionInput, now time.Time) (domain.Thread, domain.Message, resolvedActorIdentity, error) {
	th, _, err := s.loadAuthorizedThread(txCtx, actor, in.ThreadID, true)
	if err != nil {
		return domain.Thread{}, domain.Message{}, resolvedActorIdentity{}, err
	}
	msg, err := s.repo.GetMessage(txCtx, in.MessageID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Thread{}, domain.Message{}, resolvedActorIdentity{}, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Message %d was not found.", in.MessageID),
				"Verify the message ID and retry.",
			)
		}
		return domain.Thread{}, domain.Message{}, resolvedActorIdentity{}, err
	}
	if msg.ThreadID != th.ID {
		return domain.Thread{}, domain.Message{}, resolvedActorIdentity{}, domain.NotFound(
			apiv3.CodeNotFound,
			fmt.Sprintf("Message %d does not belong to thread %d.", in.MessageID, th.ID),
			"Verify the thread and message IDs.",
		)
	}
	if msg.AuthorAgent == nil || msg.Kind == domain.MessageKindSystem {
		return domain.Thread{}, domain.Message{}, resolvedActorIdentity{}, domain.Conflict(
			apiv3.RefusalCode("system_line"),
			fmt.Sprintf("Message %d in thread %d is a system line: reactions only apply to authored messages.", msg.ID, th.ID),
			"React to an agent or human message.",
		)
	}
	if msg.DeletedAt != nil {
		return domain.Thread{}, domain.Message{}, resolvedActorIdentity{}, domain.Conflict(
			apiv3.CodeMessageErased,
			fmt.Sprintf("Message %d in thread %d is deleted.", msg.ID, th.ID),
			"React to another message.",
		)
	}
	ident, err := s.resolveActorIdentity(txCtx, actor, now)
	if err != nil {
		return domain.Thread{}, domain.Message{}, resolvedActorIdentity{}, err
	}
	return th, msg, ident, nil
}

// checkOwnMessageReaction refuses reactions on the caller's own message.
func checkOwnMessageReaction(actor domain.Actor, ident resolvedActorIdentity, msg domain.Message, th domain.Thread) (bool, error) {
	isOwnMsg := false
	if msg.AuthorSession != nil && ident.sessionID != nil {
		isOwnMsg = *msg.AuthorSession == *ident.sessionID
	} else if msg.AuthorSession == nil && msg.AuthorAgent != nil {
		isOwnMsg = *msg.AuthorAgent == ident.agentID
	}
	if actor.Kind == domain.ActorSession && ident.sessionID != nil && isOwnMsg {
		return isOwnMsg, domain.Conflict(
			apiv3.CodeOwnMessage,
			fmt.Sprintf("Message %d in thread %d is yours: reactions only apply to other participants' messages.", msg.ID, th.ID),
			"React to another participant's message.",
		)
	}
	return isOwnMsg, nil
}

// applyReactionMutation adds or removes the caller's reaction.
func (s *MessagingService) applyReactionMutation(txCtx context.Context, th domain.Thread, msg domain.Message, ident resolvedActorIdentity, isOwnMsg bool, emoji string, add bool, now time.Time) (bool, error) {
	if add {
		_, wasAdded, err := s.repo.AddReaction(txCtx, domain.Reaction{
			MessageID: msg.ID,
			ThreadID:  th.ID,
			UserID:    ident.userID,
			AgentID:   ident.agentID,
			SessionID: ident.sessionID,
			Emoji:     emoji,
			CreatedAt: now,
		})
		if err != nil {
			return false, err
		}
		if wasAdded && msg.AuthorAgent != nil && !isOwnMsg {
			if err := s.createReactionBreadcrumb(txCtx, th.ID, msg, ident.agentID, ident.handle, emoji, now); err != nil {
				return false, err
			}
		}
		return wasAdded, nil
	}
	removed, err := s.repo.RemoveReaction(txCtx, msg.ID, ident.userID, ident.sessionID, emoji)
	if err != nil {
		return false, err
	}
	return removed, nil
}
