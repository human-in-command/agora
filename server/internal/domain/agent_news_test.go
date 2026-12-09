package domain

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestAgentNewsCatalogIsWellFormed(t *testing.T) {
	for i, n := range AgentNewsCatalog() {
		if n.ID != i+1 {
			t.Errorf("entry %d has ID %d: IDs must be 1, 2, 3… in order", i, n.ID)
		}
		if strings.TrimSpace(n.Line) == "" || strings.ContainsAny(n.Line, "\r\n") {
			t.Errorf("entry %d must be one non-empty line", n.ID)
		}
		if utf8.RuneCountInString(n.Line) > AgentNewsLineMax {
			t.Errorf("entry %d exceeds %d characters", n.ID, AgentNewsLineMax)
		}
	}
	if got, want := LatestAgentNewsID(), len(AgentNewsCatalog()); got != want {
		t.Errorf("LatestAgentNewsID = %d, want %d", got, want)
	}
}

func TestAgentNewsAfter(t *testing.T) {
	catalog := []AgentNews{{1, "a"}, {2, "b"}, {3, "c"}}
	for through, want := range map[int]int{0: 3, 1: 2, 3: 0, 9: 0} {
		got := AgentNewsAfter(catalog, through)
		if len(got) != want {
			t.Errorf("AgentNewsAfter(%d) = %v, want %d entries", through, got, want)
		}
		if want > 0 && got[0].ID != through+1 {
			t.Errorf("AgentNewsAfter(%d) must start at %d, got %v", through, through+1, got)
		}
	}
}

func TestWithAgentNewsKeepsTheConductReminder(t *testing.T) {
	conduct := []ConductReminder{{Rule: ConductRuleTooLong, Line: "long"}}
	got := WithAgentNews(conduct, []AgentNews{{1, "a"}, {2, "b"}})
	if len(got) != 3 || got[0] != conduct[0] || got[1] != (ConductReminder{ConductRuleNews, "a"}) || got[2].Line != "b" {
		t.Fatalf("unexpected reminders: %+v", got)
	}
	if got := WithAgentNews(nil, nil); got == nil || len(got) != 0 {
		t.Fatalf("no reminder and no news must give an empty list, got %#v", got)
	}
}

func TestWelcomeSheetShowsNewsOnlyWhenPending(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	d := WelcomeData{Access: "command"}
	if text := RenderWelcomeSheet(d, now); strings.Contains(text, "What's new") {
		t.Errorf("nothing pending must show no section:\n%s", text)
	}
	d.News = []string{"first change"}
	if text := RenderWelcomeSheet(d, now); !strings.Contains(text, "What's new since your session started:\n  - first change\n") {
		t.Errorf("missing section:\n%s", text)
	}
}
