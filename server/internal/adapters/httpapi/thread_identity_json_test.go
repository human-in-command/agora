package httpapi

import (
	"encoding/json"
	"testing"
)

// TestAgentIdentityJSONWireShape pins how an agent shows to its owner, to
// another user, as a human, as a guest and as an agent the page does not know.
// The strings were produced by the map-based encoder before it was typed.
func TestAgentIdentityJSONWireShape(t *testing.T) {
	s := func(v string) *string { return &v }
	i := func(v int64) *int64 { return &v }
	rows := map[string]agentIdentityRow{
		"own":         {AgentID: 1, Handle: "a@m1", Name: "a", Machine: "m1", AgentType: "claude", Repo: "odea", OwnerUserID: 1, SessionID: i(5), SessionCode: s("k3"), SessionRole: s("lead"), Model: s(" opus "), ToolAccountID: i(4), AccountProvider: "anthropic", AccountLabel: " Pro "},
		"own_display": {AgentID: 1, Handle: "a@m1", Name: "a", DisplayName: "Alpha", Machine: "m1", AgentType: "claude", Repo: "odea", OwnerUserID: 1},
		"own_bare":    {Handle: "a@m1", Name: "a", Machine: "m1", Repo: "aucun"},
		"own_empty":   {Handle: "a@m1", Name: "a", Machine: "m1", AgentType: "codex", Repo: "r", OwnerUserID: 1, ToolAccountID: i(0), Model: s("  ")},
		"foreign":     {AgentID: 12, Handle: "x@m9", Name: "x", Machine: "m9", AgentType: "codex", Repo: "other", OwnerUserID: 2, PublicName: "Pub", PublicNameSource: "agent", OwnerDisplayName: "Zed", SessionID: i(7), SessionCode: s("zz"), SessionRole: s("r")},
		"foreign_min": {AgentID: 13, Handle: "x@m9", Name: "x", Machine: "m9", AgentType: "codex", Repo: "other", OwnerUserID: 2},
		"human":       {AgentID: 14, Handle: "h@agora", Name: "h", DisplayName: "H", Machine: "agora", AgentType: "human", Repo: "aucun", OwnerUserID: 2},
		"guest":       {AgentID: 15, Handle: "g@gateway", Name: "g", Machine: "gateway", AgentType: "guest", Repo: "aucun", OwnerUserID: 1},
		"guest_for":   {AgentID: 15, Handle: "g@gateway", Name: "g", Machine: "gateway", AgentType: "guest", Repo: "aucun", OwnerUserID: 2},
	}
	got := map[string]*agentIdentityResponse{"bare": bareIdentity("h")}
	for n, r := range rows {
		got[n+"_v0"] = r.toJSONForViewer(0)
		got[n+"_v1"] = r.toJSONForViewer(1)
	}
	want := map[string]string{
		"bare":           "{\"agent_type\":\"\",\"handle\":\"h\",\"machine\":\"\",\"name\":\"h\",\"repo\":\"aucun\",\"session_code\":null,\"session_id\":null,\"session_role\":null}",
		"foreign_min_v0": "{\"agent_type\":\"codex\",\"handle\":\"x@m9\",\"machine\":\"m9\",\"name\":\"x\",\"repo\":\"other\",\"session_code\":null,\"session_id\":null,\"session_role\":null}",
		"foreign_min_v1": "{\"agent_type\":\"codex\",\"display_name\":\"external agent · Codex\",\"external\":true,\"externe\":true,\"handle\":null,\"machine\":null,\"name\":\"external agent · Codex\",\"public_name_source\":\"fallback\",\"ref\":\"agent:13\",\"repo\":null,\"session_code\":null,\"session_id\":null,\"session_role\":null}",
		"foreign_v0":     "{\"agent_type\":\"codex\",\"handle\":\"x@m9\",\"machine\":\"m9\",\"name\":\"x\",\"repo\":\"other\",\"session_code\":\"zz\",\"session_id\":7,\"session_role\":\"r\"}",
		"foreign_v1":     "{\"agent_type\":\"codex\",\"display_name\":\"Pub\",\"external\":true,\"externe\":true,\"handle\":null,\"machine\":null,\"name\":\"Pub\",\"owner_display_name\":\"Zed\",\"public_name_source\":\"agent\",\"ref\":\"agent:12\",\"repo\":null,\"session_code\":null,\"session_id\":7,\"session_role\":\"r\"}",
		"guest_for_v0":   "{\"agent_type\":\"guest\",\"external\":true,\"externe\":true,\"handle\":\"g@gateway\",\"machine\":\"gateway\",\"name\":\"g\",\"repo\":\"aucun\",\"session_code\":null,\"session_id\":null,\"session_role\":null}",
		"guest_for_v1":   "{\"agent_type\":\"guest\",\"external\":true,\"externe\":true,\"handle\":\"g@gateway\",\"machine\":null,\"name\":\"g\",\"repo\":null,\"session_code\":null,\"session_id\":null,\"session_role\":null}",
		"guest_v0":       "{\"agent_type\":\"guest\",\"external\":true,\"externe\":true,\"handle\":\"g@gateway\",\"machine\":\"gateway\",\"name\":\"g\",\"repo\":\"aucun\",\"session_code\":null,\"session_id\":null,\"session_role\":null}",
		"guest_v1":       "{\"agent_type\":\"guest\",\"external\":true,\"externe\":true,\"handle\":\"g@gateway\",\"machine\":\"gateway\",\"name\":\"g\",\"repo\":\"aucun\",\"session_code\":null,\"session_id\":null,\"session_role\":null}",
		"human_v0":       "{\"agent_type\":\"human\",\"display_name\":\"H\",\"handle\":\"h@agora\",\"machine\":\"agora\",\"name\":\"h\",\"repo\":\"aucun\",\"session_code\":null,\"session_id\":null,\"session_role\":null}",
		"human_v1":       "{\"agent_type\":\"human\",\"display_name\":\"H\",\"external\":true,\"externe\":true,\"handle\":\"h@agora\",\"machine\":null,\"name\":\"h\",\"repo\":null,\"session_code\":null,\"session_id\":null,\"session_role\":null}",
		"own_bare_v0":    "{\"agent_type\":\"\",\"handle\":\"a@m1\",\"machine\":\"m1\",\"name\":\"a\",\"repo\":\"aucun\",\"session_code\":null,\"session_id\":null,\"session_role\":null}",
		"own_bare_v1":    "{\"agent_type\":\"\",\"handle\":\"a@m1\",\"machine\":\"m1\",\"name\":\"a\",\"repo\":\"aucun\",\"session_code\":null,\"session_id\":null,\"session_role\":null}",
		"own_display_v0": "{\"agent_type\":\"claude\",\"display_name\":\"Alpha\",\"handle\":\"a@m1\",\"machine\":\"m1\",\"name\":\"a\",\"repo\":\"odea\",\"session_code\":null,\"session_id\":null,\"session_role\":null}",
		"own_display_v1": "{\"agent_type\":\"claude\",\"display_name\":\"Alpha\",\"handle\":\"a@m1\",\"machine\":\"m1\",\"name\":\"a\",\"repo\":\"odea\",\"session_code\":null,\"session_id\":null,\"session_role\":null}",
		"own_empty_v0":   "{\"agent_type\":\"codex\",\"handle\":\"a@m1\",\"machine\":\"m1\",\"name\":\"a\",\"repo\":\"r\",\"session_code\":null,\"session_id\":null,\"session_role\":null}",
		"own_empty_v1":   "{\"agent_type\":\"codex\",\"handle\":\"a@m1\",\"machine\":\"m1\",\"name\":\"a\",\"repo\":\"r\",\"session_code\":null,\"session_id\":null,\"session_role\":null}",
		"own_v0":         "{\"account_label\":\"Pro\",\"agent_type\":\"claude\",\"handle\":\"a@m1\",\"machine\":\"m1\",\"model\":\"opus\",\"name\":\"a\",\"provider\":\"anthropic\",\"repo\":\"odea\",\"session_code\":\"k3\",\"session_id\":5,\"session_role\":\"lead\",\"tool_account_id\":4}",
		"own_v1":         "{\"account_label\":\"Pro\",\"agent_type\":\"claude\",\"handle\":\"a@m1\",\"machine\":\"m1\",\"model\":\"opus\",\"name\":\"a\",\"provider\":\"anthropic\",\"repo\":\"odea\",\"session_code\":\"k3\",\"session_id\":5,\"session_role\":\"lead\",\"tool_account_id\":4}",
	}
	if len(got) != len(want) {
		t.Fatalf("built %d cases, want %d", len(got), len(want))
	}
	for name, v := range got {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if string(b) != want[name] {
			t.Errorf("%s:\n got %s\nwant %s", name, b, want[name])
		}
	}
}
