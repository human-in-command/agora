package httpapi

import (
	"strings"

	"agora/server/internal/domain"
)

type pulseResponseJSON struct {
	Items          []pulseAgentItemJSON    `json:"items"`
	Total          int                     `json:"total"`
	HasMore        bool                    `json:"has_more"`
	NextCursor     any                     `json:"next_cursor"`
	Machines       []pulseMachineJSON      `json:"machines"`
	WindowS        int                     `json:"window_s"`
	ExpireAfterH   int                     `json:"expire_after_h"`
	SessionsByType pulseSessionsByTypeJSON `json:"sessions_by_type"`
}

type pulseSessionsByTypeJSON struct {
	ZCode pulseZCodeSessionLimitsJSON `json:"zcode"`
}

type pulseZCodeSessionLimitsJSON struct {
	InactiveAfterMin float64 `json:"inactive_after_min"`
	ExpireAfterH     float64 `json:"expire_after_h"`
}

type pulseMachineJSON struct {
	Machine   string   `json:"machine"`
	Kind      string   `json:"kind"`
	Agents    []string `json:"agents"`
	Listening int      `json:"listening"`
}

type pulseAgentItemJSON struct {
	Handle          string             `json:"handle"`
	Name            string             `json:"name"`
	Machine         string             `json:"machine"`
	AgentType       string             `json:"agent_type"`
	Repo            string             `json:"repo"`
	CreatedAt       string             `json:"created_at"`
	LastSeenAt      string             `json:"last_seen_at"`
	State           string             `json:"state"`
	ThreadsListened int                `json:"threads_listened"`
	Sessions        []pulseSessionJSON `json:"sessions"`
	SessionsEnded   int                `json:"sessions_ended"`
}

type pulseWakeupJSON struct {
	Mode   string `json:"mode"`
	Source string `json:"source"`
	Yes    bool   `json:"yes"`
	Reason string `json:"reason"`
}

type pulseDisconnectionJSON struct {
	Text    string `json:"text"`
	Since   any    `json:"since"`
	Tool    string `json:"tool"`
	Machine string `json:"machine"`
}

type pulseDeliveryBlockedJSON struct {
	Reason string `json:"reason"`
	Since  any    `json:"since"`
}

type pulseHandoffStateJSON struct {
	State string `json:"state"`
}

// pulseAnswerJSON: why a session will not answer for now (#895) — one state,
// one reason, and the end of it or its start when the readings carry one.
type pulseAnswerJSON struct {
	Reason string `json:"reason"`
	Until  any    `json:"until"`
}

// pulseAnswerFrom: the answer to send, or nil when the session will answer.
func pulseAnswerFrom(a domain.SessionAnswer) *pulseAnswerJSON {
	if a.WillAnswer() || strings.TrimSpace(a.Reason) == "" {
		return nil
	}
	return &pulseAnswerJSON{Reason: a.Reason, Until: nullableTime(a.Until)}
}

type pulseSessionJSON struct {
	SessionID       int64                     `json:"session_id"`
	Code            string                    `json:"code"`
	Role            any                       `json:"role"`
	State           string                    `json:"state"`
	InTurn          *bool                     `json:"in_turn"`
	WakeMode        string                    `json:"wake_mode"`
	EffectiveMode   string                    `json:"effective_mode"`
	Wakeup          pulseWakeupJSON           `json:"wakeup"`
	Adapter         string                    `json:"adapter"`
	SessionKey      string                    `json:"session_key"`
	StartedAt       string                    `json:"started_at"`
	LastSeenAt      string                    `json:"last_seen_at"`
	LastPulseAt     any                       `json:"last_pulse_at"`
	PulseState      any                       `json:"pulse_state"`
	WaitingUntil    any                       `json:"waiting_until"`
	Deliverer       any                       `json:"deliverer"`
	LastReadAt      any                       `json:"last_read_at"`
	ThreadsListened int                       `json:"threads_listened"`
	RelaunchOf      any                       `json:"relaunch_of"`
	RelaunchState   string                    `json:"relaunch_state"`
	RelaunchOfCode  any                       `json:"relaunch_of_code"`
	PID             *int                      `json:"pid"`
	CWD             *string                   `json:"cwd"`
	Presence        any                       `json:"presence"`
	PresenceNote    any                       `json:"presence_note"`
	PresenceAt      any                       `json:"presence_at"`
	Metrics         any                       `json:"metrics"`
	End             any                       `json:"end"`
	Disconnection   *pulseDisconnectionJSON   `json:"disconnection"`
	DeliveryBlocked *pulseDeliveryBlockedJSON `json:"delivery_blocked"`
	Answer          *pulseAnswerJSON          `json:"answer"`
	Spaces          []string                  `json:"spaces"`
	AllSpaces       bool                      `json:"all_spaces"`
	Hibernated      *bool                     `json:"hibernated,omitempty"`
	Handoff         *pulseHandoffStateJSON    `json:"handoff,omitempty"`
	Machine         *string                   `json:"machine,omitempty"`
	ToolAccountID   *int64                    `json:"tool_account_id,omitempty"`
	Provider        *string                   `json:"provider,omitempty"`
	AccountLabel    *string                   `json:"account_label,omitempty"`
	Model           *string                   `json:"model,omitempty"`
}

// applyPulseOwnedQuadruplet is the typed counterpart of
// applyOwnedSessionQuadruplet for pulse session entries: it attaches the
// session's quadruplet metadata only when the viewer owns the session.
func applyPulseOwnedQuadruplet(
	dst *pulseSessionJSON,
	isOwned bool,
	machine string,
	toolAccountID *int64,
	provider string,
	accountLabel string,
	model *string,
) {
	if dst == nil || !isOwned {
		return
	}
	if m := strings.TrimSpace(machine); m != "" {
		dst.Machine = &m
	}
	if toolAccountID != nil && *toolAccountID > 0 {
		dst.ToolAccountID = toolAccountID
	}
	if p := strings.TrimSpace(provider); p != "" {
		dst.Provider = &p
	}
	if l := strings.TrimSpace(accountLabel); l != "" {
		dst.AccountLabel = &l
	}
	if model != nil {
		if mv := strings.TrimSpace(*model); mv != "" {
			dst.Model = &mv
		}
	}
}
