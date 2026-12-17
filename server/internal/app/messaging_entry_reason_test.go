package app

// Why a participant enters or leaves: the pure parts — the refusal an agent
// without a reason gets, and how the line names it (#943).

import (
	"errors"
	"strings"
	"testing"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

func TestEntryReasonIsRequiredFromAnAgentAndNeverFromAPerson(t *testing.T) {
	session := domain.Actor{Kind: domain.ActorSession}
	operator := domain.Actor{Kind: domain.ActorOperator}

	if _, err := validateEntryReason(session, "   ", "odea join 35"); err == nil {
		t.Fatal("a session without a reason was accepted")
	} else {
		var refusal *domain.Refusal
		if !errors.As(err, &refusal) || refusal.Code != apiv3.CodeReasonRequired {
			t.Fatalf("err = %v, want reason_required", err)
		}
		if !strings.Contains(refusal.WhatToDo, "odea join 35") {
			t.Fatalf("what_to_do = %q, want the command to run", refusal.WhatToDo)
		}
	}

	if reason, err := validateEntryReason(operator, "", "odea join 35"); err != nil || reason != "" {
		t.Fatalf("a person was asked for a reason: %q, %v", reason, err)
	}

	if reason, err := validateEntryReason(session, "  reading the picture  ", "odea join 35"); err != nil {
		t.Fatalf("a valid reason was refused: %v", err)
	} else if reason != "reading the picture" {
		t.Fatalf("reason = %q, want it trimmed", reason)
	}

	long := strings.Repeat("a", EntryReasonLimit+1)
	if _, err := validateEntryReason(session, long, "odea join 35"); err == nil {
		t.Fatal("a reason over the limit was accepted")
	} else {
		var refusal *domain.Refusal
		if !errors.As(err, &refusal) || refusal.Code != apiv3.CodeInvalidField {
			t.Fatalf("err = %v, want invalid_field", err)
		}
	}
}

func TestJoinEntryReasonRefusesAnUnauthenticatedCaller(t *testing.T) {
	if _, err := joinEntryReason(domain.Actor{}, 35, "reading"); err == nil {
		t.Fatal("an anonymous caller joined")
	}
}
