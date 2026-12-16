package domain

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

var conductPriority = map[string]int{
	ConductRuleQuestionTooThin: 0,
	ConductRuleOpenQuestion:    1,
	ConductRuleTooLong:         2,
	ConductRuleJournal:         3,
	ConductRuleBurst:           4,
	ConductRuleGoalStale:       5,
}

// JournalRunMessages computes the effective consecutive message run length for
// an author writing a new message into a thread at timestamp now.
//
// recent must be ordered newest-first (descending ID). System lines from the
// same author are ignored, gaps of at least ConductJournalHeartbeatGap (8 min)
// break the monologue run (so periodic signs of life are exempted), a single
// initial short acknowledgement followed by the real answer is exempted, and
// all human question cards in a batch (--additional, standalone or paired with
// an explanatory message) are exempted.
func JournalRunMessages(recent []ConductRecentMessage, author ConductAuthor, now time.Time, limit int, isQuestion bool) int {
	speeches := make([]ConductRecentMessage, 0, len(recent))
	for _, m := range recent {
		if IsSpeechMessage(m) || !sameConductAuthor(authorOfRecent(m), author) {
			speeches = append(speeches, m)
		}
	}

	reversedSuffix := make([]ConductRecentMessage, 0, len(speeches))
	nextTime := now
	for _, m := range speeches {
		if !sameConductAuthor(authorOfRecent(m), author) {
			break
		}
		if !nextTime.IsZero() && !m.CreatedAt.IsZero() && nextTime.Sub(m.CreatedAt) >= ConductJournalHeartbeatGap {
			break
		}
		reversedSuffix = append(reversedSuffix, m)
		nextTime = m.CreatedAt
	}

	continuation := make([]ConductRecentMessage, len(reversedSuffix))
	for i := range reversedSuffix {
		continuation[i] = reversedSuffix[len(reversedSuffix)-1-i]
	}

	n := len(continuation) + 1
	startSeen := len(reversedSuffix) < len(speeches) || (limit <= 0 || len(recent) < limit)
	ackInitial := 0
	if n >= 2 && startSeen && len(continuation) > 0 && IsShortAck(continuation[0]) {
		ackInitial = 1
	}

	questionCount := 0
	for _, m := range continuation {
		if IsQuestionMessage(m) {
			questionCount++
		}
	}
	if isQuestion {
		questionCount++
	}
	nonQuestionCount := n - questionCount
	if nonQuestionCount <= 0 {
		// Pure batch of human question cards (--additional): counts as one turn.
		return 1
	}

	run := nonQuestionCount - ackInitial
	if run < 1 {
		return 1
	}
	return run
}

// SecondsForBurst computes the elapsed seconds since the author's previous
// speech message in the thread, or nil when the write is not a burst (the write
// is a request/question card, another participant spoke in between, the
// previous message was the sole initial short acknowledgement, or the write
// pairs an explanatory message with a question).
// recent must be ordered newest-first.
func SecondsForBurst(recent []ConductRecentMessage, author ConductAuthor, now time.Time, kind string, isQuestion bool) *float64 {
	if kind == MessageKindRequest {
		return nil
	}
	speeches := make([]ConductRecentMessage, 0, len(recent))
	for _, m := range recent {
		if IsSpeechMessage(m) || !sameConductAuthor(authorOfRecent(m), author) {
			speeches = append(speeches, m)
		}
	}
	if len(speeches) == 0 {
		return nil
	}
	last := speeches[0]
	if !sameConductAuthor(authorOfRecent(last), author) {
		return nil
	}
	if isQuestion != IsQuestionMessage(last) {
		return nil
	}
	isFirst := len(speeches) < 2 || !sameConductAuthor(authorOfRecent(speeches[1]), author)
	if isFirst && IsShortAck(last) {
		return nil
	}
	since := now.Sub(last.CreatedAt).Seconds()
	return &since
}

// JournalReminder returns a journal conduct reminder when run reaches threshold.
func JournalReminder(run, threshold int) *ConductReminder {
	if threshold > 0 && run >= threshold {
		return &ConductReminder{
			Rule: ConductRuleJournal,
			Line: fmt.Sprintf(
				"%d messages in a row without an answer: Odea is a channel, not a diary. "+
					"Wait for an answer; the report of an operation goes to the changelog or the ticket.",
				run,
			),
		}
	}
	return nil
}

// JournalRefused reports whether the run length hits the refusal threshold.
func JournalRefused(run, refuseAt int) bool {
	return refuseAt > 0 && run >= refuseAt
}

// LongReminder returns a brevity reminder when a plain message exceeds longOver
// runes without a one-line summary. Requests (such as human question cards,
// whose opening line already serves as the hook) are excluded.
func LongReminder(kind string, length int, hasSummary bool, longOver int) *ConductReminder {
	if kind == MessageKindRequest {
		return nil
	}
	if longOver > 0 && length > longOver && !hasSummary {
		return &ConductReminder{
			Rule: ConductRuleTooLong,
			Line: fmt.Sprintf(
				"%d characters without a summary line (beyond %d): add a one-line `summary` — "+
					"the human reads the summary first, and the full message in one click.",
				length, longOver,
			),
		}
	}
	return nil
}

// BurstReminder returns a burst reminder when the same author posted within
// windowSec seconds.
func BurstReminder(secondsSinceLast *float64, windowSec int) *ConductReminder {
	if windowSec > 0 && secondsSinceLast != nil && *secondsSinceLast >= 0 && *secondsSinceLast < float64(windowSec) {
		return &ConductReminder{
			Rule: ConductRuleBurst,
			Line: fmt.Sprintf(
				"already a message of yours in this thread %d s ago: "+
					"a message thought through before being sent, group rather than chain.",
				int(*secondsSinceLast),
			),
		}
	}
	return nil
}

// GoalOldReminder reminds participants to review an aging thread goal.
func GoalOldReminder(threadID int64, stale bool, goalDate string) *ConductReminder {
	if !stale {
		return nil
	}
	when := ""
	if strings.TrimSpace(goalDate) != "" {
		when = fmt.Sprintf(" (last reviewed %s)", strings.TrimSpace(goalDate))
	}
	return &ConductReminder{
		Rule: ConductRuleGoalStale,
		Line: fmt.Sprintf(
			"the goal of thread %d%s has not been reviewed for a while: has the thread's scope changed? "+
				"Update it with `odea goal %d \"<stable deliverable or scope>\"`, or confirm it still holds with `odea goal %d --confirm`.",
			threadID, when, threadID, threadID,
		),
	}
}

// PoorQuestionReminder returns a reminder when an agent addresses a question
// to a human without enough self-contained context or options.
func PoorQuestionReminder(humanHandle string, options []string, content string, openQuestion bool) *ConductReminder {
	trimmed := strings.TrimSpace(content)
	charLen := utf8.RuneCountInString(trimmed)
	isOpen := openQuestion && len(options) == 0
	if len(options) > 0 && charLen >= ConductQuestionMinChars {
		return nil
	}
	if isOpen && charLen >= ConductQuestionMinChars {
		return &ConductReminder{
			Rule: ConductRuleOpenQuestion,
			Line: fmt.Sprintf(
				"open question to %s, without options: fine when you have no real choice to offer; "+
					"otherwise, give short options with their impact.",
				humanHandle,
			),
		}
	}
	var missing []string
	if len(options) == 0 && !isOpen {
		missing = append(missing, "no `request.options` (one to six possible answers, the impact of each in one line, and `request.recommended`)")
	}
	if charLen < ConductQuestionMinChars {
		missing = append(missing, fmt.Sprintf("a `content` of %d characters (at least %d needed: the problem and what it changes)", charLen, ConductQuestionMinChars))
	}
	return &ConductReminder{
		Rule: ConductRuleQuestionTooThin,
		Line: fmt.Sprintf(
			"question to %s too thin: %s. A message does not notify them, a question does: it must stand on its own.",
			humanHandle, strings.Join(missing, "; "),
		),
	}
}

// SelectConductReminder returns at most one reminder, choosing the highest
// priority candidate.
func SelectConductReminder(candidates ...*ConductReminder) []ConductReminder {
	var best *ConductReminder
	bestRank := len(conductPriority) + 1
	for _, c := range candidates {
		if c == nil {
			continue
		}
		rank, ok := conductPriority[c.Rule]
		if !ok {
			rank = len(conductPriority)
		}
		if best == nil || rank < bestRank {
			best = c
			bestRank = rank
		}
	}
	if best == nil {
		return []ConductReminder{}
	}
	return []ConductReminder{*best}
}

// IsSilentSystemEvent reports whether a system message event + event_data pair
// belongs to the non-delivered system trace set (kept in thread history, never
// pushed to connector inboxes).
func IsSilentSystemEvent(event string, eventData []byte) bool {
	if event == "" {
		return false
	}
	if event == "waiting_turn" {
		return true
	}
	var data map[string]any
	if len(eventData) > 0 {
		_ = json.Unmarshal(eventData, &data)
	}
	hasAny := func(keys ...string) bool {
		if len(data) == 0 {
			return false
		}
		for _, k := range keys {
			if v, ok := data[k]; ok && v != nil {
				return true
			}
		}
		return false
	}
	switch event {
	case "renamed":
		return hasAny("session", "access", "acces")
	case "document":
		return hasAny("files", "fichiers", "archive_doc", "pin_doc", "epingle_doc", "version")
	case "block_status":
		return hasAny("block", "bloc", "block_id")
	case "block_remark":
		return hasAny("block", "bloc", "block_id")
	case "document_remark":
		return hasAny("document", "document_id")
	case "effort":
		return hasAny("session")
	case "end_warned":
		return hasAny("session")
	case "goal":
		if c, ok := data["confirmed"].(bool); ok && c {
			return true
		}
		if c, ok := data["reconfirme"].(bool); ok && c {
			return true
		}
		return false
	case "invited":
		if hasAny("successor", "handoff", "handoff_id", "successor_session_id", "releve", "provider", "provider_label", "provider_libelle") {
			return true
		}
		if by, _ := data["by"].(string); by == "handoff" || by == "credit_exhausted" {
			return true
		}
		return false
	default:
		return false
	}
}
