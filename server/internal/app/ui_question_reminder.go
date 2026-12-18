package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

// SetQuestionReminders wires the reminder store.
func (s *UIService) SetQuestionReminders(r ports.QuestionReminderRepository) { s.reminders = r }

// RemindUIQuestionResult is the outcome of RemindUIQuestion.
type RemindUIQuestionResult struct {
	RequestID       int64
	ThreadID        int64
	SystemMessageID int64
	RemindAt        time.Time
}

// RemindUIQuestion hides a pending question from the signed-in person's pile until
// the chosen delay has passed. The thread gets one plain system line (never
// delivered to agents, so it wakes none).
func (s *UIService) RemindUIQuestion(ctx context.Context, actor domain.Actor, requestID int64, delay string) (RemindUIQuestionResult, error) {
	if requestID <= 0 {
		return RemindUIQuestionResult{}, domain.InvalidInput(apiv3.CodeInvalidField, "request_id must be a positive integer.", "Provide a valid request_id.")
	}
	d, ok := domain.ReminderDelayDuration(delay)
	if !ok {
		return RemindUIQuestionResult{}, domain.InvalidInput(apiv3.CodeInvalidField, "delay must be one of 1h, 1d, 1w.", "Choose 1h, 1d or 1w.")
	}
	if s.reminders == nil {
		return RemindUIQuestionResult{}, errors.New("question reminders not configured")
	}
	q, err := s.repo.GetUIQuestionForAction(ctx, actor.UserID, requestID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return RemindUIQuestionResult{}, domain.NotFound(apiv3.CodeNotFound, "Question was not found.", "Verify request_id.")
		}
		return RemindUIQuestionResult{}, fmt.Errorf("load question %d: %w", requestID, err)
	}
	if q.Kind != "request" {
		return RemindUIQuestionResult{}, domain.InvalidInput(apiv3.CodeInvalidField, "Referenced message is not a request.", "Provide a request message ID.")
	}
	if q.AnsweredAt != nil || q.WithdrawnAt != nil {
		return RemindUIQuestionResult{}, domain.Conflict(apiv3.CodeAlreadyResolved, "This question has already been answered or closed.", "Refresh For You.")
	}
	humanAgentID, _, err := s.resolveHumanRecipient(ctx, actor.UserID, requestID)
	if err != nil {
		return RemindUIQuestionResult{}, err
	}
	now := s.clock.Now().UTC()
	at := now.Add(d)
	eventData, _ := json.Marshal(map[string]any{"request_id": requestID, "remind_at": at.Format(time.RFC3339)})
	msgID, err := s.reminders.SetQuestionReminderTx(ctx, ports.SetQuestionReminderParams{
		RequestID:         requestID,
		UserID:            actor.UserID,
		ThreadID:          q.ThreadID,
		ThreadOwnerUserID: q.ThreadOwnerUserID,
		ThreadTeamID:      q.ThreadTeamID,
		HumanAgentID:      humanAgentID,
		RemindAt:          at,
		SystemContent:     fmt.Sprintf("A reminder was set on request #%d for %s.", requestID, at.Format("2006-01-02 15:04 UTC")),
		EventDataJSON:     eventData,
		Now:               now,
	})
	if err != nil {
		return RemindUIQuestionResult{}, err
	}
	return RemindUIQuestionResult{RequestID: requestID, ThreadID: q.ThreadID, SystemMessageID: msgID, RemindAt: at}, nil
}
