package domain

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"agora/shared/apiv3"
)

func TestIsConductGuardrailCode(t *testing.T) {
	t.Parallel()

	guardrails := []apiv3.RefusalCode{
		apiv3.CodeNotReceived,
		apiv3.CodeQuestionAlreadyOpen,
		apiv3.CodeSelfContainedConfirmReq,
		CodeJournalRefused,
		apiv3.CodePendingRequests,
		apiv3.CodeConfirmationRequired,
	}
	for _, code := range guardrails {
		if !IsConductGuardrailCode(code) {
			t.Errorf("IsConductGuardrailCode(%q) = false, want true", code)
		}
	}

	nonGuardrails := []apiv3.RefusalCode{
		apiv3.CodeThreadClosed,
		apiv3.CodeNotParticipant,
		apiv3.CodeInvalidField,
		apiv3.CodeNotFound,
		apiv3.CodeAccessDenied,
		apiv3.CodeMissingToken,
	}
	for _, code := range nonGuardrails {
		if IsConductGuardrailCode(code) {
			t.Errorf("IsConductGuardrailCode(%q) = true, want false", code)
		}
	}
}

func TestDetectVolatileGoalTriggers(t *testing.T) {
	t.Parallel()

	if got := DetectVolatileGoalTriggers("Stabilize auth middleware"); len(got) != 0 {
		t.Fatalf("stable goal triggers = %v, want empty", got)
	}
	// 2 or 3 tickets (targeted batch) and 2 dates (dated event) must not trigger.
	if got := DetectVolatileGoalTriggers("Deliver ABC-12, ABC-13 and ABC-14"); len(got) != 0 {
		t.Fatalf("3-ticket batch triggers = %v, want empty", got)
	}
	if got := DetectVolatileGoalTriggers("Demo 08/12 then review 15/12"); len(got) != 0 {
		t.Fatalf("2-date event triggers = %v, want empty", got)
	}
	// 4+ tickets and 3+ dates do trigger.
	if got := DetectVolatileGoalTriggers("Deliver ABC-12, ABC-13, ABC-14, ABC-15 in progress ✅"); !reflect.DeepEqual(got, []string{"multiple_tickets", "status_log", "status_emoji"}) {
		t.Fatalf("multi-trigger = %v", got)
	}
	if got := DetectVolatileGoalTriggers("Merged commit a1b2c3d"); !reflect.DeepEqual(got, []string{"commit_sha"}) {
		t.Fatalf("sha trigger = %v", got)
	}
	if got := DetectVolatileGoalTriggers("Milestones 01/12, 08/12 and 15/12"); !reflect.DeepEqual(got, []string{"multiple_dates"}) {
		t.Fatalf("dates trigger = %v", got)
	}
	if hint := DetectVolatileGoalHint("Merged commit a1b2c3d"); hint != VolatileGoalHintMessage {
		t.Fatalf("DetectVolatileGoalHint = %q, want canonical hint", hint)
	}
}

func TestAlsoTriggeredConductRules(t *testing.T) {
	t.Parallel()

	rLong := &ConductReminder{Rule: ConductRuleTooLong}
	rBurst := &ConductReminder{Rule: ConductRuleBurst}
	rGoal := &ConductReminder{Rule: ConductRuleGoalStale}
	got := AlsoTriggeredConductRules(ConductRuleTooLong, nil, rGoal, rLong, rBurst, rBurst)
	want := []string{ConductRuleBurst, ConductRuleGoalStale}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("AlsoTriggeredConductRules = %v, want %v", got, want)
	}
}

func TestSecondsSinceAndPrevCharsHelpers(t *testing.T) {
	t.Parallel()

	a1, s1 := int64(10), int64(100)
	a2, s2 := int64(20), int64(200)
	author := ConductAuthor{AgentID: &a1, SessionID: &s1}
	now := time.Date(2026, 12, 8, 12, 10, 0, 0, time.UTC)

	recent := []ConductRecentMessage{
		{ID: 3, Kind: MessageKindSystem, AuthorAgent: &a1, AuthorSession: &s1, Content: "sys", CreatedAt: now.Add(-10 * time.Second)},
		{ID: 2, Kind: MessageKindMessage, AuthorAgent: &a1, AuthorSession: &s1, Content: "  hello world  ", CreatedAt: now.Add(-600 * time.Second)},
		{ID: 1, Kind: MessageKindMessage, AuthorAgent: &a2, AuthorSession: &s2, Content: "peer", CreatedAt: now.Add(-900 * time.Second)},
	}
	gap := SecondsSinceAuthorLastMessage(recent, author, now)
	if gap == nil || *gap != 600 {
		t.Fatalf("gap = %v, want 600", gap)
	}
	prevChars := PrevAuthorMessageChars(recent, author)
	if prevChars == nil || *prevChars != 11 {
		t.Fatalf("prevChars = %v, want 11", prevChars)
	}

	// When another participant spoke most recently, both helpers return nil.
	peerFirst := []ConductRecentMessage{recent[2], recent[1]}
	if g := SecondsSinceAuthorLastMessage(peerFirst, author, now); g != nil {
		t.Fatalf("expected nil gap when peer spoke last, got %d", *g)
	}
	if pc := PrevAuthorMessageChars(peerFirst, author); pc != nil {
		t.Fatalf("expected nil prevChars when peer spoke last, got %d", *pc)
	}
}

func TestNormalizeWriteRefusalRecord(t *testing.T) {
	t.Parallel()

	zero := int64(0)
	longUA := strings.Repeat("x", 260)
	rec := NormalizeWriteRefusalRecord(WriteRefusalRecord{
		SessionID: &zero,
		AgentID:   &zero,
		ThreadID:  &zero,
		Status:    409,
		Code:      strings.Repeat("a", 80),
		UserAgent: &longUA,
	})
	if rec.Operation != "message" {
		t.Fatalf("operation = %q, want message", rec.Operation)
	}
	if len(rec.Code) != 60 {
		t.Fatalf("code len = %d, want 60", len(rec.Code))
	}
	if rec.UserAgent == nil || len(*rec.UserAgent) != 200 {
		t.Fatalf("user_agent len = %v, want 200", rec.UserAgent)
	}
	if rec.SessionID != nil || rec.AgentID != nil || rec.ThreadID != nil {
		t.Fatalf("expected zero IDs normalized to nil: %+v", rec)
	}
}

func TestBuildConductWindowReport(t *testing.T) {
	t.Parallel()

	report := BuildConductWindowReport(7,
		[]ConductRuleStats{
			{Rule: ConductRuleBurst, Reminded: 3, Followed: 1, Blocked: 0},
			{Rule: ConductRuleTooLong, Reminded: 6, Followed: 4, Blocked: 0},
			{Rule: string(apiv3.CodeNotReceived), Reminded: 0, Followed: 0, Blocked: 5},
			// Defensive clamp: followed > reminded must not yield negative ignored.
			{Rule: ConductRuleGoalStale, Reminded: 2, Followed: 5, Blocked: 0},
		},
		[]ConductAgentStats{
			{AgentID: 2, AgentHandle: "beta@host", Reminded: 2, Followed: 2, Blocked: 1},
			{AgentID: 1, AgentHandle: "alpha@host", Reminded: 9, Followed: 5, Blocked: 4},
		},
	)

	if report.Days != 7 {
		t.Fatalf("days = %d, want 7", report.Days)
	}
	if report.Totals.Reminded != 11 || report.Totals.Followed != 7 || report.Totals.Ignored != 4 || report.Totals.Blocked != 5 {
		t.Fatalf("unexpected totals: %+v", report.Totals)
	}
	if report.Totals.FollowRate == nil || *report.Totals.FollowRate != 0.6364 {
		t.Fatalf("totals follow_rate = %v, want 0.6364", report.Totals.FollowRate)
	}
	// Sorted by (reminded + blocked) DESC: too_long (6), not_received (5), burst (3), goal_stale (2).
	wantOrder := []string{ConductRuleTooLong, string(apiv3.CodeNotReceived), ConductRuleBurst, ConductRuleGoalStale}
	gotOrder := make([]string, len(report.ByRule))
	for i, r := range report.ByRule {
		gotOrder[i] = r.Rule
	}
	if !reflect.DeepEqual(gotOrder, wantOrder) {
		t.Fatalf("by_rule order = %v, want %v", gotOrder, wantOrder)
	}
	// not_received has reminded=0 -> FollowRate must be nil.
	if report.ByRule[1].FollowRate != nil {
		t.Fatalf("expected nil follow_rate when reminded=0, got %v", *report.ByRule[1].FollowRate)
	}
	// goal_stale clamped: followed=2, ignored=0, rate=1.0.
	if report.ByRule[3].Followed != 2 || report.ByRule[3].Ignored != 0 || report.ByRule[3].FollowRate == nil || *report.ByRule[3].FollowRate != 1.0 {
		t.Fatalf("expected clamped goal_stale stats, got %+v", report.ByRule[3])
	}
	// Agents sorted by (reminded + blocked) DESC: alpha (13), beta (3).
	if len(report.ByAgent) != 2 || report.ByAgent[0].AgentHandle != "alpha@host" {
		t.Fatalf("unexpected agent order: %+v", report.ByAgent)
	}
}

func TestCountsAsBurstFollowUp(t *testing.T) {
	t.Parallel()

	a1, s1 := int64(10), int64(100)
	a2, s2 := int64(20), int64(200)
	author := ConductAuthor{AgentID: &a1, SessionID: &s1}
	now := time.Date(2026, 12, 8, 12, 10, 0, 0, time.UTC)

	prevMsg := ConductRecentMessage{
		ID:            2,
		Kind:          MessageKindMessage,
		AuthorAgent:   &a1,
		AuthorSession: &s1,
		Content:       "Longer explanatory message that is not a short initial ack because it contains plenty of detailed context and explanation for the human reader to understand everything clearly before deciding on the question.",
		CreatedAt:     now.Add(-15 * time.Second),
	}
	peerMsg := ConductRecentMessage{
		ID:            1,
		Kind:          MessageKindMessage,
		AuthorAgent:   &a2,
		AuthorSession: &s2,
		Content:       "peer reply",
		CreatedAt:     now.Add(-5 * time.Minute),
	}

	// Quick human question paired with a message is exempted from burst and MUST NOT count as burst follow-up.
	if CountsAsBurstFollowUp([]ConductRecentMessage{prevMsg, peerMsg}, author, now, MessageKindRequest, true, 60) {
		t.Fatal("quick human question paired with prior message must not count as burst follow-up")
	}

	// Request cards are excluded from burst entirely and must not count as burst follow-up even after >= 60s.
	olderMsg := prevMsg
	olderMsg.CreatedAt = now.Add(-65 * time.Second)
	if CountsAsBurstFollowUp([]ConductRecentMessage{olderMsg, peerMsg}, author, now, MessageKindRequest, false, 60) {
		t.Fatal("request card must not count as burst follow-up")
	}

	// Rapid normal message within 60s does not count as follow-up.
	if CountsAsBurstFollowUp([]ConductRecentMessage{prevMsg, peerMsg}, author, now, MessageKindMessage, false, 60) {
		t.Fatal("rapid message within burst window must not count as burst follow-up")
	}

	// Message after >= 60s counts as genuine burst follow-up.
	if !CountsAsBurstFollowUp([]ConductRecentMessage{olderMsg, peerMsg}, author, now, MessageKindMessage, false, 60) {
		t.Fatal("message after >= 60s should count as burst follow-up")
	}

	// Message after another participant spoke counts as genuine burst follow-up.
	if !CountsAsBurstFollowUp([]ConductRecentMessage{peerMsg}, author, now, MessageKindMessage, false, 60) {
		t.Fatal("message after peer turn should count as burst follow-up")
	}

	// Short initial ack exemption must also NOT count as burst follow-up.
	shortAck := ConductRecentMessage{
		ID:            3,
		Kind:          MessageKindMessage,
		AuthorAgent:   &a1,
		AuthorSession: &s1,
		Content:       "Got it, checking now.",
		CreatedAt:     now.Add(-10 * time.Second),
	}
	if CountsAsBurstFollowUp([]ConductRecentMessage{shortAck, peerMsg}, author, now, MessageKindMessage, false, 60) {
		t.Fatal("short initial ack exemption must not count as burst follow-up")
	}
}
