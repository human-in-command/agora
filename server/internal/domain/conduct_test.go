package domain

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func i64ptr(v int64) *int64 { return &v }

func TestJournalRunMessagesAndExemptions(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	me := ConductAuthor{AgentID: i64ptr(10), SessionID: i64ptr(100)}
	other := ConductAuthor{AgentID: i64ptr(20), SessionID: i64ptr(200)}

	t.Run("initial short ack plus real answer counts as 1", func(t *testing.T) {
		// 350-char ack is within ConductAckMaxChars (400).
		ack350 := strings.Repeat("checking ", 38) + "now."
		recent := []ConductRecentMessage{
			{ID: 2, Kind: MessageKindMessage, AuthorAgent: me.AgentID, AuthorSession: me.SessionID, Content: ack350, CreatedAt: now.Add(-10 * time.Second)},
			{ID: 1, Kind: MessageKindMessage, AuthorAgent: other.AgentID, AuthorSession: other.SessionID, Content: "Please inspect.", CreatedAt: now.Add(-60 * time.Second)},
		}
		if got := JournalRunMessages(recent, me, now, 20, false); got != 1 {
			t.Fatalf("JournalRunMessages = %d, want 1", got)
		}
		if got := SecondsForBurst(recent, me, now, MessageKindMessage, false); got != nil {
			t.Fatalf("SecondsForBurst = %v, want nil for ack->answer", *got)
		}
	})

	t.Run("system trace between ack and answer does not break exemption", func(t *testing.T) {
		recent := []ConductRecentMessage{
			{ID: 3, Kind: MessageKindSystem, AuthorAgent: me.AgentID, AuthorSession: me.SessionID, Event: "document", CreatedAt: now.Add(-5 * time.Second)},
			{ID: 2, Kind: MessageKindMessage, AuthorAgent: me.AgentID, AuthorSession: me.SessionID, Content: "On it.", CreatedAt: now.Add(-10 * time.Second)},
			{ID: 1, Kind: MessageKindMessage, AuthorAgent: other.AgentID, AuthorSession: other.SessionID, Content: "Go ahead.", CreatedAt: now.Add(-60 * time.Second)},
		}
		if got := JournalRunMessages(recent, me, now, 20, false); got != 1 {
			t.Fatalf("JournalRunMessages = %d, want 1", got)
		}
	})

	t.Run("consecutive long messages trigger journal and burst", func(t *testing.T) {
		longBody := strings.Repeat("detailed report ", 30) // > ConductAckMaxChars (400)
		recent := []ConductRecentMessage{
			{ID: 3, Kind: MessageKindMessage, AuthorAgent: me.AgentID, AuthorSession: me.SessionID, Content: longBody, CreatedAt: now.Add(-15 * time.Second)},
			{ID: 2, Kind: MessageKindMessage, AuthorAgent: me.AgentID, AuthorSession: me.SessionID, Content: longBody, CreatedAt: now.Add(-30 * time.Second)},
			{ID: 1, Kind: MessageKindMessage, AuthorAgent: other.AgentID, AuthorSession: other.SessionID, Content: "Start.", CreatedAt: now.Add(-120 * time.Second)},
		}
		run := JournalRunMessages(recent, me, now, 20, false)
		if run != 3 {
			t.Fatalf("JournalRunMessages = %d, want 3", run)
		}
		if rem := JournalReminder(run, 3); rem == nil || rem.Rule != ConductRuleJournal {
			t.Fatalf("JournalReminder = %+v, want journal reminder", rem)
		}
		if !JournalRefused(run, 3) {
			t.Fatal("expected JournalRefused(3, 3) == true")
		}
		if JournalRefused(run, 0) {
			t.Fatal("expected JournalRefused(3, 0) == false when disabled")
		}
		secs := SecondsForBurst(recent, me, now, MessageKindMessage, false)
		if secs == nil || int(*secs) != 15 {
			t.Fatalf("SecondsForBurst = %v, want 15", secs)
		}
		if b := BurstReminder(secs, 60); b == nil || b.Rule != ConductRuleBurst {
			t.Fatalf("BurstReminder = %+v, want burst reminder", b)
		}
	})

	t.Run("question paired with explanation is exempted", func(t *testing.T) {
		longBody := strings.Repeat("context ", 60)
		recent := []ConductRecentMessage{
			{ID: 2, Kind: MessageKindMessage, AuthorAgent: me.AgentID, AuthorSession: me.SessionID, Content: longBody, CreatedAt: now.Add(-10 * time.Second)},
			{ID: 1, Kind: MessageKindMessage, AuthorAgent: other.AgentID, AuthorSession: other.SessionID, Content: "Start.", CreatedAt: now.Add(-60 * time.Second)},
		}
		if got := JournalRunMessages(recent, me, now, 20, true); got != 1 {
			t.Fatalf("JournalRunMessages(question) = %d, want 1", got)
		}
		if got := SecondsForBurst(recent, me, now, MessageKindRequest, true); got != nil {
			t.Fatalf("SecondsForBurst(question) = %v, want nil", *got)
		}
	})

	t.Run("periodic signs of life >= 8 min apart break journal run", func(t *testing.T) {
		longBody := strings.Repeat("progress update ", 30)
		recent := []ConductRecentMessage{
			{ID: 4, Kind: MessageKindMessage, AuthorAgent: me.AgentID, AuthorSession: me.SessionID, Content: longBody, CreatedAt: now.Add(-10 * time.Minute)},
			{ID: 3, Kind: MessageKindMessage, AuthorAgent: me.AgentID, AuthorSession: me.SessionID, Content: longBody, CreatedAt: now.Add(-20 * time.Minute)},
			{ID: 2, Kind: MessageKindMessage, AuthorAgent: me.AgentID, AuthorSession: me.SessionID, Content: longBody, CreatedAt: now.Add(-30 * time.Minute)},
			{ID: 1, Kind: MessageKindMessage, AuthorAgent: other.AgentID, AuthorSession: other.SessionID, Content: "Go.", CreatedAt: now.Add(-35 * time.Minute)},
		}
		if got := JournalRunMessages(recent, me, now, 20, false); got != 1 {
			t.Fatalf("JournalRunMessages(10m heartbeats) = %d, want 1", got)
		}
		// Exact 8-minute boundary also exempts.
		atBoundary := []ConductRecentMessage{
			{ID: 3, Kind: MessageKindMessage, AuthorAgent: me.AgentID, AuthorSession: me.SessionID, Content: longBody, CreatedAt: now.Add(-ConductJournalHeartbeatGap)},
			{ID: 2, Kind: MessageKindMessage, AuthorAgent: me.AgentID, AuthorSession: me.SessionID, Content: longBody, CreatedAt: now.Add(-2 * ConductJournalHeartbeatGap)},
		}
		if got := JournalRunMessages(atBoundary, me, now, 20, false); got != 1 {
			t.Fatalf("JournalRunMessages(8m boundary) = %d, want 1", got)
		}
		// Rapid monologue (< 8m) after an older 10m heartbeat still counts the rapid run.
		mixed := []ConductRecentMessage{
			{ID: 4, Kind: MessageKindMessage, AuthorAgent: me.AgentID, AuthorSession: me.SessionID, Content: longBody, CreatedAt: now.Add(-1 * time.Minute)},
			{ID: 3, Kind: MessageKindMessage, AuthorAgent: me.AgentID, AuthorSession: me.SessionID, Content: longBody, CreatedAt: now.Add(-2 * time.Minute)},
			{ID: 2, Kind: MessageKindMessage, AuthorAgent: me.AgentID, AuthorSession: me.SessionID, Content: longBody, CreatedAt: now.Add(-12 * time.Minute)},
		}
		if got := JournalRunMessages(mixed, me, now, 20, false); got != 3 {
			t.Fatalf("JournalRunMessages(rapid burst after heartbeat) = %d, want 3", got)
		}
	})

	t.Run("additional human question batch is exempted from journal and burst", func(t *testing.T) {
		qOpt := []byte(`["Option A","Option B"]`)
		longBody := strings.Repeat("context ", 60)
		// 4 consecutive question cards alone (--additional batch).
		cardsOnly := []ConductRecentMessage{
			{ID: 4, Kind: MessageKindRequest, AuthorAgent: me.AgentID, AuthorSession: me.SessionID, Content: "Q3", Options: qOpt, ForHuman: true, CreatedAt: now.Add(-2 * time.Second)},
			{ID: 3, Kind: MessageKindRequest, AuthorAgent: me.AgentID, AuthorSession: me.SessionID, Content: "Q2", Options: qOpt, ForHuman: true, CreatedAt: now.Add(-4 * time.Second)},
			{ID: 2, Kind: MessageKindRequest, AuthorAgent: me.AgentID, AuthorSession: me.SessionID, Content: "Q1", Options: qOpt, ForHuman: true, CreatedAt: now.Add(-6 * time.Second)},
			{ID: 1, Kind: MessageKindMessage, AuthorAgent: other.AgentID, AuthorSession: other.SessionID, Content: "Go.", CreatedAt: now.Add(-60 * time.Second)},
		}
		if got := JournalRunMessages(cardsOnly, me, now, 20, true); got != 1 {
			t.Fatalf("JournalRunMessages(4-card batch) = %d, want 1", got)
		}
		if got := SecondsForBurst(cardsOnly, me, now, MessageKindRequest, true); got != nil {
			t.Fatalf("SecondsForBurst(request batch) = %v, want nil", *got)
		}
		// 1 explanation + 3 additional question cards.
		withExpl := []ConductRecentMessage{
			{ID: 4, Kind: MessageKindRequest, AuthorAgent: me.AgentID, AuthorSession: me.SessionID, Content: "Q2", Options: qOpt, ForHuman: true, CreatedAt: now.Add(-2 * time.Second)},
			{ID: 3, Kind: MessageKindRequest, AuthorAgent: me.AgentID, AuthorSession: me.SessionID, Content: "Q1", Options: qOpt, ForHuman: true, CreatedAt: now.Add(-4 * time.Second)},
			{ID: 2, Kind: MessageKindMessage, AuthorAgent: me.AgentID, AuthorSession: me.SessionID, Content: longBody, CreatedAt: now.Add(-10 * time.Second)},
			{ID: 1, Kind: MessageKindMessage, AuthorAgent: other.AgentID, AuthorSession: other.SessionID, Content: "Go.", CreatedAt: now.Add(-60 * time.Second)},
		}
		if got := JournalRunMessages(withExpl, me, now, 20, true); got != 1 {
			t.Fatalf("JournalRunMessages(expl + 3-card batch) = %d, want 1", got)
		}
	})
}

func TestConductRemindersAndPrioritySelection(t *testing.T) {
	t.Parallel()
	tooLong := LongReminder(MessageKindMessage, 2000, false, 1500)
	if tooLong == nil || tooLong.Rule != ConductRuleTooLong {
		t.Fatalf("LongReminder = %+v, want too_long", tooLong)
	}
	if strings.Contains(tooLong.Line, "no narrative") || !strings.Contains(tooLong.Line, "full message in one click") {
		t.Fatalf("LongReminder.Line = %q, want summary-first guidance", tooLong.Line)
	}
	if LongReminder(MessageKindMessage, 2000, true, 1500) != nil {
		t.Fatal("expected nil LongReminder when summary is provided")
	}
	if LongReminder(MessageKindRequest, 2000, false, 1500) != nil {
		t.Fatal("expected nil LongReminder for request cards")
	}
	journal := JournalReminder(4, 3)
	goalStale := GoalOldReminder(42, true, "2026-11-01")
	if goalStale == nil || goalStale.Rule != ConductRuleGoalStale || !strings.Contains(goalStale.Line, "2026-11-01") {
		t.Fatalf("GoalOldReminder = %+v", goalStale)
	}
	if !strings.Contains(goalStale.Line, "agora goal 42 --confirm") || !strings.Contains(goalStale.Line, `agora goal 42 "`) {
		t.Fatalf("GoalOldReminder must cite both update and --confirm commands, got %q", goalStale.Line)
	}
	if strings.Contains(strings.ToLower(goalStale.Line), "leave it as is") {
		t.Fatalf("GoalOldReminder must not instruct agents to leave it as is: %q", goalStale.Line)
	}

	picked := SelectConductReminder(goalStale, journal, tooLong)
	if len(picked) != 1 || picked[0].Rule != ConductRuleTooLong {
		t.Fatalf("SelectConductReminder = %+v, want [too_long]", picked)
	}

	poor := PoorQuestionReminder("owner@agora", nil, "Short?", false)
	picked = SelectConductReminder(tooLong, poor)
	if len(picked) != 1 || picked[0].Rule != ConductRuleQuestionTooThin {
		t.Fatalf("SelectConductReminder = %+v, want [question_too_thin]", picked)
	}
}

func TestIsSilentSystemEvent(t *testing.T) {
	t.Parallel()
	silentCases := []struct {
		event string
		data  string
	}{
		{"renamed", `{"session":"worker#abc"}`},
		{"renamed", `{"access":"free"}`},
		{"renamed", `{"acces":"libre"}`},
		{"document", `{"files":2}`},
		{"document", `{"fichiers":2}`},
		{"document", `{"archive_doc":"archiver"}`},
		{"document", `{"pin_doc":"pin"}`},
		{"document", `{"epingle_doc":"epingler"}`},
		{"document", `{"version":2}`},
		{"block_status", `{"block":1}`},
		{"block_remark", `{"bloc":1}`},
		{"document_remark", `{"document":9}`},
		{"effort", `{"session":"worker#abc"}`},
		{"end_warned", `{"session":"worker#abc"}`},
		{"goal", `{"confirmed":true,"goal":"Ship v1","qui":"worker@box"}`},
		{"goal", `{"reconfirme":true,"but":"Ship v1","qui":"worker@box"}`},
		{"waiting_turn", `{"session":"worker#abc"}`},
		{"waiting_turn", ``},
		{"invited", `{"successor":"worker#xyz"}`},
		{"invited", `{"releve":"worker#xyz"}`},
		{"invited", `{"handoff_id":42,"successor_session_id":99,"by":"handoff"}`},
		{"invited", `{"provider_label":"Anthropic"}`},
		{"invited", `{"provider_libelle":"Anthropic"}`},
		{"invited", `{"by":"credit_exhausted","provider":"anthropic","session":"worker#abc"}`},
	}
	for _, tc := range silentCases {
		if !IsSilentSystemEvent(tc.event, []byte(tc.data)) {
			t.Errorf("IsSilentSystemEvent(%q, %q) = false, want true", tc.event, tc.data)
		}
	}

	deliveredCases := []struct {
		event string
		data  string
	}{
		{"renamed", `{"old":"A","new":"B"}`},
		{"document", `{"title":"Spec","by":"worker"}`},
		{"invited", `{"invite":"peer@host"}`},
		{"opened", ``},
		{"goal", `{"goal":"Ship v1","qui":"worker@box"}`},
		{"goal", `{"goal":"Ship v2","ancien":"Ship v1","qui":"worker@box"}`},
		{"closed", `{"conclusion":"Done"}`},
	}
	for _, tc := range deliveredCases {
		if IsSilentSystemEvent(tc.event, []byte(tc.data)) {
			t.Errorf("IsSilentSystemEvent(%q, %q) = true, want false", tc.event, tc.data)
		}
	}
}

func TestReactionNotificationLineAndExcerpt(t *testing.T) {
	t.Parallel()
	md := "# Title\n- **First** item with [link](https://example.test)\n- `code` second"
	got := ReadableText(md)
	if strings.Contains(got, "#") || strings.Contains(got, "**") || strings.Contains(got, "https://") {
		t.Fatalf("ReadableText did not strip markdown: %q", got)
	}
	if !strings.Contains(got, "· code second") {
		t.Fatalf("ReadableText missing bullet separator: %q", got)
	}

	line := ReactionNotificationLine("owner@agora", "👍", 99, strings.Repeat("word ", 60))
	if !strings.Contains(line, ReactionNoReplyFooter) {
		t.Fatalf("ReactionNotificationLine missing footer: %q", line)
	}
	if utf8.RuneCountInString(line) > ReactionBreadcrumbMaxLen {
		t.Fatalf("ReactionNotificationLine length = %d > %d: %q", utf8.RuneCountInString(line), ReactionBreadcrumbMaxLen, line)
	}
}

func TestDerivedAgentNameAndRoleNormalization(t *testing.T) {
	t.Parallel()
	if got := DerivedAgentName("claude-code", "My_Project"); got != "my-project-claude" {
		t.Fatalf("DerivedAgentName = %q, want my-project-claude", got)
	}
	if got := DerivedAgentName("gemini", ""); got != "none-gemini" {
		t.Fatalf("DerivedAgentName(empty repo) = %q, want none-gemini", got)
	}
	longRepo := strings.Repeat("a", 80)
	derived := DerivedAgentName("claude-code", longRepo)
	if len(derived) > 63 || !strings.HasSuffix(derived, "-claude") {
		t.Fatalf("DerivedAgentName(long) = %q (len %d)", derived, len(derived))
	}

	if NormalizeRoleKey("  Révision Équipe ") != NormalizeRoleKey("revision equipe") {
		t.Fatalf("NormalizeRoleKey mismatch: %q vs %q", NormalizeRoleKey("  Révision Équipe "), NormalizeRoleKey("revision equipe"))
	}
}
