package httpapi

import (
	"reflect"
	"testing"
	"time"

	"odea/server/internal/domain"
)

func overviewFixture() *uiOverviewResponse {
	return &uiOverviewResponse{
		Window: uiOverviewWindow{
			Series: []int{3, 4},
			Counts: uiOverviewCounts{Messages: 7, Threads: 3, Listening: 3, Busy: 0, Silent: 0, Humans: 1, Guests: 2},
			Sessions: []uiOverviewSession{
				{SessionID: 1, Code: "w1", IsMine: true, State: "listening", Spaces: []string{"work"},
					Threads: []uiOverviewSessionThread{{ThreadID: 10}, {ThreadID: 20}}},
				{SessionID: 2, Code: "p1", IsMine: true, State: "listening", Spaces: []string{"personal"},
					HandoffCodes: []string{"p0"}, Threads: []uiOverviewSessionThread{{ThreadID: 20}}},
				{SessionID: 3, Code: "u1", IsMine: true, State: "listening", Spaces: []string{}},
			},
			Threads: []uiOverviewThread{
				{ID: 10, State: "open", Messages: 3, Series: []int{1, 2}, Spaces: []string{"work"},
					Sessions: []uiOverviewThreadSession{{Code: "w1"}, {Code: "p1"}}, Members: []string{"w1", "p1", "p0"},
					Humans: []uiOverviewThreadHuman{{Handle: "op@h", Recent: 1, Member: false}}},
				{ID: 20, State: "open", Messages: 4, Series: []int{2, 2}, Spaces: []string{"personal"}},
				{ID: 30, State: "open", Messages: 0, Series: []int{0, 0}, Spaces: []string{}},
			},
			Humans: []uiOverviewHuman{
				{Handle: "op@h", Messages: 5, Recent: 3, Threads: []uiOverviewHumanThread{
					{ThreadID: 10, Messages: 2, Member: boolPtr(false)}, {ThreadID: 20, Messages: 3, Member: boolPtr(true)}}},
			},
			Guests: []uiOverviewGuest{{ThreadID: 10}, {ThreadID: 20}},
		},
		Liaisons: []uiOverviewLiaison{{SessionCode: strPtr("w1")}, {SessionCode: strPtr("p1")}},
		Teams: []uiOverviewTeam{
			{ID: 1, OrganizationID: 5, Agents: []uiOverviewTeamAgent{{SessionCode: strPtr("p1")}}, SharedThreads: []uiOverviewSharedThread{}},
			{ID: 2, OrganizationID: 6, Agents: []uiOverviewTeamAgent{}, SharedThreads: []uiOverviewSharedThread{{ID: 10, State: "open"}}},
			{ID: 3, OrganizationID: 6, Agents: []uiOverviewTeamAgent{}, SharedThreads: []uiOverviewSharedThread{}},
		},
		Organizations: []uiOverviewOrg{{ID: 5}, {ID: 6}},
		Sharing:       uiOverviewSharing{Active: true},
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
	w := &p.Window
	sessionCodes := func(list []uiOverviewSession) []any {
		out := []any{}
		for _, it := range list {
			out = append(out, it.Code)
		}
		return out
	}
	threadIDs := func(list []uiOverviewThread) []any {
		out := []any{}
		for _, it := range list {
			out = append(out, it.ID)
		}
		return out
	}
	if got := sessionCodes(w.Sessions); !reflect.DeepEqual(got, []any{"w1", "u1"}) {
		t.Errorf("sessions = %v", got)
	}
	if got := threadIDs(w.Threads); !reflect.DeepEqual(got, []any{int64(10), int64(30)}) {
		t.Errorf("threads = %v", got)
	}
	s1 := w.Sessions[0]
	gotThreadIDs := []any{}
	for _, th := range s1.Threads {
		gotThreadIDs = append(gotThreadIDs, th.ThreadID)
	}
	if !reflect.DeepEqual(gotThreadIDs, []any{int64(10)}) {
		t.Errorf("session w1 threads = %v", gotThreadIDs)
	}
	t10 := w.Threads[0]
	codes := []any{}
	for _, s := range t10.Sessions {
		codes = append(codes, s.Code)
	}
	if !reflect.DeepEqual(codes, []any{"w1"}) {
		t.Errorf("thread 10 sessions = %v", codes)
	}
	if !reflect.DeepEqual(t10.Members, []string{"w1"}) {
		t.Errorf("thread 10 members = %v (handoff code of a hidden session must leave too)", t10.Members)
	}
	hum := w.Humans[0]
	if hum.Messages != 2 || hum.Recent != 1 {
		t.Errorf("human: messages %v recent %v, want 2 and 1", hum.Messages, hum.Recent)
	}
	if got := len(w.Guests); got != 1 {
		t.Errorf("guests = %d, want 1", got)
	}
	c := w.Counts
	want := uiOverviewCounts{Messages: 3, Threads: 2, Listening: 2, Busy: 0, Silent: 0, Humans: 1, Guests: 1}
	if c != want {
		t.Errorf("counts = %+v, want %+v", c, want)
	}
	if !reflect.DeepEqual(w.Series, []int{1, 2}) {
		t.Errorf("series = %v", w.Series)
	}
	gotLiaisons := []any{}
	for _, l := range p.Liaisons {
		gotLiaisons = append(gotLiaisons, derefStrPtr(l.SessionCode))
	}
	if !reflect.DeepEqual(gotLiaisons, []any{"w1"}) {
		t.Errorf("liaisons = %v", gotLiaisons)
	}
	// Team 1's only activity was the hidden session: it leaves; team 3 had none: it stays.
	teamIDs := []any{}
	for _, team := range p.Teams {
		teamIDs = append(teamIDs, team.ID)
	}
	if !reflect.DeepEqual(teamIDs, []any{int64(2), int64(3)}) {
		t.Errorf("teams = %v", teamIDs)
	}
	orgIDs := []any{}
	for _, o := range p.Organizations {
		orgIDs = append(orgIDs, o.ID)
	}
	if !reflect.DeepEqual(orgIDs, []any{int64(6)}) {
		t.Errorf("organizations = %v", orgIDs)
	}
	if !p.Sharing.Active {
		t.Errorf("sharing.active: want true (a liaison stays)")
	}
}

// The `member` flag of a human line (`threads[].humans[]`, `humans[].threads[]`) is a fact
// about the line: the context filter drops whole threads and copies the rest as is, so both
// lists keep saying the same thing about a line that stays.
func TestFilterOverviewByContextKeepsHumanMemberFlags(t *testing.T) {
	p := overviewFixture()
	filterOverviewByContext(p, "work", nil)
	w := &p.Window
	// The human left thread 10 (kept) and still takes part in thread 20 (hidden).
	t10 := w.Threads[0]
	if got := t10.Humans[0].Member; got != false {
		t.Errorf("thread 10 humans[0].member = %v, want false (kept as is)", got)
	}
	threads := w.Humans[0].Threads
	want := []uiOverviewHumanThread{{ThreadID: 10, Messages: 2, Member: boolPtr(false)}}
	if !reflect.DeepEqual(threads, want) {
		t.Errorf("human threads = %v, want %v", threads, want)
	}
}

// A user alone: no liaison, no team, threads without a team (a nil pointer, as the
// overview builds it). Under a filter, sharing stays inactive.
func TestFilterOverviewByContextSharingAloneStaysInactive(t *testing.T) {
	p := &uiOverviewResponse{
		Window: uiOverviewWindow{
			Sessions: []uiOverviewSession{},
			Threads: []uiOverviewThread{
				{ID: 10, State: "open", TeamID: nil, Sharing: nil, Spaces: []string{"work"}},
			},
		},
		Liaisons:      []uiOverviewLiaison{},
		Teams:         []uiOverviewTeam{},
		Organizations: []uiOverviewOrg{},
		Sharing:       uiOverviewSharing{Active: false},
	}
	filterOverviewByContext(p, "work", nil)
	if p.Sharing.Active {
		t.Errorf("sharing.active: want false for a user alone (team_id is nil)")
	}
}

// A team the transitive rule hides leaves with its liaisons, even with visible activity.
func TestFilterOverviewByContextHiddenTeam(t *testing.T) {
	p := overviewFixture()
	filterOverviewByContext(p, "work", map[int64]bool{1: true, 2: false, 3: true})
	ids := []any{}
	for _, team := range p.Teams {
		ids = append(ids, team.ID)
	}
	// The team rule decides: 1 stays although its activity left, 2 is hidden.
	if !reflect.DeepEqual(ids, []any{int64(1), int64(3)}) {
		t.Errorf("teams = %v, want [1 3]", ids)
	}
}

func ptrInt64(v int64) *int64 { return &v }

func TestFilterPeopleByContext(t *testing.T) {
	orgs := []uiPeopleOrgEntry{uiPeopleOrg{
		Teams: []uiPeopleTeam{
			{ID: 1, Name: "pro", Members: []string{"me", "ann", "bob"}},
			{ID: 2, Name: "perso", Members: []string{"me", "bob", "cid"}},
		},
		Members: []uiPeopleMember{
			{Login: "me", IsMe: true}, {Login: "ann"}, {Login: "bob"}, {Login: "cid"}, {Login: "dan"},
		},
		Invitations: []uiPeopleInvitation{
			{ID: 7, TeamID: ptrInt64(2), Team: "perso"},
			{ID: 8, TeamID: nil, Team: "perso"},
			{ID: 9, TeamID: ptrInt64(1), Team: "pro"},
		},
	}}
	org := orgs[0].(uiPeopleOrg)
	defaultTeam := newUIPeopleTeam(4, "Général", true, time.Unix(0, 0).UTC(), 0)
	if !defaultTeam.IsDefault {
		t.Fatalf("newUIPeopleTeam(isDef=true).IsDefault = %v, want true", defaultTeam.IsDefault)
	}
	defaultTeam.Members = []string{"me"}
	org.Teams = append(org.Teams, defaultTeam)
	orgs[0] = org
	filterPeopleByContext(orgs, map[int64]bool{1: true, 2: false, 4: false})
	o := orgs[0].(uiPeopleOrg)
	teamIDs := []any{}
	for _, team := range o.Teams {
		teamIDs = append(teamIDs, team.ID)
	}
	// The hidden team's card leaves; the default team, which holds everyone, never does.
	if !reflect.DeepEqual(teamIDs, []any{int64(1), int64(4)}) {
		t.Errorf("teams = %v, want [1 4]", teamIDs)
	}
	// Members and invitations are access management: never filtered.
	if got := len(o.Members); got != 5 {
		t.Errorf("members = %d, want 5", got)
	}
	if got := len(o.Invitations); got != 3 {
		t.Errorf("invitations = %d, want 3", got)
	}
}
