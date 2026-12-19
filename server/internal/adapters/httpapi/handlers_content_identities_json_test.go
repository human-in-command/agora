package httpapi

import (
	"encoding/json"
	"testing"
)

// TestActorIdentityJSONWireShape pins the actor identity object on the wire, for
// an internal actor and each external case. The expected strings were produced
// by the map-based encoder before the identity became a typed struct.
func TestActorIdentityJSONWireShape(t *testing.T) {
	want := map[string]string{
		"empty":            "{\"agent_type\":\"\",\"handle\":\"\",\"machine\":\"\",\"name\":\"\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"}",
		"external_full":    "{\"agent_type\":\"codex\",\"display_name\":\"Outside\",\"external\":true,\"externe\":true,\"handle\":null,\"machine\":null,\"name\":\"Outside\",\"owner_display_name\":\"Pat\",\"public_name_source\":\"owner\",\"ref\":\"ref-1\",\"repo\":null,\"session_code\":null,\"session_id\":9,\"session_role\":\"worker\"}",
		"external_min":     "{\"agent_type\":\"claude\",\"display_name\":\"Ext\",\"external\":true,\"externe\":true,\"handle\":null,\"machine\":null,\"name\":\"Ext\",\"repo\":null,\"session_code\":null,\"session_id\":null,\"session_role\":\"\"}",
		"external_no_name": "{\"agent_type\":\"claude\",\"display_name\":\"\",\"external\":true,\"externe\":true,\"handle\":null,\"machine\":null,\"name\":\"\",\"owner_display_name\":\"Pat\",\"repo\":null,\"session_code\":null,\"session_id\":null,\"session_role\":\"\"}",
		"name_only":        "{\"agent_type\":\"human\",\"handle\":\"solo\",\"machine\":\"\",\"name\":\"solo\",\"repo\":\"\",\"session_code\":\"\",\"session_id\":null,\"session_role\":\"\"}",
		"plain":            "{\"agent_type\":\"claude\",\"handle\":\"agent-a@m1\",\"machine\":\"m1\",\"name\":\"agent-a\",\"repo\":\"odea\",\"session_code\":\"c1\",\"session_id\":7,\"session_role\":\"lead\"}",
	}
	for name, in := range identityFixtures() {
		raw, err := json.Marshal(actorIdentityToJSON(in))
		if err != nil {
			t.Fatalf("%s: marshal: %v", name, err)
		}
		if string(raw) != want[name] {
			t.Errorf("%s: identity JSON changed\n got: %s\nwant: %s", name, raw, want[name])
		}
	}
}
