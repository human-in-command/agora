package toolcompat

import (
	"errors"
	"testing"
)

func TestParseVersion(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		input   string
		want    Version
		wantStr string
		wantErr bool
	}{
		{
			name:    "basic release",
			input:   "1.2.3",
			want:    Version{Major: 1, Minor: 2, Patch: 3},
			wantStr: "1.2.3",
		},
		{
			name:    "leading v prefix and whitespace",
			input:   "  v0.14.2  ",
			want:    Version{Major: 0, Minor: 14, Patch: 2},
			wantStr: "0.14.2",
		},
		{
			name:    "prerelease and build metadata",
			input:   "2.0.0-rc.1+build.123",
			want:    Version{Major: 2, Minor: 0, Patch: 0, PreRelease: "rc.1", Build: "build.123"},
			wantStr: "2.0.0-rc.1+build.123",
		},
		{
			name:    "zeros allowed as single digit",
			input:   "0.0.0-0+001",
			want:    Version{Major: 0, Minor: 0, Patch: 0, PreRelease: "0", Build: "001"},
			wantStr: "0.0.0-0+001",
		},
		{name: "empty", input: "", wantErr: true},
		{name: "only v", input: "v", wantErr: true},
		{name: "missing patch", input: "1.2", wantErr: true},
		{name: "too many core segments", input: "1.2.3.4", wantErr: true},
		{name: "leading zero major", input: "01.2.3", wantErr: true},
		{name: "leading zero minor", input: "1.02.3", wantErr: true},
		{name: "leading zero patch", input: "1.2.03", wantErr: true},
		{name: "leading zero numeric prerelease", input: "1.2.3-01", wantErr: true},
		{name: "empty prerelease", input: "1.2.3-", wantErr: true},
		{name: "empty prerelease identifier", input: "1.2.3-alpha..1", wantErr: true},
		{name: "empty build metadata", input: "1.2.3+", wantErr: true},
		{name: "invalid character in prerelease", input: "1.2.3-alpha_1", wantErr: true},
		{name: "invalid character in build", input: "1.2.3+meta/1", wantErr: true},
		{name: "non-numeric core", input: "1.a.3", wantErr: true},
		{name: "negative number", input: "-1.2.3", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := ParseVersion(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ParseVersion(%q) = %+v, want error", tc.input, got)
				}
				if !errors.Is(err, ErrInvalidVersion) {
					t.Fatalf("ParseVersion(%q) err = %v, want ErrInvalidVersion", tc.input, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseVersion(%q) unexpected error: %v", tc.input, err)
			}
			if got != tc.want {
				t.Fatalf("ParseVersion(%q) = %+v, want %+v", tc.input, got, tc.want)
			}
			if got.String() != tc.wantStr {
				t.Fatalf("Version.String() = %q, want %q", got.String(), tc.wantStr)
			}
		})
	}
}

func TestCompare(t *testing.T) {
	t.Parallel()

	// Official SemVer 2.0.0 precedence ordering.
	ordered := []string{
		"1.0.0-alpha",
		"1.0.0-alpha.1",
		"1.0.0-alpha.beta",
		"1.0.0-beta",
		"1.0.0-beta.2",
		"1.0.0-beta.11",
		"1.0.0-rc.1",
		"1.0.0",
		"1.0.1",
		"1.1.0",
		"2.0.0",
	}

	for i := 0; i < len(ordered); i++ {
		va, err := ParseVersion(ordered[i])
		if err != nil {
			t.Fatalf("parse %q: %v", ordered[i], err)
		}
		if got := Compare(va, va); got != 0 {
			t.Fatalf("Compare(%s, %s) = %d, want 0", va, va, got)
		}
		for j := i + 1; j < len(ordered); j++ {
			vb, err := ParseVersion(ordered[j])
			if err != nil {
				t.Fatalf("parse %q: %v", ordered[j], err)
			}
			if got := Compare(va, vb); got != -1 {
				t.Fatalf("Compare(%s, %s) = %d, want -1", va, vb, got)
			}
			if got := Compare(vb, va); got != 1 {
				t.Fatalf("Compare(%s, %s) = %d, want 1", vb, va, got)
			}
		}
	}

	t.Run("build metadata ignored in precedence", func(t *testing.T) {
		t.Parallel()
		a, _ := ParseVersion("1.2.3+build.1")
		b, _ := ParseVersion("1.2.3+build.2")
		if got := Compare(a, b); got != 0 {
			t.Fatalf("Compare(%s, %s) = %d, want 0", a, b, got)
		}
	})
}

func TestEvaluate(t *testing.T) {
	t.Parallel()

	stdRange := VersionRange{Min: "1.2.0", Max: "2.4.9"}

	tests := []struct {
		name    string
		version string
		rng     VersionRange
		want    Status
	}{
		{name: "inside range", version: "1.5.0", rng: stdRange, want: StatusSupported},
		{name: "exact min boundary", version: "1.2.0", rng: stdRange, want: StatusSupported},
		{name: "exact max boundary", version: "2.4.9", rng: stdRange, want: StatusSupported},
		{name: "with leading v and build", version: "v1.2.0+git.abc", rng: stdRange, want: StatusSupported},
		{name: "below min patch", version: "1.1.99", rng: stdRange, want: StatusBelowMin},
		{name: "below min prerelease of min", version: "1.2.0-rc.1", rng: stdRange, want: StatusBelowMin},
		{name: "above max patch", version: "2.4.10", rng: stdRange, want: StatusAboveMax},
		{name: "above max major", version: "3.0.0", rng: stdRange, want: StatusAboveMax},
		{name: "prerelease of version above max", version: "2.5.0-alpha.1", rng: stdRange, want: StatusAboveMax},
		{name: "min only supported", version: "9.9.9", rng: VersionRange{Min: "1.0.0"}, want: StatusSupported},
		{name: "min only below", version: "0.9.9", rng: VersionRange{Min: "1.0.0"}, want: StatusBelowMin},
		{name: "max only supported", version: "0.1.0", rng: VersionRange{Max: "1.0.0"}, want: StatusSupported},
		{name: "max only above", version: "1.0.1", rng: VersionRange{Max: "1.0.0"}, want: StatusAboveMax},
		{name: "unparseable version", version: "nightly", rng: stdRange, want: StatusUnknown},
		{name: "empty version", version: "", rng: stdRange, want: StatusUnknown},
		{name: "empty range", version: "1.5.0", rng: VersionRange{}, want: StatusUnknown},
		{name: "invalid min bound", version: "1.5.0", rng: VersionRange{Min: "bad", Max: "2.0.0"}, want: StatusUnknown},
		{name: "invalid max bound", version: "1.5.0", rng: VersionRange{Min: "1.0.0", Max: "bad"}, want: StatusUnknown},
		{name: "inverted range", version: "1.5.0", rng: VersionRange{Min: "2.0.0", Max: "1.0.0"}, want: StatusUnknown},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := Evaluate(tc.version, tc.rng)
			if got != tc.want {
				t.Fatalf("Evaluate(%q, %+v) = %q, want %q", tc.version, tc.rng, got, tc.want)
			}
		})
	}
}
