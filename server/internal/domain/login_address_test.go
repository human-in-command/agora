package domain

import "testing"

func TestIsNewLoginAddress(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name         string
		priorSuccess bool
		seenBefore   bool
		want         bool
	}{
		{"first sign-in ever is the baseline, never new", false, false, false},
		{"first sign-in cannot have a seen address", false, true, false},
		{"known address again", true, true, false},
		{"unseen address after a history exists", true, false, true},
	}
	for _, tc := range cases {
		if got := IsNewLoginAddress(tc.priorSuccess, tc.seenBefore); got != tc.want {
			t.Errorf("%s: IsNewLoginAddress(%v, %v) = %v, want %v", tc.name, tc.priorSuccess, tc.seenBefore, got, tc.want)
		}
	}
}
