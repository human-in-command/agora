package domain

import (
	"log/slog"
	"strings"
	"time"

	"odea/shared/apiv3"
)

// RedactedString wraps sensitive credentials so they are never emitted to logs.
type RedactedString string

// LogValue implements slog.LogValuer and always returns a redacted placeholder.
func (RedactedString) LogValue() slog.Value {
	return slog.StringValue("[REDACTED]")
}

// String prevents accidental credential exposure via fmt formatting.
func (RedactedString) String() string {
	return "[REDACTED]"
}

// ActorKind identifies the authentication class of an incoming request.
type ActorKind string

const (
	ActorAnonymous ActorKind = "anonymous"
	ActorMachine   ActorKind = "machine"
	ActorSession   ActorKind = "session"
	ActorOperator  ActorKind = "operator"
	ActorGateway   ActorKind = "gateway"
)

// Actor represents the authenticated principal resolved at the HTTP boundary.
type Actor struct {
	Kind ActorKind

	UserID        int64
	UserLogin     string
	PlatformAdmin bool

	MachineID          int64
	MachineName        string
	MachineIsInterface bool
	// LaunchesElsewhere: the machine's agents may launch on their owner's other machines.
	LaunchesElsewhere bool

	SessionID   int64
	SessionCode string
	AgentID     int64
	AgentName   string
	AgentType   string
	Repo        string

	GatewayID       int64
	GatewayThreadID int64
}

// IsAuthenticated reports whether the actor holds a verified credential.
func (a Actor) IsAuthenticated() bool {
	return a.Kind != "" && a.Kind != ActorAnonymous
}

// CanAdmin reports whether the actor is the platform administrator, signed in to
// the interface. No machine token carries this right.
func (a Actor) CanAdmin() bool {
	return a.Kind == ActorOperator && a.PlatformAdmin
}

// Handle returns the canonical address of the actor when applicable.
func (a Actor) Handle() string {
	switch a.Kind {
	case ActorSession:
		if a.AgentName != "" && a.MachineName != "" {
			return a.AgentName + "@" + a.MachineName
		}
	case ActorOperator:
		if a.UserLogin != "" {
			return a.UserLogin + "@agora"
		}
	case ActorMachine:
		if a.MachineName != "" {
			return a.MachineName
		}
	}
	return ""
}

// User is a human account on the Odea platform.
type User struct {
	ID            int64
	Login         string
	DisplayName   string
	Email         string
	PlatformAdmin bool
	State         string
	CreatedAt     time.Time
}

// Organization is a tenant grouping users and teams.
type Organization struct {
	ID        int64
	Name      string
	State     string
	CreatedAt time.Time
}

// Team is a collaboration group inside an organization.
type Team struct {
	ID             int64
	OrganizationID int64
	Name           string
	IsDefault      bool
	CreatedAt      time.Time
}

// UISession represents an authenticated human web interface cookie session.
type UISession struct {
	TokenHash string
	UserID    int64
	ShortCode bool
	CreatedAt time.Time
	ExpiresAt time.Time
}

// Machine represents an enrolled host or application connecting to Odea.
type Machine struct {
	ID          int64
	OwnerUserID int64
	Name        string
	Kind        string
	IsOperator  bool // a legacy administration entry or an interface entry: never enrollable
	IsInterface bool
	// LaunchesElsewhere: its agents may launch on their owner's other machines. Only the
	// owner sets it, in the interface.
	LaunchesElsewhere bool
	System            []byte
	Capabilities      []byte
	CreatedAt         time.Time
	RetiredAt         *time.Time
	ActiveSession     int
}

// Enrollment represents a pending or resolved machine device-flow enrollment.
type Enrollment struct {
	ID              int64
	OwnerUserID     *int64
	DeviceCodeHash  string
	UserCode        string
	MachineName     string
	Account         string
	Kind            string
	State           string
	RequestedAt     time.Time
	ExpiresAt       time.Time
	RequestedIP     string
	IntervalSeconds int
	LastPollAt      *time.Time
	PollsCount      int
	DecidedAt       *time.Time
	DecidedBy       string
	DecisionNote    string
	ReplaceActive   bool
	DeliveredAt     *time.Time
}

// MachineToken represents a hashed bearer token issued to an enrolled machine.
type MachineToken struct {
	ID            int64
	MachineID     int64
	TokenHash     string
	IssuedAt      time.Time
	IssuedVia     string
	EnrollmentID  *int64
	RevokedAt     *time.Time
	RevokedBy     string
	RevokedReason string
	LastIP        string
	LastUsedAt    *time.Time
	UsesCount     int64
}

// Agent represents a named agent identity scoped to a machine.
type Agent struct {
	ID         int64
	MachineID  int64
	AgentType  string
	Name       string
	Repo       string
	UserID     *int64
	CreatedAt  time.Time
	LastSeenAt time.Time
}

// Session represents a live or ended agent session attached to an agent.
type Session struct {
	ID            int64
	AgentID       int64
	Code          string
	Role          string
	SessionKey    string
	Adapter       string
	WakeMode      string
	StartedAt     time.Time
	LastSeenAt    time.Time
	EndedAt       *time.Time
	EndReason     apiv3.SessionEndReason
	RelaunchState string
	PID           *int
	CWD           string
	RepoRemote    string
	RepoRoot      string
	// NewsThrough is the last announcement a new session is born with (AgentNews).
	NewsThrough int
	// TaskContract is the optional JSONB ephemeral task worker contract.
	TaskContract []byte
}

// SessionDetail joins a Session with its parent Agent and Machine metadata.
type SessionDetail struct {
	Session
	AgentName   string
	AgentType   string
	Repo        string
	MachineID   int64
	MachineName string
	OwnerUserID int64
	Hibernated  bool
}

// Handle returns the canonical agent@machine handle for this session.
func (s SessionDetail) Handle() string {
	return s.AgentName + "@" + s.MachineName
}

// SessionFilter constrains active session listing queries.
type SessionFilter struct {
	MachineID   int64
	OwnerUserID int64
	Limit       int
}

// Gateway represents an external guest access credential scoped to a thread.
type Gateway struct {
	ID          int64
	ThreadID    int64
	Name        string
	AgentID     int64
	TokenHash   string
	Permissions string
	ExpiresAt   time.Time
	RevokedAt   *time.Time
}

// ValidateLogin checks that a user login satisfies schema constraints.
func ValidateLogin(raw string) (string, *Refusal) {
	login := strings.ToLower(strings.TrimSpace(raw))
	if len(login) < 2 || len(login) > 63 {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Login must be between 2 and 63 characters.",
			"Provide a valid login between 2 and 63 characters.",
			apiv3.FieldProblem{Name: "login", Problem: "must be between 2 and 63 characters"},
		)
	}
	return login, nil
}

// ValidateEmail checks that an email address satisfies schema constraints.
func ValidateEmail(raw string) (string, *Refusal) {
	email := strings.ToLower(strings.TrimSpace(raw))
	at := strings.IndexByte(email, '@')
	if len(email) < 3 || len(email) > 254 || at <= 0 || at == len(email)-1 {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Email address is invalid.",
			"Provide a valid email address.",
			apiv3.FieldProblem{Name: "email", Problem: "must be a valid email address"},
		)
	}
	return email, nil
}

// ValidateMachineName checks that a machine name satisfies schema constraints.
func ValidateMachineName(raw string) (string, *Refusal) {
	name := strings.TrimSpace(raw)
	if len(name) < 1 || len(name) > 63 {
		return "", InvalidInput(
			apiv3.CodeInvalidMachine,
			"Machine name must be between 1 and 63 characters.",
			"Provide a non-empty machine name up to 63 characters.",
			apiv3.FieldProblem{Name: "machine", Problem: "must be between 1 and 63 characters"},
		)
	}
	return name, nil
}

// OperatorEntryNotEnrollable: an administration entry is not a machine, no
// enrollment.
func OperatorEntryNotEnrollable() *Refusal {
	return Conflict(
		apiv3.CodeInvalidMachine,
		"An administration entry is not a machine: no enrollment.",
		"Choose a different machine name.",
	)
}

// NormalizeUserCode strips separators and uppercases a 6-character enrollment code.
func NormalizeUserCode(raw string) string {
	cleaned := strings.ReplaceAll(strings.TrimSpace(raw), "-", "")
	cleaned = strings.ReplaceAll(cleaned, " ", "")
	return strings.ToUpper(cleaned)
}
