package domain

import (
	"strings"
	"testing"
)

// A warm hibernation and its wake-up are automatic: no line of the thread or
// brief may name a person as the requester of either.
func TestWarmHibernateLabelsSayAutomatic(t *testing.T) {
	request := HandoffHibernateLineRequest(5)
	if !strings.Contains(request, "Automatic warm hibernation") || strings.Contains(request, "requested by") {
		t.Fatalf("hibernate request line must say the hibernation is automatic, got %q", request)
	}

	deposited := HandoffNoteDepositedContent("dev@host-a#abcde", true)
	if !strings.Contains(deposited, "automatic warm hibernation") || strings.Contains(deposited, "requested by") {
		t.Fatalf("hibernated note line must say the hibernation is automatic, got %q", deposited)
	}

	brief := BuildSuccessorInstruction(HandoffInstructionInput{
		Requester:   "owner@host-a",
		Automatic:   true,
		OldSession:  "dev@host-a#abcde",
		HandoffNote: "## My role\nDev.",
	})
	if !strings.Contains(brief, "Handoff brief from dev@host-a#abcde, after an automatic warm hibernation woken by a message") {
		t.Fatalf("automatic brief header missing, got:\n%s", brief)
	}
	if strings.Contains(brief, "requested by") || strings.Contains(brief, "owner@host-a") {
		t.Fatalf("automatic brief must not name a requester, got:\n%s", brief)
	}
}

// A brief that is not automatic keeps naming the requester of the handoff.
func TestHandoffBriefKeepsRequesterWhenNotAutomatic(t *testing.T) {
	brief := BuildSuccessorInstruction(HandoffInstructionInput{
		Requester:   "coord@host-a",
		OldSession:  "dev@host-a#abcde",
		HandoffNote: "## My role\nDev.",
	})
	if !strings.Contains(brief, "Handoff brief from dev@host-a#abcde, requested by coord@host-a:") {
		t.Fatalf("manual brief must keep its requester, got:\n%s", brief)
	}
}
