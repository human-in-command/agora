package contract

import (
	"regexp"
	"strings"
)

// TurnResult: how a turn the connector started for a session ended. Odea hears
// of the failures: the first turn of a spawn, and wake-ups that keep failing.
type TurnResult struct {
	Key   string // the session key
	First bool   // the first turn of a spawn
	Cause string // why it failed, as the tool said it; "": the turn succeeded
	// GaveUp: the connector will not start another turn for this session.
	GaveUp bool
}

// ReportsTurns: a tool that starts turns itself says how they end.
type ReportsTurns interface {
	OnTurn(fn func(TurnResult))
}

// TurnReporter: ReportsTurns, to embed in an adapter. Not wired (tests), it
// says nothing.
type TurnReporter struct {
	onTurn func(TurnResult)
}

// OnTurn: wired once, before the adapter starts anything.
func (t *TurnReporter) OnTurn(fn func(TurnResult)) { t.onTurn = fn }

// TurnFailed: for a first turn, returns once Odea has been told — the session
// is about to leave its threads.
func (t *TurnReporter) TurnFailed(key string, first bool, cause string) {
	t.failed(TurnResult{Key: key, First: first, Cause: cause})
}

// TurnGaveUp: TurnFailed, without another attempt to come. Returns once Odea
// has been told.
func (t *TurnReporter) TurnGaveUp(key string, first bool, cause string) {
	t.failed(TurnResult{Key: key, First: first, Cause: cause, GaveUp: true})
}

// GaveUpOnModelGone: the provider withdrew the model — report the give-up
// (TurnGaveUp) and return true, so the caller drops the batch and never
// retries (after a restart the unacked ids come back once). False for any
// other cause: the caller keeps its own handling.
func (t *TurnReporter) GaveUpOnModelGone(key string, first bool, cause string) bool {
	if !ModelGone(cause) {
		return false
	}
	t.TurnGaveUp(key, first, cause)
	return true
}

func (t *TurnReporter) failed(r TurnResult) {
	if strings.TrimSpace(r.Cause) == "" {
		r.Cause = "unknown error"
	}
	if t.onTurn != nil && r.Key != "" {
		t.onTurn(r)
	}
}

// TurnSucceeded: the failures of this session are over.
func (t *TurnReporter) TurnSucceeded(key string) {
	if t.onTurn != nil && key != "" {
		t.onTurn(TurnResult{Key: key})
	}
}

// ModelGone lives in failure_kind.go (anchored on "model", so a 404 on a
// file or a page is never read as a missing model).

// signInRe: the words of a tool whose sign-in is missing or expired.
var signInRe = regexp.MustCompile(`(?i)authentication required|authentication_error|not (?:logged|signed) in|` +
	`(?:logged|signed) out|not authenticated|unauthenticated|unauthori[sz]ed|\bhttp 401\b|please (?:log|sign) ?in|` +
	`(?:login|sign[- ]?in) required|login reached its time limit|/login\b|` +
	`(?:session|login|token|credentials?) (?:has |have |is |are )?expired|invalid (?:api key|x-api-key|credentials)`)

// SignInNeeded (pure): does this error say that the tool must be signed in again?
func SignInNeeded(cause string) bool { return signInRe.MatchString(cause) }

var (
	ansiRe = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
	// hiddenRes: what never leaves the machine in a cause. A secret given by name,
	// any word with a slash (path, link), an address, and any long word with a
	// digit (token, identifier).
	hiddenRes = []*regexp.Regexp{
		regexp.MustCompile(`(?i)[\w-]*(?:token|key|secret|password|authorization)["']?\s*[:=]\s*(?:(?:bearer|basic)\s+)?\S+`),
		regexp.MustCompile(`(?i)\b(?:bearer|basic)\s+\S+`),
		regexp.MustCompile(`\S*[/\\]\S*`),
		regexp.MustCompile(`\S+@\S+`),
		regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}\b(?::\d+)?`),
		regexp.MustCompile(`(?i)\b(?:sk|pk|gh[a-z]|xox[a-z]|key)[-_][\w-]{6,}`),
		regexp.MustCompile(`[\w.+=-]{24,}`),
		regexp.MustCompile(`\b[0-9a-fA-F]{12,}\b`),
	}
)

// PublicCause (pure): a tool's error as Odea may show it, one line of 160
// characters at most, without a token, a path or an address.
func PublicCause(cause string) string {
	s := strings.Join(strings.Fields(ansiRe.ReplaceAllString(cause, "")), " ")
	// Beyond this nothing is kept anyway; cut before the expressions.
	s = Prefix(s, 2000)
	for _, re := range hiddenRes {
		s = re.ReplaceAllString(s, "[…]")
	}
	if r := []rune(s); len(r) > 160 {
		s = strings.TrimSpace(string(r[:159])) + "…"
	}
	return s
}
