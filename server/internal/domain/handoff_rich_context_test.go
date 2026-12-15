package domain

import (
	"fmt"
	"strings"
	"testing"
)

func TestBuildRecentMessagesBlockKeepsHumanTextComplete(t *testing.T) {
	text := strings.Repeat("human context ", 400)
	threads := []HandoffThreadInventory{{ID: 73, Subject: "Review"}}
	got := strings.Join(BuildRecentMessagesBlock(threads, map[int64][]HandoffRecentMessage{
		73: {{ID: 900, Author: "operator", Text: text, IsHuman: true}},
	}, false), "\n")
	if !strings.Contains(got, strings.TrimSpace(text)) || strings.Contains(got, "truncated: `odea read") {
		t.Fatalf("human message was truncated from recent context")
	}
}

func TestBuildRecentMessagesBlockKeepsAgentTextComplete(t *testing.T) {
	text := strings.Repeat("agent context ", 400)
	threads := []HandoffThreadInventory{{ID: 74, Subject: "Build"}}
	got := strings.Join(BuildRecentMessagesBlock(threads, map[int64][]HandoffRecentMessage{
		74: {{ID: 901, Author: "worker", Text: text, IsHuman: false}},
	}, false), "\n")
	if !strings.Contains(got, strings.TrimSpace(text)) || strings.Contains(got, "truncated: `odea read") {
		t.Fatalf("agent message was truncated from recent context")
	}
}

func TestBuildRecentMessagesBlockIncludesAllThreads(t *testing.T) {
	var threads []HandoffThreadInventory
	recent := make(map[int64][]HandoffRecentMessage)
	for i := 1; i <= 20; i++ {
		id := int64(100 + i)
		threads = append(threads, HandoffThreadInventory{ID: id, Subject: "Thread"})
		recent[id] = []HandoffRecentMessage{{ID: int64(1000 + i), Author: "a", Text: "hello"}}
	}
	got := strings.Join(BuildRecentMessagesBlock(threads, recent, false), "\n")
	for i := 1; i <= 20; i++ {
		id := int64(100 + i)
		if !strings.Contains(got, fmt.Sprintf("### Thread #%d", id)) {
			t.Fatalf("thread #%d missing from recent messages block", id)
		}
	}
	if strings.Contains(got, "and following:") {
		t.Fatalf("recent messages block truncated thread list")
	}
}

func TestBuildThreadInventoryIncludesAllThreadsAndLongGoal(t *testing.T) {
	longGoal := strings.Repeat("goal ", 200)
	var threads []HandoffThreadInventory
	for i := 1; i <= 20; i++ {
		id := int64(200 + i)
		th := HandoffThreadInventory{ID: id, Subject: "Thread", ActivityLabel: "now"}
		if i == 1 {
			th.Goal = longGoal
		}
		threads = append(threads, th)
	}
	got := strings.Join(BuildThreadInventoryBlock(threads, 0), "\n")
	if !strings.Contains(got, strings.TrimSpace(longGoal)) {
		t.Fatalf("long goal was truncated in inventory")
	}
	if strings.Contains(got, "more threads taken over") {
		t.Fatalf("inventory truncated thread list")
	}
	for i := 1; i <= 20; i++ {
		id := int64(200 + i)
		if !strings.Contains(got, fmt.Sprintf("#%d", id)) {
			t.Fatalf("thread #%d missing from inventory", id)
		}
	}
}

func TestBuildThreadDecisionsBlockOrdersChronologically(t *testing.T) {
	got := strings.Join(BuildThreadDecisionsBlock(map[int64][]HandoffDecision{
		20: {
			{MessageID: 3, Kind: "decision", Text: "First", SaidByHuman: true},
			{MessageID: 0, Kind: "mandate", Text: "Manual", TimeLabel: "07/12 10:00"},
			{MessageID: 8, Kind: "mandate", Text: "Second"},
		},
	}), "\n")
	firstIdx := strings.Index(got, "First")
	manualIdx := strings.Index(got, "Manual")
	secondIdx := strings.Index(got, "Second")
	if firstIdx < 0 || manualIdx < 0 || secondIdx < 0 || firstIdx > manualIdx || manualIdx > secondIdx {
		t.Fatalf("decisions not preserved in caller order: %s", got)
	}
	if strings.Contains(got, "[#0") {
		t.Fatalf("zero message ID rendered as #0: %s", got)
	}
	if !strings.Contains(got, "[07/12 10:00]") {
		t.Fatalf("zero message ID decision missing time-only reference: %s", got)
	}
	if !strings.Contains(got, "[said by human]") {
		t.Fatalf("human decision missing [said by human] marker: %s", got)
	}
}

func TestNormalHandoffIncludesOriginalContextAndDecisions(t *testing.T) {
	got := BuildSuccessorInstruction(HandoffInstructionInput{
		Requester: "operator", OldSession: "agent", OriginalRole: "Lead", OriginalBrief: "Preserve the architecture.",
		Threads:   []HandoffThreadInventory{{ID: 12, Subject: "Task"}},
		Decisions: map[int64][]HandoffDecision{12: {{MessageID: 4, Kind: "mandate", Text: "Keep APIs stable"}}},
	})
	for _, part := range []string{"## Original role (verbatim)", "Lead", "Preserve the architecture.", "Keep APIs stable"} {
		if !strings.Contains(got, part) {
			t.Fatalf("normal handoff instruction missing %q", part)
		}
	}
}

func TestNormalHandoffWithNoteOmitsOriginalBrief(t *testing.T) {
	threads := []HandoffThreadInventory{{ID: 12, Subject: "Task"}}

	// Normal handoff with a note: the note supersedes the lineage brief, which leaves
	// entirely (heading and text).
	withNote := BuildSuccessorInstruction(HandoffInstructionInput{
		Requester: "operator", OldSession: "agent", OriginalRole: "Lead", OriginalBrief: "Preserve the architecture.",
		HandoffNote: "## My role and posture\nDev.\n## In progress — active workstreams\nTests.",
		Threads:     threads,
	})
	if strings.Contains(withNote, "## Original brief (verbatim)") || strings.Contains(withNote, "Preserve the architecture.") {
		t.Fatalf("normal handoff with a note must not inject the lineage brief:\n%s", withNote)
	}
	if strings.Index(withNote, "Handoff note:") < 0 {
		t.Fatalf("normal handoff with a note must carry the note:\n%s", withNote)
	}

	// Normal handoff without a note: the lineage brief stays as the only context.
	withoutNote := BuildSuccessorInstruction(HandoffInstructionInput{
		Requester: "operator", OldSession: "agent", OriginalRole: "Lead", OriginalBrief: "Preserve the architecture.",
		Threads: threads,
	})
	if !strings.Contains(withoutNote, "## Original brief (verbatim)") || !strings.Contains(withoutNote, "Preserve the architecture.") {
		t.Fatalf("normal handoff without a note must keep the lineage brief:\n%s", withoutNote)
	}

	// Emergency relaunch: the lineage brief stays prominent, note or not.
	emergency := BuildSuccessorInstruction(HandoffInstructionInput{
		Requester: "Odea", OldSession: "agent", OriginalRole: "Lead", OriginalBrief: "Deliver the failover fix.",
		HandoffNote: "## My role and posture\nDev.", EmergencyCause: UnavailableCauseSuspended,
		Threads: threads,
	})
	if !strings.Contains(emergency, "## Original brief (verbatim)") || !strings.Contains(emergency, "Deliver the failover fix.") {
		t.Fatalf("emergency relaunch must keep the lineage brief:\n%s", emergency)
	}
}

func TestHandoffRequestBreadcrumbContainsDetailedChecklist(t *testing.T) {
	for _, line := range []string{HandoffLineRequest("operator", 5), HandoffAutoLineRequest(200000, 180000, 5), HandoffHibernateLineRequest(5)} {
		for _, part := range []string{"durable human instructions", "active workstreams with exact references (thread, document, deliverable, PR or branch)", "running watchers and tasks to re-attach", "delegated sessions and workspaces", "open discussions with established facts and pending approvals", "exact next action", "Do not abbreviate", "odea help handoff-note", "min"} {
			if !strings.Contains(line, part) {
				t.Fatalf("handoff request line missing %q", part)
			}
		}
		if len([]rune(line)) > HandoffBreadcrumbMax {
			t.Fatalf("request line has %d runes; limit %d", len([]rune(line)), HandoffBreadcrumbMax)
		}
	}
}

func TestPinnedAndActiveDocsFullTitleDateAndCommands(t *testing.T) {
	longTitle := strings.TrimSpace(strings.Repeat("A very long document title that used to be cut ", 3))
	threads := []HandoffThreadInventory{{
		ID: 42, Subject: "Review", ActivityLabel: "now",
		PinnedDocs: []HandoffDocSummary{
			{ID: 7, Kind: "doc", Title: longTitle, Version: 2, DateLabel: "13/12 20:28"},
			{ID: 9, Kind: "deck", Title: "Deck title", DateLabel: "12/12 09:05"},
		},
		ActiveDocs: []HandoffDocSummary{
			{ID: 8, Kind: "note", Title: longTitle, DateLabel: "11/12 08:00"},
		},
	}}
	got := BuildSuccessorInstruction(HandoffInstructionInput{
		Requester: "op", OldSession: "agent", HandoffNote: "note",
		Threads: threads,
	})
	for _, want := range []string{
		"`odea document 42 7`",
		"`odea doc 42 9`",
		", v2, 13/12 20:28",
		`"Deck title", 12/12 09:05`,
		`(11/12 08:00)`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("successor instruction missing %q\n--- full ---\n%s", want, got)
		}
	}
	if strings.Count(got, longTitle) < 2 {
		t.Fatalf("long title truncated or missing (found %d times)", strings.Count(got, longTitle))
	}
	if strings.Contains(got, "odea deck read") {
		t.Fatalf("legacy deck read alias still rendered")
	}
}
