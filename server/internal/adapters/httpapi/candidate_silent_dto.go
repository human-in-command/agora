package httpapi

// Wire shapes of the thread candidates and the silent sessions. Fields follow
// the sorted JSON names, the order the former map encoder used; every item
// carries its derived spaces.

// candidateSessionItem is an open session that can join a thread.
type candidateSessionItem struct {
	forYouSpaces
	Address     string  `json:"address"`
	AgentType   string  `json:"agent_type"`
	DisplayName string  `json:"display_name"`
	Handle      string  `json:"handle"`
	Machine     string  `json:"machine"`
	Model       *string `json:"model"`
	Name        string  `json:"name"`
	Ref         string  `json:"ref"`
	Repo        string  `json:"repo"`
	SessionCode string  `json:"session_code"`
	SessionID   int64   `json:"session_id"`
	SessionRole *string `json:"session_role"`
	WarningCode *string `json:"warning_code"`
}

// candidateAgentItem is an agent with no open session that can join a thread.
// session_id and warning are null: it has neither.
type candidateAgentItem struct {
	forYouSpaces
	Address         string  `json:"address"`
	AgentType       string  `json:"agent_type"`
	Handle          string  `json:"handle"`
	LastSeenAt      string  `json:"last_seen_at"`
	Machine         string  `json:"machine"`
	Name            string  `json:"name"`
	Ref             string  `json:"ref"`
	Repo            string  `json:"repo"`
	SessionID       *int64  `json:"session_id"`
	UnavailableCode *string `json:"unavailable_code"`
	WarningCode     *string `json:"warning_code"`
}

// candidatesResponse is the thread candidates; thread_id is present only for a
// given thread.
type candidatesResponse struct {
	Agents   []candidateAgentItem   `json:"agents"`
	Sessions []candidateSessionItem `json:"sessions"`
	ThreadID int64                  `json:"thread_id,omitempty"`
}

// silentSessionJSON is one silent session of a silent thread.
type silentSessionJSON struct {
	forYouSpaces
	Address       string  `json:"address"`
	Code          string  `json:"code"`
	Handle        string  `json:"handle"`
	InTurn        bool    `json:"in_turn"`
	LastMessageAt *string `json:"last_message_at"`
	Presence      *string `json:"presence"`
	Role          string  `json:"role"`
	SessionID     int64   `json:"session_id"`
	SilentMin     int     `json:"silent_min"`
}

// silentThreadJSON is a thread and its silent sessions.
type silentThreadJSON struct {
	forYouSpaces
	Sessions []silentSessionJSON `json:"sessions"`
	Subject  string              `json:"subject"`
	ThreadID int64               `json:"thread_id"`
}

// silentSessionsResponse is the silent sessions list.
type silentSessionsResponse struct {
	Sessions     int                `json:"sessions"`
	Threads      []silentThreadJSON `json:"threads"`
	ThresholdMin int                `json:"threshold_min"`
}
