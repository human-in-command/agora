package domain

import (
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestHandoffLineRequestAndBounds(t *testing.T) {
	line := HandoffLineRequest("operator", 5)
	if !strings.Contains(line, "agora help handoff-note") {
		t.Fatalf("expected agora help handoff-note reference, got %q", line)
	}
	if !strings.Contains(line, "5 min") {
		t.Fatalf("expected delay in line, got %q", line)
	}
	if n := utf8.RuneCountInString(line); n > HandoffBreadcrumbMax {
		t.Fatalf("line length %d exceeds %d: %q", n, HandoffBreadcrumbMax, line)
	}

	longRequester := strings.Repeat("agent-name-", 30)
	bounded := HandoffLineRequest(longRequester, 10)
	if n := utf8.RuneCountInString(bounded); n > HandoffBreadcrumbMax {
		t.Fatalf("bounded line length %d exceeds %d: %q", n, HandoffBreadcrumbMax, bounded)
	}
	if !strings.Contains(bounded, "agora help handoff-note") {
		t.Fatalf("bounded line lost help reference: %q", bounded)
	}

	autoLine := HandoffAutoLineRequest(312000, 300000, 5)
	if !strings.Contains(autoLine, "312 k") || !strings.Contains(autoLine, "300 k") || !strings.Contains(autoLine, "agora help handoff-note") {
		t.Fatalf("unexpected auto line: %q", autoLine)
	}
	if n := utf8.RuneCountInString(autoLine); n > HandoffBreadcrumbMax {
		t.Fatalf("auto line length %d exceeds %d", n, HandoffBreadcrumbMax)
	}
}

func TestHandoffReminderConsignes(t *testing.T) {
	full := strings.Join([]string{
		"## My role and posture",
		"Coordinator.",
		"## When and how I delegate",
		"Delegate implementation.",
		"## Durable instructions from the human",
		"Keep tests green.",
	}, "\n")
	if got := HandoffReminderConsignes(full); got != "" {
		t.Fatalf("expected no reminder when all 3 headings present, got %q", got)
	}

	// Numbered headings and varying heading levels are accepted.
	numbered := strings.Join([]string{
		"### 1. My role and posture",
		"## 2) When and how I delegate",
		"# 3: Durable instructions from the human",
	}, "\n")
	if got := HandoffReminderConsignes(numbered); got != "" {
		t.Fatalf("expected numbered headings to match, got %q", got)
	}

	// French headings (straight or curly apostrophe, accented or unaccented) are accepted.
	french := strings.Join([]string{
		"## Mon rôle et ma posture",
		"Coordinateur.",
		"## Quand et comment je délègue",
		"Délégation par lot.",
		"## Consignes durables de l'humain",
		"Aucun test local.",
	}, "\n")
	if got := HandoffReminderConsignes(french); got != "" {
		t.Fatalf("expected French headings to match, got %q", got)
	}
	if n := HandoffMissingSectionCount(french); n != 0 {
		t.Fatalf("HandoffMissingSectionCount(french) = %d, want 0", n)
	}

	frenchCurly := "### 1. Mon role et ma posture\n## 2) Quand et comment je delegue\n## 3. Consignes durables de l’humain\n"
	if got := HandoffReminderConsignes(frenchCurly); got != "" {
		t.Fatalf("expected ASCII/curly-apostrophe French headings to match, got %q", got)
	}

	// Mixed English and French headings are accepted.
	mixed := "## My role and posture\n## Quand et comment je délègue\n## Durable instructions from the human\n"
	if got := HandoffReminderConsignes(mixed); got != "" {
		t.Fatalf("expected mixed EN/FR headings to match, got %q", got)
	}

	// Missing one heading.
	missingOne := "## My role and posture\n## When and how I delegate\n## In progress\nworking"
	gotOne := HandoffReminderConsignes(missingOne)
	if !strings.Contains(gotOne, `"Durable instructions from the human"`) || !strings.Contains(gotOne, "agora help handoff-note") {
		t.Fatalf("unexpected single-missing reminder: %q", gotOne)
	}
	if !strings.Contains(gotOne, "section ") {
		t.Fatalf("expected singular 'section', got %q", gotOne)
	}

	// Missing all three headings.
	gotAll := HandoffReminderConsignes("Just some notes without headings.")
	if !strings.Contains(gotAll, "sections ") ||
		!strings.Contains(gotAll, `"My role and posture"`) ||
		!strings.Contains(gotAll, `"When and how I delegate"`) ||
		!strings.Contains(gotAll, `"Durable instructions from the human"`) {
		t.Fatalf("unexpected all-missing reminder: %q", gotAll)
	}
}

func TestHandoffMemoryAidLines(t *testing.T) {
	if lines := HandoffMemoryAidLines(nil); len(lines) != 0 {
		t.Fatalf("expected empty memory aid for no threads, got %v", lines)
	}
	t1 := time.Date(2026, 12, 7, 18, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 7, 19, 0, 0, 0, time.UTC)
	threads := []HandoffThreadInventory{
		{
			ID:             10,
			Subject:        "Older thread",
			LastActivityAt: &t1,
			Alone:          true,
		},
		{
			ID:             20,
			Subject:        "Active work",
			LastActivityAt: &t2,
			PinnedDocs:     []HandoffDocSummary{{ID: 1, Kind: "doc", Title: "Spec"}},
			RequestsForMe:  []HandoffRequestSummary{{ID: 99, From: "coord", State: "open"}},
			Wakeups:        []HandoffWakeupSummary{{Number: 1, NextFire: "19:30", Text: "check CI"}},
		},
	}
	lines := HandoffMemoryAidLines(threads)
	if len(lines) == 0 {
		t.Fatal("expected non-empty memory aid lines")
	}
	for _, l := range lines {
		if n := utf8.RuneCountInString(l); n > HandoffBreadcrumbMax {
			t.Fatalf("memory aid line exceeds %d runes (%d): %q", HandoffBreadcrumbMax, n, l)
		}
	}
	joined := strings.Join(lines, " ")
	idx20 := strings.Index(joined, `#20 "Active work"`)
	idx10 := strings.Index(joined, `#10 "Older thread"`)
	if idx20 < 0 || idx10 < 0 || idx20 > idx10 {
		t.Fatalf("expected #20 before #10 (most recent first), got: %q", joined)
	}
	if !strings.Contains(joined, "1 pinned") || !strings.Contains(joined, "1 req.") || !strings.Contains(joined, "1 wake.") {
		t.Fatalf("expected summary tags in memory aid: %q", joined)
	}
}

func TestBuildSuccessorInstructionNormalAndEmergency(t *testing.T) {
	now := time.Date(2026, 12, 7, 19, 0, 0, 0, time.UTC)
	model := "gemini-4-neon"
	effort := "high"
	threads := []HandoffThreadInventory{
		{
			ID:             42,
			Subject:        "Handoff Parity",
			LastActivityAt: &now,
			ActivityLabel:  "07/12 19:00",
			Goal:           "Ship full handoff parity",
			Participants:   []string{"coord@sentinel"},
			RequestsForMe:  []HandoffRequestSummary{{ID: 501, From: "coord@sentinel", State: "open"}},
			RequestsFromMe: []HandoffRequestSummary{{ID: 502, WaitingOn: []string{"worker@sentinel"}}},
			Wakeups:        []HandoffWakeupSummary{{Number: 1, NextFire: "20:00", Cadence: "every 30m", Text: "check tests"}},
			PinnedDocs:     []HandoffDocSummary{{ID: 7, Kind: "doc", Title: "Architecture", Version: 2}},
			ActiveDocs:     []HandoffDocSummary{{ID: 8, Kind: "note", Title: "Scratchpad"}},
		},
		{
			ID:             43,
			Subject:        "Private scratch",
			LastActivityAt: &now,
			Alone:          true,
		},
	}
	recent := map[int64][]HandoffRecentMessage{
		42: {
			{ID: 100, TimeLabel: "07/12 18:55", Author: "coord@sentinel", Text: "Please finish lot 2A."},
			{ID: 101, TimeLabel: "07/12 18:58", Author: "dev@sentinel", Text: "On it."},
		},
	}
	normal := BuildSuccessorInstruction(HandoffInstructionInput{
		Requester:   "coord@sentinel",
		OldSession:  "dev@sentinel#abcde",
		HandoffNote: "## My role and posture\nDev.\n## In progress\nTests.",
		Threads:     threads,
		Choice:      &HandoffChoice{Tool: "gemini", Model: &model, Reasoning: &effort},
		Launched:    []HandoffLaunchedSession{{ActionID: 77, Role: "sub-worker"}},
		RecentMessages: recent,
		FallbackCredit: false,
	})
	for _, want := range []string{
		"Handoff brief from dev@sentinel#abcde, requested by coord@sentinel:",
		`#77 "sub-worker"`,
		"Chosen for you at handoff: tool gemini, model gemini-4-neon, effort high.",
		"post one short sentence in #42, and only there",
		"It was alone in some threads (#43).",
		"## 📌 Pinned documents to read before acting",
		"`agora document 42 7`",
		"## ⏰ Scheduled wake-ups (advisory)",
		"## System inventory of your taken-over threads (most recent first)",
		"Goal: Ship full handoff parity",
		"Requests for you: #501 from coord@sentinel (open)",
		"Requests you are waiting on: #502 → worker@sentinel",
		`Active documents: note #8 "Scratchpad"`,
		"Handoff note:",
		"Please finish lot 2A.",
	} {
		if !strings.Contains(normal, want) {
			t.Errorf("normal instruction missing %q\n--- full ---\n%s", want, normal)
		}
	}

	threads[0].Attachments = []HandoffAttachment{
		{ID: 301, Name: "design-spec.pdf", ContentType: "application/pdf", SizeBytes: 4096},
	}
	recent[42][0].Attachments = []HandoffAttachment{
		{ID: 302, Name: "screenshot.png", ContentType: "image/png", SizeBytes: 2048},
	}

	emergency := BuildSuccessorInstruction(HandoffInstructionInput{
		Requester:      "Agora",
		OldSession:     "dev@sentinel#abcde",
		OriginalRole:   "Backend engineer",
		OriginalBrief:  "Deliver the failover fix.",
		EmergencyCause: UnavailableCauseSuspended,
		Threads:        threads,
		RecentMessages: recent,
		FallbackCredit: true,
	})
	for _, want := range []string{
		"⚠️ EMERGENCY RELAUNCH — there was a cut-off (subscription suspended by the human)",
		"WARNING — emergency relaunch after cut-off (no handoff note from predecessor)",
		"Cause: subscription suspended by the human.",
		"Agora did not summarize or guess what happened before.",
		"## Original role (verbatim)",
		"Backend engineer",
		"## Original brief (verbatim)",
		"Deliver the failover fix.",
		"## Attachments on your taken-over threads (verbatim)",
		`#301 "design-spec.pdf" (application/pdf, 4.0 KB) — ` + "`agora file 42 301`",
		`#302 "screenshot.png" (image/png, 2.0 KB) — ` + "`agora file 42 302`",
		"Recent thread history (expanded emergency excerpt provided by Agora)",
		"Up to the 15 latest messages",
	} {
		if !strings.Contains(emergency, want) {
			t.Errorf("emergency instruction missing %q\n--- full ---\n%s", want, emergency)
		}
	}

	// Verify all three unavailability causes render their exact factual labels.
	for cause, wantLabel := range map[UnavailableCause]string{
		UnavailableCauseExhausted:      "subscription credit exhausted",
		UnavailableCauseSuspended:      "subscription suspended by the human",
		UnavailableCauseLaunchFailures: "repeated launch failures",
	} {
		got := BuildSuccessorInstruction(HandoffInstructionInput{
			Requester:      "Agora",
			OldSession:     "dev@sentinel#abcde",
			EmergencyCause: cause,
			Threads:        threads,
		})
		if !strings.Contains(got, "Cause: "+wantLabel+".") {
			t.Errorf("cause %q missing label %q\n%s", cause, wantLabel, got)
		}
	}
}

func TestSuccessorFirstSentenceStaysInside(t *testing.T) {
	now := time.Date(2026, 12, 7, 19, 0, 0, 0, time.UTC)
	thread := func(id int64, age time.Duration, outside, alone bool) HandoffThreadInventory {
		at := now.Add(-age)
		return HandoffThreadInventory{ID: id, Subject: fmt.Sprintf("thread %d", id), LastActivityAt: &at, Outside: outside, Alone: alone}
	}
	for _, tc := range []struct {
		name    string
		threads []HandoffThreadInventory
		where   string
		neutral bool
	}{
		{"most recent", []HandoffThreadInventory{thread(1, time.Hour, false, false), thread(2, 2*time.Hour, false, false)}, "#1", false},
		{"most recent read outside", []HandoffThreadInventory{thread(1, time.Hour, true, false), thread(2, 2*time.Hour, false, false)}, "#2", false},
		{"only alone is inside", []HandoffThreadInventory{thread(1, time.Hour, true, false), thread(2, 2*time.Hour, false, true)}, "#2", false},
		{"all read outside", []HandoffThreadInventory{thread(1, time.Hour, true, false), thread(2, 2*time.Hour, true, false)}, "#1", true},
		{"unknown threads", nil, "the last active of your threads (agora threads)", true},
	} {
		for _, emergency := range []bool{false, true} {
			got := BuildSuccessorInstruction(HandoffInstructionInput{HandoffNote: "Note.", Threads: tc.threads, FallbackCredit: emergency})
			if !strings.Contains(got, "sentence in "+tc.where+", and only there") {
				t.Errorf("%s (emergency %v): want the sentence in %s\n%s", tc.name, emergency, tc.where, got)
			}
			if neutral := strings.Contains(got, "one short neutral sentence"); neutral != tc.neutral {
				t.Errorf("%s (emergency %v): neutral = %v, want %v", tc.name, emergency, neutral, tc.neutral)
			}
			for _, want := range []string{"Agora waits for this message", "what it says of one must not reach another"} {
				if !strings.Contains(got, want) {
					t.Errorf("%s (emergency %v): missing %q", tc.name, emergency, want)
				}
			}
		}
	}
}

func TestResolveSuccessorModelEffortAndIsolation(t *testing.T) {
	// Same tool: inherits model and reasoning.
	m, r := ResolveSuccessorModelEffort(nil, "claude-opus-5-5", "high", false, "claude-code")
	if m != "claude-opus-5-5" || r != "high" {
		t.Fatalf("same-tool inherit = (%q, %q), want (claude-opus-5-5, high)", m, r)
	}

	// Cross-tool: purges old tool's model and reasoning.
	m, r = ResolveSuccessorModelEffort(nil, "claude-opus-5-5", "max", true, "gemini")
	if m != "" || r != "" {
		t.Fatalf("cross-tool purge = (%q, %q), want empty", m, r)
	}

	// Cross-tool with explicit model and incompatible effort ("max" not valid on gemini): purges effort.
	expModel := "gemini-4-neon-high"
	expMax := "max"
	m, r = ResolveSuccessorModelEffort(&HandoffChoice{Tool: "gemini", Model: &expModel, Reasoning: &expMax}, "claude-opus-5-5", "max", true, "gemini")
	if m != "gemini-4-neon-high" || r != "" {
		t.Fatalf("cross-tool incompatible effort = (%q, %q), want (gemini-4-neon-high, \"\")", m, r)
	}

	// Isolation: kept on claude-code, purged on tool change to gemini.
	prev := map[string]any{"isolation": "worktree"}
	if iso := IsolationForSuccessor(prev, "claude-code", false); iso != "worktree" {
		t.Fatalf("same-tool isolation = %q, want worktree", iso)
	}
	if iso := IsolationForSuccessor(prev, "gemini", true); iso != "" {
		t.Fatalf("cross-tool isolation = %q, want empty", iso)
	}
}

func TestCheckHandoffAttachment(t *testing.T) {
	if reason := CheckHandoffAttachment(10, 10, 1, 1, "agora", "agora", ""); reason != "" {
		t.Fatalf("same agent should pass, got %q", reason)
	}
	if reason := CheckHandoffAttachment(10, 20, 1, 1, "agora", "agora", ""); reason == "" {
		t.Fatal("different agent without tool change should be refused")
	}
	if reason := CheckHandoffAttachment(10, 20, 1, 1, "agora", "agora", "gemini"); reason != "" {
		t.Fatalf("cross-tool same machine+repo should pass, got %q", reason)
	}
	if reason := CheckHandoffAttachment(10, 20, 1, 2, "agora", "agora", "gemini"); reason == "" {
		t.Fatal("cross-tool different machine should be refused")
	}
	if reason := CheckHandoffAttachment(10, 20, 1, 1, "agora", "other-repo", "gemini"); reason == "" {
		t.Fatal("cross-tool different repo should be refused")
	}
}

func TestDecideHandoffThreadRights(t *testing.T) {
	i64 := func(v int64) *int64 { return &v }

	tests := []struct {
		name string
		in   HandoffThreadRightsInput
		want HandoffThreadRightsTransfer
	}{
		{
			name: "same agent does not trigger cross-agent transfer",
			in: HandoffThreadRightsInput{
				PredecessorAgentID:   10,
				PredecessorSessionID: 100,
				SuccessorAgentID:     10,
				PredecessorRole:      "creator",
				CreatedBy:            10,
				CreatedSession:       i64(100),
				MandateHolder:        i64(10),
				MandateSession:       i64(100),
			},
			want: HandoffThreadRightsTransfer{},
		},
		{
			name: "invalid agent IDs do not transfer",
			in: HandoffThreadRightsInput{
				PredecessorAgentID:   0,
				PredecessorSessionID: 100,
				SuccessorAgentID:     20,
				CreatedBy:            0,
			},
			want: HandoffThreadRightsTransfer{},
		},
		{
			name: "cross-agent matching session transfers creator and mandate",
			in: HandoffThreadRightsInput{
				PredecessorAgentID:   10,
				PredecessorSessionID: 100,
				SuccessorAgentID:     20,
				PredecessorRole:      "creator",
				CreatedBy:            10,
				CreatedSession:       i64(100),
				MandateHolder:        i64(10),
				MandateSession:       i64(100),
			},
			want: HandoffThreadRightsTransfer{TransferCreator: true, TransferMandate: true},
		},
		{
			name: "cross-agent null sessions transfer when predecessor agent leaves thread",
			in: HandoffThreadRightsInput{
				PredecessorAgentID:   10,
				PredecessorSessionID: 100,
				SuccessorAgentID:     20,
				PredecessorRole:      "member",
				CreatedBy:            10,
				CreatedSession:       nil,
				MandateHolder:        i64(10),
				MandateSession:       nil,
				PredecessorStillIn:   false,
			},
			want: HandoffThreadRightsTransfer{TransferCreator: true, TransferMandate: true},
		},
		{
			name: "cross-agent stale session pointers transfer when predecessor agent leaves thread",
			in: HandoffThreadRightsInput{
				PredecessorAgentID:   10,
				PredecessorSessionID: 100,
				SuccessorAgentID:     20,
				PredecessorRole:      "member",
				CreatedBy:            10,
				CreatedSession:       i64(99),
				MandateHolder:        i64(10),
				MandateSession:       i64(99),
				PredecessorStillIn:   false,
			},
			want: HandoffThreadRightsTransfer{TransferCreator: true, TransferMandate: true},
		},
		{
			name: "cross-agent creator role transfers creator even when another session remains",
			in: HandoffThreadRightsInput{
				PredecessorAgentID:   10,
				PredecessorSessionID: 100,
				SuccessorAgentID:     20,
				PredecessorRole:      "creator",
				CreatedBy:            10,
				CreatedSession:       nil,
				MandateHolder:        i64(10),
				MandateSession:       nil,
				PredecessorStillIn:   true,
			},
			want: HandoffThreadRightsTransfer{TransferCreator: true, TransferMandate: false},
		},
		{
			name: "cross-agent does not steal rights held by another remaining session of predecessor agent",
			in: HandoffThreadRightsInput{
				PredecessorAgentID:   10,
				PredecessorSessionID: 100,
				SuccessorAgentID:     20,
				PredecessorRole:      "member",
				CreatedBy:            10,
				CreatedSession:       i64(101),
				MandateHolder:        i64(10),
				MandateSession:       i64(101),
				PredecessorStillIn:   true,
			},
			want: HandoffThreadRightsTransfer{TransferCreator: false, TransferMandate: false},
		},
		{
			name: "cross-agent does not steal agent-level rights while another session remains",
			in: HandoffThreadRightsInput{
				PredecessorAgentID:   10,
				PredecessorSessionID: 100,
				SuccessorAgentID:     20,
				PredecessorRole:      "member",
				CreatedBy:            10,
				CreatedSession:       nil,
				MandateHolder:        i64(10),
				MandateSession:       nil,
				PredecessorStillIn:   true,
			},
			want: HandoffThreadRightsTransfer{TransferCreator: false, TransferMandate: false},
		},
		{
			name: "cross-agent transfers session-owned rights even if another session of predecessor remains",
			in: HandoffThreadRightsInput{
				PredecessorAgentID:   10,
				PredecessorSessionID: 100,
				SuccessorAgentID:     20,
				PredecessorRole:      "member",
				CreatedBy:            10,
				CreatedSession:       i64(100),
				MandateHolder:        i64(10),
				MandateSession:       i64(100),
				PredecessorStillIn:   true,
			},
			want: HandoffThreadRightsTransfer{TransferCreator: true, TransferMandate: true},
		},
		{
			name: "cross-agent never steals third-party creator or mandate",
			in: HandoffThreadRightsInput{
				PredecessorAgentID:   10,
				PredecessorSessionID: 100,
				SuccessorAgentID:     20,
				PredecessorRole:      "creator",
				CreatedBy:            30,
				CreatedSession:       i64(300),
				MandateHolder:        i64(30),
				MandateSession:       i64(300),
				PredecessorStillIn:   false,
			},
			want: HandoffThreadRightsTransfer{TransferCreator: false, TransferMandate: false},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := DecideHandoffThreadRights(tc.in)
			if got != tc.want {
				t.Fatalf("DecideHandoffThreadRights(%+v) = %+v, want %+v", tc.in, got, tc.want)
			}
		})
	}
}

func TestEvaluateHandoffReturnAndCooldown(t *testing.T) {
	base := time.Date(2026, 12, 7, 18, 0, 0, 0, time.UTC)
	doneH := Handoff{ID: 1, State: HandoffStateDone, DoneAt: &base}

	// Expected before deadline.
	st := EvaluateHandoffReturn(doneH, nil, base.Add(5*time.Minute), 10)
	if st == nil || st.State != HandoffReturnExpected {
		t.Fatalf("expected state 'expected', got %+v", st)
	}

	// Silent after deadline.
	st = EvaluateHandoffReturn(doneH, nil, base.Add(11*time.Minute), 10)
	if st == nil || st.State != HandoffReturnSilent {
		t.Fatalf("expected state 'silent', got %+v", st)
	}

	// Returned once successor posts.
	retAt := base.Add(2 * time.Minute)
	st = EvaluateHandoffReturn(doneH, &retAt, base.Add(20*time.Minute), 10)
	if st == nil || st.State != HandoffReturnReturned || st.ReturnedAt == nil || !st.ReturnedAt.Equal(retAt) {
		t.Fatalf("expected state 'returned', got %+v", st)
	}

	// 30m AFTER_RETURN guard.
	if !HandoffReturnCooldownActive(&retAt, &base, retAt.Add(29*time.Minute)) {
		t.Fatal("expected cooldown active at +29m")
	}
	if HandoffReturnCooldownActive(&retAt, &base, retAt.Add(30*time.Minute)) {
		t.Fatal("expected cooldown expired at +30m")
	}

	// Soft end 5m guard.
	if !HandoffSoftEndShouldWait(true, &base, base.Add(4*time.Minute)) {
		t.Fatal("expected soft end wait while in-turn within 5m")
	}
	if HandoffSoftEndShouldWait(true, &base, base.Add(5*time.Minute)) {
		t.Fatal("expected soft end force after 5m")
	}
	if HandoffSoftEndShouldWait(false, &base, base.Add(1*time.Minute)) {
		t.Fatal("expected immediate end when idle")
	}
}

func TestTruncateBreadcrumbLineMultiByteBoundaries(t *testing.T) {
	// Each multi-byte character sits at rune 197, where a raw byte cut at
	// 197 bytes (the former "line[:197] + ..." rule) would split it.
	cases := []struct {
		name string
		char string
	}{
		{"accented letter", "é"},
		{"em dash", "—"},
		{"typographic apostrophe", "’"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			line := strings.Repeat("a", 196) + tc.char + strings.Repeat("b", 50)
			got := TruncateBreadcrumbLine(line)
			if !utf8.ValidString(got) {
				t.Fatalf("truncated line is not valid UTF-8: %q", got)
			}
			if n := utf8.RuneCountInString(got); n != HandoffBreadcrumbMax {
				t.Fatalf("truncated line has %d runes, want %d: %q", n, HandoffBreadcrumbMax, got)
			}
			if !strings.HasSuffix(got, "...") {
				t.Fatalf("truncated line missing ellipsis: %q", got)
			}
			if !strings.Contains(got, tc.char) {
				t.Fatalf("truncated line lost the boundary character %q: %q", tc.char, got)
			}
		})
	}

	// Short and exactly-at-limit lines are returned unchanged.
	short := "Handoff requested by owner"
	if got := TruncateBreadcrumbLine(short); got != short {
		t.Fatalf("short line changed: %q", got)
	}
	exact := strings.Repeat("é", HandoffBreadcrumbMax)
	if got := TruncateBreadcrumbLine(exact); got != exact {
		t.Fatalf("at-limit line changed: %d runes", utf8.RuneCountInString(got))
	}

	// A line of multi-byte runes only (more bytes than the limit, runes at
	// the limit plus more) keeps 197 runes plus the ellipsis.
	long := TruncateBreadcrumbLine(strings.Repeat("é", 300))
	if !utf8.ValidString(long) || utf8.RuneCountInString(long) != HandoffBreadcrumbMax || !strings.HasSuffix(long, "...") {
		t.Fatalf("all-multi-byte truncation wrong: %q", long)
	}
}
