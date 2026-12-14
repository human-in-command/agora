package ports

import (
	"context"
	"time"
)

// UIQuestionActionRow holds the question message and parent thread metadata
// needed to validate and execute answer or close actions.
type UIQuestionActionRow struct {
	ThreadID          int64
	ThreadState       string
	ThreadOwnerUserID *int64
	ThreadTeamID      *int64
	Kind              string
	AnsweredAt        *time.Time
	WithdrawnAt       *time.Time
	RawOptions        []byte
}

// AnswerUIQuestionTxParams holds the parameters for AnswerUIQuestionTx.
type AnswerUIQuestionTxParams struct {
	RequestID         int64
	ThreadID          int64
	ThreadOwnerUserID *int64
	ThreadTeamID      *int64
	HumanAgentID      int64
	OptionsJSON       []byte
	AnswerText        *string
	MessageContent    string
	ResultSummary     string
	Now               time.Time
}

// CloseUIQuestionTxParams holds the parameters for CloseUIQuestionTx.
type CloseUIQuestionTxParams struct {
	RequestID         int64
	ThreadID          int64
	ThreadOwnerUserID *int64
	ThreadTeamID      *int64
	HumanAgentID      int64
	Reason            string
	SystemContent     string
	EventDataJSON     []byte
	Now               time.Time
}

// UIAnnouncementActionTarget holds the announcement's team and thread metadata.
type UIAnnouncementActionTarget struct {
	TeamID      int64
	ThreadID    int64
	OwnerUserID *int64
}

// UIQuestionsRepository provides persistence for UI question answers, closures,
// and announcement take/release actions.
type UIQuestionsRepository interface {
	GetUIQuestionForAction(ctx context.Context, userID, requestID int64) (UIQuestionActionRow, error)
	ResolveHumanRecipientForRequest(ctx context.Context, userID, requestID int64) (int64, string, error)
	AnswerUIQuestionTx(ctx context.Context, params AnswerUIQuestionTxParams) (int64, bool, error)
	CloseUIQuestionTx(ctx context.Context, params CloseUIQuestionTxParams) (int64, bool, error)
	GetUIAnnouncementActionTarget(ctx context.Context, requestID int64) (UIAnnouncementActionTarget, error)
	IsUIAnnouncementTeamMember(ctx context.Context, teamID, userID int64) (bool, error)
	TakeUIAnnouncement(ctx context.Context, requestID, agentID int64, takenAt time.Time) (int64, bool, error)
	ReleaseUIAnnouncement(ctx context.Context, requestID, agentID int64, releasedAt time.Time) (bool, error)
}
