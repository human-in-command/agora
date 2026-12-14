package domain

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"agora/shared/apiv3"
)

// CodeJournalRefused is the API v3 refusal code returned (HTTP 422) when a
// session exceeds the configured consecutive-message journal refusal threshold.
const CodeJournalRefused apiv3.RefusalCode = "journal_refused"

// Conduct rule names and priority order (highest priority first).
const (
	ConductRuleQuestionTooThin = "question_too_thin"
	ConductRuleOpenQuestion    = "open_question"
	ConductRuleTooLong         = "too_long"
	ConductRuleJournal         = "journal"
	ConductRuleBurst           = "burst"
	ConductRuleGoalStale       = "goal_stale"
)

// Conduct bounds matching the canonical server conduct rules.
const (
	ConductAckMaxChars         = 400
	ConductAckMaxLines         = 4
	ConductQuestionMinChars    = 80
	ConductJournalHeartbeatGap = 8 * time.Minute
	DefaultJournalThreshold    = 3
	DefaultJournalRefuseAt     = 0
	DefaultLongOverChars       = 1500
	DefaultBurstWindowSec      = 60
	ReactionExcerptMax         = 80
	ReactionBreadcrumbMaxLen   = 200
	ReactionNoReplyFooter      = `No reply expected — end your turn with "Done.".`
)

var conductPriority = map[string]int{
	ConductRuleQuestionTooThin: 0,
	ConductRuleOpenQuestion:    1,
	ConductRuleTooLong:         2,
	ConductRuleJournal:         3,
	ConductRuleBurst:           4,
	ConductRuleGoalStale:       5,
}

// ConductConfig holds write-time conduct thresholds. A zero value disables the
// corresponding rule (except JournalThreshold < 2 which also disables journal
// reminders).
type ConductConfig struct {
	JournalThreshold int
	JournalRefuseAt  int
	LongOver         int
	BurstWindowSec   int
}

// DefaultConductConfig returns the standard write-time conduct thresholds.
func DefaultConductConfig() ConductConfig {
	return ConductConfig{
		JournalThreshold: DefaultJournalThreshold,
		JournalRefuseAt:  DefaultJournalRefuseAt,
		LongOver:         DefaultLongOverChars,
		BurstWindowSec:   DefaultBurstWindowSec,
	}
}

// ConductReminder represents a single write-time reminder returned alongside a
// newly posted message.
type ConductReminder struct {
	Rule string `json:"rule"`
	Line string `json:"line"`
}

// ConductAuthor identifies the (agent, session) pair that authored a message.
type ConductAuthor struct {
	AgentID   *int64
	SessionID *int64
}

// ConductRecentMessage is a lightweight projection of a recent thread message
// used to evaluate journal and burst rules without coupling domain logic to SQL.
type ConductRecentMessage struct {
	ID            int64
	Kind          string
	AuthorAgent   *int64
	AuthorSession *int64
	Content       string
	Event         string
	Options       []byte
	ForHuman      bool
	CreatedAt     time.Time
}

func sameConductAuthor(a, b ConductAuthor) bool {
	return sameOptionalInt64(a.AgentID, b.AgentID) && sameOptionalInt64(a.SessionID, b.SessionID)
}

func sameOptionalInt64(a, b *int64) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func authorOfRecent(m ConductRecentMessage) ConductAuthor {
	return ConductAuthor{
		AgentID:   m.AuthorAgent,
		SessionID: m.AuthorSession,
	}
}

// IsSpeechMessage reports whether a message counts as a real conversational
// turn (plain message, request, or review feedback) rather than a system trace.
func IsSpeechMessage(m ConductRecentMessage) bool {
	if m.Kind == MessageKindMessage || m.Kind == MessageKindRequest {
		return true
	}
	return m.Event == "work_feedback"
}

// IsQuestionMessage reports whether a stored message is a question addressed
// to a human (structured options or explicitly targeting a human).
func IsQuestionMessage(m ConductRecentMessage) bool {
	return m.Kind == MessageKindRequest && (len(m.Options) > 0 || m.ForHuman)
}

// IsShortAck reports whether a message matches the short initial
// acknowledgement shape (<= ConductAckMaxChars runes and <= 4 non-empty lines).
func IsShortAck(m ConductRecentMessage) bool {
	if m.Kind != "" && m.Kind != MessageKindMessage {
		return false
	}
	text := strings.TrimSpace(m.Content)
	if text == "" || utf8.RuneCountInString(text) > ConductAckMaxChars {
		return false
	}
	nonEmpty := 0
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) != "" {
			nonEmpty++
		}
	}
	return nonEmpty <= ConductAckMaxLines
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
				"%d messages in a row without an answer: Agora is a channel, not a diary. "+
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
				"Update it with `agora goal %d \"<stable deliverable or scope>\"`, or confirm it still holds with `agora goal %d --confirm`.",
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

var (
	reCodeFence  = regexp.MustCompile("```[^\\n]*")
	reHeading    = regexp.MustCompile(`^\s*#{1,6}\s+`)
	reQuote      = regexp.MustCompile(`^\s*>\s?`)
	reBullet     = regexp.MustCompile(`^\s*(?:[-*+]|\d+[.)])\s+`)
	reLink       = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	reInlineCode = regexp.MustCompile("`([^`]*)`")
	reBoldStar   = regexp.MustCompile(`\*\*(\S(?:.*?\S)?)\*\*`)
	reBoldUnder  = regexp.MustCompile(`__(\S(?:.*?\S)?)__`)
	reItalic     = regexp.MustCompile(`(^|[^\w*])[*_](\S(?:.*?\S)?)[*_]`)
)

// ReadableText strips common Markdown syntax and collapses whitespace for
// single-line notification excerpts.
func ReadableText(content string) string {
	raw := strings.ReplaceAll(strings.ReplaceAll(content, "\r\n", "\n"), "\r", "\n")
	raw = reCodeFence.ReplaceAllString(raw, "")
	type lineEntry struct {
		text   string
		bullet bool
	}
	var lines []lineEntry
	for _, line := range strings.Split(raw, "\n") {
		bullet := reBullet.MatchString(line)
		cleaned := reHeading.ReplaceAllString(line, "")
		cleaned = reQuote.ReplaceAllString(cleaned, "")
		cleaned = reBullet.ReplaceAllString(cleaned, "")
		cleaned = strings.TrimSpace(cleaned)
		if cleaned != "" {
			lines = append(lines, lineEntry{text: cleaned, bullet: bullet})
		}
	}
	parts := make([]string, 0, len(lines))
	for i, item := range lines {
		if i > 0 && item.bullet {
			parts = append(parts, "· "+item.text)
		} else {
			parts = append(parts, item.text)
		}
	}
	s := strings.Join(parts, " ")
	s = reLink.ReplaceAllString(s, "$1")
	s = reInlineCode.ReplaceAllString(s, "$1")
	s = reBoldStar.ReplaceAllString(s, "$1")
	s = reBoldUnder.ReplaceAllString(s, "$1")
	s = reItalic.ReplaceAllString(s, "$1$2")
	s = strings.ReplaceAll(strings.ReplaceAll(s, "**", ""), "`", "")
	return strings.Join(strings.Fields(s), " ")
}

// ReactionExcerpt returns a readable excerpt of content bounded to limit runes
// (ellipsis included), breaking on word boundaries when possible.
func ReactionExcerpt(content string, limit int) string {
	if limit <= 0 {
		limit = ReactionExcerptMax
	}
	text := ReadableText(content)
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	if limit <= 1 {
		return "…"
	}
	head := string(runes[:limit-1])
	if strings.Contains(head, " ") && runes[limit-1] != ' ' {
		if idx := strings.LastIndex(head, " "); idx > 0 {
			head = head[:idx]
		}
	}
	head = strings.TrimRight(head, " ,;:—–-")
	return head + "…"
}

// ReactionNotificationLine formats the reaction breadcrumb line with the
// message excerpt and mandatory no-reply footer, keeping the total length
// within ReactionBreadcrumbMaxLen runes.
func ReactionNotificationLine(who, emoji string, messageID int64, content string) string {
	compose := func(ex string) string {
		quoted := ""
		if ex != "" {
			quoted = fmt.Sprintf(" %q", ex)
		}
		return fmt.Sprintf("%s reacted %s to your message %d%s\n%s", who, emoji, messageID, quoted, ReactionNoReplyFooter)
	}

	ex := ReactionExcerpt(content, ReactionExcerptMax)
	line := compose(ex)
	if utf8.RuneCountInString(line) > ReactionBreadcrumbMaxLen && ex != "" {
		overflow := utf8.RuneCountInString(line) - ReactionBreadcrumbMaxLen
		place := utf8.RuneCountInString(ex) - overflow
		if place > 1 {
			line = compose(ReactionExcerpt(ex, place))
		} else {
			line = compose("")
		}
	}
	if utf8.RuneCountInString(line) > ReactionBreadcrumbMaxLen {
		footerRunes := utf8.RuneCountInString(ReactionNoReplyFooter)
		maxHead := ReactionBreadcrumbMaxLen - footerRunes - 2
		if maxHead < 1 {
			maxHead = 1
		}
		headRunes := []rune(line)
		if len(headRunes) > maxHead {
			headRunes = headRunes[:maxHead]
		}
		line = string(headRunes) + "…\n" + ReactionNoReplyFooter
	}
	return line
}

// SessionIgnoredField records a field that was accepted with a warning/override
// during POST /api/v3/sessions (for example, an already-taken role).
type SessionIgnoredField struct {
	Field     string         `json:"field"`
	Announced string         `json:"announced,omitempty"`
	Applied   string         `json:"applied,omitempty"`
	HeldBy    map[string]any `json:"held_by,omitempty"`
	Why       string         `json:"why"`
}

// RecipientStatus represents the real-time reachability state of a message
// recipient returned on POST /messages and POST /requests.
type RecipientStatus struct {
	AgentID           int64      `json:"-"`
	Handle            string     `json:"handle"`
	SessionCode       *string    `json:"session_code"`
	State             string     `json:"state"`
	Live              bool       `json:"live"`
	Line              string     `json:"line"`
	SessionsOpen      int        `json:"sessions_open"`
	SessionsListening int        `json:"sessions_listening"`
	LastSeenAt        *time.Time `json:"last_seen_at"`
}

// OpenHumanQuestion summarizes an open question addressed to a human in a
// thread for the 409 question_already_open pre-flight refusal.
type OpenHumanQuestion struct {
	ID           int64     `json:"id"`
	AuthorHandle string    `json:"author"`
	Summary      string    `json:"summary"`
	Excerpt      string    `json:"excerpt"`
	CreatedAt    time.Time `json:"created_at"`
}

var reSlugInvalid = regexp.MustCompile(`[^a-z0-9-]+`)
var reSlugMultiDash = regexp.MustCompile(`-{2,}`)

func namingSlug(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = reSlugInvalid.ReplaceAllString(s, "-")
	s = reSlugMultiDash.ReplaceAllString(s, "-")
	return strings.Trim(s, "-")
}

// NormalizeRepositorySlug normalizes a repository name (lowercase, '_' -> '-').
func NormalizeRepositorySlug(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.ReplaceAll(s, "_", "-")
	if s == "" {
		return "none"
	}
	return s
}

// DerivedAgentName derives the canonical `<repo>-<tool>` name for a tool agent,
// bounded to 63 characters while keeping the tool suffix intact.
func DerivedAgentName(agentType, repo string) string {
	tool := strings.ToLower(strings.TrimSpace(agentType))
	if tool == "claude-code" {
		tool = "claude"
	}
	toolSlug := namingSlug(tool)
	if toolSlug == "" {
		toolSlug = "agent"
	}
	maxBase := 63 - len(toolSlug) - 1
	if maxBase < 0 {
		maxBase = 0
	}
	base := namingSlug(NormalizeRepositorySlug(repo))
	if len(base) > maxBase {
		base = strings.TrimRight(base[:maxBase], "-")
	}
	if base == "" {
		return toolSlug
	}
	return base + "-" + toolSlug
}

// NormalizeRoleKey normalizes a session role for case- and accent-insensitive
// uniqueness comparisons among an agent's open sessions.
func NormalizeRoleKey(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	decomposed := norm.NFKD.String(trimmed)
	var b strings.Builder
	b.Grow(len(decomposed))
	for _, r := range decomposed {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}
