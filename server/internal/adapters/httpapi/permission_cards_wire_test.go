package httpapi

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"odea/server/internal/domain"
	"odea/server/internal/ports"
)

// The tests of this file prove that the typed permission cards write the same
// JSON as the maps they replaced. Each "before" value is the map literal the
// builder used, copied as it was.

// assertSameJSONValue compares two values as decoded JSON: the typed cards place
// the derived spaces by their sorted name, the maps by their own order.
func assertSameJSONValue(t *testing.T, name string, before, after any) {
	t.Helper()
	decode := func(v any) any {
		var out any
		if err := json.Unmarshal([]byte(wireBytes(t, v)), &out); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return out
	}
	if b, a := decode(before), decode(after); !reflect.DeepEqual(b, a) {
		t.Errorf("%s: JSON changed\nbefore: %s\n after: %s", name, wireBytes(t, before), wireBytes(t, after))
	}
}

func formerPermissionRequestCard(row uiPermissionRow) map[string]any {
	inputStr := normalizePermissionInput(row.InputRaw)
	cmd, cmdTrunc := extractPermissionCommand(row.Tool, inputStr)
	desc := extractPermissionDescription(inputStr)
	if desc == cmd {
		desc = ""
	}
	sinceVal := row.CreatedAt
	if row.Since != nil && !row.Since.IsZero() {
		sinceVal = *row.Since
	}
	return map[string]any{
		"id": row.ID, "request_id": row.RequestID, "type": "permission_request", "kind": row.Kind,
		"session_id": row.SessionID, "handle": row.Handle, "agent_type": nullableString(row.AgentType),
		"repo": nullableString(row.Repo), "machine": row.Machine, "session_code": row.SessionCode,
		"session_role": row.SessionRole, "tool": nullableString(row.Tool), "command": cmd,
		"command_truncated": cmdTrunc, "description": nullableString(desc), "input": inputStr,
		"input_truncated": row.InputTruncated, "input_sha256": nullableString(row.InputSHA256),
		"options": normalizePermissionOptions(row.OptionsRaw), "state": row.State,
		"since":      sinceVal.UTC().Format(time.RFC3339Nano),
		"expires_on": nullableTime(row.ExpiresOn), "requested_on": row.CreatedAt.UTC().Format(time.RFC3339Nano),
	}
}

func formerPermissionWaitCard(c ports.PermissionWaitCard, source string) map[string]any {
	card := map[string]any{
		"type": domain.ActionTypePermissionWait, "source": source, "session_id": c.SessionID,
		"handle": c.Handle, "agent_type": nullableString(c.AgentType), "repo": nullableString(c.Repo),
		"machine": c.Machine, "session_code": c.SessionCode, "session_role": nullableString(c.SessionRole),
		"since": c.Key, "tool": nullableString(c.Tool), "description": nullableString(c.Description),
		"instruction": permissionWaitInstruction, "seen": c.Seen,
	}
	if source == "action" {
		card["id"] = c.ID
		card["requested_on"] = c.RequestedAt.UTC().Format(time.RFC3339Nano)
	} else {
		card["id"] = "activity-" + itoa64(c.SessionID)
	}
	return card
}

func itoa64(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestPermissionRequestCardWire(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 5, 15, 0, 0, 0, time.UTC)
	expires := now.Add(time.Minute)
	role := "Lead"
	rows := map[string]uiPermissionRow{
		"full": {
			ID: 1, RequestID: "r", SessionID: 4, Kind: "tool", Tool: "Bash",
			InputRaw: []byte(`{"command":"ls","description":"List"}`), InputSHA256: "abc",
			OptionsRaw: []byte(`["allow","deny"]`), State: "open", Since: &now, ExpiresOn: &expires,
			CreatedAt: now, SessionCode: "zz", SessionRole: &role, Handle: "a@m", AgentType: "claude", Repo: "r", Machine: "m",
		},
		"empty": {ID: 2, CreatedAt: now, State: "open"},
	}
	for name, row := range rows {
		assertSameJSONValue(t, name, formerPermissionRequestCard(row), buildUIPermissionCard(row))
	}
}

func TestPermissionWaitCardWire(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 5, 15, 0, 0, 0, time.UTC)
	cards := []ports.PermissionWaitCard{
		{ID: 7, SessionID: 3, Key: "k", Tool: "Bash", Description: "d", Seen: true, RequestedAt: now,
			Handle: "a@m", AgentType: "claude", Repo: "r", Machine: "m", SessionCode: "c", SessionRole: "Lead"},
		{ID: 8, SessionID: 5, Key: "k2", RequestedAt: now},
	}
	for _, c := range cards {
		for _, source := range []string{"action", "activity"} {
			assertSameJSONValue(t, source, formerPermissionWaitCard(c, source), buildPermissionWaitCard(c, source))
		}
	}
}

// A For You card carries its spaces, a thread banner card does not.
func TestPermissionCardSpacesWire(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 5, 15, 0, 0, 0, time.UTC)
	row := uiPermissionRow{ID: 1, SessionID: 4, CreatedAt: now}
	card := permissionCard{request: buildUIPermissionCard(row)}
	assertSameJSONValue(t, "untagged", formerPermissionRequestCard(row), card)

	card.setSpaces(domain.SpaceSet{})
	tagged := formerPermissionRequestCard(row)
	setItemSpaces(tagged, domain.SpaceSet{})
	assertSameJSONValue(t, "tagged without spaces", tagged, card)

	card.setSpaces(domain.SpaceSet{Keys: []string{"work"}, AllSpaces: true})
	setItemSpaces(tagged, domain.SpaceSet{Keys: []string{"work"}, AllSpaces: true})
	assertSameJSONValue(t, "tagged", tagged, card)
	if got := card.spaceSet(); !got.AllSpaces || len(got.Keys) != 1 {
		t.Errorf("spaceSet = %+v", got)
	}
}

func TestMergeThreadPermissionWaitsPrefersTheOpenRequest(t *testing.T) {
	t.Parallel()
	req := permissionCard{request: &permissionRequestCard{SessionID: 1, Since: "b"}}
	wait := permissionCard{wait: &permissionWaitCard{SessionID: 1, Since: "a"}}
	other := permissionCard{wait: &permissionWaitCard{SessionID: 2, Since: "a"}}
	out := mergeThreadPermissionWaits([]permissionCard{req}, []permissionCard{wait, other}, nil, map[int64]struct{}{1: {}, 2: {}})
	if len(out) != 2 || out[0].sessionID() != 2 || out[1].request == nil {
		t.Fatalf("merge = %+v", out)
	}
}
