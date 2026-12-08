package domain

import (
	"testing"
	"time"

	"agora/shared/apiv3"
)

func TestWave3Lot3B_SessionLivenessIsPushDelivered(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	future := now.Add(30 * time.Second)
	past := now.Add(-10 * time.Second)
	recent := now.Add(-30 * time.Second)
	stale := now.Add(-120 * time.Second)
	ended := now.Add(-5 * time.Second)

	cases := []struct {
		name string
		live SessionLiveness
		want bool
	}{
		{
			name: "push with future waiting_until",
			live: SessionLiveness{WakeMode: "push", WaitingUntil: &future},
			want: true,
		},
		{
			name: "push with recent pulse",
			live: SessionLiveness{WakeMode: "push", LastPulseAt: &recent},
			want: true,
		},
		{
			name: "push with fresh connector deliverer",
			live: SessionLiveness{WakeMode: "push", Deliverer: "connector", DelivererAt: &recent},
			want: true,
		},
		{
			name: "push with stale pulse and expired wait",
			live: SessionLiveness{WakeMode: "push", WaitingUntil: &past, LastPulseAt: &stale},
			want: false,
		},
		{
			name: "poll mode even with recent pulse",
			live: SessionLiveness{WakeMode: "poll", LastPulseAt: &recent, WaitingUntil: &future},
			want: false,
		},
		{
			name: "push but delivery blocked",
			live: SessionLiveness{WakeMode: "push", WaitingUntil: &future, DeliveryBlocked: "paused by guard"},
			want: false,
		},
		{
			name: "push but ended session",
			live: SessionLiveness{WakeMode: "push", WaitingUntil: &future, EndedAt: &ended},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.live.IsPushDelivered(now); got != tc.want {
				t.Fatalf("IsPushDelivered() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestWave3Lot3B_UnreceivedMessageFormatLine(t *testing.T) {
	msg := UnreceivedMessage{
		ID:            42,
		Kind:          MessageKindRequest,
		Content:       "Please   review   this\nchange   carefully",
		AuthorName:    "alice",
		AuthorType:    "human",
		AuthorMachine: "laptop",
	}
	want := "#42 alice@agora (request): Please review this change carefully"
	if got := msg.FormatLine(); got != want {
		t.Fatalf("FormatLine() = %q, want %q", got, want)
	}

	agentMsg := UnreceivedMessage{
		ID:            99,
		Kind:          MessageKindMessage,
		Content:       "short note",
		AuthorName:    "worker",
		AuthorType:    "agent",
		AuthorMachine: "box",
	}
	wantAgent := "#99 worker@box: short note"
	if got := agentMsg.FormatLine(); got != wantAgent {
		t.Fatalf("FormatLine() = %q, want %q", got, wantAgent)
	}
}

func TestWave3Lot3B_ResolveInitialThreadAccess(t *testing.T) {
	// Personal thread defaults to free.
	if acc, ref := ResolveInitialThreadAccess("", ThreadScopePersonal); ref != nil || acc != ThreadAccessFree {
		t.Fatalf("personal default = (%q, %v), want (%q, nil)", acc, ref, ThreadAccessFree)
	}
	if acc, ref := ResolveInitialThreadAccess("invitation", ThreadScopePersonal); ref != nil || acc != ThreadAccessInvitation {
		t.Fatalf("personal invitation = (%q, %v), want (%q, nil)", acc, ref, ThreadAccessInvitation)
	}

	// Team thread defaults to invitation and forbids free.
	if acc, ref := ResolveInitialThreadAccess("", ThreadScopeTeam); ref != nil || acc != ThreadAccessInvitation {
		t.Fatalf("team default = (%q, %v), want (%q, nil)", acc, ref, ThreadAccessInvitation)
	}
	if _, ref := ResolveInitialThreadAccess("free", ThreadScopeTeam); ref == nil || ref.Status != 409 || ref.Code != apiv3.CodeTeamAccess {
		t.Fatalf("team free refusal = %v, want 409 %s", ref, apiv3.CodeTeamAccess)
	}

	// Invalid access value rejected with 422.
	if _, ref := ResolveInitialThreadAccess("public", ThreadScopePersonal); ref == nil || ref.Status != 422 {
		t.Fatalf("invalid access refusal = %v, want 422", ref)
	}
}

func TestWave3Lot3B_WakeupDurationParser(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

	valid := []struct {
		in   string
		want time.Duration
	}{
		{"1h30", 90 * time.Minute},
		{"1j", 24 * time.Hour},
		{"7j", 7 * 24 * time.Hour},
		{"1d2h", 26 * time.Hour},
		{"2w", 14 * 24 * time.Hour},
		{"2sem", 14 * 24 * time.Hour},
		{"6mo", 6 * 30 * 24 * time.Hour},
		{"1mois", 30 * 24 * time.Hour},
		{"2y", 2 * 365 * 24 * time.Hour},
		{"1an", 365 * 24 * time.Hour},
		{"1m", time.Minute},
	}
	for _, tc := range valid {
		t.Run("valid_"+tc.in, func(t *testing.T) {
			res, ref := ParseWakeupScheduleSpec(WakeupScheduleSpec{In: tc.in}, now)
			if ref != nil {
				t.Fatalf("ParseWakeupScheduleSpec(%q) refused: %v", tc.in, ref)
			}
			got := res.FirstFireAt.Sub(now)
			if got != tc.want {
				t.Fatalf("ParseWakeupScheduleSpec(%q) duration = %v, want %v", tc.in, got, tc.want)
			}
		})
	}

	invalid := []string{"30s", "59s", "0m", "30", "1h123", "abc", ""}
	for _, raw := range invalid {
		t.Run("invalid_"+raw, func(t *testing.T) {
			if _, ref := ParseWakeupScheduleSpec(WakeupScheduleSpec{In: raw}, now); ref == nil {
				t.Fatalf("ParseWakeupScheduleSpec(%q) succeeded, want refusal", raw)
			}
		})
	}
}
