package ports

import (
	"context"
	"time"
)

// ThreadPermissionRow is a projected open permission request for a thread.
type ThreadPermissionRow struct {
	ID             int64
	RequestID      string
	SessionID      int64
	Kind           string
	Tool           string
	InputRaw       []byte
	InputTruncated bool
	InputSHA256    string
	OptionsRaw     []byte
	State          string
	Since          *time.Time
	ExpiresOn      *time.Time
	CreatedAt      time.Time
	SessionCode    string
	SessionRole    *string
	Handle         string
	AgentType      string
	Repo           string
	Machine        string
}

// CreateReconnectStreamParams carries the fields needed to open a reconnect stream.
type CreateReconnectStreamParams struct {
	ID          string
	OwnerUserID int64
	MachineID   *int64
	CardID      int64
	Tool        string
	Now         time.Time
	ExpiresAt   time.Time
}

// ReconnectStreamView is the UI projection of a reconnect stream.
type ReconnectStreamView struct {
	ID           string
	Tool         string
	Step         string
	URL          *string
	UserCode     *string
	AwaitingCode bool
	Message      *string
	ExpiresAt    time.Time
}

// CompactSessionRow holds session metadata needed to validate and build a compact action.
type CompactSessionRow struct {
	Code        string
	Role        *string
	AgentName   string
	MachineID   int64
	OwnerUserID int64
	EndedAt     *time.Time
	ContextUsed *int
	ContextMax  *int
}

// CompactActionRow represents an existing open compaction action.
type CompactActionRow struct {
	ID          int64
	Type        string
	State       string
	RequestedAt time.Time
	Parameters  []byte
}

// CreateCompactActionParams carries the fields needed to insert a compaction action.
type CreateCompactActionParams struct {
	ActionType      string
	SessionID       int64
	OriginThreadID  *int64
	RequesterHandle string
	Parameters      []byte
	RequestedAt     time.Time
}

// UIOperationsRepository persists operator permission reads, reconnect streams,
// and session compaction requests for /api/v3/ui/* routes.
type UIOperationsRepository interface {
	ListOpenThreadPermissions(ctx context.Context, threadID, ownerUserID int64, now time.Time) ([]ThreadPermissionRow, error)
	ListOpenThreadSessionIDs(ctx context.Context, threadID int64) (map[int64]struct{}, error)
	EnsureReconnectTable(ctx context.Context) error
	OwnedActiveMachineExists(ctx context.Context, machineID, ownerUserID int64) (bool, error)
	CreateReconnectStream(ctx context.Context, params CreateReconnectStreamParams) error
	GetReconnectStream(ctx context.Context, streamID string, ownerUserID int64) (ReconnectStreamView, error)
	GetSessionForCompact(ctx context.Context, sessionID int64) (CompactSessionRow, error)
	FindOpenCompactAction(ctx context.Context, sessionID int64) (*CompactActionRow, error)
	CreateCompactAction(ctx context.Context, params CreateCompactActionParams) (int64, error)
}
