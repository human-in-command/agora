package httpapi

// Typed JSON contracts of the home-screen endpoints (logout, me, for-you, overview,
// network, activity). Structs mirror the exact keys and nullability of the previous
// untyped literals: pointers without omitempty render null when unset, and slices
// built with make(..., 0) render [] when empty.

// uiLogoutResponse is the answer of POST /api/v3/ui/logout.
type uiLogoutResponse struct {
	Ok bool `json:"ok"`
}

// uiMeOrg is one organization of GET /api/v3/ui/me.
type uiMeOrg struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Role  string `json:"role"`
	State string `json:"state"`
}

// uiMeUser is the "user" block of GET /api/v3/ui/me.
type uiMeUser struct {
	ID            int64  `json:"id"`
	Login         string `json:"login"`
	DisplayName   string `json:"display_name"`
	Email         string `json:"email"`
	PlatformAdmin bool   `json:"platform_admin"`
	State         string `json:"state"`
	CreatedAt     string `json:"created_at"`
}

// uiMePreferences is the "preferences" block; the two fallback fields are
// pointers without omitempty: null when unset, never absent.
type uiMePreferences struct {
	Display                       string `json:"display"`
	AutoSuccessor                 bool   `json:"auto_successor"`
	AutoSuccessorThreshold        int    `json:"auto_successor_threshold"`
	AutoSwitchOnUnavailable       bool   `json:"auto_switch_on_unavailable"`
	WakeupsPaused                 bool   `json:"wakeups_paused"`
	WarmHibernateEnabled          bool   `json:"warm_hibernate_enabled"`
	WarmHibernateIdleMinutes      int    `json:"warm_hibernate_idle_minutes"`
	WarmHibernateContextMin       int    `json:"warm_hibernate_context_min"`
	WarmHibernateFallbackRequests *int   `json:"warm_hibernate_fallback_requests"`
	WarmHibernateFallbackTokens   *int64 `json:"warm_hibernate_fallback_tokens"`
}

// uiMeResponse is the top-level GET /api/v3/ui/me payload; Organization is a
// pointer to orgs[0], null when the user has no organization.
type uiMeResponse struct {
	User          uiMeUser        `json:"user"`
	Organization  *uiMeOrg        `json:"organization"`
	Organizations []uiMeOrg       `json:"organizations"`
	PlatformAdmin bool            `json:"platform_admin"`
	Preferences   uiMePreferences `json:"preferences"`
}

// Network graph DTOs of GET /api/v3/ui/network.
type uiNetworkMachine struct {
	ID             int64  `json:"id"`
	Name           string `json:"name"`
	Kind           string `json:"kind"`
	Online         bool   `json:"online"`
	ActiveSessions int    `json:"active_sessions"`
}

type uiNetworkSession struct {
	ID          int64  `json:"id"`
	Code        string `json:"code"`
	Handle      string `json:"handle"`
	AgentName   string `json:"agent_name"`
	AgentType   string `json:"agent_type"`
	MachineID   int64  `json:"machine_id"`
	MachineName string `json:"machine_name"`
	Repo        string `json:"repo"`
	Role        string `json:"role"`
	LastSeenAt  string `json:"last_seen_at"`
}

type uiNetworkThread struct {
	ID             int64  `json:"id"`
	Subject        string `json:"subject"`
	State          string `json:"state"`
	MessageCount   int    `json:"message_count"`
	LastActivityAt string `json:"last_activity_at"`
}

type uiNetworkLink struct {
	SourceType string `json:"source_type"`
	SourceID   int64  `json:"source_id"`
	TargetType string `json:"target_type"`
	TargetID   int64  `json:"target_id"`
	Kind       string `json:"kind"`
	Weight     int    `json:"weight"`
}

// uiNetworkResponse is the top-level GET /api/v3/ui/network payload.
type uiNetworkResponse struct {
	Machines   []uiNetworkMachine `json:"machines"`
	Sessions   []uiNetworkSession `json:"sessions"`
	Threads    []uiNetworkThread  `json:"threads"`
	Links      []uiNetworkLink    `json:"links"`
	WindowH    int                `json:"window_h"`
	ServerTime string             `json:"server_time"`
}

// uiActivityEntry is one entry of GET /api/v3/ui/activity; Details stays any
// (json.Unmarshal of a dynamic JSONB column: null when empty).
type uiActivityEntry struct {
	ID             int64  `json:"id"`
	At             string `json:"at"`
	ActorKind      string `json:"actor_kind"`
	ActorUserID    *int64 `json:"actor_user_id"`
	ActorAgentID   *int64 `json:"actor_agent_id"`
	ActorSessionID *int64 `json:"actor_session_id"`
	Action         string `json:"action"`
	ObjectType     string `json:"object_type"`
	ObjectID       *int64 `json:"object_id"`
	Details        any    `json:"details"`
}

// uiActivityListResponse is the top-level GET /api/v3/ui/activity payload;
// Items repeats Entries exactly as the former map did.
type uiActivityListResponse struct {
	Entries    []uiActivityEntry `json:"entries"`
	Items      []uiActivityEntry `json:"items"`
	Count      int               `json:"count"`
	ServerTime string            `json:"server_time"`
}
