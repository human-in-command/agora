package httpapi

import (
	"context"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

func TestFrontContractReactionWhoAndLabel(t *testing.T) {
	uid1 := int64(10)
	uid2 := int64(20)
	sid := int64(99)
	actor := domain.Actor{Kind: domain.ActorOperator, UserID: uid1}

	groups := domain.GroupReactions([]domain.Reaction{
		{
			Emoji:       "👍",
			UserID:      &uid1,
			AgentName:   "operator",
			MachineName: "agora",
		},
		{
			Emoji:       "👍",
			UserID:      &uid2,
			SessionID:   &sid,
			AgentName:   "worker",
			MachineName: "host-a",
			SessionCode: "abcde",
		},
	}, actor)

	got := reactionGroupsToJSON(groups)
	if len(got) != 1 {
		t.Fatalf("expected 1 reaction group, got %d", len(got))
	}
	g := got[0]
	if g["label"] != "Agree" {
		t.Fatalf("label=%v, want Agree", g["label"])
	}
	if g["mine"] != true {
		t.Fatalf("mine=%v, want true", g["mine"])
	}
	who, ok := g["who"].([]map[string]any)
	if !ok || len(who) != 2 {
		t.Fatalf("expected who with 2 entries, got %#v", g["who"])
	}
	if who[0]["name"] != "operator" || who[0]["me"] != true {
		t.Fatalf("who[0]=%#v, want name=operator me=true", who[0])
	}
	if who[1]["name"] != "worker" || who[1]["me"] != false {
		t.Fatalf("who[1]=%#v, want name=worker me=false", who[1])
	}
}

func TestFrontContractGatewayPresencePaceAndState(t *testing.T) {
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)

	never := buildGatewayPresence(nil, nil, 0, now)
	if never["state"] != "never" || never["since_s"] != nil || never["pace_s"] != nil {
		t.Fatalf("never presence=%#v", never)
	}

	seen := now.Add(-30 * time.Second)
	prev := seen.Add(-45 * time.Second)
	active := buildGatewayPresence(&seen, &prev, 120, now)
	if active["state"] != "active" || active["since_s"] != int64(30) || active["pace_s"] != int64(45) || active["read_up_to"] != int64(120) {
		t.Fatalf("active presence=%#v", active)
	}

	seenMid := now.Add(-5 * time.Minute)
	mid := buildGatewayPresence(&seenMid, nil, 55, now)
	if mid["state"] != "seen" || mid["pace_s"] != nil {
		t.Fatalf("seen presence=%#v", mid)
	}

	seenOld := now.Add(-20 * time.Minute)
	silent := buildGatewayPresence(&seenOld, nil, 55, now)
	if silent["state"] != "silent" {
		t.Fatalf("silent presence=%#v", silent)
	}
}

func TestFrontContractDeckInboxIncludesDeckStateAndRound(t *testing.T) {
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	item := deckInboxItem{
		row: deckInboxRow{
			ID:            7,
			ThreadID:      42,
			ThreadSubject: "Design Review",
			Title:         "Draft Spec",
			Nature:        "decide",
			Audience:      "human",
			DeckState:     "draft",
			Round:         2,
			CreatedAt:     now,
			ThreadState:   "open",
			LiveBlocks:    3,
			VersionMax:    2,
		},
		state:      "new",
		activityAt: now,
	}
	got := item.toJSON()
	if got["deck_state"] != "draft" {
		t.Fatalf("deck_state=%v, want draft", got["deck_state"])
	}
	if got["round"] != 2 {
		t.Fatalf("round=%v, want 2", got["round"])
	}
}

func TestFrontContractEnrollmentIncludesDecidedAt(t *testing.T) {
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	decided := now.Add(-10 * time.Minute)
	got := enrollmentToJSON(domain.Enrollment{
		UserCode:    "ABC123",
		MachineName: "workstation",
		Kind:        "machine",
		State:       "approved",
		RequestedAt: now.Add(-15 * time.Minute),
		ExpiresAt:   now.Add(15 * time.Minute),
		DecidedAt:   &decided,
		DecidedBy:   "admin",
	}, now)
	if got["decided_at"] != decided.UTC().Format(time.RFC3339Nano) {
		t.Fatalf("decided_at=%v, want %s", got["decided_at"], decided.UTC().Format(time.RFC3339Nano))
	}

	pending := enrollmentToJSON(domain.Enrollment{
		UserCode:    "DEF456",
		MachineName: "laptop",
		Kind:        "machine",
		State:       "pending",
		RequestedAt: now.Add(-5 * time.Minute),
		ExpiresAt:   now.Add(10 * time.Minute),
	}, now)
	if pending["decided_at"] != nil {
		t.Fatalf("pending decided_at=%v, want nil", pending["decided_at"])
	}
}

func TestFrontContractForYouAbandonedHandoffsExcludesDone(t *testing.T) {
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)
	doneAt := now.Add(-10 * time.Minute)
	abandonedAt := now.Add(-5 * time.Minute)

	rt := &Router{deps: Dependencies{Clock: ports.NewFakeClock(now)}}
	actor := domain.Actor{Kind: domain.ActorOperator, UserID: 42}
	out := rt.buildUIForYouJSON(context.Background(), actor, ports.UIForYouData{
		UnseenHandoffs: []ports.UIUnseenHandoff{
			{
				ID:          101,
				SessionID:   11,
				SessionCode: "done1",
				State:       "done",
				TriggerKind: "auto",
				RequestedAt: now.Add(-15 * time.Minute),
				DoneAt:      &doneAt,
			},
			{
				ID:          102,
				SessionID:   12,
				SessionCode: "aban1",
				State:       "abandoned",
				TriggerKind: "auto",
				Reason:      "timeout",
				RequestedAt: now.Add(-12 * time.Minute),
				AbandonedAt: &abandonedAt,
			},
		},
	})

	items, ok := out["abandoned_handoffs"].([]map[string]any)
	if !ok {
		t.Fatalf("abandoned_handoffs has unexpected type %T", out["abandoned_handoffs"])
	}
	if len(items) != 1 {
		t.Fatalf("abandoned_handoffs count = %d, want 1 (items=%#v)", len(items), items)
	}
	if items[0]["id"] != int64(102) {
		t.Fatalf("abandoned_handoffs[0].id = %v, want 102", items[0]["id"])
	}
	if out["badge"] != 1 {
		t.Fatalf("badge = %v, want 1", out["badge"])
	}
}
