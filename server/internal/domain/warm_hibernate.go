package domain

import (
	"fmt"
	"strings"
	"time"

	"agora/shared/apiv3"
)

// Warm hibernation defaults and validation bounds.
const (
	WarmHibernateDefaultEnabled          = false
	WarmHibernateDefaultIdleMinutes      = 45
	WarmHibernateMinIdleMinutes          = 10
	WarmHibernateMaxIdleMinutes          = 240
	WarmHibernateDefaultContextMin       = 50000
	WarmHibernateMinContextMin           = 10000
	WarmHibernateMaxContextMin           = 500000
	WarmHibernateDefaultFallbackRequests = 15
	WarmHibernateMinFallbackRequests     = 1
	WarmHibernateMaxFallbackRequests     = 10000
	WarmHibernateDefaultFallbackTokens   = int64(150000)
	WarmHibernateMinFallbackTokens       = int64(1000)
	WarmHibernateMaxFallbackTokens       = int64(100000000)
	WarmHibernateMaxAbandons             = 2
	WarmHibernateAbandonCooldown         = time.Hour
)

// WarmHibernateSettings holds the per-owner configuration for warm hibernation
// of idle sessions.
type WarmHibernateSettings struct {
	Enabled          bool
	IdleMinutes      int
	ContextMin       int
	FallbackRequests *int
	FallbackTokens   *int64
}

// DefaultWarmHibernateSettings returns the conservative defaults (disabled).
func DefaultWarmHibernateSettings() WarmHibernateSettings {
	return WarmHibernateSettings{
		Enabled:     WarmHibernateDefaultEnabled,
		IdleMinutes: WarmHibernateDefaultIdleMinutes,
		ContextMin:  WarmHibernateDefaultContextMin,
	}
}

// EffectiveIdleMinutes returns IdleMinutes or the default when unset.
func (s WarmHibernateSettings) EffectiveIdleMinutes() int {
	if s.IdleMinutes <= 0 {
		return WarmHibernateDefaultIdleMinutes
	}
	return s.IdleMinutes
}

// EffectiveContextMin returns ContextMin or the default when unset.
func (s WarmHibernateSettings) EffectiveContextMin() int {
	if s.ContextMin <= 0 {
		return WarmHibernateDefaultContextMin
	}
	return s.ContextMin
}

// EffectiveFallbackRequests returns the configured fallback request floor or
// the default when nil/non-positive.
func (s WarmHibernateSettings) EffectiveFallbackRequests() int {
	if s.FallbackRequests != nil && *s.FallbackRequests > 0 {
		return *s.FallbackRequests
	}
	return WarmHibernateDefaultFallbackRequests
}

// EffectiveFallbackTokens returns the configured fallback cumulative token
// floor or the default when nil/non-positive.
func (s WarmHibernateSettings) EffectiveFallbackTokens() int64 {
	if s.FallbackTokens != nil && *s.FallbackTokens > 0 {
		return *s.FallbackTokens
	}
	return WarmHibernateDefaultFallbackTokens
}

// ValidateWarmHibernateSettingsUpdate validates optional operator setting
// overrides for warm hibernation, returning a structured 422 error on the first
// out-of-range value.
func ValidateWarmHibernateSettingsUpdate(idleMinutes, contextMin, fallbackRequests *int, fallbackTokens *int64) error {
	if idleMinutes != nil && (*idleMinutes < WarmHibernateMinIdleMinutes || *idleMinutes > WarmHibernateMaxIdleMinutes) {
		return InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("warm_hibernate_idle_minutes must be between %d and %d.", WarmHibernateMinIdleMinutes, WarmHibernateMaxIdleMinutes),
			fmt.Sprintf("Choose an idle delay between %d and %d minutes.", WarmHibernateMinIdleMinutes, WarmHibernateMaxIdleMinutes),
			apiv3.FieldProblem{Name: "warm_hibernate_idle_minutes", Problem: "out of range"},
		)
	}
	if contextMin != nil && (*contextMin < WarmHibernateMinContextMin || *contextMin > WarmHibernateMaxContextMin) {
		return InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("warm_hibernate_context_min must be between %d and %d.", WarmHibernateMinContextMin, WarmHibernateMaxContextMin),
			fmt.Sprintf("Choose a context floor between %d and %d tokens.", WarmHibernateMinContextMin, WarmHibernateMaxContextMin),
			apiv3.FieldProblem{Name: "warm_hibernate_context_min", Problem: "out of range"},
		)
	}
	if fallbackRequests != nil && (*fallbackRequests < WarmHibernateMinFallbackRequests || *fallbackRequests > WarmHibernateMaxFallbackRequests) {
		return InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("warm_hibernate_fallback_requests must be between %d and %d.", WarmHibernateMinFallbackRequests, WarmHibernateMaxFallbackRequests),
			fmt.Sprintf("Choose a fallback request count between %d and %d.", WarmHibernateMinFallbackRequests, WarmHibernateMaxFallbackRequests),
			apiv3.FieldProblem{Name: "warm_hibernate_fallback_requests", Problem: "out of range"},
		)
	}
	if fallbackTokens != nil && (*fallbackTokens < WarmHibernateMinFallbackTokens || *fallbackTokens > WarmHibernateMaxFallbackTokens) {
		return InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("warm_hibernate_fallback_tokens must be between %d and %d.", WarmHibernateMinFallbackTokens, WarmHibernateMaxFallbackTokens),
			fmt.Sprintf("Choose a fallback token floor between %d and %d.", WarmHibernateMinFallbackTokens, WarmHibernateMaxFallbackTokens),
			apiv3.FieldProblem{Name: "warm_hibernate_fallback_tokens", Problem: "out of range"},
		)
	}
	return nil
}

// WarmHibernateCandidate describes the observable state of a live session
// evaluated for warm hibernation.
type WarmHibernateCandidate struct {
	SessionID             int64
	SessionEnded          bool
	AutoSuccessorExcluded bool
	LaunchedByAgora       bool
	HasActiveHandoff      bool
	AlreadyRelayed        bool
	HasPendingTerminate   bool
	HasOpenThread         bool
	InTurn                bool
	// DeliverySkipReason: when non-empty, delivery to this session is not
	// possible right now (WarmHibernateDeliverySkipReason); hibernation waits.
	DeliverySkipReason       string
	AbandonedHibernateCount  int
	LastAbandonedHibernateAt *time.Time
	LastActivityAt           time.Time
	MetricNature             string // "fill", "cumulative", or ""
	ContextUsed              *int
	TokensRequestCount       *int
	ActivityCumulativeToks   int64 // SUM(input_tokens + output_tokens + cache_write_tokens) since started_at
}

// WarmHibernateDecision is the pure result of evaluating a session for warm
// hibernation.
type WarmHibernateDecision struct {
	Eligible         bool
	SkipReason       string
	FloorKind        string // "fill", "fallback_requests", or "fallback_tokens"
	Reason           string
	TriggerContext   *int
	TriggerThreshold *int
}

// EvaluateWarmHibernate decides whether a session should trigger a warm
// hibernation handoff at time now.
func EvaluateWarmHibernate(settings WarmHibernateSettings, cand WarmHibernateCandidate, now time.Time) WarmHibernateDecision {
	if !settings.Enabled {
		return WarmHibernateDecision{SkipReason: "disabled"}
	}
	if cand.SessionEnded {
		return WarmHibernateDecision{SkipReason: "session_ended"}
	}
	if cand.AutoSuccessorExcluded {
		return WarmHibernateDecision{SkipReason: "excluded"}
	}
	if !cand.LaunchedByAgora {
		return WarmHibernateDecision{SkipReason: "not_launched_by_agora"}
	}
	if cand.HasActiveHandoff {
		return WarmHibernateDecision{SkipReason: "active_handoff"}
	}
	if cand.AlreadyRelayed {
		return WarmHibernateDecision{SkipReason: "already_relayed"}
	}
	if cand.HasPendingTerminate {
		return WarmHibernateDecision{SkipReason: "pending_terminate"}
	}
	if !cand.HasOpenThread {
		return WarmHibernateDecision{SkipReason: "no_open_thread"}
	}
	if cand.InTurn {
		return WarmHibernateDecision{SkipReason: "in_turn"}
	}
	if r := strings.TrimSpace(cand.DeliverySkipReason); r != "" {
		return WarmHibernateDecision{SkipReason: r}
	}
	if cand.AbandonedHibernateCount >= WarmHibernateMaxAbandons {
		return WarmHibernateDecision{SkipReason: "hibernate_breaker_tripped"}
	}
	if cand.LastAbandonedHibernateAt != nil && now.Before(cand.LastAbandonedHibernateAt.Add(WarmHibernateAbandonCooldown)) {
		return WarmHibernateDecision{SkipReason: "hibernate_abandon_cooldown"}
	}
	idleMin := settings.EffectiveIdleMinutes()
	if cand.LastActivityAt.IsZero() || now.Sub(cand.LastActivityAt) < time.Duration(idleMin)*time.Minute {
		return WarmHibernateDecision{SkipReason: "not_idle_enough"}
	}

	// Reliable fill gauge: trust context_used directly without falling back.
	if strings.EqualFold(strings.TrimSpace(cand.MetricNature), "fill") && cand.ContextUsed != nil {
		ctxMin := settings.EffectiveContextMin()
		if *cand.ContextUsed >= ctxMin {
			ctxVal := *cand.ContextUsed
			threshVal := ctxMin
			return WarmHibernateDecision{
				Eligible:         true,
				FloorKind:        "fill",
				Reason:           fmt.Sprintf("Warm hibernation: idle >= %dm with context %d >= %d tokens.", idleMin, ctxVal, threshVal),
				TriggerContext:   &ctxVal,
				TriggerThreshold: &threshVal,
			}
		}
		return WarmHibernateDecision{SkipReason: "below_floor"}
	}

	// Fallback floor for tools without a reliable fill gauge (including ZDR tools).
	reqFloor := settings.EffectiveFallbackRequests()
	if cand.TokensRequestCount != nil && *cand.TokensRequestCount >= reqFloor {
		return WarmHibernateDecision{
			Eligible:  true,
			FloorKind: "fallback_requests",
			Reason:    fmt.Sprintf("Warm hibernation: idle >= %dm with %d requests >= %d fallback floor.", idleMin, *cand.TokensRequestCount, reqFloor),
		}
	}

	tokFloor := settings.EffectiveFallbackTokens()
	if cand.ActivityCumulativeToks >= tokFloor {
		return WarmHibernateDecision{
			Eligible:  true,
			FloorKind: "fallback_tokens",
			Reason:    fmt.Sprintf("Warm hibernation: idle >= %dm with %d cumulative tokens >= %d fallback floor.", idleMin, cand.ActivityCumulativeToks, tokFloor),
		}
	}

	return WarmHibernateDecision{SkipReason: "below_floor"}
}

// WarmHibernateDeliverySkipReason reports why delivery to a session is not
// possible right now, mirroring the delivery contract of the connector
// runtime; empty when the session is deliverable.
func WarmHibernateDeliverySkipReason(st DeliverySessionState) string {
	switch {
	case st.EndedAt != nil:
		return "session_ended"
	case st.CreditPaused:
		return "delivery_credit_paused"
	case st.Suspended:
		return "delivery_suspended"
	case st.HeldAt != nil:
		return "delivery_held"
	case strings.TrimSpace(st.DeliveryBlocked) != "":
		return "delivery_blocked"
	case st.Deliverer != "connector":
		return "delivery_unavailable"
	default:
		return ""
	}
}
