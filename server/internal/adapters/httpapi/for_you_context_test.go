package httpapi

import (
	"testing"

	"odea/server/internal/domain"
)

func forYouItem(id int, spaces ...string) map[string]any {
	if spaces == nil {
		spaces = []string{}
	}
	return map[string]any{"id": id, "spaces": spaces}
}

func forYouIDs(items any) []int {
	list, _ := items.([]map[string]any)
	out := make([]int, 0, len(list))
	for _, it := range list {
		out = append(out, it["id"].(int))
	}
	return out
}

func TestFilterForYouByContext(t *testing.T) {
	t.Parallel()
	build := func() map[string]any {
		return map[string]any{
			"questions": []map[string]any{
				forYouItem(1, "work"), forYouItem(2, "personal"), forYouItem(3, "personal", "work"), forYouItem(4),
			},
			"decks":       []map[string]any{forYouItem(5, "personal")},
			"threads":     []map[string]any{forYouItem(6, "personal"), forYouItem(7, "work")},
			"new_logins":  []map[string]any{{"id": 8}},
			"badge":       6, // 4 questions + 1 deck + 1 new login
			"short_code":  false,
			"documents":   []map[string]any{},
			"permissions": []map[string]any{forYouItem(9, "work")},
		}
	}

	all := build()
	filterForYouByContext(all, domain.SpaceKeyAll)
	if got := forYouIDs(all["questions"]); len(got) != 4 || all["badge"] != 6 {
		t.Fatalf("no filter: questions %v badge %v, want 4 questions and badge 6", got, all["badge"])
	}

	work := build()
	filterForYouByContext(work, "work")
	if got := forYouIDs(work["questions"]); len(got) != 3 || got[0] != 1 || got[1] != 3 || got[2] != 4 {
		t.Errorf("work: questions %v, want [1 3 4]", got)
	}
	if got := forYouIDs(work["decks"]); len(got) != 0 {
		t.Errorf("work: decks %v, want none", got)
	}
	if got := forYouIDs(work["threads"]); len(got) != 1 || got[0] != 7 {
		t.Errorf("work: threads %v, want [7] (not a badge bucket)", got)
	}
	if got := forYouIDs(work["permissions"]); len(got) != 1 {
		t.Errorf("work: permissions %v, want [9]", got)
	}
	if nl, _ := work["new_logins"].([]map[string]any); len(nl) != 1 {
		t.Errorf("work: account alerts must stay, got %v", work["new_logins"])
	}
	// One personal question and one personal deck leave the badge; the hidden thread does not count.
	if work["badge"] != 4 {
		t.Errorf("work: badge %v, want 4", work["badge"])
	}
}

func TestFilterForYouByContextProjectAlerts(t *testing.T) {
	t.Parallel()
	work := []string{"work"}
	personal := []string{"personal"}
	both := []string{"personal", "work"}
	empty := []string{}
	allSpaces := true
	build := func() map[string]any {
		return map[string]any{
			"project_alerts": []forYouProjectAlertJSON{
				{ID: 1, Spaces: &work},
				{ID: 2, Spaces: &personal},
				{ID: 3, Spaces: &both},
				{ID: 4},
				{ID: 5, Spaces: &personal, AllSpaces: &allSpaces},
				{ID: 6, Spaces: &empty},
			},
			"badge": 6,
		}
	}
	ids := func(payload map[string]any) []int64 {
		list, ok := payload["project_alerts"].([]forYouProjectAlertJSON)
		if !ok {
			return nil
		}
		out := make([]int64, 0, len(list))
		for _, a := range list {
			out = append(out, a.ID)
		}
		return out
	}
	eq := func(got []int64, want ...int64) bool {
		if len(got) != len(want) {
			return false
		}
		for i := range want {
			if got[i] != want[i] {
				return false
			}
		}
		return true
	}

	all := build()
	filterForYouByContext(all, domain.SpaceKeyAll)
	if got := ids(all); !eq(got, 1, 2, 3, 4, 5, 6) || all["badge"] != 6 {
		t.Fatalf("no filter: project_alerts %v badge %v, want all 6 and badge 6", got, all["badge"])
	}

	workPayload := build()
	filterForYouByContext(workPayload, "work")
	if got := ids(workPayload); !eq(got, 1, 3, 4, 5, 6) {
		t.Errorf("work: project_alerts %v, want [1 3 4 5 6] (personal-only alert hidden)", got)
	}
	if workPayload["badge"] != 5 {
		t.Errorf("work: badge %v, want 5 (one hidden project alert)", workPayload["badge"])
	}

	personalPayload := build()
	filterForYouByContext(personalPayload, "personal")
	if got := ids(personalPayload); !eq(got, 2, 3, 4, 5, 6) {
		t.Errorf("personal: project_alerts %v, want [2 3 4 5 6] (work-only alert hidden)", got)
	}
	if personalPayload["badge"] != 5 {
		t.Errorf("personal: badge %v, want 5 (one hidden project alert)", personalPayload["badge"])
	}
}

func TestFilterSilentThreadsByContext(t *testing.T) {
	t.Parallel()
	spaced := func(keys ...string) forYouSpaces {
		var sp forYouSpaces
		sp.setSpaces(domain.SpaceSet{Keys: keys})
		return sp
	}
	session := func(id int64, keys ...string) silentSessionJSON {
		return silentSessionJSON{forYouSpaces: spaced(keys...), SessionID: id}
	}
	thread := func(id int64, keys []string, sessions ...silentSessionJSON) silentThreadJSON {
		if sessions == nil {
			sessions = []silentSessionJSON{}
		}
		return silentThreadJSON{forYouSpaces: spaced(keys...), Sessions: sessions, ThreadID: id}
	}
	build := func() []silentThreadJSON {
		return []silentThreadJSON{
			thread(1, []string{"personal"}, session(11, "personal")),
			thread(2, []string{"personal", "work"}, session(21, "personal"), session(22, "work")),
			thread(3, []string{}, session(31, "personal")),
			thread(4, []string{"work"}, session(41)),
		}
	}
	kept, total := filterSilentThreadsByContext(build(), domain.SpaceKeyAll)
	if len(kept) != 4 || total != 5 {
		t.Fatalf("no filter: %d threads, %d sessions; want 4 and 5", len(kept), total)
	}
	kept, total = filterSilentThreadsByContext(build(), "work")
	if len(kept) != 2 || kept[0].ThreadID != 2 || kept[1].ThreadID != 4 {
		t.Errorf("work: threads %+v, want [2 4] (personal thread gone, untagged thread with only a personal session gone)", kept)
	}
	if total != 2 {
		t.Errorf("work: %d sessions, want 2", total)
	}
	if got := kept[0].Sessions; len(got) != 1 || got[0].SessionID != 22 {
		t.Errorf("work: thread 2 sessions %v, want [22]", got)
	}
}
