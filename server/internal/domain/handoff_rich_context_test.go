package domain

import (
	"strings"
	"testing"
)

func TestNormalHandoffIncludesOriginalContext(t *testing.T) {
	got := BuildSuccessorInstruction(HandoffInstructionInput{
		Requester: "operator", OldSession: "agent", OriginalRole: "Lead", OriginalBrief: "Preserve the architecture.",
		Threads: []HandoffThreadInventory{{ID: 12, Subject: "Task"}},
	})
	for _, part := range []string{"## Original role (verbatim)", "Lead", "Preserve the architecture."} {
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
	if !strings.Contains(withNote, "Handoff note:") {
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
