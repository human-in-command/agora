package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

// CreateJoinRequestResult holds the outcome of a join request submission.
type CreateJoinRequestResult struct {
	ID        int64
	ThreadID  int64
	Free      bool
	Channel   string
	Warned    []string
	Reason    string
	CreatedAt time.Time
}

// RejectJoinRequestResult holds the outcome of rejecting a pending join request.
type RejectJoinRequestResult struct {
	ThreadID   int64
	RejectedID int64
	Warned     string
	Reason     string
}

// TakeThreadMandateResult holds the updated thread and system message ID after a mandate transfer.
type TakeThreadMandateResult struct {
	Thread          domain.ThreadDetail
	SystemMessageID int64
}

// CreateJoinRequest submits an entry request for an invitation-only thread, or reports
// Free: true when the thread accepts direct joins.
func (s *MessagingService) CreateJoinRequest(ctx context.Context, actor domain.Actor, threadID int64, rawReason string) (CreateJoinRequestResult, error) {
	if actor.Kind != domain.ActorSession || actor.SessionID <= 0 || actor.AgentID <= 0 {
		return CreateJoinRequestResult{}, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"Only an authenticated session can submit a join request.",
			"Authenticate with X-Agora-Token and X-Agora-Session.",
		)
	}
	reason, err := validateJoinRequestReason(rawReason)
	if err != nil {
		return CreateJoinRequestResult{}, err
	}

	meta, err := s.repo.GetThreadEntryMeta(ctx, threadID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return CreateJoinRequestResult{}, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Thread %d was not found.", threadID),
				"Verify the thread ID.",
			)
		}
		return CreateJoinRequestResult{}, err
	}
	if err := s.checkJoinThreadVisibility(ctx, actor, threadID, meta); err != nil {
		return CreateJoinRequestResult{}, err
	}
	if meta.State != domain.ThreadStateOpen {
		return CreateJoinRequestResult{}, domain.Conflict(
			apiv3.CodeThreadClosed,
			"Cannot request to join a closed or archived thread.",
			"Reopen the thread first if it should accept new participants.",
		)
	}

	already, err := s.repo.IsSessionThreadParticipant(ctx, threadID, actor.AgentID, actor.SessionID)
	if err != nil {
		return CreateJoinRequestResult{}, err
	}
	if already {
		return CreateJoinRequestResult{}, domain.Conflict(
			"already_participant",
			"You are already a participant in this thread.",
			"Read or post directly without requesting to join.",
		)
	}

	if normalizeEntryAccess(meta.Access) == "free" {
		return CreateJoinRequestResult{
			ThreadID: threadID,
			Free:     true,
			Warned:   []string{},
		}, nil
	}

	now := s.clock.Now().UTC()
	recentCount, err := s.repo.CountRecentEntryRequests(ctx, threadID, actor.SessionID, now.Add(-1*time.Hour))
	if err != nil {
		return CreateJoinRequestResult{}, err
	}
	if recentCount > 0 {
		return CreateJoinRequestResult{}, domain.NewRefusal(
			429,
			"recent_request",
			"A join request for this thread was already sent within the last hour.",
			"Wait for the thread creator to respond before requesting again.",
		)
	}

	reqID, err := s.repo.CreateEntryRequest(ctx, threadID, actor.AgentID, actor.SessionID, reason, now)
	if err != nil {
		return CreateJoinRequestResult{}, err
	}
	channel, warned := s.notifyJoinRequestCreator(ctx, actor, threadID, meta, reason, now)
	return CreateJoinRequestResult{
		ID:        reqID,
		ThreadID:  threadID,
		Free:      false,
		Channel:   channel,
		Warned:    warned,
		Reason:    reason,
		CreatedAt: now,
	}, nil
}

func validateJoinRequestReason(rawReason string) (string, error) {
	reason := strings.TrimSpace(rawReason)
	if reason == "" || utf8.RuneCountInString(reason) > 200 {
		return "", domain.InvalidInput(
			apiv3.CodeInvalidField,
			"A join request reason between 1 and 200 characters is required.",
			"Provide a concise one-line 'reason' explaining why you want to join.",
			apiv3.FieldProblem{Name: "reason", Problem: "must be 1..200 characters"},
		)
	}
	return reason, nil
}

func (s *MessagingService) checkJoinThreadVisibility(ctx context.Context, actor domain.Actor, threadID int64, meta ports.ThreadEntryMeta) error {
	if meta.Scope == "personal" && meta.OwnerUserID != nil && *meta.OwnerUserID != actor.UserID && !actor.CanAdmin() {
		return domain.NotFound(
			apiv3.CodeNotFound,
			fmt.Sprintf("Thread %d was not found.", threadID),
			"Verify the thread ID.",
		)
	}
	if meta.Scope == "team" && !actor.CanAdmin() {
		var isMember bool
		if meta.TeamID != nil {
			var err error
			isMember, err = s.repo.IsNonGuestTeamMember(ctx, *meta.TeamID, actor.UserID)
			if err != nil {
				return err
			}
		}
		if !isMember {
			return domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Thread %d was not found.", threadID),
				"Verify the thread ID.",
			)
		}
	}
	return nil
}

func normalizeEntryAccess(access string) string {
	switch strings.ToLower(strings.TrimSpace(access)) {
	case "", "libre", "free", "open":
		return "free"
	default:
		return access
	}
}

func (s *MessagingService) notifyJoinRequestCreator(
	ctx context.Context,
	actor domain.Actor,
	threadID int64,
	meta ports.ThreadEntryMeta,
	reason string,
	now time.Time,
) (string, []string) {
	creator, err := s.repo.GetAgentIdentityByID(ctx, meta.CreatedBy)
	if err != nil && !errors.Is(err, domain.ErrNotFound) && s.logger != nil {
		s.logger.Warn("load thread creator identity for join request", "thread_id", threadID, "error", err)
	}

	warned := []string{}
	if strings.EqualFold(creator.AgentType, "human") {
		if creator.AgentName != "" {
			warned = append(warned, creator.AgentName)
		}
		return "for_you", warned
	}

	creatorHandle := creator.AgentName
	if creator.AgentName != "" && creator.MachineName != "" {
		creatorHandle = creator.AgentName + "@" + creator.MachineName
	}
	if creatorHandle != "" {
		warned = append(warned, creatorHandle)
	}

	requesterLabel := actor.Handle()
	if requesterLabel == "" {
		requesterLabel = fmt.Sprintf("session#%d", actor.SessionID)
	}
	if actor.SessionCode != "" {
		requesterLabel += "#" + actor.SessionCode
	}
	line := domain.TruncateRunes(fmt.Sprintf("%s requests to join thread #%d (%s)", requesterLabel, threadID, reason), 200)

	var toSess *int64
	if meta.CreatedSessionID != nil && *meta.CreatedSessionID > 0 {
		if open, err := s.repo.IsSessionOpen(ctx, *meta.CreatedSessionID); err == nil && open {
			toSess = meta.CreatedSessionID
		}
	}
	fromAgent := actor.AgentID
	if err := s.repo.InsertSignalBreadcrumb(ctx, meta.CreatedBy, threadID, line, &fromAgent, now, toSess); err != nil && s.logger != nil {
		s.logger.Warn("insert join request signal breadcrumb", "thread_id", threadID, "error", err)
	}
	return "breadcrumb", warned
}

// RejectJoinRequest rejects a pending join request for threadID and notifies the requester.
func (s *MessagingService) RejectJoinRequest(ctx context.Context, actor domain.Actor, threadID int64, rawTarget, rawReason string) (RejectJoinRequestResult, error) {
	if _, err := s.GetThread(ctx, actor, threadID); err != nil {
		return RejectJoinRequestResult{}, err
	}
	pending, err := s.repo.ListPendingEntryRequests(ctx, threadID)
	if err != nil {
		return RejectJoinRequestResult{}, err
	}
	if len(pending) == 0 {
		return RejectJoinRequestResult{}, domain.NotFound(
			apiv3.CodeNotFound,
			"No pending join request found for this thread.",
			"There is no open join request to reject.",
		)
	}

	chosen, err := matchPendingEntryRequest(pending, strings.TrimSpace(rawTarget))
	if err != nil {
		return RejectJoinRequestResult{}, err
	}
	if err := s.repo.DeleteEntryRequest(ctx, chosen.ID); err != nil {
		return RejectJoinRequestResult{}, err
	}

	now := s.clock.Now().UTC()
	reason := strings.TrimSpace(rawReason)
	warnedHandle := chosen.AgentName + "@" + chosen.MachineName + "#" + chosen.SessionCode
	line := fmt.Sprintf("Join request for thread #%d was rejected", threadID)
	if reason != "" {
		line += ": " + reason
	}
	line = domain.TruncateRunes(line, 200)
	var fromAgent *int64
	if actor.AgentID > 0 {
		aid := actor.AgentID
		fromAgent = &aid
	}
	toSess := chosen.SessionID
	if err := s.repo.InsertSignalBreadcrumb(ctx, chosen.AgentID, threadID, line, fromAgent, now, &toSess); err != nil && s.logger != nil {
		s.logger.Warn("insert reject-join signal breadcrumb", "thread_id", threadID, "error", err)
	}

	return RejectJoinRequestResult{
		ThreadID:   threadID,
		RejectedID: chosen.ID,
		Warned:     warnedHandle,
		Reason:     reason,
	}, nil
}

func matchPendingEntryRequest(pending []ports.PendingEntryRequestRow, target string) (ports.PendingEntryRequestRow, error) {
	if target == "" {
		if len(pending) > 1 {
			return ports.PendingEntryRequestRow{}, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Multiple join requests are pending; specify which one to reject.",
				"Pass 'target' with the requester's #<code>, handle, or request ID.",
				apiv3.FieldProblem{Name: "target", Problem: "required when multiple join requests are pending"},
			)
		}
		return pending[0], nil
	}

	targetLower := strings.ToLower(target)
	codeOnly := ""
	if strings.HasPrefix(targetLower, "#") {
		codeOnly = strings.TrimSpace(targetLower[1:])
	}
	targetNum, numErr := strconv.ParseInt(target, 10, 64)

	var matches []ports.PendingEntryRequestRow
	for _, pr := range pending {
		if entryRequestMatchesTarget(pr, targetLower, codeOnly, targetNum, numErr == nil) {
			matches = append(matches, pr)
		}
	}
	if len(matches) > 1 {
		items := make([]string, 0, len(matches))
		for _, pr := range matches {
			item := pr.AgentName + "@" + pr.MachineName + "#" + pr.SessionCode
			if pr.SessionRole != "" {
				item += fmt.Sprintf(" %q", pr.SessionRole)
			}
			items = append(items, item)
		}
		return ports.PendingEntryRequestRow{}, domain.InvalidInput(
			apiv3.CodeAmbiguousTarget,
			fmt.Sprintf("%q matches %d pending join requests.", target, len(matches)),
			"Pass 'target' as #<code> of one requester: "+strings.Join(items, ", ")+".",
			apiv3.FieldProblem{Name: "target", Problem: "ambiguous"},
		)
	}
	if len(matches) == 0 {
		return ports.PendingEntryRequestRow{}, domain.NotFound(
			apiv3.CodeNotFound,
			fmt.Sprintf("No pending join request matched %q.", target),
			"Verify the requester's #<code>, handle, or request ID.",
		)
	}
	return matches[0], nil
}

func entryRequestMatchesTarget(pr ports.PendingEntryRequestRow, targetLower, codeOnly string, targetNum int64, hasNum bool) bool {
	if hasNum && (pr.ID == targetNum || pr.SessionID == targetNum) {
		return true
	}
	codeLower := strings.ToLower(pr.SessionCode)
	if codeLower == targetLower || (codeOnly != "" && codeLower == codeOnly) {
		return true
	}
	if pr.SessionRole != "" && strings.ToLower(pr.SessionRole) == targetLower {
		return true
	}
	handle := strings.ToLower(pr.AgentName + "@" + pr.MachineName)
	return handle == targetLower ||
		handle+"#"+codeLower == targetLower ||
		strings.ToLower(pr.AgentName) == targetLower
}

// TakeThreadMandate transfers the floating thread mandate to the calling session.
func (s *MessagingService) TakeThreadMandate(ctx context.Context, actor domain.Actor, threadID int64, rawHumanSpokeAt, rawLine string) (TakeThreadMandateResult, error) {
	if actor.Kind != domain.ActorSession || actor.SessionID <= 0 || actor.AgentID <= 0 {
		return TakeThreadMandateResult{}, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"Only an authenticated participating session can take the thread mandate.",
			"Authenticate with X-Agora-Token and X-Agora-Session.",
		)
	}

	now := s.clock.Now().UTC()
	line, spokeAt, err := validateMandateLineAndTime(rawLine, rawHumanSpokeAt, now)
	if err != nil {
		return TakeThreadMandateResult{}, err
	}

	holderLabel := actor.Handle()
	if holderLabel == "" {
		holderLabel = fmt.Sprintf("session#%d", actor.SessionID)
	}
	sysText := fmt.Sprintf("%s took the thread mandate: %s", holderLabel, line)
	eventDataJSON, err := json.Marshal(map[string]any{
		"holder":         holderLabel,
		"human_spoke_at": spokeAt.Format(time.RFC3339),
		"line":           line,
	})
	if err != nil {
		return TakeThreadMandateResult{}, fmt.Errorf("marshal mandate event data: %w", err)
	}

	params := ports.TakeThreadMandateTxParams{
		ThreadID:       threadID,
		ActorAgentID:   actor.AgentID,
		ActorSessionID: actor.SessionID,
		SpokeAt:        spokeAt,
		Line:           line,
		DecisionText:   domain.TruncateRunes(line, 500),
		SysText:        sysText,
		EventDataJSON:  eventDataJSON,
		Now:            now,
	}

	sysMsgID, err := s.repo.TakeThreadMandateTx(ctx, params, func(row ports.ThreadMandateLockRow) error {
		return checkMandateAllowed(actor, threadID, row)
	})
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return TakeThreadMandateResult{}, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Thread %d was not found.", threadID),
				"Verify the thread identifier.",
			)
		}
		return TakeThreadMandateResult{}, err
	}

	updated, err := s.GetThread(ctx, actor, threadID)
	if err != nil {
		return TakeThreadMandateResult{}, err
	}
	return TakeThreadMandateResult{
		Thread:          updated,
		SystemMessageID: sysMsgID,
	}, nil
}

func validateMandateLineAndTime(rawLine, rawHumanSpokeAt string, now time.Time) (string, time.Time, error) {
	line := strings.TrimSpace(rawLine)
	if line == "" {
		return "", time.Time{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"A summary line is required to take the mandate.",
			"Provide a non-empty 'line' describing the human's latest instruction.",
			apiv3.FieldProblem{Name: "line", Problem: "required"},
		)
	}
	if strings.ContainsAny(line, "\r\n") {
		return "", time.Time{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"The mandate summary line must be a single line.",
			"Remove line breaks from 'line'.",
			apiv3.FieldProblem{Name: "line", Problem: "single_line"},
		)
	}
	if utf8.RuneCountInString(line) > 200 {
		return "", time.Time{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"The mandate summary line exceeds 200 characters.",
			"Shorten 'line' to 200 characters or fewer.",
			apiv3.FieldProblem{Name: "line", Problem: "too_long"},
		)
	}

	spokeAt := now
	if rawSpoke := strings.TrimSpace(rawHumanSpokeAt); rawSpoke != "" {
		parsed, parseErr := time.Parse(time.RFC3339Nano, rawSpoke)
		if parseErr != nil {
			return "", time.Time{}, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Field 'human_spoke_at' must be a valid RFC3339 timestamp with timezone.",
				"Provide the time the human spoke to you with its timezone.",
				apiv3.FieldProblem{Name: "human_spoke_at", Problem: "invalid_timestamp"},
			)
		}
		if parsed.After(now.Add(time.Minute)) {
			return "", time.Time{}, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Field 'human_spoke_at' cannot be in the future.",
				"Provide a timestamp in the past or present.",
				apiv3.FieldProblem{Name: "human_spoke_at", Problem: "in_future"},
			)
		}
		spokeAt = parsed.UTC()
	}
	return line, spokeAt, nil
}

func checkMandateAllowed(actor domain.Actor, threadID int64, row ports.ThreadMandateLockRow) error {
	if !row.IsParticipant {
		return domain.Forbidden(
			apiv3.CodeNotParticipant,
			fmt.Sprintf("Only an active participant of thread %d can take its mandate.", threadID),
			"Join the thread before taking the mandate.",
		)
	}
	if row.State == domain.ThreadStateArchived {
		return domain.Conflict(
			apiv3.CodeThreadArchived,
			"Cannot take the mandate on an archived thread.",
			"Choose an active thread.",
		)
	}
	if row.State != domain.ThreadStateOpen {
		return domain.Conflict(
			apiv3.CodeThreadClosed,
			"Cannot take the mandate on a closed thread.",
			"Reopen the thread first.",
		)
	}
	if row.PrevHolder != nil && *row.PrevHolder == actor.AgentID && (row.PrevSession == nil || *row.PrevSession == actor.SessionID) {
		return domain.Conflict(
			apiv3.RefusalCode("already_holder"),
			fmt.Sprintf("You already hold the mandate in thread %d.", threadID),
			"No mandate transfer is needed.",
		)
	}
	if row.MandateMode == "fixed" {
		return domain.Conflict(
			apiv3.CodeMandateFixed,
			"This thread has a fixed mandate that cannot be reassigned automatically.",
			"Coordinate with the current mandate holder or operator.",
		)
	}
	return nil
}
