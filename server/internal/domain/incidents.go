package domain

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"
)

const (
	IncidentKindShimError            = "shim_error"
	IncidentKindHookFailure          = "hook_failure"
	IncidentKindEmptyTurn            = "empty_turn"
	IncidentKindWakeFailure          = "wake_failure"
	IncidentKindSessionStuck         = "session_stuck"
	IncidentKindHealthAlert          = "health_alert"
	IncidentKindAutoHandoffSuspended = "auto_handoff_suspended"
	IncidentKindConfigDrift          = "config_drift"
	IncidentKindOther                = "other"

	IncidentSeverityInfo     = "info"
	IncidentSeverityWarning  = "warning"
	IncidentSeverityError    = "error"
	IncidentSeverityCritical = "critical"

	StuckReasonBusyTimeout        = "busy_timeout"
	StuckReasonRepeatedFailures   = "repeated_failures"
	StuckReasonMessageNotReceived = "message_not_received"
	StuckReasonOther              = "other"

	MaxIncidentMessageRunes = 500
	MaxIncidentDetailsBytes = 4096
	MaxIncidentBatchSize    = 100
	DefaultIncidentLimit    = 50
	MaxIncidentLimit        = 200
)

// ConnectorIncident represents a single connector, hook, or stuck-session telemetry event.
type ConnectorIncident struct {
	ID          int64           `json:"id"`
	Kind        string          `json:"kind"`
	Severity    string          `json:"severity"`
	Machine     string          `json:"machine"`
	OwnerUserID *int64          `json:"-"`
	Agent       string          `json:"agent"`
	SessionCode string          `json:"session_code"`
	Tool        string          `json:"tool"`
	Message     string          `json:"message"`
	Details     json.RawMessage `json:"details"`
	OccurredAt  time.Time       `json:"occurred_at"`
	CreatedAt   time.Time       `json:"created_at"`
}

// IncidentFilter defines query parameters for listing connector incidents.
type IncidentFilter struct {
	Since       *time.Time
	Kind        string
	Severity    string
	SessionCode string
	OwnerUserID *int64
	Limit       int
}

// SessionIncidentCount aggregates recent failure incidents for a single session.
type SessionIncidentCount struct {
	SessionCode    string
	Agent          string
	Machine        string
	Tool           string
	Count          int
	LastOccurredAt time.Time
}

// NormalizeIncidentKind maps an arbitrary kind string into the strictly bounded
// Prometheus-safe vocabulary. Unknown values collapse to "other".
func NormalizeIncidentKind(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case IncidentKindShimError:
		return IncidentKindShimError
	case IncidentKindHookFailure:
		return IncidentKindHookFailure
	case IncidentKindEmptyTurn:
		return IncidentKindEmptyTurn
	case IncidentKindWakeFailure:
		return IncidentKindWakeFailure
	case IncidentKindSessionStuck:
		return IncidentKindSessionStuck
	case IncidentKindHealthAlert:
		return IncidentKindHealthAlert
	case IncidentKindAutoHandoffSuspended:
		return IncidentKindAutoHandoffSuspended
	case IncidentKindConfigDrift:
		return IncidentKindConfigDrift
	default:
		return IncidentKindOther
	}
}

// NormalizeIncidentSeverity maps an arbitrary severity string into the bounded set.
// Empty or unknown values default to "warning".
func NormalizeIncidentSeverity(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case IncidentSeverityInfo:
		return IncidentSeverityInfo
	case IncidentSeverityWarning:
		return IncidentSeverityWarning
	case IncidentSeverityError:
		return IncidentSeverityError
	case IncidentSeverityCritical:
		return IncidentSeverityCritical
	default:
		return IncidentSeverityWarning
	}
}

// NormalizeStuckReason maps a stuck-session trigger reason into a bounded label value.
func NormalizeStuckReason(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case StuckReasonBusyTimeout:
		return StuckReasonBusyTimeout
	case StuckReasonRepeatedFailures:
		return StuckReasonRepeatedFailures
	case StuckReasonMessageNotReceived:
		return StuckReasonMessageNotReceived
	default:
		return StuckReasonOther
	}
}

// TruncateIncidentMessage trims and truncates a message to at most MaxIncidentMessageRunes runes.
func TruncateIncidentMessage(msg string) string {
	s := strings.TrimSpace(msg)
	if len(s) <= MaxIncidentMessageRunes {
		return s
	}
	n := 0
	for i := range s {
		if n == MaxIncidentMessageRunes {
			return s[:i]
		}
		n++
	}
	return s
}

// TruncateIncidentDetails ensures details is valid JSON of at most MaxIncidentDetailsBytes bytes.
// Oversized payloads are replaced with a bounded JSON object preserving a preview snippet.
func TruncateIncidentDetails(raw json.RawMessage) json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return json.RawMessage(`{}`)
	}
	if !json.Valid(trimmed) {
		return json.RawMessage(`{}`)
	}
	if len(trimmed) <= MaxIncidentDetailsBytes {
		cp := make([]byte, len(trimmed))
		copy(cp, trimmed)
		return cp
	}

	previewLimit := 512
	preview := string(trimmed)
	if len(preview) > previewLimit {
		// Walk back to a valid UTF-8 rune boundary.
		preview = TruncateIncidentMessage(preview)
	}
	wrapped, err := json.Marshal(map[string]any{
		"truncated":      true,
		"original_bytes": len(trimmed),
		"preview":        preview,
	})
	if err != nil || len(wrapped) > MaxIncidentDetailsBytes {
		return json.RawMessage(`{"truncated":true}`)
	}
	return wrapped
}

// NormalizeIncidentLimit clamps a requested page limit into [1, MaxIncidentLimit].
func NormalizeIncidentLimit(limit int) int {
	if limit <= 0 {
		return DefaultIncidentLimit
	}
	if limit > MaxIncidentLimit {
		return MaxIncidentLimit
	}
	return limit
}
