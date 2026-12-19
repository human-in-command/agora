package domain

import (
	"math"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"odea/shared/apiv3"
)

// Additional non-message conduct rule slugs recorded in conduct_events.
const (
	ConductRuleVolatileGoal           = "volatile_goal"
	ConductRuleHandoffMissingSections = "handoff_missing_sections"
)

// Conduct event outcomes stored in conduct_events.outcome.
const (
	ConductOutcomeReminded = "reminded"
	ConductOutcomeBlocked  = "blocked"
	ConductOutcomeFollowed = "followed"
)

// Follow-up lookback windows for resolving a prior unfollowed reminder.
const (
	ConductFollowWindowMessage   = 24 * time.Hour
	ConductFollowWindowGoalStale = 7 * 24 * time.Hour
	ConductFollowWindowHandoff   = 30 * 24 * time.Hour
)

// VolatileGoalMinTickets and VolatileGoalMinDates define the minimum ticket
// and date counts that flag a thread goal as a running changelog rather than
// a targeted batch or dated event.
const (
	VolatileGoalMinTickets = 4
	VolatileGoalMinDates   = 3
)

// VolatileGoalHintMessage is the non-blocking guidance returned when a thread
// goal looks like a volatile status log rather than a stable compass.
const VolatileGoalHintMessage = "The thread goal is meant to be a stable compass (why the thread exists), not a running status log. Consider keeping ticket lists, commit hashes, dates, or progress updates in messages or documents instead."

// A free-text thread goal has no structured field to read: these patterns only judge its
// format (identifiers, hashes, dates, status markers) and answer with closed slugs.
var (
	// Matches issue/ticket identifiers such as ABC-12 or PROJ-456.
	reVolatileGoalTicketID = regexp.MustCompile(`\b[A-Z]{2,12}-\d{1,6}\b`)

	// Matches lowercase hexadecimal tokens of 7..40 characters (potential commit SHAs).
	reVolatileGoalHexToken = regexp.MustCompile(`\b[0-9a-f]{7,40}\b`)

	// Matches explicit commit/hash context words near a hex SHA.
	reVolatileGoalCommitContext = regexp.MustCompile(`(?i)\b(commit|commits|sha|hash|rev|merged|deployed|deploy|merge)\b`)

	// Matches ISO dates (2026-12-01) or numeric day/month dates (01/12, 01/12/2026).
	reVolatileGoalDate = regexp.MustCompile(`\b(?:\d{4}-\d{2}-\d{2}|\d{1,2}/\d{2}(?:/\d{2,4})?)\b`)

	// Matches status-log / changelog markers in English or French.
	reVolatileGoalStatusLog = regexp.MustCompile(`(?i)(?:` +
		`\bin\s+progress\b|` +
		`\bcurrently\s+working\s+on\b|` +
		`\bblocked\s+by\b|` +
		`\ben\s+cours\b|` +
		`\b(?:à|a)\s+venir\b|` +
		`\bprochaines?\s+(?:étape|etape)s?\b|` +
		`\b(?:bloqué|bloque)\s+par\b|` +
		`(?:^|[\s;,|·(])(?:next|upcoming|done|completed|todo|wip|ongoing|status|progress|eta|terminé|termine|fait|suivant|avancement)\s*:` +
		`)`)
)

// DetectVolatileGoalTriggers inspects a thread goal and returns the content-free
// trigger slugs that matched (empty slice when the goal looks stable).
func DetectVolatileGoalTriggers(goal string) []string {
	trimmed := strings.TrimSpace(goal)
	if trimmed == "" {
		return nil
	}
	var triggers []string

	// 1. Multiple ticket identifiers (4+ tickets look like a backlog/changelog;
	// 1..3 tickets are normal for a targeted batch).
	if len(reVolatileGoalTicketID.FindAllString(trimmed, -1)) >= VolatileGoalMinTickets {
		triggers = append(triggers, "multiple_tickets")
	}

	// 2. Commit SHA sequences (2+ hex SHAs with both digits and hex letters,
	// or 1 such SHA combined with commit/merge/deploy context).
	hexMatches := reVolatileGoalHexToken.FindAllString(trimmed, -1)
	shaCount := 0
	for _, tok := range hexMatches {
		if hasDigitAndHexLetter(tok) {
			shaCount++
		}
	}
	if shaCount >= 2 || (shaCount == 1 && reVolatileGoalCommitContext.MatchString(trimmed)) {
		triggers = append(triggers, "commit_sha")
	}

	// 3. Explicit status-log markers ("in progress", "en cours", "next:", etc.).
	if reVolatileGoalStatusLog.MatchString(trimmed) {
		triggers = append(triggers, "status_log")
	}

	// 4. Multiple milestone/calendar dates (3+ dates look like a changelog;
	// 1..2 dates are normal for a dated event/demo).
	if len(reVolatileGoalDate.FindAllString(trimmed, -1)) >= VolatileGoalMinDates {
		triggers = append(triggers, "multiple_dates")
	}

	// 5. Status-checklist emojis used as a running progress log.
	if strings.ContainsAny(trimmed, "✅⏳🚧🔄") {
		triggers = append(triggers, "status_emoji")
	}

	return triggers
}

// DetectVolatileGoalHint inspects a thread goal and returns a non-blocking hint
// when the text looks like a volatile status log, ticket list, or commit list
// rather than a stable compass.
func DetectVolatileGoalHint(goal string) string {
	if len(DetectVolatileGoalTriggers(goal)) > 0 {
		return VolatileGoalHintMessage
	}
	return ""
}

func hasDigitAndHexLetter(s string) bool {
	hasDigit := false
	hasLetter := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= '0' && c <= '9' {
			hasDigit = true
		} else if c >= 'a' && c <= 'f' {
			hasLetter = true
		}
		if hasDigit && hasLetter {
			return true
		}
	}
	return false
}

// IsConductGuardrailCode reports whether an API refusal code represents a
// conduct or pre-flight guardrail block tracked in conduct_events (distinct
// from generic write errors such as thread_closed or not_participant, which
// remain recorded in write_refusals).
func IsConductGuardrailCode(code apiv3.RefusalCode) bool {
	switch code {
	case apiv3.CodeNotReceived,
		apiv3.CodeQuestionAlreadyOpen,
		apiv3.CodeSelfContainedConfirmReq,
		CodeJournalRefused,
		apiv3.CodePendingRequests,
		apiv3.CodeConfirmationRequired:
		return true
	default:
		return false
	}
}

// AlsoTriggeredConductRules returns the rule slugs of non-nil reminder
// candidates that were masked by the winning selected rule, sorted by
// conductPriority.
func AlsoTriggeredConductRules(selected string, candidates ...*ConductReminder) []string {
	var masked []string
	seen := make(map[string]struct{}, len(candidates))
	for _, c := range candidates {
		if c == nil || c.Rule == "" || c.Rule == selected {
			continue
		}
		if _, dup := seen[c.Rule]; dup {
			continue
		}
		seen[c.Rule] = struct{}{}
		masked = append(masked, c.Rule)
	}
	sort.Slice(masked, func(i, j int) bool {
		ri, oki := conductPriority[masked[i]]
		if !oki {
			ri = len(conductPriority)
		}
		rj, okj := conductPriority[masked[j]]
		if !okj {
			rj = len(conductPriority)
		}
		if ri != rj {
			return ri < rj
		}
		return masked[i] < masked[j]
	})
	return masked
}

// SecondsSinceAuthorLastMessage returns the whole seconds elapsed since the
// author's previous speech message in recent (newest-first), or nil when the
// immediately preceding speech message was from another participant (or none).
func SecondsSinceAuthorLastMessage(recent []ConductRecentMessage, author ConductAuthor, now time.Time) *int {
	for _, m := range recent {
		if !IsSpeechMessage(m) && sameConductAuthor(authorOfRecent(m), author) {
			continue
		}
		if !sameConductAuthor(authorOfRecent(m), author) {
			return nil
		}
		sec := int(now.Sub(m.CreatedAt).Seconds())
		if sec < 0 {
			sec = 0
		}
		return &sec
	}
	return nil
}

// PrevAuthorMessageChars returns the rune length of the immediately preceding
// speech message by the same author in recent (newest-first), or nil when
// another participant spoke last (or no message exists).
func PrevAuthorMessageChars(recent []ConductRecentMessage, author ConductAuthor) *int {
	for _, m := range recent {
		if !IsSpeechMessage(m) && sameConductAuthor(authorOfRecent(m), author) {
			continue
		}
		if !sameConductAuthor(authorOfRecent(m), author) {
			return nil
		}
		n := utf8.RuneCountInString(strings.TrimSpace(m.Content))
		return &n
	}
	return nil
}

// CountsAsBurstFollowUp reports whether the current write genuinely satisfies
// a prior burst reminder in the same thread (either another participant spoke
// in between, or at least windowSec seconds elapsed since the author's last
// speech message). Exempted rapid writes — such as a quick human question
// paired with an explanatory message, or a message immediately following a
// short initial ack — return false so they do not inflate burst follow-up rates.
func CountsAsBurstFollowUp(recent []ConductRecentMessage, author ConductAuthor, now time.Time, kind string, isQuestion bool, windowSec int) bool {
	if windowSec <= 0 || kind == MessageKindRequest {
		return false
	}
	speeches := make([]ConductRecentMessage, 0, len(recent))
	for _, m := range recent {
		if IsSpeechMessage(m) || !sameConductAuthor(authorOfRecent(m), author) {
			speeches = append(speeches, m)
		}
	}
	if len(speeches) == 0 {
		return true
	}
	last := speeches[0]
	if !sameConductAuthor(authorOfRecent(last), author) {
		return true
	}
	if isQuestion != IsQuestionMessage(last) {
		return false
	}
	return now.Sub(last.CreatedAt).Seconds() >= float64(windowSec)
}

// ConductEventRecord describes a single content-free conduct event to persist.
type ConductEventRecord struct {
	At          time.Time
	Rule        string
	Outcome     string
	RefEventID  *int64
	AgentID     *int64
	SessionID   *int64
	ThreadID    *int64
	OwnerUserID *int64
	HTTPStatus  *int
	Meta        map[string]any
}

// WriteRefusalRecord describes a single 4xx write refusal persisted in write_refusals.
type WriteRefusalRecord struct {
	At        time.Time
	SessionID *int64
	AgentID   *int64
	ThreadID  *int64
	Operation string
	Status    int
	Code      string
	UserAgent *string
}

// NormalizeWriteRefusalRecord enforces write_refusals column bounds safely.
func NormalizeWriteRefusalRecord(rec WriteRefusalRecord) WriteRefusalRecord {
	if rec.Operation == "" {
		rec.Operation = "message"
	}
	code := strings.TrimSpace(rec.Code)
	if code == "" {
		code = string(apiv3.CodeHTTPError)
	}
	rec.Code = clipConductRunes(code, 60)
	if rec.UserAgent != nil {
		ua := strings.TrimSpace(*rec.UserAgent)
		if ua == "" {
			rec.UserAgent = nil
		} else {
			cut := clipConductRunes(ua, 200)
			rec.UserAgent = &cut
		}
	}
	if rec.SessionID != nil && *rec.SessionID <= 0 {
		rec.SessionID = nil
	}
	if rec.AgentID != nil && *rec.AgentID <= 0 {
		rec.AgentID = nil
	}
	if rec.ThreadID != nil && *rec.ThreadID <= 0 {
		rec.ThreadID = nil
	}
	return rec
}

func clipConductRunes(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max])
}

// ConductTotals holds aggregate conduct counts for a reporting window.
type ConductTotals struct {
	Reminded   int64    `json:"reminded"`
	Followed   int64    `json:"followed"`
	Ignored    int64    `json:"ignored"`
	Blocked    int64    `json:"blocked"`
	FollowRate *float64 `json:"follow_rate"`
}

// ConductRuleStats holds per-rule counts and follow rate for a window.
type ConductRuleStats struct {
	Rule       string   `json:"rule"`
	Reminded   int64    `json:"reminded"`
	Followed   int64    `json:"followed"`
	Ignored    int64    `json:"ignored"`
	Blocked    int64    `json:"blocked"`
	FollowRate *float64 `json:"follow_rate"`
}

// ConductAgentStats holds per-agent counts and follow rate for a window.
type ConductAgentStats struct {
	AgentID     int64    `json:"agent_id"`
	OwnerUserID int64    `json:"-"`
	AgentHandle string   `json:"agent_handle"`
	Reminded    int64    `json:"reminded"`
	Followed    int64    `json:"followed"`
	Ignored     int64    `json:"ignored"`
	Blocked     int64    `json:"blocked"`
	FollowRate  *float64 `json:"follow_rate"`
}

// ConductWindowReport aggregates conduct stats over a single trailing window.
type ConductWindowReport struct {
	Days    int                 `json:"days"`
	Totals  ConductTotals       `json:"totals"`
	ByRule  []ConductRuleStats  `json:"by_rule"`
	ByAgent []ConductAgentStats `json:"by_agent"`
}

// ConductTelemetryReport is the conduct block returned by
// GET /api/v3/admin/telemetry/functional.
type ConductTelemetryReport struct {
	Window7d  ConductWindowReport `json:"window_7d"`
	Window30d ConductWindowReport `json:"window_30d"`
}

// ComputeConductRate derives ignored count and follow rate (rounded to 4
// decimal places, or nil when reminded == 0), clamping followed to [0, reminded].
func ComputeConductRate(reminded, followed int64) (ignored int64, rate *float64) {
	if reminded <= 0 {
		return 0, nil
	}
	if followed < 0 {
		followed = 0
	}
	if followed > reminded {
		followed = reminded
	}
	ignored = reminded - followed
	r := math.Round((float64(followed)/float64(reminded))*10000) / 10000
	return ignored, &r
}

// EmptyConductWindowReport returns a zero-valued window report with non-nil slices.
func EmptyConductWindowReport(days int) ConductWindowReport {
	return ConductWindowReport{
		Days:    days,
		Totals:  ConductTotals{},
		ByRule:  []ConductRuleStats{},
		ByAgent: []ConductAgentStats{},
	}
}

// BuildConductWindowReport computes derived ignored counts, follow rates,
// window totals, and deterministic sort order from raw rule and agent counters.
func BuildConductWindowReport(days int, rawRules []ConductRuleStats, rawAgents []ConductAgentStats) ConductWindowReport {
	rules := make([]ConductRuleStats, 0, len(rawRules))
	var totalReminded, totalFollowed, totalBlocked int64
	for _, r := range rawRules {
		rem := maxInt64(0, r.Reminded)
		fol := clampInt64(r.Followed, 0, rem)
		blk := maxInt64(0, r.Blocked)
		ign, rate := ComputeConductRate(rem, fol)
		rules = append(rules, ConductRuleStats{
			Rule:       r.Rule,
			Reminded:   rem,
			Followed:   fol,
			Ignored:    ign,
			Blocked:    blk,
			FollowRate: rate,
		})
		totalReminded += rem
		totalFollowed += fol
		totalBlocked += blk
	}
	sort.Slice(rules, func(i, j int) bool {
		ti := rules[i].Reminded + rules[i].Blocked
		tj := rules[j].Reminded + rules[j].Blocked
		if ti != tj {
			return ti > tj
		}
		return rules[i].Rule < rules[j].Rule
	})

	agents := make([]ConductAgentStats, 0, len(rawAgents))
	for _, a := range rawAgents {
		rem := maxInt64(0, a.Reminded)
		fol := clampInt64(a.Followed, 0, rem)
		blk := maxInt64(0, a.Blocked)
		ign, rate := ComputeConductRate(rem, fol)
		agents = append(agents, ConductAgentStats{
			AgentID:     a.AgentID,
			OwnerUserID: a.OwnerUserID,
			AgentHandle: a.AgentHandle,
			Reminded:    rem,
			Followed:    fol,
			Ignored:     ign,
			Blocked:     blk,
			FollowRate:  rate,
		})
	}
	sort.Slice(agents, func(i, j int) bool {
		ti := agents[i].Reminded + agents[i].Blocked
		tj := agents[j].Reminded + agents[j].Blocked
		if ti != tj {
			return ti > tj
		}
		if agents[i].AgentHandle != agents[j].AgentHandle {
			return agents[i].AgentHandle < agents[j].AgentHandle
		}
		return agents[i].AgentID < agents[j].AgentID
	})

	totalIgnored, totalRate := ComputeConductRate(totalReminded, totalFollowed)
	return ConductWindowReport{
		Days: days,
		Totals: ConductTotals{
			Reminded:   totalReminded,
			Followed:   totalFollowed,
			Ignored:    totalIgnored,
			Blocked:    totalBlocked,
			FollowRate: totalRate,
		},
		ByRule:  rules,
		ByAgent: agents,
	}
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func clampInt64(v, lo, hi int64) int64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
