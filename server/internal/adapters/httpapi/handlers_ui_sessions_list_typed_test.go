package httpapi

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"odea/server/internal/app"
	"odea/server/internal/ports"
)

// The typed uiSessionsListResponse must reproduce the exact JSON contract of
// the previous untyped literals: same keys, nulls for nullable fields,
// omitempty only for the conditionally-added ones, and [] (never null) for
// the threads lists.
func TestUISessionsListJSONContract(t *testing.T) {
	empty := uiSessionsListResponse{Sessions: make([]uiSessionItem, 0)}
	raw, err := json.Marshal(empty)
	if err != nil {
		t.Fatalf("marshal empty response: %v", err)
	}
	body := string(raw)
	for _, want := range []string{
		`"sessions":[]`, `"open":0`, `"ended":0`, `"ended_since_days":0`,
		`"active":false`, `"auto_handoff":null`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %s in %s", want, body)
		}
	}

	role := "dev"
	tier := "paid"
	acc := int64(3)
	at := time.Date(2026, 12, 15, 20, 0, 0, 0, time.UTC)
	filled := uiSessionsListResponse{
		Sessions: []uiSessionItem{{
			ID: 9, Code: "abcde", Role: &role, DisplayName: "dev", Agent: "a", Handle: "a@h",
			Machine: "h", AgentType: "gemini", Repo: "odea", Spaces: []string{},
			ToolAccountID: &acc, Provider: usageStrPtr("google"), BillingTier: &tier,
			Effort: &uiSessionEffort{Level: "high", Source: "requested"},
			Threads: uiSessionThreads{
				Open:   []uiSessionThreadRef{{ID: 4, Subject: "s", Participating: true}},
				Closed: []uiSessionThreadRef{{ID: 5, Subject: "c", Participating: true, State: "archived"}},
			},
			LastActivity: uiSessionLastActivity{At: at.Format(time.RFC3339Nano), Source: "message"},
			LastSeenAt:   at.Format(time.RFC3339Nano),
			StartedAt:    at.Format(time.RFC3339Nano),
			End:          buildUISessionEndPolicy(ports.UISessionListRow{}, true, nil),
			Origin:       uiSessionOrigin{Agora: true},
			RequestedEffort: &uiSessionActionRef{ID: 11, State: "requested",
				RequestedAt: at.Format(time.RFC3339Nano), Level: "advanced"},
			Handoff: &uiSessionHandoff{ID: 12, State: "deposited", HasNote: true, Trigger: "context"},
		}},
	}
	rawF, err := json.Marshal(filled)
	if err != nil {
		t.Fatalf("marshal filled response: %v", err)
	}
	filledBody := string(rawF)
	for _, want := range []string{
		`"usage":null`, `"role":"dev"`, `"spaces":[]`, `"provider":"google"`,
		`"billing_tier":"paid"`, `"tool_account_id":3`, `"waiting":null`,
		`"waiting_until":null`, `"resume":null`, `"level":null`,
		`"requested_level":null`, `"requested_effort":{"id":11,"state":"requested",` +
			`"requested_at":"2026-12-15T20:00:00Z","level":"advanced"}`,
		`"threads":{"open":[{"id":4,"subject":"s","participating":true,"by_session":false}],` +
			`"closed":[{"id":5,"subject":"c","participating":true,"by_session":false,"state":"archived"}]}`,
		`"origin":{"agora":true}`,
		`"end":{"mode":"process","via":"launch","reason_code":"session_spawned"}`,
		`"handoff":{"id":12,"state":"deposited","has_note":true,"trigger":"context"}`,
		`"takeover_of":null`,
	} {
		if !strings.Contains(filledBody, want) {
			t.Fatalf("missing %s in %s", want, filledBody)
		}
	}
	// A session with a declared reasoning carries its effort and a resolved level.
	reasoning := "high"
	bCtx := uiSessionBuildContext{now: at, snap: app.UISessionsSnapshot{}}
	model := "claude-opus-5-5"
	item := buildUISessionItem(bCtx, ports.UISessionListRow{
		ID: 21, AgentID: 1, MachineID: 10, Code: "s3", Agent: "alice", AgentType: "claude-code",
		Model: &model, Reasoning: &reasoning,
		StartedAt: at, LastSeenAt: at,
	})
	if item.Effort == nil || item.Effort.Level != "high" || item.Effort.Source != "requested" {
		t.Fatalf("expected structured effort, got %#v", item.Effort)
	}
	if item.Level == nil || *item.Level != "expert" {
		t.Fatalf("expected the high effort of claude-opus-5-5 to resolve to expert, got %#v", item.Level)
	}
	rawResolved, err := json.Marshal(item)
	if err != nil {
		t.Fatalf("marshal resolved level item: %v", err)
	}
	if !strings.Contains(string(rawResolved), `"level":"expert"`) {
		t.Fatalf("expected \"level\":\"expert\" in %s", rawResolved)
	}
	// An unresolved session carries a nil level that serializes as "level":null.
	unresolved := buildUISessionItem(bCtx, ports.UISessionListRow{
		ID: 22, AgentID: 1, MachineID: 10, Code: "s4", Agent: "alice", AgentType: "claude-code",
		StartedAt: at, LastSeenAt: at,
	})
	if unresolved.Level != nil {
		t.Fatalf("expected nil level for unresolved session, got %#v", unresolved.Level)
	}
	rawNull, err := json.Marshal(unresolved)
	if err != nil {
		t.Fatalf("marshal unresolved level item: %v", err)
	}
	if !strings.Contains(string(rawNull), `"level":null`) {
		t.Fatalf("expected \"level\":null in %s", rawNull)
	}

	// End policy without the spawned variant must omit "via".
	plain := buildUISessionEndPolicy(ports.UISessionListRow{}, false, nil)
	rawP, _ := json.Marshal(plain)
	if strings.Contains(string(rawP), `"via"`) || !strings.Contains(string(rawP), `"mode":"agora_only"`) {
		t.Fatalf("plain end policy: %s", rawP)
	}
	// Billing tier: empty serializes as null.
	if sessionBillingTierPtr("") != nil {
		t.Fatal("empty billing tier must be nil")
	}
}
