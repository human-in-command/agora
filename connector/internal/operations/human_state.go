// The human's reading state: what agents read of their list in `agora
// documents`, `agora document` and the review decks.
package operations

import (
	"strings"

	"agora/connector/internal/pyjson"
)

// when: "on 30/10 14:12", or "at 14:12" today (HM).
func when(iso any) string {
	h := HM(iso)
	if strings.Contains(h, "/") {
		return "on " + h
	}
	return "at " + h
}

// humanState: "new", "opened on …", "modified since visit", "read on …"
// (opened then filed: not necessarily read to the end), "filed unopened on
// …", "decided on …", "auto-filed"; empty without `human_state` (no human in
// the thread, or an older server).
func humanState(d *pyjson.Object) string {
	if d == nil || !pyjson.Truthy(d.Get("human_state")) {
		return ""
	}
	e := pyjson.Obj(d.Get("human_state"))
	switch s(pyjson.Or(e.Get("state"), "")) {
	case "new":
		return "new"
	case "open":
		return "opened " + when(e.Get("opened_at"))
	case "modified":
		return "modified since visit"
	case "filed":
		switch s(pyjson.Or(e.Get("comment"), "")) {
		case "read":
			return "read " + when(e.Get("filed_at"))
		case "unopened":
			return "filed unopened " + when(e.Get("filed_at"))
		case "decided":
			return "decided " + when(e.Get("filed_at"))
		case "automatic":
			if pyjson.Truthy(e.Get("opened_at")) {
				return "auto-filed (opened " + when(e.Get("opened_at")) + ")"
			}
			return "auto-filed, unopened"
		}
		return "filed"
	}
	return ""
}

// humanStateMark: "· read on 30/10 14:12" at the end of a line; nothing
// without a state.
func humanStateMark(d *pyjson.Object) string {
	if t := humanState(d); t != "" {
		return " · " + t
	}
	return ""
}
