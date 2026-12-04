package domain

import "time"

// InventoryChoice records an owner or installer decision on a machine inventory item.
type InventoryChoice struct {
	ID        int64
	MachineID int64
	Kind      string
	Key       string
	State     string
	DecidedAt time.Time
	DecidedBy string
}

// SessionMetricRecord holds durable context, token, and capability readings for a session.
type SessionMetricRecord struct {
	SessionID          int64
	ContextUsed        *int
	ContextMax         *int
	TokensInput        *int64
	TokensOutput       *int64
	TokensCacheRead    *int64
	TokensCacheWrite   *int64
	TokensRequestCount *int
	TokensAt           *time.Time
	Nature             string
	MetricState        string
	MetricReason       string
	MeasuredAt         *time.Time
	MeasuredFor        *time.Time
	Model              string
	Reasoning          string
	Capabilities       []byte
	InTurn             *bool
}

// SessionTokenBaseline holds the previous cumulative token counters for a session
// (or its prior conversation relaunch) used to compute per-minute deltas.
type SessionTokenBaseline struct {
	Input      int64
	Output     int64
	CacheRead  int64
	CacheWrite int64
	Requests   *int
}

// ActivityMinuteRecord tracks per-minute working seconds and token consumption for a session.
type ActivityMinuteRecord struct {
	SessionID        int64
	Minute           time.Time
	WorkingSeconds   int
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	Requests         int
}

// ServedWelcome stores the exact welcome sheet rendered and delivered to a session.
type ServedWelcome struct {
	SessionID     int64
	Tool          string
	Source        string
	Body          string
	Characters    int
	Bytes         int
	MaxCharacters int
	MaxBytes      int
	IsShort       bool
	ServedAt      time.Time
}

// ToolConnection captures the live connectivity state of a tool on a machine.
type ToolConnection struct {
	MachineID int64
	Tool      string
	State     string
	Since     *time.Time
	ExpiresOn *time.Time
	Reconnect bool
	Reason    string
	Source    string
	Pending   *int
	UpdatedAt time.Time
}

// PermissionRequest represents a live tool permission prompt relayed by a connector.
type PermissionRequest struct {
	ID             int64
	RequestID      string
	MachineID      int64
	SessionID      int64
	Kind           string
	Tool           string
	Input          []byte
	InputTruncated bool
	InputSHA256    string
	Options        []byte
	State          string
	Decision       string
	Reason         string
	DecidedBy      string
	Since          time.Time
	ExpiresOn      time.Time
	DecidedAt      *time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// ReconnectStream tracks an interactive tool login reconnection flow for a machine.
type ReconnectStream struct {
	ID           string
	MachineID    int64
	OwnerUserID  int64
	Tool         string
	Step         string
	URL          string
	UserCode     string
	AwaitingCode bool
	Code         string
	Message      string
	CreatedAt    time.Time
	UpdatedAt    time.Time
	FinishedAt   *time.Time
}

// TurnWait records a held-message notice posted while a session is busy with a turn.
type TurnWait struct {
	LineID      int64
	SessionID   int64
	ThreadID    int64
	MessageIDs  []int64
	Since       time.Time
	DeliveredAt *time.Time
	CreatedAt   time.Time
}

// SessionDeliverer tracks which connector has claimed delivery for a session.
type SessionDeliverer struct {
	SessionID   int64
	MachineID   int64
	Deliverer   string
	ClaimedAt   time.Time
	HeartbeatAt time.Time
}

// DeliverySessionState holds the server-side cursor and delivery metadata for a session.
type DeliverySessionState struct {
	SessionID       int64
	AgentID         int64
	MachineID       int64
	OwnerUserID     int64
	Code            string
	WakeMode        string
	Deliverer       string
	PushPausedAt    *time.Time
	EndedAt         *time.Time
	InboxMsgCursor  int64
	InboxBCCursor   int64
	DeliveryBlocked string
}

// DeliveryItem represents a single undelivered message or breadcrumb item for a session.
type DeliveryItem struct {
	Kind           string // "message" or "breadcrumb"
	Cursor         string // "<msg_id>.<bc_id>"
	MessageID      int64
	BreadcrumbID   int64
	ThreadID       int64
	ThreadSubject  string
	MessageKind    string
	Content        string
	CreatedAt      time.Time
	AuthorHandle   string
	AuthorName     string
	AuthorType     string
	AuthorRole     string
	IsRequest      bool
	RequestForMe   bool
	BreadcrumbKind string
}

// UserAutoSuccessorConfig holds a user's automatic successor handoff settings.
type UserAutoSuccessorConfig struct {
	Enabled   bool
	Threshold int
}

// SessionRepositoryInfo holds repository end-check metadata for a session.
type SessionRepositoryInfo struct {
	SessionID      int64
	MachineID      int64
	OwnerUserID    int64
	EndedAt        *time.Time
	EndPromptAt    *time.Time
	Repo           string
	RepoRoot       string
	RepositoryID   *int64
	RepositoryName string
}

// AnnouncementTake represents a volunteer claim on a team announcement request.
type AnnouncementTake struct {
	ID          int64
	MessageID   int64
	ThreadID    int64
	TeamID      int64
	TeamName    string
	AgentID     int64
	SessionID   *int64
	AgentHandle string
	TakenAt     time.Time
	ReleasedAt  *time.Time
}
