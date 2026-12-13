package domain

import "math"

// AutoHandoffContextMaxRatio caps the effective automatic-handoff threshold at
// a fraction of the session's known context window so smaller windows (e.g.
// 200k tokens) trigger a relay before saturating even when the user's global
// absolute threshold is higher.
const (
	AutoHandoffContextMaxRatio = 0.80
	AutoHandoffInTurnFactor    = 1.30
	AutoHandoffInTurnMaxRatio  = 0.95
)

// AutoHandoffEffectiveThreshold returns the token count at which an automatic
// handoff triggers for a session.
//
// When contextMax is known (*contextMax > 0), the returned threshold is
// min(globalThreshold, round(AutoHandoffContextMaxRatio * *contextMax)),
// clamped to at least 1. When contextMax is nil or non-positive (unknown
// window), globalThreshold is returned unchanged. A non-positive
// globalThreshold returns 0.
func AutoHandoffEffectiveThreshold(globalThreshold int, contextMax *int) int {
	if globalThreshold <= 0 {
		return 0
	}
	if contextMax == nil || *contextMax <= 0 {
		return globalThreshold
	}
	relativeCap := int(math.Round(float64(*contextMax) * AutoHandoffContextMaxRatio))
	if relativeCap < 1 {
		relativeCap = 1
	}
	if relativeCap < globalThreshold {
		return relativeCap
	}
	return globalThreshold
}

// AutoHandoffInTurnCap returns the emergency token ceiling above which an
// automatic handoff may interrupt an active turn (InTurn == true).
//
// By default the ceiling is effectiveThreshold * AutoHandoffInTurnFactor
// (1.3x). When contextMax is known (*contextMax > 0), the ceiling is also
// capped at AutoHandoffInTurnMaxRatio * *contextMax (0.95x) so smaller windows
// where 1.3 * 0.80 = 1.04 > 1.0 still trigger an emergency handoff before
// saturating.
func AutoHandoffInTurnCap(effectiveThreshold int, contextMax *int) float64 {
	if effectiveThreshold <= 0 {
		return 0
	}
	capVal := float64(effectiveThreshold) * AutoHandoffInTurnFactor
	if contextMax != nil && *contextMax > 0 {
		windowCap := float64(*contextMax) * AutoHandoffInTurnMaxRatio
		if windowCap < capVal {
			capVal = windowCap
		}
	}
	return capVal
}
