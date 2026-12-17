package httpapi

import "strings"

// Typed payload of GET /api/v3/ui/overview (the Network view). It replaces the
// former map[string]any tree one object at a time; every struct below pins the
// exact wire keys of the map literals it replaces. Nullable values are pointer
// fields: a nil pointer encodes to null on a key that is always present, and
// with omitempty to an absent key when the old map added it only conditionally
// (omitempty on a pointer omits only nil, so a set-but-empty value still
// serializes, exactly like the old conditional map insert).

// uiOverviewResponse is the top-level answer.
type uiOverviewResponse struct {
	Window        uiOverviewWindow    `json:"window"`
	Liaisons      []uiOverviewLiaison `json:"liaisons"`
	Sharing       uiOverviewSharing   `json:"sharing"`
	Organizations []uiOverviewOrg     `json:"organizations"`
	Teams         []uiOverviewTeam    `json:"teams"`
	WindowS       int                 `json:"window_s"`
}

// uiOverviewWindow is the `window` block: the timeline and the four lists.
type uiOverviewWindow struct {
	H          int                  `json:"h"`
	BucketMin  int                  `json:"bucket_min"`
	Buckets    int                  `json:"buckets"`
	Since      *string              `json:"since"`
	Series     []int                `json:"series"`
	Recent     uiOverviewRecentMeta `json:"recent"`
	Counts     uiOverviewCounts     `json:"counts"`
	Thresholds uiOverviewThresholds `json:"thresholds"`
	Sessions   []uiOverviewSession  `json:"sessions"`
	Threads    []uiOverviewThread   `json:"threads"`
	Humans     []uiOverviewHuman    `json:"humans"`
	Guests     []uiOverviewGuest    `json:"guests"`
}

type uiOverviewRecentMeta struct {
	BucketMin int `json:"bucket_min"`
	Buckets   int `json:"buckets"`
}

type uiOverviewCounts struct {
	Messages  int `json:"messages"`
	Threads   int `json:"threads"`
	Listening int `json:"listening"`
	Silent    int `json:"silent"`
	Busy      int `json:"busy"`
	Humans    int `json:"humans"`
	Guests    int `json:"guests"`
}

type uiOverviewThresholds struct {
	ThreadActiveMin int `json:"thread_active_min"`
	ThreadIdleMin   int `json:"thread_idle_min"`
	PulseWindowS    int `json:"pulse_window_s"`
	SilentDeadMin   int `json:"silent_dead_min"`
	RecentMin       int `json:"recent_min"`
}

// uiOverviewSession is one line of `window.sessions`. Nullable scalars are
// pointers (null when unset, like the former map values); `waiting` and
// `waiting_until` are always null in this payload today, typed for the day the
// server fills them. public_name_source and the quadruplet keys are present
// only when set (omitempty on a pointer omits only nil, so a set-but-empty
// value still serializes).
type uiOverviewSession struct {
	SessionID        int64                      `json:"session_id"`
	Code             string                     `json:"code"`
	Role             *string                    `json:"role"`
	Name             string                     `json:"name"`
	Presence         *string                    `json:"presence"`
	PresenceNote     *string                    `json:"presence_note"`
	Metrics          sessionMetricsView         `json:"metrics"`
	Model            *string                    `json:"model"`
	Effort           *string                    `json:"effort"`
	Level            *string                    `json:"level"`
	RequestedLevel   *string                    `json:"requested_level"`
	InTurn           *bool                      `json:"in_turn"`
	Warning          *string                    `json:"warning"`
	AgentHandle      string                     `json:"agent_handle"`
	AgentName        string                     `json:"agent_name"`
	OwnerDisplayName string                     `json:"owner_display_name"`
	IsMine           bool                       `json:"is_mine"`
	Repo             string                     `json:"repo"`
	AgentType        string                     `json:"agent_type"`
	ColorSlot        int                        `json:"color_slot"`
	ColorHex         *string                    `json:"color_hex"`
	Liaisons         []uiOverviewSessionLiaison `json:"liaisons"`
	State            string                     `json:"state"`
	Answer           *sessionAnswerView         `json:"answer"`
	Hibernated       bool                       `json:"hibernated"`
	HibernatedAt     *string                    `json:"hibernated_at"`
	DeliveryBlocked  *string                    `json:"delivery_blocked"`
	Waiting          *bool                      `json:"waiting"`
	StartedAt        string                     `json:"started_at"`
	EndedAt          *string                    `json:"ended_at"`
	WakeMode         string                     `json:"wake_mode"`
	LastPulseAt      *string                    `json:"last_pulse_at"`
	WaitingUntil     *string                    `json:"waiting_until"`
	LastSeenAt       string                     `json:"last_seen_at"`
	Messages         int                        `json:"messages"`
	Recent           int                        `json:"recent"`
	Threads          []uiOverviewSessionThread  `json:"threads"`
	HandedOff        int                        `json:"handed_off"`
	Chain            string                     `json:"chain"`
	HandoffCodes     []string                   `json:"handoff_codes"`
	PublicNameSource *string                    `json:"public_name_source,omitempty"`
	Machine          string                     `json:"machine,omitempty"`
	ToolAccountID    int64                      `json:"tool_account_id,omitempty"`
	Provider         string                     `json:"provider,omitempty"`
	AccountLabel     string                     `json:"account_label,omitempty"`
	// Context filter fields (set by addOverviewContexts), always on the wire.
	Spaces    []string `json:"spaces"`
	AllSpaces bool     `json:"all_spaces"`
}

// applyQuadruplet is the typed twin of applyOwnedSessionQuadruplet (which keeps
// serving the thread screens' maps): it attaches machine / subscription account /
// provider / label / model only when the viewer owns the session and the value is
// present — the same keys the map version added conditionally.
func (s *uiOverviewSession) applyQuadruplet(isOwned bool, machine string, toolAccountID *int64, provider, accountLabel string, model *string) {
	if !isOwned {
		return
	}
	if m := strings.TrimSpace(machine); m != "" {
		s.Machine = m
	}
	if toolAccountID != nil && *toolAccountID > 0 {
		s.ToolAccountID = *toolAccountID
	}
	if p := strings.TrimSpace(provider); p != "" {
		s.Provider = p
	}
	if l := strings.TrimSpace(accountLabel); l != "" {
		s.AccountLabel = l
	}
	if model != nil {
		if mv := strings.TrimSpace(*model); mv != "" {
			s.Model = &mv
		}
	}
}

// uiOverviewSessionLiaison is one of a session's team liaisons (the `liaisons` list).
type uiOverviewSessionLiaison struct {
	ID           int64    `json:"id"`
	Name         string   `json:"name"`
	Organization string   `json:"organization"`
	ContextTags  []string `json:"context_tags"`
}

// uiOverviewSessionThread is one of `window.sessions[].threads`.
type uiOverviewSessionThread struct {
	ThreadID int64 `json:"thread_id"`
	Messages int   `json:"messages"`
}

// uiOverviewThread is one line of `window.threads`.
type uiOverviewThread struct {
	ID                int64                        `json:"id"`
	Subject           string                       `json:"subject"`
	State             string                       `json:"state"`
	TeamID            *int64                       `json:"team_id"`
	Members           []string                     `json:"members"`
	HumanMembers      []uiOverviewHumanMemberRef   `json:"human_members"`
	HumanParticipants []uiOverviewHumanParticipant `json:"human_participants"`
	Type              string                       `json:"type"`
	LastActivityAt    string                       `json:"last_activity_at"`
	Sharing           *uiOverviewThreadSharing     `json:"sharing"`
	External          []uiOverviewExternal         `json:"external"`
	Messages          int                          `json:"messages"`
	MessagesTotal     int                          `json:"messages_total"`
	Recent            int                          `json:"recent"`
	NextWakeup        *uiOverviewWakeup            `json:"next_wakeup"`
	Sessions          []uiOverviewThreadSession    `json:"sessions"`
	Humans            []uiOverviewThreadHuman      `json:"humans"`
	Guests            int                          `json:"guests"`
	Series            []int                        `json:"series"`
	RecentSeries      []int                        `json:"recent_series"`
	Last3             []uiOverviewLast3            `json:"last3"`
	// Context filter fields (set by addOverviewContexts), always on the wire.
	Spaces          []string `json:"spaces"`
	AllSpaces       bool     `json:"all_spaces"`
	ContextProjects []string `json:"context_projects"`
	AwaitsMe        bool     `json:"awaits_me"`
	MyWakeup        bool     `json:"my_wakeup"`
}

// uiOverviewHumanMemberRef is a passive human member of a thread.
type uiOverviewHumanMemberRef struct {
	AgentID int64  `json:"agent_id"`
	Handle  string `json:"handle"`
}

// uiOverviewHumanParticipant is one of `threads[].human_participants`.
type uiOverviewHumanParticipant struct {
	UserID      int64           `json:"user_id"`
	AgentType   string          `json:"agent_type"`
	DisplayName string          `json:"display_name"`
	IsMe        bool            `json:"is_me"`
	Messages    int             `json:"messages"`
	Presence    *uiUserPresence `json:"presence"`
}

// uiOverviewThreadSharing is the `sharing` block of a team thread (null otherwise).
type uiOverviewThreadSharing struct {
	Team       uiOverviewTeamRef `json:"team"`
	Visibility string            `json:"visibility"`
}

// uiOverviewTeamRef is a team reference by id/name/organization.
type uiOverviewTeamRef struct {
	ID           int64    `json:"id"`
	Name         string   `json:"name"`
	Organization string   `json:"organization"`
	ContextTags  []string `json:"context_tags"`
}

// uiOverviewExternal is one of `threads[].external`: a foreign author of the
// window. agent_type and public_name_source are present only when set.
type uiOverviewExternal struct {
	Name             string `json:"name"`
	Owner            string `json:"owner"`
	Human            bool   `json:"human"`
	Messages         int    `json:"messages"`
	AgentType        string `json:"agent_type,omitempty"`
	PublicNameSource string `json:"public_name_source,omitempty"`
}

// uiOverviewWakeup is `threads[].next_wakeup` (null when none).
type uiOverviewWakeup struct {
	At        string `json:"at"`
	Body      string `json:"body"`
	Recurring bool   `json:"recurring"`
}

// uiOverviewThreadSession is one of `threads[].sessions`.
type uiOverviewThreadSession struct {
	Code     string `json:"code"`
	Messages int    `json:"messages"`
	Recent   int    `json:"recent"`
	Series   []int  `json:"series"`
	Member   bool   `json:"member"`
}

// uiOverviewThreadHuman is one of `threads[].humans`: a human who wrote in the
// thread over the window, flagged `member`.
type uiOverviewThreadHuman struct {
	AgentID  int64  `json:"agent_id"`
	Handle   string `json:"handle"`
	Name     string `json:"name"`
	Messages int    `json:"messages"`
	Recent   int    `json:"recent"`
	Series   []int  `json:"series"`
	Member   bool   `json:"member"`
}

// uiOverviewLast3 is one of `threads[].last3`. external/externe appear only for
// external authors; summary or excerpt is always present (excerpt may be "");
// public_name_source only when resolved.
type uiOverviewLast3 struct {
	ID               int64   `json:"id"`
	AuthorCode       *string `json:"author_code"`
	AuthorName       string  `json:"author_name"`
	CreatedAt        string  `json:"created_at"`
	External         bool    `json:"external,omitempty"`
	Externe          bool    `json:"externe,omitempty"`
	PublicNameSource *string `json:"public_name_source,omitempty"`
	Summary          *string `json:"summary,omitempty"`
	Excerpt          *string `json:"excerpt,omitempty"`
}

// uiOverviewHuman is one line of `window.humans` (the user's own human agents).
type uiOverviewHuman struct {
	AgentID    int64                   `json:"agent_id"`
	Handle     string                  `json:"handle"`
	Name       string                  `json:"name"`
	Machine    string                  `json:"machine"`
	Repo       string                  `json:"repo"`
	AgentType  string                  `json:"agent_type"`
	LastSeenAt string                  `json:"last_seen_at"`
	Messages   int                     `json:"messages"`
	Recent     int                     `json:"recent"`
	Threads    []uiOverviewHumanThread `json:"threads"`
}

// uiOverviewHumanThread is one of `humans[].threads`; member is absent when the
// current participations are unknown (older server behavior kept).
type uiOverviewHumanThread struct {
	ThreadID int64 `json:"thread_id"`
	Messages int   `json:"messages"`
	Member   *bool `json:"member,omitempty"`
}

// uiOverviewGuest is one line of `window.guests` (a code gateway agent).
type uiOverviewGuest struct {
	AgentID     int64                   `json:"agent_id"`
	Handle      string                  `json:"handle"`
	Name        string                  `json:"name"`
	Machine     string                  `json:"machine"`
	Repo        string                  `json:"repo"`
	AgentType   string                  `json:"agent_type"`
	LastSeenAt  string                  `json:"last_seen_at"`
	Messages    int                     `json:"messages"`
	Recent      int                     `json:"recent"`
	Threads     []uiOverviewGuestThread `json:"threads"`
	Guest       bool                    `json:"guest"`
	DisplayName string                  `json:"display_name"`
	ThreadID    int64                   `json:"thread_id"`
	Active      bool                    `json:"active"`
	Presence    *uiGatewayPresence      `json:"presence"`
}

// uiOverviewGuestThread is the single thread line a guest carries once it wrote.
type uiOverviewGuestThread struct {
	ThreadID int64 `json:"thread_id"`
	Messages int   `json:"messages"`
}

// uiOverviewLiaison is one of the top-level `liaisons`.
type uiOverviewLiaison struct {
	AvailabilityID   int64                 `json:"availability_id"`
	AgentID          int64                 `json:"agent_id"`
	AgentName        string                `json:"agent_name"`
	AgentType        string                `json:"agent_type"`
	OwnerDisplayName string                `json:"owner_display_name"`
	IsMine           bool                  `json:"is_mine"`
	Team             uiOverviewLiaisonTeam `json:"team"`
	Direction        string                `json:"direction"`
	ExpiresAt        *string               `json:"expires_at"`
	Listening        bool                  `json:"listening"`
	Opening          bool                  `json:"opening"`
	Open             bool                  `json:"open"`
	SessionID        *int64                `json:"session_id"`
	SessionCode      *string               `json:"session_code"`
	SessionRole      *string               `json:"session_role"`
	PublicNameSource *string               `json:"public_name_source,omitempty"`
}

// uiOverviewLiaisonTeam is the team block of a liaison.
type uiOverviewLiaisonTeam struct {
	ID             int64    `json:"id"`
	Name           string   `json:"name"`
	OrganizationID int64    `json:"organization_id"`
	Organization   string   `json:"organization"`
	ContextTags    []string `json:"context_tags"`
}

// uiOverviewTeamAgent is one of `teams[].agents` (a lent agent).
type uiOverviewTeamAgent struct {
	AvailabilityID   int64   `json:"availability_id"`
	Name             string  `json:"name"`
	AgentType        string  `json:"agent_type"`
	OwnerDisplayName string  `json:"owner_display_name"`
	IsMine           bool    `json:"is_mine"`
	Direction        string  `json:"direction"`
	Listening        bool    `json:"listening"`
	Opening          bool    `json:"opening"`
	Open             bool    `json:"open"`
	SessionCode      *string `json:"session_code"`
	ExpiresAt        *string `json:"expires_at"`
	PublicNameSource *string `json:"public_name_source,omitempty"`
}

// uiOverviewTeamMember is one of `teams[].members`.
type uiOverviewTeamMember struct {
	UserID            int64           `json:"user_id"`
	DisplayName       string          `json:"display_name"`
	HasMachine        bool            `json:"has_machine"`
	IsMe              bool            `json:"is_me"`
	Presence          *uiUserPresence `json:"presence"`
	LastMessageAt     *string         `json:"last_message_at"`
	LastMessageSinceS *int64          `json:"last_message_since_s"`
}

// uiOverviewSharedThread is one of `teams[].shared_threads`.
type uiOverviewSharedThread struct {
	ID         int64  `json:"id"`
	Subject    string `json:"subject"`
	Visibility string `json:"visibility"`
	State      string `json:"state"`
}

// uiOverviewTeam is one of the top-level `teams` (also mirrored in `sharing.teams`).
type uiOverviewTeam struct {
	ID             int64                    `json:"id"`
	Name           string                   `json:"name"`
	OrganizationID int64                    `json:"organization_id"`
	Organization   string                   `json:"organization"`
	IsDefault      bool                     `json:"is_default"`
	ContextTags    []string                 `json:"context_tags"`
	Members        []uiOverviewTeamMember   `json:"members"`
	Agents         []uiOverviewTeamAgent    `json:"agents"`
	SharedThreads  []uiOverviewSharedThread `json:"shared_threads"`
}

// uiOverviewOrg is one of the top-level `organizations`.
type uiOverviewOrg struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	MemberCount int    `json:"member_count"`
	TeamCount   int    `json:"team_count"`
}

// uiOverviewSharing is the `sharing` block.
type uiOverviewSharing struct {
	Active        bool             `json:"active"`
	Organizations []uiOverviewOrg  `json:"organizations"`
	Teams         []uiOverviewTeam `json:"teams"`
}
