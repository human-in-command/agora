package domain

import (
	"strings"
	"testing"
	"time"
)

func TestShouldCloseForNoAgent(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	ago := func(h int) *time.Time { v := now.Add(-time.Duration(h) * time.Hour); return &v }
	ended := func(h int) SessionPresence { return SessionPresence{EndedAt: ago(h)} }
	cases := []struct {
		name string
		f    ThreadPresenceFacts
		want bool
	}{
		{"session ended 25 h ago", ThreadPresenceFacts{Sessions: []SessionPresence{ended(25)}}, true},
		{"session ended exactly 24 h ago", ThreadPresenceFacts{Sessions: []SessionPresence{ended(24)}}, true},
		{"session ended 23 h ago", ThreadPresenceFacts{Sessions: []SessionPresence{ended(23)}}, false},
		{"one live session", ThreadPresenceFacts{Sessions: []SessionPresence{ended(48), {Live: true}}}, false},
		{"sleeping agent counts as present", ThreadPresenceFacts{Sessions: []SessionPresence{{Live: true, EndedAt: ago(100)}}}, false},
		{"most recent end counts", ThreadPresenceFacts{Sessions: []SessionPresence{ended(100), ended(2)}}, false},
		{"never had an agent", ThreadPresenceFacts{}, false},
		{"human request pending", ThreadPresenceFacts{Sessions: []SessionPresence{ended(50)}, HumanRequestPending: true}, false},
		{"announcement without taker", ThreadPresenceFacts{Sessions: []SessionPresence{ended(50)}, AnnouncementUntaken: true}, false},
		{"human wrote 23 h ago", ThreadPresenceFacts{Sessions: []SessionPresence{ended(50)}, LastHumanMessageAt: ago(23)}, false},
		{"human wrote 25 h ago", ThreadPresenceFacts{Sessions: []SessionPresence{ended(50)}, LastHumanMessageAt: ago(25)}, true},
		{"ended without a date is not proof", ThreadPresenceFacts{Sessions: []SessionPresence{{}}}, false},
	}
	for _, c := range cases {
		if got := ShouldCloseForNoAgent(c.f, now, NoAgentCloseAfter); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestNoAgentCloseLineNeverCancelsWakeupsSilently(t *testing.T) {
	if got := NoAgentCloseLine(nil); !strings.Contains(got, "no active participant left") || strings.Contains(got, "wake-up") {
		t.Errorf("no wake-up: %q", got)
	}
	got := NoAgentCloseLine([]CancelledWakeup{
		{Number: 1, Body: "Monday watch\nsecond line"},
		{Number: 3, Body: strings.Repeat("x", 100)},
	})
	for _, want := range []string{"2 wake-up(s) cancelled", `#1 "Monday watch"`, "#3 ", "…"} {
		if !strings.Contains(got, want) {
			t.Errorf("line %q lacks %q", got, want)
		}
	}
	if strings.Contains(got, "second line") {
		t.Errorf("only the start of the text belongs in the line: %q", got)
	}
}

func TestIsAutoCloseEvent(t *testing.T) {
	if !IsAutoCloseEvent("closed_cold") || !IsAutoCloseEvent("closed_no_agent") || IsAutoCloseEvent("closed") {
		t.Fatal("only the two automatic closes are auto-close events")
	}
}
