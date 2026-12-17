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

	lowerRef := strings.ToLower(ref)
	if !strings.HasPrefix(lowerRef, "dispo:") && !strings.HasPrefix(lowerRef, "agent:") && !strings.ContainsAny(ref, "#@") {
		ref = "#" + ref
	}
	target, rErr := s.resolveTargetInScope(ctx, actor, ref, th.ID, th.TeamID)
	if rErr != nil {
		return SendBreadcrumbResult{}, rErr
	}
	if isHumanAgentType(target.agentType) {
		return SendBreadcrumbResult{}, domain.Conflict(
			apiv3.CodeHumanOnly,
			"Humans do not receive breadcrumbs.",
			"Address a request or question card to a human instead.",
		)
	}
	targetAgentID := target.agentID
	targetSessionID := target.sessionID
	targetMachineID := target.machineID
	targetHandle := target.handle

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
			"to_agent_id":   targetAgentID,
		}, now)
	}
	return SendBreadcrumbResult{
		Breadcrumb: created,
		ToHandle:   targetHandle,
	}, nil
}

type threadLeaveMaintainer interface {
	TransferThreadCreator(ctx context.Context, threadID, newAgentID int64, newSessionID *int64) error
	ClearThreadMandate(ctx context.Context, threadID int64) error
}

// LeaveThreadResult summarizes a session or operator leaving a thread.
type LeaveThreadResult struct {
	ThreadID        int64
	RemovedHandle   string
	Reason          string
	SystemMessageID int64
	MandateLifted   bool
	CreatorPassedTo string
}

// LeaveThread removes the calling session or operator from an open or closed
// thread, transferring creator ownership and lifting any mandate held by the
// departing participant.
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
	result, err := s.leaveThreadTx(ctx, actor, threadID, reason, now)
	if err != nil {
		return LeaveThreadResult{}, err
	}
	if result.th.State == domain.ThreadStateOpen {
		s.publishLeaveThreadEvents(ctx, result, threadID, now)
	}
	return LeaveThreadResult{
		ThreadID:        threadID,
		RemovedHandle:   result.removedHandle,
		Reason:          reason,
		SystemMessageID: result.sysMsg.ID,
		MandateLifted:   result.mandateLifted,
		CreatorPassedTo: result.creatorPassedTo,
	}, nil
}

type leaveThreadInTxResult struct {
	th              domain.Thread
	leftAgentID     int64
	removedHandle   string
	sysMsg          domain.Message
	remainingParts  []domain.ThreadParticipant
	mandateLifted   bool
	creatorPassedTo string
}

func (s *MessagingService) leaveThreadTx(ctx context.Context, actor domain.Actor, threadID int64, reason string, now time.Time) (leaveThreadInTxResult, error) {
	var result leaveThreadInTxResult
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		res, txErr := s.leaveThreadInTx(txCtx, actor, threadID, reason, now)
		result = res
		return txErr
	})
	if err != nil {
		return leaveThreadInTxResult{}, err
	}
	return result, nil
}

func (s *MessagingService) leaveThreadInTx(txCtx context.Context, actor domain.Actor, threadID int64, reason string, now time.Time) (leaveThreadInTxResult, error) {
	var result leaveThreadInTxResult
	th, _, txErr := s.loadAuthorizedThread(txCtx, actor, threadID, false)
	if txErr != nil {
		return result, txErr
	}
	result.th = th
	if th.State == domain.ThreadStateArchived {
		return result, domain.Conflict(
			apiv3.CodeThreadArchived,
			fmt.Sprintf("Thread %d is archived.", threadID),
			"Archived threads cannot be modified.",
		)
	}
	if err := s.repo.LockThread(txCtx, threadID); err != nil {
		return result, err
	}
	ident, err := s.resolveActorIdentity(txCtx, actor, now)
	if err != nil {
		return result, err
	}
	allParts, err := s.repo.ListParticipants(txCtx, threadID)
	if err != nil {
		return result, err
	}
	leavingMode, leavingRows, remaining, agentStillPresent := leavingParticipantRows(allParts, ident)
	if len(leavingRows) == 0 {
		return result, domain.Forbidden(
			apiv3.CodeNotParticipant,
			fmt.Sprintf("You do not participate in thread %d.", threadID),
			"Nothing to leave.",
		)
	}
	if len(remaining) == 0 {
		return result, domain.Conflict(
			apiv3.CodeLastParticipant,
			"The last participant cannot leave a thread.",
			"Close the thread instead.",
		)
	}
	coversCreator := leaveCoversCreator(th, ident, leavingMode, leavingRows, agentStillPresent)
	coversMandate := leaveCoversMandate(th, ident, leavingMode, agentStillPresent)
	if _, err := s.repo.RemoveParticipant(txCtx, threadID, ident.agentID, ident.sessionID); err != nil {
		return result, err
	}
	creatorPassedTo, creatorPassedAgentID, mandateLifted, err := s.applyLeaveCreatorAndMandateInTx(txCtx, threadID, remaining, coversCreator, coversMandate)
	if err != nil {
		return result, err
	}
	result.leftAgentID = ident.agentID
	result.removedHandle = ident.handle
	result.creatorPassedTo = creatorPassedTo
	result.mandateLifted = mandateLifted
	result.sysMsg, err = s.createLeaveSystemMessageInTx(txCtx, actor, th, ident, threadID, reason, creatorPassedTo, creatorPassedAgentID, coversMandate, now)
	if err != nil {
		return result, err
	}
	if err := s.recordLeaveMandateDecisionInTx(txCtx, ident, threadID, result.sysMsg, coversMandate, now); err != nil {
		return result, err
	}
	result.remainingParts, txErr = s.repo.ListParticipants(txCtx, threadID)
	if txErr != nil {
		return result, txErr
	}
	return result, nil
}

// leavingParticipantRows determines which participation rows leave, matching
// RemoveParticipant scope, plus the rows that remain.
func leavingParticipantRows(allParts []domain.ThreadParticipant, ident resolvedActorIdentity) (string, []domain.ThreadParticipant, []domain.ThreadParticipant, bool) {
	var leavingMode string
	var leavingRows []domain.ThreadParticipant
	if ident.sessionID != nil && *ident.sessionID > 0 {
		leavingMode, leavingRows = sessionLeavingRows(allParts, ident)
	} else {
		leavingMode, leavingRows = agentLeavingRows(allParts, ident)
	}
	remaining, agentStillPresent := leaveRemainingRows(allParts, leavingRows, ident.agentID)
	return leavingMode, leavingRows, remaining, agentStillPresent
}

func sessionLeavingRows(allParts []domain.ThreadParticipant, ident resolvedActorIdentity) (string, []domain.ThreadParticipant) {
	var leavingRows []domain.ThreadParticipant
	for _, p := range allParts {
		if p.AgentID == ident.agentID && p.SessionID != nil && *p.SessionID == *ident.sessionID {
			leavingRows = append(leavingRows, p)
		}
	}
	if len(leavingRows) > 0 {
		return "session", leavingRows
	}
	for _, p := range allParts {
		if p.AgentID == ident.agentID && p.SessionID == nil {
			leavingRows = append(leavingRows, p)
		}
	}
	if len(leavingRows) > 0 {
		return "agent_line", leavingRows
	}
	return "", leavingRows
}

func agentLeavingRows(allParts []domain.ThreadParticipant, ident resolvedActorIdentity) (string, []domain.ThreadParticipant) {
	var leavingRows []domain.ThreadParticipant
	for _, p := range allParts {
		if p.AgentID == ident.agentID {
			leavingRows = append(leavingRows, p)
		}
	}
	if len(leavingRows) > 0 {
		return "agent", leavingRows
	}
	return "", leavingRows
}

func leaveRemainingRows(allParts, leavingRows []domain.ThreadParticipant, agentID int64) ([]domain.ThreadParticipant, bool) {
	leavingIDs := make(map[int64]struct{}, len(leavingRows))
	for _, p := range leavingRows {
		leavingIDs[p.ID] = struct{}{}
	}
	var remaining []domain.ThreadParticipant
	agentStillPresent := false
	for _, p := range allParts {
		if _, isLeaving := leavingIDs[p.ID]; isLeaving {
			continue
		}
		remaining = append(remaining, p)
		if p.AgentID == agentID {
			agentStillPresent = true
		}
	}
	return remaining, agentStillPresent
}

func leaveCoversCreator(th domain.Thread, ident resolvedActorIdentity, leavingMode string, leavingRows []domain.ThreadParticipant, agentStillPresent bool) bool {
	for _, p := range leavingRows {
		if p.Role == domain.ParticipantRoleCreator {
			return true
		}
	}
	if th.CreatedBy != ident.agentID {
		return false
	}
	if th.CreatedSession == nil {
		return leavingMode == "agent" || leavingMode == "agent_line" || !agentStillPresent
	}
	return ident.sessionID != nil && *th.CreatedSession == *ident.sessionID
}

func leaveCoversMandate(th domain.Thread, ident resolvedActorIdentity, leavingMode string, agentStillPresent bool) bool {
	if th.MandateHolder == nil || *th.MandateHolder != ident.agentID {
		return false
	}
	switch {
	case leavingMode == "agent":
		return true
	case th.MandateSession == nil:
		return leavingMode == "agent_line" || !agentStillPresent
	case ident.sessionID != nil:
		return *th.MandateSession == *ident.sessionID
	}
	return false
}

func (s *MessagingService) applyLeaveCreatorAndMandateInTx(txCtx context.Context, threadID int64, remaining []domain.ThreadParticipant, coversCreator, coversMandate bool) (string, int64, bool, error) {
	var creatorPassedTo string
	var creatorPassedAgentID int64
	maintainer, hasMaintainer := s.repo.(threadLeaveMaintainer)
	if coversCreator {
		if succ, ok := domain.ChooseSuccessor(remaining); ok {
			if hasMaintainer {
				if err := maintainer.TransferThreadCreator(txCtx, threadID, succ.AgentID, succ.SessionID); err != nil {
					return "", 0, false, err
				}
			}
			creatorPassedTo = succ.DisplayRef()
			creatorPassedAgentID = succ.AgentID
		}
	}
	mandateLifted := false
	if coversMandate {
		if hasMaintainer {
			if err := maintainer.ClearThreadMandate(txCtx, threadID); err != nil {
				return "", 0, false, err
			}
		}
		mandateLifted = true
	}
	return creatorPassedTo, creatorPassedAgentID, mandateLifted, nil
}

func (s *MessagingService) createLeaveSystemMessageInTx(txCtx context.Context, actor domain.Actor, th domain.Thread, ident resolvedActorIdentity, threadID int64, reason, creatorPassedTo string, creatorPassedAgentID int64, coversMandate bool, now time.Time) (domain.Message, error) {
	if th.State != domain.ThreadStateOpen {
		return domain.Message{}, nil
	}
	byKind := "agent"
	if actor.Kind == domain.ActorOperator {
		byKind = "human"
	}
	evMap := map[string]any{
		"by":       byKind,
		"who":      ident.handle,
		"agent_id": ident.agentID,
		"auto":     false,
	}
	// The session that leaves, so the line reads its role and not another's (#943).
	withLineSession(evMap, "session_id", ident.sessionID)
	if reason != "" {
		evMap["reason"] = reason
	}
	if creatorPassedTo != "" {
		evMap["creator"] = creatorPassedTo
		if creatorPassedAgentID > 0 {
			evMap["creator_agent_id"] = creatorPassedAgentID
		}
	}
	if coversMandate {
		evMap["mandate_lifted"] = true
	}
	evData, _ := json.Marshal(evMap)

	content := fmt.Sprintf("%s left the thread.", ident.handle)
	if reason != "" {
		content = fmt.Sprintf("%s left the thread — reason: %s", ident.handle, reason)
	}
	if creatorPassedTo != "" {
		content += fmt.Sprintf(" Creator role transferred to %s.", creatorPassedTo)
	}
	if coversMandate {
		content += " Mandate lifted."
	}

	aid := ident.agentID
	sysMsg, txErr := s.repo.CreateMessage(txCtx, domain.Message{
		ThreadID:        threadID,
		OwnerUserID:     th.OwnerUserID,
		TeamID:          th.TeamID,
		Kind:            domain.MessageKindSystem,
		CausedByAgent:   &aid,
		CausedBySession: ident.sessionID,
		Content:         content,
		Event:           "left",
		EventData:       evData,
		CreatedAt:       now,
	})
	if txErr != nil {
		return domain.Message{}, txErr
	}
	if err := s.repo.UpdateThreadLastActivity(txCtx, threadID, &sysMsg.ID, now); err != nil {
		return domain.Message{}, err
	}
	return sysMsg, nil
}

func (s *MessagingService) recordLeaveMandateDecisionInTx(txCtx context.Context, ident resolvedActorIdentity, threadID int64, sysMsg domain.Message, coversMandate bool, now time.Time) error {
	if !coversMandate {
		return nil
	}
	var msgIDPtr *int64
	if sysMsg.ID > 0 {
		id := sysMsg.ID
		msgIDPtr = &id
	}
	_, err := s.repo.CreateDecision(txCtx, domain.Decision{
		ThreadID:    threadID,
		Kind:        "mandate",
		Text:        fmt.Sprintf("Mandate lifted: %s left the thread.", ident.handle),
		SaidByHuman: false,
		MessageID:   msgIDPtr,
		CreatedAt:   now,
	})
	return err
}

func (s *MessagingService) publishLeaveThreadEvents(ctx context.Context, result leaveThreadInTxResult, threadID int64, now time.Time) {
	machines, users := collectAudience(result.th, result.remainingParts)
	s.publishThreadEvent(ctx, result.th, machines, users, "participant.left", map[string]any{
		"thread_id":         threadID,
		"agent_id":          result.leftAgentID,
		"system_message_id": result.sysMsg.ID,
	}, now)
	if result.sysMsg.ID > 0 {
		s.publishThreadEvent(ctx, result.th, machines, users, "message_created", map[string]any{
			"thread_id":  threadID,
			"message_id": result.sysMsg.ID,
			"kind":       domain.MessageKindSystem,
		}, now)
	}
}
