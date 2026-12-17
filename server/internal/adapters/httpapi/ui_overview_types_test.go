package httpapi

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// The Network view (GET /api/v3/ui/overview) was built as map[string]any
// literals; this test pins that the typed payload marshals to the same JSON
// values — same keys, same absent/null/"" distinctions — key order aside
// (maps encode sorted, structs in declaration order; the wire contract is
// the set of keys and values).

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

// TestUIOverviewPayloadJSONParity compares a full overview answer, old maps
// versus new structs, value for value.
func TestUIOverviewPayloadJSONParity(t *testing.T) {
	teamID := int64(10)
	sessID := int64(99)
	old := map[string]any{
		"window": map[string]any{
			"h": 24, "bucket_min": 60, "buckets": 24, "since": "2026-12-01T00:00:00Z",
			"series": []int{1, 0, 2},
			"recent": map[string]any{"bucket_min": 5, "buckets": 24},
			"counts": map[string]any{
				"messages": 3, "threads": 2, "listening": 1, "silent": 0, "busy": 1, "humans": 1, "guests": 1,
			},
			"thresholds": map[string]any{
				"thread_active_min": 10, "thread_idle_min": 60, "pulse_window_s": 45, "silent_dead_min": 30, "recent_min": 10,
			},
			"sessions": []map[string]any{
				{
					"session_id": int64(1), "code": "w1", "role": "owner", "name": "w1", "presence": "online",
					"presence_note": nil, "metrics": nil, "model": "m1", "effort": "high", "level": nil,
					"requested_level": nil, "in_turn": true, "warning": nil, "agent_handle": "w1@box",
					"agent_name": "w1", "owner_display_name": "Louis", "is_mine": true, "repo": "odea",
					"agent_type": "claude-code", "color_slot": 2, "color_hex": "#fff",
					"liaisons": []map[string]any{{"id": int64(10), "name": "pro", "organization": "Acme", "context_tags": []string{"work"}}},
					"state":    "listening", "answer": nil, "hibernated": false, "hibernated_at": nil,
					"delivery_blocked": nil, "waiting": nil, "started_at": "2026-12-10T00:00:00Z", "ended_at": nil,
					"wake_mode": "push", "last_pulse_at": nil, "waiting_until": nil, "last_seen_at": "2026-12-15T00:00:00Z",
					"messages": 3, "recent": 1,
					"threads":    []map[string]any{{"thread_id": int64(10), "messages": 3}},
					"handed_off": 0, "chain": "w1", "handoff_codes": []string{},
					"machine": "box", "tool_account_id": int64(7), "provider": "anthropic", "account_label": "pro",
					"spaces": []string{"work"}, "all_spaces": false,
				},
				{
					"session_id": int64(2), "code": "p9", "role": nil, "name": "p9", "presence": nil,
					"presence_note": nil, "metrics": nil, "model": nil, "effort": nil, "level": nil,
					"requested_level": nil, "in_turn": nil, "warning": nil, "agent_handle": "anon",
					"agent_name": "anon", "owner_display_name": "Ann", "is_mine": false, "repo": "",
					"agent_type": "codex", "color_slot": 0, "color_hex": nil,
					"liaisons": []map[string]any{},
					"state":    "busy", "answer": map[string]any{"reason": "offline", "until": nil}, "hibernated": false, "hibernated_at": nil,
					"delivery_blocked": nil, "waiting": nil, "started_at": "2026-12-11T00:00:00Z", "ended_at": nil,
					"wake_mode": "push", "last_pulse_at": nil, "waiting_until": nil, "last_seen_at": "2026-12-15T01:00:00Z",
					"messages": 0, "recent": 0,
					"threads":    []map[string]any{},
					"handed_off": 1, "chain": "p9", "handoff_codes": []string{"p8"},
					"public_name_source": "derived",
					"spaces":             []string{}, "all_spaces": false,
				},
			},
			"threads": []map[string]any{
				{
					"id": int64(10), "subject": "Spec", "state": "open", "team_id": teamID,
					"members": []string{"w1"}, "human_members": []map[string]any{{"agent_id": int64(7), "handle": "louis@agora"}},
					"human_participants": []map[string]any{{"user_id": int64(1), "agent_type": "human", "display_name": "Louis", "is_me": true, "messages": 2, "presence": nil}},
					"type":               "team", "last_activity_at": "2026-12-15T00:00:00Z",
					"sharing": map[string]any{
						"team":       map[string]any{"id": int64(10), "name": "pro", "organization": "Acme", "context_tags": []string{"work"}},
						"visibility": "team",
					},
					"external": []map[string]any{
						{"name": "ext", "owner": "Ann", "human": false, "messages": 2, "agent_type": "codex", "public_name_source": "derived"},
						{"name": "hum", "owner": "Bob", "human": true, "messages": 1},
					},
					"messages": 3, "messages_total": 9, "recent": 1,
					"next_wakeup": map[string]any{"at": "2026-12-16T00:00:00Z", "body": "hi", "recurring": true},
					"sessions":    []map[string]any{{"code": "w1", "messages": 3, "recent": 1, "series": []int{1, 0}, "member": true}},
					"humans":      []map[string]any{{"agent_id": int64(7), "handle": "louis@agora", "name": "Louis", "messages": 2, "recent": 1, "series": []int{1, 1}, "member": true}},
					"guests":      1, "series": []int{1, 0}, "recent_series": []int{0, 1},
					"last3": []map[string]any{
						{"id": int64(100), "author_code": "w1", "author_name": "w1", "created_at": "2026-12-15T00:00:00Z", "summary": "s"},
						{"id": int64(101), "author_code": nil, "author_name": "ext", "created_at": "2026-12-14T00:00:00Z", "external": true, "externe": true, "excerpt": "", "public_name_source": "derived"},
					},
					"spaces": []string{"work"}, "all_spaces": false, "context_projects": []string{"odea"}, "awaits_me": true, "my_wakeup": false,
				},
				{
					"id": int64(20), "subject": "Privé", "state": "closed", "team_id": nil,
					"members": []string{}, "human_members": []map[string]any{}, "human_participants": []map[string]any{},
					"type": "dm", "last_activity_at": "2026-12-14T00:00:00Z", "sharing": nil,
					"external": []map[string]any{},
					"messages": 0, "messages_total": 0, "recent": 0, "next_wakeup": nil,
					"sessions": []map[string]any{}, "humans": []map[string]any{}, "guests": 0,
					"series": []int{0, 0}, "recent_series": []int{0, 0}, "last3": []map[string]any{},
					"spaces": []string{}, "all_spaces": true, "context_projects": []string{}, "awaits_me": false, "my_wakeup": false,
				},
			},
			"humans": []map[string]any{
				{"agent_id": int64(7), "handle": "louis@agora", "name": "Louis", "machine": "box", "repo": "odea",
					"agent_type": "human", "last_seen_at": "2026-12-15T00:00:00Z", "messages": 2, "recent": 1,
					"threads": []map[string]any{{"thread_id": int64(10), "messages": 2, "member": true}}},
			},
			"guests": []map[string]any{
				{"agent_id": int64(8), "handle": "g@box", "name": "g", "machine": "box", "repo": "aucun",
					"agent_type": "guest", "last_seen_at": "2026-12-15T00:00:00Z", "messages": 1, "recent": 1,
					"threads": []map[string]any{{"thread_id": int64(10), "messages": 1}}, "guest": true,
					"display_name": "g", "thread_id": int64(10), "active": true, "presence": map[string]any{"state": "online"}},
			},
		},
		"liaisons": []map[string]any{
			{
				"availability_id": int64(5), "agent_id": int64(3), "agent_name": "c1", "agent_type": "claude-code",
				"owner_display_name": "Louis", "is_mine": true,
				"team":      map[string]any{"id": int64(10), "name": "pro", "organization_id": int64(1), "organization": "Acme", "context_tags": []string{"work"}},
				"direction": "both", "expires_at": nil, "listening": true, "opening": true, "open": true,
				"session_id": &sessID, "session_code": "w1", "session_role": "owner",
			},
			{
				"availability_id": int64(6), "agent_id": int64(4), "agent_name": "anon", "agent_type": "codex",
				"owner_display_name": "Ann", "is_mine": false,
				"team":      map[string]any{"id": int64(11), "name": "perso", "organization_id": int64(2), "organization": "Beta", "context_tags": []string{}},
				"direction": "listen", "expires_at": nil, "listening": false, "opening": false, "open": false,
				"session_id": nil, "session_code": nil, "session_role": nil, "public_name_source": "derived",
			},
		},
		"sharing": map[string]any{
			"active":        true,
			"organizations": []map[string]any{{"id": int64(1), "name": "Acme", "member_count": 3, "team_count": 2}},
			"teams": []map[string]any{
				{
					"id": int64(10), "name": "pro", "organization_id": int64(1), "organization": "Acme",
					"is_default": false, "context_tags": []string{"work"},
					"members":        []map[string]any{{"user_id": int64(1), "display_name": "Louis", "has_machine": true, "is_me": true, "presence": nil, "last_message_at": nil, "last_message_since_s": nil}},
					"agents":         []map[string]any{{"availability_id": int64(5), "name": "c1", "agent_type": "claude-code", "owner_display_name": "Louis", "is_mine": true, "direction": "both", "listening": true, "opening": true, "open": true, "session_code": "w1", "expires_at": nil}},
					"shared_threads": []map[string]any{{"id": int64(10), "subject": "Spec", "visibility": "team", "state": "open"}},
				},
			},
		},
		"organizations": []map[string]any{{"id": int64(1), "name": "Acme", "member_count": 3, "team_count": 2}},
		"teams": []map[string]any{
			{
				"id": int64(10), "name": "pro", "organization_id": int64(1), "organization": "Acme",
				"is_default": false, "context_tags": []string{"work"},
				"members":        []map[string]any{{"user_id": int64(1), "display_name": "Louis", "has_machine": true, "is_me": true, "presence": nil, "last_message_at": nil, "last_message_since_s": nil}},
				"agents":         []map[string]any{{"availability_id": int64(5), "name": "c1", "agent_type": "claude-code", "owner_display_name": "Louis", "is_mine": true, "direction": "both", "listening": true, "opening": true, "open": true, "session_code": "w1", "expires_at": nil}},
				"shared_threads": []map[string]any{{"id": int64(10), "subject": "Spec", "visibility": "team", "state": "open"}},
			},
		},
		"window_s": 45,
	}

	inTurn := true
	new := uiOverviewResponse{
		Window: uiOverviewWindow{
			H: 24, BucketMin: 60, Buckets: 24, Since: "2026-12-01T00:00:00Z",
			Series: []int{1, 0, 2},
			Recent: uiOverviewRecentMeta{BucketMin: 5, Buckets: 24},
			Counts: uiOverviewCounts{Messages: 3, Threads: 2, Listening: 1, Silent: 0, Busy: 1, Humans: 1, Guests: 1},
			Thresholds: uiOverviewThresholds{
				ThreadActiveMin: 10, ThreadIdleMin: 60, PulseWindowS: 45, SilentDeadMin: 30, RecentMin: 10,
			},
			Sessions: []uiOverviewSession{
				{
					SessionID: 1, Code: "w1", Role: "owner", Name: "w1", Presence: "online",
					PresenceNote: nil, Metrics: nil, Model: "m1", Effort: "high", Level: nil,
					RequestedLevel: nil, InTurn: &inTurn, Warning: nil, AgentHandle: "w1@box",
					AgentName: "w1", OwnerDisplayName: "Louis", IsMine: true, Repo: "odea",
					AgentType: "claude-code", ColorSlot: 2, ColorHex: "#fff",
					Liaisons: []uiOverviewSessionLiaison{{ID: 10, Name: "pro", Organization: "Acme", ContextTags: []string{"work"}}},
					State:    "listening", Answer: nil, Hibernated: false, HibernatedAt: nil,
					DeliveryBlocked: nil, Waiting: nil, StartedAt: "2026-12-10T00:00:00Z", EndedAt: nil,
					WakeMode: "push", LastPulseAt: nil, WaitingUntil: nil, LastSeenAt: "2026-12-15T00:00:00Z",
					Messages: 3, Recent: 1,
					Threads:   []uiOverviewSessionThread{{ThreadID: 10, Messages: 3}},
					HandedOff: 0, Chain: "w1", HandoffCodes: []string{},
					Machine: "box", ToolAccountID: 7, Provider: "anthropic", AccountLabel: "pro",
					Spaces: []string{"work"}, AllSpaces: false,
				},
				{
					SessionID: 2, Code: "p9", Role: nil, Name: "p9", Presence: nil,
					PresenceNote: nil, Metrics: nil, Model: nil, Effort: nil, Level: nil,
					RequestedLevel: nil, InTurn: nil, Warning: nil, AgentHandle: "anon",
					AgentName: "anon", OwnerDisplayName: "Ann", IsMine: false, Repo: "",
					AgentType: "codex", ColorSlot: 0, ColorHex: nil,
					Liaisons: []uiOverviewSessionLiaison{},
					State:    "busy", Answer: &sessionAnswerView{Reason: "offline", Until: nil}, Hibernated: false, HibernatedAt: nil,
					DeliveryBlocked: nil, Waiting: nil, StartedAt: "2026-12-11T00:00:00Z", EndedAt: nil,
					WakeMode: "push", LastPulseAt: nil, WaitingUntil: nil, LastSeenAt: "2026-12-15T01:00:00Z",
					Messages: 0, Recent: 0,
					Threads:   []uiOverviewSessionThread{},
					HandedOff: 1, Chain: "p9", HandoffCodes: []string{"p8"},
					PublicNameSource: "derived",
					Spaces:           []string{}, AllSpaces: false,
				},
			},
			Threads: []uiOverviewThread{
				{
					ID: 10, Subject: "Spec", State: "open", TeamID: &teamID,
					Members: []string{"w1"}, HumanMembers: []uiOverviewHumanMemberRef{{AgentID: 7, Handle: "louis@agora"}},
					HumanParticipants: []uiOverviewHumanParticipant{{UserID: 1, AgentType: "human", DisplayName: "Louis", IsMe: true, Messages: 2, Presence: nil}},
					Type:              "team", LastActivityAt: "2026-12-15T00:00:00Z",
					Sharing: &uiOverviewThreadSharing{
						Team:       uiOverviewTeamRef{ID: 10, Name: "pro", Organization: "Acme", ContextTags: []string{"work"}},
						Visibility: "team",
					},
					External: []uiOverviewExternal{
						{Name: "ext", Owner: "Ann", Human: false, Messages: 2, AgentType: "codex", PublicNameSource: "derived"},
						{Name: "hum", Owner: "Bob", Human: true, Messages: 1},
					},
					Messages: 3, MessagesTotal: 9, Recent: 1,
					NextWakeup: &uiOverviewWakeup{At: "2026-12-16T00:00:00Z", Body: "hi", Recurring: true},
					Sessions:   []uiOverviewThreadSession{{Code: "w1", Messages: 3, Recent: 1, Series: []int{1, 0}, Member: true}},
					Humans:     []uiOverviewThreadHuman{{AgentID: 7, Handle: "louis@agora", Name: "Louis", Messages: 2, Recent: 1, Series: []int{1, 1}, Member: true}},
					Guests:     1, Series: []int{1, 0}, RecentSeries: []int{0, 1},
					Last3: []uiOverviewLast3{
						{ID: 100, AuthorCode: "w1", AuthorName: "w1", CreatedAt: "2026-12-15T00:00:00Z", Summary: "s"},
						{ID: 101, AuthorCode: nil, AuthorName: "ext", CreatedAt: "2026-12-14T00:00:00Z", External: true, Externe: true, Excerpt: "", PublicNameSource: "derived"},
					},
					Spaces: []string{"work"}, AllSpaces: false, ContextProjects: []string{"odea"}, AwaitsMe: true, MyWakeup: false,
				},
				{
					ID: 20, Subject: "Privé", State: "closed", TeamID: nil,
					Members: []string{}, HumanMembers: []uiOverviewHumanMemberRef{}, HumanParticipants: []uiOverviewHumanParticipant{},
					Type: "dm", LastActivityAt: "2026-12-14T00:00:00Z", Sharing: nil,
					External: []uiOverviewExternal{},
					Messages: 0, MessagesTotal: 0, Recent: 0, NextWakeup: nil,
					Sessions: []uiOverviewThreadSession{}, Humans: []uiOverviewThreadHuman{}, Guests: 0,
					Series: []int{0, 0}, RecentSeries: []int{0, 0}, Last3: []uiOverviewLast3{},
					Spaces: []string{}, AllSpaces: true, ContextProjects: []string{}, AwaitsMe: false, MyWakeup: false,
				},
			},
			Humans: []uiOverviewHuman{
				{AgentID: 7, Handle: "louis@agora", Name: "Louis", Machine: "box", Repo: "odea",
					AgentType: "human", LastSeenAt: "2026-12-15T00:00:00Z", Messages: 2, Recent: 1,
					Threads: []uiOverviewHumanThread{{ThreadID: 10, Messages: 2, Member: boolPtr(true)}}},
			},
			Guests: []uiOverviewGuest{
				{AgentID: 8, Handle: "g@box", Name: "g", Machine: "box", Repo: "aucun",
					AgentType: "guest", LastSeenAt: "2026-12-15T00:00:00Z", Messages: 1, Recent: 1,
					Threads: []uiOverviewGuestThread{{ThreadID: 10, Messages: 1}}, Guest: true,
					DisplayName: "g", ThreadID: 10, Active: true, Presence: map[string]any{"state": "online"}},
			},
		},
		Liaisons: []uiOverviewLiaison{
			{
				AvailabilityID: 5, AgentID: 3, AgentName: "c1", AgentType: "claude-code",
				OwnerDisplayName: "Louis", IsMine: true,
				Team:      uiOverviewLiaisonTeam{ID: 10, Name: "pro", OrganizationID: 1, Organization: "Acme", ContextTags: []string{"work"}},
				Direction: "both", ExpiresAt: nil, Listening: true, Opening: true, Open: true,
				SessionID: &sessID, SessionCode: "w1", SessionRole: "owner",
			},
			{
				AvailabilityID: 6, AgentID: 4, AgentName: "anon", AgentType: "codex",
				OwnerDisplayName: "Ann", IsMine: false,
				Team:      uiOverviewLiaisonTeam{ID: 11, Name: "perso", OrganizationID: 2, Organization: "Beta", ContextTags: []string{}},
				Direction: "listen", ExpiresAt: nil, Listening: false, Opening: false, Open: false,
				SessionID: nil, SessionCode: nil, SessionRole: nil, PublicNameSource: "derived",
			},
		},
		Sharing: uiOverviewSharing{
			Active:        true,
			Organizations: []uiOverviewOrg{{ID: 1, Name: "Acme", MemberCount: 3, TeamCount: 2}},
			Teams: []uiOverviewTeam{
				{
					ID: 10, Name: "pro", OrganizationID: 1, Organization: "Acme",
					IsDefault: false, ContextTags: []string{"work"},
					Members:       []uiOverviewTeamMember{{UserID: 1, DisplayName: "Louis", HasMachine: true, IsMe: true, Presence: nil, LastMessageAt: nil, LastMessageSinceS: nil}},
					Agents:        []uiOverviewTeamAgent{{AvailabilityID: 5, Name: "c1", AgentType: "claude-code", OwnerDisplayName: "Louis", IsMine: true, Direction: "both", Listening: true, Opening: true, Open: true, SessionCode: "w1", ExpiresAt: nil}},
					SharedThreads: []uiOverviewSharedThread{{ID: 10, Subject: "Spec", Visibility: "team", State: "open"}},
				},
			},
		},
		Organizations: []uiOverviewOrg{{ID: 1, Name: "Acme", MemberCount: 3, TeamCount: 2}},
		Teams: []uiOverviewTeam{
			{
				ID: 10, Name: "pro", OrganizationID: 1, Organization: "Acme",
				IsDefault: false, ContextTags: []string{"work"},
				Members:       []uiOverviewTeamMember{{UserID: 1, DisplayName: "Louis", HasMachine: true, IsMe: true, Presence: nil, LastMessageAt: nil, LastMessageSinceS: nil}},
				Agents:        []uiOverviewTeamAgent{{AvailabilityID: 5, Name: "c1", AgentType: "claude-code", OwnerDisplayName: "Louis", IsMine: true, Direction: "both", Listening: true, Opening: true, Open: true, SessionCode: "w1", ExpiresAt: nil}},
				SharedThreads: []uiOverviewSharedThread{{ID: 10, Subject: "Spec", Visibility: "team", State: "open"}},
			},
		},
		WindowS: 45,
	}
	if !reflect.DeepEqual(canonicalJSON(t, old), canonicalJSON(t, new)) {
		oldRaw, _ := json.Marshal(old)
		newRaw, _ := json.Marshal(new)
		t.Errorf("JSON differs:\nold: %s\nnew: %s", oldRaw, newRaw)
	}
}

// TestUIOverviewWireDetails pins the distinctions the view relies on: null
// versus absent for the conditional keys, [] never null for the lists, the
// always-null waiting fields, and handed_off as an integer.
func TestUIOverviewWireDetails(t *testing.T) {
	empty := uiOverviewResponse{
		Window: uiOverviewWindow{
			Series:     []int{},
			Counts:     uiOverviewCounts{},
			Thresholds: uiOverviewThresholds{},
			Sessions:   []uiOverviewSession{},
			Threads:    []uiOverviewThread{},
			Humans:     []uiOverviewHuman{},
			Guests:     []uiOverviewGuest{},
		},
		Liaisons:      []uiOverviewLiaison{},
		Sharing:       uiOverviewSharing{Active: false, Organizations: []uiOverviewOrg{}, Teams: []uiOverviewTeam{}},
		Organizations: []uiOverviewOrg{},
		Teams:         []uiOverviewTeam{},
	}
	raw, err := json.Marshal(empty)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	body := string(raw)
	for _, want := range []string{
		`"sessions":[]`, `"threads":[]`, `"humans":[]`, `"guests":[]`, `"liaisons":[]`,
		`"organizations":[]`, `"teams":[]`, `"series":[]`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("empty payload missing %s, got: %s", want, body)
		}
	}

	s := uiOverviewSession{SessionID: 1, Code: "w1", Threads: []uiOverviewSessionThread{}, HandoffCodes: []string{}, Liaisons: []uiOverviewSessionLiaison{}, HandedOff: 2, Waiting: nil, WaitingUntil: nil}
	raw, err = json.Marshal(s)
	if err != nil {
		t.Fatalf("marshal session: %v", err)
	}
	body = string(raw)
	for _, want := range []string{
		`"waiting":null`, `"waiting_until":null`, `"handed_off":2`, `"answer":null`,
		`"liaisons":[]`, `"threads":[]`, `"handoff_codes":[]`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("session missing %s, got: %s", want, body)
		}
	}
	for _, absent := range []string{`"public_name_source"`, `"machine"`, `"tool_account_id"`, `"provider"`, `"account_label"`} {
		if strings.Contains(body, absent) {
			t.Errorf("session must not contain %s when unset, got: %s", absent, body)
		}
	}

	th := uiOverviewThread{ID: 1, Members: []string{}, HumanMembers: []uiOverviewHumanMemberRef{}, HumanParticipants: []uiOverviewHumanParticipant{}, External: []uiOverviewExternal{}, Sessions: []uiOverviewThreadSession{}, Humans: []uiOverviewThreadHuman{}, Series: []int{}, RecentSeries: []int{}, Last3: []uiOverviewLast3{}, Sharing: nil, NextWakeup: nil, TeamID: nil}
	raw, err = json.Marshal(th)
	if err != nil {
		t.Fatalf("marshal thread: %v", err)
	}
	body = string(raw)
	for _, want := range []string{`"sharing":null`, `"next_wakeup":null`, `"team_id":null`, `"last3":[]`} {
		if !strings.Contains(body, want) {
			t.Errorf("thread missing %s, got: %s", want, body)
		}
	}
}
