package domain

import (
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
