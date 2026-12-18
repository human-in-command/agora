package domain

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// NoAgentCloseAfter: how long an open thread may have no live agent before it
// closes by itself.
const NoAgentCloseAfter = 24 * time.Hour

// Thread close reasons and events written by the server on its own.
const (
	ThreadClosedReasonCold    = "cold"
	ThreadClosedReasonNoAgent = "no_agent"

	ThreadEventClosedCold    = "closed_cold"
	ThreadEventClosedNoAgent = "closed_no_agent"
)

// IsAutoCloseEvent reports whether event is the system line of an automatic
// close: it is the one system line allowed on a thread that is already closed.
func IsAutoCloseEvent(event string) bool {
	return event == ThreadEventClosedCold || event == ThreadEventClosedNoAgent
}

// NonAgentTypes: the agent types that are not coding agents with sessions of
// their own: people, guests and the application interface. They never count as
// an agent present in a thread.
func NonAgentTypes() []string {
	return []string{"human", "humain", "guest", "invite", "application"}
}

// SessionPresence: one agent session that took part in a thread.
type SessionPresence struct {
	// Live: the session is not ended, or sleeps (a hibernated hand-off waits
	// for its wake-up). A sleeping agent counts as present.
	Live    bool
	EndedAt *time.Time
}

// ThreadPresenceFacts: what the no-agent close rule reads of an open thread.
// A scheduled wake-up is deliberately absent: it never keeps a thread open.
type ThreadPresenceFacts struct {
	// Sessions: the sessions of non-human agents that took part in the thread
	// (authors of messages, participants).
	Sessions []SessionPresence
	// HumanRequestPending: a request or card waits for a human's answer.
	HumanRequestPending bool
	// AnnouncementUntaken: an announcement nobody has taken.
	AnnouncementUntaken bool
	// LastHumanMessageAt: the last message a person wrote in the thread.
	LastHumanMessageAt *time.Time
}

// ShouldCloseForNoAgent decides the automatic close of an open thread whose
// agents are all gone. It closes only when an agent took part, no agent
// session is live or asleep, the last session ended at least delay ago, nothing
// waits for a human, and no person wrote within delay. A thread that never had
// an agent is never closed by this rule.
func ShouldCloseForNoAgent(f ThreadPresenceFacts, now time.Time, delay time.Duration) bool {
	if len(f.Sessions) == 0 || f.HumanRequestPending || f.AnnouncementUntaken {
		return false
	}
	if f.LastHumanMessageAt != nil && now.Sub(*f.LastHumanMessageAt) < delay {
		return false
	}
	var lastEnd time.Time
	for _, s := range f.Sessions {
		if s.Live || s.EndedAt == nil {
			return false
		}
		if s.EndedAt.After(lastEnd) {
			lastEnd = *s.EndedAt
		}
	}
	return now.Sub(lastEnd) >= delay
}

// CancelledWakeup: a wake-up ended by the automatic close.
type CancelledWakeup struct {
	Number int
	Body   string
}

// WakeupStart: the beginning of a wake-up's text, on one line, bounded.
func WakeupStart(body string) string {
	const limit = 60
	line := strings.TrimSpace(strings.SplitN(strings.TrimSpace(body), "\n", 2)[0])
	if utf8.RuneCountInString(line) <= limit {
		return line
	}
	return string([]rune(line)[:limit]) + "…"
}

// NoAgentCloseLine: the system line of the automatic close. Wake-ups that the
// close cancels are never dropped silently: the line gives their count, number
// and the start of their text.
func NoAgentCloseLine(cancelled []CancelledWakeup) string {
	const base = "Thread closed automatically: no active participant left."
	if len(cancelled) == 0 {
		return base
	}
	ordered := append([]CancelledWakeup(nil), cancelled...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].Number < ordered[j].Number })
	parts := make([]string, 0, len(ordered))
	for _, w := range ordered {
		parts = append(parts, fmt.Sprintf("#%d %q", w.Number, WakeupStart(w.Body)))
	}
	return fmt.Sprintf("%s %d wake-up(s) cancelled: %s.", base, len(cancelled), strings.Join(parts, ", "))
}
