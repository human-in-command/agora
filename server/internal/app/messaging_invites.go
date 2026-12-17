package app

// Thread joins and pending invitation decisions.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// InviteParticipant adds an agent or session to an existing thread.
// JoinThread adds the authenticated caller (human operator or agent session) to
// a thread they are allowed to access. Idempotent when already a participant.
func (s *MessagingService) JoinThread(ctx context.Context, actor domain.Actor, threadID int64, reason string) (InviteParticipantResult, error) {
	reason, err := joinEntryReason(actor, threadID, reason)
	if err != nil {
		return InviteParticipantResult{}, err
	}
	now := s.clock.Now().UTC()
	var (
		thread      domain.Thread
		participant domain.ThreadParticipant
		added       bool
		sysMsgID    int64
		notifyMach  []int64
		notifyUsers []int64
	)
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		th, _, err := s.loadAuthorizedThreadWithJoin(txCtx, actor, threadID, false, true)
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
		me, err := s.resolveActorIdentity(txCtx, actor, now)
		if err != nil {
			return err
		}
		if actor.Kind == domain.ActorSession {
			if err := s.verifyParticipantAdmission(txCtx, th.ID, th.Scope, th.OwnerUserID, th.TeamID, resolvedTarget{
				agentID:     me.agentID,
				sessionID:   me.sessionID,
				ownerUserID: actor.UserID,
			}); err != nil {
				return err
			}
		}
		// Keep reads_from = 0 so joining a thread preserves access to prior
		// history. Seed thread_receipts for sessions instead to avoid replaying
		// historical messages over push delivery.
		p, wasAdded, joinMsgID, err := s.addJoinThreadParticipant(txCtx, th, me, actor, reason, now)
		if err != nil {
			return err
		}
		sysMsgID = joinMsgID
		if err := s.seedJoinThreadReceipt(txCtx, actor, th, sysMsgID, now); err != nil {
			return err
		}
		thread = th
		participant = p
		added = wasAdded
		if wasAdded {
			allParts, err := s.repo.ListParticipants(txCtx, th.ID)
			if err != nil {
				return err
			}
			notifyMach, notifyUsers = collectAudience(th, allParts)
		}
		return nil
	})
	if err != nil {
		return InviteParticipantResult{}, err
	}
	if added {
		s.publishThreadEvent(ctx, thread, notifyMach, notifyUsers, "participant_added", map[string]any{
			"thread_id":         thread.ID,
			"agent_id":          participant.AgentID,
			"system_message_id": sysMsgID,
		}, now)
		if sysMsgID > 0 {
			s.publishThreadEvent(ctx, thread, notifyMach, notifyUsers, "message_created", map[string]any{
				"thread_id":  thread.ID,
				"message_id": sysMsgID,
				"kind":       domain.MessageKindSystem,
			}, now)
		}
	}
	return InviteParticipantResult{
		Participant: participant,
		Added:       added,
	}, nil
}

// addJoinThreadParticipant adds the caller (if new) and posts the joined message.
func (s *MessagingService) addJoinThreadParticipant(txCtx context.Context, th domain.Thread, me resolvedActorIdentity, actor domain.Actor, reason string, now time.Time) (domain.ThreadParticipant, bool, int64, error) {
	p, wasAdded, err := s.repo.AddParticipant(txCtx, domain.ThreadParticipant{
		ThreadID:  th.ID,
		AgentID:   me.agentID,
		SessionID: me.sessionID,
		Role:      domain.ParticipantRoleMember,
		JoinedAt:  now,
		AddedBy:   &me.agentID,
		ReadsFrom: 0,
	})
	if err != nil {
		return domain.ThreadParticipant{}, false, 0, err
	}
	if !wasAdded {
		return p, false, 0, nil
	}
	msgID, err := s.postJoinThreadMessage(txCtx, th, me, actor, reason, now)
	if err != nil {
		return domain.ThreadParticipant{}, false, 0, err
	}
	return p, true, msgID, nil
}

// postJoinThreadMessage posts the joined system message for a new participant.
// The line says that the caller came on its own, and why (#943).
func (s *MessagingService) postJoinThreadMessage(txCtx context.Context, th domain.Thread, me resolvedActorIdentity, actor domain.Actor, reason string, now time.Time) (int64, error) {
	byKind := "agent"
	if actor.Kind == domain.ActorOperator {
		byKind = "human"
	}
	// The line names the handle, never a role: a foreign viewer must be able to
	// read the public name in its place (#877), and the mask keys on the handle.
	evMap := map[string]any{
		"by":       byKind,
		"who":      me.handle,
		"agent_id": me.agentID,
	}
	// The session the line speaks of: the role it reads is that one's, never the
	// role of another session of the same agent (#943).
	withLineSession(evMap, "session_id", me.sessionID)
	if reason != "" {
		evMap["reason"] = reason
	}
	evData, _ := json.Marshal(evMap)
	sysMsg, err := s.repo.CreateMessage(txCtx, domain.Message{
		ThreadID:        th.ID,
		OwnerUserID:     th.OwnerUserID,
		TeamID:          th.TeamID,
		Kind:            domain.MessageKindSystem,
		CausedByAgent:   &me.agentID,
		CausedBySession: me.sessionID,
		Content:         fmt.Sprintf("%s came on its own%s.", me.handle, entryReasonNote(reason)),
		Event:           "joined",
		EventData:       evData,
		CreatedAt:       now,
	})
	if err != nil {
		return 0, err
	}
	if err := s.repo.UpdateThreadLastActivity(txCtx, th.ID, &sysMsg.ID, now); err != nil {
		return 0, err
	}
	return sysMsg.ID, nil
}

// seedJoinThreadReceipt seeds the joining session's receipt up to the latest message.
func (s *MessagingService) seedJoinThreadReceipt(txCtx context.Context, actor domain.Actor, th domain.Thread, sysMsgID int64, now time.Time) error {
	if actor.Kind != domain.ActorSession || actor.SessionID <= 0 {
		return nil
	}
	maxMsgID, err := s.repo.GetThreadMaxMessageID(txCtx, th.ID)
	if err != nil {
		return err
	}
	if sysMsgID > maxMsgID {
		maxMsgID = sysMsgID
	}
	return s.repo.SeedThreadReceipt(txCtx, domain.ThreadReceipt{
		SessionID:    actor.SessionID,
		ThreadID:     th.ID,
		ReceivedUpto: maxMsgID,
		ReceivedAt:   now,
		Mode:         "push",
	})
}

// DecidePendingInvite lets the human owner of a privately owned agent approve
// (for one thread or for the whole team) or refuse a pending team invitation.
func (s *MessagingService) DecidePendingInvite(ctx context.Context, actor domain.Actor, in DecidePendingInviteInput) (DecidePendingInviteResult, error) {
	action, direction, err := validateDecidePendingInvite(actor, in)
	if err != nil {
		return DecidePendingInviteResult{}, err
	}
	now := s.clock.Now().UTC()
	var (
		thread      domain.Thread
		result      DecidePendingInviteResult
		notifyMach  []int64
		notifyUsers []int64
		eventType   string
	)
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		inv, th, decider, err := s.loadPendingInviteDecision(txCtx, actor, in, now)
		if err != nil {
			return err
		}
		decision, err := s.applyPendingInviteDecision(txCtx, actor, inv, th, decider, action, direction, now)
		if err != nil {
			return err
		}
		result.Participant = decision.participant
		sysMsg, err := s.finalizePendingInviteDecision(txCtx, actor, inv, th, decider, action, decision, now)
		if err != nil {
			return err
		}
		eventType = decision.eventType
		allParts, err := s.repo.ListParticipants(txCtx, th.ID)
		if err != nil {
			return err
		}
		inv.State = decision.newState
		inv.DecidedAt = &now
		decBy := actor.UserID
		inv.DecidedBy = &decBy
		result.Invite = inv
		result.Action = action
		result.Direction = direction
		result.SystemMessage = &sysMsg
		thread = th
		notifyMach, notifyUsers = collectAudience(th, allParts)
		notifyUsers = appendUniqueInt64(notifyUsers, inv.OwnerUserID)
		if inv.TargetMachineID > 0 {
			notifyMach = appendUniqueInt64(notifyMach, inv.TargetMachineID)
		}
		return nil
	})
	if err != nil {
		return DecidePendingInviteResult{}, err
	}
	s.publishThreadEvent(ctx, thread, notifyMach, notifyUsers, eventType, map[string]any{
		"invite_id":       result.Invite.ID,
		"thread_id":       thread.ID,
		"action":          action,
		"target_agent_id": result.Invite.TargetAgentID,
		"owner_user_id":   result.Invite.OwnerUserID,
	}, now)
	return result, nil
}

// validateDecidePendingInvite validates the actor, action and direction.
func validateDecidePendingInvite(actor domain.Actor, in DecidePendingInviteInput) (string, string, error) {
	if !actor.IsAuthenticated() {
		return "", "", domain.ErrUnauthorized
	}
	if actor.Kind != domain.ActorOperator || actor.UserID <= 0 {
		return "", "", domain.Forbidden(
			apiv3.CodeAccessDenied,
			"Only the human owner of the agent can decide a pending invitation.",
			"Sign in to the web interface as the agent owner to approve or refuse.",
		)
	}
	action := strings.TrimSpace(in.Action)
	if action != "thread_only" && action != "lend_team" && action != "refuse" {
		return "", "", domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Unsupported invite decision action %q.", action),
			"Use one of: thread_only, lend_team, refuse.",
		)
	}
	direction := strings.TrimSpace(in.Direction)
	if direction == "" {
		direction = "listen"
	}
	if direction != "listen" && direction != "open" && direction != "both" {
		return "", "", domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Unsupported availability direction %q.", direction),
			"Use one of: listen, open, both.",
		)
	}
	return action, direction, nil
}

// loadPendingInviteDecision loads the invite, its thread and the decider.
func (s *MessagingService) loadPendingInviteDecision(txCtx context.Context, actor domain.Actor, in DecidePendingInviteInput, now time.Time) (domain.PendingAgentInvite, domain.Thread, resolvedActorIdentity, error) {
	inv, err := s.repo.GetPendingAgentInvite(txCtx, in.InviteID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.PendingAgentInvite{}, domain.Thread{}, resolvedActorIdentity{}, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Pending invitation %d was not found.", in.InviteID),
				"Verify the invitation ID and retry.",
			)
		}
		return domain.PendingAgentInvite{}, domain.Thread{}, resolvedActorIdentity{}, err
	}
	if inv.OwnerUserID != actor.UserID {
		return domain.PendingAgentInvite{}, domain.Thread{}, resolvedActorIdentity{}, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"Only the owner of the invited agent can decide this request.",
			"Ask the agent owner to approve or refuse the invitation.",
		)
	}
	if inv.State != domain.PendingInviteStatePending {
		return domain.PendingAgentInvite{}, domain.Thread{}, resolvedActorIdentity{}, domain.Conflict(
			apiv3.CodeInvalidField,
			"This invitation has already been decided.",
			"Reload the thread or your pending requests.",
		)
	}
	th, err := s.repo.GetThread(txCtx, inv.ThreadID)
	if err != nil {
		return domain.PendingAgentInvite{}, domain.Thread{}, resolvedActorIdentity{}, err
	}
	decider, err := s.resolveActorIdentity(txCtx, actor, now)
	if err != nil {
		return domain.PendingAgentInvite{}, domain.Thread{}, resolvedActorIdentity{}, err
	}
	return inv, th, decider, nil
}

// pendingInviteDecision is the outcome of applying one invite decision.
type pendingInviteDecision struct {
	newState    string
	sysContent  string
	sysEvent    string
	evData      map[string]any
	eventType   string
	participant *domain.ThreadParticipant
}

// applyPendingInviteDecision executes the grant/availability side of a decision.
func (s *MessagingService) applyPendingInviteDecision(txCtx context.Context, actor domain.Actor, inv domain.PendingAgentInvite, th domain.Thread, decider resolvedActorIdentity, action, direction string, now time.Time) (pendingInviteDecision, error) {
	switch action {
	case "thread_only":
		if th.State != domain.ThreadStateOpen {
			return pendingInviteDecision{}, domain.Conflict(
				apiv3.CodeThreadClosed,
				"Cannot approve a thread-only grant on a closed or archived thread.",
				"Reopen the thread first or refuse the invitation.",
			)
		}
		if err := s.repo.GrantThreadAgent(txCtx, th.ID, inv.TargetAgentID, actor.UserID, now); err != nil {
			return pendingInviteDecision{}, err
		}
		// Seed thread_receipts before posting the approval message so an
		// already-running target session receives the new line without
		// replaying older messages over push, while reads_from = 0 lets it
		// read full thread history on demand.
		if err := s.seedInviteTargetThreadReceipt(txCtx, th, inv, now); err != nil {
			return pendingInviteDecision{}, err
		}
		approvalData := map[string]any{
			"invite_id":     inv.ID,
			"action":        "thread_only",
			"agent_id":      inv.TargetAgentID,
			"agent_name":    inv.TargetAgentName,
			"owner_user_id": inv.OwnerUserID,
			"owner_name":    inv.OwnerName,
		}
		if reason := strings.TrimSpace(inv.Reason); reason != "" {
			approvalData["reason"] = reason
		}
		return s.addInviteDecisionParticipant(txCtx, th, inv, decider, now, domain.PendingInviteStateApprovedThread, "invite_approved",
			fmt.Sprintf("%s approved for this thread by %s%s.", inv.TargetAgentName, inv.OwnerName, entryReasonTail(inv.Reason)),
			approvalData, "participant_added")
	case "lend_team":
		if err := s.repo.UpsertTeamAvailability(txCtx, inv.TargetAgentID, inv.TeamID, direction, actor.UserID, inv.TargetSessionID, now); err != nil {
			return pendingInviteDecision{}, err
		}
		decision := pendingInviteDecision{
			newState:   domain.PendingInviteStateApprovedTeam,
			sysEvent:   "invite_approved",
			sysContent: fmt.Sprintf("%s lent to %s and joined the thread%s.", inv.TargetAgentName, inv.TeamName, entryReasonTail(inv.Reason)),
			evData: map[string]any{
				"invite_id":     inv.ID,
				"action":        "lend_team",
				"direction":     direction,
				"agent_id":      inv.TargetAgentID,
				"agent_name":    inv.TargetAgentName,
				"owner_user_id": inv.OwnerUserID,
				"owner_name":    inv.OwnerName,
				"team_name":     inv.TeamName,
			},
			eventType: "participant_added",
		}
		if reason := strings.TrimSpace(inv.Reason); reason != "" {
			decision.evData["reason"] = reason
		}
		if th.State == domain.ThreadStateOpen {
			if err := s.seedInviteTargetThreadReceipt(txCtx, th, inv, now); err != nil {
				return pendingInviteDecision{}, err
			}
			p, err := s.addInviteeParticipant(txCtx, th, inv, decider, now)
			if err != nil {
				return pendingInviteDecision{}, err
			}
			decision.participant = &p
		}
		return decision, nil
	default: // refuse
		return pendingInviteDecision{
			newState:   domain.PendingInviteStateRefused,
			sysEvent:   "invite_refused",
			sysContent: fmt.Sprintf("Invitation of %s refused by %s.", inv.TargetAgentName, inv.OwnerName),
			evData: map[string]any{
				"invite_id":        inv.ID,
				"action":           "refuse",
				"agent_id":         inv.TargetAgentID,
				"agent_name":       inv.TargetAgentName,
				"owner_user_id":    inv.OwnerUserID,
				"owner_name":       inv.OwnerName,
				"requester_handle": inv.RequesterHandle,
			},
			eventType: "pending_agent_invite_decided",
		}, nil
	}
}

// addInviteDecisionParticipant adds the invitee and packs the decision outcome.
func (s *MessagingService) addInviteDecisionParticipant(txCtx context.Context, th domain.Thread, inv domain.PendingAgentInvite, decider resolvedActorIdentity, now time.Time, newState, sysEvent, sysContent string, evData map[string]any, eventType string) (pendingInviteDecision, error) {
	p, err := s.addInviteeParticipant(txCtx, th, inv, decider, now)
	if err != nil {
		return pendingInviteDecision{}, err
	}
	return pendingInviteDecision{
		newState:    newState,
		sysContent:  sysContent,
		sysEvent:    sysEvent,
		evData:      evData,
		eventType:   eventType,
		participant: &p,
	}, nil
}

// addInviteeParticipant adds the invited agent to the thread.
func (s *MessagingService) addInviteeParticipant(txCtx context.Context, th domain.Thread, inv domain.PendingAgentInvite, decider resolvedActorIdentity, now time.Time) (domain.ThreadParticipant, error) {
	p, _, err := s.repo.AddParticipant(txCtx, domain.ThreadParticipant{
		ThreadID:  th.ID,
		AgentID:   inv.TargetAgentID,
		SessionID: inv.TargetSessionID,
		Role:      domain.ParticipantRoleMember,
		JoinedAt:  now,
		AddedBy:   &decider.agentID,
		ReadsFrom: 0,
	})
	if err != nil {
		return domain.ThreadParticipant{}, err
	}
	return p, nil
}

// seedInviteTargetThreadReceipt seeds the target session's receipt to the
// thread's latest message before the decision message is posted.
func (s *MessagingService) seedInviteTargetThreadReceipt(txCtx context.Context, th domain.Thread, inv domain.PendingAgentInvite, now time.Time) error {
	if inv.TargetSessionID == nil || *inv.TargetSessionID <= 0 {
		return nil
	}
	maxMsgID, err := s.repo.GetThreadMaxMessageID(txCtx, th.ID)
	if err != nil {
		return err
	}
	return s.repo.SeedThreadReceipt(txCtx, domain.ThreadReceipt{
		SessionID:    *inv.TargetSessionID,
		ThreadID:     th.ID,
		ReceivedUpto: maxMsgID,
		ReceivedAt:   now,
		Mode:         "push",
	})
}

// finalizePendingInviteDecision records the decision, posts its system
// message and leaves the invitation breadcrumb for approvals.
func (s *MessagingService) finalizePendingInviteDecision(txCtx context.Context, actor domain.Actor, inv domain.PendingAgentInvite, th domain.Thread, decider resolvedActorIdentity, action string, decision pendingInviteDecision, now time.Time) (domain.Message, error) {
	updated, err := s.repo.DecidePendingAgentInvite(txCtx, inv.ID, decision.newState, actor.UserID, now)
	if err != nil {
		return domain.Message{}, err
	}
	if !updated {
		return domain.Message{}, domain.Conflict(
			apiv3.CodeInvalidField,
			"This invitation has already been decided.",
			"Reload the thread or your pending requests.",
		)
	}
	evRaw, _ := json.Marshal(decision.evData)
	sysMsg, err := s.repo.CreateMessage(txCtx, domain.Message{
		ThreadID:        th.ID,
		OwnerUserID:     th.OwnerUserID,
		TeamID:          th.TeamID,
		Kind:            domain.MessageKindSystem,
		CausedByAgent:   &decider.agentID,
		CausedBySession: decider.sessionID,
		Content:         decision.sysContent,
		Event:           decision.sysEvent,
		EventData:       evRaw,
		CreatedAt:       now,
	})
	if err != nil {
		return domain.Message{}, err
	}
	if err := s.repo.UpdateThreadLastActivity(txCtx, th.ID, &sysMsg.ID, now); err != nil {
		return domain.Message{}, err
	}
	if action == "thread_only" || action == "lend_team" {
		line := domain.ThreadRefLine("Approved for ", th.Subject, th.ID, "")
		if _, err := s.repo.CreateBreadcrumb(txCtx, domain.Breadcrumb{
			ToAgent:   inv.TargetAgentID,
			ThreadID:  &th.ID,
			Kind:      domain.BreadcrumbKindInvitation,
			Line:      line,
			FromAgent: &decider.agentID,
			CreatedAt: now,
			ToSession: inv.TargetSessionID,
		}); err != nil {
			return domain.Message{}, err
		}
	}
	return sysMsg, nil
}
