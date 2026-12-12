package httpapi

import (
	"reflect"
	"testing"

	"agora/server/internal/domain"
)

func overviewFixture() map[string]any {
	return map[string]any{
		"window": map[string]any{
			"series": []int{3, 4},
			"counts": map[string]any{"messages": 7, "threads": 3, "listening": 3, "busy": 0, "silent": 0, "humans": 1, "guests": 2, "keep": 9},
			"sessions": []map[string]any{
				{"session_id": int64(1), "code": "w1", "is_mine": true, "state": "listening", "spaces": []string{"work"},
					"threads": []map[string]any{{"thread_id": int64(10)}, {"thread_id": int64(20)}}},
				{"session_id": int64(2), "code": "p1", "is_mine": true, "state": "listening", "spaces": []string{"personal"},
					"handoff_codes": []string{"p0"}, "threads": []map[string]any{{"thread_id": int64(20)}}},
				{"session_id": int64(3), "code": "u1", "is_mine": true, "state": "listening", "spaces": []string{}},
			},
			"threads": []map[string]any{
				{"id": int64(10), "state": "open", "messages": 3, "series": []int{1, 2}, "spaces": []string{"work"},
					"sessions": []map[string]any{{"code": "w1"}, {"code": "p1"}}, "members": []string{"w1", "p1", "p0"},
					"humans": []map[string]any{{"handle": "op@h", "recent": 1, "member": false}}},
				{"id": int64(20), "state": "open", "messages": 4, "series": []int{2, 2}, "spaces": []string{"personal"}},
				{"id": int64(30), "state": "open", "messages": 0, "series": []int{0, 0}, "spaces": []string{}},
			},
			"humans": []map[string]any{
				{"handle": "op@h", "messages": 5, "recent": 3, "threads": []map[string]any{
					{"thread_id": int64(10), "messages": 2, "member": false}, {"thread_id": int64(20), "messages": 3, "member": true}}},
			},
			"guests": []map[string]any{{"thread_id": int64(10)}, {"thread_id": int64(20)}},
		},
		"liaisons": []map[string]any{{"session_code": "w1"}, {"session_code": "p1"}},
		"teams": []map[string]any{
			{"id": int64(1), "organization_id": int64(5), "agents": []map[string]any{{"session_code": "p1"}}, "shared_threads": []map[string]any{}},
			{"id": int64(2), "organization_id": int64(6), "agents": []map[string]any{}, "shared_threads": []map[string]any{{"id": int64(10), "state": "open"}}},
			{"id": int64(3), "organization_id": int64(6), "agents": []map[string]any{}, "shared_threads": []map[string]any{}},
		},
		"organizations": []map[string]any{{"id": int64(5)}, {"id": int64(6)}},
		"sharing":       map[string]any{"active": true},
	}
}

func TestFilterOverviewByContext(t *testing.T) {
	all := overviewFixture()
	filterOverviewByContext(all, domain.SpaceKeyAll, nil)
	if !reflect.DeepEqual(all, overviewFixture()) {
		t.Fatalf("no filter: payload changed")
	}

	p := overviewFixture()
	filterOverviewByContext(p, "work", nil)
	w := p["window"].(map[string]any)
	codes := func(list []map[string]any, key string) []any {
		out := []any{}
		for _, it := range list {
			out = append(out, it[key])
		}
		return out
	}
	if got := codes(w["sessions"].([]map[string]any), "code"); !reflect.DeepEqual(got, []any{"w1", "u1"}) {
		t.Errorf("sessions = %v", got)
	}
	if got := codes(w["threads"].([]map[string]any), "id"); !reflect.DeepEqual(got, []any{int64(10), int64(30)}) {
		t.Errorf("threads = %v", got)
	}
	s1 := w["sessions"].([]map[string]any)[0]
	if got := codes(s1["threads"].([]map[string]any), "thread_id"); !reflect.DeepEqual(got, []any{int64(10)}) {
		t.Errorf("session w1 threads = %v", got)
	}
	t10 := w["threads"].([]map[string]any)[0]
	if got := codes(t10["sessions"].([]map[string]any), "code"); !reflect.DeepEqual(got, []any{"w1"}) {
		t.Errorf("thread 10 sessions = %v", got)
	}
	if got := t10["members"].([]string); !reflect.DeepEqual(got, []string{"w1"}) {
		t.Errorf("thread 10 members = %v (handoff code of a hidden session must leave too)", got)
	}
	hum := w["humans"].([]map[string]any)[0]
	if hum["messages"] != 2 || hum["recent"] != 1 {
		t.Errorf("human: messages %v recent %v, want 2 and 1", hum["messages"], hum["recent"])
	}
	if got := len(w["guests"].([]map[string]any)); got != 1 {
		t.Errorf("guests = %d, want 1", got)
	}
	c := w["counts"].(map[string]any)
	want := map[string]any{"messages": 3, "threads": 2, "listening": 2, "busy": 0, "silent": 0, "humans": 1, "guests": 1, "keep": 9}
	if !reflect.DeepEqual(c, want) {
		t.Errorf("counts = %v, want %v", c, want)
	}
	if got := w["series"].([]int); !reflect.DeepEqual(got, []int{1, 2}) {
		t.Errorf("series = %v", got)
	}
	if got := codes(p["liaisons"].([]map[string]any), "session_code"); !reflect.DeepEqual(got, []any{"w1"}) {
		t.Errorf("liaisons = %v", got)
	}
	// Team 1's only activity was the hidden session: it leaves; team 3 had none: it stays.
	if got := codes(p["teams"].([]map[string]any), "id"); !reflect.DeepEqual(got, []any{int64(2), int64(3)}) {
		t.Errorf("teams = %v", got)
	}
	if got := codes(p["organizations"].([]map[string]any), "id"); !reflect.DeepEqual(got, []any{int64(6)}) {
		t.Errorf("organizations = %v", got)
	}
	if p["sharing"].(map[string]any)["active"] != true {
		t.Errorf("sharing.active: want true (a liaison stays)")
	}
}

// The `member` flag of a human line (`threads[].humans[]`, `humans[].threads[]`) is a fact
// about the line: the context filter drops whole threads and copies the rest as is, so both
// lists keep saying the same thing about a line that stays.
func TestFilterOverviewByContextKeepsHumanMemberFlags(t *testing.T) {
	p := overviewFixture()
	filterOverviewByContext(p, "work", nil)
	w := p["window"].(map[string]any)
	// The human left thread 10 (kept) and still takes part in thread 20 (hidden).
	t10 := w["threads"].([]map[string]any)[0]
	if got := t10["humans"].([]map[string]any)[0]["member"]; got != false {
		t.Errorf("thread 10 humans[0].member = %v, want false (kept as is)", got)
	}
	threads := w["humans"].([]map[string]any)[0]["threads"].([]map[string]any)
	want := []map[string]any{{"thread_id": int64(10), "messages": 2, "member": false}}
	if !reflect.DeepEqual(threads, want) {
		t.Errorf("human threads = %v, want %v", threads, want)
	}
}

// A user alone: no liaison, no team, threads without a team (a typed nil pointer in `any`,
// as the overview builds it). Under a filter, sharing stays inactive.
func TestFilterOverviewByContextSharingAloneStaysInactive(t *testing.T) {
	var noTeam *int64
	p := map[string]any{
		"window": map[string]any{
			"sessions": []map[string]any{},
			"threads": []map[string]any{
				{"id": int64(10), "state": "open", "team_id": noTeam, "sharing": nil, "spaces": []string{"work"}},
			},
		},
		"liaisons":      []map[string]any{},
		"teams":         []map[string]any{},
		"organizations": []map[string]any{},
		"sharing":       map[string]any{"active": false},
	}
	filterOverviewByContext(p, "work", nil)
	if p["sharing"].(map[string]any)["active"] != false {
		t.Errorf("sharing.active: want false for a user alone (team_id is a nil pointer)")
	}
}

// A team the transitive rule hides leaves with its liaisons, even with visible activity.
func TestFilterOverviewByContextHiddenTeam(t *testing.T) {
	p := overviewFixture()
	filterOverviewByContext(p, "work", map[int64]bool{1: true, 2: false, 3: true})
	ids := []any{}
	for _, team := range p["teams"].([]map[string]any) {
		ids = append(ids, team["id"])
	}
	// The team rule decides: 1 stays although its activity left, 2 is hidden.
	if !reflect.DeepEqual(ids, []any{int64(1), int64(3)}) {
		t.Errorf("teams = %v, want [1 3]", ids)
	}
}

func TestFilterPeopleByContext(t *testing.T) {
	orgs := []map[string]any{{
		"teams": []map[string]any{
			{"id": int64(1), "name": "pro", "members": []string{"me", "ann", "bob"}},
			{"id": int64(2), "name": "perso", "members": []string{"me", "bob", "cid"}},
		},
		"members": []map[string]any{
			{"login": "me", "is_me": true}, {"login": "ann"}, {"login": "bob"}, {"login": "cid"}, {"login": "dan"},
		},
		"invitations": []map[string]any{
			{"id": int64(7), "team_id": int64(2), "team": "perso"},
			{"id": int64(8), "team_id": (*int64)(nil), "team": "perso"},
			{"id": int64(9), "team_id": int64(1), "team": "pro"},
		},
	}}
	orgs[0]["teams"] = append(orgs[0]["teams"].([]map[string]any),
		map[string]any{"id": int64(4), "name": "Général", "is_default": true, "members": []string{"me"}})
	filterPeopleByContext(orgs, map[int64]bool{1: true, 2: false, 4: false})
	o := orgs[0]
	teamIDs := []any{}
	for _, team := range o["teams"].([]map[string]any) {
		teamIDs = append(teamIDs, team["id"])
	}
	// The hidden team's card leaves; the default team, which holds everyone, never does.
	if !reflect.DeepEqual(teamIDs, []any{int64(1), int64(4)}) {
		t.Errorf("teams = %v, want [1 4]", teamIDs)
	}
	// Members and invitations are access management: never filtered.
	if got := len(o["members"].([]map[string]any)); got != 5 {
		t.Errorf("members = %d, want 5", got)
	}
	if got := len(o["invitations"].([]map[string]any)); got != 3 {
		t.Errorf("invitations = %d, want 3", got)
	}
}
