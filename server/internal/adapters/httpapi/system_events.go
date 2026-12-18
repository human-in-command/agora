package httpapi

import (
	"maps"
	"strings"
)

// eventData is the payload of a system event: its keys depend on the event, and
// its values are free (names, counts, flags, nested objects).
type eventData map[string]any

var legacyEventNames = map[string]string{
	"ouverture":         "opened",
	"invitation":        "invited",
	"jointure":          "joined",
	"retrait":           "removed",
	"depart":            "left",
	"fermeture":         "closed",
	"fermeture_froid":   "closed_cold",
	"reouverture":       "reopened",
	"renommage":         "renamed",
	"but":               "goal",
	"mandat":            "mandate",
	"lancement":         "launch",
	"lancement_fait":    "launch_done",
	"lancement_echec":   "launch_failed",
	"fin_demandee":      "end_requested",
	"fin_faite":         "end_done",
	"fin_echec":         "end_failed",
	"demande_retiree":   "request_withdrawn",
	"question_close":    "question_closed",
	"reveil":            "wake",
	"bloc_statut":       "block_status",
	"bloc_remarque":     "block_remark",
	"document_remarque": "document_remark",
	"attente_tour":      "waiting_turn",
}

// normalizeSystemEvent prepares the (event, event_data) pair for a system
// message returned by the v3 messages endpoint so the web client's event
// renderer receives the structured payload keys it expects.
//
// If a recognized event still lacks a required template field after key
// normalization and content parsing, normalizeSystemEvent returns ("", nil)
// so the client falls back cleanly to raw message content instead of
// interpolating "undefined".
func normalizeSystemEvent(event string, rawEventData any, content string, causedByHandle string) (string, eventData) {
	ev := strings.TrimSpace(event)
	if ev == "" {
		return "", nil
	}
	if mapped, ok := legacyEventNames[ev]; ok {
		ev = mapped
	}

	d := make(eventData)
	if m, ok := rawEventData.(map[string]any); ok && len(m) > 0 {
		maps.Copy(d, m)
	}

	content = strings.TrimSpace(content)
	causedByHandle = strings.TrimSpace(causedByHandle)

	switch ev {
	case "document":
		normalizeDocumentEvent(d, content, causedByHandle)
	case "opened":
		normalizeOpenedEvent(d, content, causedByHandle)
	case "goal":
		normalizeGoalEvent(d, content, causedByHandle)
	case "launch":
		normalizeLaunchEvent(d, content, causedByHandle)
	case "launch_done":
		normalizeLaunchDoneEvent(d, content)
	case "launch_failed":
		normalizeLaunchFailedEvent(d, content)
	case "invited":
		normalizeInvitedEvent(d, content, causedByHandle)
	case "joined":
		normalizeJoinedEvent(d, content, causedByHandle)
	case "removed":
		normalizeRemovedEvent(d, content, causedByHandle)
	case "left":
		normalizeLeftEvent(d, content, causedByHandle)
	case "end_requested":
		normalizeEndRequestedEvent(d, content, causedByHandle)
	case "end_done":
		normalizeEndDoneEvent(d, content)
	case "end_failed":
		normalizeEndFailedEvent(d, content)
	case "closed":
		normalizeClosedEvent(d, content, causedByHandle)
	case "closed_cold":
		normalizeClosedColdEvent(d, content)
	case "reopened":
		normalizeReopenedEvent(d, content, causedByHandle)
	case "renamed":
		normalizeRenamedEvent(d, content, causedByHandle)
	case "block_status":
		normalizeBlockStatusEvent(d, content, causedByHandle)
	case "block_remark":
		normalizeBlockRemarkEvent(d, content, causedByHandle)
	case "document_remark":
		normalizeDocumentRemarkEvent(d, content, causedByHandle)
	case "wake":
		normalizeWakeEvent(d, content, causedByHandle)
	case "question_closed":
		normalizeQuestionClosedEvent(d, content, causedByHandle)
	case "request_withdrawn":
		normalizeRequestWithdrawnEvent(d, content, causedByHandle)
	case "mandate":
		normalizeMandateEvent(d, content, causedByHandle)
	case "waiting_turn":
		if len(d) == 0 {
			return ev, nil
		}
		return ev, d
	case "secret_for_human":
		if !nonEmptyString(d, "qui") && causedByHandle != "" {
			d["qui"] = causedByHandle
		}
	default:
		// Unhandled event names fall through to neutral content rendering in the client.
		if len(d) == 0 {
			return ev, nil
		}
		return ev, d
	}

	if !hasRequiredEventFields(ev, d) {
		return "", nil
	}
	if len(d) == 0 {
		return ev, nil
	}
	return ev, d
}
