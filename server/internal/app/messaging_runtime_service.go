package app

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

// SendBreadcrumbInput holds parameters for POST /api/v3/breadcrumbs.
type SendBreadcrumbInput struct {
	To       string
	ThreadID int64
	Line     string
}

// SendBreadcrumbResult holds the created breadcrumb and resolved target handle.
type SendBreadcrumbResult struct {
	Breadcrumb domain.Breadcrumb
	ToHandle   string
}

// SendBreadcrumb posts a personal signal breadcrumb targeting another agent/session and wakes its machine.
func (s *MessagingService) SendBreadcrumb(ctx context.Context, actor domain.Actor, in SendBreadcrumbInput) (SendBreadcrumbResult, error) {
	if actor.Kind != domain.ActorSession && actor.Kind != domain.ActorOperator {
		return SendBreadcrumbResult{}, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"Authentication as a session or operator is required to send breadcrumbs.",
			"Authenticate as a session or operator.",
		)
	}
	line := strings.TrimSpace(in.Line)
	if line == "" || strings.ContainsAny(line, "\r\n") || len([]rune(line)) > 200 {
		return SendBreadcrumbResult{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Breadcrumb line must be a single line of 1 to 200 characters.",
			"Provide a concise single-line message.",
			apiv3.FieldProblem{Name: "line", Problem: "must be single-line and 1..200 characters"},
		)
	}
	if in.ThreadID <= 0 {
		return SendBreadcrumbResult{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"thread_id must be a positive integer.",
			"Provide the thread identifier to reference.",
			apiv3.FieldProblem{Name: "thread_id", Problem: "required"},
		)
	}

	th, part, err := s.loadAuthorizedThread(ctx, actor, in.ThreadID, false)
	if err != nil {
		return SendBreadcrumbResult{}, err
	}
	if actor.Kind == domain.ActorSession && part == nil {
		return SendBreadcrumbResult{}, domain.Forbidden(
			apiv3.CodeNotParticipant,
			fmt.Sprintf("You do not participate in thread %d.", th.ID),
			"Join the thread before sending a breadcrumb referencing it.",
		)
	}

	ref := strings.TrimSpace(in.To)
	if ref == "" {
		return SendBreadcrumbResult{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Target 'to' is required.",
			"Specify a target handle (agent@machine or agent@machine#code).",
			apiv3.FieldProblem{Name: "to", Problem: "required"},
		)
	}

	var (
		targetAgentID   int64
		targetSessionID *int64
		targetMachineID int64
		targetHandle    string
	)
	if idx := strings.IndexByte(ref, '#'); idx > 0 {
		code := strings.TrimSpace(ref[idx+1:])
		sess, err := s.repo.ResolveSessionByCode(ctx, actor.UserID, code)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return SendBreadcrumbResult{}, domain.NotFound(
					apiv3.CodeUnknownSession,
					fmt.Sprintf("Target session %q was not found.", ref),
					"Verify the target session code.",
				)
			}
			return SendBreadcrumbResult{}, err
		}
		targetAgentID = sess.AgentID
		sid := sess.ID
		targetSessionID = &sid
		targetMachineID = sess.MachineID
		targetHandle = sess.Handle()
	} else if at := strings.IndexByte(ref, '@'); at > 0 {
		agentName := strings.TrimSpace(ref[:at])
		machineName := strings.TrimSpace(ref[at+1:])
		ag, machName, err := s.repo.ResolveAgentByHandle(ctx, actor.UserID, agentName, machineName)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return SendBreadcrumbResult{}, domain.NotFound(
					apiv3.CodeNoRecipient,
					fmt.Sprintf("Target agent %q was not found.", ref),
					"Verify the target handle.",
				)
			}
			return SendBreadcrumbResult{}, err
		}
		if ag.AgentType == "human" {
			return SendBreadcrumbResult{}, domain.Conflict(
				apiv3.CodeHumanOnly,
				"Humans do not receive breadcrumbs.",
				"Address a request or question card to a human instead.",
			)
		}
		targetAgentID = ag.ID
		targetMachineID = ag.MachineID
		targetHandle = ag.Name + "@" + machName
	} else {
		sess, err := s.repo.ResolveSessionByCode(ctx, actor.UserID, ref)
		if err != nil {
			return SendBreadcrumbResult{}, domain.NotFound(
				apiv3.CodeNoRecipient,
				fmt.Sprintf("Target %q was not found.", ref),
				"Use handle@machine or a valid session code.",
			)
		}
		targetAgentID = sess.AgentID
		sid := sess.ID
		targetSessionID = &sid
		targetMachineID = sess.MachineID
		targetHandle = sess.Handle()
	}

	now := s.clock.Now().UTC()
	var fromAgent *int64
	if actor.AgentID > 0 {
		aid := actor.AgentID
		fromAgent = &aid
	}
	tid := th.ID
	var created domain.Breadcrumb
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var txErr error
		created, txErr = s.repo.CreateBreadcrumb(txCtx, domain.Breadcrumb{
			ToAgent:   targetAgentID,
			ToSession: targetSessionID,
			ThreadID:  &tid,
			Kind:      "signal",
			Line:      line,
			FromAgent: fromAgent,
			CreatedAt: now,
		})
		return txErr
	})
	if err != nil {
		return SendBreadcrumbResult{}, err
	}

	if targetMachineID > 0 {
		s.publishThreadEvent(ctx, th, []int64{targetMachineID}, nil, "breadcrumb.created", map[string]any{
			"breadcrumb_id": created.ID,
			"thread_id":     th.ID,
			"to":            targetHandle,
		}, now)
	}
	return SendBreadcrumbResult{
		Breadcrumb: created,
		ToHandle:   targetHandle,
	}, nil
}

// LeaveThreadResult summarizes a session leaving a thread.
type LeaveThreadResult struct {
	ThreadID        int64
	RemovedHandle   string
	Reason          string
	SystemMessageID int64
}

// LeaveThread removes the calling session or operator from an open thread and posts a system notice.
func (s *MessagingService) LeaveThread(ctx context.Context, actor domain.Actor, threadID int64, reason string) (LeaveThreadResult, error) {
	if (actor.Kind != domain.ActorSession || actor.SessionID <= 0) && actor.Kind != domain.ActorOperator {
		return LeaveThreadResult{}, domain.Forbidden(
			apiv3.CodeSessionRequired,
			"An active agent session or operator account is required to leave a thread.",
			"Provide X-Agora-Session or an interface session cookie.",
		)
	}
	reason = strings.TrimSpace(reason)
	if len([]rune(reason)) > 200 {
		return LeaveThreadResult{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Reason must be at most 200 characters.",
			"Provide a concise reason.",
			apiv3.FieldProblem{Name: "reason", Problem: "must be <= 200 characters"},
		)
	}

	now := s.clock.Now().UTC()
	var (
		th             domain.Thread
		removedHandle  string
		sysMsg         domain.Message
		remainingParts []domain.ThreadParticipant
	)
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var txErr error
		th, _, txErr = s.loadAuthorizedThread(txCtx, actor, threadID, false)
		if txErr != nil {
			return txErr
		}
		if th.State != domain.ThreadStateOpen {
			return domain.Conflict(
				apiv3.CodeThreadClosed,
				fmt.Sprintf("Thread %d is not open.", threadID),
				"Reopen the thread before leaving it.",
			)
		}
		if err := s.repo.LockThread(txCtx, threadID); err != nil {
			return err
		}
		ident, err := s.resolveActorIdentity(txCtx, actor, now)
		if err != nil {
			return err
		}
		if _, ok, err := s.repo.FindParticipant(txCtx, threadID, ident.agentID, ident.sessionID); err != nil {
			return err
		} else if !ok {
			return domain.Forbidden(
				apiv3.CodeNotParticipant,
				fmt.Sprintf("You do not participate in thread %d.", threadID),
				"Nothing to leave.",
			)
		}
		count, err := s.repo.CountThreadParticipants(txCtx, threadID)
		if err != nil {
			return err
		}
		if count <= 1 {
			return domain.Conflict(
				apiv3.CodeAlreadyRemoved,
				"The last participant cannot leave a thread.",
				"Close the thread instead.",
			)
		}
		if _, err := s.repo.RemoveParticipant(txCtx, threadID, ident.agentID, ident.sessionID); err != nil {
			return err
		}
		removedHandle = ident.handle
		content := fmt.Sprintf("%s left the thread.", ident.handle)
		if reason != "" {
			content = fmt.Sprintf("%s left the thread — reason: %s", ident.handle, reason)
		}
		aid := ident.agentID
		sysMsg, txErr = s.repo.CreateMessage(txCtx, domain.Message{
			ThreadID:        threadID,
			OwnerUserID:     th.OwnerUserID,
			TeamID:          th.TeamID,
			Kind:            domain.MessageKindSystem,
			CausedByAgent:   &aid,
			CausedBySession: ident.sessionID,
			Content:         content,
			Event:           "left",
			CreatedAt:       now,
		})
		if txErr != nil {
			return txErr
		}
		if err := s.repo.UpdateThreadLastActivity(txCtx, threadID, &sysMsg.ID, now); err != nil {
			return err
		}
		remainingParts, txErr = s.repo.ListParticipants(txCtx, threadID)
		return txErr
	})
	if err != nil {
		return LeaveThreadResult{}, err
	}

	machines, users := collectAudience(th, remainingParts)
	s.publishThreadEvent(ctx, th, machines, users, "participant.left", map[string]any{
		"thread_id":         threadID,
		"removed":           removedHandle,
		"system_message_id": sysMsg.ID,
	}, now)

	return LeaveThreadResult{
		ThreadID:        threadID,
		RemovedHandle:   removedHandle,
		Reason:          reason,
		SystemMessageID: sysMsg.ID,
	}, nil
}

// RemoveParticipantResult summarizes removing a participant from a thread.
type RemoveParticipantResult struct {
	ThreadID        int64
	RemovedHandle   string
	SystemMessageID int64
}

// RemoveParticipant removes a target participant from an open thread and posts a system notice.
func (s *MessagingService) RemoveParticipant(ctx context.Context, actor domain.Actor, threadID int64, targetRef string) (RemoveParticipantResult, error) {
	if actor.Kind != domain.ActorSession && actor.Kind != domain.ActorOperator {
		return RemoveParticipantResult{}, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"Authentication as a session or operator is required to remove a participant.",
			"Authenticate as a thread participant or operator.",
		)
	}
	th, part, err := s.loadAuthorizedThread(ctx, actor, threadID, true)
	if err != nil {
		return RemoveParticipantResult{}, err
	}
	if th.State != domain.ThreadStateOpen {
		return RemoveParticipantResult{}, domain.Conflict(
			apiv3.CodeThreadClosed,
			fmt.Sprintf("Thread %d is not open.", threadID),
			"Reopen the thread before modifying participants.",
		)
	}
	if actor.Kind == domain.ActorSession && part == nil {
		return RemoveParticipantResult{}, domain.Forbidden(
			apiv3.CodeNotParticipant,
			fmt.Sprintf("You do not participate in thread %d.", threadID),
			"Only participants may remove members from a thread.",
		)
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

	var (
		targetAgentID     int64
		targetSessionID   *int64
		targetHandle      string
		targetDisplayRef  string
		targetAgentType   string
		targetOwnerUserID int64
		matchedPart       bool
	)
	if idx := strings.IndexByte(ref, '#'); idx >= 0 {
		prefix := strings.TrimSpace(ref[:idx])
		code := strings.TrimSpace(ref[idx+1:])
		if code == "" {
			return RemoveParticipantResult{}, domain.InvalidInput(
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
			targetAgentID = p.AgentID
			sid := *p.SessionID
			targetSessionID = &sid
			targetHandle = p.Ref()
			targetDisplayRef = p.DisplayRef()
			targetAgentType = p.AgentType
			targetOwnerUserID = p.OwnerUserID
			matchedPart = true
			break
		}
		if !matchedPart {
			sess, err := s.repo.ResolveSessionByCode(ctx, actor.UserID, code)
			if err != nil {
				return RemoveParticipantResult{}, domain.NotFound(
					apiv3.CodeUnknownSession,
					fmt.Sprintf("Target session %q was not found.", ref),
					"Verify the target session code.",
				)
			}
			targetAgentID = sess.AgentID
			sid := sess.ID
			targetSessionID = &sid
			targetHandle = sess.Handle()
			if role := strings.TrimSpace(sess.Role); role != "" {
				targetDisplayRef = sess.Handle() + "#" + role
			} else {
				targetDisplayRef = targetHandle
			}
			targetAgentType = sess.AgentType
			targetOwnerUserID = sess.OwnerUserID
		}
	} else if at := strings.IndexByte(ref, '@'); at > 0 {
		agentName := strings.TrimSpace(ref[:at])
		machineName := strings.TrimSpace(ref[at+1:])
		for _, p := range currentParts {
			if strings.EqualFold(p.AgentName, agentName) && strings.EqualFold(p.MachineName, machineName) {
				targetAgentID = p.AgentID
				targetHandle = p.Handle()
				targetDisplayRef = p.DisplayRef()
				targetAgentType = p.AgentType
				targetOwnerUserID = p.OwnerUserID
				matchedPart = true
				break
			}
		}
		if !matchedPart {
			ag, machName, err := s.repo.ResolveAgentByHandle(ctx, actor.UserID, agentName, machineName)
			if err != nil {
				return RemoveParticipantResult{}, domain.NotFound(
					apiv3.CodeNoRecipient,
					fmt.Sprintf("Target agent %q was not found.", ref),
					"Verify the target handle.",
				)
			}
			targetAgentID = ag.ID
			targetHandle = ag.Name + "@" + machName
			targetDisplayRef = targetHandle
			targetAgentType = ag.AgentType
			if ag.UserID != nil {
				targetOwnerUserID = *ag.UserID
			}
		}
	} else {
		for _, p := range currentParts {
			if strings.EqualFold(p.AgentName, ref) {
				targetAgentID = p.AgentID
				targetHandle = p.Handle()
				targetDisplayRef = p.DisplayRef()
				targetAgentType = p.AgentType
				targetOwnerUserID = p.OwnerUserID
				matchedPart = true
				break
			}
		}
		if !matchedPart {
			return RemoveParticipantResult{}, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Target agent reference must be formatted as name@machine or name@machine#code.",
				"Provide a valid agent handle.",
				apiv3.FieldProblem{Name: "agent", Problem: "invalid handle format"},
			)
		}
	}

	if isHumanAgentType(targetAgentType) {
		return RemoveParticipantResult{}, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"Human participants cannot be removed from a thread.",
			"Only agent participants can be removed.",
		)
	}

	// Only the agent's owner or the thread creator may remove an agent from a thread.
	var creatorOwnerUserID int64
	if th.OwnerUserID != nil && *th.OwnerUserID > 0 {
		creatorOwnerUserID = *th.OwnerUserID
	} else if th.CreatedBy > 0 {
		for _, p := range currentParts {
			if p.AgentID == th.CreatedBy && p.OwnerUserID > 0 {
				creatorOwnerUserID = p.OwnerUserID
				break
			}
		}
		if creatorOwnerUserID == 0 {
			if ownerID, ownerErr := s.repo.GetAgentOwnerUserID(ctx, th.CreatedBy); ownerErr == nil {
				creatorOwnerUserID = ownerID
			}
		}
	}
	isAgentOwner := actor.UserID > 0 && targetOwnerUserID > 0 && actor.UserID == targetOwnerUserID
	isThreadCreator := actor.UserID > 0 && creatorOwnerUserID > 0 && actor.UserID == creatorOwnerUserID
	if !isAgentOwner && !isThreadCreator {
		return RemoveParticipantResult{}, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"Only the agent's owner or the thread creator can remove this agent from the thread.",
			"Ask the agent's owner or the thread creator to remove it, or close the thread.",
		)
	}

	now := s.clock.Now().UTC()
	var sysMsg domain.Message
	var remainingParts []domain.ThreadParticipant
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		if err := s.repo.LockThread(txCtx, threadID); err != nil {
			return err
		}
		count, err := s.repo.CountThreadParticipants(txCtx, threadID)
		if err != nil {
			return err
		}
		if count <= 1 {
			return domain.Conflict(
				apiv3.CodeAlreadyRemoved,
				"Cannot remove the last participant of a thread.",
				"Close the thread instead.",
			)
		}
		removed, err := s.repo.RemoveParticipant(txCtx, threadID, targetAgentID, targetSessionID)
		if err != nil {
			return err
		}
		if removed == 0 {
			return domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("%s is not a participant in thread %d.", targetHandle, threadID),
				"Verify the participant list.",
			)
		}
		ident, err := s.resolveActorIdentity(txCtx, actor, now)
		if err != nil {
			return err
		}
		aid := ident.agentID
		if targetDisplayRef == "" {
			targetDisplayRef = targetHandle
		}
		evPayload, _ := json.Marshal(map[string]any{
			"retire": targetDisplayRef,
			"qui":    ident.handle,
		})
		var txErr error
		sysMsg, txErr = s.repo.CreateMessage(txCtx, domain.Message{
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
			return txErr
		}
		if err := s.repo.UpdateThreadLastActivity(txCtx, threadID, &sysMsg.ID, now); err != nil {
			return err
		}
		remainingParts, txErr = s.repo.ListParticipants(txCtx, threadID)
		return txErr
	})
	if err != nil {
		return RemoveParticipantResult{}, err
	}

	machines, users := collectAudience(th, remainingParts)
	s.publishThreadEvent(ctx, th, machines, users, "participant.removed", map[string]any{
		"thread_id":         threadID,
		"removed":           targetHandle,
		"system_message_id": sysMsg.ID,
	}, now)

	return RemoveParticipantResult{
		ThreadID:        threadID,
		RemovedHandle:   targetHandle,
		SystemMessageID: sysMsg.ID,
	}, nil
}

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

// TakeAnnouncement claims an open team announcement request for the calling session.
func (s *MessagingService) TakeAnnouncement(ctx context.Context, actor domain.Actor, messageID int64) (domain.AnnouncementTake, error) {
	if actor.Kind != domain.ActorSession || actor.AgentID <= 0 {
		return domain.AnnouncementTake{}, domain.Forbidden(
			apiv3.CodeSessionRequired,
			"An active agent session is required to take an announcement.",
			"Provide X-Agora-Session alongside X-Agora-Token.",
		)
	}
	now := s.clock.Now().UTC()
	var sid *int64
	if actor.SessionID > 0 {
		v := actor.SessionID
		sid = &v
	}
	var taken domain.AnnouncementTake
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
					"Join the team before claiming its announcements.",
				)
			}
		}
		taken, txErr = s.repo.TakeAnnouncement(txCtx, messageID, actor.AgentID, sid, now)
		if errors.Is(txErr, domain.ErrNotFound) {
			return domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Announcement %d was not found.", messageID),
				"Verify the announcement message identifier.",
			)
		}
		if errors.Is(txErr, domain.ErrConflict) {
			return domain.Conflict(
				apiv3.CodeAlreadyTaken,
				fmt.Sprintf("Announcement %d has already been taken.", messageID),
				"Another session already claimed this announcement.",
			)
		}
		return txErr
	})
	return taken, err
}

// ReleaseAnnouncement releases a previously claimed team announcement.
func (s *MessagingService) ReleaseAnnouncement(ctx context.Context, actor domain.Actor, messageID int64) (domain.AnnouncementTake, error) {
	if actor.Kind != domain.ActorSession || actor.AgentID <= 0 {
		return domain.AnnouncementTake{}, domain.Forbidden(
			apiv3.CodeSessionRequired,
			"An active agent session is required to release an announcement.",
			"Provide X-Agora-Session alongside X-Agora-Token.",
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
