// SemVer compatibility contracts for CLI tool adapters.
package contract

import (
	"regexp"
	"strings"

	"agora/connector/internal/pyjson"
	"agora/shared/toolcompat"
)

// TestedRange is an optional interface implemented by tool adapters that
// declare the inclusive SemVer range of versions against which they have been
// tested. The connector evaluates an installed version against this range to
// surface non-blocking warnings in status output and future API payloads.
type TestedRange interface {
	TestedRange() toolcompat.VersionRange
}

// TestedRangePayload is the wire-ready representation of a tool adapter's
// tested SemVer bounds for local diagnostics and future /api/v3/ payloads.
type TestedRangePayload struct {
	Min string `json:"min,omitempty"`
	Max string `json:"max,omitempty"`
}

// Compatibility captures the SemVer compatibility evaluation of an observed
// tool version against an adapter's declared tested range.
type Compatibility struct {
	Status      toolcompat.Status  `json:"status"`
	TestedRange TestedRangePayload `json:"tested_range"`
}

// View returns the ordered JSON object form of the compatibility evaluation
// for local diagnostics and future /api/v3/ installation payloads, or nil when
// no compatibility evaluation was performed.
func (c Compatibility) View() *pyjson.Object {
	if c.Status == "" {
		return nil
	}
	r := pyjson.New()
	if c.TestedRange.Min != "" {
		r.Set("min", c.TestedRange.Min)
	}
	if c.TestedRange.Max != "" {
		r.Set("max", c.TestedRange.Max)
	}
	return pyjson.O("status", string(c.Status), "tested_range", r)
}

var calVerRe = regexp.MustCompile(`^v?([0-9]+)\.([0-9]+)\.([0-9]+)(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$`)

// NormalizeVersionForCompat converts calendar-dated version strings with
// zero-padded numeric components (such as "2026.05.20-2b5dd59" or
// "2026.12.01-2cce722") into canonical SemVer 2.0.0 form so toolcompat can
// evaluate them. Already-valid SemVer strings and unparseable values are
// returned unchanged.
func NormalizeVersionForCompat(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if _, err := toolcompat.ParseVersion(s); err == nil {
		return s
	}
	m := calVerRe.FindStringSubmatch(s)
	if m == nil {
		return s
	}
	major := stripLeadingZeros(m[1])
	minor := stripLeadingZeros(m[2])
	patch := stripLeadingZeros(m[3])
	return major + "." + minor + "." + patch + m[4] + m[5]
}

func stripLeadingZeros(digits string) string {
	trimmed := strings.TrimLeft(digits, "0")
	if trimmed == "" {
		return "0"
	}
	return trimmed
}

// EvaluateCompatibility evaluates an observed tool version against the
// adapter's declared TestedRange. When the adapter does not implement
// TestedRange, the zero Compatibility value is returned.
func EvaluateCompatibility(tool Tool, version string) Compatibility {
	tr, ok := tool.(TestedRange)
	if !ok {
		return Compatibility{}
	}
	r := tr.TestedRange()
	status := toolcompat.Evaluate(NormalizeVersionForCompat(version), r)
	return Compatibility{
		Status: status,
		TestedRange: TestedRangePayload{
			Min: r.Min,
			Max: r.Max,
		},
	}
}
