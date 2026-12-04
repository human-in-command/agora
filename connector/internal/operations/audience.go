// For whom a document or a review deck is — `human` (the human will read
// it) or `agents` (a working note between agents). The agent says it at
// deposit (`--note`, `--for-human`), the server deduces it otherwise, and
// the output says the choice and its reason.
package operations

import (
	"agora/connector/internal/pyjson"
)

// askedAudience: the value sent to the server for --note (agents) or
// --for-human (human); nil when the agent says nothing. Both together are
// refused before any send.
func askedAudience(a A, command string) (any, error) {
	if a.b("note") && a.b("for_human") {
		return nil, usage("--note and --for-human contradict each other",
			command+": --note (a note between agents) or --for-human (the human will read it), not both")
	}
	switch {
	case a.b("note"):
		return "agents", nil
	case a.b("for_human"):
		return "human", nil
	}
	return nil, nil
}

// humanName: the name of the thread's human, "the human" when the server
// gives none.
func humanName(r *pyjson.Object) string {
	if n := s(pyjson.Or(r.Get("audience_human"), "")); n != "" {
		return n
	}
	return "the human"
}

// forWhom: "for <name>" or "note"; nothing when the response carries no
// recipient (an older server).
func forWhom(r *pyjson.Object) string {
	if r == nil {
		return ""
	}
	switch s(pyjson.Or(r.Get("audience"), "")) {
	case "human":
		return "for " + humanName(r)
	case "agents":
		return "note"
	}
	return ""
}

// audienceChoice: "for <name> (they are in the thread; for an agent note:
// --note)" — the server's choice at a deposit or an opening, and its reason.
// Empty when the response carries no recipient.
func audienceChoice(r *pyjson.Object) string {
	who := forWhom(r)
	if who == "" {
		return ""
	}
	var reason string
	switch s(pyjson.Or(r.Get("audience_reason"), "")) {
	case "requested":
		reason = "as requested"
	case "human_in_thread":
		reason = "they are in the thread; for an agent note: --note"
	case "no_human":
		reason = "no human in the thread; for the human: --for-human"
	case "to_decide":
		reason = "a review deck to decide is always for them"
	}
	if reason == "" {
		return who
	}
	return who + " (" + reason + ")"
}

// afterChoices: "· for <name> (reason)" at the end of the output of a
// deposit.
func afterChoices(r *pyjson.Object) string {
	if c := audienceChoice(r); c != "" {
		return " · " + c
	}
	return ""
}

// audienceMark: "· for <name>" or "· note" at the end of a list line;
// nothing without a recipient.
func audienceMark(d *pyjson.Object) string {
	if q := forWhom(d); q != "" {
		return " · " + q
	}
	return ""
}

// audienceFilter: the --notes / --for-human filter of a list. Without
// a filter, everything passes; both together are refused.
func audienceFilter(a A, command string) (string, error) {
	if a.b("notes") && a.b("for_human") {
		return "", usage("--notes and --for-human contradict each other",
			command+": --notes (notes between agents) or --for-human (what the human will read), not both")
	}
	switch {
	case a.b("notes"):
		return "agents", nil
	case a.b("for_human"):
		return "human", nil
	}
	return "", nil
}

func audienceGuard(d *pyjson.Object, filter string) bool {
	return filter == "" || s(pyjson.Or(d.Get("audience"), "")) == filter
}
