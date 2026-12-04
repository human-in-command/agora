// Package toolcompat provides a dependency-free SemVer parser and compatibility
// range evaluator for external CLI tools and adapters managed by Agora.
package toolcompat

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// ErrInvalidVersion indicates that a version string does not conform to
// Semantic Versioning 2.0.0 (with an optional leading "v").
var ErrInvalidVersion = errors.New("invalid semver version")

// Status classifies how an observed tool version compares to a declared tested
// compatibility range.
type Status string

const (
	StatusSupported Status = "supported"
	StatusBelowMin  Status = "below_min"
	StatusAboveMax  Status = "above_max"
	StatusUnknown   Status = "unknown"
)

// Version represents a parsed Semantic Versioning 2.0.0 version.
type Version struct {
	Major      int
	Minor      int
	Patch      int
	PreRelease string
	Build      string
}

// VersionRange declares an inclusive range [Min, Max] of tested tool versions.
// Either Min or Max may be empty to represent a half-open range, but at least
// one bound must be set for Evaluate to classify a version.
type VersionRange struct {
	Min string
	Max string
}

// ParseVersion parses a SemVer 2.0.0 string with an optional leading "v" prefix.
func ParseVersion(raw string) (Version, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return Version{}, fmt.Errorf("%w: empty string", ErrInvalidVersion)
	}
	s = strings.TrimPrefix(s, "v")
	if s == "" {
		return Version{}, fmt.Errorf("%w: %q", ErrInvalidVersion, raw)
	}

	var build string
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		build = s[idx+1:]
		s = s[:idx]
		if !isValidBuild(build) {
			return Version{}, fmt.Errorf("%w: invalid build metadata in %q", ErrInvalidVersion, raw)
		}
	}

	var preRelease string
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		preRelease = s[idx+1:]
		s = s[:idx]
		if !isValidPreRelease(preRelease) {
			return Version{}, fmt.Errorf("%w: invalid pre-release in %q", ErrInvalidVersion, raw)
		}
	}

	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return Version{}, fmt.Errorf("%w: expected major.minor.patch in %q", ErrInvalidVersion, raw)
	}

	major, err := parseNumericCore(parts[0])
	if err != nil {
		return Version{}, fmt.Errorf("%w: invalid major in %q", ErrInvalidVersion, raw)
	}
	minor, err := parseNumericCore(parts[1])
	if err != nil {
		return Version{}, fmt.Errorf("%w: invalid minor in %q", ErrInvalidVersion, raw)
	}
	patch, err := parseNumericCore(parts[2])
	if err != nil {
		return Version{}, fmt.Errorf("%w: invalid patch in %q", ErrInvalidVersion, raw)
	}

	return Version{
		Major:      major,
		Minor:      minor,
		Patch:      patch,
		PreRelease: preRelease,
		Build:      build,
	}, nil
}

// String formats the version in canonical SemVer form without a leading "v".
func (v Version) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d.%d.%d", v.Major, v.Minor, v.Patch)
	if v.PreRelease != "" {
		b.WriteByte('-')
		b.WriteString(v.PreRelease)
	}
	if v.Build != "" {
		b.WriteByte('+')
		b.WriteString(v.Build)
	}
	return b.String()
}

// Compare compares two semantic versions according to SemVer 2.0.0 precedence.
// Build metadata is ignored. It returns -1 if a < b, 0 if a == b, and +1 if a > b.
func Compare(a, b Version) int {
	if c := cmpInt(a.Major, b.Major); c != 0 {
		return c
	}
	if c := cmpInt(a.Minor, b.Minor); c != 0 {
		return c
	}
	if c := cmpInt(a.Patch, b.Patch); c != 0 {
		return c
	}
	return comparePreRelease(a.PreRelease, b.PreRelease)
}

// Evaluate checks an observed version string against a declared VersionRange.
// It returns StatusUnknown if the version or range bounds cannot be parsed, if
// the range has neither Min nor Max set, or if Min > Max.
func Evaluate(version string, r VersionRange) Status {
	v, err := ParseVersion(version)
	if err != nil {
		return StatusUnknown
	}

	hasMin := strings.TrimSpace(r.Min) != ""
	hasMax := strings.TrimSpace(r.Max) != ""
	if !hasMin && !hasMax {
		return StatusUnknown
	}

	var minV, maxV Version
	if hasMin {
		minV, err = ParseVersion(r.Min)
		if err != nil {
			return StatusUnknown
		}
	}
	if hasMax {
		maxV, err = ParseVersion(r.Max)
		if err != nil {
			return StatusUnknown
		}
	}
	if hasMin && hasMax && Compare(minV, maxV) > 0 {
		return StatusUnknown
	}

	if hasMin && Compare(v, minV) < 0 {
		return StatusBelowMin
	}
	if hasMax && Compare(v, maxV) > 0 {
		return StatusAboveMax
	}
	return StatusSupported
}

func parseNumericCore(s string) (int, error) {
	if s == "" {
		return 0, ErrInvalidVersion
	}
	if len(s) > 1 && s[0] == '0' {
		return 0, ErrInvalidVersion
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, ErrInvalidVersion
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, ErrInvalidVersion
	}
	return n, nil
}

func isValidPreRelease(s string) bool {
	if s == "" {
		return false
	}
	for _, id := range strings.Split(s, ".") {
		if id == "" || !isIdentifierChars(id) {
			return false
		}
		if isDigitsOnly(id) && len(id) > 1 && id[0] == '0' {
			return false
		}
	}
	return true
}

func isValidBuild(s string) bool {
	if s == "" {
		return false
	}
	for _, id := range strings.Split(s, ".") {
		if id == "" || !isIdentifierChars(id) {
			return false
		}
	}
	return true
}

func isIdentifierChars(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		isAlphaNum := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		if !isAlphaNum && c != '-' {
			return false
		}
	}
	return true
}

func isDigitsOnly(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func comparePreRelease(a, b string) int {
	if a == b {
		return 0
	}
	// A normal version has higher precedence than a pre-release version.
	if a == "" {
		return 1
	}
	if b == "" {
		return -1
	}

	aParts := strings.Split(a, ".")
	bParts := strings.Split(b, ".")
	n := len(aParts)
	if len(bParts) < n {
		n = len(bParts)
	}
	for i := 0; i < n; i++ {
		ap, bp := aParts[i], bParts[i]
		if ap == bp {
			continue
		}
		aNum := isDigitsOnly(ap)
		bNum := isDigitsOnly(bp)
		switch {
		case aNum && bNum:
			ai, aErr := strconv.Atoi(ap)
			bi, bErr := strconv.Atoi(bp)
			if aErr == nil && bErr == nil {
				return cmpInt(ai, bi)
			}
			// Fallback for arbitrarily large numeric identifiers: longer digit string is larger.
			if len(ap) != len(bp) {
				return cmpInt(len(ap), len(bp))
			}
			return strings.Compare(ap, bp)
		case aNum && !bNum:
			// Numeric identifiers always have lower precedence than non-numeric identifiers.
			return -1
		case !aNum && bNum:
			return 1
		default:
			return strings.Compare(ap, bp)
		}
	}
	return cmpInt(len(aParts), len(bParts))
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}
