package domain

import (
	"testing"
	"time"
)

func TestDeliverySessionStateDeliveryHeld(t *testing.T) {
	now := time.Now()
	cases := map[string]struct {
		st   DeliverySessionState
		want bool
	}{
		"open":                   {DeliverySessionState{}, false},
		"switching subscription": {DeliverySessionState{HeldAt: &now}, true},
		"subscription suspended": {DeliverySessionState{Suspended: true}, true},
		"credit paused":          {DeliverySessionState{CreditPaused: true}, true},
	}
	for name, tc := range cases {
		if got := tc.st.DeliveryHeld(); got != tc.want {
			t.Errorf("%s: DeliveryHeld() = %v, want %v", name, got, tc.want)
		}
	}
}
