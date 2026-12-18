package domain

import "testing"

func TestIsFirstThread(t *testing.T) {
	t.Parallel()
	if !IsFirstThread(false) {
		t.Error("no thread yet: IsFirstThread(false) = false, want true")
	}
	if IsFirstThread(true) {
		t.Error("a thread already exists: IsFirstThread(true) = true, want false")
	}
}

func TestLaunchMachineBlocker(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name          string
		alive         bool
		installations int
		hasOffer      bool
		want          string
	}{
		{"connected, no agent installed", true, 0, false, LaunchBlockerConnectedNoAgent},
		{"connected, tools unaccepted", true, 2, false, LaunchBlockerConnectedNoTool},
		{"connected with an offer", true, 0, true, ""},
		{"offline, no agent", false, 0, false, ""},
		{"offline, tools unaccepted", false, 2, false, ""},
	}
	for _, tc := range cases {
		if got := LaunchMachineBlocker(tc.alive, tc.installations, tc.hasOffer); got != tc.want {
			t.Errorf("%s: LaunchMachineBlocker(%v, %d, %v) = %q, want %q", tc.name, tc.alive, tc.installations, tc.hasOffer, got, tc.want)
		}
	}
}
