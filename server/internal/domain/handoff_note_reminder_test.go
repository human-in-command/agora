package domain

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestHandoffNoteReminderTimingConstants(t *testing.T) {
	if HandoffNoteReminderPostAckGuard != 15*time.Second {
		t.Fatalf("post-ack guard = %v, want 15s", HandoffNoteReminderPostAckGuard)
	}
	if HandoffNoteReminderIdleFallback != 90*time.Second {
		t.Fatalf("idle fallback = %v, want 90s", HandoffNoteReminderIdleFallback)
	}
	if HandoffNoteReminderGraceFloor != 3*time.Minute {
		t.Fatalf("grace floor = %v, want 3m", HandoffNoteReminderGraceFloor)
	}
}

func TestShouldRemindHandoffNote(t *testing.T) {
	ackedAt := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	busyAfterAck := ackedAt.Add(5 * time.Second)
	busyBeforeAck := ackedAt.Add(-time.Minute)
	remindedAt := ackedAt.Add(time.Minute)

	eligible := func() HandoffNoteReminderInput {
		return HandoffNoteReminderInput{
			State:             HandoffStateNote,
			NoteSignalAckedAt: &ackedAt,
			LastBusyAt:        &busyAfterAck,
			HasDeliverer:      true,
			Now:               ackedAt.Add(20 * time.Second),
		}
	}
	mut := func(in HandoffNoteReminderInput, f func(*HandoffNoteReminderInput)) HandoffNoteReminderInput {
		f(&in)
		return in
	}

	cases := []struct {
		name    string
		in      HandoffNoteReminderInput
		remind  bool
		trigger string
	}{
		{"turn end after ack past guard", eligible(), true, HandoffNoteReminderTriggerTurnEnd},
		{"busy exactly at ack", mut(eligible(), func(in *HandoffNoteReminderInput) {
			t := ackedAt
			in.LastBusyAt = &t
		}), true, HandoffNoteReminderTriggerTurnEnd},
		{"exactly at post-ack guard", mut(eligible(), func(in *HandoffNoteReminderInput) {
			in.Now = ackedAt.Add(HandoffNoteReminderPostAckGuard)
		}), true, HandoffNoteReminderTriggerTurnEnd},
		{"before post-ack guard", mut(eligible(), func(in *HandoffNoteReminderInput) {
			in.Now = ackedAt.Add(14 * time.Second)
		}), false, ""},
		{"idle fallback at 90s without busy", mut(eligible(), func(in *HandoffNoteReminderInput) {
			in.LastBusyAt = nil
			in.Now = ackedAt.Add(HandoffNoteReminderIdleFallback)
		}), true, HandoffNoteReminderTriggerIdleSweep},
		{"idle fallback not yet at 89s without busy", mut(eligible(), func(in *HandoffNoteReminderInput) {
			in.LastBusyAt = nil
			in.Now = ackedAt.Add(89 * time.Second)
		}), false, ""},
		{"busy before ack never takes turn-end path", mut(eligible(), func(in *HandoffNoteReminderInput) {
			in.LastBusyAt = &busyBeforeAck
		}), false, ""},
		{"busy before ack still caught by 90s fallback later", mut(eligible(), func(in *HandoffNoteReminderInput) {
			in.LastBusyAt = &busyBeforeAck
			in.Now = ackedAt.Add(2 * time.Minute)
		}), true, HandoffNoteReminderTriggerIdleSweep},
		{"wrong state", mut(eligible(), func(in *HandoffNoteReminderInput) {
			in.State = HandoffStateLaunch
		}), false, ""},
		{"already reminded", mut(eligible(), func(in *HandoffNoteReminderInput) {
			in.NoteRemindedAt = &remindedAt
		}), false, ""},
		{"signal not acknowledged", mut(eligible(), func(in *HandoffNoteReminderInput) {
			in.NoteSignalAckedAt = nil
		}), false, ""},
		{"ended", mut(eligible(), func(in *HandoffNoteReminderInput) {
			in.Ended = true
		}), false, ""},
		{"held", mut(eligible(), func(in *HandoffNoteReminderInput) {
			in.Held = true
		}), false, ""},
		{"credit paused", mut(eligible(), func(in *HandoffNoteReminderInput) {
			in.CreditPaused = true
		}), false, ""},
		{"account suspended", mut(eligible(), func(in *HandoffNoteReminderInput) {
			in.AccountSuspended = true
		}), false, ""},
		{"no deliverer", mut(eligible(), func(in *HandoffNoteReminderInput) {
			in.HasDeliverer = false
		}), false, ""},
		{"in turn writing the note", mut(eligible(), func(in *HandoffNoteReminderInput) {
			in.InTurn = true
			in.Now = ackedAt.Add(3 * time.Minute)
		}), false, ""},
		{"activity working", mut(eligible(), func(in *HandoffNoteReminderInput) {
			in.ActivityState = "working"
			in.Now = ackedAt.Add(3 * time.Minute)
		}), false, ""},
		{"pulse alive_busy", mut(eligible(), func(in *HandoffNoteReminderInput) {
			in.PulseState = "alive_busy"
			in.Now = ackedAt.Add(3 * time.Minute)
		}), false, ""},
		{"idle activity still fires", mut(eligible(), func(in *HandoffNoteReminderInput) {
			in.ActivityState = "idle"
			in.PulseState = "alive_idle"
		}), true, HandoffNoteReminderTriggerTurnEnd},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ShouldRemindHandoffNote(tc.in)
			if got.Remind != tc.remind || got.Trigger != tc.trigger {
				t.Fatalf("ShouldRemindHandoffNote = %+v, want remind=%v trigger=%q", got, tc.remind, tc.trigger)
			}
		})
	}
}

func TestHandoffNoteReminderDueAt(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	soon := now.Add(time.Minute)
	later := now.Add(10 * time.Minute)
	if got, want := HandoffNoteReminderDueAt(soon, now), now.Add(HandoffNoteReminderGraceFloor); !got.Equal(want) {
		t.Fatalf("DueAt(soon) = %v, want grace %v", got, want)
	}
	if got := HandoffNoteReminderDueAt(later, now); !got.Equal(later) {
		t.Fatalf("DueAt(later) = %v, want unchanged %v", got, later)
	}
	if got, want := HandoffNoteReminderDueAt(time.Time{}, now), now.Add(HandoffNoteReminderGraceFloor); !got.Equal(want) {
		t.Fatalf("DueAt(zero) = %v, want grace %v", got, want)
	}
}

func TestBuildHandoffNoteReminderLine(t *testing.T) {
	due := time.Date(2026, 12, 16, 10, 5, 0, 0, time.UTC)
	for trigger, prefix := range map[string]string{
		"manual":    "Handoff reminder:",
		"auto":      "Auto handoff reminder:",
		"hibernate": "Warm hibernation reminder:",
		"":          "Handoff reminder:",
		"unknown":   "Handoff reminder:",
	} {
		line := BuildHandoffNoteReminderLine(trigger, due)
		if !strings.HasPrefix(line, prefix) {
			t.Errorf("trigger %q: line %q lacks prefix %q", trigger, line, prefix)
		}
		if !strings.Contains(line, "odea handoff-note") {
			t.Errorf("trigger %q: line %q does not demand odea handoff-note deposit", trigger, line)
		}
		if !strings.Contains(line, "2026-12-16 10:05 UTC") {
			t.Errorf("trigger %q: line %q does not carry the due time", trigger, line)
		}
		if utf8.RuneCountInString(line) > HandoffBreadcrumbMax {
			t.Errorf("trigger %q: line exceeds breadcrumb max: %d runes", trigger, utf8.RuneCountInString(line))
		}
	}
	zeroLine := BuildHandoffNoteReminderLine("manual", time.Time{})
	if strings.Contains(zeroLine, "before") || !strings.HasSuffix(zeroLine, ".") {
		t.Fatalf("zero due line = %q, want no deadline clause", zeroLine)
	}
}
