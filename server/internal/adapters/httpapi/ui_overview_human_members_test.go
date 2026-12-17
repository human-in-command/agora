package httpapi

import (
	"context"
	"reflect"
	"testing"
)

// The `member` flag of the human lines of the Network view (GET /ui/overview): a human who
// wrote in a thread and then left keeps their line in the payload, flagged member=false,
// like a session that left (`threads[].sessions[].member`). The view draws no live line to
// the thread they left.

func TestThreadHumanEntriesFlagMember(t *testing.T) {
	// What the per-thread pass accumulates: one entry per human who wrote in the window.
	byID := map[int64]*uiOverviewThreadHuman{
		7: {AgentID: 7, Handle: "stays@agora", Messages: 3, Recent: 1, Series: []int{1, 2}},
		9: {AgentID: 9, Handle: "left@agora", Messages: 2, Recent: 0, Series: []int{2, 0}},
	}
	members := []humanMemberRow{{agentID: 7, handle: "stays@agora"}, {agentID: 12, handle: "mute@agora"}}

	got := threadHumanEntries([]int64{9, 7}, byID, members)

	want := []uiOverviewThreadHuman{
		{AgentID: 9, Handle: "left@agora", Messages: 2, Recent: 0, Series: []int{2, 0}, Member: false},
		{AgentID: 7, Handle: "stays@agora", Messages: 3, Recent: 1, Series: []int{1, 2}, Member: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("threads[].humans =\n%v\nwant\n%v", got, want)
	}
}

// Nobody takes part in the thread any more: the authors stay, all flagged false.
func TestThreadHumanEntriesWithoutCurrentMember(t *testing.T) {
	byID := map[int64]*uiOverviewThreadHuman{9: {AgentID: 9, Messages: 2}}
	for _, members := range [][]humanMemberRow{nil, {}} {
		got := threadHumanEntries([]int64{9}, byID, members)
		if len(got) != 1 || got[0].Member != false || got[0].Messages != 2 {
			t.Errorf("members %v: threads[].humans = %v, want one entry, member=false, messages=2", members, got)
		}
	}
	if got := threadHumanEntries(nil, map[int64]*uiOverviewThreadHuman{}, nil); len(got) != 0 {
		t.Errorf("without human author: threads[].humans = %v, want none", got)
	}
}

func TestHumanThreadEntriesFlagMember(t *testing.T) {
	counts := []humanThreadCount{{threadID: 10, count: 5, recent: 1}, {threadID: 11, count: 2}}
	// Another human takes part in thread 11: it says nothing about human 7.
	members := map[humanPair]struct{}{{agent: 7, thread: 10}: {}, {agent: 7, thread: 12}: {}, {agent: 8, thread: 11}: {}}

	got := humanThreadEntries(7, counts, members)

	want := []uiOverviewHumanThread{
		{ThreadID: 10, Messages: 5, Member: boolPtr(true)},
		{ThreadID: 11, Messages: 2, Member: boolPtr(false)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("humans[].threads =\n%v\nwant\n%v", got, want)
	}
}

// Participations unknown (a failed read): the entries carry no flag, so the lines stay
// drawn, as with an older server.
func TestHumanThreadEntriesWithoutMembersCarryNoFlag(t *testing.T) {
	got := humanThreadEntries(7, []humanThreadCount{{threadID: 11, count: 2}}, nil)
	want := []uiOverviewHumanThread{{ThreadID: 11, Messages: 2}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("humans[].threads = %v, want %v (no member flag)", got, want)
	}
}

func TestLoadHumanMembersUnknownWithoutDatabaseOrAgents(t *testing.T) {
	rt := &Router{}
	if got := rt.loadHumanMembers(context.Background(), []int64{7}); got != nil {
		t.Errorf("without a database: %v, want nil (unknown)", got)
	}
	if got := rt.loadHumanMembers(context.Background(), nil); got != nil {
		t.Errorf("without agents: %v, want nil (unknown)", got)
	}
}
