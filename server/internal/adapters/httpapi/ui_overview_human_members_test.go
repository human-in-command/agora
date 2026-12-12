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
	byID := map[int64]map[string]any{
		7: {"agent_id": int64(7), "handle": "stays@agora", "messages": 3, "recent": 1, "series": []int{1, 2}},
		9: {"agent_id": int64(9), "handle": "left@agora", "messages": 2, "recent": 0, "series": []int{2, 0}},
	}
	members := []humanMemberRow{{agentID: 7, handle: "stays@agora"}, {agentID: 12, handle: "mute@agora"}}

	got := threadHumanEntries([]int64{9, 7}, byID, members)

	want := []map[string]any{
		{"agent_id": int64(9), "handle": "left@agora", "messages": 2, "recent": 0, "series": []int{2, 0}, "member": false},
		{"agent_id": int64(7), "handle": "stays@agora", "messages": 3, "recent": 1, "series": []int{1, 2}, "member": true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("threads[].humans =\n%v\nwant\n%v", got, want)
	}
}

// Nobody takes part in the thread any more: the authors stay, all flagged false.
func TestThreadHumanEntriesWithoutCurrentMember(t *testing.T) {
	byID := map[int64]map[string]any{9: {"agent_id": int64(9), "messages": 2}}
	for _, members := range [][]humanMemberRow{nil, {}} {
		got := threadHumanEntries([]int64{9}, byID, members)
		if len(got) != 1 || got[0]["member"] != false || got[0]["messages"] != 2 {
			t.Errorf("members %v: threads[].humans = %v, want one entry, member=false, messages=2", members, got)
		}
	}
	if got := threadHumanEntries(nil, map[int64]map[string]any{}, nil); len(got) != 0 {
		t.Errorf("without human author: threads[].humans = %v, want none", got)
	}
}

func TestHumanThreadEntriesFlagMember(t *testing.T) {
	counts := []humanThreadCount{{threadID: 10, count: 5, recent: 1}, {threadID: 11, count: 2}}
	// Another human takes part in thread 11: it says nothing about human 7.
	members := map[humanPair]struct{}{{agent: 7, thread: 10}: {}, {agent: 7, thread: 12}: {}, {agent: 8, thread: 11}: {}}

	got := humanThreadEntries(7, counts, members)

	want := []map[string]any{
		{"thread_id": int64(10), "messages": 5, "member": true},
		{"thread_id": int64(11), "messages": 2, "member": false},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("humans[].threads =\n%v\nwant\n%v", got, want)
	}
}

// Participations unknown (a failed read): the entries carry no flag, so the lines stay
// drawn, as with an older server.
func TestHumanThreadEntriesWithoutMembersCarryNoFlag(t *testing.T) {
	got := humanThreadEntries(7, []humanThreadCount{{threadID: 11, count: 2}}, nil)
	want := []map[string]any{{"thread_id": int64(11), "messages": 2}}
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
