package domain

import "math"

// AutoHandoffContextMaxRatio caps the effective automatic-handoff threshold at
// a fraction of the session's known context window so smaller windows (e.g.
// 200k tokens) trigger a relay before saturating even when the user's global
// absolute threshold is higher.
const AutoHandoffContextMaxRatio = 0.80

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
