package domain

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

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
	Reasoning        string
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
	SessionID    int64
	AgentID      int64
	MachineID    int64
	OwnerUserID  int64
	Code         string
	WakeMode     string
	Deliverer    string
	HeldAt       *time.Time // delivery stopped: the session is being switched to another subscription
	Suspended    bool       // delivery stopped: the session draws on a suspended subscription
	CreditPaused bool       // delivery stopped: the session draws on an exhausted subscription (>= 100%)
	// CreditPausedUntil: the reset of the window that exhausts it, when the
	// reading carries one. The session answers again at that time, whether or
	// not the sweeper has run.
	CreditPausedUntil *time.Time
	EndedAt           *time.Time
	InboxMsgCursor    int64
	InboxBCCursor     int64
	DeliveryBlocked   string
}

// DeliveryHeld reports whether delivery to the session is stopped on purpose:
// it is being switched to another subscription, or the subscription it draws
// on is suspended or exhausted. A held session receiving nothing is not a
// delivery fault (#1039).
func (s DeliverySessionState) DeliveryHeld() bool {
	return s.HeldAt != nil || s.Suspended || s.CreditPaused
}

// DeliveryItem represents a single undelivered message or breadcrumb item for a session.
type DeliveryItem struct {
	Kind                   string // "message" or "breadcrumb"
	Cursor                 string // "<msg_id>.<bc_id>"
	MessageID              int64
	BreadcrumbID           int64
	ThreadID               int64
	ThreadSubject          string
	MessageKind            string
	Content                string
	CreatedAt              time.Time
	AuthorAgentID          int64
	AuthorHandle           string
	AuthorName             string
	AuthorPublicName       string
	AuthorPublicNameSource string
	AuthorOwnerName        string
	AuthorType             string
	AuthorRepo             string
	AuthorRole             string
	AuthorCode             string
	AuthorOwnerUserID      int64
	AuthorExternal         bool
	IsRequest              bool
	RequestForMe           bool
	ReplyTo                int64
	AnsweredRequest        bool
	BreadcrumbKind         string
	// Quiet items wait for another one before they are delivered (IsQuietSystemEvent).
	Quiet bool

	// Files are the files of a message, archived ones left out.
	Files []MessageFile

	// Secret is set when the message is a secret the viewing session was
	// entrusted with. It is consumed by the application layer and never
	// serialized.
	Secret *DeliverySecret
}

// AuditLogEntry represents a durable security audit record written to audit_log.
type AuditLogEntry struct {
	At               time.Time
	ActorKind        string // "user", "agent", "service", or "system"
	ActorUserID      *int64
	ActorAgentID     *int64
	ActorSessionID   *int64
	OnBehalfOfUserID *int64
	Action           string
	ObjectType       string
	ObjectID         *int64
	Details          []byte
}

// Machine token rotation audit markers.
const (
	RotationRevokedBy     = "rotation"
	RotationReasonPrefix  = "rotation:"
	RotationAbandonedBy   = "rotation-abandonnee"
	MaxReconnectURLLength = 4096
)

// RotationReason formats the revoked_reason value linking a rotated token to its successor.
func RotationReason(successorID int64) string {
	return fmt.Sprintf("%s%d", RotationReasonPrefix, successorID)
}

// ParseRotationSuccessorID extracts the successor token ID from a rotation-revoked token.
func ParseRotationSuccessorID(revokedBy, revokedReason string) (int64, bool) {
	if revokedBy != RotationRevokedBy || !strings.HasPrefix(revokedReason, RotationReasonPrefix) {
		return 0, false
	}
	rawID := strings.TrimPrefix(revokedReason, RotationReasonPrefix)
	if rawID == "" {
		return 0, false
	}
	id, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

var reconnectAllowedHosts = map[string][]string{
	"claude-code":  {"claude.com", "claude.ai", "anthropic.com"},
	"cursor-agent": {"cursor.com"},
	"grok":         {"auth.x.ai", "x.ai", "grok.com"},
	"zcode":        {"z.ai"},
}

// IsReconnectableTool reports whether the tool has a configured reconnect host allowlist.
func IsReconnectableTool(tool string) bool {
	hosts, ok := reconnectAllowedHosts[strings.ToLower(strings.TrimSpace(tool))]
	return ok && len(hosts) > 0
}

// AllowedReconnectURL reports whether rawURL is a valid https:// login URL
// without userinfo whose lowercase host matches the tool's reconnect allowlist
// (exact host or subdomain).
func AllowedReconnectURL(tool, rawURL string) bool {
	if rawURL == "" || len(rawURL) > MaxReconnectURLLength || !strings.HasPrefix(rawURL, "https://") {
		return false
	}
	hosts, ok := reconnectAllowedHosts[strings.ToLower(strings.TrimSpace(tool))]
	if !ok || len(hosts) == 0 {
		return false
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	if !strings.EqualFold(u.Scheme, "https") || u.User != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return false
	}
	for _, allowed := range hosts {
		if host == allowed || strings.HasSuffix(host, "."+allowed) {
			return true
		}
	}
	return false
}

// MaxReconnectCodeLength bounds OAuth authorization codes pasted by operators.
const MaxReconnectCodeLength = 512

// ValidateReconnectCode trims and validates an operator-pasted OAuth code.
// It accepts non-empty printable ASCII without whitespace up to MaxReconnectCodeLength.
func ValidateReconnectCode(raw string) (string, bool) {
	c := strings.TrimSpace(raw)
	if len(c) == 0 || len(c) > MaxReconnectCodeLength {
		return "", false
	}
	for i := 0; i < len(c); i++ {
		if c[i] < 0x21 || c[i] > 0x7e {
			return "", false
		}
	}
	return c, true
}

// ToolOutage describes an active tool disconnection on a host machine.
type ToolOutage struct {
	MachineID int64
	Machine   string
	Tool      string
	Since     *time.Time
	Text      string
}

// ToolDisplayName returns the human-readable name for a canonical tool identifier.
func ToolDisplayName(tool string) string {
	switch strings.ToLower(strings.TrimSpace(tool)) {
	case "claude-code", "claude":
		return "Claude Code"
	case "codex":
		return "Codex"
	case "cursor-agent":
		return "Cursor"
	case "cursor-ide":
		return "Cursor IDE"
	case "gemini":
		return "Gemini"
	case "grok":
		return "Grok"
	case "zcode":
		return "ZCode"
	default:
		if t := strings.TrimSpace(tool); t != "" {
			return t
		}
		return "the tool"
	}
}

// FormatToolOutageText formats a concise outage notice for pulse and write responses.
func FormatToolOutageText(tool, machine string, since *time.Time, now time.Time) string {
	host := strings.TrimSpace(machine)
	if host == "" {
		host = "its host"
	}
	base := fmt.Sprintf("%s disconnected on %s", ToolDisplayName(tool), host)
	if since == nil || since.IsZero() {
		return base
	}
	s := since.UTC()
	hm := fmt.Sprintf("%02dh%02d", s.Hour(), s.Minute())
	if now.UTC().Sub(s) > 20*time.Hour {
		return fmt.Sprintf("%s since on %02d/%02d at %s", base, s.Day(), int(s.Month()), hm)
	}
	return fmt.Sprintf("%s since %s", base, hm)
}

// MaskCrossOwnerDeliveryItem strips cross-owner metadata (@machine handle, repo,
// session_code, raw folder-derived name) and marks AuthorExternal when the
// item's author belongs to a different owner than viewerOwnerUserID.
func MaskCrossOwnerDeliveryItem(it DeliveryItem, viewerOwnerUserID int64) DeliveryItem {
	if viewerOwnerUserID <= 0 || it.AuthorOwnerUserID <= 0 || it.AuthorOwnerUserID == viewerOwnerUserID {
		return it
	}
	it.AuthorHandle = ""
	it.AuthorRepo = ""
	it.AuthorCode = ""
	it.AuthorExternal = true
	if !IsHumanAgentType(it.AuthorType) && !IsGuestAgentType(it.AuthorType) {
		if pub := strings.TrimSpace(it.AuthorPublicName); pub != "" {
			it.AuthorName = pub
		} else {
			resolved := ResolvePublicAgentName(PublicAgentNameInput{
				OwnerDisplayName: it.AuthorOwnerName,
				AgentType:        it.AuthorType,
			})
			it.AuthorName = resolved.Name
			it.AuthorPublicName = resolved.Name
			it.AuthorPublicNameSource = resolved.Source
		}
	}
	return it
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

	// LiaisonThreadID is the hidden 1-1 thread opened between the announcer
	// and the volunteer when the announcement was taken.
	LiaisonThreadID *int64
}
