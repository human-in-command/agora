package httpapi

import (
	"testing"
	"time"

	"agora/server/internal/ports"
)

func TestSessionWorkingVsBackgroundJob(t *testing.T) {
	now := time.Date(2026, 12, 7, 16, 0, 0, 0, time.UTC)
	fresh := now.Add(-30 * time.Second)
	stale := now.Add(-activityStaleWindow - time.Minute)
	trueVal := true
	falseVal := false

	cases := []struct {
		name        string
		pres        *ports.SessionPresence
		wantWorking bool
		wantBgJob   bool
	}{
		{
			name:        "nil presence",
			pres:        nil,
			wantWorking: false,
			wantBgJob:   false,
		},
		{
			name: "active working state",
			pres: &ports.SessionPresence{
				LastSeenAt:    fresh,
				ActivityState: "working",
				ActivityAt:    &fresh,
			},
			wantWorking: true,
			wantBgJob:   false,
		},
		{
			name: "active in_turn",
			pres: &ports.SessionPresence{
				LastSeenAt: fresh,
				InTurn:     &trueVal,
			},
			wantWorking: true,
			wantBgJob:   false,
		},
		{
			name: "alive_busy pulse",
			pres: &ports.SessionPresence{
				LastSeenAt:  fresh,
				PulseState:  "alive_busy",
				LastPulseAt: &fresh,
			},
			wantWorking: true,
			wantBgJob:   false,
		},
		{
			name: "explicit busy presence",
			pres: &ports.SessionPresence{
				LastSeenAt: fresh,
				Presence:   "busy",
				PresenceAt: &fresh,
			},
			wantWorking: true,
			wantBgJob:   false,
		},
		{
			name: "idle with french background job detail",
			pres: &ports.SessionPresence{
				LastSeenAt:     fresh,
				InTurn:         &falseVal,
				ActivityState:  "idle",
				ActivityDetail: "job de fond",
				ActivityAt:     &fresh,
			},
			wantWorking: false,
			wantBgJob:   true,
		},
		{
			name: "idle with english background job detail",
			pres: &ports.SessionPresence{
				LastSeenAt:     fresh,
				InTurn:         &falseVal,
				ActivityState:  "idle",
				ActivityDetail: "background job",
				ActivityAt:     &fresh,
			},
			wantWorking: false,
			wantBgJob:   true,
		},
		{
			name: "stale background job is ignored",
			pres: &ports.SessionPresence{
				LastSeenAt:     stale,
				ActivityState:  "idle",
				ActivityDetail: "job de fond",
				ActivityAt:     &stale,
			},
			wantWorking: false,
			wantBgJob:   false,
		},
		{
			name: "working takes precedence over background job detail",
			pres: &ports.SessionPresence{
				LastSeenAt:     fresh,
				ActivityState:  "working",
				ActivityDetail: "job de fond",
				ActivityAt:     &fresh,
			},
			wantWorking: true,
			wantBgJob:   false,
		},
		{
			name: "idle without detail",
			pres: &ports.SessionPresence{
				LastSeenAt:    fresh,
				ActivityState: "idle",
				ActivityAt:    &fresh,
			},
			wantWorking: false,
			wantBgJob:   false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isSessionWorking(now, tc.pres); got != tc.wantWorking {
				t.Fatalf("isSessionWorking() = %v, want %v", got, tc.wantWorking)
			}
			if got := isSessionBackgroundJob(now, tc.pres); got != tc.wantBgJob {
				t.Fatalf("isSessionBackgroundJob() = %v, want %v", got, tc.wantBgJob)
			}
		})
	}
}
