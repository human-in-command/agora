package httpapi

import (
	"encoding/json"
	"testing"
	"time"

	"odea/server/internal/domain"
	"odea/server/internal/ports"
)

// The tests in this file prove that the typed session view helpers and
// responses write the exact same JSON bytes as the maps they replaced.
// Free JSON by nature: guestAccessResponse.ExpiresOn (forwarded from the
// gateway event payload's expire_le / deadline field).

func TestSessionAnswerJSONWire(t *testing.T) {
	t.Parallel()
	ts := time.Date(2026, 12, 19, 14, 0, 0, 0, time.UTC)
	assertSameWire(t, "will answer", nil, sessionAnswerJSON(domain.SessionAnswer{State: "listening"}))
	assertSameWire(t, "suspended",
		map[string]any{"reason": "subscription_suspended", "until": nil},
		sessionAnswerJSON(domain.SessionAnswer{State: domain.SessionStateWillNotAnswer, Reason: domain.AnswerReasonSubscriptionSuspended}),
	)
	assertSameWire(t, "paused until",
		map[string]any{"reason": "subscription_paused", "until": ts.UTC().Format(time.RFC3339Nano)},
		sessionAnswerJSON(domain.SessionAnswer{State: domain.SessionStateWillNotAnswer, Reason: domain.AnswerReasonSubscriptionPaused, Until: &ts}),
	)
}

func TestSessionActivityViewWire(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 19, 14, 0, 0, 0, time.UTC)
	since := now.Add(-30 * time.Second)
	actAt := now.Add(-10 * time.Second)
	caps := []byte(`{"present":{"odea/session.activity.read":{"reliability":"observed"}}}`)

	actNil, busyNil := buildSessionActivityView(now, nil, nil, caps)
	assertSameWire(t, "nil presence", nil, actNil)
	if busyNil {
		t.Fatal("expected not busy for nil presence")
	}

	pres := &ports.SessionPresence{
		ActivityState:  "working",
		ActivityDetail: "edit <file> & test",
		ActivitySince:  &since,
		ActivityAt:     &actAt,
		LastSeenAt:     actAt,
	}
	act, busy := buildSessionActivityView(now, nil, pres, caps)
	if !busy {
		t.Fatal("expected busy for working presence")
	}
	former := map[string]any{
		"state":       "working",
		"detail":      "edit <file> & test",
		"since":       since.UTC().Format(time.RFC3339Nano),
		"age_s":       10,
		"stale":       false,
		"reliability": "observed",
	}
	assertSameWire(t, "active presence", former, act)

	staleAt := now.Add(-20 * time.Minute)
	presStale := &ports.SessionPresence{
		ActivityState:  "working",
		ActivityDetail: "ignored",
		ActivityAt:     &staleAt,
		LastSeenAt:     staleAt,
	}
	actStale, _ := buildSessionActivityView(now, nil, presStale, nil)
	formerStale := map[string]any{
		"state":       "unknown",
		"detail":      nil,
		"since":       nil,
		"age_s":       1200,
		"stale":       true,
		"reliability": nil,
	}
	assertSameWire(t, "stale presence", formerStale, actStale)
}

func TestBuildLaunchOfferAccountsWire(t *testing.T) {
	t.Parallel()
	if got := buildLaunchOfferAccounts(domain.Installation{}); got != nil {
		t.Fatalf("empty accounts = %v, want nil", got)
	}
	inst := domain.Installation{
		Accounts: []domain.InstallationAccount{
			{ToolAccountID: 10, Provider: "anthropic", Label: "work <A> & B", IsDefault: true, Models: []byte(`[{"id":"claude-4"}]`)},
			{ToolAccountID: 11, Provider: "openai", Label: "personal", IsDefault: false, Models: nil},
		},
	}
	former := []map[string]any{
		{"tool_account_id": int64(10), "provider": "anthropic", "label": "work <A> & B", "is_default": true, "models": []string{"claude-4"}},
		{"tool_account_id": int64(11), "provider": "openai", "label": "personal", "is_default": false, "models": []string{}},
	}
	assertSameWire(t, "launch offer accounts", former, buildLaunchOfferAccounts(inst))
}

func TestGuestGatewayAccessWire(t *testing.T) {
	t.Parallel()
	if got := guestGatewayAccess(nil); got != nil {
		t.Fatalf("nil = %+v", got)
	}
	if got := guestGatewayAccess(map[string]json.RawMessage{"par": json.RawMessage(`"human"`)}); got != nil {
		t.Fatalf("non-gateway = %+v", got)
	}
	fr := map[string]json.RawMessage{
		"par":       json.RawMessage(`"passerelle"`),
		"etape":     json.RawMessage(`"entree"`),
		"par_qui":   json.RawMessage(`"Alice <org>"`),
		"expire_le": json.RawMessage(`"2026-12-25"`),
	}
	formerFR := map[string]any{"by": "Alice <org>", "expires_on": "2026-12-25", "in": nil, "step": "entry", "up_to": nil}
	assertSameWire(t, "gateway fr", formerFR, guestGatewayAccess(fr))

	enFallback := map[string]json.RawMessage{
		"by":        json.RawMessage(`"gateway"`),
		"stage":     json.RawMessage(`"exit"`),
		"who":       json.RawMessage(`"Bob & Co"`),
		"expire_le": json.RawMessage(`null`),
		"deadline":  json.RawMessage(`"2026-12-31 <midnight> & 00:00"`),
	}
	formerEN := map[string]any{"by": "Bob & Co", "expires_on": "2026-12-31 <midnight> & 00:00", "in": nil, "step": "exit", "up_to": nil}
	assertSameWire(t, "gateway en fallback", formerEN, guestGatewayAccess(enFallback))

	numDeadline := map[string]json.RawMessage{
		"by":       json.RawMessage(`"gateway"`),
		"stage":    json.RawMessage(`"entry"`),
		"who":      json.RawMessage(`"Carol"`),
		"deadline": json.RawMessage(`1735689600`),
	}
	formerNum := map[string]any{"by": "Carol", "expires_on": 1735689600, "in": nil, "step": "entry", "up_to": nil}
	assertSameWire(t, "gateway numeric deadline", formerNum, guestGatewayAccess(numDeadline))

	noDeadline := map[string]json.RawMessage{
		"by":    json.RawMessage(`"gateway"`),
		"stage": json.RawMessage(`"entry"`),
		"who":   json.RawMessage(`"Dave"`),
	}
	formerNil := map[string]any{"by": "Dave", "expires_on": nil, "in": nil, "step": "entry", "up_to": nil}
	assertSameWire(t, "gateway nil expires_on", formerNil, guestGatewayAccess(noDeadline))
}

func TestStructuralSessionLiveState(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 19, 14, 0, 0, 0, time.UTC)
	conn := "connector"
	fresh := now.Add(-10 * time.Second)
	inTurn := true

	if got := structuralSessionLiveState(now, sessionLiveStateInput{Hibernated: true}); got != "hibernated" {
		t.Fatalf("hibernated = %q", got)
	}
	if got := structuralSessionLiveState(now, sessionLiveStateInput{Hibernated: true, HasDisconnection: true}); got != "unreachable" {
		t.Fatalf("hibernated+disconnected = %q", got)
	}
	if got := structuralSessionLiveState(now, sessionLiveStateInput{EndedAt: &fresh}); got != "ended" {
		t.Fatalf("ended = %q", got)
	}
	if got := structuralSessionLiveState(now, sessionLiveStateInput{Presence: &ports.SessionPresence{InTurn: &inTurn}}); got != "busy" {
		t.Fatalf("busy = %q", got)
	}
	if got := structuralSessionLiveState(now, sessionLiveStateInput{Deliverer: &conn, HeartbeatAt: &fresh}); got != "listening" {
		t.Fatalf("listening = %q", got)
	}
	if got := structuralSessionLiveState(now, sessionLiveStateInput{InactiveAfterMin: 5}); got != "inactive" {
		t.Fatalf("inactive = %q", got)
	}
}
