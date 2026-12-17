package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// RemoveParticipantResult summarizes removing a participant from a thread.
type RemoveParticipantResult struct {
	ThreadID        int64
	RemovedAgentID  int64
	RemovedHandle   string
	SystemMessageID int64
}

// RemoveParticipant removes a target participant from an open thread and posts a system notice.
func (s *MessagingService) RemoveParticipant(ctx context.Context, actor domain.Actor, threadID int64, targetRef string) (RemoveParticipantResult, error) {
	th, err := s.loadRemovableThread(ctx, actor, threadID)
	if err != nil {
		return RemoveParticipantResult{}, err
	}
	ref := strings.TrimSpace(targetRef)
	if ref == "" {
		return RemoveParticipantResult{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Target agent reference is required.",
			"Provide 'agent' (handle@machine or handle@machine#code).",
			apiv3.FieldProblem{Name: "agent", Problem: "required"},
		)
	}
	currentParts, err := s.repo.ListParticipants(ctx, threadID)
	if err != nil {
		return RemoveParticipantResult{}, err
	}
	target, err := s.resolveRemoveTarget(ctx, actor, th, ref, currentParts)
	if err != nil {
		return RemoveParticipantResult{}, err
	}
	if isHumanAgentType(target.agentType) {
		return RemoveParticipantResult{}, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"Human participants cannot be removed from a thread.",
			"Only agent participants can be removed.",
		)
	}
	// Only the agent's owner or the thread creator may remove an agent from a thread.
	creatorOwnerUserID := s.removeTargetCreatorOwner(ctx, th, currentParts)
	isAgentOwner := actor.UserID > 0 && target.ownerUserID > 0 && actor.UserID == target.ownerUserID
	isThreadCreator := actor.UserID > 0 && creatorOwnerUserID > 0 && actor.UserID == creatorOwnerUserID
	if !isAgentOwner && !isThreadCreator {
		return RemoveParticipantResult{}, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"Only the agent's owner or the thread creator can remove this agent from the thread.",
			"Ask the agent's owner or the thread creator to remove it, or close the thread.",
		)
	}
	now := s.clock.Now().UTC()
	sysMsg, remainingParts, err := s.removeParticipantTx(ctx, actor, th, threadID, target, now)
	if err != nil {
		return RemoveParticipantResult{}, err
	}
	machines, users := collectAudience(th, remainingParts)
	s.publishThreadEvent(ctx, th, machines, users, "participant.removed", map[string]any{
		"thread_id":         threadID,
		"agent_id":          target.agentID,
		"system_message_id": sysMsg.ID,
	}, now)
	return RemoveParticipantResult{
		ThreadID:        threadID,
		RemovedAgentID:  target.agentID,
		RemovedHandle:   target.handle,
		SystemMessageID: sysMsg.ID,
	}, nil
}

func (s *MessagingService) loadRemovableThread(ctx context.Context, actor domain.Actor, threadID int64) (domain.Thread, error) {
	if actor.Kind != domain.ActorSession && actor.Kind != domain.ActorOperator {
		return domain.Thread{}, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"Authentication as a session or operator is required to remove a participant.",
			"Authenticate as a thread participant or operator.",
		)
	}
	th, part, err := s.loadAuthorizedThread(ctx, actor, threadID, true)
	if err != nil {
		return domain.Thread{}, err
	}
	if th.State != domain.ThreadStateOpen {
		return domain.Thread{}, domain.Conflict(
			apiv3.CodeThreadClosed,
			fmt.Sprintf("Thread %d is not open.", threadID),
			"Reopen the thread before modifying participants.",
		)
	}
	if actor.Kind == domain.ActorSession && part == nil {
		return domain.Thread{}, domain.Forbidden(
			apiv3.CodeNotParticipant,
			fmt.Sprintf("You do not participate in thread %d.", threadID),
			"Only participants may remove members from a thread.",
		)
	}
	return th, nil
}

type removeParticipantTarget struct {
	agentID     int64
	sessionID   *int64
	handle      string
	displayRef  string
	agentType   string
	ownerUserID int64
}

func (s *MessagingService) resolveRemoveTarget(ctx context.Context, actor domain.Actor, th domain.Thread, ref string, currentParts []domain.ThreadParticipant) (removeParticipantTarget, error) {
	if idx := strings.IndexByte(ref, '#'); idx >= 0 {
		return s.resolveRemoveTargetByCode(ctx, actor, ref, strings.TrimSpace(ref[:idx]), strings.TrimSpace(ref[idx+1:]), currentParts)
	}
	if at := strings.IndexByte(ref, '@'); at > 0 {
		return s.resolveRemoveTargetByAddress(ctx, actor, ref, strings.TrimSpace(ref[:at]), strings.TrimSpace(ref[at+1:]), currentParts)
	}
	if agentID, ok := domain.ParsePublicAgentRef(ref); ok {
		return removeTargetByAgentID(currentParts, agentID, ref)
	}
	if strings.HasPrefix(strings.ToLower(ref), "dispo:") {
		return s.resolveRemoveTargetDispo(ctx, actor, th, ref, currentParts)
	}
	return removeTargetByName(currentParts, ref)
}

func (s *MessagingService) resolveRemoveTargetByCode(ctx context.Context, actor domain.Actor, ref, prefix, code string, currentParts []domain.ThreadParticipant) (removeParticipantTarget, error) {
	if code == "" {
		return removeParticipantTarget{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Target session code is required after '#'.",
			"Provide a valid agent handle or session code.",
			apiv3.FieldProblem{Name: "agent", Problem: "invalid handle format"},
		)
	}
	for _, p := range currentParts {
		if p.SessionID == nil || !strings.EqualFold(p.SessionCode, code) {
			continue
		}
		if prefix != "" && !strings.EqualFold(p.Handle(), prefix) && !strings.EqualFold(p.AgentName, prefix) {
			continue
		}
		sid := *p.SessionID
		return removeParticipantTarget{
			agentID:     p.AgentID,
			sessionID:   &sid,
			handle:      p.Ref(),
			displayRef:  p.DisplayRef(),
			agentType:   p.AgentType,
			ownerUserID: p.OwnerUserID,
		}, nil
	}
	sess, err := s.repo.ResolveSessionByCode(ctx, actor.UserID, code)
	if err != nil {
		return removeParticipantTarget{}, domain.NotFound(
			apiv3.CodeUnknownSession,
			fmt.Sprintf("Target session %q was not found.", ref),
			"Verify the target session code.",
		)
	}
	sid := sess.ID
	displayRef := sess.Handle()
	if role := strings.TrimSpace(sess.Role); role != "" {
		displayRef = sess.Handle() + "#" + role
	}
	return removeParticipantTarget{
		agentID:     sess.AgentID,
		sessionID:   &sid,
		handle:      sess.Handle(),
		displayRef:  displayRef,
		agentType:   sess.AgentType,
		ownerUserID: sess.OwnerUserID,
	}, nil
}

func (s *MessagingService) resolveRemoveTargetByAddress(ctx context.Context, actor domain.Actor, ref, agentName, machineName string, currentParts []domain.ThreadParticipant) (removeParticipantTarget, error) {
	var matches []domain.ThreadParticipant
	for _, p := range currentParts {
		if strings.EqualFold(p.AgentName, agentName) && strings.EqualFold(p.MachineName, machineName) {
			matches = append(matches, p)
		}
	}
	if len(matches) > 1 && !isHumanAgentType(matches[0].AgentType) {
		items := make([]string, 0, len(matches))
		for _, p := range matches {
			item := p.Ref()
			if role := strings.TrimSpace(p.SessionRole); role != "" {
				item += fmt.Sprintf(" %q", role)
			}
			items = append(items, item)
		}
		return removeParticipantTarget{}, domain.InvalidInput(
			apiv3.CodeAmbiguousTarget,
			fmt.Sprintf("%s@%s has %d sessions in this thread; a bare agent address is ambiguous.", agentName, machineName, len(matches)),
			"Remove one session explicitly with its #<code>: "+strings.Join(items, ", ")+".",
		)
	}
	if len(matches) >= 1 {
		p := matches[0]
		target := removeParticipantTarget{
			agentID:     p.AgentID,
			handle:      p.Handle(),
			displayRef:  p.DisplayRef(),
			agentType:   p.AgentType,
			ownerUserID: p.OwnerUserID,
		}
		if p.SessionID != nil && !isHumanAgentType(p.AgentType) {
			sid := *p.SessionID
			target.sessionID = &sid
		}
		return target, nil
	}
	ag, machName, err := s.repo.ResolveAgentByHandle(ctx, actor.UserID, agentName, machineName)
	if err != nil {
		return removeParticipantTarget{}, domain.NotFound(
			apiv3.CodeNoRecipient,
			fmt.Sprintf("Target agent %q was not found.", ref),
			"Verify the target handle.",
		)
	}
	target := removeParticipantTarget{
		agentID:   ag.ID,
		handle:    ag.Name + "@" + machName,
		agentType: ag.AgentType,
	}
	target.displayRef = target.handle
	if ag.UserID != nil {
		target.ownerUserID = *ag.UserID
	}
	return target, nil
}

func removeTargetByAgentID(currentParts []domain.ThreadParticipant, agentID int64, ref string) (removeParticipantTarget, error) {
	for _, p := range currentParts {
		if p.AgentID != agentID {
			continue
		}
		target := removeParticipantTarget{
			agentID:     p.AgentID,
			handle:      p.Handle(),
			displayRef:  p.DisplayRef(),
			agentType:   p.AgentType,
			ownerUserID: p.OwnerUserID,
		}
		if p.SessionID != nil && !isHumanAgentType(p.AgentType) {
			sid := *p.SessionID
			target.sessionID = &sid
		}
		return target, nil
	}
	return removeParticipantTarget{}, domain.NotFound(
		apiv3.CodeNoRecipient,
		fmt.Sprintf("Target agent %q was not found in this thread.", ref),
		"Verify the participant reference.",
	)
}

func (s *MessagingService) resolveRemoveTargetDispo(ctx context.Context, actor domain.Actor, th domain.Thread, ref string, currentParts []domain.ThreadParticipant) (removeParticipantTarget, error) {
	if th.TeamID != nil && *th.TeamID > 0 {
		if t, tErr := s.resolveTargetInScope(ctx, actor, ref, th.ID, th.TeamID); tErr == nil {
			for _, p := range currentParts {
				if p.AgentID == t.agentID {
					target := removeParticipantTarget{
						agentID:     p.AgentID,
						handle:      p.Handle(),
						displayRef:  p.DisplayRef(),
						agentType:   p.AgentType,
						ownerUserID: p.OwnerUserID,
					}
					if p.SessionID != nil && !isHumanAgentType(p.AgentType) {
						sid := *p.SessionID
						target.sessionID = &sid
					}
					return target, nil
				}
			}
		}
	}
	return removeParticipantTarget{}, domain.NotFound(
		apiv3.CodeNoRecipient,
		fmt.Sprintf("Target agent %q was not found in this thread.", ref),
		"Verify the participant reference.",
	)
}

func removeTargetByName(currentParts []domain.ThreadParticipant, ref string) (removeParticipantTarget, error) {
	for _, p := range currentParts {
		if !strings.EqualFold(p.AgentName, ref) {
			continue
		}
		return removeParticipantTarget{
			agentID:     p.AgentID,
			handle:      p.Handle(),
			displayRef:  p.DisplayRef(),
			agentType:   p.AgentType,
			ownerUserID: p.OwnerUserID,
		}, nil
	}
	return removeParticipantTarget{}, domain.InvalidInput(
		apiv3.CodeInvalidField,
		"Target agent reference must be formatted as name@machine or name@machine#code.",
		"Provide a valid agent handle.",
		apiv3.FieldProblem{Name: "agent", Problem: "invalid handle format"},
	)
}

func (s *MessagingService) removeTargetCreatorOwner(ctx context.Context, th domain.Thread, currentParts []domain.ThreadParticipant) int64 {
	var creatorOwnerUserID int64
	if th.OwnerUserID != nil && *th.OwnerUserID > 0 {
		return *th.OwnerUserID
	}
	if th.CreatedBy <= 0 {
		return 0
	}
	for _, p := range currentParts {
		if p.AgentID == th.CreatedBy && p.OwnerUserID > 0 {
			return p.OwnerUserID
		}
	}
	if ownerID, ownerErr := s.repo.GetAgentOwnerUserID(ctx, th.CreatedBy); ownerErr == nil {
		return ownerID
	}
	return creatorOwnerUserID
}

func (s *MessagingService) removeParticipantTx(ctx context.Context, actor domain.Actor, th domain.Thread, threadID int64, target removeParticipantTarget, now time.Time) (domain.Message, []domain.ThreadParticipant, error) {
	var sysMsg domain.Message
	var remainingParts []domain.ThreadParticipant
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		msg, parts, txErr := s.removeParticipantInTx(txCtx, actor, th, threadID, target, now)
		sysMsg = msg
		remainingParts = parts
		return txErr
	})
	if err != nil {
		return domain.Message{}, nil, err
	}
	return sysMsg, remainingParts, nil
}

func (s *MessagingService) removeParticipantInTx(txCtx context.Context, actor domain.Actor, th domain.Thread, threadID int64, target removeParticipantTarget, now time.Time) (domain.Message, []domain.ThreadParticipant, error) {
	if err := s.repo.LockThread(txCtx, threadID); err != nil {
		return domain.Message{}, nil, err
	}
	count, err := s.repo.CountThreadParticipants(txCtx, threadID)
	if err != nil {
		return domain.Message{}, nil, err
	}
	if count <= 1 {
		return domain.Message{}, nil, domain.Conflict(
			apiv3.CodeAlreadyRemoved,
			"Cannot remove the last participant of a thread.",
			"Close the thread instead.",
		)
	}
	removed, err := s.repo.RemoveParticipant(txCtx, threadID, target.agentID, target.sessionID)
	if err != nil {
		return domain.Message{}, nil, err
	}
	if removed == 0 {
		return domain.Message{}, nil, domain.NotFound(
			apiv3.CodeNotFound,
			fmt.Sprintf("%s is not a participant in thread %d.", target.handle, threadID),
			"Verify the participant list.",
		)
	}
	ident, err := s.resolveActorIdentity(txCtx, actor, now)
	if err != nil {
		return domain.Message{}, nil, err
	}
	aid := ident.agentID
	targetDisplayRef := target.displayRef
	if targetDisplayRef == "" {
		targetDisplayRef = target.handle
	}
	evPayload, _ := json.Marshal(map[string]any{
		"retire":      targetDisplayRef,
		"agent_id":    target.agentID,
		"qui":         ident.handle,
		"by_agent_id": aid,
	})
	sysMsg, txErr := s.repo.CreateMessage(txCtx, domain.Message{
		ThreadID:        threadID,
		OwnerUserID:     th.OwnerUserID,
		TeamID:          th.TeamID,
		Kind:            domain.MessageKindSystem,
		CausedByAgent:   &aid,
		CausedBySession: ident.sessionID,
		Content:         fmt.Sprintf("%s removed %s from the thread.", ident.handle, targetDisplayRef),
		Event:           "removed",
		EventData:       evPayload,
		CreatedAt:       now,
	})
	if txErr != nil {
		return domain.Message{}, nil, txErr
	}
	if err := s.repo.UpdateThreadLastActivity(txCtx, threadID, &sysMsg.ID, now); err != nil {
		return domain.Message{}, nil, err
	}
	remainingParts, txErr := s.repo.ListParticipants(txCtx, threadID)
	if txErr != nil {
		return domain.Message{}, nil, txErr
	}
	return sysMsg, remainingParts, nil
}
