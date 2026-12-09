package httpapi

import (
	"testing"

	"agora/server/internal/domain"
)

func forYouItem(id int, tags ...string) map[string]any {
	if tags == nil {
		tags = []string{}
	}
	return map[string]any{"id": id, "context_tags": tags}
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
	filterForYouByContext(all, domain.ContextModeAll)
	if got := forYouIDs(all["questions"]); len(got) != 4 || all["badge"] != 6 {
		t.Fatalf("no filter: questions %v badge %v, want 4 questions and badge 6", got, all["badge"])
	}

	work := build()
	filterForYouByContext(work, domain.ContextModeWork)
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

func TestFilterSilentThreadsByContext(t *testing.T) {
	t.Parallel()
	thread := func(id int, tags []string, sessions ...map[string]any) map[string]any {
		if sessions == nil {
			sessions = []map[string]any{}
		}
		return map[string]any{"id": id, "context_tags": tags, "sessions": sessions}
	}
	build := func() []map[string]any {
		return []map[string]any{
			thread(1, []string{"personal"}, forYouItem(11, "personal")),
			thread(2, []string{"personal", "work"}, forYouItem(21, "personal"), forYouItem(22, "work")),
			thread(3, []string{}, forYouItem(31, "personal")),
			thread(4, []string{"work"}, forYouItem(41)),
		}
	}
	kept, total := filterSilentThreadsByContext(build(), domain.ContextModeAll)
	if len(kept) != 4 || total != 5 {
		t.Fatalf("no filter: %d threads, %d sessions; want 4 and 5", len(kept), total)
	}
	kept, total = filterSilentThreadsByContext(build(), domain.ContextModeWork)
	if got := forYouIDs(kept); len(got) != 2 || got[0] != 2 || got[1] != 4 {
		t.Errorf("work: threads %v, want [2 4] (personal thread gone, untagged thread with only a personal session gone)", got)
	}
	if total != 2 {
		t.Errorf("work: %d sessions, want 2", total)
	}
	if got := forYouIDs(kept[0]["sessions"]); len(got) != 1 || got[0] != 22 {
		t.Errorf("work: thread 2 sessions %v, want [22]", got)
	}
}
