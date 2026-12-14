package domain

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"agora/shared/apiv3"
)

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

const (
	maxThreadGoalLen     = 300
	maxReactionEmojiLen  = 16
	maxWakeupBodyLen     = 200000
	minWakeupIntervalSec = 60
	maxWakeupTimes       = 10000
)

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

// Reaction represents an emoji reaction placed by a session or human user on a message.
type Reaction struct {
	ID          int64
	MessageID   int64
	ThreadID    int64
	UserID      *int64
	AgentID     int64
	SessionID   *int64
	AgentName   string
	MachineName string
	SessionCode string
	Emoji       string
	CreatedAt   time.Time
}

// ActorHandle returns the canonical handle of the reacting actor.
func (r Reaction) ActorHandle() string {
	if r.AgentName == "" {
		return ""
	}
	if r.MachineName == "" {
		return r.AgentName
	}
	return r.AgentName + "@" + r.MachineName
}

// ReactionWho identifies a single reactor for UI tooltips.
type ReactionWho struct {
	Name string
	Me   bool
}

// ReactionGroup aggregates reactions by emoji for API responses.
type ReactionGroup struct {
	Emoji  string
	Count  int
	Actors []string
	Who    []ReactionWho
	Mine   bool
}

// Wakeup represents a scheduled thread reminder persisted in PostgreSQL.
type Wakeup struct {
	ID                 int64
	ThreadID           int64
	Number             int
	Body               string
	FirstFireAt        time.Time
	IntervalSeconds    *int
	Days               string
	EndsAt             time.Time
	NextFireAt         *time.Time
	FireCount          int
	LastFiredAt        *time.Time
	LastMessageID      *int64
	LastDeliveredCount *int
	SetByAgent         int64
	SetBySession       *int64
	SetByName          string
	SetByMachine       string
	SetAt              time.Time
	State              string
	EndReason          string
	FinishedAt         *time.Time
}

// SetByHandle returns the canonical handle of the agent that scheduled this wakeup.
func (w Wakeup) SetByHandle() string {
	if w.SetByName == "" {
		return ""
	}
	if w.SetByMachine == "" {
		return w.SetByName
	}
	return w.SetByName + "@" + w.SetByMachine
}

// Decision records a governance event or conclusion attached to a thread.
type Decision struct {
	ID          int64
	ThreadID    int64
	Kind        string
	Text        string
	SaidByHuman bool
	AuthorAgent *int64
	SessionID   *int64
	MessageID   *int64
	CreatedAt   time.Time
}

// Breadcrumb is an out-of-band notification delivered to an agent or session.
type Breadcrumb struct {
	ID        int64
	ToAgent   int64
	ThreadID  *int64
	Kind      string
	Line      string
	FromAgent *int64
	CreatedAt time.Time
	ToSession *int64
}

// ThreadReceipt records the highest message ID read by a session in a thread.
type ThreadReceipt struct {
	SessionID    int64
	ThreadID     int64
	ReceivedUpto int64
	ReceivedAt   time.Time
	Mode         string
}

// AgentTarget is a parsed participant or recipient reference such as
// "agent@machine#code", "agent@machine", or "#code".
type AgentTarget struct {
	Raw         string
	AgentName   string
	MachineName string
	SessionCode string
}

// ValidateThreadSubject checks that a thread subject satisfies schema and API bounds.
func ValidateThreadSubject(raw string) (string, *Refusal) {
	subject := strings.TrimSpace(raw)
	n := utf8.RuneCountInString(subject)
	if n < apiv3.SubjectMinLen || n > apiv3.SubjectMaxLen {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Subject must be between %d and %d characters.", apiv3.SubjectMinLen, apiv3.SubjectMaxLen),
			fmt.Sprintf("Provide a subject between %d and %d characters.", apiv3.SubjectMinLen, apiv3.SubjectMaxLen),
			apiv3.FieldProblem{Name: "subject", Problem: fmt.Sprintf("must be between %d and %d characters", apiv3.SubjectMinLen, apiv3.SubjectMaxLen)},
		)
	}
	return subject, nil
}

// ValidateThreadGoal checks an optional thread goal against database bounds.
func ValidateThreadGoal(raw string) (string, *Refusal) {
	goal := strings.TrimSpace(raw)
	if goal == "" {
		return "", nil
	}
	if utf8.RuneCountInString(goal) > maxThreadGoalLen {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Goal must be at most %d characters.", maxThreadGoalLen),
			fmt.Sprintf("Shorten the goal to %d characters or fewer.", maxThreadGoalLen),
			apiv3.FieldProblem{Name: "goal", Problem: fmt.Sprintf("must be at most %d characters", maxThreadGoalLen)},
		)
	}
	return goal, nil
}

// ValidateThreadAccess validates the optional thread access mode.
func ValidateThreadAccess(raw string) (string, *Refusal) {
	access := strings.ToLower(strings.TrimSpace(raw))
	if access == "" {
		return ThreadAccessFree, nil
	}
	if access != ThreadAccessInvitation && access != ThreadAccessFree {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Thread access must be 'invitation' or 'free'.",
			"Use 'invitation' or 'free' for the access field.",
			apiv3.FieldProblem{Name: "access", Problem: "must be 'invitation' or 'free'"},
		)
	}
	return access, nil
}

// ResolveInitialThreadAccess resolves the initial access mode for a newly
// created thread according to its scope: personal defaults to "free", team
// defaults to "invitation" and forbids "free".
func ResolveInitialThreadAccess(raw, scope string) (string, *Refusal) {
	access := strings.ToLower(strings.TrimSpace(raw))
	if access != "" && access != ThreadAccessInvitation && access != ThreadAccessFree {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Thread access must be 'invitation' or 'free'.",
			"Use 'invitation' or 'free' for the access field.",
			apiv3.FieldProblem{Name: "access", Problem: "must be 'invitation' or 'free'"},
		)
	}
	if scope != ThreadScopePersonal {
		if access == ThreadAccessFree {
			return "", Conflict(
				apiv3.CodeTeamAccess,
				"A team thread is never open-access: entry is only via an availability or an invitation.",
				"Leave the thread on 'invitation'.",
			)
		}
		return ThreadAccessInvitation, nil
	}
	if access == "" {
		return ThreadAccessFree, nil
	}
	return access, nil
}

// ValidateMessageContent checks that a message body is non-empty and within limits.
func ValidateMessageContent(raw string) (string, *Refusal) {
	content := strings.TrimSpace(raw)
	n := utf8.RuneCountInString(content)
	if n < apiv3.MessageMinLen || n > apiv3.MessageMaxLen {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Message content must be between %d and %d characters.", apiv3.MessageMinLen, apiv3.MessageMaxLen),
			fmt.Sprintf("Provide message content between %d and %d characters.", apiv3.MessageMinLen, apiv3.MessageMaxLen),
			apiv3.FieldProblem{Name: "content", Problem: fmt.Sprintf("must be between %d and %d characters", apiv3.MessageMinLen, apiv3.MessageMaxLen)},
		)
	}
	return content, nil
}

// ValidateMessageSummary checks an optional message summary.
func ValidateMessageSummary(raw string) (string, *Refusal) {
	summary := strings.TrimSpace(raw)
	if summary == "" {
		return "", nil
	}
	if utf8.RuneCountInString(summary) > apiv3.SummaryMaxLen {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Summary must be at most %d characters.", apiv3.SummaryMaxLen),
			fmt.Sprintf("Shorten the summary to %d characters or fewer.", apiv3.SummaryMaxLen),
			apiv3.FieldProblem{Name: "summary", Problem: fmt.Sprintf("must be at most %d characters", apiv3.SummaryMaxLen)},
		)
	}
	return summary, nil
}

var reactionPalette = map[string]string{
	"👍":  "Agreed",
	"❤️": "Love it",
	"🎉":  "Well done",
	"👏":  "Bravo",
	"🙏":  "Thanks",
	"✅":  "Approved",
	"👀":  "Looking",
	"🤔":  "To think about",
	"🚀":  "Go ahead",
	"⚠️": "Warning",
	"😕":  "Not convinced",
	"👎":  "Disagree",
}

var reactionAliases = map[string]string{
	// Palette English keys.
	"agreed":         "👍",
	"love-it":        "❤️",
	"well-done":      "🎉",
	"bravo":          "👏",
	"thanks":         "🙏",
	"approved":       "✅",
	"looking":        "👀",
	"to-think-about": "🤔",
	"go-ahead":       "🚀",
	"warning":        "⚠️",
	"not-convinced":  "😕",
	"disagree":       "👎",
	// Common French and short aliases.
	"d-accord":      "👍",
	"j-adore":       "❤️",
	"bien-joue":     "🎉",
	"merci":         "🙏",
	"valide":        "✅",
	"je-regarde":    "👀",
	"a-reflechir":   "🤔",
	"vas-y":         "🚀",
	"attention":     "⚠️",
	"pas-convaincu": "😕",
	"pas-d-accord":  "👎",
	"mort-de-rire":  "😂",
	"mdr":           "😂",
	"plie-de-rire":  "🤣",
	"bisou":         "😘",
	"bisous":        "😘",
	"canon":         "🔥",
	"feu":           "🔥",
	"bluffant":      "🤯",
	"bonne-idee":    "💡",
	"100":           "💯",
}

const emojiVariationSelector = "\ufe0f"

func isBaseEmojiRune(r rune) bool {
	if (r >= 0x1F000 && r <= 0x1FAFF) ||
		(r >= 0x2600 && r <= 0x27BF) ||
		(r >= 0x2300 && r <= 0x23FF) ||
		(r >= 0x2B00 && r <= 0x2BFF) {
		return true
	}
	switch r {
	case 0x00A9, 0x00AE, 0x203C, 0x2049, 0x2122, 0x2139,
		0x2194, 0x2195, 0x2196, 0x2197, 0x2198, 0x2199,
		0x21A9, 0x21AA, 0x25AA, 0x25AB, 0x25B6, 0x25C0,
		0x25FB, 0x25FC, 0x25FD, 0x25FE, 0x2934, 0x2935,
		0x3030, 0x303D, 0x3297, 0x3299:
		return true
	}
	return false
}

func isEmojiModifierRune(r rune) bool {
	return r == 0xFE0E || r == 0xFE0F || r == 0x20E3 ||
		(r >= 0x1F3FB && r <= 0x1F3FF) ||
		(r >= 0xE0020 && r <= 0xE007F)
}

// IsSingleEmoji reports whether s is a single valid Unicode emoji grapheme
// (1 to 16 code points): simple emoji, variation selector, skin tone modifier,
// two-letter regional flag, keycap sequence, or ZWJ sequence. Plain text,
// spaces, and multiple adjacent emojis are rejected.
func IsSingleEmoji(s string) bool {
	runes := []rune(s)
	if len(runes) < 1 || len(runes) > maxReactionEmojiLen {
		return false
	}
	// Regional flag: exactly two consecutive Regional Indicator Symbols.
	if len(runes) == 2 &&
		runes[0] >= 0x1F1E6 && runes[0] <= 0x1F1FF &&
		runes[1] >= 0x1F1E6 && runes[1] <= 0x1F1FF {
		return true
	}
	// Keycap sequence (#️⃣, *️⃣, 0️⃣..9️⃣).
	if (len(runes) == 2 || len(runes) == 3) && runes[len(runes)-1] == 0x20E3 {
		first := runes[0]
		if first == '#' || first == '*' || (first >= '0' && first <= '9') {
			validTail := true
			for _, r := range runes[1:] {
				if r != 0xFE0F && r != 0x20E3 {
					validTail = false
					break
				}
			}
			if validTail {
				return true
			}
		}
	}
	waitBase := true
	seenBase := false
	for _, r := range runes {
		switch {
		case r == 0x200D: // Zero-Width Joiner connects two bases into one emoji.
			if waitBase || !seenBase {
				return false
			}
			waitBase = true
		case isEmojiModifierRune(r):
			if waitBase || !seenBase {
				return false
			}
		case isBaseEmojiRune(r):
			if !waitBase {
				return false
			}
			seenBase = true
			waitBase = false
		default:
			return false
		}
	}
	return seenBase && !waitBase
}

func normalizeReactionKey(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	prevDash := true
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		var mapped string
		switch r {
		case 'à', 'á', 'â', 'ã', 'ä', 'å':
			mapped = "a"
		case 'ç':
			mapped = "c"
		case 'è', 'é', 'ê', 'ë':
			mapped = "e"
		case 'ì', 'í', 'î', 'ï':
			mapped = "i"
		case 'ñ':
			mapped = "n"
		case 'ò', 'ó', 'ô', 'õ', 'ö':
			mapped = "o"
		case 'ù', 'ú', 'û', 'ü':
			mapped = "u"
		case 'ý', 'ÿ':
			mapped = "y"
		case 'œ':
			mapped = "oe"
		case 'æ':
			mapped = "ae"
		default:
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
				b.WriteRune(r)
				prevDash = false
				continue
			}
			if !prevDash {
				b.WriteByte('-')
				prevDash = true
			}
			continue
		}
		b.WriteString(mapped)
		prevDash = false
	}
	return strings.Trim(b.String(), "-")
}

// ResolveReaction resolves a raw reaction input (direct emoji, bare heart or
// warning sign without variation selector, or label shortcut) into a canonical
// single Unicode emoji.
func ResolveReaction(raw string) (string, bool) {
	t := strings.TrimSpace(raw)
	if t == "" {
		return "", false
	}
	if _, ok := reactionPalette[t]; ok {
		return t, true
	}
	if _, ok := reactionPalette[t+emojiVariationSelector]; ok {
		return t + emojiVariationSelector, true
	}
	if t != "❤" && t != "⚠" && IsSingleEmoji(t) {
		return t, true
	}
	key := normalizeReactionKey(t)
	if emoji, ok := reactionAliases[key]; ok {
		return emoji, true
	}
	return "", false
}

// ValidateEmoji resolves label shortcuts and verifies that the reaction is a
// single valid Unicode emoji within schema bounds.
func ValidateEmoji(raw string) (string, *Refusal) {
	emoji, ok := ResolveReaction(raw)
	if !ok {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Invalid reaction %q: expected a single Unicode emoji or known label shortcut.", strings.TrimSpace(raw)),
			"Provide a single Unicode emoji (for example 👍, 🙏, 🔥) or a label shortcut (for example agreed, bravo, merci).",
			apiv3.FieldProblem{Name: "emoji", Problem: "must be a single Unicode emoji or known label shortcut"},
		)
	}
	return emoji, nil
}

// ValidateRequestTransition validates a state transition on a recipient's request status.
// Allowed transitions:
//   - pending -> in_progress
//   - pending -> done (with non-empty result)
//   - in_progress -> in_progress (updates ETA)
//   - in_progress -> done (with non-empty result)
//   - done -> anything is rejected with CodeAlreadyDone (409).
func ValidateRequestTransition(current RequestStatus, targetState, result string, etaMinutes *int) (string, string, *Refusal) {
	state := strings.ToLower(strings.TrimSpace(targetState))
	if state != RequestStateInProgress && state != RequestStateDone {
		return "", "", InvalidInput(
			apiv3.CodeInvalidField,
			"Request status state must be 'in_progress' or 'done'.",
			"Set state to 'in_progress' or 'done'.",
			apiv3.FieldProblem{Name: "state", Problem: "must be 'in_progress' or 'done'"},
		)
	}
	if current.DoneAt != nil {
		return "", "", Conflict(
			apiv3.CodeAlreadyDone,
			"This request is already marked as done.",
			"No further status updates are allowed once a request is done.",
		)
	}
	if etaMinutes != nil && *etaMinutes <= 0 {
		return "", "", InvalidInput(
			apiv3.CodeInvalidField,
			"ETA must be a positive number of minutes.",
			"Provide a positive integer for eta_minutes or omit it.",
			apiv3.FieldProblem{Name: "eta_minutes", Problem: "must be greater than 0"},
		)
	}
	cleanResult := strings.TrimSpace(result)
	if state == RequestStateDone {
		if cleanResult == "" {
			return "", "", InvalidInput(
				apiv3.CodeInvalidField,
				"A non-empty result is required when marking a request done.",
				"Provide a concise one-line result describing the outcome.",
				apiv3.FieldProblem{Name: "result", Problem: "is required when state is 'done'"},
			)
		}
		if utf8.RuneCountInString(cleanResult) > apiv3.LineMaxLen {
			return "", "", InvalidInput(
				apiv3.CodeLineTooLong,
				fmt.Sprintf("Result must be at most %d characters.", apiv3.LineMaxLen),
				fmt.Sprintf("Shorten the result to %d characters or fewer.", apiv3.LineMaxLen),
				apiv3.FieldProblem{Name: "result", Problem: fmt.Sprintf("must be at most %d characters", apiv3.LineMaxLen)},
			)
		}
	}
	return state, cleanResult, nil
}

// ValidateThreadClose enforces thread close invariants and pre-flight confirmation
// when open requests remain.
func ValidateThreadClose(thread Thread, conclusion string, confirm bool, pendingRequests int) (string, *Refusal) {
	if thread.State == ThreadStateArchived {
		return "", Conflict(
			apiv3.CodeThreadArchived,
			"This thread is archived and cannot be closed.",
			"Archived threads are read-only.",
		)
	}
	if thread.State == ThreadStateClosed {
		return "", Conflict(
			apiv3.CodeAlreadyClosed,
			"This thread is already closed.",
			"No action is needed; reopen the thread if work must continue.",
		)
	}
	clean := strings.TrimSpace(conclusion)
	if clean == "" {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"A conclusion is required to close a thread.",
			"Provide a concise conclusion summarizing the outcome.",
			apiv3.FieldProblem{Name: "conclusion", Problem: "is required"},
		)
	}
	if utf8.RuneCountInString(clean) > apiv3.LineMaxLen {
		return "", InvalidInput(
			apiv3.CodeLineTooLong,
			fmt.Sprintf("Conclusion must be at most %d characters.", apiv3.LineMaxLen),
			fmt.Sprintf("Shorten the conclusion to %d characters or fewer.", apiv3.LineMaxLen),
			apiv3.FieldProblem{Name: "conclusion", Problem: fmt.Sprintf("must be at most %d characters", apiv3.LineMaxLen)},
		)
	}
	if pendingRequests > 0 && !confirm {
		return "", PreFlightRequired(
			apiv3.CodePendingRequests,
			fmt.Sprintf("This thread still has %d open request(s).", pendingRequests),
			"Resolve the open requests first or retry with confirm=true.",
		)
	}
	return clean, nil
}

// ValidateThreadReopen enforces thread reopen invariants.
func ValidateThreadReopen(thread Thread, reason string) (string, *Refusal) {
	if thread.State == ThreadStateArchived {
		return "", Conflict(
			apiv3.CodeThreadArchived,
			"This thread is archived and cannot be reopened.",
			"Open a new thread referring to this one instead.",
		)
	}
	if thread.State == ThreadStateOpen {
		return "", Conflict(
			apiv3.CodeAlreadyOpen,
			"This thread is already open.",
			"You can post messages directly in this thread.",
		)
	}
	clean := strings.TrimSpace(reason)
	if utf8.RuneCountInString(clean) > apiv3.LineMaxLen {
		return "", InvalidInput(
			apiv3.CodeLineTooLong,
			fmt.Sprintf("Reopen reason must be at most %d characters.", apiv3.LineMaxLen),
			fmt.Sprintf("Shorten the reason to %d characters or fewer.", apiv3.LineMaxLen),
			apiv3.FieldProblem{Name: "reason", Problem: fmt.Sprintf("must be at most %d characters", apiv3.LineMaxLen)},
		)
	}
	return clean, nil
}

// RefuseLostThreadTransition returns the 409 refusal for a guarded thread
// state transition whose UPDATE matched no row because another writer changed
// the state after it was validated: current is the state re-read from storage
// once the update missed, target the state the transition tried to apply. The
// refusals mirror the pre-flight validators so a transition lost to a
// concurrent writer surfaces the same why and what_to_do instead of silently
// overwriting the newer state.
func RefuseLostThreadTransition(current, target string) *Refusal {
	switch target {
	case ThreadStateClosed: // a close that no longer applies
		if current == ThreadStateClosed {
			return Conflict(
				apiv3.CodeAlreadyClosed,
				"This thread is already closed.",
				"No action is needed; reopen the thread if work must continue.",
			)
		}
		return Conflict(
			apiv3.CodeThreadArchived,
			"This thread is archived and cannot be closed.",
			"Archived threads are read-only.",
		)
	case ThreadStateOpen: // a reopen that no longer applies
		if current == ThreadStateOpen {
			return Conflict(
				apiv3.CodeAlreadyOpen,
				"This thread is already open.",
				"You can post messages directly in this thread.",
			)
		}
		return Conflict(
			apiv3.CodeThreadArchived,
			"This thread is archived and cannot be reopened.",
			"Open a new thread referring to this one instead.",
		)
	default:
		return Conflict(
			apiv3.CodeThreadClosed,
			"This thread's state changed while it was being updated.",
			"Reload the thread and retry.",
		)
	}
}

// validateSessionCodeSuffix returns a refusal when the text after '#' is not a
// 5-character session code. Purely numeric suffixes (thread or message numbers)
// get a dedicated explanation.
func validateSessionCodeSuffix(code, example string) *Refusal {
	if len(code) == 5 {
		return nil
	}
	numeric := code != ""
	for _, c := range code {
		if c < '0' || c > '9' {
			numeric = false
			break
		}
	}
	if numeric {
		return InvalidInput(
			apiv3.CodeUnreadableAddress,
			fmt.Sprintf("#%s is a number, not a session code.", code),
			"Address a session with its 5-character #<code> as shown by `odea pulse`, for example "+example+".",
		)
	}
	return InvalidInput(
		apiv3.CodeUnreadableAddress,
		"Session code must be 5 characters after '#'.",
		"Use "+example+" with a valid 5-character session code from `odea pulse`.",
	)
}

// ParseAgentTarget parses a participant or recipient reference.
// Accepted forms:
//   - "agent@machine#code"
//   - "agent@machine"
//   - "#code"
func ParseAgentTarget(raw string) (AgentTarget, *Refusal) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return AgentTarget{}, InvalidInput(
			apiv3.CodeUnreadableAddress,
			"Agent reference cannot be empty.",
			"Provide an address in the form agent@machine or agent@machine#code.",
		)
	}
	out := AgentTarget{Raw: s}
	if strings.HasPrefix(s, "#") {
		code := strings.TrimSpace(s[1:])
		if ref := validateSessionCodeSuffix(code, "#<code>"); ref != nil {
			return AgentTarget{}, ref
		}
		out.SessionCode = strings.ToLower(code)
		return out, nil
	}

	addr := s
	if hash := strings.IndexByte(s, '#'); hash >= 0 {
		addr = strings.TrimSpace(s[:hash])
		code := strings.TrimSpace(s[hash+1:])
		if ref := validateSessionCodeSuffix(code, "agent@machine#<code>"); ref != nil {
			return AgentTarget{}, ref
		}
		out.SessionCode = strings.ToLower(code)
	}

	at := strings.IndexByte(addr, '@')
	if at <= 0 || at == len(addr)-1 {
		return AgentTarget{}, InvalidInput(
			apiv3.CodeUnreadableAddress,
			fmt.Sprintf("Invalid agent address %q.", raw),
			"Provide an address in the form agent@machine or agent@machine#code.",
		)
	}
	out.AgentName = strings.TrimSpace(addr[:at])
	out.MachineName = strings.TrimSpace(addr[at+1:])
	if out.AgentName == "" || out.MachineName == "" {
		return AgentTarget{}, InvalidInput(
			apiv3.CodeUnreadableAddress,
			fmt.Sprintf("Invalid agent address %q.", raw),
			"Provide an address in the form agent@machine or agent@machine#code.",
		)
	}
	return out, nil
}

// ValidateWakeupBody checks that a wakeup reminder body satisfies schema bounds.
func ValidateWakeupBody(raw string) (string, *Refusal) {
	body := strings.TrimSpace(raw)
	n := utf8.RuneCountInString(body)
	if n < 1 || n > maxWakeupBodyLen {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Wakeup body must be between 1 and %d characters.", maxWakeupBodyLen),
			"Provide a non-empty reminder body.",
			apiv3.FieldProblem{Name: "body", Problem: fmt.Sprintf("must be between 1 and %d characters", maxWakeupBodyLen)},
		)
	}
	return body, nil
}

// WakeupScheduleSpec holds all supported wakeup scheduling inputs from both
// the CLI and the web UI (relative delay, wall-clock time-of-day, timestamp,
// weekday recurrence, interval recurrence, end timestamp/duration, or count).
type WakeupScheduleSpec struct {
	In            string
	To            string
	At            string
	Every         string
	EveryInterval string
	Until         string
	Times         *int
	// Location is the zone of the times of day, dates and weekdays above (nil: UTC).
	Location *time.Location
}

// WakeupScheduleResult holds the resolved wakeup schedule ready for storage or preview.
type WakeupScheduleResult struct {
	FirstFireAt     time.Time
	IntervalSeconds *int
	Days            string
	EndsAt          time.Time
	Count           int
}

// ParseWakeupSchedule computes the first fire time, optional recurring interval,
// and end time for a wakeup relative to now.
func ParseWakeupSchedule(inRaw, atRaw, everyIntervalRaw, untilRaw string, now time.Time) (time.Time, *int, time.Time, *Refusal) {
	res, ref := ParseWakeupScheduleSpec(WakeupScheduleSpec{
		In:            inRaw,
		At:            atRaw,
		EveryInterval: everyIntervalRaw,
		Until:         untilRaw,
	}, now)
	if ref != nil {
		return time.Time{}, nil, time.Time{}, ref
	}
	return res.FirstFireAt, res.IntervalSeconds, res.EndsAt, nil
}

// ParseWakeupScheduleSpec resolves a full wakeup schedule including time-of-day
// (`to`), weekday recurrence (`every`), and occurrence counts (`times`).
func ParseWakeupScheduleSpec(spec WakeupScheduleSpec, now time.Time) (WakeupScheduleResult, *Refusal) {
	inStr := strings.TrimSpace(spec.In)
	toStr := strings.TrimSpace(spec.To)
	atStr := strings.TrimSpace(spec.At)
	everyStr := strings.TrimSpace(spec.Every)
	everyIntervalStr := strings.TrimSpace(spec.EveryInterval)
	untilStr := strings.TrimSpace(spec.Until)

	loc := LocationOrUTC(spec.Location)
	nowUTC := now.UTC()
	nowLocal := nowUTC.In(loc)

	var (
		daysCSV     string
		allowedDays map[int]bool
	)
	if everyStr != "" {
		if everyIntervalStr != "" {
			return WakeupScheduleResult{}, InvalidInput(
				apiv3.CodeInvalidField,
				"Specify either 'every' (weekdays) or 'every_interval' (duration), not both.",
				"Provide only one recurrence mode.",
			)
		}
		var ref *Refusal
		daysCSV, allowedDays, ref = parseWakeupWeekdays(everyStr)
		if ref != nil {
			return WakeupScheduleResult{}, ref
		}
	}

	firstCount := 0
	if inStr != "" {
		firstCount++
	}
	if toStr != "" {
		firstCount++
	}
	if atStr != "" {
		firstCount++
	}
	if firstCount == 0 {
		return WakeupScheduleResult{}, InvalidInput(
			apiv3.CodeInvalidField,
			"Wakeup requires one of 'in' (relative delay), 'to' (time of day), or 'at' (timestamp).",
			"Provide 'in' (for example '30m'), 'to' (for example '09:00'), or 'at' (RFC3339 or 'YYYY-MM-DD HH:MM').",
			apiv3.FieldProblem{Name: "in", Problem: "is required when 'to' and 'at' are omitted"},
		)
	}
	if firstCount > 1 {
		return WakeupScheduleResult{}, InvalidInput(
			apiv3.CodeInvalidField,
			"Specify only one of 'in', 'to', or 'at'.",
			"Provide a single first due time.",
		)
	}
	if daysCSV != "" && toStr == "" && atStr == "" {
		return WakeupScheduleResult{}, InvalidInput(
			apiv3.CodeInvalidField,
			"Weekday recurrence ('every') requires a time of day ('to').",
			"Provide 'to' such as '09:00' alongside 'every'.",
			apiv3.FieldProblem{Name: "to", Problem: "is required when 'every' is set"},
		)
	}

	var firstFire time.Time
	switch {
	case inStr != "":
		dur, err := parseFlexibleDuration(inStr)
		if err != nil || int(dur.Seconds()) < minWakeupIntervalSec {
			return WakeupScheduleResult{}, InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("Invalid relative delay %q (minimum %ds).", inStr, minWakeupIntervalSec),
				"Use a positive duration of at least 1 minute such as '30m', '1h30', '2h', '1d', '2w', '6mo', or '2y'.",
				apiv3.FieldProblem{Name: "in", Problem: "must be a valid duration of at least 60s"},
			)
		}
		firstFire = nowUTC.Add(dur)
	case toStr != "":
		hour, minute, ok := parseClockHHMM(toStr)
		if !ok {
			return WakeupScheduleResult{}, InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("Invalid time of day %q.", toStr),
				"Use 24-hour HH:MM format such as '09:00' or '14:30'.",
				apiv3.FieldProblem{Name: "to", Problem: "must be HH:MM"},
			)
		}
		cand := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), hour, minute, 0, 0, loc)
		if !cand.After(nowLocal) {
			cand = cand.AddDate(0, 0, 1)
		}
		if len(allowedDays) > 0 {
			for i := 0; i < 7; i++ {
				if allowedDays[isoWeekday(cand.Weekday())] {
					break
				}
				cand = cand.AddDate(0, 0, 1)
			}
		}
		firstFire = cand.UTC()
	default:
		parsed, ok := parseWakeupAtTimestamp(atStr, loc, nowLocal)
		if !ok {
			return WakeupScheduleResult{}, InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("Invalid timestamp %q.", atStr),
				"Use an RFC3339 timestamp or 'YYYY-MM-DD HH:MM'.",
				apiv3.FieldProblem{Name: "at", Problem: "must be a valid timestamp"},
			)
		}
		firstFire = parsed.UTC()
	}

	var intervalSec *int
	if everyIntervalStr != "" {
		dur, err := parseFlexibleDuration(everyIntervalStr)
		if err != nil || int(dur.Seconds()) < minWakeupIntervalSec {
			return WakeupScheduleResult{}, InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("Recurring interval must be at least %d seconds.", minWakeupIntervalSec),
				"Provide a duration of at least '1m' for every_interval.",
				apiv3.FieldProblem{Name: "every_interval", Problem: "must be at least 60s"},
			)
		}
		sec := int(dur.Seconds())
		intervalSec = &sec
	}

	recurring := intervalSec != nil || daysCSV != ""
	if untilStr != "" && spec.Times != nil {
		return WakeupScheduleResult{}, InvalidInput(
			apiv3.CodeInvalidField,
			"Specify either 'until' or 'times', not both.",
			"Provide only one end condition for a recurring wakeup.",
		)
	}

	endsAt := firstFire
	count := 1

	switch {
	case spec.Times != nil:
		timesVal := *spec.Times
		if timesVal < 1 || timesVal > maxWakeupTimes {
			return WakeupScheduleResult{}, InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("Occurrence count 'times' must be between 1 and %d.", maxWakeupTimes),
				"Provide a valid positive integer for 'times'.",
				apiv3.FieldProblem{Name: "times", Problem: fmt.Sprintf("must be between 1 and %d", maxWakeupTimes)},
			)
		}
		if !recurring && timesVal > 1 {
			return WakeupScheduleResult{}, InvalidInput(
				apiv3.CodeInvalidField,
				"A repetition ('every' or 'every_interval') is required when 'times' > 1.",
				"Specify 'every' or 'every_interval' alongside 'times'.",
				apiv3.FieldProblem{Name: "times", Problem: "requires a recurrence"},
			)
		}
		count = timesVal
		if intervalSec != nil {
			endsAt = firstFire.Add(time.Duration(timesVal-1) * time.Duration(*intervalSec) * time.Second)
		} else if len(allowedDays) > 0 {
			cur := firstFire.In(loc)
			seen := 1
			for seen < timesVal {
				cur = cur.AddDate(0, 0, 1)
				if allowedDays[isoWeekday(cur.Weekday())] {
					seen++
				}
			}
			endsAt = cur.UTC()
		}
	case untilStr != "":
		parsedEnd, ok := parseWakeupUntil(untilStr, loc, nowLocal, nowUTC)
		if !ok {
			return WakeupScheduleResult{}, InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("Invalid 'until' value %q.", untilStr),
				"Provide an RFC3339 timestamp, date ('YYYY-MM-DD'), time ('HH:MM'), or positive duration for 'until'.",
				apiv3.FieldProblem{Name: "until", Problem: "must be a valid timestamp, date, or positive duration"},
			)
		}
		endsAt = parsedEnd.UTC()
		if endsAt.Before(firstFire) {
			return WakeupScheduleResult{}, InvalidInput(
				apiv3.CodeInvalidField,
				"Wakeup end time cannot be earlier than the first fire time.",
				"Set 'until' to a time at or after the first fire time.",
				apiv3.FieldProblem{Name: "until", Problem: "must be >= first_fire_at"},
			)
		}
		if intervalSec != nil {
			count = int(endsAt.Sub(firstFire)/(time.Duration(*intervalSec)*time.Second)) + 1
		} else if len(allowedDays) > 0 {
			cur := firstFire.In(loc)
			c := 0
			for !cur.UTC().After(endsAt) && c < maxWakeupTimes {
				if allowedDays[isoWeekday(cur.Weekday())] {
					c++
				}
				cur = cur.AddDate(0, 0, 1)
			}
			if c > 0 {
				count = c
			}
		}
	default:
		if recurring {
			return WakeupScheduleResult{}, InvalidInput(
				apiv3.CodeInvalidField,
				"A recurring wakeup requires 'until' or 'times' to bound its schedule.",
				"Specify an end date/duration in 'until' or an occurrence count in 'times'.",
				apiv3.FieldProblem{Name: "until", Problem: "is required when recurring without 'times'"},
			)
		}
	}

	return WakeupScheduleResult{
		FirstFireAt:     firstFire,
		IntervalSeconds: intervalSec,
		Days:            daysCSV,
		EndsAt:          endsAt,
		Count:           count,
	}, nil
}

var wakeupClockRE = regexp.MustCompile(`^(\d{1,2})\s*(?::\s*(\d{2})|[hH]\s*(\d{2})?)$`)

func parseClockHHMM(raw string) (int, int, bool) {
	m := wakeupClockRE.FindStringSubmatch(strings.TrimSpace(raw))
	if m == nil {
		return 0, 0, false
	}
	h, err1 := strconv.Atoi(m[1])
	if err1 != nil || h < 0 || h > 23 {
		return 0, 0, false
	}
	minStr := m[2]
	if minStr == "" {
		minStr = m[3]
	}
	mi := 0
	if minStr != "" {
		var err2 error
		mi, err2 = strconv.Atoi(minStr)
		if err2 != nil || mi < 0 || mi > 59 {
			return 0, 0, false
		}
	}
	return h, mi, true
}

func parseWakeupAtTimestamp(raw string, loc *time.Location, nowLocal time.Time) (time.Time, bool) {
	if ts, err := time.Parse(time.RFC3339, raw); err == nil {
		return ts.UTC(), true
	}
	for _, layout := range []string{"2006-01-02 15:04", "2006-01-02T15:04", "2006-01-02 15:04:05"} {
		if ts, err := time.ParseInLocation(layout, raw, loc); err == nil {
			return ts.UTC(), true
		}
	}
	// Support "YYYY-MM-DD <clock>" and "DD/MM[/YYYY] <clock>" (including 9h / 14h30).
	if parts := strings.Fields(raw); len(parts) == 2 {
		if h, mi, ok := parseClockHHMM(parts[1]); ok {
			if d, err := time.ParseInLocation("2006-01-02", parts[0], loc); err == nil {
				cand := time.Date(d.Year(), d.Month(), d.Day(), h, mi, 0, 0, loc)
				return cand.UTC(), true
			}
			if strings.Contains(parts[0], "/") {
				dm := strings.Split(parts[0], "/")
				if len(dm) == 2 || len(dm) == 3 {
					day, err1 := strconv.Atoi(dm[0])
					mo, err2 := strconv.Atoi(dm[1])
					yr := nowLocal.Year()
					explicitYear := false
					err3 := error(nil)
					if len(dm) == 3 {
						yr, err3 = strconv.Atoi(dm[2])
						explicitYear = true
					}
					if err1 == nil && err2 == nil && err3 == nil && day >= 1 && day <= 31 && mo >= 1 && mo <= 12 {
						cand := time.Date(yr, time.Month(mo), day, h, mi, 0, 0, loc)
						if !explicitYear && !cand.After(nowLocal) {
							cand = cand.AddDate(1, 0, 0)
						}
						return cand.UTC(), true
					}
				}
			}
		}
	}
	return time.Time{}, false
}

func parseWakeupUntil(raw string, loc *time.Location, nowLocal, nowUTC time.Time) (time.Time, bool) {
	if ts, err := time.Parse(time.RFC3339, raw); err == nil {
		return ts.UTC(), true
	}
	for _, layout := range []string{"2006-01-02 15:04", "2006-01-02T15:04", "2006-01-02 15:04:05"} {
		if ts, err := time.ParseInLocation(layout, raw, loc); err == nil {
			return ts.UTC(), true
		}
	}
	if ts, err := time.ParseInLocation("2006-01-02", raw, loc); err == nil {
		endOfDay := time.Date(ts.Year(), ts.Month(), ts.Day(), 23, 59, 59, 0, loc)
		return endOfDay.UTC(), true
	}
	// Bare durations such as "3h" or "1h30" (without ':', '/', or '-') take
	// precedence over clock times in 'until', while colon times such as "18:00"
	// resolve to the next matching wall-clock time.
	if !strings.ContainsAny(raw, ":/-") {
		if dur, err := parseFlexibleDuration(raw); err == nil && dur > 0 {
			return nowUTC.Add(dur), true
		}
	}
	if h, m, ok := parseClockHHMM(raw); ok {
		cand := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), h, m, 0, 0, loc)
		if !cand.After(nowLocal) {
			cand = cand.AddDate(0, 0, 1)
		}
		return cand.UTC(), true
	}
	if dur, err := parseFlexibleDuration(raw); err == nil && dur > 0 {
		return nowUTC.Add(dur), true
	}
	return time.Time{}, false
}

func isoWeekday(wd time.Weekday) int {
	if wd == time.Sunday {
		return 7
	}
	return int(wd)
}

func parseWakeupWeekdays(raw string) (string, map[int]bool, *Refusal) {
	// ISO-8601 weekday numbers: 1=Monday .. 7=Sunday.
	nameToDay := map[string]int{
		"1": 1, "mon": 1, "monday": 1, "lun": 1, "lundi": 1,
		"2": 2, "tue": 2, "tuesday": 2, "mar": 2, "mardi": 2,
		"3": 3, "wed": 3, "wednesday": 3, "mer": 3, "mercredi": 3,
		"4": 4, "thu": 4, "thursday": 4, "jeu": 4, "jeudi": 4,
		"5": 5, "fri": 5, "friday": 5, "ven": 5, "vendredi": 5,
		"6": 6, "sat": 6, "saturday": 6, "sam": 6, "samedi": 6,
		"7": 7, "sun": 7, "sunday": 7, "dim": 7, "dimanche": 7,
	}
	groups := map[string][]int{
		"weekdays": {1, 2, 3, 4, 5},
		"weekend":  {6, 7},
		"daily":    {1, 2, 3, 4, 5, 6, 7},
	}
	allowed := make(map[int]bool)
	for _, token := range strings.Split(raw, ",") {
		t := strings.TrimSpace(strings.ToLower(token))
		if t == "" {
			continue
		}
		if days, ok := groups[t]; ok {
			for _, d := range days {
				allowed[d] = true
			}
			continue
		}
		d, ok := nameToDay[t]
		if !ok {
			return "", nil, InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("Unknown weekday %q in 'every'.", token),
				"Use comma-separated weekdays such as 'mon,thu', or 'weekdays', 'weekend', 'daily'.",
				apiv3.FieldProblem{Name: "every", Problem: "contains an unknown weekday"},
			)
		}
		allowed[d] = true
	}
	if len(allowed) == 0 {
		return "", nil, InvalidInput(
			apiv3.CodeInvalidField,
			"Weekday list 'every' cannot be empty.",
			"Provide at least one weekday such as 'mon,thu'.",
			apiv3.FieldProblem{Name: "every", Problem: "must contain at least one weekday"},
		)
	}
	sorted := make([]int, 0, len(allowed))
	for d := range allowed {
		sorted = append(sorted, d)
	}
	sort.Ints(sorted)
	parts := make([]string, len(sorted))
	for i, d := range sorted {
		parts[i] = strconv.Itoa(d)
	}
	return strings.Join(parts, ","), allowed, nil
}

type wakeupDurationUnit struct {
	suffix  string
	seconds int64
	isHour  bool
}

// Ordered longest-first so multi-letter units match before their prefixes.
var wakeupDurationUnits = []wakeupDurationUnit{
	{"minutes", 60, false}, {"minute", 60, false}, {"mins", 60, false}, {"min", 60, false}, {"mn", 60, false},
	{"hours", 3600, true}, {"hour", 3600, true}, {"hrs", 3600, true}, {"hr", 3600, true},
	{"months", 30 * 86400, false}, {"month", 30 * 86400, false}, {"mois", 30 * 86400, false}, {"mos", 30 * 86400, false}, {"mo", 30 * 86400, false},
	{"weeks", 7 * 86400, false}, {"week", 7 * 86400, false}, {"wks", 7 * 86400, false}, {"wk", 7 * 86400, false}, {"sem", 7 * 86400, false},
	{"years", 365 * 86400, false}, {"year", 365 * 86400, false}, {"yrs", 365 * 86400, false}, {"yr", 365 * 86400, false},
	{"ans", 365 * 86400, false}, {"an", 365 * 86400, false},
	{"days", 86400, false}, {"day", 86400, false},
	{"y", 365 * 86400, false}, {"a", 365 * 86400, false},
	{"m", 60, false}, {"h", 3600, true}, {"j", 86400, false}, {"d", 86400, false}, {"w", 7 * 86400, false},
}

func parseFlexibleDuration(raw string) (time.Duration, error) {
	s := strings.ReplaceAll(strings.TrimSpace(strings.ToLower(raw)), " ", "")
	if s == "" {
		return 0, fmt.Errorf("empty duration")
	}
	var totalSec int64
	i := 0
	prevWasHour := false
	for i < len(s) {
		// Parse leading digits.
		numStart := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == numStart {
			return 0, fmt.Errorf("invalid duration %q", raw)
		}
		n, err := strconv.ParseInt(s[numStart:i], 10, 64)
		if err != nil {
			return 0, fmt.Errorf("invalid duration %q: %w", raw, err)
		}
		// Bare trailing 1..2 digit minutes immediately after an hour unit (e.g. "1h30").
		if i == len(s) {
			if prevWasHour && (i-numStart) <= 2 {
				totalSec += n * 60
				break
			}
			return 0, fmt.Errorf("missing unit in duration %q", raw)
		}
		// Match unit suffix (longest match first).
		rest := s[i:]
		matched := false
		for _, u := range wakeupDurationUnits {
			if strings.HasPrefix(rest, u.suffix) {
				// Ensure the next character after the unit is either end-of-string or a digit.
				nextIdx := i + len(u.suffix)
				if nextIdx < len(s) && (s[nextIdx] < '0' || s[nextIdx] > '9') {
					continue
				}
				totalSec += n * u.seconds
				i = nextIdx
				prevWasHour = u.isHour
				matched = true
				break
			}
		}
		if !matched {
			return 0, fmt.Errorf("unknown unit in duration %q", raw)
		}
	}
	if totalSec < minWakeupIntervalSec {
		return 0, fmt.Errorf("duration %q is below minimum %ds", raw, minWakeupIntervalSec)
	}
	return time.Duration(totalSec) * time.Second, nil
}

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

// GroupReactions aggregates raw Reaction rows by emoji while preserving first-seen order.
func GroupReactions(reactions []Reaction, actor Actor) []ReactionGroup {
	if len(reactions) == 0 {
		return []ReactionGroup{}
	}
	indexByEmoji := make(map[string]int, len(reactions))
	groups := make([]ReactionGroup, 0, len(reactions))
	for _, r := range reactions {
		idx, ok := indexByEmoji[r.Emoji]
		if !ok {
			idx = len(groups)
			indexByEmoji[r.Emoji] = idx
			groups = append(groups, ReactionGroup{
				Emoji:  r.Emoji,
				Actors: make([]string, 0, 2),
				Who:    make([]ReactionWho, 0, 2),
			})
		}
		groups[idx].Count++
		handle := r.ActorHandle()
		if handle != "" {
			groups[idx].Actors = append(groups[idx].Actors, handle)
		}
		isMe := (actor.Kind == ActorSession && r.SessionID != nil && *r.SessionID == actor.SessionID) ||
			(actor.Kind == ActorOperator && r.UserID != nil && *r.UserID == actor.UserID)
		if isMe {
			groups[idx].Mine = true
		}
		displayName := r.AgentName
		if displayName == "" {
			displayName = handle
		}
		if displayName != "" {
			groups[idx].Who = append(groups[idx].Who, ReactionWho{
				Name: displayName,
				Me:   isMe,
			})
		}
	}
	return groups
}
