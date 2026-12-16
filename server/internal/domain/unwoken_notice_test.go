package domain

import (
	"strings"
	"testing"
)

func TestUnwokenNotice(t *testing.T) {
	if got := UnwokenNotice(nil); got != "" {
		t.Fatalf("no sleeper, no notice: %q", got)
	}
	s := SleepingSession{AgentName: "dev", MachineName: "host", Code: "abcde"}
	if got := UnwokenNotice([]SleepingSession{s}); !strings.HasPrefix(got, "Not woken (hibernated): dev@host#abcde. To wake one:") {
		t.Fatalf("notice = %q", got)
	}
	if got := UnwokenNotice([]SleepingSession{s, s, s, s, s}); !strings.Contains(got, "and 2 others.") {
		t.Fatalf("long list not cut: %q", got)
	}
}
