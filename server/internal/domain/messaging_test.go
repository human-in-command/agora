package domain

import (
	"errors"
	"strings"
	"testing"
	"time"

	"agora/shared/apiv3"
)

func TestValidateThreadSubject(t *testing.T) {
	got, err := ValidateThreadSubject("  Messaging slice  ")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "Messaging slice" {
		t.Fatalf("got %q, want %q", got, "Messaging slice")
	}

	if _, err := ValidateThreadSubject("ab"); err == nil || !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("short subject: err = %v, want ErrInvalidInput", err)
	}
	if _, err := ValidateThreadSubject(strings.Repeat("x", 201)); err == nil || !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("long subject: err = %v, want ErrInvalidInput", err)
	}
}

func TestValidateRequestTransition(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	pending := RequestStatus{ID: 1, MessageID: 10, AgentID: 2}
	inProgress := RequestStatus{ID: 1, MessageID: 10, AgentID: 2, StartedAt: &now}
	done := RequestStatus{ID: 1, MessageID: 10, AgentID: 2, StartedAt: &now, DoneAt: &now, Result: "ok"}

	eta := 15
	st, res, err := ValidateRequestTransition(pending, "in_progress", "", &eta)
	if err != nil || st != RequestStateInProgress || res != "" {
		t.Fatalf("pending -> in_progress: got (%q, %q, %v)", st, res, err)
	}

	st, res, err = ValidateRequestTransition(inProgress, "done", "  verified  ", nil)
	if err != nil || st != RequestStateDone || res != "verified" {
		t.Fatalf("in_progress -> done: got (%q, %q, %v)", st, res, err)
	}

	// Done without result must fail.
	if _, _, err := ValidateRequestTransition(inProgress, "done", "   ", nil); err == nil || !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("done without result: err = %v, want ErrInvalidInput", err)
	}

	// Transition from done must return CodeAlreadyDone.
	if _, _, err := ValidateRequestTransition(done, "in_progress", "", nil); err == nil || err.Code != apiv3.CodeAlreadyDone {
		t.Fatalf("done -> in_progress: err = %v, want CodeAlreadyDone", err)
	}

	// Invalid target state.
	if _, _, err := ValidateRequestTransition(pending, "cancelled", "", nil); err == nil || !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("invalid state: err = %v, want ErrInvalidInput", err)
	}

	// Non-positive ETA.
	zero := 0
	if _, _, err := ValidateRequestTransition(pending, "in_progress", "", &zero); err == nil || !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("zero eta: err = %v, want ErrInvalidInput", err)
	}
}

func TestValidateThreadCloseAndReopen(t *testing.T) {
	openThread := Thread{ID: 1, State: ThreadStateOpen}
	closedThread := Thread{ID: 1, State: ThreadStateClosed}
	archivedThread := Thread{ID: 1, State: ThreadStateArchived}

	// Pending requests without confirm -> 409 PreFlightRequired.
	if _, err := ValidateThreadClose(openThread, "Done", false, 2); err == nil || err.Code != apiv3.CodePendingRequests {
		t.Fatalf("pending without confirm: err = %v, want CodePendingRequests", err)
	}
	// Pending requests with confirm -> allowed.
	if got, err := ValidateThreadClose(openThread, "Done", true, 2); err != nil || got != "Done" {
		t.Fatalf("pending with confirm: got (%q, %v)", got, err)
	}
	// Already closed.
	if _, err := ValidateThreadClose(closedThread, "Done", true, 0); err == nil || err.Code != apiv3.CodeAlreadyClosed {
		t.Fatalf("already closed: err = %v, want CodeAlreadyClosed", err)
	}
	// Archived cannot close or reopen.
	if _, err := ValidateThreadClose(archivedThread, "Done", true, 0); err == nil || err.Code != apiv3.CodeThreadArchived {
		t.Fatalf("archived close: err = %v, want CodeThreadArchived", err)
	}
	if _, err := ValidateThreadReopen(archivedThread, "Again"); err == nil || err.Code != apiv3.CodeThreadArchived {
		t.Fatalf("archived reopen: err = %v, want CodeThreadArchived", err)
	}
	// Reopen open thread -> CodeAlreadyOpen.
	if _, err := ValidateThreadReopen(openThread, "Again"); err == nil || err.Code != apiv3.CodeAlreadyOpen {
		t.Fatalf("reopen open: err = %v, want CodeAlreadyOpen", err)
	}
	// Reopen closed thread -> ok.
	if got, err := ValidateThreadReopen(closedThread, "  Follow-up  "); err != nil || got != "Follow-up" {
		t.Fatalf("reopen closed: got (%q, %v)", got, err)
	}
}

func TestRefuseLostThreadTransition(t *testing.T) {
	cases := []struct {
		name       string
		current    string
		target     string
		wantCode   apiv3.RefusalCode
		wantStatus int
	}{
		// A close lost to a concurrent close or archive.
		{"close on closed", ThreadStateClosed, ThreadStateClosed, apiv3.CodeAlreadyClosed, 409},
		{"close on archived", ThreadStateArchived, ThreadStateClosed, apiv3.CodeThreadArchived, 409},
		// A reopen lost to a concurrent reopen or archive.
		{"reopen on open", ThreadStateOpen, ThreadStateOpen, apiv3.CodeAlreadyOpen, 409},
		{"reopen on archived", ThreadStateArchived, ThreadStateOpen, apiv3.CodeThreadArchived, 409},
		// Unknown targets still refuse instead of returning nil.
		{"unknown target", ThreadStateOpen, "merged", apiv3.CodeThreadClosed, 409},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ref := RefuseLostThreadTransition(tc.current, tc.target)
			if ref == nil {
				t.Fatalf("lost transition (%s -> %s): refusal is nil", tc.current, tc.target)
			}
			if ref.Code != tc.wantCode {
				t.Fatalf("lost transition (%s -> %s): code = %s, want %s", tc.current, tc.target, ref.Code, tc.wantCode)
			}
			if ref.Status != tc.wantStatus {
				t.Fatalf("lost transition (%s -> %s): status = %d, want %d", tc.current, tc.target, ref.Status, tc.wantStatus)
			}
		})
	}
}

func TestParseAgentTarget(t *testing.T) {
	target, err := ParseAgentTarget("bob@host-1#ab12c")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if target.AgentName != "bob" || target.MachineName != "host-1" || target.SessionCode != "ab12c" {
		t.Fatalf("unexpected target: %+v", target)
	}

	target2, err := ParseAgentTarget("alice@host-1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if target2.AgentName != "alice" || target2.MachineName != "host-1" || target2.SessionCode != "" {
		t.Fatalf("unexpected target2: %+v", target2)
	}

	target3, err := ParseAgentTarget("#ZX98Y")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if target3.SessionCode != "zx98y" {
		t.Fatalf("unexpected target3: %+v", target3)
	}

	if _, err := ParseAgentTarget("invalid-no-at"); err == nil || err.Code != apiv3.CodeUnreadableAddress {
		t.Fatalf("invalid address: err = %v, want CodeUnreadableAddress", err)
	}
}

func TestParseWakeupSchedule(t *testing.T) {
	now := time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC)

	first, interval, ends, err := ParseWakeupSchedule("30m", "", "", "", now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	wantFirst := now.Add(30 * time.Minute)
	if !first.Equal(wantFirst) || !ends.Equal(wantFirst) || interval != nil {
		t.Fatalf("got (%v, %v, %v), want (%v, nil, %v)", first, interval, ends, wantFirst, wantFirst)
	}

	first, interval, ends, err = ParseWakeupSchedule("1d", "", "2h", "3d", now)
	if err != nil {
		t.Fatalf("recurring error: %v", err)
	}
	if interval == nil || *interval != 7200 {
		t.Fatalf("interval = %v, want 7200", interval)
	}
	if !ends.Equal(now.Add(72 * time.Hour)) {
		t.Fatalf("ends = %v, want %v", ends, now.Add(72*time.Hour))
	}

	if _, _, _, err := ParseWakeupSchedule("", "", "", "", now); err == nil {
		t.Fatalf("missing schedule should fail")
	}
	if _, _, _, err := ParseWakeupSchedule("10m", "", "30s", "", now); err == nil {
		t.Fatalf("sub-minute interval should fail")
	}
	if _, _, _, err := ParseWakeupSchedule("10m", "", "5m", "", now); err == nil {
		t.Fatalf("recurring wakeup without until should fail")
	}
}

func TestTruncateRunes(t *testing.T) {
	// Multi-byte UTF-8 characters (em-dash, accented letters, emoji) must never be split.
	input := "éàü — 🚀🎉"
	if got := TruncateRunes(input, 6); got != "éàü — " {
		t.Fatalf("TruncateRunes(6) = %q, want %q", got, "éàü — ")
	}
	if got := TruncateRunes(input, 100); got != input {
		t.Fatalf("TruncateRunes(100) = %q, want %q", got, input)
	}
	if got := TruncateRunes(input, 0); got != "" {
		t.Fatalf("TruncateRunes(0) = %q, want empty", got)
	}
}

func TestParseAgentTargetSessionCodeSuffix(t *testing.T) {
	got, ref := ParseAgentTarget("worker@box#ab12c")
	if ref != nil || got.AgentName != "worker" || got.MachineName != "box" || got.SessionCode != "ab12c" {
		t.Fatalf("qualified target = %+v, ref=%v", got, ref)
	}
	got, ref = ParseAgentTarget("#AB12C")
	if ref != nil || got.SessionCode != "ab12c" || got.AgentName != "" {
		t.Fatalf("bare code target = %+v, ref=%v", got, ref)
	}
	for _, raw := range []string{"#4935", "worker@box#4935"} {
		_, ref := ParseAgentTarget(raw)
		if ref == nil || ref.Code != apiv3.CodeUnreadableAddress || !strings.Contains(ref.WhatToDo, "agora pulse") {
			t.Fatalf("ParseAgentTarget(%q) refusal = %+v", raw, ref)
		}
	}
}
