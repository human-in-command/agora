package contract

import (
	"regexp"

	"agora/shared/apiv3"
)

// modelGoneRes: anchored on the word "model", then ONE optional id (no space),
// then the verb, optionally through "was / is / has been". Two shapes:
//   - direct verb: the id must be quoted (backtick or quote) or carry a
//     separator or a digit, so "model file not found" never matches;
//   - through was/is/has been: any single-token id, so "model x is no longer
//     available" matches.
//
// Either way the real sentences match ("The requested model lab/some-1.1:free
// does not exist … (HTTP 404)"), and a 404 on a file or a page — or "the
// model called a tool … was not found" — never does.
var modelGoneRes = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bmodel\b\s+(?:` + "`[^`\\s]{1,120}`" + `|["'][^"'\s]{1,120}["']|[\w./:@~+-]*[./:@~+-][\w./:@~+-]*|[\w./:@~+-]*[0-9][\w./:@~+-]*)?\s*(?:does not exist|not found|no longer (?:exists|available)|withdrawn|retired)\b`),
	regexp.MustCompile(`(?i)\bmodel\b\s+(?:` + "`[^`\\s]{1,120}`" + `|["'][^"'\s]{1,120}["']|[\w./:@~+-]{1,120})\s+(?:was|is|has been)\s+(?:does not exist|not found|no longer (?:exists|available)|withdrawn|retired)\b`),
	regexp.MustCompile(`(?i)\b(?:model_not_found|unknown_model|unknown model|no_such_model|model_unavailable|model_retired)\b`),
	// cursor-agent answers an unknown model only on stderr: "Cannot use this model: …".
	regexp.MustCompile(`(?i)\bcannot use this model\b`),
}

// quotaRe / networkRe: the passable causes — the turn is retried at the
// queue's pace, the state shows meanwhile.
var (
	quotaRe = regexp.MustCompile(`(?i)rate[-_ ]?limit|quota|usage limit|hit your limit|weekly limit|` +
		`out of credits|insufficient credits|credit balance|too many requests|free-models-per-day|` +
		`\b(?:http|status|code|error) 429\b`)
	networkRe = regexp.MustCompile(`(?i)timed? ?out|timeoutexpired|deadline exceeded|no such host|` +
		`connection (?:refused|reset|closed)|\bECONN\w+|\bENOTFOUND\b|\bEAI_AGAIN\b|fetch failed|unreachable|` +
		`tls handshake|broken pipe|socket hang up|\bnetwork\b`)
)

// usageLimitRe: the quota causes that mean the plan itself ran out, not one busy
// model or a momentary rate limit.
var usageLimitRe = regexp.MustCompile(`(?i)quota|usage limit|hit your limit|weekly limit|` +
	`out of credits|insufficient credits|credit balance|free-models-per-day`)

// CutByLimit (pure): does this error say that a usage limit cut the turn? Odea hears
// of it at once: the session has unfinished work and must not wait for a third
// failure in a row.
func CutByLimit(cause string) bool {
	return ClassifyFailure(cause) == apiv3.TurnFailureQuota && usageLimitRe.MatchString(cause)
}

// ClassifyFailure (pure): the closed kind of a failed turn. Derived once
// here from the cause text and sent with the turn-failure report; the server
// validates the value against the closed list, it never re-classifies.
func ClassifyFailure(cause string) apiv3.TurnFailureKind {
	if ModelGone(cause) {
		return apiv3.TurnFailureModelGone
	}
	if SignInNeeded(cause) {
		return apiv3.TurnFailureSignIn
	}
	if quotaRe.MatchString(cause) {
		return apiv3.TurnFailureQuota
	}
	if networkRe.MatchString(cause) {
		return apiv3.TurnFailureNetwork
	}
	return apiv3.TurnFailureOther
}

// ModelGone (pure): does this error say that the model no longer exists?
// Another attempt cannot help, so Odea hears of it at once.
func ModelGone(cause string) bool {
	for _, re := range modelGoneRes {
		if re.MatchString(cause) {
			return true
		}
	}
	return false
}
