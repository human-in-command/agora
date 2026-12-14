package app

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

// AnswerUIQuestionInput holds the operator's answer payload for a UI question.
type AnswerUIQuestionInput struct {
	RequestID  int64
	Options    []int
	AnswerText string
}

// AnswerUIQuestionResult holds the persisted reply and updated question metadata.
type AnswerUIQuestionResult struct {
	RequestID      int64
	ThreadID       int64
	ReplyMessageID int64
	AuthorHandle   string
	Content        string
	Options        []int
	AnswerText     string
	AnsweredAt     time.Time
}

// CloseUIQuestionResult holds the withdrawal metadata and system message ID.
type CloseUIQuestionResult struct {
	RequestID       int64
	ThreadID        int64
	Reason          string
	WithdrawnAt     time.Time
	WithdrawnBy     string
	SystemMessageID int64
}

// UIAnnouncementActionResult holds the outcome of taking or releasing an announcement.
type UIAnnouncementActionResult struct {
	RequestID int64
	ThreadID  int64
	TakeID    int64
	Taken     bool
}

// AnswerUIQuestion validates and records a human operator's answer to a pending question.
func (s *UIService) AnswerUIQuestion(ctx context.Context, actor domain.Actor, in AnswerUIQuestionInput) (AnswerUIQuestionResult, error) {
	if in.RequestID <= 0 {
		return AnswerUIQuestionResult{}, domain.InvalidInput(apiv3.CodeInvalidField, "request_id must be a positive integer.", "Provide a valid request_id.")
	}
	answerText := strings.TrimSpace(in.AnswerText)
	if len(in.Options) == 0 && answerText == "" {
		return AnswerUIQuestionResult{}, domain.InvalidInput(apiv3.CodeInvalidField, "Either options or body must be provided.", "Select an option or enter a text answer.")
	}

	q, err := s.repo.GetUIQuestionForAction(ctx, actor.UserID, in.RequestID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return AnswerUIQuestionResult{}, domain.NotFound(apiv3.CodeNotFound, "Question was not found.", "Verify request_id.")
		}
		return AnswerUIQuestionResult{}, fmt.Errorf("load question %d: %w", in.RequestID, err)
	}
	if q.Kind != "request" {
		return AnswerUIQuestionResult{}, domain.InvalidInput(apiv3.CodeInvalidField, "Referenced message is not a request.", "Provide a request message ID.")
	}
	if q.AnsweredAt != nil || q.WithdrawnAt != nil {
		return AnswerUIQuestionResult{}, domain.Conflict(apiv3.CodeAlreadyResolved, "This question has already been answered or closed.", "Refresh For You.")
	}
	if err := checkQuestionThreadWritable(q.ThreadState, "This thread is closed: no more replies allowed.", "Reopen the thread before answering."); err != nil {
		return AnswerUIQuestionResult{}, err
	}

	humanAgentID, humanHandle, err := s.resolveHumanRecipient(ctx, actor.UserID, in.RequestID)
	if err != nil {
		return AnswerUIQuestionResult{}, err
	}

	msgContent, err := buildUIAnswerContent(q.RawOptions, in.Options, answerText)
	if err != nil {
		return AnswerUIQuestionResult{}, err
	}

	var optsJSON []byte
	if len(in.Options) > 0 {
		optsJSON, _ = json.Marshal(in.Options)
	}
	var answerTextPtr *string
	if answerText != "" {
		answerTextPtr = &answerText
	}

	now := s.clock.Now().UTC()
	replyMsgID, alreadyResolved, err := s.repo.AnswerUIQuestionTx(ctx, ports.AnswerUIQuestionTxParams{
		RequestID:         in.RequestID,
		ThreadID:          q.ThreadID,
		ThreadOwnerUserID: q.ThreadOwnerUserID,
		ThreadTeamID:      q.ThreadTeamID,
		HumanAgentID:      humanAgentID,
		OptionsJSON:       optsJSON,
		AnswerText:        answerTextPtr,
		MessageContent:    msgContent,
		ResultSummary:     domain.TruncateRunes(msgContent, 300),
		Now:               now,
	})
	if err != nil {
		return AnswerUIQuestionResult{}, err
	}
	if alreadyResolved {
		return AnswerUIQuestionResult{}, domain.Conflict(apiv3.CodeAlreadyResolved, "This question has already been answered or closed.", "Refresh For You.")
	}

	return AnswerUIQuestionResult{
		RequestID:      in.RequestID,
		ThreadID:       q.ThreadID,
		ReplyMessageID: replyMsgID,
		AuthorHandle:   humanHandle,
		Content:        msgContent,
		Options:        in.Options,
		AnswerText:     answerText,
		AnsweredAt:     now,
	}, nil
}

// CloseUIQuestion withdraws a pending question on behalf of the signed-in human recipient.
func (s *UIService) CloseUIQuestion(ctx context.Context, actor domain.Actor, requestID int64, comment string) (CloseUIQuestionResult, error) {
	reason := strings.TrimSpace(comment)
	if reason == "" {
		reason = "Closed by human"
	}
	reason = domain.TruncateRunes(reason, 200)

	q, err := s.repo.GetUIQuestionForAction(ctx, actor.UserID, requestID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return CloseUIQuestionResult{}, domain.NotFound(apiv3.CodeNotFound, "Question not found.", "Verify request_id.")
		}
		return CloseUIQuestionResult{}, fmt.Errorf("load question %d: %w", requestID, err)
	}
	if q.Kind != "request" {
		return CloseUIQuestionResult{}, domain.NotFound(apiv3.CodeNotFound, "Question not found.", "Verify request_id.")
	}
	if err := checkQuestionThreadWritable(q.ThreadState, "This thread is closed.", "Reopen the thread before closing questions."); err != nil {
		return CloseUIQuestionResult{}, err
	}

	humanAgentID, humanHandle, err := s.resolveHumanRecipient(ctx, actor.UserID, requestID)
	if err != nil {
		return CloseUIQuestionResult{}, err
	}

	now := s.clock.Now().UTC()
	evData, _ := json.Marshal(map[string]any{"request_id": requestID})
	sysMsgID, alreadyResolved, err := s.repo.CloseUIQuestionTx(ctx, ports.CloseUIQuestionTxParams{
		RequestID:         requestID,
		ThreadID:          q.ThreadID,
		ThreadOwnerUserID: q.ThreadOwnerUserID,
		ThreadTeamID:      q.ThreadTeamID,
		HumanAgentID:      humanAgentID,
		Reason:            reason,
		SystemContent:     fmt.Sprintf("Question #%d closed by %s: %s", requestID, humanHandle, reason),
		EventDataJSON:     evData,
		Now:               now,
	})
	if err != nil {
		return CloseUIQuestionResult{}, err
	}
	if alreadyResolved {
		return CloseUIQuestionResult{}, domain.Conflict(apiv3.CodeAlreadyResolved, "This question has already been answered or closed.", "Refresh For You.")
	}

	return CloseUIQuestionResult{
		RequestID:       requestID,
		ThreadID:        q.ThreadID,
		Reason:          reason,
		WithdrawnAt:     now,
		WithdrawnBy:     humanHandle,
		SystemMessageID: sysMsgID,
	}, nil
}

// ActOnUIAnnouncement performs a "take" or "release" action on a team announcement request.
func (s *UIService) ActOnUIAnnouncement(ctx context.Context, actor domain.Actor, requestID, humanAgentID int64, action string) (UIAnnouncementActionResult, error) {
	action = strings.ToLower(strings.TrimSpace(action))
	if action != "take" && action != "release" {
		return UIAnnouncementActionResult{}, domain.InvalidInput(apiv3.CodeInvalidField, "Unsupported request action.", "Use 'take' or 'release'.")
	}

	target, err := s.repo.GetUIAnnouncementActionTarget(ctx, requestID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return UIAnnouncementActionResult{}, domain.NotFound(apiv3.CodeNotFound, "Announcement request not found.", "Verify request_id.")
		}
		return UIAnnouncementActionResult{}, fmt.Errorf("lookup announcement %d: %w", requestID, err)
	}

	if !actor.PlatformAdmin && (target.OwnerUserID == nil || *target.OwnerUserID != actor.UserID) {
		isMember, err := s.repo.IsUIAnnouncementTeamMember(ctx, target.TeamID, actor.UserID)
		if err != nil {
			return UIAnnouncementActionResult{}, fmt.Errorf("check team membership: %w", err)
		}
		if !isMember {
			return UIAnnouncementActionResult{}, domain.Forbidden(apiv3.CodeTeamAccess, "You are not a member of the announcement's team.", "Join the team before acting on its announcements.")
		}
	}

	now := s.clock.Now().UTC()
	if action == "take" {
		takeID, alreadyTaken, err := s.repo.TakeUIAnnouncement(ctx, requestID, humanAgentID, now)
		if err != nil {
			return UIAnnouncementActionResult{}, err
		}
		if alreadyTaken {
			return UIAnnouncementActionResult{}, domain.Conflict(apiv3.CodeAlreadyTaken, "This announcement has already been taken.", "Wait for it to be released.")
		}
		return UIAnnouncementActionResult{
			RequestID: requestID,
			ThreadID:  target.ThreadID,
			TakeID:    takeID,
			Taken:     true,
		}, nil
	}

	released, err := s.repo.ReleaseUIAnnouncement(ctx, requestID, humanAgentID, now)
	if err != nil {
		return UIAnnouncementActionResult{}, err
	}
	if !released {
		return UIAnnouncementActionResult{}, domain.NotFound(apiv3.CodeNotFound, "No active take found for this user.", "Nothing to release.")
	}
	return UIAnnouncementActionResult{
		RequestID: requestID,
		ThreadID:  target.ThreadID,
		Taken:     false,
	}, nil
}

func (s *UIService) resolveHumanRecipient(ctx context.Context, userID, requestID int64) (int64, string, error) {
	agentID, handle, err := s.repo.ResolveHumanRecipientForRequest(ctx, userID, requestID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return 0, "", domain.Forbidden(
				apiv3.RefusalCode("not_recipient"),
				fmt.Sprintf("Request %d is not addressed to the signed-in user.", requestID),
				"Agent requests are handled by the targeted agent.",
			).WithDetails(map[string]any{"request_id": requestID})
		}
		return 0, "", fmt.Errorf("lookup human recipient for request %d: %w", requestID, err)
	}
	return agentID, handle, nil
}

func checkQuestionThreadWritable(state, closedWhy, closedWhatToDo string) error {
	if state == "archived" {
		return domain.Conflict(apiv3.CodeThreadArchived, "This thread is archived and read-only.", "Open a new thread instead.")
	}
	if state == "closed" {
		return domain.Conflict(apiv3.CodeThreadClosed, closedWhy, closedWhatToDo)
	}
	return nil
}

func buildUIAnswerContent(rawOptions []byte, chosen []int, answerText string) (string, error) {
	var optLabels []string
	if len(rawOptions) > 0 {
		_ = json.Unmarshal(rawOptions, &optLabels)
	}
	parts := make([]string, 0, len(chosen)+1)
	for _, idx := range chosen {
		if idx < 0 || idx >= len(optLabels) {
			return "", domain.InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("Option index %d is out of range.", idx),
				"Provide valid 0-based option indices.",
				apiv3.FieldProblem{Name: "options", Problem: "contains out-of-range index"},
			)
		}
		parts = append(parts, optLabels[idx])
	}
	if answerText != "" {
		parts = append(parts, answerText)
	}
	msgContent := strings.Join(parts, " — ")
	if msgContent == "" {
		return "Answered.", nil
	}
	return msgContent, nil
}
