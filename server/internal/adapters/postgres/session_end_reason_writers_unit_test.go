package postgres

import (
	"context"
	"strings"
	"testing"
	"time"

	"odea/shared/apiv3"
)

func TestFormatSessionRemovedMessage(t *testing.T) {
	t.Parallel()
	for _, reason := range apiv3.WrittenSessionEndReasons() {
		line, ev := formatSessionRemovedMessage("dev@box#abc", reason, "lead@box#def", true)
		if got, ok := ev["end_reason"]; !ok || got != string(reason) {
			t.Fatalf("event_data end_reason = %v (present=%v), want %q", got, ok, reason)
		}
		if _, hasOldReason := ev["reason"]; hasOldReason {
			t.Fatalf("event_data must not keep free-text reason: %v", ev)
		}
		if strings.Contains(line, "(") || strings.Contains(line, string(reason)) {
			t.Fatalf("stored text %q must not contain raw code %q or parentheses", line, reason)
		}
		if !strings.Contains(line, "creator role passes to lead@box#def") || !strings.Contains(line, "held the mandate, which is lifted") {
			t.Fatalf("missing creator/mandate clauses in %q", line)
		}
	}
}

func TestSessionEndReasonWriteValidation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	sessRepo := &SessionRepo{}
	machRepo := &MachineRepo{}

	for _, bad := range []apiv3.SessionEndReason{"", apiv3.SessionEndDetached, apiv3.SessionEndRestarted, "banana"} {
		if _, err := sessRepo.CloseSession(ctx, 1, bad, now); err == nil {
			t.Fatalf("CloseSession(%q) succeeded, want error", bad)
		}
		if err := sessRepo.ReplaceHibernatedEndReason(ctx, 1, bad); err == nil {
			t.Fatalf("ReplaceHibernatedEndReason(%q) succeeded, want error", bad)
		}
		if _, err := machRepo.EndMachineSessions(ctx, 1, bad, now); err == nil {
			t.Fatalf("EndMachineSessions(%q) succeeded, want error", bad)
		}
	}
}
