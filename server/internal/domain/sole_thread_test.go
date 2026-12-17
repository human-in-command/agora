package domain

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestSessionAloneInThread(t *testing.T) {
	s1 := int64(10)
	s2 := int64(20)

	if SessionAloneInThread(nil, 1, s1) {
		t.Fatal("empty participants must return false")
	}
	if !SessionAloneInThread([]SoleThreadParticipant{{AgentID: 1, SessionID: &s1}}, 1, s1) {
		t.Fatal("single matching participant must return true")
	}
	if SessionAloneInThread([]SoleThreadParticipant{
		{AgentID: 1, SessionID: &s1},
		{AgentID: 2, SessionID: &s2},
	}, 1, s1) {
		t.Fatal("multiple participants must return false")
	}
	if SessionAloneInThread([]SoleThreadParticipant{{AgentID: 1, SessionID: nil}}, 1, s1) {
		t.Fatal("nil session_id must return false")
	}
}

func TestRemainingAloneParticipant(t *testing.T) {
	s1 := int64(10)
	s2 := int64(20)
	ended := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

	// Open agent session alone -> returned.
	got := RemainingAloneParticipant([]SoleThreadParticipant{
		{AgentID: 1, AgentType: "gemini", SessionID: &s1},
	})
	if got == nil || got.AgentID != 1 || *got.SessionID != s1 {
		t.Fatalf("expected sole open agent session, got %+v", got)
	}

	// Multiple participants -> nil.
	if RemainingAloneParticipant([]SoleThreadParticipant{
		{AgentID: 1, AgentType: "gemini", SessionID: &s1},
		{AgentID: 2, AgentType: "claude-code", SessionID: &s2},
	}) != nil {
		t.Fatal("multiple remaining participants must return nil")
	}

	// Human participant -> nil (both English and legacy French spellings).
	for _, ht := range []string{"human", "humain"} {
		if RemainingAloneParticipant([]SoleThreadParticipant{
			{AgentID: 1, AgentType: ht, SessionID: &s1},
		}) != nil {
			t.Fatalf("human participant (%q) must return nil", ht)
		}
	}

	// Nil session or ended session -> nil.
	if RemainingAloneParticipant([]SoleThreadParticipant{
		{AgentID: 1, AgentType: "gemini", SessionID: nil},
	}) != nil {
		t.Fatal("participant without session_id must return nil")
	}
	if RemainingAloneParticipant([]SoleThreadParticipant{
		{AgentID: 1, AgentType: "gemini", SessionID: &s1, SessionEndedAt: &ended},
	}) != nil {
		t.Fatal("ended session must return nil")
	}
}

func TestSoleThreadLineBounds(t *testing.T) {
	short := SoleThreadLine(42, "Short subject")
	if !strings.Contains(short, `Only you left in thread "Short subject" (thread #42)`) {
		t.Fatalf("unexpected short line: %q", short)
	}
	if !strings.Contains(short, "odea close 42") || strings.Contains(short, "GET /api/v3/threads/42") {
		t.Fatalf("missing close hint or unexpected v3 link in %q", short)
	}
	if utf8.RuneCountInString(short) > BreadcrumbLineMax {
		t.Fatalf("short line exceeds %d runes: %d", BreadcrumbLineMax, utf8.RuneCountInString(short))
	}

	longSubj := strings.Repeat("a very long thread subject with spaces ", 10)
	longLine := SoleThreadLine(1234, longSubj)
	if utf8.RuneCountInString(longLine) > BreadcrumbLineMax {
		t.Fatalf("long line exceeds %d runes: %d (%q)", BreadcrumbLineMax, utf8.RuneCountInString(longLine), longLine)
	}
	if !strings.Contains(longLine, "…") {
		t.Fatalf("expected truncated subject with ellipsis, got %q", longLine)
	}
}
