package httpapi

import (
	"regexp"
	"strings"
)

const volatileGoalHintMessage = "The thread goal is meant to be a stable compass (why the thread exists), not a running status log. Consider keeping ticket lists, commit hashes, dates, or progress updates in messages or documents instead."

var (
	// Matches issue/ticket identifiers such as ABC-12 or PROJ-456.
	reGoalTicketID = regexp.MustCompile(`\b[A-Z]{2,12}-\d{1,6}\b`)

	// Matches lowercase hexadecimal tokens of 7..40 characters (potential commit SHAs).
	reGoalHexToken = regexp.MustCompile(`\b[0-9a-f]{7,40}\b`)

	// Matches explicit commit/hash context words near a hex SHA.
	reGoalCommitContext = regexp.MustCompile(`(?i)\b(commit|commits|sha|hash|rev|merged|deployed|deploy|merge)\b`)

	// Matches ISO dates (2026-12-01) or numeric day/month dates (01/12, 01/12/2026).
	reGoalDate = regexp.MustCompile(`\b(?:\d{4}-\d{2}-\d{2}|\d{1,2}/\d{2}(?:/\d{2,4})?)\b`)

	// Matches status-log / changelog markers in English or French.
	reGoalStatusLog = regexp.MustCompile(`(?i)(?:` +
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

// DetectVolatileGoalHint inspects a thread goal and returns a non-blocking hint
// when the text looks like a volatile status log, ticket list, or commit list
// rather than a stable compass. Returns an empty string for normal targeted or
// ongoing goals.
func DetectVolatileGoalHint(goal string) string {
	trimmed := strings.TrimSpace(goal)
	if trimmed == "" {
		return ""
	}

	// 1. Multiple ticket identifiers (e.g. "ABC-12, ABC-13").
	// A single ticket reference in a targeted goal is allowed.
	if len(reGoalTicketID.FindAllString(trimmed, -1)) >= 2 {
		return volatileGoalHintMessage
	}

	// 2. Commit SHA sequences (2+ hex SHAs with both digits and hex letters,
	// or 1 such SHA combined with commit/merge/deploy context).
	hexMatches := reGoalHexToken.FindAllString(trimmed, -1)
	shaCount := 0
	for _, tok := range hexMatches {
		if hasDigitAndHexLetter(tok) {
			shaCount++
		}
	}
	if shaCount >= 2 || (shaCount == 1 && reGoalCommitContext.MatchString(trimmed)) {
		return volatileGoalHintMessage
	}

	// 3. Explicit status-log markers ("in progress", "en cours", "next:", "done:", etc.).
	if reGoalStatusLog.MatchString(trimmed) {
		return volatileGoalHintMessage
	}

	// 4. Multiple milestone/calendar dates (e.g. "01/12 ... 15/12" or "2026-12-01 -> 2026-12-15").
	if len(reGoalDate.FindAllString(trimmed, -1)) >= 2 {
		return volatileGoalHintMessage
	}

	// 5. Status-checklist emojis used as a running progress log.
	if strings.ContainsAny(trimmed, "✅⏳🚧🔄") {
		return volatileGoalHintMessage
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
