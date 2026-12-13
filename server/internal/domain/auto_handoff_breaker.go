package domain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// AutoHandoffMaxAbandons is the number of abandoned automatic handoffs after
// which a session is suspended from further automatic relays. The operator
// can lift the suspension; the next abandonment suspends it again.
const (
	AutoHandoffMaxAbandons           = 2
	AutoHandoffBreakerIncidentReason = "auto_handoff_breaker_tripped"
	AutoHandoffReenableActionKind    = "reenable_auto_handoff"
)

// AutoHandoffReenableAction describes the operator API action that re-enables
// automatic handoffs for a session after the circuit breaker tripped.
type AutoHandoffReenableAction struct {
	Kind   string         `json:"kind"`
	Method string         `json:"method"`
	Path   string         `json:"path"`
	Body   map[string]any `json:"body"`
}

// BuildAutoHandoffBreakerIncident constructs the persisted incident emitted
// when the automatic-succession circuit breaker suspends a session.
func BuildAutoHandoffBreakerIncident(
	sessionID int64,
	ownerUserID *int64,
	machine, agent, sessionCode, tool, label string,
	abandonedAutoHandoffs int,
	now time.Time,
) ConnectorIncident {
	msg := TruncateIncidentMessage(HandoffLineAutoSuspended(label, abandonedAutoHandoffs))
	details, _ := json.Marshal(map[string]any{
		"reason":         AutoHandoffBreakerIncidentReason,
		"session_id":     sessionID,
		"session_code":   strings.TrimSpace(sessionCode),
		"abandoned_auto": abandonedAutoHandoffs,
		"action": AutoHandoffReenableAction{
			Kind:   AutoHandoffReenableActionKind,
			Method: "PUT",
			Path:   fmt.Sprintf("/api/v3/ui/sessions/%d/auto-handoff", sessionID),
			Body: map[string]any{
				"excluded": false,
			},
		},
	})
	ts := now.UTC()
	return ConnectorIncident{
		Kind:        IncidentKindAutoHandoffSuspended,
		Severity:    IncidentSeverityError,
		Machine:     strings.TrimSpace(machine),
		OwnerUserID: ownerUserID,
		Agent:       strings.TrimSpace(agent),
		SessionCode: strings.TrimSpace(sessionCode),
		Tool:        strings.TrimSpace(tool),
		Message:     msg,
		Details:     TruncateIncidentDetails(details),
		OccurredAt:  ts,
		CreatedAt:   ts,
	}
}

// AutoHandoffBreakerTripped reports whether a session that abandoned
// abandonedAutoHandoffs automatic relays must stop receiving new ones. A
// completed handoff already blocks later automatic relays for its session,
// so the count needs no reset: while relays keep failing, every new one
// follows another abandonment.
func AutoHandoffBreakerTripped(abandonedAutoHandoffs int) bool {
	return abandonedAutoHandoffs >= AutoHandoffMaxAbandons
}

// HandoffLineAutoSuspended builds the system line posted in a session's
// threads when its automatic handoffs are suspended after repeated failures.
func HandoffLineAutoSuspended(label string, abandonedAutoHandoffs int) string {
	return fmt.Sprintf(
		"Automatic handoffs for %s are suspended after %d failed attempts; the operator can re-enable them.",
		label, abandonedAutoHandoffs,
	)
}

// LaunchActionDeclaredSession extracts the session identifier that a launch
// action reported in its result, as text. It returns "" when the result
// carries none: the launch produced no session to relay to.
func LaunchActionDeclaredSession(actionResult []byte) string {
	trimmed := bytes.TrimSpace(actionResult)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return ""
	}
	var res map[string]any
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	if err := dec.Decode(&res); err != nil {
		return ""
	}
	switch v := res["session_id"].(type) {
	case string:
		return strings.TrimSpace(v)
	case json.Number:
		return v.String()
	default:
		return ""
	}
}

// LaunchCompletedWithoutSession reports whether a finished launch action
// failed its handoff by never declaring a successor session: the relay has
// nothing left to wait for and must be abandoned at once, not on its
// deadline.
func LaunchCompletedWithoutSession(actionState string, actionResult []byte) bool {
	return actionState == ActionStateDone && LaunchActionDeclaredSession(actionResult) == ""
}
