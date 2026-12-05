package domain

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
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
)

// Thread represents a conversation thread in Agora.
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
	if p.AgentType == "human" || p.AgentType == "humain" {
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
	ID               int64
	ThreadID         int64
	OwnerUserID      *int64
	TeamID           *int64
	Kind             string
	AuthorAgent      *int64
	AuthorSession    *int64
	AuthorName       string
	AuthorMachine    string
	AuthorCode       string
	CausedByAgent    *int64
	CausedBySession  *int64
	Content          string
	Summary          string
	ReplyTo          *int64
	ReplyToDefaulted bool
	Event            string
	EventData        []byte
	Display          string
	Options          []byte
	Recommended      *int
	Carrier          bool
	CreatedAt        time.Time
	DeletedAt        *time.Time
	DeletedBy        string
	DeletedReason    string
	ArchivedAt       *time.Time
	WithdrawnAt      *time.Time
	WithdrawnReason  string
	RequestStatuses  []RequestStatus
	Reactions        []Reaction
	Files            []MessageFile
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

// ReactionGroup aggregates reactions by emoji for API responses.
type ReactionGroup struct {
	Emoji  string
	Count  int
	Actors []string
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
		return ThreadAccessInvitation, nil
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

// ValidateEmoji checks that a reaction emoji satisfies schema bounds.
func ValidateEmoji(raw string) (string, *Refusal) {
	emoji := strings.TrimSpace(raw)
	n := utf8.RuneCountInString(emoji)
	if n < 1 || n > maxReactionEmojiLen {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Reaction emoji must be between 1 and %d characters.", maxReactionEmojiLen),
			"Provide a valid emoji or short reaction token.",
			apiv3.FieldProblem{Name: "emoji", Problem: fmt.Sprintf("must be between 1 and %d characters", maxReactionEmojiLen)},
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
		if len(code) != 5 {
			return AgentTarget{}, InvalidInput(
				apiv3.CodeUnreadableAddress,
				"Session code reference must be 5 characters after '#'.",
				"Use #<code> with a valid 5-character session code.",
			)
		}
		out.SessionCode = strings.ToLower(code)
		return out, nil
	}

	addr := s
	if hash := strings.IndexByte(s, '#'); hash >= 0 {
		addr = strings.TrimSpace(s[:hash])
		code := strings.TrimSpace(s[hash+1:])
		if len(code) != 5 {
			return AgentTarget{}, InvalidInput(
				apiv3.CodeUnreadableAddress,
				"Session code suffix must be 5 characters.",
				"Use agent@machine#code with a valid 5-character session code.",
			)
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

	loc, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		loc = time.UTC
	}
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
		if err != nil || dur <= 0 {
			return WakeupScheduleResult{}, InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("Invalid relative delay %q.", inStr),
				"Use a positive duration such as '30m', '2h', or '1d'.",
				apiv3.FieldProblem{Name: "in", Problem: "must be a positive duration"},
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
		if timesVal < 1 || timesVal > 500 {
			return WakeupScheduleResult{}, InvalidInput(
				apiv3.CodeInvalidField,
				"Occurrence count 'times' must be between 1 and 500.",
				"Provide a valid positive integer for 'times'.",
				apiv3.FieldProblem{Name: "times", Problem: "must be between 1 and 500"},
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
			for !cur.UTC().After(endsAt) && c < 5000 {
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

func parseClockHHMM(raw string) (int, int, bool) {
	parts := strings.Split(strings.TrimSpace(raw), ":")
	if len(parts) != 2 {
		return 0, 0, false
	}
	h, err1 := strconv.Atoi(parts[0])
	m, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, 0, false
	}
	return h, m, true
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
	// Support short day/month format "DD/MM HH:MM" in local timezone.
	if parts := strings.Fields(raw); len(parts) == 2 && strings.Contains(parts[0], "/") {
		dm := strings.Split(parts[0], "/")
		if len(dm) == 2 {
			d, err1 := strconv.Atoi(dm[0])
			mo, err2 := strconv.Atoi(dm[1])
			h, mi, ok := parseClockHHMM(parts[1])
			if err1 == nil && err2 == nil && ok && d >= 1 && d <= 31 && mo >= 1 && mo <= 12 {
				cand := time.Date(nowLocal.Year(), time.Month(mo), d, h, mi, 0, 0, loc)
				if !cand.After(nowLocal) {
					cand = cand.AddDate(1, 0, 0)
				}
				return cand.UTC(), true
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
	allowed := make(map[int]bool)
	for _, token := range strings.Split(raw, ",") {
		t := strings.TrimSpace(strings.ToLower(token))
		if t == "" {
			continue
		}
		d, ok := nameToDay[t]
		if !ok {
			return "", nil, InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("Unknown weekday %q in 'every'.", token),
				"Use comma-separated weekdays such as 'mon,thu' or 'lun,jeu'.",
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

func parseFlexibleDuration(raw string) (time.Duration, error) {
	s := strings.TrimSpace(strings.ToLower(raw))
	if s == "" {
		return 0, fmt.Errorf("empty duration")
	}
	if strings.HasSuffix(s, "d") && !strings.ContainsAny(s[:len(s)-1], "hms") {
		days, err := strconv.ParseFloat(s[:len(s)-1], 64)
		if err != nil {
			return 0, err
		}
		return time.Duration(days * float64(24*time.Hour)), nil
	}
	return time.ParseDuration(s)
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
			})
		}
		groups[idx].Count++
		if h := r.ActorHandle(); h != "" {
			groups[idx].Actors = append(groups[idx].Actors, h)
		}
		if actor.Kind == ActorSession && r.SessionID != nil && *r.SessionID == actor.SessionID {
			groups[idx].Mine = true
		} else if actor.Kind == ActorOperator && r.UserID != nil && *r.UserID == actor.UserID {
			groups[idx].Mine = true
		}
	}
	return groups
}
