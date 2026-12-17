package httpapi

import (
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// Typed JSON contract of GET /api/v3/ui/sessions. Every struct mirrors the exact
// key, order and nullability the previous untyped literals produced: nullable
// fields use pointers without omitempty (they serialize as null), keys that the
// untyped code added only conditionally use omitempty, and list fields are
// initialized non-nil so they serialize as [].

// uiSessionEffort is the "effort" object of a session row.
type uiSessionEffort struct {
	Level  string `json:"level"`
	Source string `json:"source"`
}

// uiSessionOrigin reports whether the session was spawned by Odea.
type uiSessionOrigin struct {
	Agora bool `json:"agora"`
}

// uiSessionThreadRef is one thread participation of a session row; closed
// threads additionally carry their state.
type uiSessionThreadRef struct {
	ID            int64  `json:"id"`
	Subject       string `json:"subject"`
	Participating bool   `json:"participating"`
	BySession     bool   `json:"by_session"`
	State         string `json:"state,omitempty"`
}

// uiSessionThreads groups the open and closed thread participations.
type uiSessionThreads struct {
	Open   []uiSessionThreadRef `json:"open"`
	Closed []uiSessionThreadRef `json:"closed"`
}

// uiSessionLastActivity is the "last_activity" object of a session row.
type uiSessionLastActivity struct {
	At     string `json:"at"`
	Source string `json:"source"`
}

// uiSessionEndPolicy is the "end" object describing how the session may end.
// ReasonCode is a code from a closed list, never prose: the screen writes the
// sentence, in the language of the reader.
type uiSessionEndPolicy struct {
	Mode       string `json:"mode"`
	Via        string `json:"via,omitempty"`
	ReasonCode string `json:"reason_code,omitempty"`
}

// uiSessionActionRef references a pending action targeting the session.
type uiSessionActionRef struct {
	ID          int64  `json:"id"`
	State       string `json:"state"`
	RequestedAt string `json:"requested_at"`
	Level       string `json:"level,omitempty"`
}

// uiSessionAnswer is why a session will not answer for now (#895): one state
// in `state`, one reason here.
type uiSessionAnswer struct {
	Reason string  `json:"reason"`
	Until  *string `json:"until"`
}

// uiSessionAnswerFrom: the answer to send, or nil when the session will answer.
func uiSessionAnswerFrom(a domain.SessionAnswer) *uiSessionAnswer {
	if a.WillAnswer() || strings.TrimSpace(a.Reason) == "" {
		return nil
	}
	return &uiSessionAnswer{Reason: a.Reason, Until: usageTimeStrPtr(a.Until)}
}

// uiSessionHandoff summarizes the session's pending handoff, when any.
type uiSessionHandoff struct {
	ID      int64  `json:"id"`
	State   string `json:"state"`
	HasNote bool   `json:"has_note"`
	Trigger string `json:"trigger,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// uiSessionTakeoverOf identifies the session this one took over.
type uiSessionTakeoverOf struct {
	ID   int64  `json:"id"`
	Code string `json:"code"`
	Name string `json:"name"`
}

// uiSessionItem is one row of the "sessions" list (keys and order preserved).
type uiSessionItem struct {
	Usage               *uiSessionUsage       `json:"usage"`
	ID                  int64                 `json:"id"`
	Code                string                `json:"code"`
	Role                *string               `json:"role"`
	DisplayName         string                `json:"display_name"`
	Agent               string                `json:"agent"`
	Handle              string                `json:"handle"`
	Machine             string                `json:"machine"`
	AgentType           string                `json:"agent_type"`
	Repo                string                `json:"repo"`
	Spaces              []string              `json:"spaces"`
	AllSpaces           bool                  `json:"all_spaces"`
	HasFolder           bool                  `json:"has_folder"`
	Tool                string                `json:"tool"`
	ToolAccountID       *int64                `json:"tool_account_id"`
	Provider            *string               `json:"provider"`
	AccountLabel        *string               `json:"account_label"`
	BillingTier         *string               `json:"billing_tier"`
	Waiting             any                   `json:"waiting"`
	Model               *string               `json:"model"`
	Effort              *uiSessionEffort      `json:"effort"`
	Level               any                   `json:"level"`
	RequestedLevel      *string               `json:"requested_level"`
	HotEffort           bool                  `json:"hot_effort"`
	RequestedEffort     *uiSessionActionRef   `json:"requested_effort"`
	Origin              uiSessionOrigin       `json:"origin"`
	Threads             uiSessionThreads      `json:"threads"`
	NoOpenThread        bool                  `json:"no_open_thread"`
	LastActivity        uiSessionLastActivity `json:"last_activity"`
	LastSeenAt          string                `json:"last_seen_at"`
	LastPulseAt         *string               `json:"last_pulse_at"`
	WaitingUntil        any                   `json:"waiting_until"`
	State               string                `json:"state"`
	Answer              *uiSessionAnswer      `json:"answer"`
	DeliveryBlocked     *string               `json:"delivery_blocked"`
	StartedAt           string                `json:"started_at"`
	EndedAt             *string               `json:"ended_at"`
	EndReason           *string               `json:"end_reason"`
	End                 uiSessionEndPolicy    `json:"end"`
	RequestedEnd        *uiSessionActionRef   `json:"requested_end"`
	Resume              any                   `json:"resume"`
	Metrics             any                   `json:"metrics"`
	CompactionRequested *uiSessionActionRef   `json:"compaction_requested"`
	Presence            any                   `json:"presence"`
	PresenceNote        any                   `json:"presence_note"`
	PresenceAt          *string               `json:"presence_at"`
	Handoff             *uiSessionHandoff     `json:"handoff"`
	TakeoverOf          *uiSessionTakeoverOf  `json:"takeover_of"`
	AutoHandoffExcluded bool                  `json:"auto_handoff_excluded"`
}

// uiSessionsListResponse is the top-level GET /api/v3/ui/sessions payload.
type uiSessionsListResponse struct {
	Sessions       []uiSessionItem `json:"sessions"`
	Open           int             `json:"open"`
	Ended          int             `json:"ended"`
	EndedSinceDays int             `json:"ended_since_days"`
	Active         bool            `json:"active"`
	AutoHandoff    any             `json:"auto_handoff"`
}

// sessionBillingTierPtr exposes a typed billing tier as a string, nil when unset.
func sessionBillingTierPtr(t domain.BillingTier) *string {
	if t == "" {
		return nil
	}
	v := string(t)
	return &v
}

// sessionPresenceFields extracts the presence-related fields of a session row.
func buildUISessionPresenceFields(presPtr *ports.SessionPresence) (*bool, *time.Time, any, any, *time.Time) {
	if presPtr == nil {
		return nil, nil, nil, nil, nil
	}
	var presVal, presNote any
	if presPtr.Presence != "" {
		presVal = presPtr.Presence
	}
	if presPtr.PresenceNote != "" {
		presNote = presPtr.PresenceNote
	}
	return presPtr.InTurn, presPtr.LastPulseAt, presVal, presNote, presPtr.PresenceAt
}
