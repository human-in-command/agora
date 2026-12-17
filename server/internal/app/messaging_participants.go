package app

// Thread participants: invitations and admission checks.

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

func (s *MessagingService) InviteParticipant(ctx context.Context, actor domain.Actor, in InviteParticipantInput) (InviteParticipantResult, error) {
	if !actor.IsAuthenticated() {
		return InviteParticipantResult{}, domain.ErrUnauthorized
	}
	reason, err := validateEntryReason(actor, in.Reason, fmt.Sprintf("odea invite %d %s --because \"<why>\"", in.ThreadID, in.AgentRef))
	if err != nil {
		return InviteParticipantResult{}, err
	}
	in.Reason = reason
	now := s.clock.Now().UTC()
	result, err := s.inviteParticipantInTx(ctx, actor, in, now)
	if err != nil {
		return InviteParticipantResult{}, err
	}
	return s.inviteParticipantResult(ctx, actor, in, result, now)
}

// inviteTxResult holds the outcome of the invite transaction.
type inviteTxResult struct {
	thread               domain.Thread
	participant          domain.ThreadParticipant
	added                bool
	parts                []domain.ThreadParticipant
	notifyMach           []int64
	notifyUsers          []int64
	pendingInvite        *domain.PendingAgentInvite
	pendingNew           bool
	offlineInvID         int64
	offlineExpiry        time.Time
	offlineHandle        string
	offlineTargetAgentID int64
	inviterSessionID     *int64
}

// inviteParticipantInTx resolves the target and adds, queues or defers the
// participant, all in one transaction.
func (s *MessagingService) inviteParticipantInTx(ctx context.Context, actor domain.Actor, in InviteParticipantInput, now time.Time) (inviteTxResult, error) {
	var result inviteTxResult
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		th, _, err := s.loadAuthorizedThread(txCtx, actor, in.ThreadID, true)
		if err != nil {
			return err
		}
		if th.State == domain.ThreadStateArchived {
			return domain.Conflict(
				apiv3.CodeThreadArchived,
				"Archived threads cannot accept new participants.",
				"Open a new thread instead.",
			)
		}
		inviter, err := s.resolveActorIdentity(txCtx, actor, now)
		if err != nil {
			return err
		}
		result.inviterSessionID = inviter.sessionID
		target, err := s.resolveInviteTarget(txCtx, actor, in, th)
		if err != nil {
			return err
		}
		handled, err := s.resolveInviteAdmission(txCtx, th, actor, inviter, target, in, now, &result)
		if err != nil {
			return err
		}
		if handled {
			return nil
		}
		var readsFrom int64
		if !in.History && th.LastMessageID != nil {
			readsFrom = *th.LastMessageID + 1
		}
		handled, err = s.tryCreateOfflineInvite(txCtx, actor, th, target, inviter, readsFrom, in, now, &result)
		if err != nil {
			return err
		}
		if handled {
			return nil
		}
		return s.finalizeDirectInvite(txCtx, th, target, inviter, readsFrom, in.Reason, now, &result)
	})
	if err != nil {
		return inviteTxResult{}, err
	}
	return result, nil
}

// resolveInviteTarget resolves the invite target, falling back to a team
// member's private agent in an open team thread.
func (s *MessagingService) resolveInviteTarget(txCtx context.Context, actor domain.Actor, in InviteParticipantInput, th domain.Thread) (resolvedTarget, error) {
	target, err := s.resolveTargetInScope(txCtx, actor, in.AgentRef, th.ID, th.TeamID)
	if err == nil {
		return target, nil
	}
	// In an open team thread, allow resolving a teammate's private agent
	// by agent@machine handle so we can create a pending owner-approval
	// invite without ever revealing agents outside the team.
	if th.Scope == domain.ThreadScopeTeam && th.State == domain.ThreadStateOpen && th.TeamID != nil && *th.TeamID > 0 {
		var refusal *domain.Refusal
		if errors.As(err, &refusal) && refusal.Code == apiv3.CodeUnknownAgent {
			if parsed, ref := domain.ParseAgentTarget(in.AgentRef); ref == nil && parsed.SessionCode == "" {
				if tmAgent, tmMach, tmErr := s.repo.ResolveTeamMemberAgentByHandle(txCtx, *th.TeamID, parsed.AgentName, parsed.MachineName); tmErr == nil {
					var resolvedOwnerID int64
					if tmAgent.UserID != nil {
						resolvedOwnerID = *tmAgent.UserID
					}
					return resolvedTarget{
						agentID:     tmAgent.ID,
						machineID:   tmAgent.MachineID,
						ownerUserID: resolvedOwnerID,
						agentName:   tmAgent.Name,
						agentType:   tmAgent.AgentType,
						handle:      tmAgent.Name + "@" + tmMach,
					}, nil
				}
			}
		}
	}
	return resolvedTarget{}, err
}

// resolveInviteAdmission verifies admission, granting team-operator access or
// queueing a pending invite when needed.
func (s *MessagingService) resolveInviteAdmission(txCtx context.Context, th domain.Thread, actor domain.Actor, inviter resolvedActorIdentity, target resolvedTarget, in InviteParticipantInput, now time.Time, result *inviteTxResult) (bool, error) {
	admitErr := s.verifyParticipantAdmission(txCtx, th.ID, th.Scope, th.OwnerUserID, th.TeamID, target)
	if admitErr == nil {
		return false, nil
	}
	admitted, err := s.tryGrantTeamOperatorInviteAdmission(txCtx, th, actor, target, now)
	if err != nil {
		return false, err
	}
	if admitted {
		return false, nil
	}
	handled, err := s.tryQueueTeamPendingInvite(txCtx, th, inviter, target, in, now, result)
	if err != nil {
		return false, err
	}
	if handled {
		return true, nil
	}
	return false, admitErr
}

// tryGrantTeamOperatorInviteAdmission grants thread-scoped admission when the
// acting operator adds one of their own agents to a team thread.
func (s *MessagingService) tryGrantTeamOperatorInviteAdmission(txCtx context.Context, th domain.Thread, actor domain.Actor, target resolvedTarget, now time.Time) (bool, error) {
	// In a team thread, when the acting operator adds one of their own
	// agents/sessions directly, grant thread-scoped admission immediately
	// instead of failing or queuing a self-approval invite (even if the
	// session already holds an availability in another team).
	if th.Scope != domain.ThreadScopeTeam ||
		th.TeamID == nil || *th.TeamID <= 0 ||
		isHumanAgentType(target.agentType) ||
		actor.Kind != domain.ActorOperator ||
		actor.UserID <= 0 ||
		target.ownerUserID != actor.UserID {
		return false, nil
	}
	isMember, memErr := s.repo.IsTeamMember(txCtx, *th.TeamID, actor.UserID)
	if memErr != nil {
		return false, memErr
	}
	if !isMember && !actor.PlatformAdmin {
		return false, nil
	}
	if err := s.repo.GrantThreadAgent(txCtx, th.ID, target.agentID, actor.UserID, now); err != nil {
		return false, err
	}
	return true, nil
}

// tryQueueTeamPendingInvite queues a pending owner-approval invite in an open
// team thread when the target's owner is a team member.
func (s *MessagingService) tryQueueTeamPendingInvite(txCtx context.Context, th domain.Thread, inviter resolvedActorIdentity, target resolvedTarget, in InviteParticipantInput, now time.Time, result *inviteTxResult) (bool, error) {
	// In an open team thread, if the target is a non-human agent whose
	// machine owner is a member of the thread's team, queue a pending
	// owner-approval invite instead of failing with 403 out_of_scope.
	if th.Scope != domain.ThreadScopeTeam ||
		th.State != domain.ThreadStateOpen ||
		th.TeamID == nil || *th.TeamID <= 0 ||
		isHumanAgentType(target.agentType) ||
		target.ownerUserID <= 0 {
		return false, nil
	}
	isOwnerMember, memErr := s.repo.IsTeamMember(txCtx, *th.TeamID, target.ownerUserID)
	if memErr != nil {
		return false, memErr
	}
	if !isOwnerMember {
		return false, nil
	}
	reqAgentID := inviter.agentID
	inv, created, invErr := s.repo.CreateOrReusePendingAgentInvite(txCtx, domain.PendingAgentInvite{
		ThreadID:           th.ID,
		TeamID:             *th.TeamID,
		TargetAgentID:      target.agentID,
		TargetSessionID:    target.sessionID,
		OwnerUserID:        target.ownerUserID,
		RequesterAgentID:   &reqAgentID,
		RequesterSessionID: inviter.sessionID,
		RequesterHandle:    inviter.handle,
		Reason:             strings.TrimSpace(in.Reason),
		State:              domain.PendingInviteStatePending,
		CreatedAt:          now,
	})
	if invErr != nil {
		return false, invErr
	}
	if created {
		evPayload, _ := json.Marshal(map[string]any{
			"invite_id":        inv.ID,
			"agent_id":         inv.TargetAgentID,
			"agent_name":       inv.TargetAgentName,
			"owner_user_id":    inv.OwnerUserID,
			"owner_name":       inv.OwnerName,
			"requester_handle": inv.RequesterHandle,
			"team_name":        inv.TeamName,
		})
		sysMsg, msgErr := s.repo.CreateMessage(txCtx, domain.Message{
			ThreadID:        th.ID,
			OwnerUserID:     th.OwnerUserID,
			TeamID:          th.TeamID,
			Kind:            domain.MessageKindSystem,
			CausedByAgent:   &inviter.agentID,
			CausedBySession: inviter.sessionID,
			Content:         fmt.Sprintf("Pending approval from %s: %s invited by %s.", inv.OwnerName, inv.TargetAgentName, inv.RequesterHandle),
			Event:           "invite_pending",
			EventData:       evPayload,
			CreatedAt:       now,
		})
		if msgErr != nil {
			return false, msgErr
		}
		if err := s.repo.UpdateThreadLastActivity(txCtx, th.ID, &sysMsg.ID, now); err != nil {
			return false, err
		}
		th.LastMessageID = &sysMsg.ID
		th.LastActivityAt = now
	}
	allParts, err := s.repo.ListParticipants(txCtx, th.ID)
	if err != nil {
		return false, err
	}
	result.thread = th
	result.parts = allParts
	result.pendingInvite = &inv
	result.pendingNew = created
	result.notifyMach, result.notifyUsers = collectAudience(th, allParts)
	result.notifyUsers = appendUniqueInt64(result.notifyUsers, inv.OwnerUserID)
	return true, nil
}

// tryCreateOfflineInvite records a pending invitation for an agent without
// any live session, reporting whether it handled the invite.
func (s *MessagingService) tryCreateOfflineInvite(txCtx context.Context, actor domain.Actor, th domain.Thread, target resolvedTarget, inviter resolvedActorIdentity, readsFrom int64, in InviteParticipantInput, now time.Time, result *inviteTxResult) (bool, error) {
	// An agent without any live session cannot join yet: record a pending
	// invitation that its next declared session will accept.
	if isHumanAgentType(target.agentType) || target.sessionID != nil {
		return false, nil
	}
	live, liveErr := s.repo.AgentHasLiveSession(txCtx, target.agentID)
	if liveErr != nil {
		return false, liveErr
	}
	if live {
		return false, nil
	}
	kind := "agent"
	if actor.Kind == domain.ActorOperator {
		kind = "operator"
	}
	expires := now.Add(offlineInvitationTTL)
	invID, created, cErr := s.repo.CreateOfflineInvitation(txCtx, ports.OfflineInvitationInput{
		ThreadID:       th.ID,
		AgentID:        target.agentID,
		InvitedBy:      &inviter.agentID,
		InvitedByKind:  kind,
		InvitedByLabel: domain.TruncateRunes(inviter.handle, 200),
		IncludeHistory: in.History,
		ReadsFrom:      readsFrom,
		CreatedAt:      now,
		ExpiresAt:      expires,
	})
	if cErr != nil {
		return false, cErr
	}
	if created {
		evMap := map[string]any{
			"invite":      target.handle,
			"agent_id":    target.agentID,
			"by":          inviter.handle,
			"by_agent_id": inviter.agentID,
			"state":       "pending",
		}
		// The sessions the line speaks of: the role it reads is that of the one who
		// invites, and of the one that enters when it already has a session (#943).
		withLineSession(evMap, "by_session_id", inviter.sessionID)
		withLineSession(evMap, "session_id", target.sessionID)
		if reason := strings.TrimSpace(in.Reason); reason != "" {
			evMap["reason"] = reason
		}
		evPayload, _ := json.Marshal(evMap)
		sysMsg, msgErr := s.repo.CreateMessage(txCtx, domain.Message{
			ThreadID:        th.ID,
			OwnerUserID:     th.OwnerUserID,
			TeamID:          th.TeamID,
			Kind:            domain.MessageKindSystem,
			CausedByAgent:   &inviter.agentID,
			CausedBySession: inviter.sessionID,
			Content:         fmt.Sprintf("%s invited %s: waiting for its next session%s.", inviter.handle, target.handle, entryReasonTail(in.Reason)),
			Event:           "invited",
			EventData:       evPayload,
			CreatedAt:       now,
		})
		if msgErr != nil {
			return false, msgErr
		}
		if err := s.repo.SetOfflineInvitationMessage(txCtx, invID, sysMsg.ID); err != nil {
			return false, err
		}
		if err := s.repo.UpdateThreadLastActivity(txCtx, th.ID, &sysMsg.ID, now); err != nil {
			return false, err
		}
		th.LastMessageID = &sysMsg.ID
		th.LastActivityAt = now
	}
	allParts, err := s.repo.ListParticipants(txCtx, th.ID)
	if err != nil {
		return false, err
	}
	result.thread = th
	result.parts = allParts
	result.offlineInvID = invID
	result.offlineExpiry = expires
	result.offlineHandle = target.handle
	result.offlineTargetAgentID = target.agentID
	return true, nil
}

// finalizeDirectInvite adds the target directly and completes the result.
func (s *MessagingService) finalizeDirectInvite(txCtx context.Context, th domain.Thread, target resolvedTarget, inviter resolvedActorIdentity, readsFrom int64, reason string, now time.Time, result *inviteTxResult) error {
	p, wasAdded, updatedThread, err := s.addInviteParticipant(txCtx, th, target, inviter, readsFrom, reason, now)
	if err != nil {
		return err
	}
	allParts, err := s.repo.ListParticipants(txCtx, th.ID)
	if err != nil {
		return err
	}
	result.thread = updatedThread
	result.participant = p
	result.added = wasAdded
	result.parts = allParts
	result.notifyMach, result.notifyUsers = collectAudience(updatedThread, allParts)
	return nil
}

// addInviteParticipant adds the target directly and posts the arrival line,
// which names the inviter and says why (#943).
func (s *MessagingService) addInviteParticipant(txCtx context.Context, th domain.Thread, target resolvedTarget, inviter resolvedActorIdentity, readsFrom int64, reason string, now time.Time) (domain.ThreadParticipant, bool, domain.Thread, error) {
	p, wasAdded, err := s.repo.AddParticipant(txCtx, domain.ThreadParticipant{
		ThreadID:  th.ID,
		AgentID:   target.agentID,
		SessionID: target.sessionID,
		Role:      domain.ParticipantRoleMember,
		JoinedAt:  now,
		AddedBy:   &inviter.agentID,
		ReadsFrom: readsFrom,
	})
	if err != nil {
		return domain.ThreadParticipant{}, false, th, err
	}
	if wasAdded {
		inviteRef := target.displayRef()
		evMap := map[string]any{
			"invite":      inviteRef,
			"agent_id":    target.agentID,
			"qui":         inviter.handle,
			"by_agent_id": inviter.agentID,
		}
		// The sessions the line speaks of: the one that enters and the one that
		// brings it in, so each side reads its own role (#943).
		withLineSession(evMap, "session_id", target.sessionID)
		withLineSession(evMap, "by_session_id", inviter.sessionID)
		if reason != "" {
			evMap["reason"] = reason
		}
		evPayload, _ := json.Marshal(evMap)
		sysMsg, err := s.repo.CreateMessage(txCtx, domain.Message{
			ThreadID:        th.ID,
			OwnerUserID:     th.OwnerUserID,
			TeamID:          th.TeamID,
			Kind:            domain.MessageKindSystem,
			CausedByAgent:   &inviter.agentID,
			CausedBySession: inviter.sessionID,
			Content:         fmt.Sprintf("%s invited by %s%s.", inviteRef, inviter.handle, entryReasonNote(reason)),
			Event:           "invited",
			EventData:       evPayload,
			CreatedAt:       now,
		})
		if err != nil {
			return domain.ThreadParticipant{}, false, th, err
		}
		if err := s.repo.UpdateThreadLastActivity(txCtx, th.ID, &sysMsg.ID, now); err != nil {
			return domain.ThreadParticipant{}, false, th, err
		}
		th.LastMessageID = &sysMsg.ID
		th.LastActivityAt = now
		line := domain.ThreadRefLine("Invited to ", th.Subject, th.ID, "")
		if _, err := s.repo.CreateBreadcrumb(txCtx, domain.Breadcrumb{
			ToAgent:   target.agentID,
			ThreadID:  &th.ID,
			Kind:      domain.BreadcrumbKindInvitation,
			Line:      line,
			FromAgent: &inviter.agentID,
			CreatedAt: now,
			ToSession: target.sessionID,
		}); err != nil {
			return domain.ThreadParticipant{}, false, th, err
		}
	}
	return p, wasAdded, th, nil
}

// inviteParticipantResult publishes follow-ups and builds the result.
func (s *MessagingService) inviteParticipantResult(ctx context.Context, actor domain.Actor, in InviteParticipantInput, result inviteTxResult, now time.Time) (InviteParticipantResult, error) {
	if result.pendingInvite != nil {
		if result.pendingNew {
			s.publishThreadEvent(ctx, result.thread, result.notifyMach, result.notifyUsers, "pending_agent_invite", map[string]any{
				"invite_id":       result.pendingInvite.ID,
				"thread_id":       result.thread.ID,
				"team_id":         result.pendingInvite.TeamID,
				"target_agent_id": result.pendingInvite.TargetAgentID,
				"owner_user_id":   result.pendingInvite.OwnerUserID,
			}, now)
		}
		return InviteParticipantResult{
			Pending:       true,
			PendingInvite: result.pendingInvite,
		}, nil
	}
	if result.offlineInvID > 0 {
		detail, err := s.buildThreadDetail(ctx, result.thread, result.parts)
		if err != nil {
			return InviteParticipantResult{}, err
		}
		return InviteParticipantResult{
			Thread:               detail,
			Offline:              true,
			OfflineInvitationID:  result.offlineInvID,
			OfflineExpiresAt:     result.offlineExpiry,
			OfflineTargetAgentID: result.offlineTargetAgentID,
			OfflineTargetHandle:  result.offlineHandle,
			Warning: fmt.Sprintf("%s has no open session: the invitation is waiting for its next session, which will join the thread (expires %s).",
				result.offlineHandle, result.offlineExpiry.UTC().Format("2006-01-02 15:04")),
		}, nil
	}
	if result.added {
		s.publishThreadEvent(ctx, result.thread, result.notifyMach, result.notifyUsers, "participant_added", map[string]any{
			"thread_id": result.thread.ID,
			"agent_id":  result.participant.AgentID,
		}, now)
		s.wakeHibernatedForOpenThread(ctx, result.thread, result.inviterSessionID, "participant_added", result.participant.AgentID)
	}
	warning := ""
	if result.added {
		warning = s.inviteThreadWarning(ctx, actor, result.thread, result.participant, in.History)
	}
	detail, err := s.buildThreadDetail(ctx, result.thread, result.parts)
	if err != nil {
		return InviteParticipantResult{}, err
	}
	return InviteParticipantResult{
		Participant: result.participant,
		Added:       result.added,
		Thread:      detail,
		Warning:     warning,
	}, nil
}

func (s *MessagingService) verifyParticipantAdmission(
	ctx context.Context,
	threadID int64,
	scope string,
	ownerUserID *int64,
	teamID *int64,
	target resolvedTarget,
) error {
	switch scope {
	case domain.ThreadScopeTeam:
		return s.verifyTeamParticipantAdmission(ctx, threadID, teamID, target)
	case domain.ThreadScopePersonal:
		if ownerUserID == nil || target.ownerUserID != *ownerUserID {
			return domain.Forbidden(
				apiv3.CodeOutOfScope,
				"Only agents owned by the thread owner can participate in a personal thread.",
				"Open a team thread to collaborate with teammates or their available agents.",
			)
		}
		return nil
	}
	return nil
}

// verifyTeamParticipantAdmission verifies team membership or availability.
func (s *MessagingService) verifyTeamParticipantAdmission(ctx context.Context, threadID int64, teamID *int64, target resolvedTarget) error {
	if teamID == nil || *teamID <= 0 {
		return domain.Forbidden(
			apiv3.CodeOutOfScope,
			"Team thread is missing a valid team scope.",
			"Select a valid team for this thread.",
		)
	}
	if isHumanAgentType(target.agentType) {
		if target.ownerUserID <= 0 {
			return domain.Forbidden(
				apiv3.CodeOutOfScope,
				"This user is not a member of the thread's team.",
				"Only members of the team can participate in a team thread.",
			)
		}
		isMember, err := s.repo.IsTeamMember(ctx, *teamID, target.ownerUserID)
		if err != nil {
			return err
		}
		if !isMember {
			return domain.Forbidden(
				apiv3.CodeOutOfScope,
				"This user is not a member of the thread's team.",
				"Only members of the team can participate in a team thread.",
			)
		}
		return nil
	}
	available, err := s.teamAgentAvailability(ctx, threadID, teamID, target)
	if err != nil {
		return err
	}
	if !available {
		return domain.Forbidden(
			apiv3.CodeOutOfScope,
			"This agent does not have an active availability for this team.",
			"Grant an active team availability for this agent before adding it to a team thread.",
		)
	}
	return nil
}

// teamAgentAvailability reports whether a non-human target agent has an
// active team availability or a thread agent grant.
func (s *MessagingService) teamAgentAvailability(ctx context.Context, threadID int64, teamID *int64, target resolvedTarget) (bool, error) {
	var available bool
	if target.sessionID != nil && *target.sessionID > 0 {
		var err error
		available, err = s.repo.HasActiveLiaisonAvailability(ctx, target.agentID, *teamID, target.sessionID, "listen")
		if err != nil {
			return false, err
		}
	} else {
		lsid, _, _, ended, found, err := s.repo.GetActiveListeningLiaison(ctx, target.agentID, *teamID)
		if err != nil {
			return false, err
		}
		if found && lsid == nil && !ended {
			available = true
		}
	}
	if !available && threadID > 0 {
		var err error
		available, err = s.repo.HasActiveThreadAgentGrant(ctx, threadID, target.agentID)
		if err != nil {
			return false, err
		}
	}
	return available, nil
}
