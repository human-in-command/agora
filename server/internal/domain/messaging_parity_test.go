package domain

import (
	"testing"
	"time"
)

func TestChooseSuccessor(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	s10 := int64(10)
	s20 := int64(20)

	if _, ok := ChooseSuccessor(nil); ok {
		t.Fatal("expected false for empty participant list")
	}

	// Human participant takes precedence even when joined later than agents.
	got, ok := ChooseSuccessor([]ThreadParticipant{
		{AgentID: 1, SessionID: &s10, AgentType: "gemini", JoinedAt: t0},
		{AgentID: 2, SessionID: nil, AgentType: "human", JoinedAt: t0.Add(time.Hour)},
		{AgentID: 3, SessionID: &s20, AgentType: "codex", JoinedAt: t0.Add(time.Minute)},
	})
	if !ok || got.AgentID != 2 {
		t.Fatalf("expected human agent 2, got ok=%v agent=%d", ok, got.AgentID)
	}

	// Without humans, earliest joined wins; ties break by agent ID then session ID (0 for nil).
	got, ok = ChooseSuccessor([]ThreadParticipant{
		{AgentID: 5, SessionID: &s20, AgentType: "codex", JoinedAt: t0},
		{AgentID: 5, SessionID: &s10, AgentType: "codex", JoinedAt: t0},
		{AgentID: 5, SessionID: nil, AgentType: "codex", JoinedAt: t0},
		{AgentID: 4, SessionID: &s20, AgentType: "gemini", JoinedAt: t0.Add(time.Second)},
	})
	if !ok || got.AgentID != 5 || got.SessionID != nil {
		t.Fatalf("expected agent 5 with nil session, got ok=%v agent=%d session=%v", ok, got.AgentID, got.SessionID)
	}
}

func TestValidateEmojiAndResolveReaction(t *testing.T) {
	validCases := []struct {
		in   string
		want string
	}{
		{"👍", "👍"},
		{"❤", "❤️"},
		{"⚠", "⚠️"},
		{"merci", "🙏"},
		{"Merci", "🙏"},
		{"bravo", "👏"},
		{"d-accord", "👍"},
		{"Agreed", "👍"},
		{"Bien joué", "🎉"},
		{"À réfléchir", "🤔"},
		{"Pas d'accord", "👎"},
		{"mdr", "😂"},
		{"100", "💯"},
		{"🔥", "🔥"},
		{"🇫🇷", "🇫🇷"},
		{"1️⃣", "1️⃣"},
		{"🤦‍♂️", "🤦‍♂️"},
		{"👍🏽", "👍🏽"},
	}
	for _, tc := range validCases {
		got, ref := ValidateEmoji(tc.in)
		if ref != nil {
			t.Fatalf("ValidateEmoji(%q) unexpected refusal: %v", tc.in, ref)
		}
		if got != tc.want {
			t.Fatalf("ValidateEmoji(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	invalidCases := []string{
		"",
		"   ",
		"hello",
		"unknown-label",
		"👍👎",
		"👍 ok",
		"123",
		"a",
	}
	for _, in := range invalidCases {
		if got, ref := ValidateEmoji(in); ref == nil {
			t.Fatalf("ValidateEmoji(%q) = %q, expected refusal", in, got)
		}
	}
}

func TestWakeupScheduleFrenchTimesAndHighTimesCap(t *testing.T) {
	now := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC) // 09:00 Europe/Paris

	parisLoc, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatalf("load Europe/Paris: %v", err)
	}

	// French clock time "14h30" on 'to'.
	res, ref := ParseWakeupScheduleSpec(WakeupScheduleSpec{
		To:       "14h30",
		Location: parisLoc,
	}, now)
	if ref != nil {
		t.Fatalf("ParseWakeupSchedule(to=14h30) unexpected refusal: %v", ref)
	}
	gotParis := res.FirstFireAt.In(parisLoc)
	if gotParis.Hour() != 14 || gotParis.Minute() != 30 {
		t.Fatalf("14h30 resolved to %s in Paris, want 14:30", gotParis.Format(time.RFC3339))
	}

	// French bare hour "9h" on 'to' (already 09:00 Paris -> tomorrow 09:00).
	res9h, ref := ParseWakeupScheduleSpec(WakeupScheduleSpec{
		To:       "9h",
		Location: parisLoc,
	}, now)
	if ref != nil {
		t.Fatalf("ParseWakeupSchedule(to=9h) unexpected refusal: %v", ref)
	}
	got9h := res9h.FirstFireAt.In(parisLoc)
	if got9h.Day() != 2 || got9h.Hour() != 9 || got9h.Minute() != 0 {
		t.Fatalf("9h resolved to %s in Paris, want Dec 2 09:00", got9h.Format(time.RFC3339))
	}

	// French time in 'at' date string.
	resAt, ref := ParseWakeupScheduleSpec(WakeupScheduleSpec{
		At:       "2026-12-10 14h30",
		Location: parisLoc,
	}, now)
	if ref != nil {
		t.Fatalf("ParseWakeupSchedule(at=2026-12-10 14h30) unexpected refusal: %v", ref)
	}
	gotAt := resAt.FirstFireAt.In(parisLoc)
	if gotAt.Day() != 10 || gotAt.Hour() != 14 || gotAt.Minute() != 30 {
		t.Fatalf("at 2026-12-10 14h30 resolved to %s", gotAt.Format(time.RFC3339))
	}

	// 'until: "3h"' must be interpreted as a 3-hour duration from now, not 03:00 clock time.
	resUntil, ref := ParseWakeupScheduleSpec(WakeupScheduleSpec{
		In:            "30m",
		EveryInterval: "30m",
		Until:         "3h",
	}, now)
	if ref != nil {
		t.Fatalf("ParseWakeupSchedule(until=3h) unexpected refusal: %v", ref)
	}
	wantEnd := now.Add(3 * time.Hour)
	if !resUntil.EndsAt.Equal(wantEnd) {
		t.Fatalf("until=3h endsAt=%s, want %s", resUntil.EndsAt, wantEnd)
	}

	// Times cap raised to 10000: 10000 accepted, 10001 refused.
	okTimes := 10000
	resCap, ref := ParseWakeupScheduleSpec(WakeupScheduleSpec{
		In:            "10m",
		EveryInterval: "10m",
		Times:         &okTimes,
	}, now)
	if ref != nil || resCap.Count != 10000 {
		t.Fatalf("times=10000 expected ok with count=10000, got count=%d ref=%v", resCap.Count, ref)
	}
	tooMany := 10001
	if _, ref := ParseWakeupScheduleSpec(WakeupScheduleSpec{
		In:            "10m",
		EveryInterval: "10m",
		Times:         &tooMany,
	}, now); ref == nil {
		t.Fatal("times=10001 expected refusal")
	}
}
