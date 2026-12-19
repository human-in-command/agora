package domain

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"agora/shared/apiv3"
)

// Messaging domain: threads, participants, messages, requests and receipts.

// Thread lifecycle states.
const (
	ThreadStateOpen     = "open"
	ThreadStateClosed   = "closed"
	ThreadStateArchived = "archived"
)

// Thread tenant scopes.
const (
	ThreadScopePersonal = "personal"
	ThreadScopeTeam     = "team"
)

// Thread access policies.
const (
	ThreadAccessInvitation = "invitation"
	ThreadAccessFree       = "free"
)

// Thread participant roles.
const (
	ParticipantRoleCreator = "creator"
	ParticipantRoleMember  = "member"
)

// Message kinds.
const (
	MessageKindMessage = "message"
	MessageKindRequest = "request"
	MessageKindSystem  = "system"
)

// Request status states.
const (
	RequestStatePending    = "pending"
	RequestStateInProgress = "in_progress"
	RequestStateDone       = "done"
)

// Wakeup lifecycle states.
const (
	WakeupStateActive    = "active"
	WakeupStateDone      = "done"
	WakeupStateWithdrawn = "withdrawn"
	WakeupStateStopped   = "stopped"
)

// Breadcrumb kinds.
const (
	BreadcrumbKindInvitation = "invitation"
	BreadcrumbKindSignal     = "signal"
	BreadcrumbKindLifeSign   = "life_sign"
	BreadcrumbKindRestart    = "restart"
	BreadcrumbKindReaction   = "reaction"
)

// Pending team agent invite lifecycle states.
const (
	PendingInviteStatePending        = "pending"
	PendingInviteStateApprovedThread = "approved_thread"
	PendingInviteStateApprovedTeam   = "approved_team"
	PendingInviteStateRefused        = "refused"
	PendingInviteStateCancelled      = "cancelled"
)

const (
	maxThreadGoalLen     = 300
	maxReactionEmojiLen  = 16
	maxWakeupBodyLen     = 200000
	minWakeupIntervalSec = 60
	maxWakeupTimes       = 10000
)

// Thread lifecycle states.
// PendingAgentInvite represents a team thread invitation waiting for the
// target agent's human owner to approve (for one thread or the whole team)
// or refuse.
type PendingAgentInvite struct {
	ID                 int64
	ThreadID           int64
	TeamID             int64
	TargetAgentID      int64
	TargetSessionID    *int64
	OwnerUserID        int64
	RequesterAgentID   *int64
	RequesterSessionID *int64
	RequesterHandle    string
	Reason             string
	State              string
	CreatedAt          time.Time
	DecidedAt          *time.Time
	DecidedBy          *int64

	// Enriched display fields populated by repository queries.
	ThreadSubject     string
	TeamName          string
	TargetAgentName   string
	TargetMachineName string
	TargetMachineID   int64
	OwnerName         string
}

// Thread represents a conversation thread in Odea.
type Thread struct {
	ID             int64
	Type           string
	Subject        string
	CreatedBy      int64
	CreatedSession *int64
	CreatedAt      time.Time
	State          string
	ClosedAt       *time.Time
	ClosedBy       *int64
	ClosedReason   string
	Conclusion     string
	ReopenedAt     *time.Time
	ArchivedAt     *time.Time
	LastMessageID  *int64
	LastActivityAt time.Time
	MandateMode    string
	MandateHolder  *int64
	MandateSince   *time.Time
	MandateSession *int64
	RefersTo       *int64
	HumanQuote     string
	Goal           string
	GoalReviewedAt *time.Time
	GoalReviewedBy string
	Scope          string
	OwnerUserID    *int64
	TeamID         *int64
	TeamVisibility string
	Access         string
	CreatorAbsent  bool
}

// ThreadParticipant represents an agent (and optional session) participating in a thread.
type ThreadParticipant struct {
	ID          int64
	ThreadID    int64
	AgentID     int64
	SessionID   *int64
	Role        string
	JoinedAt    time.Time
	AddedBy     *int64
	ReadsFrom   int64
	AgentName   string
	AgentType   string
	MachineID   int64
	MachineName string
	SessionCode string
	SessionRole string
	OwnerUserID int64
}

// Handle returns the canonical address for this participant.
func (p ThreadParticipant) Handle() string {
	if p.AgentName == "" {
		return ""
	}
	if p.AgentType == "human" {
		return p.AgentName + "@agora"
	}
	if p.MachineName == "" {
		return p.AgentName
	}
	return p.AgentName + "@" + p.MachineName
}

// Ref returns the session-qualified address when a session code is bound.
func (p ThreadParticipant) Ref() string {
	h := p.Handle()
	if h != "" && p.SessionCode != "" {
		return h + "#" + p.SessionCode
	}
	return h
}

// DisplayRef returns the handle qualified with the session role when set,
// falling back to the session-qualified or base handle.
func (p ThreadParticipant) DisplayRef() string {
	h := p.Handle()
	if h == "" {
		return ""
	}
	if role := strings.TrimSpace(p.SessionRole); role != "" {
		return h + "#" + role
	}
	return p.Ref()
}

// ChooseSuccessor selects the participant who inherits the creator role when
// the current creator leaves a thread: the earliest-joined human participant if
// one remains, otherwise the earliest-joined remaining participant. Ties break
// by smallest agent ID, then smallest session ID (0 for an agent-level row).
func ChooseSuccessor(remaining []ThreadParticipant) (ThreadParticipant, bool) {
	if len(remaining) == 0 {
		return ThreadParticipant{}, false
	}
	pool := make([]ThreadParticipant, 0, len(remaining))
	for _, p := range remaining {
		if p.AgentType == "human" {
			pool = append(pool, p)
		}
	}
	if len(pool) == 0 {
		pool = remaining
	}
	best := pool[0]
	for _, cand := range pool[1:] {
		if participantBefore(cand, best) {
			best = cand
		}
	}
	return best, true
}

func participantBefore(a, b ThreadParticipant) bool {
	if !a.JoinedAt.Equal(b.JoinedAt) {
		return a.JoinedAt.Before(b.JoinedAt)
	}
	if a.AgentID != b.AgentID {
		return a.AgentID < b.AgentID
	}
	var aSess, bSess int64
	if a.SessionID != nil {
		aSess = *a.SessionID
	}
	if b.SessionID != nil {
		bSess = *b.SessionID
	}
	return aSess < bSess
}

// ThreadDetail combines a Thread with its participants and resolved creator handle.
type ThreadDetail struct {
	Thread
	Participants    []ThreadParticipant
	CreatedByHandle string
	ClosedByHandle  string
}

// ThreadFilter constrains thread listing queries with multi-tenant scope.
type ThreadFilter struct {
	OwnerUserID          int64
	TeamIDs              []int64
	AgentID              int64
	ParticipantSessionID int64
	ParticipantOnly      bool
	State                string
	Limit                int
	AfterID              int64
	BeforeID             int64
	PlatformAdmin        bool
}

// MessageFile describes one attachment carried by a message.
type MessageFile struct {
	ID          int64
	Name        string
	ContentType string
	SizeBytes   int64
	Archived    bool
}

// Message represents a message, request, or system event in a thread.
type Message struct {
	ID                   int64
	ThreadID             int64
	OwnerUserID          *int64
	TeamID               *int64
	Kind                 string
	AuthorAgent          *int64
	AuthorSession        *int64
	AuthorName           string
	AuthorDisplayName    string
	AuthorMachine        string
	AuthorCode           string
	CausedByAgent        *int64
	CausedBySession      *int64
	Content              string
	Summary              string
	ReplyTo              *int64
	ReplyToDefaulted     bool
	Event                string
	EventData            []byte
	Display              string
	Options              []byte
	Recommended          *int
	Carrier              bool
	CreatedAt            time.Time
	DeletedAt            *time.Time
	DeletedBy            string
	DeletedReason        string
	ArchivedAt           *time.Time
	ArchivedBy           string
	WithdrawnAt          *time.Time
	WithdrawnReason      string
	RequestStatuses      []RequestStatus
	Reactions            []Reaction
	Files                []MessageFile
	Reminders            []ConductReminder
	RecipientsStatus     []RecipientStatus
	PendingDelivery      []string
	PendingDeliveryTotal int
	// UnwokenNote: whom an agent message left asleep (see UnwokenNotice).
	UnwokenNote string
	// ForAgent, ForSession and ViewingDoc are write-only addressing fields of a
	// human interface post: set at creation, never scanned back by GetMessage or
	// the message lists.
	ForAgent   *int64
	ForSession *int64
	ViewingDoc *int64
}

// SessionLiveness holds the live delivery state of a session used for
// blind-write enforcement and read-receipt acknowledgement decisions.
type SessionLiveness struct {
	WakeMode        string
	StartedAt       time.Time
	EndedAt         *time.Time
	InboxMsgCursor  int64
	Deliverer       string
	DelivererAt     *time.Time
	DeliveryBlocked string
	WaitingUntil    *time.Time
	LastPulseAt     *time.Time
}

const sessionListeningWindow = 90 * time.Second

// IsPushDelivered reports whether an active deliverer is currently serving this
// session in push mode at the given timestamp.
func (l SessionLiveness) IsPushDelivered(now time.Time) bool {
	if l.EndedAt != nil || strings.TrimSpace(l.DeliveryBlocked) != "" {
		return false
	}
	if l.WakeMode != "push" {
		return false
	}
	if l.WaitingUntil != nil && l.WaitingUntil.After(now) {
		return true
	}
	cutoff := now.Add(-sessionListeningWindow)
	if l.LastPulseAt != nil && !l.LastPulseAt.Before(cutoff) {
		return true
	}
	if l.Deliverer == "connector" && l.DelivererAt != nil && !l.DelivererAt.Before(cutoff) {
		return true
	}
	return false
}

// UnreceivedMessage summarizes a thread message that has not yet reached a session.
type UnreceivedMessage struct {
	ID                int64
	Kind              string
	Content           string
	AuthorAgentID     int64
	AuthorOwnerUserID int64
	AuthorName        string
	AuthorPublicName  string
	AuthorType        string
	AuthorMachine     string
}

// FormatLine formats an unreceived message as a compact single-line summary.
func (u UnreceivedMessage) FormatLine() string {
	return u.FormatLineForViewer(0)
}

// FormatLineForViewer formats an unreceived message as a compact single-line
// summary, masking foreign non-human authors with their public name so raw
// folder names and machine names never leak in 409 not_received or pending_delivery.
func (u UnreceivedMessage) FormatLineForViewer(viewerUserID int64) string {
	text := strings.Join(strings.Fields(u.Content), " ")
	const maxChars = 80
	runes := []rune(text)
	if len(runes) > maxChars {
		text = strings.TrimRight(string(runes[:maxChars]), " ") + "…"
	}
	kindSuffix := ""
	if u.Kind == MessageKindRequest {
		kindSuffix = " (request)"
	}
	isForeign := viewerUserID > 0 && u.AuthorOwnerUserID > 0 && u.AuthorOwnerUserID != viewerUserID
	isHuman := strings.EqualFold(u.AuthorType, "human") || strings.EqualFold(u.AuthorType, "humain")
	isGuest := strings.EqualFold(u.AuthorType, "guest") || strings.EqualFold(u.AuthorType, "gateway") || strings.EqualFold(u.AuthorMachine, "gateway")
	who := u.AuthorName
	if isForeign && !isHuman && !isGuest {
		if pub := strings.TrimSpace(u.AuthorPublicName); pub != "" {
			who = pub
		} else {
			who = ResolvePublicAgentName(PublicAgentNameInput{AgentType: u.AuthorType}).Name
		}
	} else if isHuman {
		who = u.AuthorName + "@agora"
	} else if u.AuthorMachine != "" {
		who = u.AuthorName + "@" + u.AuthorMachine
	}
	return fmt.Sprintf("#%d %s%s: %s", u.ID, who, kindSuffix, text)
}

// RecipientTarget identifies an agent (and optional session) whose reachability
// state should be computed on message write.
type RecipientTarget struct {
	AgentID   int64
	SessionID *int64
}

// AuthorHandle returns the canonical author handle, or empty for system messages.
func (m Message) AuthorHandle() string {
	if m.AuthorName == "" {
		return ""
	}
	if m.AuthorMachine == "" {
		return m.AuthorName
	}
	return m.AuthorName + "@" + m.AuthorMachine
}

// MessageFilter constrains thread message pagination queries.
type MessageFilter struct {
	ThreadID      int64
	ReadsFrom     int64
	IncludeHidden bool
	Limit         int
	AfterID       int64
	BeforeID      int64
}

// MyRequestFilter constrains caller-scoped request listing queries.
type MyRequestFilter struct {
	AgentID       int64
	SessionID     *int64
	OwnerUserID   int64
	TeamIDs       []int64
	PlatformAdmin bool
	State         string
	Limit         int
	AfterID       int64
	BeforeID      int64
}

// MyRequestItem pairs a request message with its parent thread reference metadata.
type MyRequestItem struct {
	Message       Message
	ThreadSubject string
	ThreadType    string
}

// RequestStatus tracks one recipient's progress on a request message.
type RequestStatus struct {
	ID              int64
	MessageID       int64
	AgentID         int64
	SessionID       *int64
	AgentName       string
	MachineName     string
	SessionCode     string
	ReceivedAt      *time.Time
	ReceivedMode    string
	ReceivedSession *int64
	StartedAt       *time.Time
	ETAMinutes      *int
	DoneAt          *time.Time
	Result          string
}

// State derives the canonical request state from durable timestamps.
func (rs RequestStatus) State() string {
	if rs.DoneAt != nil {
		return RequestStateDone
	}
	if rs.StartedAt != nil {
		return RequestStateInProgress
	}
	return RequestStatePending
}

// RecipientHandle returns the canonical handle for the request recipient.
func (rs RequestStatus) RecipientHandle() string {
	if rs.AgentName == "" {
		return ""
	}
	if rs.MachineName == "" {
		return rs.AgentName
	}
	return rs.AgentName + "@" + rs.MachineName
}

var wakeupClockRE = regexp.MustCompile(`^(\d{1,2})\s*(?::\s*(\d{2})|[hH]\s*(\d{2})?)$`)

// TruncateRunes truncates s to at most maxRunes Unicode code points without
// splitting multi-byte UTF-8 sequences.
func TruncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	return string([]rune(s)[:maxRunes])
}

// ClampPageLimit normalizes pagination limits into the shared API v3 bounds.
func ClampPageLimit(limit int) int {
	if limit <= 0 {
		return apiv3.PageLimitDefault
	}
	if limit < apiv3.PageLimitMin {
		return apiv3.PageLimitMin
	}
	if limit > apiv3.PageLimitMax {
		return apiv3.PageLimitMax
	}
	return limit
}
