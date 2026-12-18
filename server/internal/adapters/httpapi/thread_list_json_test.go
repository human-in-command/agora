package httpapi

import (
	"encoding/json"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// TestThreadListJSONWireShape pins the thread list objects on the wire: the
// item, its participants (own session, foreign agent, human, blank values),
// the team, the mark, the next wakeup and the announcement. The expected
// strings were produced by the map-based encoder before these became typed
// structs.
func TestThreadListJSONWireShape(t *testing.T) {
	at := time.Date(2026, 12, 1, 10, 0, 0, 5000000, time.UTC)
	s := func(v string) *string { return &v }
	sid, tool, own := int64(9), int64(4), int64(1)
	ts := "2026-12-01T10:00:00Z"
	a, b := int64(5), int64(9)

	type partCase struct {
		p     domain.ThreadParticipant
		ident agentIdentityRow
		si    *sessionRuntimeRow
	}
	parts := map[string]partCase{
		"own_session": {domain.ThreadParticipant{AgentID: 5, SessionID: &sid, Role: "member", AgentName: "a", AgentType: "claude", MachineName: "m1", OwnerUserID: own},
			agentIdentityRow{Handle: "a@m1", Name: "a", Repo: "odea", OwnerUserID: own, AgentType: "claude"},
			&sessionRuntimeRow{code: "k3", role: " lead ", toolAccountID: &tool, provider: " anthropic ", accountLabel: "Pro", model: s(" opus "), presence: &ports.SessionPresence{Presence: "busy", PresenceNote: "n", PresenceAt: &at}}},
		"own_blank": {domain.ThreadParticipant{AgentID: 5, SessionID: &sid, Role: "member", AgentName: "a", AgentType: "claude", MachineName: "m1", OwnerUserID: own},
			agentIdentityRow{OwnerUserID: own}, &sessionRuntimeRow{provider: "  ", model: s(" ")}},
		"own_nosession": {domain.ThreadParticipant{AgentID: 5, Role: "owner", AgentName: "a", AgentType: "claude", MachineName: "m1", OwnerUserID: own}, agentIdentityRow{Repo: "r", OwnerUserID: own}, nil},
		"human":         {domain.ThreadParticipant{AgentID: 6, Role: "member", AgentName: "louis", AgentType: "human", MachineName: "agora", OwnerUserID: own}, agentIdentityRow{Name: "louis", AgentType: "human", OwnerUserID: own}, nil},
		"foreign": {domain.ThreadParticipant{AgentID: 7, SessionID: &sid, Role: "member", AgentName: "x", AgentType: "codex", MachineName: "m9", OwnerUserID: 2},
			agentIdentityRow{Handle: "x@m9", Name: "x", PublicName: "Pub", PublicNameSource: "agent", OwnerDisplayName: "Zed", PublicRef: "ref1", OwnerUserID: 2, AgentType: "codex"},
			&sessionRuntimeRow{code: "zz", role: "r", toolAccountID: &tool, provider: "p", presence: &ports.SessionPresence{Presence: "away", PresenceNote: "hide"}}},
		"foreign_bare":  {domain.ThreadParticipant{AgentID: 7, Role: "member", AgentName: "x", AgentType: "codex", MachineName: "m9", OwnerUserID: 2}, agentIdentityRow{OwnerUserID: 2}, nil},
		"foreign_human": {domain.ThreadParticipant{AgentID: 8, Role: "member", AgentName: "h", AgentType: "human", MachineName: "agora", OwnerUserID: 2}, agentIdentityRow{OwnerUserID: 2, AgentType: "human"}, nil},
	}
	cases := map[string]any{}
	for name, c := range parts {
		handle := c.ident.Handle
		if handle == "" {
			handle = c.p.Handle()
		}
		cases[name] = threadListParticipantToJSON(own, c.p, handle, c.ident, c.si, 3)
	}

	one, zero, four, five := int64(3), int64(0), int64(4), int64(5)
	teams := map[int64]threadTeamMeta{3: {ID: 3, Name: "T", OrgID: 8, OrgName: "O", ContextTags: []string{"work"}}, 4: {ID: 4}}
	cases["team_found"] = threadTeamJSON("team", &one, teams)
	cases["team_empty_meta"] = threadTeamJSON("team", &four, teams)
	cases["team_missing"] = threadTeamJSON("team", &five, teams)
	cases["team_zero"] = threadTeamJSON("team", &zero, teams)
	cases["team_nil"] = threadTeamJSON("team", nil, teams)
	cases["team_personal"] = threadTeamJSON("personal", &one, teams)

	cases["item_min"] = threadListItemResponse{Participants: []threadListParticipantResponse{}, WorkingAgents: []string{}, BackgroundJobAgents: []string{}, Spaces: []string{}, ContextProjects: []string{}}
	cases["open"] = announcementResponse{State: "open", TeamID: 2, Team: announcementTeamJSON{ID: 2, Name: "T"}}
	cases["taken_unknown"] = announcementResponse{State: "taken", TeamID: 2, Team: announcementTeamJSON{ID: 2, Name: "T"}, TakenBy: announcementTakenBySession{SessionID: &b}, TakenByAgent: &a, TakenBySession: &b, TakenAt: &ts, Mine: true}
	cases["mark"] = threadMarkToJSON("pin", nil, time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC))
	cases["wakeup"] = &threadNextWakeupResponse{At: ts, Body: "b", Recurring: true}

	want := map[string]string{
		"foreign":         "{\"agent_type\":\"codex\",\"display_name\":\"Pub\",\"external\":true,\"externe\":true,\"handle\":null,\"machine\":null,\"messages\":3,\"name\":\"Pub\",\"owner_display_name\":\"Zed\",\"presence\":\"away\",\"presence_at\":null,\"presence_note\":null,\"public_name_source\":\"agent\",\"ref\":\"ref1\",\"repo\":null,\"role\":\"member\",\"session_code\":null,\"session_id\":9,\"session_role\":\"r\"}",
		"foreign_bare":    "{\"agent_type\":\"codex\",\"display_name\":\"external agent\",\"external\":true,\"externe\":true,\"handle\":null,\"machine\":null,\"messages\":3,\"name\":\"external agent\",\"presence\":null,\"presence_at\":null,\"presence_note\":null,\"public_name_source\":\"fallback\",\"repo\":null,\"role\":\"member\",\"session_code\":null,\"session_id\":null,\"session_role\":null}",
		"foreign_human":   "{\"agent_type\":\"human\",\"handle\":\"h@agora\",\"machine\":null,\"messages\":3,\"name\":\"h\",\"presence\":null,\"presence_at\":null,\"presence_note\":null,\"repo\":null,\"role\":\"member\",\"session_code\":null,\"session_id\":null,\"session_role\":null}",
		"human":           "{\"agent_type\":\"human\",\"handle\":\"louis@agora\",\"machine\":\"agora\",\"messages\":3,\"name\":\"louis\",\"presence\":null,\"presence_at\":null,\"presence_note\":null,\"repo\":\"aucun\",\"role\":\"member\",\"session_code\":null,\"session_id\":null,\"session_role\":null}",
		"item_min":        "{\"access\":\"\",\"all_spaces\":false,\"awaits_me\":false,\"background_job_agents\":[],\"context_projects\":[],\"created_at\":\"\",\"created_by\":null,\"dimmed\":false,\"entry\":\"\",\"goal\":null,\"goal_date\":null,\"goal_messages_since\":0,\"goal_reviewed_at\":null,\"goal_reviewed_by\":null,\"goal_stale\":false,\"has_background_job\":false,\"has_working_agent\":false,\"id\":0,\"last_activity_at\":\"\",\"last_departure\":null,\"last_message_author\":null,\"last_message_id\":null,\"last_message_kind\":null,\"last_message_silent\":false,\"last_visible_message_id\":null,\"mandate\":{\"holder\":null,\"mode\":\"\"},\"mark\":null,\"me_participant\":false,\"messages_count\":0,\"my_wakeup\":false,\"next_wakeup\":null,\"open_requests\":0,\"participant\":false,\"participants\":[],\"participants_count\":0,\"pinned\":false,\"refers_to\":null,\"scope\":\"\",\"spaces\":[],\"state\":\"\",\"subject\":\"\",\"team\":null,\"team_visibility\":null,\"tier\":\"\",\"type\":\"\",\"working_agents\":[],\"working_via\":null}",
		"mark":            "{\"kind\":\"pin\",\"note\":null,\"since\":\"2026-12-01T10:00:00Z\"}",
		"open":            "{\"mine\":false,\"state\":\"open\",\"taken_at\":null,\"taken_by\":null,\"taken_by_agent\":null,\"taken_by_session\":null,\"team\":{\"id\":2,\"name\":\"T\"},\"team_id\":2}",
		"own_blank":       "{\"agent_type\":\"claude\",\"handle\":\"a@m1\",\"machine\":\"m1\",\"messages\":3,\"name\":\"a\",\"presence\":null,\"presence_at\":null,\"presence_note\":null,\"repo\":\"aucun\",\"role\":\"member\",\"session_code\":null,\"session_id\":9,\"session_role\":null}",
		"own_nosession":   "{\"agent_type\":\"claude\",\"handle\":\"a@m1\",\"machine\":\"m1\",\"messages\":3,\"name\":\"a\",\"presence\":null,\"presence_at\":null,\"presence_note\":null,\"repo\":\"r\",\"role\":\"owner\",\"session_code\":null,\"session_id\":null,\"session_role\":null}",
		"own_session":     "{\"account_label\":\"Pro\",\"agent_type\":\"claude\",\"handle\":\"a@m1\",\"machine\":\"m1\",\"messages\":3,\"model\":\"opus\",\"name\":\"a\",\"presence\":\"busy\",\"presence_at\":\"2026-12-01T10:00:00.005Z\",\"presence_note\":\"n\",\"provider\":\"anthropic\",\"repo\":\"odea\",\"role\":\"member\",\"session_code\":\"k3\",\"session_id\":9,\"session_role\":\" lead \",\"tool_account_id\":4}",
		"taken_unknown":   "{\"mine\":true,\"state\":\"taken\",\"taken_at\":\"2026-12-01T10:00:00Z\",\"taken_by\":{\"session_id\":9},\"taken_by_agent\":5,\"taken_by_session\":9,\"team\":{\"id\":2,\"name\":\"T\"},\"team_id\":2}",
		"team_empty_meta": "{\"context_tags\":[],\"id\":4,\"name\":null,\"org_id\":0,\"org_name\":null,\"organization\":null}",
		"team_found":      "{\"context_tags\":[\"work\"],\"id\":3,\"name\":\"T\",\"org_id\":8,\"org_name\":\"O\",\"organization\":\"O\"}",
		"team_missing":    "{\"context_tags\":[],\"id\":5,\"name\":null,\"org_id\":null,\"org_name\":null,\"organization\":null}",
		"team_nil":        "null",
		"team_personal":   "null",
		"team_zero":       "null",
		"wakeup":          "{\"at\":\"2026-12-01T10:00:00Z\",\"body\":\"b\",\"recurring\":true}",
	}
	for name, v := range cases {
		got, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if string(got) != want[name] {
			t.Errorf("%s:\n got %s\nwant %s", name, got, want[name])
		}
	}
	if len(want) != len(cases) {
		t.Errorf("want %d cases, built %d", len(want), len(cases))
	}
}
