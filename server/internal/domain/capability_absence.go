package domain

import (
	"strings"

	"agora/shared/apiv3"
)

// InferMissingCapabilityKind says whether an absent capability is absent for good (the
// adapter does not implement it: "unsupported") or for now (the adapter could, but a state
// such as a tool awaiting its owner's approval, an excluded tool or an unreachable
// connector stands in the way: "unavailable"), from the reason the connector gave.
func InferMissingCapabilityKind(reason string) apiv3.CapabilityAbsenceKind {
	r := strings.ToLower(strings.TrimSpace(reason))
	if r == "" {
		return apiv3.CapabilityUnavailable
	}
	if strings.Contains(r, "does not implement") ||
		strings.Contains(r, "n'implémente pas") ||
		strings.Contains(r, "not supported") {
		return apiv3.CapabilityUnsupported
	}
	if strings.HasPrefix(r, "not declared") ||
		strings.HasPrefix(r, "session has ended") ||
		strings.HasPrefix(r, "no account attached") ||
		strings.HasPrefix(r, "tool detected") ||
		strings.HasPrefix(r, "tool excluded") ||
		r == "tool_to_confirm" ||
		r == "tool_excluded" ||
		strings.HasPrefix(r, "no connector") ||
		strings.HasPrefix(r, "no deliverer") ||
		strings.HasPrefix(r, "no recent ") ||
		strings.HasPrefix(r, "unreadable ") ||
		strings.Contains(r, "not found") ||
		strings.Contains(r, "unreachable") ||
		strings.Contains(r, "hook missing") ||
		strings.Contains(r, "registry missing") ||
		strings.Contains(r, "rate limit") {
		return apiv3.CapabilityUnavailable
	}
	return apiv3.CapabilityUnsupported
}
