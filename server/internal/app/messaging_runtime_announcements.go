package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// WithdrawRequestResult summarizes withdrawing a request message.
type WithdrawRequestResult struct {
	RequestID       int64
	ThreadID        int64
	Reason          string
	WithdrawnAt     time.Time
	WithdrawnBy     string
	SystemMessageID int64
}

// WithdrawRequest marks a request withdrawn and posts a system notice in its thread.
func (s *MessagingService) WithdrawRequest(ctx context.Context, actor domain.Actor, messageID int64, reason string) (WithdrawRequestResult, error) {
	if actor.Kind != domain.ActorSession && actor.Kind != domain.ActorOperator {
		return WithdrawRequestResult{}, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"Authentication as a session or operator is required to withdraw a request.",
			"Authenticate as the request author or operator.",
		)
	}
	reason = strings.TrimSpace(reason)
	if reason == "" || len([]rune(reason)) > 300 {
		return WithdrawRequestResult{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Withdrawal reason must be between 1 and 300 characters.",
			"Provide a concise reason for withdrawing the request.",
			apiv3.FieldProblem{Name: "reason", Problem: "required, max 300 characters"},
		)
	}

	msg, err := s.repo.GetMessage(ctx, messageID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return WithdrawRequestResult{}, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Request %d was not found.", messageID),
				"Verify the request message identifier.",
			)
		}
		return WithdrawRequestResult{}, err
	}
	th, _, err := s.loadAuthorizedThread(ctx, actor, msg.ThreadID, true)
	if err != nil {
		return WithdrawRequestResult{}, err
	}
	if msg.Kind != domain.MessageKindRequest {
		return WithdrawRequestResult{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Message %d is not a request.", messageID),
			"Provide the identifier of a request message.",
		)
	}
	if actor.Kind == domain.ActorSession && (msg.AuthorAgent == nil || *msg.AuthorAgent != actor.AgentID) {
		return WithdrawRequestResult{}, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"Only the author of a request may withdraw it.",
			"Ask the requester to withdraw this request.",
		)
	}

	now := s.clock.Now().UTC()
	var (
		withdrawnByHandle string
		sysMsg            domain.Message
		parts             []domain.ThreadParticipant
	)
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		ident, err := s.resolveActorIdentity(txCtx, actor, now)
		if err != nil {
			return err
		}
		if _, err := s.repo.WithdrawRequest(txCtx, messageID, ident.agentID, reason, now); err != nil {
			if errors.Is(err, domain.ErrConflict) {
				return domain.Conflict(
					apiv3.CodeAlreadyWithdrawn,
					fmt.Sprintf("Request %d has already been withdrawn.", messageID),
					"No further action is needed.",
				)
			}
			return err
		}
		withdrawnByHandle = ident.handle
		aid := ident.agentID
		var txErr error
		sysMsg, txErr = s.repo.CreateMessage(txCtx, domain.Message{
			ThreadID:        th.ID,
			OwnerUserID:     th.OwnerUserID,
			TeamID:          th.TeamID,
			Kind:            domain.MessageKindSystem,
			CausedByAgent:   &aid,
			CausedBySession: ident.sessionID,
			Content:         fmt.Sprintf("%s withdrew request #%d — reason: %s", ident.handle, messageID, reason),
			Event:           "request_withdrawn",
			CreatedAt:       now,
		})
		if txErr != nil {
			return txErr
		}
		if err := s.repo.UpdateThreadLastActivity(txCtx, th.ID, &sysMsg.ID, now); err != nil {
			return err
		}
		parts, txErr = s.repo.ListParticipants(txCtx, th.ID)
		return txErr
	})
	if err != nil {
		return WithdrawRequestResult{}, err
	}

	machines, users := collectAudience(th, parts)
	s.publishThreadEvent(ctx, th, machines, users, "request.withdrawn", map[string]any{
		"request_id":        messageID,
		"thread_id":         th.ID,
		"system_message_id": sysMsg.ID,
	}, now)

	return WithdrawRequestResult{
		RequestID:       messageID,
		ThreadID:        th.ID,
		Reason:          reason,
		WithdrawnAt:     now,
		WithdrawnBy:     withdrawnByHandle,
		SystemMessageID: sysMsg.ID,
	}, nil
}

// TakeAnnouncement claims an open team announcement request for the calling session or UI operator.
func (s *MessagingService) TakeAnnouncement(ctx context.Context, actor domain.Actor, messageID int64) (domain.AnnouncementTake, error) {
	if (actor.Kind != domain.ActorSession && actor.Kind != domain.ActorOperator) || actor.AgentID <= 0 {
		return domain.AnnouncementTake{}, domain.Forbidden(
			apiv3.CodeSessionRequired,
			"An active agent session or UI operator is required to take an announcement.",
			"Provide X-Agora-Session alongside X-Agora-Token, or authenticate via the web interface.",
		)
	}
	now := s.clock.Now().UTC()
	var sid *int64
	if actor.SessionID > 0 {
		v := actor.SessionID
		sid = &v
	}
	taken, liaisonThread, liaisonParts, err := s.takeAnnouncementTx(ctx, actor, messageID, sid, now)
	if err != nil {
		return taken, err
	}
	if liaisonThread.ID > 0 {
		mach, users := collectAudience(liaisonThread, liaisonParts)
		s.publishThreadEvent(ctx, liaisonThread, mach, users, "thread_created", map[string]any{
			"thread_id": liaisonThread.ID,
			"subject":   liaisonThread.Subject,
		}, now)
	}
	return taken, nil
}

func announcementNotFoundError(messageID int64) error {
	return domain.NotFound(
		apiv3.CodeNotFound,
		fmt.Sprintf("Announcement %d was not found.", messageID),
		"Verify the announcement message identifier.",
	)
}

func (s *MessagingService) takeAnnouncementTx(ctx context.Context, actor domain.Actor, messageID int64, sid *int64, now time.Time) (domain.AnnouncementTake, domain.Thread, []domain.ThreadParticipant, error) {
	var taken domain.AnnouncementTake
	var liaisonThread domain.Thread
	var liaisonParts []domain.ThreadParticipant
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		tk, liaison, parts, txErr := s.takeAnnouncementInTx(txCtx, actor, messageID, sid, now)
		taken = tk
		liaisonThread = liaison
		liaisonParts = parts
		return txErr
	})
	if err != nil {
		return taken, liaisonThread, liaisonParts, err
	}
	return taken, liaisonThread, liaisonParts, nil
}

func (s *MessagingService) takeAnnouncementInTx(txCtx context.Context, actor domain.Actor, messageID int64, sid *int64, now time.Time) (domain.AnnouncementTake, domain.Thread, []domain.ThreadParticipant, error) {
	msg, th, teamID, err := s.loadTakeableAnnouncementInTx(txCtx, actor, messageID)
	if err != nil {
		return domain.AnnouncementTake{}, domain.Thread{}, nil, err
	}
	taken, txErr := s.repo.TakeAnnouncement(txCtx, messageID, actor.AgentID, sid, now)
	if errors.Is(txErr, domain.ErrNotFound) {
		return domain.AnnouncementTake{}, domain.Thread{}, nil, announcementNotFoundError(messageID)
	}
	if errors.Is(txErr, domain.ErrConflict) {
		return domain.AnnouncementTake{}, domain.Thread{}, nil, domain.Conflict(
			apiv3.CodeAlreadyTaken,
			fmt.Sprintf("Announcement %d has already been taken.", messageID),
			"Another session already claimed this announcement.",
		)
	}
	if txErr != nil {
		return domain.AnnouncementTake{}, domain.Thread{}, nil, txErr
	}
	// The take and its hidden 1-1 thread go together, in one transaction.
	liaison, parts, txErr := s.openAnnouncementLiaisonThread(txCtx, actor, msg, th, teamID, sid, now)
	if txErr != nil {
		return taken, domain.Thread{}, nil, txErr
	}
	if txErr = s.repo.SetAnnouncementTakeLiaisonThread(txCtx, taken.ID, liaison.ID); txErr != nil {
		return taken, domain.Thread{}, nil, txErr
	}
	taken.LiaisonThreadID = &liaison.ID
	return taken, liaison, parts, nil
}

func (s *MessagingService) loadTakeableAnnouncementInTx(txCtx context.Context, actor domain.Actor, messageID int64) (domain.Message, domain.Thread, int64, error) {
	teamID, txErr := s.repo.GetAnnouncementTeamID(txCtx, messageID)
	if errors.Is(txErr, domain.ErrNotFound) {
		return domain.Message{}, domain.Thread{}, 0, announcementNotFoundError(messageID)
	}
	if txErr != nil {
		return domain.Message{}, domain.Thread{}, 0, txErr
	}
	if !actor.PlatformAdmin {
		isMember, mErr := s.repo.IsTeamMember(txCtx, teamID, actor.UserID)
		if mErr != nil {
			return domain.Message{}, domain.Thread{}, 0, mErr
		}
		if !isMember {
			return domain.Message{}, domain.Thread{}, 0, domain.Forbidden(
				apiv3.CodeTeamAccess,
				"You are not a member of the announcement's team.",
				"Join the team before claiming its announcements.",
			)
		}
	}
	msg, txErr := s.repo.GetMessage(txCtx, messageID)
	if txErr != nil {
		if errors.Is(txErr, domain.ErrNotFound) {
			return domain.Message{}, domain.Thread{}, 0, announcementNotFoundError(messageID)
		}
		return domain.Message{}, domain.Thread{}, 0, txErr
	}
	th, txErr := s.repo.GetThread(txCtx, msg.ThreadID)
	if txErr != nil {
		return domain.Message{}, domain.Thread{}, 0, txErr
	}
	if refusal := domain.DecideAnnouncementTake(domain.AnnouncementTakeState{
		MessageID:   messageID,
		AuthorAgent: msg.AuthorAgent,
		Deleted:     msg.DeletedAt != nil,
		Withdrawn:   msg.WithdrawnAt != nil,
		ThreadState: th.State,
	}, actor.AgentID); refusal != nil {
		return domain.Message{}, domain.Thread{}, 0, refusal
	}
	return msg, th, teamID, nil
}

// openAnnouncementLiaisonThread creates the hidden 1-1 thread between the
// announcer and the volunteer: a thread of the team visible to its two
// participants only, pointing back to the announcement's thread. The announcer
// is notified through the system message and an invitation breadcrumb.
func (s *MessagingService) openAnnouncementLiaisonThread(
	ctx context.Context,
	actor domain.Actor,
	msg domain.Message,
	announcementThread domain.Thread,
	teamID int64,
	volunteerSession *int64,
	now time.Time,
) (domain.Thread, []domain.ThreadParticipant, error) {
	if msg.AuthorAgent == nil {
		return domain.Thread{}, nil, domain.Conflict(
			domain.CodeAnnouncerUnavailable,
			fmt.Sprintf("Announcement %d has no author to reach.", msg.ID),
			"Nothing to do.",
		)
	}
	volunteer, err := s.resolveActorIdentity(ctx, actor, now)
	if err != nil {
		return domain.Thread{}, nil, err
	}
	refersTo := announcementThread.ID
	tid := teamID
	thread, err := s.repo.CreateThread(ctx, domain.Thread{
		Type:           "closed",
		Subject:        domain.AnnouncementLiaisonSubject(msg.ID, msg.Content),
		CreatedBy:      volunteer.agentID,
		CreatedSession: volunteer.sessionID,
		CreatedAt:      now,
		State:          domain.ThreadStateOpen,
		LastActivityAt: now,
		MandateMode:    "floating",
		RefersTo:       &refersTo,
		Scope:          domain.ThreadScopeTeam,
		TeamID:         &tid,
		TeamVisibility: "participants",
		Access:         domain.ThreadAccessInvitation,
	})
	if err != nil {
		return domain.Thread{}, nil, err
	}
	if _, _, err := s.repo.AddParticipant(ctx, domain.ThreadParticipant{
		ThreadID:  thread.ID,
		AgentID:   volunteer.agentID,
		SessionID: volunteer.sessionID,
		Role:      domain.ParticipantRoleCreator,
		JoinedAt:  now,
		AddedBy:   &volunteer.agentID,
	}); err != nil {
		return domain.Thread{}, nil, err
	}
	if _, _, err := s.repo.AddParticipant(ctx, domain.ThreadParticipant{
		ThreadID:  thread.ID,
		AgentID:   *msg.AuthorAgent,
		SessionID: msg.AuthorSession,
		Role:      domain.ParticipantRoleMember,
		JoinedAt:  now,
		AddedBy:   &volunteer.agentID,
	}); err != nil {
		return domain.Thread{}, nil, err
	}
	line := domain.TruncateRunes(fmt.Sprintf("Your announcement %d was taken: thread #%d", msg.ID, thread.ID), 200)
	if _, err := s.repo.CreateBreadcrumb(ctx, domain.Breadcrumb{
		ToAgent:   *msg.AuthorAgent,
		ThreadID:  &thread.ID,
		Kind:      domain.BreadcrumbKindInvitation,
		Line:      line,
		FromAgent: &volunteer.agentID,
		CreatedAt: now,
		ToSession: msg.AuthorSession,
	}); err != nil {
		return domain.Thread{}, nil, err
	}
	sysMsg, err := s.repo.CreateMessage(ctx, domain.Message{
		ThreadID:        thread.ID,
		OwnerUserID:     thread.OwnerUserID,
		TeamID:          thread.TeamID,
		Kind:            domain.MessageKindSystem,
		CausedByAgent:   &volunteer.agentID,
		CausedBySession: volunteer.sessionID,
		Content:         fmt.Sprintf("Thread opened: %s", thread.Subject),
		Event:           "opened",
		CreatedAt:       now,
	})
	if err != nil {
		return domain.Thread{}, nil, err
	}
	if err := s.repo.UpdateThreadLastActivity(ctx, thread.ID, &sysMsg.ID, now); err != nil {
		return domain.Thread{}, nil, err
	}
	thread.LastMessageID = &sysMsg.ID
	if volunteer.sessionID != nil {
		if err := s.repo.UpsertThreadReceipt(ctx, domain.ThreadReceipt{
			SessionID:    *volunteer.sessionID,
			ThreadID:     thread.ID,
			ReceivedUpto: sysMsg.ID,
			ReceivedAt:   now,
			Mode:         "poll",
		}); err != nil {
			return domain.Thread{}, nil, err
		}
	}
	parts, err := s.repo.ListParticipants(ctx, thread.ID)
	if err != nil {
		return domain.Thread{}, nil, err
	}
	return thread, parts, nil
}

// ReleaseAnnouncement releases a previously claimed team announcement.
func (s *MessagingService) ReleaseAnnouncement(ctx context.Context, actor domain.Actor, messageID int64) (domain.AnnouncementTake, error) {
	if (actor.Kind != domain.ActorSession && actor.Kind != domain.ActorOperator) || actor.AgentID <= 0 {
		return domain.AnnouncementTake{}, domain.Forbidden(
			apiv3.CodeSessionRequired,
			"An active agent session or UI operator is required to release an announcement.",
			"Provide X-Agora-Session alongside X-Agora-Token, or authenticate via the web interface.",
		)
	}
	now := s.clock.Now().UTC()
	var released domain.AnnouncementTake
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		teamID, txErr := s.repo.GetAnnouncementTeamID(txCtx, messageID)
		if errors.Is(txErr, domain.ErrNotFound) {
			return domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Announcement %d was not found.", messageID),
				"Verify the announcement message identifier.",
			)
		}
		if txErr != nil {
			return txErr
		}
		if !actor.PlatformAdmin {
			isMember, mErr := s.repo.IsTeamMember(txCtx, teamID, actor.UserID)
			if mErr != nil {
				return mErr
			}
			if !isMember {
				return domain.Forbidden(
					apiv3.CodeTeamAccess,
					"You are not a member of the announcement's team.",
					"Join the team before releasing its announcements.",
				)
			}
		}
		released, txErr = s.repo.ReleaseAnnouncement(txCtx, messageID, actor.AgentID, now)
		if errors.Is(txErr, domain.ErrNotFound) {
			return domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Announcement %d was not found.", messageID),
				"Verify the announcement message identifier.",
			)
		}
		if errors.Is(txErr, domain.ErrConflict) {
			return domain.Conflict(
				apiv3.CodeNotTaker,
				fmt.Sprintf("You do not currently hold announcement %d.", messageID),
				"Only the current holder can release an announcement.",
			)
		}
		return txErr
	})
	return released, err
}
