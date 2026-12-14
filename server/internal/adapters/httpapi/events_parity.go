package httpapi

import (
	"maps"
	"regexp"
	"strconv"
	"strings"

	"agora/server/internal/domain"
)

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

var (
	// Document patterns (English).
	reDocAddedFilesEN = regexp.MustCompile(`^(.+?)\s+added\s+(\d+)\s+files?\s+to\s+"(.+)"$`)
	reDocUpdatedEN    = regexp.MustCompile(`^(.+?)\s+updated\s+"(.+)"\s+\(v(\d+)\)$`)
	reDocFinishedEN   = regexp.MustCompile(`^(.+?)\s+finished with\s+"(.+)"$`)
	reDocArchivedEN   = regexp.MustCompile(`^(.+?)\s+archived\s+"(.+)"$`)
	reDocRestoredEN   = regexp.MustCompile(`^(.+?)\s+restored\s+"(.+)"$`)
	reDocPinnedEN     = regexp.MustCompile(`^(.+?)\s+pinned\s+"(.+)"$`)
	reDocUnpinnedEN   = regexp.MustCompile(`^(.+?)\s+unpinned\s+"(.+)"$`)
	reDocFeedbackEN   = regexp.MustCompile(`^(.+?)\s+sent feedback on\s+"(.+?)"(?:\s+\(([^)]*)\))?(?:\s+—\s+.*)?$`)
	reDocDeckOpenedEN = regexp.MustCompile(`^Deck\s+"(.+)"\s+opened by\s+(.+)$`)
	reDocDeletedEN    = regexp.MustCompile(`^Document\s+"(.+)"\s+deleted by\s+(.+)$`)
	reDocGuestDepEN   = regexp.MustCompile(`^Document\s+"(.+)"\s+deposited by guest\s+(.+)$`)
	reDocDepositedEN  = regexp.MustCompile(`^Document\s+"(.+)"\s+deposited by\s+(.+)$`)

	// Document patterns (legacy French).
	reDocAddedFilesFR = regexp.MustCompile(`^(.+?)\s+a ajouté\s+(\d+)\s+fichiers?\s+à\s+[«"]\s*(.+?)\s*[»"]$`)
	reDocUpdatedFR    = regexp.MustCompile(`^(.+?)\s+a mis à jour\s+[«"]\s*(.+?)\s*[»"]\s+\(v(\d+)\)$`)
	reDocFinishedFR   = regexp.MustCompile(`^(.+?)\s+a fini avec\s+[«"]\s*(.+?)\s*[»"]$`)
	reDocArchivedFR   = regexp.MustCompile(`^(.+?)\s+a archivé\s+[«"]\s*(.+?)\s*[»"]$`)
	reDocRestoredFR   = regexp.MustCompile(`^(.+?)\s+a restauré\s+[«"]\s*(.+?)\s*[»"]$`)
	reDocPinnedFR     = regexp.MustCompile(`^(.+?)\s+a épinglé\s+[«"]\s*(.+?)\s*[»"]$`)
	reDocUnpinnedFR   = regexp.MustCompile(`^(.+?)\s+a désépinglé\s+[«"]\s*(.+?)\s*[»"]$`)
	reDocFeedbackFR   = regexp.MustCompile(`^(.+?)\s+a envoyé ses retours sur\s+[«"]\s*(.+?)\s*[»"](?:\s+\(([^)]*)\))?(?:\s+—\s+.*)?$`)
	reDocDeckOpenedFR = regexp.MustCompile(`^(?:Dossier|Cahier)\s+[«"]\s*(.+?)\s*[»"]\s+ouvert par\s+(.+)$`)
	reDocDeletedFR    = regexp.MustCompile(`^Document\s+[«"]\s*(.+?)\s*[»"]\s+supprimé par\s+(.+)$`)
	reDocDepositedFR  = regexp.MustCompile(`^Document\s+[«"]\s*(.+?)\s*[»"]\s+déposé par\s+(.+)$`)

	// Thread lifecycle patterns.
	reOpenedUIEN      = regexp.MustCompile(`^Thread opened by\s+(.+?)\s+\(via UI\)$`)
	reOpenedSpawnEN   = regexp.MustCompile(`^Thread opened by\s+(.+?)\s+to spawn a session$`)
	reOpenedWithEN    = regexp.MustCompile(`^Thread opened by\s+(.+?)\s+(with|for)\s+(.+)$`)
	reOpenedUIFR      = regexp.MustCompile(`^Fil ouvert par\s+(.+?)\s+\(par l'interface\)$`)
	reOpenedSpawnFR   = regexp.MustCompile(`^Fil ouvert par\s+(.+?)\s+pour lancer une session$`)
	reOpenedWithFR    = regexp.MustCompile(`^Fil ouvert par\s+(.+?)\s+(avec|pour)\s+(.+)$`)
	reGoalEN          = regexp.MustCompile(`^Thread goal (set|replaced|reconfirmed) by\s+(.+?):\s+"(.+?)"(?:\s+\(previous:\s+"(.+?)"\))?$`)
	reGoalSimpleEN    = regexp.MustCompile(`^Thread goal set:\s+(.+)$`)
	reGoalFR          = regexp.MustCompile(`^But du fil (posé|remplacé|reconfirmé) par\s+(.+?)\s*:\s*[«"]\s*(.+?)\s*[»"](?:\s+\(précédent\s*:\s*[«"]\s*(.+?)\s*[»"]\))?$`)
	reClosedByEN      = regexp.MustCompile(`^(?:Thread closed by|Closed by)\s+(.+?)(?:,\s+not its creator(?:\s+\([^)]+\))?)?(?:\.\s+Conclusion:\s+(.+))?$`)
	reClosedShortEN   = regexp.MustCompile(`^(.+?)\s+closed the thread$`)
	reClosedSimpleEN  = regexp.MustCompile(`^Thread closed:\s+(.+)$`)
	reClosedByFR      = regexp.MustCompile(`^(?:Fil fermé par|Fermé par)\s+(.+?)(?:,\s+pas son créateur(?:\s+\([^)]+\))?)?(?:\.\s+Conclusion\s*:\s+(.+))?$`)
	reClosedShortFR   = regexp.MustCompile(`^(.+?)\s+a fermé le fil$`)
	reClosedColdEN    = regexp.MustCompile(`no message for\s+(\d+)\s*d`)
	reClosedColdFR    = regexp.MustCompile(`aucun message depuis\s+(\d+)\s*j`)
	reReopenedByEN    = regexp.MustCompile(`^Thread reopened by\s+(.+?):\s+(.+)$`)
	reReopenedSimpEN  = regexp.MustCompile(`^Thread reopened:\s+(.+)$`)
	reReopenedByFR    = regexp.MustCompile(`^Fil rouvert par\s+(.+?)\s*:\s+(.+)$`)
	reRenamedThreadEN = regexp.MustCompile(`^Thread renamed by\s+(.+?):\s+"(.+?)"\s*->\s*"(.+?)"$`)
	reRenamedThreadFR = regexp.MustCompile(`^Fil renommé par\s+(.+?)\s*:\s*[«"]\s*(.+?)\s*[»"]\s*(?:->|→)\s*[«"]\s*(.+?)\s*[»"]$`)
	reRenamedSessEN   = regexp.MustCompile(`^(.+?)\s+renamed(?:\s+"[^"]*"\s*->)?\s+"(.+?)"\s+by\s+(.+)$`)
	reRenamedSessFR   = regexp.MustCompile(`^(.+?)\s+renommée?(?:\s+[«"][^»"]*[»"]\s*(?:->|→))?\s+[«"]\s*(.+?)\s*[»"]\s+par\s+(.+)$`)

	// Participant patterns.
	reJoinedEN       = regexp.MustCompile(`^(.+?)\s+joined the thread\.?$`)
	reJoinedFR       = regexp.MustCompile(`^(.+?)\s+a rejoint le fil\.?$`)
	reInvitedByEN    = regexp.MustCompile(`^(.+?)\s+invited by\s+(.+?)(?:\s+\(via UI\))?(?:\s+\(without history\))?(?:\s+—\s+pending:.*)?$`)
	reInvitedSpawnEN = regexp.MustCompile(`^(.+?)\s+joined:\s+session spawned by\s+(.+?)(?:\s+\(without history\))?$`)
	reInvitedAccEN   = regexp.MustCompile(`^(.+?)\s+joined:\s+invitation from\s+(.+?)(?:\s+\(via UI\))?\s+pending since`)
	reInvitedExpEN   = regexp.MustCompile(`^Invitation of\s+(.+?)\s+by\s+(.+?)(?:\s+\(via UI\))?\s+expired`)
	reInvitedByFR    = regexp.MustCompile(`^(.+?)\s+invité(?:e)?\s+par\s+(.+?)(?:\s+\(par l'interface\))?(?:\s+\(sans historique\))?(?:\s+—\s+en attente.*)?$`)
	reLeftEN         = regexp.MustCompile(`^(.+?)\s+left the thread(?:\s+—\s+reason:\s+(.+))?\.?$`)
	reLeftFR         = regexp.MustCompile(`^(.+?)\s+a quitté le fil(?:\s+—\s+motif\s*:\s+(.+))?\.?$`)
	reRemovedGoEN    = regexp.MustCompile(`^(.+?)\s+removed\s+(.+?)\s+from the thread\.?$`)
	reRemovedPyEN    = regexp.MustCompile(`^(.+?)\s+removed from thread by\s+(?:creator\s+)?(.+?)(?:\s+\(via UI\))?(?:;.*)?$`)
	reRemovedSysEN   = regexp.MustCompile(`^(.+?)\s+left the thread:\s+session ended`)
	reRemovedFR      = regexp.MustCompile(`^(.+?)\s+retiré(?:e)?\s+du fil par\s+(?:le créateur\s+)?(.+?)(?:\s+\(par l'interface\))?(?:;.*)?$`)
	reGatewaySoonEN  = regexp.MustCompile(`expires in\s+([^.(]+)`)

	// Spawn / session lifecycle patterns.
	reLaunchReqEN  = regexp.MustCompile(`^Spawn requested by\s+(.+?):.*role\s+"([^"]+)"`)
	reLaunchReqFR  = regexp.MustCompile(`^Lancement demandé par\s+(.+?)\s*:.*rôle\s+[«"]\s*([^»"]+)\s*[»"]`)
	reLaunchDoneEN = regexp.MustCompile(`^Session spawned on\s+([^\s(]+)`)
	reLaunchDoneFR = regexp.MustCompile(`^Session lancée sur\s+([^\s(]+)`)
	reLaunchFailEN = regexp.MustCompile(`^Spawn #\d+ failed(?:\s+on\s+([^\s:]+))?:\s+(.+?)\.?$`)
	reLaunchFailFR = regexp.MustCompile(`^Lancement #\d+ échoué(?:\s+sur\s+([^\s:]+))?\s*:\s+(.+?)\.?$`)
	reEndReqEN     = regexp.MustCompile(`^Termination requested by\s+(.+?)\s+for session\s+(.+?)\s+\(action #`)
	reEndDoneEN    = regexp.MustCompile(`^Session\s+(.+?)\s+terminated from Agora`)
	reEndFailEN    = regexp.MustCompile(`^Termination of session\s+(.+?)\s+failed:\s+(.+?)\s+\(action #`)

	// Request / question / mandate / wake / block patterns.
	reReqWithdrawnGoEN = regexp.MustCompile(`^(.+?)\s+withdrew request #(\d+)(?:\s+—\s+reason:\s+(.+))?$`)
	reReqWithdrawnPyEN = regexp.MustCompile(`^Request #(\d+)\s+withdrawn by\s+(.+?):\s+(.+)$`)
	reReqWithdrawnFR   = regexp.MustCompile(`^Demande #(\d+)\s+retirée par\s+(.+?)\s*:\s+(.+)$`)
	reQuestionClosedEN = regexp.MustCompile(`^Question #(\d+)\s+closed by\s+(.+?):`)
	reQuestionClosedFR = regexp.MustCompile(`^Question #(\d+)\s+close par\s+(.+?)\s*:`)
	reMandateEN        = regexp.MustCompile(`^Mandate:\s+(.+?)\s+now speaks for`)
	reMandateFR        = regexp.MustCompile(`^Mandat\s*:\s+(.+?)\s+parle désormais`)
	reWakeSetEN        = regexp.MustCompile(`^(?:⏰\s*)?Wake-?up\s+#?(\d+)\s+set by\s+(.+?):\s+(.+?)\s+—\s+(.+)$`)
	reWakeStopEN       = regexp.MustCompile(`^(?:⏰\s*)?Wake-?up\s+#?(\d+)\s+stopped(?::\s+|\s+\()(.+?)\)?\.?$`)
	reWakeWithdrawnEN  = regexp.MustCompile(`^Wakeup #(\d+)\s+withdrawn\.?$`)
	reWakeOccEN        = regexp.MustCompile(`^(?:⏰\s*)?Wake-?up\s+#?(\d+):\s+(.+?)\s+—\s+`)
	reBlockStatusEN    = regexp.MustCompile(`^(.+?)\s+marked\s+"(.+?)":\s+(.+?)\s+\(block\s+(\d+)\s+of\s+"(.+?)"\)$`)
	reBlockStatusFR    = regexp.MustCompile(`^(.+?)\s+a marqué\s+[«"]\s*(.+?)\s*[»"]\s*:\s+(.+?)\s+\(bloc\s+(\d+)\s+de\s+[«"]\s*(.+?)\s*[»"]\)$`)
	reBlockRemarkEN    = regexp.MustCompile(`^(.+?)\s+wrote a remark on\s+"(.+?)"\s+\(block\s+(\d+)\s+of\s+"(.+?)"\)$`)
	reBlockRemarkFR    = regexp.MustCompile(`^(.+?)\s+a écrit une remarque sur\s+[«"]\s*(.+?)\s*[»"]\s+\(bloc\s+(\d+)\s+de\s+[«"]\s*(.+?)\s*[»"]\)$`)
	reDocRemarkEN      = regexp.MustCompile(`^(.+?)\s+wrote a remark on\s+"(.+?)"$`)
	reDocRemarkFR      = regexp.MustCompile(`^(.+?)\s+a écrit une remarque sur\s+[«"]\s*(.+?)\s*[»"]$`)
)

// normalizeSystemEvent prepares the (event, event_data) pair for a system
// message returned by the v3 messages endpoint so the web client's event
// renderer receives the structured payload keys it expects.
//
// If a recognized event still lacks a required template field after key
// normalization and content parsing, normalizeSystemEvent returns ("", nil)
// so the client falls back cleanly to raw message content instead of
// interpolating "undefined".
func normalizeSystemEvent(event string, rawEventData any, content string, causedByHandle string) (string, map[string]any) {
	ev := strings.TrimSpace(event)
	if ev == "" {
		return "", nil
	}
	if mapped, ok := legacyEventNames[ev]; ok {
		ev = mapped
	}

	d := make(map[string]any)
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

func firstLine(s string) string {
	if idx := strings.IndexByte(s, '\n'); idx >= 0 {
		return strings.TrimSpace(s[:idx])
	}
	return strings.TrimSpace(s)
}

func cleanQuoted(s string) string {
	s = strings.TrimSpace(s)
	if unq, err := strconv.Unquote(`"` + s + `"`); err == nil {
		return unq
	}
	return strings.ReplaceAll(s, `\"`, `"`)
}

func cleanActor(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "operator ")
	s = strings.TrimPrefix(s, "l'opérateur ")
	s = strings.TrimSuffix(s, ".")
	return strings.TrimSpace(s)
}

func nonEmptyString(d map[string]any, key string) bool {
	v, ok := d[key]
	if !ok || v == nil {
		return false
	}
	s, ok := v.(string)
	return ok && strings.TrimSpace(s) != ""
}

func copyAliasString(d map[string]any, dst string, aliases ...string) {
	if nonEmptyString(d, dst) {
		return
	}
	for _, src := range aliases {
		if v, ok := d[src]; ok && v != nil {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				d[dst] = strings.TrimSpace(s)
				return
			}
		}
	}
}

func copyAliasAny(d map[string]any, dst string, aliases ...string) {
	if v, ok := d[dst]; ok && v != nil {
		return
	}
	for _, src := range aliases {
		if v, ok := d[src]; ok && v != nil {
			d[dst] = v
			return
		}
	}
}

func setIfEmptyString(d map[string]any, key, val string) {
	if nonEmptyString(d, key) || strings.TrimSpace(val) == "" {
		return
	}
	d[key] = strings.TrimSpace(val)
}

func normalizeGatewayEvent(d map[string]any, event, content string) bool {
	byStr, _ := d["by"].(string)
	parStr, _ := d["par"].(string)
	if parStr != "passerelle" && byStr != "gateway" {
		return false
	}
	d["par"] = "passerelle"
	copyAliasString(d, "qui", "who", "guest", "name")
	copyAliasString(d, "par_qui", "by_who", "actor")
	copyAliasString(d, "dans", "in")
	copyAliasAny(d, "jamais_entre", "never_joined", "never_entered")

	if !nonEmptyString(d, "etape") {
		if stage, ok := d["stage"].(string); ok {
			switch strings.ToLower(strings.TrimSpace(stage)) {
			case "code":
				d["etape"] = "code"
			case "entry", "joined", "entree":
				d["etape"] = "entree"
			case "revoked", "revoque":
				d["etape"] = "revoque"
			case "extended", "prolonge":
				d["etape"] = "prolonge"
			case "soon", "bientot":
				d["etape"] = "bientot"
			case "expired", "expiree":
				d["etape"] = "expiree"
			}
		} else if event == "joined" {
			d["etape"] = "entree"
		}
	}
	if d["etape"] == "bientot" && !nonEmptyString(d, "dans") {
		if m := reGatewaySoonEN.FindStringSubmatch(content); m != nil {
			d["dans"] = strings.TrimSpace(m[1])
		}
	}
	return true
}

func normalizeDocumentEvent(d map[string]any, content, causedBy string) {
	copyAliasString(d, "qui", "who", "actor")
	copyAliasString(d, "titre", "title")
	copyAliasAny(d, "fichiers", "files")
	copyAliasAny(d, "travail", "deck")
	copyAliasAny(d, "retours", "feedback")
	copyAliasString(d, "resume", "summary")
	copyAliasAny(d, "fini", "done")
	copyAliasAny(d, "supprime", "deleted")
	copyAliasString(d, "destinataire", "audience")

	line := firstLine(content)
	if !nonEmptyString(d, "qui") || !nonEmptyString(d, "titre") {
		switch {
		case reDocAddedFilesEN.MatchString(line):
			m := reDocAddedFilesEN.FindStringSubmatch(line)
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			setIfEmptyString(d, "titre", cleanQuoted(m[3]))
			if _, ok := d["fichiers"]; !ok {
				if n, err := strconv.Atoi(m[2]); err == nil && n > 0 {
					d["fichiers"] = n
				}
			}
		case reDocAddedFilesFR.MatchString(line):
			m := reDocAddedFilesFR.FindStringSubmatch(line)
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			setIfEmptyString(d, "titre", cleanQuoted(m[3]))
			if _, ok := d["fichiers"]; !ok {
				if n, err := strconv.Atoi(m[2]); err == nil && n > 0 {
					d["fichiers"] = n
				}
			}
		case reDocUpdatedEN.MatchString(line):
			m := reDocUpdatedEN.FindStringSubmatch(line)
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			setIfEmptyString(d, "titre", cleanQuoted(m[2]))
			if _, ok := d["version"]; !ok {
				if v, err := strconv.Atoi(m[3]); err == nil {
					d["version"] = v
				}
			}
		case reDocUpdatedFR.MatchString(line):
			m := reDocUpdatedFR.FindStringSubmatch(line)
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			setIfEmptyString(d, "titre", cleanQuoted(m[2]))
			if _, ok := d["version"]; !ok {
				if v, err := strconv.Atoi(m[3]); err == nil {
					d["version"] = v
				}
			}
		case reDocFinishedEN.MatchString(line):
			m := reDocFinishedEN.FindStringSubmatch(line)
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			setIfEmptyString(d, "titre", cleanQuoted(m[2]))
			setIfEmptyString(d, "archive_doc", "archiver")
			d["fini"] = true
		case reDocFinishedFR.MatchString(line):
			m := reDocFinishedFR.FindStringSubmatch(line)
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			setIfEmptyString(d, "titre", cleanQuoted(m[2]))
			setIfEmptyString(d, "archive_doc", "archiver")
			d["fini"] = true
		case reDocArchivedEN.MatchString(line):
			m := reDocArchivedEN.FindStringSubmatch(line)
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			setIfEmptyString(d, "titre", cleanQuoted(m[2]))
			setIfEmptyString(d, "archive_doc", "archiver")
		case reDocArchivedFR.MatchString(line):
			m := reDocArchivedFR.FindStringSubmatch(line)
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			setIfEmptyString(d, "titre", cleanQuoted(m[2]))
			setIfEmptyString(d, "archive_doc", "archiver")
		case reDocRestoredEN.MatchString(line):
			m := reDocRestoredEN.FindStringSubmatch(line)
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			setIfEmptyString(d, "titre", cleanQuoted(m[2]))
			setIfEmptyString(d, "archive_doc", "restaurer")
		case reDocRestoredFR.MatchString(line):
			m := reDocRestoredFR.FindStringSubmatch(line)
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			setIfEmptyString(d, "titre", cleanQuoted(m[2]))
			setIfEmptyString(d, "archive_doc", "restaurer")
		case reDocPinnedEN.MatchString(line):
			m := reDocPinnedEN.FindStringSubmatch(line)
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			setIfEmptyString(d, "titre", cleanQuoted(m[2]))
			setIfEmptyString(d, "epingle_doc", "epingler")
		case reDocPinnedFR.MatchString(line):
			m := reDocPinnedFR.FindStringSubmatch(line)
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			setIfEmptyString(d, "titre", cleanQuoted(m[2]))
			setIfEmptyString(d, "epingle_doc", "epingler")
		case reDocUnpinnedEN.MatchString(line):
			m := reDocUnpinnedEN.FindStringSubmatch(line)
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			setIfEmptyString(d, "titre", cleanQuoted(m[2]))
			setIfEmptyString(d, "epingle_doc", "desepingler")
		case reDocUnpinnedFR.MatchString(line):
			m := reDocUnpinnedFR.FindStringSubmatch(line)
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			setIfEmptyString(d, "titre", cleanQuoted(m[2]))
			setIfEmptyString(d, "epingle_doc", "desepingler")
		case reDocFeedbackEN.MatchString(line):
			m := reDocFeedbackEN.FindStringSubmatch(line)
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			setIfEmptyString(d, "titre", cleanQuoted(m[2]))
			d["retours"] = true
			setIfEmptyString(d, "resume", m[3])
		case reDocFeedbackFR.MatchString(line):
			m := reDocFeedbackFR.FindStringSubmatch(line)
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			setIfEmptyString(d, "titre", cleanQuoted(m[2]))
			d["retours"] = true
			setIfEmptyString(d, "resume", m[3])
		case reDocDeckOpenedEN.MatchString(line):
			m := reDocDeckOpenedEN.FindStringSubmatch(line)
			setIfEmptyString(d, "titre", cleanQuoted(m[1]))
			setIfEmptyString(d, "qui", cleanActor(m[2]))
			d["travail"] = true
		case reDocDeckOpenedFR.MatchString(line):
			m := reDocDeckOpenedFR.FindStringSubmatch(line)
			setIfEmptyString(d, "titre", cleanQuoted(m[1]))
			setIfEmptyString(d, "qui", cleanActor(m[2]))
			d["travail"] = true
		case reDocDeletedEN.MatchString(line):
			m := reDocDeletedEN.FindStringSubmatch(line)
			setIfEmptyString(d, "titre", cleanQuoted(m[1]))
			setIfEmptyString(d, "qui", cleanActor(m[2]))
			d["supprime"] = true
		case reDocDeletedFR.MatchString(line):
			m := reDocDeletedFR.FindStringSubmatch(line)
			setIfEmptyString(d, "titre", cleanQuoted(m[1]))
			setIfEmptyString(d, "qui", cleanActor(m[2]))
			d["supprime"] = true
		case reDocGuestDepEN.MatchString(line):
			m := reDocGuestDepEN.FindStringSubmatch(line)
			setIfEmptyString(d, "titre", cleanQuoted(m[1]))
			setIfEmptyString(d, "qui", cleanActor(m[2]))
		case reDocDepositedEN.MatchString(line):
			m := reDocDepositedEN.FindStringSubmatch(line)
			setIfEmptyString(d, "titre", cleanQuoted(m[1]))
			setIfEmptyString(d, "qui", cleanActor(m[2]))
		case reDocDepositedFR.MatchString(line):
			m := reDocDepositedFR.FindStringSubmatch(line)
			setIfEmptyString(d, "titre", cleanQuoted(m[1]))
			setIfEmptyString(d, "qui", cleanActor(m[2]))
		}
	}
	setIfEmptyString(d, "qui", causedBy)
}

func splitCommaList(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func normalizeOpenedEvent(d map[string]any, content, causedBy string) {
	copyAliasString(d, "qui", "who", "creator")
	copyAliasAny(d, "avec", "with")
	if !nonEmptyString(d, "qui") {
		switch {
		case reOpenedUIEN.MatchString(content):
			m := reOpenedUIEN.FindStringSubmatch(content)
			setIfEmptyString(d, "qui", cleanActor(m[1]))
		case reOpenedSpawnEN.MatchString(content):
			m := reOpenedSpawnEN.FindStringSubmatch(content)
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			d["lancement"] = true
		case reOpenedWithEN.MatchString(content):
			m := reOpenedWithEN.FindStringSubmatch(content)
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			if m[2] == "for" {
				d["hors"] = true
			}
			if _, ok := d["avec"]; !ok {
				d["avec"] = splitCommaList(m[3])
			}
		case reOpenedUIFR.MatchString(content):
			m := reOpenedUIFR.FindStringSubmatch(content)
			setIfEmptyString(d, "qui", cleanActor(m[1]))
		case reOpenedSpawnFR.MatchString(content):
			m := reOpenedSpawnFR.FindStringSubmatch(content)
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			d["lancement"] = true
		case reOpenedWithFR.MatchString(content):
			m := reOpenedWithFR.FindStringSubmatch(content)
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			if m[2] == "pour" {
				d["hors"] = true
			}
			if _, ok := d["avec"]; !ok {
				d["avec"] = splitCommaList(m[3])
			}
		}
	}
	setIfEmptyString(d, "qui", causedBy)
}

func normalizeGoalEvent(d map[string]any, content, causedBy string) {
	copyAliasString(d, "qui", "who", "actor")
	copyAliasString(d, "but", "goal")
	copyAliasString(d, "ancien", "old", "previous")
	if !nonEmptyString(d, "qui") || !nonEmptyString(d, "but") {
		switch {
		case reGoalEN.MatchString(content):
			m := reGoalEN.FindStringSubmatch(content)
			setIfEmptyString(d, "qui", cleanActor(m[2]))
			setIfEmptyString(d, "but", cleanQuoted(m[3]))
			setIfEmptyString(d, "ancien", cleanQuoted(m[4]))
		case reGoalFR.MatchString(content):
			m := reGoalFR.FindStringSubmatch(content)
			setIfEmptyString(d, "qui", cleanActor(m[2]))
			setIfEmptyString(d, "but", cleanQuoted(m[3]))
			setIfEmptyString(d, "ancien", cleanQuoted(m[4]))
		case reGoalSimpleEN.MatchString(content):
			m := reGoalSimpleEN.FindStringSubmatch(content)
			setIfEmptyString(d, "but", m[1])
		}
	}
	setIfEmptyString(d, "qui", causedBy)
}

func normalizeLaunchEvent(d map[string]any, content, causedBy string) {
	copyAliasString(d, "qui", "who", "requester")
	if !nonEmptyString(d, "qui") {
		if m := reLaunchReqEN.FindStringSubmatch(content); m != nil {
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			setIfEmptyString(d, "role", cleanQuoted(m[2]))
		} else if m := reLaunchReqFR.FindStringSubmatch(content); m != nil {
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			setIfEmptyString(d, "role", cleanQuoted(m[2]))
		}
	}
	setIfEmptyString(d, "qui", causedBy)
}

func normalizeLaunchDoneEvent(d map[string]any, content string) {
	if !nonEmptyString(d, "machine") {
		if m := reLaunchDoneEN.FindStringSubmatch(content); m != nil {
			setIfEmptyString(d, "machine", m[1])
		} else if m := reLaunchDoneFR.FindStringSubmatch(content); m != nil {
			setIfEmptyString(d, "machine", m[1])
		}
	}
}

func normalizeLaunchFailedEvent(d map[string]any, content string) {
	copyAliasString(d, "raison", "reason")
	if !nonEmptyString(d, "raison") {
		if m := reLaunchFailEN.FindStringSubmatch(content); m != nil {
			setIfEmptyString(d, "machine", m[1])
			setIfEmptyString(d, "raison", m[2])
		} else if m := reLaunchFailFR.FindStringSubmatch(content); m != nil {
			setIfEmptyString(d, "machine", m[1])
			setIfEmptyString(d, "raison", m[2])
		}
	}
}

func normalizeInvitedEvent(d map[string]any, content, causedBy string) {
	if normalizeGatewayEvent(d, "invited", content) {
		return
	}
	if byStr, _ := d["by"].(string); byStr == "credit_exhausted" && !nonEmptyString(d, "par") {
		d["par"] = "credit_epuise"
	}
	if byStr, _ := d["by"].(string); byStr == "handoff" && !nonEmptyString(d, "par") {
		d["par"] = "relais"
	}
	if byStr, _ := d["by"].(string); byStr == domain.ThreadZDREvent {
		d["par"] = domain.ThreadZDREvent
		return
	}
	if par, _ := d["par"].(string); par == "wake_failed" {
		return
	}
	if par, _ := d["par"].(string); par == "credit_epuise" {
		copyAliasString(d, "fenetre", "window")
		if _, ok := d["utilisation"]; !ok {
			if u, has := d["utilization"]; has {
				d["utilisation"] = u
			}
		}
		return
	}
	if par, _ := d["par"].(string); par == "relais" {
		copyAliasString(d, "releve", "invited", "successor")
		copyAliasString(d, "ancienne", "predecessor")
		copyAliasString(d, "declencheur", "trigger")
		copyAliasString(d, "outil", "tool")
		copyAliasString(d, "modele", "model")
		copyAliasString(d, "raisonnement", "reasoning")
		if _, ok := d["contexte"]; !ok {
			if c, has := d["context"]; has {
				d["contexte"] = c
			}
		}
		if _, ok := d["seuil"]; !ok {
			if s, has := d["threshold"]; has {
				d["seuil"] = s
			}
		}
		return
	}

	copyAliasString(d, "invite", "invited", "target")
	copyAliasString(d, "qui", "who", "inviter")
	if !nonEmptyString(d, "invite") || !nonEmptyString(d, "qui") {
		switch {
		case reInvitedExpEN.MatchString(content):
			m := reInvitedExpEN.FindStringSubmatch(content)
			setIfEmptyString(d, "invite", cleanActor(m[1]))
			setIfEmptyString(d, "qui", cleanActor(m[2]))
			setIfEmptyString(d, "attente", "expiree")
		case reInvitedAccEN.MatchString(content):
			m := reInvitedAccEN.FindStringSubmatch(content)
			setIfEmptyString(d, "invite", cleanActor(m[1]))
			setIfEmptyString(d, "qui", cleanActor(m[2]))
			setIfEmptyString(d, "attente", "acceptee")
		case reInvitedSpawnEN.MatchString(content):
			m := reInvitedSpawnEN.FindStringSubmatch(content)
			setIfEmptyString(d, "invite", cleanActor(m[1]))
			setIfEmptyString(d, "qui", cleanActor(m[2]))
			setIfEmptyString(d, "par", "lancement")
		case reInvitedByEN.MatchString(content):
			m := reInvitedByEN.FindStringSubmatch(content)
			setIfEmptyString(d, "invite", cleanActor(m[1]))
			setIfEmptyString(d, "qui", cleanActor(m[2]))
		case reInvitedByFR.MatchString(content):
			m := reInvitedByFR.FindStringSubmatch(content)
			setIfEmptyString(d, "invite", cleanActor(m[1]))
			setIfEmptyString(d, "qui", cleanActor(m[2]))
		case reJoinedEN.MatchString(content):
			// MessagingService.InviteParticipant writes "<target> joined the thread." with Event="invited".
			m := reJoinedEN.FindStringSubmatch(content)
			setIfEmptyString(d, "invite", cleanActor(m[1]))
		}
	}
	setIfEmptyString(d, "qui", causedBy)
}

func normalizeJoinedEvent(d map[string]any, content, causedBy string) {
	if normalizeGatewayEvent(d, "joined", content) {
		return
	}
	if byStr, _ := d["by"].(string); byStr == "launch" {
		if inv, ok := d["invited"].(string); ok && strings.TrimSpace(inv) != "" {
			setIfEmptyString(d, "qui", inv)
		}
	}
	copyAliasString(d, "qui", "who", "session", "agent")
	if !nonEmptyString(d, "qui") {
		if m := reJoinedEN.FindStringSubmatch(content); m != nil {
			setIfEmptyString(d, "qui", cleanActor(m[1]))
		} else if m := reJoinedFR.FindStringSubmatch(content); m != nil {
			setIfEmptyString(d, "qui", cleanActor(m[1]))
		}
	}
	setIfEmptyString(d, "qui", causedBy)
}

func normalizeRemovedEvent(d map[string]any, content, causedBy string) {
	if normalizeGatewayEvent(d, "removed", content) {
		return
	}
	if byStr, _ := d["by"].(string); !nonEmptyString(d, "par") {
		switch byStr {
		case "availability":
			d["par"] = "disposition"
		case "team":
			d["par"] = "equipe"
		case "departure", "organization":
			d["par"] = "depart"
		case "system":
			d["par"] = "systeme"
		}
	}
	copyAliasString(d, "retire", "removed", "target")
	copyAliasString(d, "qui", "who", "actor")
	copyAliasString(d, "equipe", "team")
	copyAliasString(d, "proprietaire", "owner")

	if !nonEmptyString(d, "retire") {
		switch {
		case reRemovedGoEN.MatchString(content):
			m := reRemovedGoEN.FindStringSubmatch(content)
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			setIfEmptyString(d, "retire", cleanActor(m[2]))
		case reRemovedPyEN.MatchString(content):
			m := reRemovedPyEN.FindStringSubmatch(content)
			setIfEmptyString(d, "retire", cleanActor(m[1]))
			setIfEmptyString(d, "qui", cleanActor(m[2]))
		case reRemovedSysEN.MatchString(content):
			m := reRemovedSysEN.FindStringSubmatch(content)
			setIfEmptyString(d, "retire", cleanActor(m[1]))
			setIfEmptyString(d, "par", "systeme")
		case reRemovedFR.MatchString(content):
			m := reRemovedFR.FindStringSubmatch(content)
			setIfEmptyString(d, "retire", cleanActor(m[1]))
			setIfEmptyString(d, "qui", cleanActor(m[2]))
		}
	}
	setIfEmptyString(d, "qui", causedBy)
}

func normalizeLeftEvent(d map[string]any, content, causedBy string) {
	if auto, ok := d["auto"].(bool); ok && auto {
		return
	}
	copyAliasString(d, "raison", "reason")

	// events-pure.js reads (d.qui || {}).nom for `left`.
	var who string
	if qm, ok := d["qui"].(map[string]any); ok {
		if nom, ok := qm["nom"].(string); ok {
			who = strings.TrimSpace(nom)
		}
	} else if qs, ok := d["qui"].(string); ok && strings.TrimSpace(qs) != "" {
		who = strings.TrimSpace(qs)
	}
	if who == "" {
		if ws, ok := d["who"].(string); ok && strings.TrimSpace(ws) != "" {
			who = strings.TrimSpace(ws)
		}
	}
	if who == "" {
		if m := reLeftEN.FindStringSubmatch(content); m != nil {
			who = cleanActor(m[1])
			setIfEmptyString(d, "raison", m[2])
		} else if m := reLeftFR.FindStringSubmatch(content); m != nil {
			who = cleanActor(m[1])
			setIfEmptyString(d, "raison", m[2])
		}
	}
	if who == "" {
		who = causedBy
	}
	if who != "" {
		d["qui"] = map[string]any{"nom": who}
	}
}

func normalizeEndRequestedEvent(d map[string]any, content, causedBy string) {
	copyAliasString(d, "qui", "who", "requester")
	if !nonEmptyString(d, "qui") || !nonEmptyString(d, "session") {
		if m := reEndReqEN.FindStringSubmatch(content); m != nil {
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			setIfEmptyString(d, "session", strings.TrimSpace(m[2]))
		}
	}
	setIfEmptyString(d, "qui", causedBy)
}

func normalizeEndDoneEvent(d map[string]any, content string) {
	if !nonEmptyString(d, "session") {
		if m := reEndDoneEN.FindStringSubmatch(content); m != nil {
			setIfEmptyString(d, "session", strings.TrimSpace(m[1]))
		}
	}
}

func normalizeEndFailedEvent(d map[string]any, content string) {
	copyAliasString(d, "raison", "reason")
	if !nonEmptyString(d, "session") || !nonEmptyString(d, "raison") {
		if m := reEndFailEN.FindStringSubmatch(content); m != nil {
			setIfEmptyString(d, "session", strings.TrimSpace(m[1]))
			setIfEmptyString(d, "raison", strings.TrimSpace(m[2]))
		}
	}
}

func normalizeClosedEvent(d map[string]any, content, causedBy string) {
	copyAliasString(d, "qui", "who", "actor")
	if !nonEmptyString(d, "qui") || !nonEmptyString(d, "conclusion") {
		switch {
		case reClosedByEN.MatchString(content):
			m := reClosedByEN.FindStringSubmatch(content)
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			setIfEmptyString(d, "conclusion", m[2])
		case reClosedShortEN.MatchString(content):
			m := reClosedShortEN.FindStringSubmatch(content)
			setIfEmptyString(d, "qui", cleanActor(m[1]))
		case reClosedSimpleEN.MatchString(content):
			m := reClosedSimpleEN.FindStringSubmatch(content)
			setIfEmptyString(d, "conclusion", m[1])
		case reClosedByFR.MatchString(content):
			m := reClosedByFR.FindStringSubmatch(content)
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			setIfEmptyString(d, "conclusion", m[2])
		case reClosedShortFR.MatchString(content):
			m := reClosedShortFR.FindStringSubmatch(content)
			setIfEmptyString(d, "qui", cleanActor(m[1]))
		}
	}
	setIfEmptyString(d, "qui", causedBy)
}

func normalizeClosedColdEvent(d map[string]any, content string) {
	copyAliasAny(d, "jours", "days")
	if _, ok := d["jours"]; !ok {
		if m := reClosedColdEN.FindStringSubmatch(content); m != nil {
			if n, err := strconv.Atoi(m[1]); err == nil {
				d["jours"] = n
			}
		} else if m := reClosedColdFR.FindStringSubmatch(content); m != nil {
			if n, err := strconv.Atoi(m[1]); err == nil {
				d["jours"] = n
			}
		}
	}
}

func normalizeReopenedEvent(d map[string]any, content, causedBy string) {
	copyAliasString(d, "qui", "who", "actor")
	copyAliasString(d, "motif", "reason")
	if !nonEmptyString(d, "qui") || !nonEmptyString(d, "motif") {
		switch {
		case reReopenedByEN.MatchString(content):
			m := reReopenedByEN.FindStringSubmatch(content)
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			setIfEmptyString(d, "motif", m[2])
		case reReopenedSimpEN.MatchString(content):
			m := reReopenedSimpEN.FindStringSubmatch(content)
			setIfEmptyString(d, "motif", m[1])
		case reReopenedByFR.MatchString(content):
			m := reReopenedByFR.FindStringSubmatch(content)
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			setIfEmptyString(d, "motif", m[2])
		}
	}
	setIfEmptyString(d, "qui", causedBy)
}

func normalizeRenamedEvent(d map[string]any, content, causedBy string) {
	copyAliasString(d, "qui", "who", "actor")
	copyAliasString(d, "ancien", "old")
	copyAliasString(d, "nouveau", "new")
	if !nonEmptyString(d, "qui") || (!nonEmptyString(d, "session") && (!nonEmptyString(d, "ancien") || !nonEmptyString(d, "nouveau"))) {
		switch {
		case reRenamedThreadEN.MatchString(content):
			m := reRenamedThreadEN.FindStringSubmatch(content)
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			setIfEmptyString(d, "ancien", cleanQuoted(m[2]))
			setIfEmptyString(d, "nouveau", cleanQuoted(m[3]))
		case reRenamedThreadFR.MatchString(content):
			m := reRenamedThreadFR.FindStringSubmatch(content)
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			setIfEmptyString(d, "ancien", cleanQuoted(m[2]))
			setIfEmptyString(d, "nouveau", cleanQuoted(m[3]))
		case reRenamedSessEN.MatchString(content):
			m := reRenamedSessEN.FindStringSubmatch(content)
			setIfEmptyString(d, "session", strings.TrimSpace(m[1]))
			setIfEmptyString(d, "role", cleanQuoted(m[2]))
			setIfEmptyString(d, "qui", cleanActor(m[3]))
		case reRenamedSessFR.MatchString(content):
			m := reRenamedSessFR.FindStringSubmatch(content)
			setIfEmptyString(d, "session", strings.TrimSpace(m[1]))
			setIfEmptyString(d, "role", cleanQuoted(m[2]))
			setIfEmptyString(d, "qui", cleanActor(m[3]))
		}
	}
	setIfEmptyString(d, "qui", causedBy)
}

func normalizeBlockStatusEvent(d map[string]any, content, causedBy string) {
	copyAliasString(d, "qui", "who", "actor")
	copyAliasString(d, "extrait", "excerpt")
	copyAliasString(d, "statut", "status")
	copyAliasString(d, "libelle", "label")
	copyAliasAny(d, "bloc", "block")
	if !nonEmptyString(d, "qui") || !nonEmptyString(d, "extrait") {
		if m := reBlockStatusEN.FindStringSubmatch(content); m != nil {
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			setIfEmptyString(d, "extrait", cleanQuoted(m[2]))
			setIfEmptyString(d, "libelle", m[3])
			if _, ok := d["bloc"]; !ok {
				if n, err := strconv.Atoi(m[4]); err == nil {
					d["bloc"] = n
				}
			}
			setIfEmptyString(d, "titre", cleanQuoted(m[5]))
		} else if m := reBlockStatusFR.FindStringSubmatch(content); m != nil {
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			setIfEmptyString(d, "extrait", cleanQuoted(m[2]))
			setIfEmptyString(d, "libelle", m[3])
			if _, ok := d["bloc"]; !ok {
				if n, err := strconv.Atoi(m[4]); err == nil {
					d["bloc"] = n
				}
			}
			setIfEmptyString(d, "titre", cleanQuoted(m[5]))
		}
	}
	setIfEmptyString(d, "qui", causedBy)
}

func normalizeBlockRemarkEvent(d map[string]any, content, causedBy string) {
	copyAliasString(d, "qui", "who", "actor")
	copyAliasString(d, "extrait", "excerpt")
	copyAliasAny(d, "bloc", "block")
	if !nonEmptyString(d, "qui") || !nonEmptyString(d, "extrait") {
		if m := reBlockRemarkEN.FindStringSubmatch(content); m != nil {
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			setIfEmptyString(d, "extrait", cleanQuoted(m[2]))
			if _, ok := d["bloc"]; !ok {
				if n, err := strconv.Atoi(m[3]); err == nil {
					d["bloc"] = n
				}
			}
			setIfEmptyString(d, "titre", cleanQuoted(m[4]))
		} else if m := reBlockRemarkFR.FindStringSubmatch(content); m != nil {
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			setIfEmptyString(d, "extrait", cleanQuoted(m[2]))
			if _, ok := d["bloc"]; !ok {
				if n, err := strconv.Atoi(m[3]); err == nil {
					d["bloc"] = n
				}
			}
			setIfEmptyString(d, "titre", cleanQuoted(m[4]))
		}
	}
	setIfEmptyString(d, "qui", causedBy)
}

func normalizeDocumentRemarkEvent(d map[string]any, content, causedBy string) {
	copyAliasString(d, "qui", "who", "actor")
	copyAliasString(d, "titre", "title")
	if !nonEmptyString(d, "qui") || !nonEmptyString(d, "titre") {
		if m := reDocRemarkEN.FindStringSubmatch(content); m != nil {
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			setIfEmptyString(d, "titre", cleanQuoted(m[2]))
		} else if m := reDocRemarkFR.FindStringSubmatch(content); m != nil {
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			setIfEmptyString(d, "titre", cleanQuoted(m[2]))
		}
	}
	setIfEmptyString(d, "qui", causedBy)
}

func normalizeWakeEvent(d map[string]any, content, causedBy string) {
	copyAliasString(d, "qui", "who")
	copyAliasString(d, "texte", "text", "body")
	copyAliasString(d, "raison", "reason")
	if !nonEmptyString(d, "quoi") {
		if what, ok := d["what"].(string); ok {
			switch strings.ToLower(strings.TrimSpace(what)) {
			case "set", "pose":
				d["quoi"] = "pose"
			case "stop", "stopped", "arret":
				d["quoi"] = "arret"
			}
		} else if nonEmptyString(d, "raison") {
			d["quoi"] = "arret"
		}
	}
	if _, ok := d["n"]; !ok {
		switch {
		case reWakeSetEN.MatchString(content):
			m := reWakeSetEN.FindStringSubmatch(content)
			if n, err := strconv.Atoi(m[1]); err == nil {
				d["n"] = n
			}
			setIfEmptyString(d, "quoi", "pose")
			setIfEmptyString(d, "qui", cleanActor(m[2]))
			setIfEmptyString(d, "texte", m[3])
			setIfEmptyString(d, "cadence", m[4])
		case reWakeStopEN.MatchString(content):
			m := reWakeStopEN.FindStringSubmatch(content)
			if n, err := strconv.Atoi(m[1]); err == nil {
				d["n"] = n
			}
			setIfEmptyString(d, "quoi", "arret")
			setIfEmptyString(d, "raison", m[2])
		case reWakeWithdrawnEN.MatchString(content):
			m := reWakeWithdrawnEN.FindStringSubmatch(content)
			if n, err := strconv.Atoi(m[1]); err == nil {
				d["n"] = n
			}
			setIfEmptyString(d, "quoi", "arret")
			setIfEmptyString(d, "raison", "withdrawn")
		case reWakeOccEN.MatchString(content):
			m := reWakeOccEN.FindStringSubmatch(content)
			if n, err := strconv.Atoi(m[1]); err == nil {
				d["n"] = n
			}
			setIfEmptyString(d, "texte", m[2])
		}
	}
	setIfEmptyString(d, "qui", causedBy)
}

func normalizeQuestionClosedEvent(d map[string]any, content, causedBy string) {
	copyAliasString(d, "qui", "who", "actor")
	copyAliasAny(d, "demande", "request_id")
	if !nonEmptyString(d, "qui") {
		if m := reQuestionClosedEN.FindStringSubmatch(content); m != nil {
			if _, ok := d["demande"]; !ok {
				if id, err := strconv.ParseInt(m[1], 10, 64); err == nil {
					d["demande"] = id
				}
			}
			setIfEmptyString(d, "qui", cleanActor(m[2]))
		} else if m := reQuestionClosedFR.FindStringSubmatch(content); m != nil {
			if _, ok := d["demande"]; !ok {
				if id, err := strconv.ParseInt(m[1], 10, 64); err == nil {
					d["demande"] = id
				}
			}
			setIfEmptyString(d, "qui", cleanActor(m[2]))
		}
	}
	setIfEmptyString(d, "qui", causedBy)
}

func normalizeRequestWithdrawnEvent(d map[string]any, content, causedBy string) {
	copyAliasString(d, "qui", "who", "actor")
	copyAliasString(d, "raison", "reason")
	copyAliasAny(d, "demande", "request_id")
	if !nonEmptyString(d, "qui") {
		switch {
		case reReqWithdrawnGoEN.MatchString(content):
			m := reReqWithdrawnGoEN.FindStringSubmatch(content)
			setIfEmptyString(d, "qui", cleanActor(m[1]))
			if _, ok := d["demande"]; !ok {
				if id, err := strconv.ParseInt(m[2], 10, 64); err == nil {
					d["demande"] = id
				}
			}
			setIfEmptyString(d, "raison", m[3])
		case reReqWithdrawnPyEN.MatchString(content):
			m := reReqWithdrawnPyEN.FindStringSubmatch(content)
			if _, ok := d["demande"]; !ok {
				if id, err := strconv.ParseInt(m[1], 10, 64); err == nil {
					d["demande"] = id
				}
			}
			setIfEmptyString(d, "qui", cleanActor(m[2]))
			setIfEmptyString(d, "raison", m[3])
		case reReqWithdrawnFR.MatchString(content):
			m := reReqWithdrawnFR.FindStringSubmatch(content)
			if _, ok := d["demande"]; !ok {
				if id, err := strconv.ParseInt(m[1], 10, 64); err == nil {
					d["demande"] = id
				}
			}
			setIfEmptyString(d, "qui", cleanActor(m[2]))
			setIfEmptyString(d, "raison", m[3])
		}
	}
	setIfEmptyString(d, "qui", causedBy)
}

func normalizeMandateEvent(d map[string]any, content, causedBy string) {
	copyAliasString(d, "qui", "who", "holder")
	if !nonEmptyString(d, "qui") {
		if m := reMandateEN.FindStringSubmatch(content); m != nil {
			setIfEmptyString(d, "qui", cleanActor(m[1]))
		} else if m := reMandateFR.FindStringSubmatch(content); m != nil {
			setIfEmptyString(d, "qui", cleanActor(m[1]))
		}
	}
	setIfEmptyString(d, "qui", causedBy)
}

func hasRequiredEventFields(ev string, d map[string]any) bool {
	if par, _ := d["par"].(string); par == "passerelle" && (ev == "invited" || ev == "joined" || ev == "removed") {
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

	switch ev {
	case "document":
		return nonEmptyString(d, "qui") && nonEmptyString(d, "titre")
	case "opened":
		return nonEmptyString(d, "qui")
	case "goal":
		return nonEmptyString(d, "qui") && nonEmptyString(d, "but")
	case "launch":
		return nonEmptyString(d, "qui")
	case "launch_done":
		return true
	case "launch_failed":
		return nonEmptyString(d, "raison")
	case "invited":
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
	case "joined":
		return nonEmptyString(d, "qui")
	case "removed":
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
	case "left":
		if auto, ok := d["auto"].(bool); ok && auto {
			return true
		}
		qm, ok := d["qui"].(map[string]any)
		if !ok {
			return false
		}
		nom, ok := qm["nom"].(string)
		return ok && strings.TrimSpace(nom) != ""
	case "end_requested":
		return nonEmptyString(d, "qui") && nonEmptyString(d, "session")
	case "end_done":
		return nonEmptyString(d, "session")
	case "end_failed":
		return nonEmptyString(d, "session") && nonEmptyString(d, "raison")
	case "closed":
		return nonEmptyString(d, "qui")
	case "closed_cold":
		v, ok := d["jours"]
		return ok && v != nil
	case "reopened":
		return nonEmptyString(d, "qui") && nonEmptyString(d, "motif")
	case "renamed":
		if _, hasAccess := d["acces"]; hasAccess {
			return false
		}
		if _, hasSess := d["session"]; hasSess {
			return nonEmptyString(d, "session") && nonEmptyString(d, "role") && nonEmptyString(d, "qui")
		}
		return nonEmptyString(d, "qui") && nonEmptyString(d, "ancien") && nonEmptyString(d, "nouveau")
	case "block_status":
		return nonEmptyString(d, "qui") && nonEmptyString(d, "extrait")
	case "block_remark":
		return nonEmptyString(d, "qui") && nonEmptyString(d, "extrait")
	case "document_remark":
		return nonEmptyString(d, "qui") && nonEmptyString(d, "titre")
	case "wake":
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
	case "question_closed":
		return nonEmptyString(d, "qui")
	case "request_withdrawn":
		return nonEmptyString(d, "qui")
	case "mandate":
		return nonEmptyString(d, "qui")
	case "secret_for_human":
		v, ok := d["secret_id"]
		return ok && v != nil && nonEmptyString(d, "label")
	default:
		return true
	}
}
