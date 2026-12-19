package contract

// What the connector's own log says of a turn, in a few words.

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// knownCauses: the failures the log names, the first that matches. A sign-in
// comes before all of them (SignInNeeded).
var knownCauses = []struct {
	name string
	re   *regexp.Regexp
}{
	// First: a launch wrapper's own failure (systemd-run cannot reach the
	// user manager) is not the tool's error — and its "Connection refused"
	// would otherwise match "network failure" below (#1069).
	{"systemd-run failure", regexp.MustCompile(`(?i)failed to connect to (?:the )?bus\b|\bsystemd-run\b`)},
	{"MCP server failure", regexp.MustCompile(`(?i)project mcp in|headershelper|\bmcp (?:server|config)`)},
	{"quota or rate limit", regexp.MustCompile(`(?i)rate[-_ ]?limit|quota|usage limit|hit your limit|weekly limit|` +
		`out of credits|insufficient credits|credit balance|too many requests|free-models-per-day|` +
		`\b(?:http|status|code|error) 429\b`)},
	{"time limit reached", regexp.MustCompile(`(?i)timed? ?out|timeoutexpired|deadline exceeded`)},
	{"network failure", regexp.MustCompile(`(?i)no such host|connection (?:refused|reset|closed)|network|\bECONN\w+|` +
		`\bENOTFOUND\b|\bEAI_AGAIN\b|fetch failed|unreachable|tls handshake|broken pipe|socket hang up`)},
	{"service unavailable", regexp.MustCompile(`(?i)overloaded|service unavailable|may be restarting|bad gateway|` +
		`internal server error|upstream|\b(?:http|status|code|error) 5\d\d\b`)},
	{"already running", regexp.MustCompile(`(?i)already running|is running in the background`)},
	{"unknown model", regexp.MustCompile(`(?i)unknown model|model not found`)},
	{"file or program not found", regexp.MustCompile(`(?i)no such file|file not found|executable file not found|filenotfounderror`)},
	{"permission denied", regexp.MustCompile(`(?i)permission denied|permissionerror|access is denied`)},
	{"process ended early", regexp.MustCompile(`(?i)engine exited|relay \S* ?exited|signal: \w+|session closed by (?:agora|odea)`)},
	{"empty turn", regexp.MustCompile(`(?i)empty turn`)},
	{"no result from the tool", regexp.MustCompile(`(?i)no json result|no finished step|no turn-end event|` +
		`no assistant reply|empty output`)},
}

var (
	exitRe = regexp.MustCompile(`(?i)\b(?:exit status|code) (\d{1,3})\b`)
	httpRe = regexp.MustCompile(`(?i)\bhttp (\d{3})\b`)
)

// JournalCause (pure): a tool's error in a few words for the log, its known
// cause and its codes. Odea shows the whole error with the turn or action.
func JournalCause(cause string) string {
	if strings.TrimSpace(cause) == "" {
		return "no error text"
	}
	name := "unrecognized error"
	if SignInNeeded(cause) {
		name = "sign-in needed"
	} else {
		for _, k := range knownCauses {
			if k.re.MatchString(cause) {
				name = k.name
				break
			}
		}
	}
	if m := exitRe.FindStringSubmatch(cause); m != nil {
		name += ", code " + m[1]
	}
	if m := httpRe.FindStringSubmatch(cause); m != nil {
		name += ", HTTP " + m[1]
	}
	return fmt.Sprintf("%s (error of %d characters, see Odea)", name, utf8.RuneCountInString(cause))
}

// JournalReply (pure): what the log says of an agent's reply, its length, and
// how long its turn took. `since`: when the turn started, RFC 3339 ("": unknown).
func JournalReply(text, since string, now time.Time) string {
	reply := "no text"
	if n := utf8.RuneCountInString(strings.TrimSpace(text)); n > 0 {
		reply = fmt.Sprintf("reply of %d characters", n)
	}
	if t, err := time.Parse(time.RFC3339Nano, since); err == nil && now.After(t) {
		reply += " in " + now.Sub(t).Round(time.Second).String()
	}
	return reply
}
