package domain

import (
	"time"
)

// Welcome sheet payload types.

// WelcomeIdentity holds the identity section of the welcome payload.
type WelcomeIdentity struct {
	Handle      string  `json:"handle"`
	Name        string  `json:"name"`
	Machine     string  `json:"machine"`
	AgentType   string  `json:"agent_type"`
	Repo        string  `json:"repo"`
	SessionID   int64   `json:"session_id"`
	SessionCode string  `json:"session_code"`
	SessionRole *string `json:"session_role"`
}

// WelcomeSessionInfo holds the session metadata section of the welcome payload.
type WelcomeSessionInfo struct {
	ID             int64      `json:"id"`
	Code           string     `json:"code"`
	Role           *string    `json:"role"`
	WakeMode       string     `json:"wake_mode"`
	EffectiveMode  string     `json:"effective_mode"`
	Adapter        string     `json:"adapter"`
	OS             *string    `json:"os"`
	Shell          *string    `json:"shell"`
	StartedAt      time.Time  `json:"started_at"`
	RelaunchOf     *int64     `json:"relaunch_of"`
	RelaunchOfCode *string    `json:"relaunch_of_code"`
	RelaunchState  string     `json:"relaunch_state"`
	Presence       *string    `json:"presence"`
	PresenceNote   *string    `json:"presence_note"`
	PresenceAt     *time.Time `json:"presence_at"`
}

// WelcomeBirthThread identifies the origin thread of a spawned session.
type WelcomeBirthThread struct {
	ID          int64  `json:"id"`
	Subject     string `json:"subject"`
	Participant bool   `json:"participant"`
}

// WelcomeBirth describes how a session originated: launched, successor, resumed, or manual.
type WelcomeBirth struct {
	Kind           string              `json:"kind"` // "launched" | "successor" | "resumed" | "manual"
	Action         *int64              `json:"action,omitempty"`
	Signer         string              `json:"signer,omitempty"`
	Thread         *WelcomeBirthThread `json:"thread,omitempty"`
	BriefMessageID *int64              `json:"brief_message_id,omitempty"`
	Model          *string             `json:"model,omitempty"`
	ModelSource    *string             `json:"model_source,omitempty"`
	LevelFallback  *LevelFallback      `json:"level_fallback,omitempty"`
	Previous       *string             `json:"previous,omitempty"`
	FirstThread    *int64              `json:"first_thread,omitempty"`
	RelaunchOf     *int64              `json:"relaunch_of,omitempty"`
	Name           *string             `json:"name,omitempty"`
}

// WelcomeInvitation describes a pending invitation accepted when this session declared.
type WelcomeInvitation struct {
	ThreadID  int64     `json:"thread_id"`
	Subject   string    `json:"subject"`
	Since     time.Time `json:"since"`
	InvitedBy string    `json:"invited_by"`
}

// WelcomeMandate describes the mandate holder on a fresh thread.
type WelcomeMandate struct {
	Holder string `json:"holder"`
	Mode   string `json:"mode"`
}

// WelcomeFreshThread describes a fresh open thread in the orientation view.
type WelcomeFreshThread struct {
	ID             int64           `json:"id"`
	Subject        string          `json:"subject"`
	Type           string          `json:"type"`
	LastActivityAt time.Time       `json:"last_activity_at"`
	Unreceived     int             `json:"unreceived"`
	Goal           *string         `json:"goal"`
	GoalStale      bool            `json:"goal_stale"`
	GoalDate       *string         `json:"goal_date"`
	Mandate        *WelcomeMandate `json:"mandate"`
}

// WelcomeCompactThread describes a non-fresh open thread or unread thread entry.
type WelcomeCompactThread struct {
	ID         int64  `json:"id"`
	Subject    string `json:"subject"`
	Unreceived int    `json:"unreceived"`
}

// WelcomeThreads holds the orientation view of open threads and unread counts.
type WelcomeThreads struct {
	Items          []WelcomeFreshThread   `json:"items"`
	Total          int                    `json:"total"`
	Others         []WelcomeCompactThread `json:"others"`
	OthersTotal    int                    `json:"others_total"`
	Hidden         int                    `json:"hidden"`
	More           bool                   `json:"more"`
	Unread         []WelcomeCompactThread `json:"unread"`
	UnreadMessages int                    `json:"unread_messages"`
	UnreadThreads  int                    `json:"unread_threads"`
}

// WelcomeRequestThread identifies the thread of a pending request.
type WelcomeRequestThread struct {
	ID      int64  `json:"id"`
	Subject string `json:"subject"`
}

// WelcomeRequestItem describes a pending request addressed to the session.
type WelcomeRequestItem struct {
	ID           int64                `json:"id"`
	Thread       WelcomeRequestThread `json:"thread"`
	From         string               `json:"from"`
	External     bool                 `json:"external,omitempty"`
	CreatedAt    time.Time            `json:"created_at"`
	Ago          string               `json:"ago"`
	State        string               `json:"state"` // "pending" | "received" | "in_progress" | "done"
	ETAMinutes   *int                 `json:"eta_minutes"`
	ReceivedAt   *time.Time           `json:"received_at"`
	ReceivedMode *string              `json:"received_mode"`
}

// WelcomeRequests holds the requests waiting on the session.
type WelcomeRequests struct {
	Items []WelcomeRequestItem `json:"items"`
	Total int                  `json:"total"`
	More  bool                 `json:"more"`
}

// WelcomeBreadcrumbItem describes an unreceived breadcrumb entry.
type WelcomeBreadcrumbItem struct {
	ID        int64     `json:"id"`
	Kind      string    `json:"kind"`
	ThreadID  *int64    `json:"thread_id"`
	Line      string    `json:"line"`
	CreatedAt time.Time `json:"created_at"`
}

// WelcomeBreadcrumbs holds the unreceived breadcrumbs section.
type WelcomeBreadcrumbs struct {
	Items []WelcomeBreadcrumbItem `json:"items"`
	Total int                     `json:"total"`
	More  bool                    `json:"more"`
}

// WelcomeStaleItem describes an outdated skill or guide file reported by the connector.
type WelcomeStaleItem struct {
	Kind       string   `json:"kind"` // "skill" | "guide"
	Path       string   `json:"path"`
	Repository string   `json:"repository,omitempty"`
	Lines      []int    `json:"lines"`
	Reasons    []string `json:"reasons"`
}

// WelcomeGapItem describes a single tool instruction discrepancy.
type WelcomeGapItem struct {
	Instruction string `json:"instruction"`
	Reading     string `json:"reading"`
	When        string `json:"when"` // "always" | "launched"
}

// WelcomeGaps holds the tool discrepancies section.
type WelcomeGaps struct {
	Tool  string           `json:"tool"`
	Items []WelcomeGapItem `json:"items"`
}

// WelcomeRepoQuestion holds an actionable repository sheet question.
type WelcomeRepoQuestion struct {
	Kind string `json:"kind"` // "missing_sheet" | "machine_drift" | "to_review" | "disputed" | "stale"
	Text string `json:"text"`
}

// WelcomeRepository holds the compact "Your repository" summary for startup.
type WelcomeRepository struct {
	RepositoryID   int64                `json:"repository_id"`
	DisplayName    string               `json:"display_name"`
	Title          string               `json:"title"`
	Mission        string               `json:"mission"`
	Status         string               `json:"status"`
	CurrentVersion int                  `json:"current_version"`
	ModifiedAt     *time.Time           `json:"modified_at"`
	ModifiedDate   *string              `json:"modified_date"`
	VerifiedAt     *time.Time           `json:"verified_at"`
	VerifiedDate   *string              `json:"verified_date"`
	Mark           *string              `json:"mark"`
	MarkReason     *string              `json:"mark_reason"`
	MarkAt         *time.Time           `json:"mark_at"`
	MarkBy         *string              `json:"mark_by"`
	Stale          bool                 `json:"stale"`
	Question       *WelcomeRepoQuestion `json:"question"`
}

// WelcomeWaiting holds the summary counts of pending work.
type WelcomeWaiting struct {
	Requests       int `json:"requests"`
	Inbox          int `json:"inbox"`
	UnreadMessages int `json:"unread_messages"`
	UnreadThreads  int `json:"unread_threads"`
}

// WelcomeAskHuman holds the designated human for the "Ask <human>" example.
type WelcomeAskHuman struct {
	Handle *string `json:"handle"`
	Name   *string `json:"name"`
}

// WelcomeData is the full structured welcome sheet payload passed to RenderWelcomeSheet
// and returned by `?format=json`.
type WelcomeData struct {
	// Location is the instance time zone of the displayed times (nil: UTC).
	Location *time.Location `json:"-"`

	Lang                  string              `json:"lang"`
	Identity              WelcomeIdentity     `json:"identity"`
	Session               WelcomeSessionInfo  `json:"session"`
	Birth                 WelcomeBirth        `json:"birth"`
	Invitations           []WelcomeInvitation `json:"invitations"`
	Threads               WelcomeThreads      `json:"threads"`
	Requests              WelcomeRequests     `json:"requests"`
	Breadcrumbs           WelcomeBreadcrumbs  `json:"breadcrumbs"`
	Stale                 []WelcomeStaleItem  `json:"stale"`
	Gaps                  WelcomeGaps         `json:"gaps"`
	Repository            *WelcomeRepository  `json:"repository"`
	SharedExternalThreads []int64             `json:"shared_external_threads"`
	ClientZDRThreads      []int64             `json:"client_zdr_threads"`
	Rules                 []string            `json:"rules"`
	BaseRules             []string            `json:"base_rules"`
	Commands              string              `json:"commands"`
	Short                 bool                `json:"short"`
	Access                string              `json:"access"` // "api" | "command"
	BaseURL               string              `json:"base_url"`
	InboxPending          int                 `json:"inbox_pending"`
	Waiting               WelcomeWaiting      `json:"waiting"`
	QuestionHuman         WelcomeAskHuman     `json:"question_human"`
	News                  []string            `json:"news"`
	TaskContract          *TaskContract       `json:"task_contract,omitempty"`
}
