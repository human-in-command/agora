package httpapi

import (
	"strings"

	"agora/server/internal/domain"
)

func hasRequiredEventFields(ev string, d eventData) bool {
	if par, _ := d["par"].(string); par == "passerelle" && (ev == "invited" || ev == "joined" || ev == "removed") {
		return gatewayEventComplete(ev, d)
	}
	if keys, ok := requiredEventKeys[ev]; ok {
		return hasAllKeys(d, keys)
	}
	switch ev {
	case "invited":
		return invitedEventComplete(d)
	case "removed":
		return removedEventComplete(d)
	case "left":
		return leftEventComplete(d)
	case "closed_cold":
		v, ok := d["jours"]
		return ok && v != nil
	case "renamed":
		return renamedEventComplete(d)
	case "wake":
		return wakeEventComplete(d)
	case "secret_for_human":
		v, ok := d["secret_id"]
		return ok && v != nil && nonEmptyString(d, "label")
	default:
		return true
	}
}

// requiredEventKeys are the keys that must be filled for the events that need
// nothing else.
var requiredEventKeys = map[string][]string{
	"document":          {"qui", "titre"},
	"opened":            {"qui"},
	"goal":              {"qui", "but"},
	"launch":            {"qui"},
	"launch_failed":     {"raison"},
	"joined":            {"qui"},
	"end_requested":     {"qui", "session"},
	"end_done":          {"session"},
	"end_failed":        {"session", "raison"},
	"closed":            {"qui"},
	"reopened":          {"qui", "motif"},
	"block_status":      {"qui", "extrait"},
	"block_remark":      {"qui", "extrait"},
	"document_remark":   {"qui", "titre"},
	"question_closed":   {"qui"},
	"request_withdrawn": {"qui"},
	"mandate":           {"qui"},
}

func hasAllKeys(d eventData, keys []string) bool {
	for _, k := range keys {
		if !nonEmptyString(d, k) {
			return false
		}
	}
	return true
}

// gatewayEventComplete tells whether a guest gateway event has what its step needs.
func gatewayEventComplete(ev string, d eventData) bool {
	if !nonEmptyString(d, "qui") {
		return false
	}
	step, _ := d["etape"].(string)
	if step == "" && ev == "joined" {
		step = "entree"
	}
	switch step {
	case "code", "revoque", "prolonge":
		return nonEmptyString(d, "par_qui")
	case "entree", "bientot", "expiree":
		return true
	default:
		return false
	}
}

func invitedEventComplete(d eventData) bool {
	switch d["par"] {
	case "credit_epuise":
		return nonEmptyString(d, "session") && (nonEmptyString(d, "provider_libelle") || nonEmptyString(d, "provider"))
	case domain.ThreadZDREvent:
		return nonEmptyString(d, "label")
	case "wake_failed":
		return nonEmptyString(d, "session") && nonEmptyString(d, "reason")
	case "relais":
		return nonEmptyString(d, "ancienne") && (nonEmptyString(d, "releve") || d["stage"] == domain.HandoffLineStageNoteDeposited || d["stage"] == domain.HandoffLineStageLaunchRequested)
	default:
		return nonEmptyString(d, "invite") && nonEmptyString(d, "qui")
	}
}

func removedEventComplete(d eventData) bool {
	if !nonEmptyString(d, "retire") {
		return false
	}
	if q, ok := d["quitte"].(bool); ok && q {
		return true
	}
	if s, ok := d["sortie"].(bool); ok && s {
		return true
	}
	switch d["par"] {
	case "systeme", "depart", "equipe":
		return true
	case "disposition":
		return nonEmptyString(d, "equipe")
	default:
		return nonEmptyString(d, "qui")
	}
}

func leftEventComplete(d eventData) bool {
	if auto, ok := d["auto"].(bool); ok && auto {
		return true
	}
	qm, ok := d["qui"].(map[string]any)
	if !ok {
		return false
	}
	nom, ok := qm["nom"].(string)
	return ok && strings.TrimSpace(nom) != ""
}

func renamedEventComplete(d eventData) bool {
	if _, hasAccess := d["acces"]; hasAccess {
		return false
	}
	if _, hasSess := d["session"]; hasSess {
		return nonEmptyString(d, "session") && nonEmptyString(d, "role") && nonEmptyString(d, "qui")
	}
	return nonEmptyString(d, "qui") && nonEmptyString(d, "ancien") && nonEmptyString(d, "nouveau")
}

func wakeEventComplete(d eventData) bool {
	if v, ok := d["n"]; !ok || v == nil {
		return false
	}
	switch d["quoi"] {
	case "pose":
		return nonEmptyString(d, "qui") && nonEmptyString(d, "texte") && nonEmptyString(d, "cadence")
	case "arret":
		return nonEmptyString(d, "raison")
	default:
		return nonEmptyString(d, "texte")
	}
}
