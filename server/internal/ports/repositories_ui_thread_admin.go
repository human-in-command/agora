package ports

import (
	"context"
	"time"
)

// UIAdminThreadMeta holds the thread metadata needed to authorize and execute
// UI operator lifecycle mutations (close, reopen, rename).
type UIAdminThreadMeta struct {
	ID             int64
	Subject        string
	Goal           *string
	State          string
	Scope          string
	OwnerUserID    *int64
	TeamID         *int64
	TeamVisibility string
	Access         string
	CreatedBy      int64
}

// UIThreadPendingRecipientRow represents one open request recipient row blocking
// an unconfirmed thread close.
type UIThreadPendingRecipientRow struct {
	RequestID   int64
	Handle      string
	SessionCode string
}

// CloseUIThreadTxParams carries the inputs for an atomic operator thread close.
type CloseUIThreadTxParams struct {
	Thread          UIAdminThreadMeta
	ClosedByAgentID int64
	Conclusion      *string
	SystemContent   string
	EventDataJSON   []byte
	DecisionText    string
	Now             time.Time
}

// ReopenUIThreadTxParams carries the inputs for an atomic operator thread reopen.
type ReopenUIThreadTxParams struct {
	Thread        UIAdminThreadMeta
	SystemContent string
	EventDataJSON []byte
	Now           time.Time
}

// RenameUIThreadParams carries the inputs for an operator thread rename.
type RenameUIThreadParams struct {
	Thread        UIAdminThreadMeta
	NewSubject    string
	SystemContent string
	EventDataJSON []byte
	Now           time.Time
}

// UIThreadAdminRepository persists UI operator thread lifecycle mutations.
type UIThreadAdminRepository interface {
	GetUIThreadForAdmin(ctx context.Context, userID, threadID int64) (UIAdminThreadMeta, error)
	IsUIThreadTeamOperable(ctx context.Context, teamID, userID int64) (bool, error)
	ListUIThreadPendingRequests(ctx context.Context, threadID int64) ([]UIThreadPendingRecipientRow, error)
	CloseUIThreadTx(ctx context.Context, params CloseUIThreadTxParams) (sysMsgID int64, lostCurrentState string, notFound bool, err error)
	ReopenUIThreadTx(ctx context.Context, params ReopenUIThreadTxParams) (sysMsgID int64, lostCurrentState string, notFound bool, err error)
	RenameUIThread(ctx context.Context, params RenameUIThreadParams) (sysMsgID int64, err error)
}
