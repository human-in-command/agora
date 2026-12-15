package apiv3

import "strings"

// CapabilityAbsenceKind classifies why a declared capability is absent.
type CapabilityAbsenceKind string

const (
	// CapabilityUnsupported indicates the adapter does not implement the capability.
	CapabilityUnsupported CapabilityAbsenceKind = "unsupported"
	// CapabilityNotApplicable indicates the capability does not apply to the
	// adapter's execution mode (e.g. interactive permissions on an autonomous
	// headless CLI, or host session listing when only spawned sessions exist).
	CapabilityNotApplicable CapabilityAbsenceKind = "not_applicable"
	// CapabilityUnavailable indicates the adapter implements the capability, but
	// a local, transient, or inventory precondition is currently unmet.
	CapabilityUnavailable CapabilityAbsenceKind = "unavailable"
)

// NormalizeCapabilityAbsenceKind returns the canonical CapabilityAbsenceKind for
// raw when it matches a known slug (trimmed, case-insensitive), or "" otherwise.
func NormalizeCapabilityAbsenceKind(raw string) CapabilityAbsenceKind {
	switch CapabilityAbsenceKind(strings.ToLower(strings.TrimSpace(raw))) {
	case CapabilityUnsupported:
		return CapabilityUnsupported
	case CapabilityNotApplicable:
		return CapabilityNotApplicable
	case CapabilityUnavailable:
		return CapabilityUnavailable
	default:
		return ""
	}
}
