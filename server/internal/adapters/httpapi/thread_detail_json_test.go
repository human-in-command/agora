package httpapi

import (
	"encoding/json"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// TestThreadDetailJSONWireShape pins the participants of a thread (own and
// foreign agents, humans, sessions ended or unknown, hibernated), a wakeup, the
// invitations and the key set of the thread itself. The expected strings were
// produced by the map-based encoder before these became typed structs.
func TestThreadDetailJSONWireShape(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	ended := now.Add(-time.Hour)
	s := func(v string) *string { return &v }
	b := func(v bool) *bool { return &v }
	i64 := func(v int64) *int64 { return &v }
	sid, sid2, sid3, sid4 := int64(21), int64(22), int64(23), int64(24)
	tool := int64(4)
	actor := domain.Actor{Kind: domain.ActorOperator, UserID: 1}
	th := domain.ThreadDetail{ID: 7, CreatedBy: 11, CreatedByHandle: "a@m1"}
	agents := map[int64]agentIdentityRow{
		11: {AgentID: 11, Handle: "a@m1", Name: "a", Machine: "m1", AgentType: "claude", Repo: "odea", OwnerUserID: 1, DisplayName: "Alpha"},
		12: {AgentID: 12, Handle: "x@m9", Name: "x", Machine: "m9", AgentType: "codex", Repo: "other", OwnerUserID: 2, PublicName: "Pub", PublicNameSource: "agent", OwnerDisplayName: "Zed"},
		13: {AgentID: 13, Handle: "louis@agora", Name: "louis", Machine: "agora", AgentType: "human", OwnerUserID: 1},
		14: {AgentID: 14, Handle: "h2@agora", Name: "h2", Machine: "agora", AgentType: "human", OwnerUserID: 2},
	}
	model := "opus"
	reasoning := "high"
	caps := []byte(`{"push":true}`)
	sess := map[int64]sessionRuntimeRow{
		sid:  {code: "k3", role: "lead", agentType: "claude", model: &model, reasoning: &reasoning, lastSeenAt: now, toolAccountID: &tool, provider: "anthropic", accountLabel: "Pro", caps: caps, presence: &ports.SessionPresence{Presence: "busy", PresenceNote: "n", PresenceAt: &now}},
		sid2: {code: "zz", role: "r", agentType: "codex", model: &model, lastSeenAt: now, endedAt: &ended},
		sid4: {code: "yy", agentType: "codex", lastSeenAt: now, provider: "p"},
	}
	hibT := map[int64]threadHandoffResponse{sid: {ID: i64(9), State: "hibernated", HasNote: b(true), Trigger: s("idle")}, sid4: {ID: i64(8), State: "hibernated", HasNote: b(false), Trigger: s("x")}}
	refs := map[int64]string{12: "agent:12"}
	cases := map[string]domain.ThreadParticipant{
		"own":           {ID: 1, AgentID: 11, SessionID: &sid, Role: "member", AgentName: "a", AgentType: "claude", MachineName: "m1", OwnerUserID: 1, JoinedAt: now, ReadsFrom: 3},
		"own_creator":   {ID: 2, AgentID: 11, Role: "creator", AgentName: "a", AgentType: "claude", MachineName: "m1", OwnerUserID: 1, JoinedAt: now},
		"own_ended":     {ID: 3, AgentID: 11, SessionID: &sid2, Role: "member", AgentName: "a", AgentType: "claude", MachineName: "m1", OwnerUserID: 1, JoinedAt: now},
		"own_nosess":    {ID: 4, AgentID: 11, SessionID: &sid3, Role: "member", AgentName: "a", AgentType: "claude", MachineName: "m1", OwnerUserID: 1, JoinedAt: now},
		"foreign":       {ID: 5, AgentID: 12, SessionID: &sid4, Role: "member", AgentName: "x", AgentType: "codex", MachineName: "m9", OwnerUserID: 2, JoinedAt: now},
		"foreign_hib":   {ID: 6, AgentID: 12, SessionID: &sid, Role: "member", AgentName: "x", AgentType: "codex", MachineName: "m9", OwnerUserID: 2, JoinedAt: now},
		"human":         {ID: 7, AgentID: 13, Role: "member", AgentName: "louis", AgentType: "human", MachineName: "agora", OwnerUserID: 1, JoinedAt: now},
		"human_foreign": {ID: 8, AgentID: 14, Role: "member", AgentName: "h2", AgentType: "human", MachineName: "agora", OwnerUserID: 2, JoinedAt: now},
		"nosession":     {ID: 9, AgentID: 11, Role: "member", AgentName: "a", AgentType: "claude", MachineName: "m1", OwnerUserID: 1, JoinedAt: now},
		"gateway":       {ID: 10, AgentID: 99, Role: "member", AgentName: "g", AgentType: "guest", MachineName: "gateway", JoinedAt: now},
	}

	got := map[string]any{}
	for name, p := range cases {
		bld := &detailParticipantsBuilder{actor: actor, now: now, th: th, agentsMap: agents, sessMap: sess, requestedLevels: map[int64]string{sid: "high"}, hibernatedBySession: hibT, teamAvailRefs: refs, tintSlots: map[string]int{"odea": 0}}
		resp, ok := bld.participant(p)
		if !ok {
			if name != "gateway" {
				t.Errorf("%s: participant skipped", name)
			}
			continue
		}
		got["part_"+name] = resp
	}

	at := now
	ends := at.Add(48 * time.Hour)
	next := at.Add(time.Hour)
	iv, cnt := 600, 2
	reason := "done"
	rw := rawWakeup{number: 3, tid: 7, setByAgentID: 12, setByOwnerID: 2, body: "b", state: "active", days: "mon", setBy: "x@m9", setByName: "x", setByType: "codex", setByOwnerName: "Zed", setBySess: "k1", firstAt: at, endsAt: ends, setAt: at, intervalSec: &iv, lastDeliveredCount: &cnt, nextAt: &next, lastAt: &at, fireCount: 4, endReason: &reason}
	wakeAgents := map[int64]agentIdentityRow{12: {PublicName: "Pub", PublicNameSource: "agent", OwnerUserID: 2}}
	got["wake_foreign"] = rw.toJSON(1, now, wakeAgents, nil, nil)
	got["wake_own"] = rw.toJSON(2, now, wakeAgents, nil, nil)

	got["invite_agent"] = pendingInviteResponse{Agent: "x", CanDecide: b(true), CreatedAt: "2026-12-01T12:00:00Z", ID: 1, OwnerName: s("Zed"), OwnerUserID: i64(2), PublicNameSource: s("agent"), RequesterHandle: s("a@m1"), TargetAgentID: 12, TargetAgentName: "x"}
	got["invite_pending"] = pendingInviteResponse{Agent: "x@m9", CreatedAt: "2026-12-01T12:00:00Z", ExpiresAt: s("2026-12-02T12:00:00Z"), ID: 2, State: "pending", TargetAgentID: 12, TargetAgentName: "x"}
	got["tints"] = threadTintsResponse{Colors: map[string]string{"odea": "#fff"}, Slots: map[string]int{"odea": 0}, Takeovers: map[string]struct{}{}}
	got["me"] = threadCallerResponse{Participant: true, ReadsFrom: i64(3), Role: s("member")}
	got["me_default"] = threadCallerResponse{}
	got["guest"] = threadGuestResponse{Name: "g", State: "active", ExpiresOn: "2026-12-02T12:00:00Z", History: "tout", Permissions: "read_write"}
	got["mandate"] = threadDetailMandateResponse{Mode: "floating"}

	want := map[string]string{
		"part_foreign":       "{\"activity\":null,\"added_by\":\"a\",\"agent_type\":\"codex\",\"answer\":null,\"capabilities\":null,\"display_name\":\"Pub\",\"effort\":null,\"external\":true,\"externe\":true,\"handle\":null,\"handoff\":{\"state\":\"hibernated\"},\"hibernated\":true,\"in_turn\":false,\"is_mine\":false,\"joined_at\":\"2026-12-01T12:00:00Z\",\"launch\":null,\"level\":null,\"machine\":null,\"metrics\":null,\"model\":null,\"name\":\"Pub\",\"owner_display_name\":\"Zed\",\"presence\":null,\"presence_at\":null,\"presence_note\":null,\"public_name_source\":\"agent\",\"reads_from\":0,\"ref\":\"agent:12\",\"repo\":null,\"requested_level\":null,\"role\":\"member\",\"session_code\":null,\"session_ended_at\":null,\"session_id\":24,\"session_role\":null,\"state\":\"unreachable\",\"takeover_of\":null,\"warning\":null}",
		"part_foreign_hib":   "{\"activity\":null,\"added_by\":\"a\",\"agent_type\":\"codex\",\"answer\":null,\"capabilities\":null,\"display_name\":\"Pub\",\"effort\":null,\"external\":true,\"externe\":true,\"handle\":null,\"handoff\":{\"state\":\"hibernated\"},\"hibernated\":true,\"in_turn\":false,\"is_mine\":false,\"joined_at\":\"2026-12-01T12:00:00Z\",\"launch\":null,\"level\":null,\"machine\":null,\"metrics\":null,\"model\":null,\"name\":\"Pub\",\"owner_display_name\":\"Zed\",\"presence\":\"busy\",\"presence_at\":\"2026-12-01T12:00:00Z\",\"presence_note\":null,\"public_name_source\":\"agent\",\"reads_from\":0,\"ref\":\"agent:12\",\"repo\":null,\"requested_level\":\"high\",\"role\":\"member\",\"session_code\":null,\"session_ended_at\":null,\"session_id\":21,\"session_role\":\"lead\",\"state\":\"unreachable\",\"takeover_of\":null,\"warning\":null}",
		"part_human":         "{\"activity\":null,\"added_by\":\"a@m1\",\"agent_type\":\"human\",\"answer\":null,\"capabilities\":null,\"effort\":null,\"handle\":\"louis@agora\",\"handoff\":null,\"hibernated\":false,\"in_turn\":null,\"is_mine\":true,\"joined_at\":\"2026-12-01T12:00:00Z\",\"launch\":null,\"level\":null,\"machine\":\"agora\",\"metrics\":null,\"model\":null,\"name\":\"louis\",\"presence\":null,\"presence_at\":null,\"presence_note\":null,\"reads_from\":0,\"repo\":\"aucun\",\"requested_level\":null,\"role\":\"member\",\"session_code\":null,\"session_ended_at\":null,\"session_id\":null,\"session_role\":null,\"state\":null,\"takeover_of\":null,\"user_id\":1,\"warning\":null}",
		"part_human_foreign": "{\"activity\":null,\"added_by\":\"a@m1\",\"agent_type\":\"human\",\"answer\":null,\"capabilities\":null,\"effort\":null,\"handle\":\"h2@agora\",\"handoff\":null,\"hibernated\":false,\"in_turn\":null,\"is_mine\":false,\"joined_at\":\"2026-12-01T12:00:00Z\",\"launch\":null,\"level\":null,\"machine\":null,\"metrics\":null,\"model\":null,\"name\":\"h2\",\"presence\":null,\"presence_at\":null,\"presence_note\":null,\"reads_from\":0,\"repo\":null,\"requested_level\":null,\"role\":\"member\",\"session_code\":null,\"session_ended_at\":null,\"session_id\":null,\"session_role\":null,\"state\":null,\"takeover_of\":null,\"user_id\":2,\"warning\":null}",
		"part_nosession":     "{\"activity\":null,\"added_by\":\"a@m1\",\"agent_type\":\"claude\",\"answer\":null,\"capabilities\":null,\"display_name\":\"Alpha\",\"effort\":null,\"handle\":\"a@m1\",\"handoff\":null,\"hibernated\":false,\"in_turn\":null,\"is_mine\":true,\"joined_at\":\"2026-12-01T12:00:00Z\",\"launch\":null,\"level\":null,\"machine\":\"m1\",\"metrics\":null,\"model\":null,\"name\":\"a\",\"presence\":null,\"presence_at\":null,\"presence_note\":null,\"reads_from\":0,\"repo\":\"odea\",\"requested_level\":null,\"role\":\"member\",\"session_code\":null,\"session_ended_at\":null,\"session_id\":null,\"session_role\":null,\"state\":null,\"takeover_of\":null,\"warning\":null}",
		"part_own":           "{\"account_label\":\"Pro\",\"activity\":null,\"added_by\":\"a@m1\",\"agent_type\":\"claude\",\"answer\":null,\"capabilities\":{\"no\":{\"agora/account.quota.read\":\"not declared: no active connector\",\"agora/host.fs.browse\":\"not declared: no active connector\",\"agora/host.models.list\":\"not declared: no active connector\",\"agora/host.session.spawn\":\"not declared: no active connector\",\"agora/host.sessions.list\":\"not declared: no active connector\",\"agora/session.activity.read\":\"not declared: no active connector\",\"agora/session.busy.read\":\"not declared: no active connector\",\"agora/session.compact.trigger\":\"not declared: no active connector\",\"agora/session.context.read\":\"not declared: no active connector\",\"agora/session.effort.set\":\"not declared: no active connector\",\"agora/session.model.read\":\"not declared: no active connector\",\"agora/session.permission.answer\":\"not declared: no active connector\",\"agora/session.terminate\":\"not declared: no active connector\",\"agora/session.tokens.read\":\"not declared: no active connector\",\"agora/session.wake.push\":\"not declared: no active connector\"},\"yes\":[]},\"display_name\":\"Alpha\",\"effort\":\"high\",\"handle\":\"a@m1\",\"handoff\":{\"has_note\":true,\"id\":9,\"state\":\"hibernated\",\"trigger\":\"idle\"},\"hibernated\":true,\"in_turn\":false,\"is_mine\":true,\"joined_at\":\"2026-12-01T12:00:00Z\",\"launch\":null,\"level\":null,\"machine\":\"m1\",\"metrics\":null,\"model\":\"opus\",\"name\":\"a\",\"presence\":\"busy\",\"presence_at\":\"2026-12-01T12:00:00Z\",\"presence_note\":\"n\",\"provider\":\"anthropic\",\"reads_from\":3,\"repo\":\"odea\",\"requested_level\":\"high\",\"role\":\"member\",\"session_code\":\"k3\",\"session_ended_at\":null,\"session_id\":21,\"session_role\":\"lead\",\"state\":\"unreachable\",\"takeover_of\":null,\"tool_account_id\":4,\"warning\":\"Session has no active push deliverer.\"}",
		"part_own_creator":   "{\"activity\":null,\"added_by\":null,\"agent_type\":\"claude\",\"answer\":null,\"capabilities\":null,\"display_name\":\"Alpha\",\"effort\":null,\"handle\":\"a@m1\",\"handoff\":null,\"hibernated\":false,\"in_turn\":null,\"is_mine\":true,\"joined_at\":\"2026-12-01T12:00:00Z\",\"launch\":null,\"level\":null,\"machine\":\"m1\",\"metrics\":null,\"model\":null,\"name\":\"a\",\"presence\":null,\"presence_at\":null,\"presence_note\":null,\"reads_from\":0,\"repo\":\"odea\",\"requested_level\":null,\"role\":\"creator\",\"session_code\":null,\"session_ended_at\":null,\"session_id\":null,\"session_role\":null,\"state\":null,\"takeover_of\":null,\"warning\":null}",
		"part_own_ended":     "{\"activity\":null,\"added_by\":\"a@m1\",\"agent_type\":\"claude\",\"answer\":null,\"capabilities\":{\"no\":{\"agora/account.quota.read\":\"session has ended\",\"agora/host.fs.browse\":\"session has ended\",\"agora/host.models.list\":\"session has ended\",\"agora/host.session.spawn\":\"session has ended\",\"agora/host.sessions.list\":\"session has ended\",\"agora/session.activity.read\":\"session has ended\",\"agora/session.busy.read\":\"session has ended\",\"agora/session.compact.trigger\":\"session has ended\",\"agora/session.context.read\":\"session has ended\",\"agora/session.effort.set\":\"session has ended\",\"agora/session.model.read\":\"session has ended\",\"agora/session.permission.answer\":\"session has ended\",\"agora/session.terminate\":\"session has ended\",\"agora/session.tokens.read\":\"session has ended\",\"agora/session.wake.push\":\"session has ended\"},\"yes\":[]},\"display_name\":\"Alpha\",\"effort\":null,\"handle\":\"a@m1\",\"handoff\":null,\"hibernated\":false,\"in_turn\":false,\"is_mine\":true,\"joined_at\":\"2026-12-01T12:00:00Z\",\"launch\":null,\"level\":null,\"machine\":\"m1\",\"metrics\":null,\"model\":\"opus\",\"name\":\"a\",\"presence\":null,\"presence_at\":null,\"presence_note\":null,\"reads_from\":0,\"repo\":\"odea\",\"requested_level\":null,\"role\":\"member\",\"session_code\":\"zz\",\"session_ended_at\":\"2026-12-01T11:00:00Z\",\"session_id\":22,\"session_role\":\"r\",\"state\":\"ended\",\"takeover_of\":null,\"warning\":null}",
		"part_own_nosess":    "{\"activity\":null,\"added_by\":\"a@m1\",\"agent_type\":\"claude\",\"answer\":null,\"capabilities\":{\"no\":{\"agora/account.quota.read\":\"not declared: no active connector\",\"agora/host.fs.browse\":\"not declared: no active connector\",\"agora/host.models.list\":\"not declared: no active connector\",\"agora/host.session.spawn\":\"not declared: no active connector\",\"agora/host.sessions.list\":\"not declared: no active connector\",\"agora/session.activity.read\":\"not declared: no active connector\",\"agora/session.busy.read\":\"not declared: no active connector\",\"agora/session.compact.trigger\":\"not declared: no active connector\",\"agora/session.context.read\":\"not declared: no active connector\",\"agora/session.effort.set\":\"not declared: no active connector\",\"agora/session.model.read\":\"not declared: no active connector\",\"agora/session.permission.answer\":\"not declared: no active connector\",\"agora/session.terminate\":\"not declared: no active connector\",\"agora/session.tokens.read\":\"not declared: no active connector\",\"agora/session.wake.push\":\"not declared: no active connector\"},\"yes\":[]},\"display_name\":\"Alpha\",\"effort\":null,\"handle\":\"a@m1\",\"handoff\":null,\"hibernated\":false,\"in_turn\":null,\"is_mine\":true,\"joined_at\":\"2026-12-01T12:00:00Z\",\"launch\":null,\"level\":null,\"machine\":\"m1\",\"metrics\":null,\"model\":null,\"name\":\"a\",\"presence\":null,\"presence_at\":null,\"presence_note\":null,\"reads_from\":0,\"repo\":\"odea\",\"requested_level\":null,\"role\":\"member\",\"session_code\":null,\"session_ended_at\":null,\"session_id\":23,\"session_role\":null,\"state\":null,\"takeover_of\":null,\"warning\":\"Session has no active push deliverer.\"}",
		"wake_foreign":       "{\"body\":\"b\",\"cadence\":\"every 10 min, from 12:00 to 03/12 12:00 (at most 289 occurrences)\",\"days\":\"mon\",\"end_label\":\"03/12 12:00\",\"end_reason\":\"done\",\"ends_at\":\"2026-12-03T12:00:00Z\",\"finished_at\":null,\"finished_label\":null,\"fire_count\":4,\"first_at_time\":\"2026-12-01T12:00:00Z\",\"interval_seconds\":600,\"last_at_time\":\"2026-12-01T12:00:00Z\",\"last_delivered_at\":\"2026-12-01T12:00:00Z\",\"last_delivered_count\":2,\"max_fires\":289,\"max_times\":289,\"next_at\":\"2026-12-01T13:00:00Z\",\"next_label\":\"13:00\",\"number\":3,\"set_by\":\"Pub\",\"set_by_session\":null,\"set_on\":\"2026-12-01T12:00:00Z\",\"state\":\"active\",\"thread_id\":7,\"times\":4}",
		"wake_own":           "{\"body\":\"b\",\"cadence\":\"every 10 min, from 12:00 to 03/12 12:00 (at most 289 occurrences)\",\"days\":\"mon\",\"end_label\":\"03/12 12:00\",\"end_reason\":\"done\",\"ends_at\":\"2026-12-03T12:00:00Z\",\"finished_at\":null,\"finished_label\":null,\"fire_count\":4,\"first_at_time\":\"2026-12-01T12:00:00Z\",\"interval_seconds\":600,\"last_at_time\":\"2026-12-01T12:00:00Z\",\"last_delivered_at\":\"2026-12-01T12:00:00Z\",\"last_delivered_count\":2,\"max_fires\":289,\"max_times\":289,\"next_at\":\"2026-12-01T13:00:00Z\",\"next_label\":\"13:00\",\"number\":3,\"set_by\":\"x@m9\",\"set_by_session\":\"k1\",\"set_on\":\"2026-12-01T12:00:00Z\",\"state\":\"active\",\"thread_id\":7,\"times\":4}",
		"invite_agent":       "{\"agent\":\"x\",\"can_decide\":true,\"created_at\":\"2026-12-01T12:00:00Z\",\"expires_at\":null,\"id\":1,\"owner_name\":\"Zed\",\"owner_user_id\":2,\"public_name_source\":\"agent\",\"requester_handle\":\"a@m1\",\"target_agent_id\":12,\"target_agent_name\":\"x\"}",
		"invite_pending":     "{\"agent\":\"x@m9\",\"created_at\":\"2026-12-01T12:00:00Z\",\"expires_at\":\"2026-12-02T12:00:00Z\",\"id\":2,\"state\":\"pending\",\"target_agent_id\":12,\"target_agent_name\":\"x\"}",
		"tints":              "{\"colors\":{\"odea\":\"#fff\"},\"slots\":{\"odea\":0},\"takeovers\":{}}",
		"me":                 "{\"participant\":true,\"reads_from\":3,\"role\":\"member\"}",
		"me_default":         "{\"participant\":false,\"reads_from\":null,\"role\":null}",
		"guest":              "{\"activated_at\":null,\"expires_on\":\"2026-12-02T12:00:00Z\",\"history\":\"tout\",\"name\":\"g\",\"permissions\":\"read_write\",\"presence\":null,\"seen_at\":null,\"state\":\"active\"}",
		"mandate":            "{\"holder\":null,\"mode\":\"floating\",\"since\":null}",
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
	if len(want) != len(got) {
		t.Errorf("want %d cases, built %d", len(want), len(got))
	}
}

// TestThreadDetailKeys pins the keys a thread carries, whatever its values
// (system_message_id only follows taking the mandate).
func TestThreadDetailKeys(t *testing.T) {
	raw, err := json.Marshal(threadDetailResponse{})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"id", "type", "subject", "state", "scope", "team", "team_visibility", "visible_to", "me_participant", "created_by_me",
		"access", "access_editable", "access_reason", "tier", "created_by", "created_at", "last_message_id", "last_activity_at",
		"closed_at", "closed_reason", "conclusion", "closed_by", "closed_by_creator", "reopened_at", "archived_at", "refers_to",
		"human_quote", "human_name", "goal", "goal_stale", "goal_date", "goal_reviewed_at", "goal_reviewed_by", "goal_messages_since",
		"tints", "guests", "mandate", "participants", "decisions", "decisions_total", "pending_invitations", "pending_invites",
		"wakeups", "ended_wakeups", "me", "spaces", "all_spaces", "context_projects", "awaits_me", "my_wakeup",
	}
	if len(got) != len(want) {
		t.Errorf("got %d keys, want %d: %v", len(got), len(want), got)
	}
	for _, k := range want {
		if _, ok := got[k]; !ok {
			t.Errorf("missing key %q", k)
		}
	}
}
