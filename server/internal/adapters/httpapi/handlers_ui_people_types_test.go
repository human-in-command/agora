package httpapi

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// The People screen was built as map[string]any literals; this test pins that
// the typed payloads marshal to the same JSON values — same keys, same
// distinctions between absent, null, "" and [] — key order aside (maps encode
// sorted, structs in declaration order; the wire contract is the set of keys
// and values, as reviewed on #986).

// oldPeopleResponse mirrors the former uiPeopleResponse, when organizations
// was still []map[string]any.
type oldPeopleResponse struct {
	Me            *uiPeopleMe      `json:"me"`
	PlatformAdmin bool             `json:"platform_admin"`
	Roles         []string         `json:"roles"`
	Organizations []map[string]any `json:"organizations"`
}

func canonicalJSON(t *testing.T, v any) any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return out
}

// TestUIPeoplePayloadJSONParity compares a full People answer, old maps versus
// new structs, value for value.
func TestUIPeoplePayloadJSONParity(t *testing.T) {
	usedAt := "2026-12-10T08:30:00Z"
	old := oldPeopleResponse{
		Me:            &uiPeopleMe{Login: "owner", DisplayName: "Owner", Email: "owner@example.com"},
		PlatformAdmin: true,
		Roles:         []string{"owner", "admin", "member", "guest"},
		Organizations: []map[string]any{
			{
				"id": 1, "name": "Acme", "state": "active", "my_role": "owner", "can_manage": true,
				"members": []map[string]any{
					{"login": "owner", "display_name": "Owner", "email": "owner@example.com", "state": "active", "role": "owner", "since": "2026-01-02T03:04:05Z", "is_me": true},
					{"login": "ann", "display_name": "Ann", "email": "ann@example.com", "state": "active", "role": "member", "since": "2026-02-03T04:05:06Z", "is_me": false},
				},
				"teams": []map[string]any{
					{"id": int64(10), "name": "Général", "is_default": true, "thread_count": int64(7), "context_tags": []string{"pro"}, "members": []string{"owner", "ann"}, "created_at": "2026-01-01T00:00:00Z"},
					{"id": int64(11), "name": "Secret", "is_default": false, "thread_count": int64(0), "context_tags": []string{}, "members": []string{}, "created_at": "2026-03-01T00:00:00Z"},
				},
				"invitations": []map[string]any{
					{"id": int64(20), "team_id": int64(10), "team": "Général", "role": "member", "label": "eq", "email": "bob@example.com", "created_at": "2026-04-01T00:00:00Z", "expires_at": "2026-05-01T00:00:00Z", "used_at": usedAt, "revoked_at": nil, "state": "used", "created_by": "owner", "used_by": "ann"},
					{"id": int64(21), "team_id": (*int64)(nil), "team": "", "role": "member", "label": "", "email": "cid@example.com", "created_at": "2026-04-02T00:00:00Z", "expires_at": "2026-05-02T00:00:00Z", "used_at": nil, "revoked_at": nil, "state": "pending", "created_by": nil, "used_by": nil},
				},
				"former": []map[string]any{
					{"login": "dan", "display_name": "Dan", "email": "dan@example.com", "state": "removed", "elsewhere": true},
				},
				"suspended": []map[string]any{},
			},
			{
				"id": int64(2), "name": "Beta", "state": "active", "my_role": nil, "can_manage": false,
				"member_count": int64(3), "team_count": int64(1),
			},
		},
	}
	teamID := int64(10)
	new := uiPeopleResponse{
		Me:            &uiPeopleMe{Login: "owner", DisplayName: "Owner", Email: "owner@example.com"},
		PlatformAdmin: true,
		Roles:         []string{"owner", "admin", "member", "guest"},
		Organizations: []uiPeopleOrgEntry{
			uiPeopleOrg{
				ID: 1, Name: "Acme", State: "active", MyRole: "owner", CanManage: true,
				Members: []uiPeopleMember{
					{Login: "owner", DisplayName: "Owner", Email: "owner@example.com", State: "active", Role: "owner", Since: "2026-01-02T03:04:05Z", IsMe: true},
					{Login: "ann", DisplayName: "Ann", Email: "ann@example.com", State: "active", Role: "member", Since: "2026-02-03T04:05:06Z", IsMe: false},
				},
				Teams: []uiPeopleTeam{
					{ID: 10, Name: "Général", IsDefault: true, ThreadCount: 7, ContextTags: []string{"pro"}, Members: []string{"owner", "ann"}, CreatedAt: "2026-01-01T00:00:00Z"},
					{ID: 11, Name: "Secret", IsDefault: false, ThreadCount: 0, ContextTags: []string{}, Members: []string{}, CreatedAt: "2026-03-01T00:00:00Z"},
				},
				Invitations: []uiPeopleInvitation{
					{ID: 20, TeamID: &teamID, Team: "Général", Role: "member", Label: "eq", Email: "bob@example.com", CreatedAt: "2026-04-01T00:00:00Z", ExpiresAt: "2026-05-01T00:00:00Z", UsedAt: &usedAt, RevokedAt: nil, State: "used", CreatedBy: strPtr("owner"), UsedBy: strPtr("ann")},
					{ID: 21, TeamID: nil, Team: "", Role: "member", Label: "", Email: "cid@example.com", CreatedAt: "2026-04-02T00:00:00Z", ExpiresAt: "2026-05-02T00:00:00Z", UsedAt: nil, RevokedAt: nil, State: "pending", CreatedBy: nil, UsedBy: nil},
				},
				Former:    []uiPeopleFormer{{Login: "dan", DisplayName: "Dan", Email: "dan@example.com", State: "removed", Elsewhere: true}},
				Suspended: []uiPeopleFormer{},
			},
			uiPeopleOrgAdmin{ID: 2, Name: "Beta", State: "active", MyRole: nil, CanManage: false, MemberCount: 3, TeamCount: 1},
		},
	}
	if !reflect.DeepEqual(canonicalJSON(t, old), canonicalJSON(t, new)) {
		oldRaw, _ := json.Marshal(old)
		newRaw, _ := json.Marshal(new)
		t.Errorf("JSON differs:\nold: %s\nnew: %s", oldRaw, newRaw)
	}
}

// TestUIPeoplePayloadWireDetails pins the distinctions the screen relies on:
// null versus "" versus [], the admin org's my_role null, the team's is_default
// as a boolean, and a missing profile encoding me as null.
func TestUIPeoplePayloadWireDetails(t *testing.T) {
	empty := uiPeopleResponse{
		Me:            nil,
		PlatformAdmin: false,
		Roles:         []string{"owner", "admin", "member", "guest"},
		Organizations: []uiPeopleOrgEntry{
			uiPeopleOrg{ID: 1, Name: "Acme", State: "active", MyRole: "member", CanManage: false,
				Members: []uiPeopleMember{}, Teams: []uiPeopleTeam{}, Invitations: []uiPeopleInvitation{}, Former: []uiPeopleFormer{}, Suspended: []uiPeopleFormer{}},
		},
	}
	raw, err := json.Marshal(empty)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	body := string(raw)
	for _, want := range []string{
		`"me":null`,
		`"members":[]`, `"teams":[]`, `"invitations":[]`, `"former":[]`, `"suspended":[]`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("empty payload missing %s, got: %s", want, body)
		}
	}

	admin := uiPeopleResponse{Organizations: []uiPeopleOrgEntry{uiPeopleOrgAdmin{ID: 2, Name: "Beta", State: "active", MyRole: nil, CanManage: false, MemberCount: 3, TeamCount: 1}}}
	raw, err = json.Marshal(admin)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if body := string(raw); !strings.Contains(body, `"my_role":null`) {
		t.Errorf("admin org must keep my_role null, got: %s", body)
	}

	team := uiPeopleTeam{ID: 10, Name: "Général", IsDefault: true, ThreadCount: 0, ContextTags: []string{}, Members: []string{}, CreatedAt: "2026-01-01T00:00:00Z"}
	raw, err = json.Marshal(team)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if body := string(raw); !strings.Contains(body, `"is_default":true`) {
		t.Errorf("is_default must be a boolean true, got: %s", body)
	}
}
