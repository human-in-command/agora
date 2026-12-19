package app

// Post-message effects: recipients, options, pre-flights, conduct, blind-write
// guard, message creation side effects and reachability.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// validatePostAnnouncement validates an announcement post and its liaison.
func (s *MessagingService) validatePostAnnouncement(txCtx context.Context, th domain.Thread, author resolvedActorIdentity, in PostMessageInput) error {
	if len(in.RequestRecipients) > 0 {
		return domain.InvalidInput(
			apiv3.CodeInvalidField,
			"An announcement targets the whole team and cannot specify named recipients.",
			"Remove 'recipients' or omit 'announcement'.",
			apiv3.FieldProblem{Name: "request.recipients", Problem: "cannot be combined with announcement"},
		)
	}
	if in.Question {
		return domain.InvalidInput(
			apiv3.CodeInvalidField,
			"An announcement cannot be marked as a human question.",
			"Omit either 'announcement' or 'question'.",
			apiv3.FieldProblem{Name: "request.announcement", Problem: "cannot be combined with question"},
		)
	}
	if th.TeamID == nil || *th.TeamID <= 0 {
		return domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Team announcements can only be posted in a team thread.",
			"Post the announcement in a team-scoped thread.",
			apiv3.FieldProblem{Name: "request.announcement", Problem: "thread is not team-scoped"},
		)
	}
	if th.TeamVisibility != "" && th.TeamVisibility != "team" {
		// Delivered to every listening liaison, it would leak out of a
		// thread hidden from the rest of the team.
		return domain.NewRefusal(422, domain.CodeAnnouncementHiddenThread,
			"This thread is hidden from the rest of the team: an announcement would be delivered to the whole team.",
			"Post the announcement in a thread open to the team, or name the request recipients.")
	}
	anyDir, err := s.repo.HasActiveLiaisonAvailability(txCtx, author.agentID, *th.TeamID, author.sessionID, "any")
	if err != nil {
		return err
	}
	if !anyDir {
		return domain.Forbidden(domain.CodeAnnouncementReserved,
			"Only the liaison session of an agent made available to the team can post an announcement.",
			"Name the request recipients.")
	}
	canOpen, err := s.repo.HasActiveLiaisonAvailability(txCtx, author.agentID, *th.TeamID, author.sessionID, "open")
	if err != nil {
		return err
	}
	if !canOpen {
		return domain.Forbidden(domain.CodeAnnouncementListenOnly,
			"This liaison is available to the team in listen-only mode: it answers announcements, it does not post them.",
			"Name the request recipients, or ask its owner to enable the open direction.")
	}
	return nil
}

// validatePostRequestOptions validates request options and recommended index.
func validatePostRequestOptions(in PostMessageInput) ([]byte, *int, error) {
	if in.Recommended != nil && len(in.Options) == 0 {
		return nil, nil, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"request.recommended requires request.options.",
			"Provide one to six options or omit 'recommended'.",
			apiv3.FieldProblem{Name: "request.recommended", Problem: "cannot be set without options"},
		)
	}
	if len(in.Options) == 0 {
		return nil, nil, nil
	}
	const maxRequestOptions = 6
	const maxOptionChars = 200
	if len(in.Options) > maxRequestOptions {
		return nil, nil, domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("At most %d request options are allowed.", maxRequestOptions),
			"Reduce the number of options to 6 or fewer.",
			apiv3.FieldProblem{Name: "request.options", Problem: "too many options"},
		)
	}
	cleaned := make([]string, 0, len(in.Options))
	for _, o := range in.Options {
		trimmed := strings.TrimSpace(o)
		if trimmed == "" {
			return nil, nil, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Each request option must be non-empty.",
				"Remove empty options or omit 'options'.",
				apiv3.FieldProblem{Name: "request.options", Problem: "contains an empty option"},
			)
		}
		if len([]rune(trimmed)) > maxOptionChars {
			return nil, nil, domain.InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("Each request option must be at most %d characters.", maxOptionChars),
				"Shorten the option label and put details in the message content.",
				apiv3.FieldProblem{Name: "request.options", Problem: "option too long"},
			)
		}
		cleaned = append(cleaned, trimmed)
	}
	if in.Recommended != nil && (*in.Recommended < 0 || *in.Recommended >= len(cleaned)) {
		return nil, nil, domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("request.recommended=%d is out of range for %d option(s).", *in.Recommended, len(cleaned)),
			"Provide a zero-based index matching one of the options.",
			apiv3.FieldProblem{Name: "request.recommended", Problem: "out of range"},
		)
	}
	rawOpts, err := json.Marshal(cleaned)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal request options: %w", err)
	}
	var recommended *int
	if in.Recommended != nil {
		rec := *in.Recommended
		recommended = &rec
	}
	return rawOpts, recommended, nil
}

// postHumanRecipients collects human recipient IDs and the first human handle.
func postHumanRecipients(recipients []resolvedTarget) ([]int64, string) {
	var humanRecipientIDs []int64
	var firstHumanHandle string
	for _, rec := range recipients {
		if isHumanAgentType(rec.agentType) {
			humanRecipientIDs = append(humanRecipientIDs, rec.agentID)
			if firstHumanHandle == "" {
				if rec.handle != "" {
					firstHumanHandle = rec.handle
				} else if rec.agentName != "" {
					firstHumanHandle = rec.agentName + "@agora"
				} else {
					firstHumanHandle = "the human"
				}
			}
		}
	}
	return humanRecipientIDs, firstHumanHandle
}

// validatePostQuestionPreflights validates replaced and open human questions.
func (s *MessagingService) validatePostQuestionPreflights(txCtx context.Context, actor domain.Actor, th domain.Thread, in PostMessageInput, humanRecipientIDs []int64) error {
	// Validate human question pre-flights before writing the message.
	const maxReplacedQuestions = 10
	if len(in.Replaces) > maxReplacedQuestions {
		return domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("request.replaces: at most %d questions can be replaced at once (received %d).", maxReplacedQuestions, len(in.Replaces)),
			fmt.Sprintf("Replace at most %d questions at once.", maxReplacedQuestions),
			apiv3.FieldProblem{Name: "request.replaces", Problem: fmt.Sprintf("at most %d items", maxReplacedQuestions)},
		)
	}
	if actor.Kind != domain.ActorSession || len(humanRecipientIDs) == 0 {
		return nil
	}
	if len(in.Replaces) > 0 {
		return s.validatePostReplacedQuestions(txCtx, th, in)
	}
	if in.Additional {
		return s.validatePostSelfContainedQuestion(in, th)
	}
	openQuestions, qErr := s.repo.ListOpenHumanQuestions(txCtx, th.ID, humanRecipientIDs)
	if qErr != nil {
		return qErr
	}
	if len(openQuestions) == 0 {
		return s.validatePostSelfContainedQuestion(in, th)
	}
	summaries := make([]string, 0, len(openQuestions))
	for _, oq := range openQuestions {
		summaries = append(summaries, fmt.Sprintf("#%d (%s, %s): %q", oq.ID, oq.AuthorHandle, oq.CreatedAt.UTC().Format("15:04"), oq.Excerpt))
	}
	firstID := openQuestions[0].ID
	whatToDo := fmt.Sprintf(
		"Judge whether your new question relates to the existing one (inspect: odea show-request %d). "+
			"1) If it replaces an obsolete one: resend with --replaces %d. "+
			"2) If it is another independent topic: resend with --additional.",
		firstID, firstID,
	)
	if in.Question && !in.Confirm {
		whatToDo += " Also add --confirm after verifying that your question is 100% self-contained."
	}
	return domain.Conflict(
		apiv3.CodeQuestionAlreadyOpen,
		fmt.Sprintf("%d question(s) already open in thread %d for this human: %s.", len(openQuestions), th.ID, strings.Join(summaries, "; ")),
		whatToDo,
	).WithDetails(map[string]any{
		"thread_id":      th.ID,
		"open_questions": openQuestions,
	})
}

// validatePostReplacedQuestions checks every replaced request in the thread.
func (s *MessagingService) validatePostReplacedQuestions(txCtx context.Context, th domain.Thread, in PostMessageInput) error {
	for _, oldID := range in.Replaces {
		if oldID <= 0 {
			continue
		}
		oldMsg, getErr := s.repo.GetMessage(txCtx, oldID)
		if getErr != nil || oldMsg.ThreadID != th.ID || oldMsg.Kind != domain.MessageKindRequest {
			return domain.InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("Replaced request %d does not exist in thread %d.", oldID, th.ID),
				"Specify open request IDs from the same thread in 'request.replaces'.",
				apiv3.FieldProblem{Name: "request.replaces", Problem: "unknown request in thread"},
			)
		}
		if oldMsg.WithdrawnAt != nil {
			return domain.Conflict(
				apiv3.CodeAlreadyWithdrawn,
				fmt.Sprintf("Question #%d is already withdrawn and can no longer be replaced.", oldID),
				"Remove this ID from 'request.replaces' and resend the question.",
			).WithDetails(map[string]any{"request_id": oldID})
		}
	}
	return s.validatePostSelfContainedQuestion(in, th)
}

// validatePostSelfContainedQuestion requires confirmation for human questions.
func (s *MessagingService) validatePostSelfContainedQuestion(in PostMessageInput, th domain.Thread) error {
	if in.Question && !in.Confirm {
		return domain.Conflict(
			apiv3.CodeSelfContainedConfirmReq,
			`Heads-up: the user may not currently be looking at the discussion thread — your question lands alone in "For You" (without your previous messages).`,
			`Are you sure your question is fully self-contained (problem, context, impact of each option, or exact text to validate included — without "see above")? `+
				`If yes, re-run with --confirm (request.confirm: true). Otherwise, rewrite it so it stands on its own, then pass --confirm.`,
		).WithDetails(map[string]any{"thread_id": th.ID})
	}
	return nil
}

// evaluatePostConduct evaluates write-time conduct rules for agent sessions.
func (s *MessagingService) evaluatePostConduct(txCtx context.Context, actor domain.Actor, th domain.Thread, author resolvedActorIdentity, kind string, isReq bool, in PostMessageInput, humanRecipientIDs []int64, firstHumanHandle, content, summary string, now time.Time) ([]domain.ConductReminder, postConductCapture, error) {
	conductLimit := 20
	if s.conduct.JournalRefuseAt+5 > conductLimit {
		conductLimit = s.conduct.JournalRefuseAt + 5
	}
	if s.conduct.JournalThreshold+5 > conductLimit {
		conductLimit = s.conduct.JournalThreshold + 5
	}
	recent, cErr := s.repo.ListRecentMessagesForConduct(txCtx, th.ID, conductLimit)
	if cErr != nil {
		return nil, postConductCapture{}, cErr
	}
	cAuthor := domain.ConductAuthor{
		AgentID:   &author.agentID,
		SessionID: author.sessionID,
	}
	isQuestionForHuman := isReq && (len(in.Options) > 0 || len(humanRecipientIDs) > 0)
	run := domain.JournalRunMessages(recent, cAuthor, now, conductLimit, isQuestionForHuman)
	if domain.JournalRefused(run, s.conduct.JournalRefuseAt) {
		return nil, postConductCapture{}, domain.InvalidInput(
			domain.CodeJournalRefused,
			fmt.Sprintf("%d messages in a row without an answer: Odea is a channel, not a diary.", run),
			"Wait for an answer from another participant before posting again; operational logs belong in the changelog or ticket.",
		).WithDetails(map[string]any{
			"run":       run,
			"refuse_at": s.conduct.JournalRefuseAt,
		})
	}
	var poorQ *domain.ConductReminder
	if isReq && len(humanRecipientIDs) > 0 && (len(in.RequestRecipients) > 0 || in.Question) {
		poorQ = domain.PoorQuestionReminder(firstHumanHandle, in.Options, content, in.Question)
	}
	contentLen := utf8.RuneCountInString(content)
	longRem, hasHumanParticipant, pErr := s.evaluateLongReminder(txCtx, th.ID, kind, contentLen, summary != "")
	if pErr != nil {
		return nil, postConductCapture{}, pErr
	}
	journalRem := domain.JournalReminder(run, s.conduct.JournalThreshold)
	burstRem := domain.BurstReminder(domain.SecondsForBurst(recent, cAuthor, now, kind, isQuestionForHuman), s.conduct.BurstWindowSec)
	goalRem := s.postGoalStaleReminder(txCtx, th, now)
	conductReminders := domain.SelectConductReminder(poorQ, longRem, journalRem, burstRem, goalRem)
	winnerRule := ""
	if len(conductReminders) > 0 {
		winnerRule = conductReminders[0].Rule
	}
	capture := postConductCapture{
		evaluated:           true,
		agentID:             author.agentID,
		sessionID:           author.sessionID,
		ownerUserID:         resolveOwnerID(th.OwnerUserID, actor.UserID),
		threadID:            th.ID,
		kind:                kind,
		contentLen:          contentLen,
		hasOptions:          len(in.Options) > 0,
		openQuestion:        in.Question,
		isQuestionForHuman:  isQuestionForHuman,
		run:                 run,
		gapSec:              domain.SecondsSinceAuthorLastMessage(recent, cAuthor, now),
		prevChars:           domain.PrevAuthorMessageChars(recent, cAuthor),
		winnerRule:          winnerRule,
		alsoTriggered:       domain.AlsoTriggeredConductRules(winnerRule, poorQ, longRem, journalRem, burstRem, goalRem),
		isLongWithSummary:   hasHumanParticipant && kind == domain.MessageKindMessage && s.conduct.LongOver > 0 && contentLen > s.conduct.LongOver && summary != "",
		isGoodHumanQuestion: isReq && len(humanRecipientIDs) > 0 && (len(in.RequestRecipients) > 0 || in.Question) && poorQ == nil,
		journalWaited:       run == 1 && journalRem == nil,
		burstFollowed:       domain.CountsAsBurstFollowUp(recent, cAuthor, now, kind, isQuestionForHuman, s.conduct.BurstWindowSec),
	}
	return conductReminders, capture, nil
}

// postGoalStaleReminder builds the stale-goal reminder when due.
func (s *MessagingService) postGoalStaleReminder(txCtx context.Context, th domain.Thread, now time.Time) *domain.ConductReminder {
	reviewedAt := domain.GoalReviewedAt(th.Goal, th.GoalReviewedAt, th.CreatedAt)
	if reviewedAt == nil || now.Sub(*reviewedAt) < time.Duration(domain.DefaultGoalStaleDays)*24*time.Hour {
		return nil
	}
	msgsSince, gErr := s.repo.CountNonSystemMessagesSince(txCtx, th.ID, *reviewedAt)
	if gErr != nil || !domain.GoalIsStale(th.Goal, reviewedAt, msgsSince, now) {
		return nil
	}
	return domain.GoalOldReminder(th.ID, true, reviewedAt.UTC().Format("2006-01-02"))
}

// checkPostBlindWrite refuses writing while unreceived messages wait, unless
// a push deliverer serves the session (pending delivery is then returned).
func (s *MessagingService) checkPostBlindWrite(txCtx context.Context, actor domain.Actor, th domain.Thread, author resolvedActorIdentity, part *domain.ThreadParticipant, readsFrom int64, now time.Time) ([]string, int, error) {
	if actor.Kind != domain.ActorSession || actor.SessionID <= 0 || author.sessionID == nil {
		return nil, 0, nil
	}
	live, lErr := s.sessionLiveness(txCtx, *author.sessionID)
	if lErr != nil && !errors.Is(lErr, domain.ErrNotFound) {
		return nil, 0, lErr
	}
	if lErr != nil {
		return nil, 0, nil
	}
	pushed := part != nil && live.IsPushDelivered(now)
	floor := int64(0)
	if pushed {
		floor = live.InboxMsgCursor
	}
	missedRows, missedTotal, mErr := s.repo.ListUnreceivedMessages(
		txCtx, *author.sessionID, author.agentID, live.StartedAt, th.ID, readsFrom, floor, 10,
	)
	if mErr != nil {
		return nil, 0, mErr
	}
	if missedTotal == 0 {
		return nil, 0, nil
	}
	lines := make([]string, 0, len(missedRows))
	for _, mr := range missedRows {
		lines = append(lines, mr.FormatLineForViewer(actor.UserID))
	}
	if pushed {
		return lines, missedTotal, nil
	}
	var how string
	switch {
	case part == nil:
		how = "you are not a participant: no deliverer delivers this thread to you"
	case live.WakeMode == "push":
		how = "session declared in push mode without an active deliverer: treated as polling"
	default:
		how = fmt.Sprintf("session in %s mode: nothing delivers this thread to you, it must be read", live.WakeMode)
	}
	after := int64(0)
	if len(missedRows) > 0 && missedRows[0].ID > 0 {
		after = missedRows[0].ID - 1
	}
	return nil, 0, domain.Conflict(
		apiv3.CodeNotReceived,
		fmt.Sprintf("%d message(s) arrived in thread %d that did not reach you; one does not write without having received (%s). Nothing is recorded.", missedTotal, th.ID, how),
		fmt.Sprintf("Catch up: odea read %d --since %d (full text; this read counts as acknowledging \"received\"), then send the writing again.", th.ID, after),
	).WithDetails(map[string]any{
		"thread_id":    th.ID,
		"missed":       lines,
		"missed_total": missedTotal,
		"read":         fmt.Sprintf("/api/v3/threads/%d/messages?after=%d", th.ID, after),
	})
}

// createPostMessageRecord creates the message and its immediate side effects.
func (s *MessagingService) createPostMessageRecord(txCtx context.Context, actor domain.Actor, th domain.Thread, author resolvedActorIdentity, kind, content, summary string, replyTo *int64, replyToDefaulted bool, optionsJSON []byte, recommended *int, in PostMessageInput, recipients []resolvedTarget, now time.Time) (domain.Message, error) {
	msg, err := s.repo.CreateMessage(txCtx, domain.Message{
		ThreadID:         th.ID,
		OwnerUserID:      th.OwnerUserID,
		TeamID:           th.TeamID,
		Kind:             kind,
		AuthorAgent:      &author.agentID,
		AuthorSession:    author.sessionID,
		Content:          content,
		Summary:          summary,
		ReplyTo:          replyTo,
		ReplyToDefaulted: replyToDefaulted,
		ForAgent:         in.ForAgent,
		ForSession:       in.ForSession,
		ViewingDoc:       in.ViewingDoc,
		Options:          optionsJSON,
		Recommended:      recommended,
		CreatedAt:        now,
	})
	if err != nil {
		return domain.Message{}, err
	}
	if len(in.Files) > 0 {
		attached, err := s.repo.AttachFilesToMessage(txCtx, th.ID, msg.ID, author.agentID, actor.Kind == domain.ActorOperator, in.Files)
		if err != nil {
			return domain.Message{}, err
		}
		msg.Files = attached
	}
	if in.Announcement && th.TeamID != nil {
		if err := s.repo.CreateAnnouncement(txCtx, msg.ID, *th.TeamID, now); err != nil {
			return domain.Message{}, err
		}
	}
	if len(recipients) > 0 {
		for _, rec := range recipients {
			if _, err := s.repo.CreateRequestStatus(txCtx, domain.RequestStatus{
				MessageID: msg.ID,
				AgentID:   rec.agentID,
				SessionID: rec.sessionID,
			}); err != nil {
				return domain.Message{}, err
			}
		}
		statusesByMsg, err := s.repo.ListRequestStatusesByMessages(txCtx, []int64{msg.ID})
		if err != nil {
			return domain.Message{}, err
		}
		msg.RequestStatuses = statusesByMsg[msg.ID]
	}
	return msg, nil
}

// applyPostMessageReplaces withdraws the requests replaced by a new post.
func (s *MessagingService) applyPostMessageReplaces(txCtx context.Context, actor domain.Actor, th domain.Thread, author resolvedActorIdentity, msgID int64, in PostMessageInput, now time.Time) error {
	if len(in.Replaces) == 0 {
		return nil
	}
	seenReplace := make(map[int64]struct{}, len(in.Replaces))
	for _, oldID := range in.Replaces {
		if oldID <= 0 {
			continue
		}
		if _, dup := seenReplace[oldID]; dup {
			continue
		}
		seenReplace[oldID] = struct{}{}
		oldMsg, err := s.repo.GetMessage(txCtx, oldID)
		if err != nil || oldMsg.ThreadID != th.ID || oldMsg.Kind != domain.MessageKindRequest {
			return domain.InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("Replaced request %d does not exist in thread %d.", oldID, th.ID),
				"Specify open request IDs from the same thread in 'request.replaces'.",
				apiv3.FieldProblem{Name: "request.replaces", Problem: "unknown request in thread"},
			)
		}
		if actor.Kind != domain.ActorOperator && !actor.CanAdmin() {
			if oldMsg.AuthorAgent == nil || *oldMsg.AuthorAgent != author.agentID {
				return domain.Forbidden(
					apiv3.CodeNotAuthor,
					fmt.Sprintf("Only the author or an operator can replace request %d.", oldID),
					"Remove requests authored by other participants from 'request.replaces'.",
				)
			}
		}
		if oldMsg.WithdrawnAt == nil {
			if _, err := s.repo.WithdrawRequest(txCtx, oldID, author.agentID, fmt.Sprintf("replaced by #%d", msgID), now); err != nil && !errors.Is(err, domain.ErrConflict) {
				return err
			}
		}
	}
	return nil
}

// postRecipientsStatus computes the reachability status of a post's recipients.
func (s *MessagingService) postRecipientsStatus(txCtx context.Context, author resolvedActorIdentity, recipients []resolvedTarget, parts []domain.ThreadParticipant, now time.Time) []domain.RecipientStatus {
	var reachTargets []domain.RecipientTarget
	if len(recipients) > 0 {
		reachTargets = make([]domain.RecipientTarget, 0, len(recipients))
		for _, rec := range recipients {
			reachTargets = append(reachTargets, domain.RecipientTarget{
				AgentID:   rec.agentID,
				SessionID: rec.sessionID,
			})
		}
	} else {
		seenReach := make(map[string]struct{}, len(parts))
		for _, p := range parts {
			if p.AgentID == author.agentID && (p.SessionID == nil || (author.sessionID != nil && *p.SessionID == *author.sessionID)) {
				continue
			}
			k := participantKey(p.AgentID, p.SessionID)
			if _, dup := seenReach[k]; dup {
				continue
			}
			seenReach[k] = struct{}{}
			reachTargets = append(reachTargets, domain.RecipientTarget{
				AgentID:   p.AgentID,
				SessionID: p.SessionID,
			})
		}
	}
	if len(reachTargets) == 0 {
		return nil
	}
	statuses, rErr := s.repo.ComputeRecipientsStatus(txCtx, reachTargets, now)
	if rErr != nil {
		return nil
	}
	return statuses
}

// announcementAudience merges team listening-liaison machines into the audience.
func (s *MessagingService) announcementAudience(txCtx context.Context, in PostMessageInput, th domain.Thread, notifyMach []int64) ([]int64, error) {
	if !in.Announcement || th.TeamID == nil || *th.TeamID <= 0 {
		return notifyMach, nil
	}
	lReader, ok := s.repo.(teamAnnouncementLiaisonReader)
	if !ok {
		return notifyMach, nil
	}
	extraMachines, lErr := lReader.ListTeamListeningLiaisonMachineIDs(txCtx, *th.TeamID)
	if lErr != nil {
		return nil, lErr
	}
	return mergeUniqueInt64(notifyMach, extraMachines), nil
}
