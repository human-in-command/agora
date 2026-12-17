package contract

import (
	"regexp"

	"agora/shared/apiv3"
)

// modelGoneRes: anchored on the word "model", then ONE optional id (no space;
// quotes allowed — a dotted id like lab/some-1.1:free is one token), then the
// verb. So the real sentence matches ("The requested model <id> does not
// exist"), and a 404 on a file or a page — or "the model called a tool … was
// not found" — never does.
var modelGoneRes = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bmodel\b\s+(?:["'][^"'\s]{1,120}["']|[\w./:@~+-]{1,120})?\s*(?:does not exist|not found|no longer (?:exists|available)|withdrawn|retired)\b`),
	regexp.MustCompile(`(?i)\b(?:model_not_found|unknown_model|unknown model|no_such_model|model_unavailable|model_retired)\b`),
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
