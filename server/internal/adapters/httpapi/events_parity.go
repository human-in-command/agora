package httpapi

import (
	"maps"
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
		if span, ok := parseGatewaySoonSpan(content); ok {
			d["dans"] = span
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
		if qui, n, titre, ok := parseDocActorFiles(line); ok {
			setIfEmptyString(d, "qui", cleanActor(qui))
			setIfEmptyString(d, "titre", cleanQuoted(titre))
			if _, has := d["fichiers"]; !has {
				if v, err := strconv.Atoi(n); err == nil && v > 0 {
					d["fichiers"] = v
				}
			}
		} else if qui, titre, v, ok := parseDocActorUpdated(line); ok {
			setIfEmptyString(d, "qui", cleanActor(qui))
			setIfEmptyString(d, "titre", cleanQuoted(titre))
			if _, has := d["version"]; !has {
				if num, err := strconv.Atoi(v); err == nil {
					d["version"] = num
				}
			}
		} else if qui, titre, ok := parseDocActorTitled(line, "finished with", "a fini avec"); ok {
			setIfEmptyString(d, "qui", cleanActor(qui))
			setIfEmptyString(d, "titre", cleanQuoted(titre))
			setIfEmptyString(d, "archive_doc", "archiver")
			d["fini"] = true
		} else if qui, titre, ok := parseDocActorTitled(line, "archived", "a archivé"); ok {
			setIfEmptyString(d, "qui", cleanActor(qui))
			setIfEmptyString(d, "titre", cleanQuoted(titre))
			setIfEmptyString(d, "archive_doc", "archiver")
		} else if qui, titre, ok := parseDocActorTitled(line, "restored", "a restauré"); ok {
			setIfEmptyString(d, "qui", cleanActor(qui))
			setIfEmptyString(d, "titre", cleanQuoted(titre))
			setIfEmptyString(d, "archive_doc", "restaurer")
		} else if qui, titre, ok := parseDocActorTitled(line, "pinned", "a épinglé"); ok {
			setIfEmptyString(d, "qui", cleanActor(qui))
			setIfEmptyString(d, "titre", cleanQuoted(titre))
			setIfEmptyString(d, "epingle_doc", "epingler")
		} else if qui, titre, ok := parseDocActorTitled(line, "unpinned", "a désépinglé"); ok {
			setIfEmptyString(d, "qui", cleanActor(qui))
			setIfEmptyString(d, "titre", cleanQuoted(titre))
			setIfEmptyString(d, "epingle_doc", "desepingler")
		} else if qui, titre, resume, ok := parseDocFeedback(line); ok {
			setIfEmptyString(d, "qui", cleanActor(qui))
			setIfEmptyString(d, "titre", cleanQuoted(titre))
			d["retours"] = true
			setIfEmptyString(d, "resume", resume)
		} else if titre, qui, _, ok := parseDocHeadTitledBy(line,
			[]string{"Deck", "Dossier", "Cahier"}, []string{"opened by", "ouvert par"}); ok {
			setIfEmptyString(d, "titre", cleanQuoted(titre))
			setIfEmptyString(d, "qui", cleanActor(qui))
			d["travail"] = true
		} else if titre, qui, verb, ok := parseDocHeadTitledBy(line,
			[]string{"Document"},
			[]string{"deleted by", "supprimé par", "deposited by guest", "deposited by", "déposé par"}); ok {
			setIfEmptyString(d, "titre", cleanQuoted(titre))
			setIfEmptyString(d, "qui", cleanActor(qui))
			if verb == "deleted by" || verb == "supprimé par" {
				d["supprime"] = true
			}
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
		if qui, lancement, hors, avec, ok := parseOpenedLine(content); ok {
			setIfEmptyString(d, "qui", cleanActor(qui))
			if lancement {
				d["lancement"] = true
			}
			if hors {
				d["hors"] = true
			}
			if avec != "" {
				if _, has := d["avec"]; !has {
					d["avec"] = splitCommaList(avec)
				}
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
		if qui, but, ancien, ok := parseGoalLine(content); ok {
			setIfEmptyString(d, "qui", cleanActor(qui))
			setIfEmptyString(d, "but", cleanQuoted(but))
			setIfEmptyString(d, "ancien", cleanQuoted(ancien))
		} else if rest, ok := cutLit(content, "Thread goal set:"); ok && trimProse(rest) != "" {
			setIfEmptyString(d, "but", trimProse(rest))
		}
	}
	setIfEmptyString(d, "qui", causedBy)
}

func normalizeLaunchEvent(d map[string]any, content, causedBy string) {
	copyAliasString(d, "qui", "who", "requester")
	if !nonEmptyString(d, "qui") {
		if qui, role, ok := parseLaunchReqLine(content); ok {
			setIfEmptyString(d, "qui", cleanActor(qui))
			setIfEmptyString(d, "role", cleanQuoted(role))
		}
	}
	setIfEmptyString(d, "qui", causedBy)
}

func normalizeLaunchDoneEvent(d map[string]any, content string) {
	if !nonEmptyString(d, "machine") {
		if machine, ok := parseLaunchDoneMachine(content); ok {
			setIfEmptyString(d, "machine", machine)
		}
	}
}

func normalizeLaunchFailedEvent(d map[string]any, content string) {
	copyAliasString(d, "raison", "reason")
	if !nonEmptyString(d, "raison") {
		if machine, raison, ok := parseLaunchFailLine(content); ok {
			setIfEmptyString(d, "machine", machine)
			setIfEmptyString(d, "raison", raison)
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
		if invite, qui, ok := parseInvitedExpLine(content); ok {
			setIfEmptyString(d, "invite", cleanActor(invite))
			setIfEmptyString(d, "qui", cleanActor(qui))
			setIfEmptyString(d, "attente", "expiree")
		} else if invite, qui, ok := parseInvitedAccLine(content); ok {
			setIfEmptyString(d, "invite", cleanActor(invite))
			setIfEmptyString(d, "qui", cleanActor(qui))
			setIfEmptyString(d, "attente", "acceptee")
		} else if invite, qui, ok := parseInvitedSpawnLine(content); ok {
			setIfEmptyString(d, "invite", cleanActor(invite))
			setIfEmptyString(d, "qui", cleanActor(qui))
			setIfEmptyString(d, "par", "lancement")
		} else if invite, qui, ok := parseInvitedByLine(content); ok {
			setIfEmptyString(d, "invite", cleanActor(invite))
			setIfEmptyString(d, "qui", cleanActor(qui))
		} else if invite, ok := parseJoinedLine(content); ok {
			// MessagingService.InviteParticipant writes "<target> joined the thread." with Event="invited".
			setIfEmptyString(d, "invite", cleanActor(invite))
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
		if qui, ok := parseJoinedLine(content); ok {
			setIfEmptyString(d, "qui", cleanActor(qui))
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
		if qui, retire, ok := parseRemovedGoLine(content); ok {
			setIfEmptyString(d, "qui", cleanActor(qui))
			setIfEmptyString(d, "retire", cleanActor(retire))
		} else if retire, qui, ok := parseRemovedForeignLine(content); ok {
			setIfEmptyString(d, "retire", cleanActor(retire))
			setIfEmptyString(d, "qui", cleanActor(qui))
		} else if retire, ok := parseRemovedSysLine(content); ok {
			setIfEmptyString(d, "retire", cleanActor(retire))
			setIfEmptyString(d, "par", "systeme")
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
		if qui, raison, ok := parseLeftLine(content); ok {
			who = cleanActor(qui)
			setIfEmptyString(d, "raison", raison)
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
		if qui, session, ok := parseEndReqLine(content); ok {
			setIfEmptyString(d, "qui", cleanActor(qui))
			setIfEmptyString(d, "session", session)
		}
	}
	setIfEmptyString(d, "qui", causedBy)
}

func normalizeEndDoneEvent(d map[string]any, content string) {
	if !nonEmptyString(d, "session") {
		if session, ok := parseEndDoneSession(content); ok {
			setIfEmptyString(d, "session", session)
		}
	}
}

func normalizeEndFailedEvent(d map[string]any, content string) {
	copyAliasString(d, "raison", "reason")
	if !nonEmptyString(d, "session") || !nonEmptyString(d, "raison") {
		if session, raison, ok := parseEndFailLine(content); ok {
			setIfEmptyString(d, "session", session)
			setIfEmptyString(d, "raison", raison)
		}
	}
}

func normalizeClosedEvent(d map[string]any, content, causedBy string) {
	copyAliasString(d, "qui", "who", "actor")
	if !nonEmptyString(d, "qui") || !nonEmptyString(d, "conclusion") {
		if qui, conclusion, ok := parseClosedLine(content); ok {
			setIfEmptyString(d, "qui", cleanActor(qui))
			setIfEmptyString(d, "conclusion", conclusion)
		} else if qui, ok := parseClosedShortLine(content); ok {
			setIfEmptyString(d, "qui", cleanActor(qui))
		} else if rest, ok := cutLit(content, "Thread closed:"); ok && trimProse(rest) != "" {
			setIfEmptyString(d, "conclusion", trimProse(rest))
		}
	}
	setIfEmptyString(d, "qui", causedBy)
}

func normalizeClosedColdEvent(d map[string]any, content string) {
	copyAliasAny(d, "jours", "days")
	if _, ok := d["jours"]; !ok {
		if digits, ok := parseClosedColdDays(content); ok {
			if n, err := strconv.Atoi(digits); err == nil {
				d["jours"] = n
			}
		}
	}
}

func normalizeReopenedEvent(d map[string]any, content, causedBy string) {
	copyAliasString(d, "qui", "who", "actor")
	copyAliasString(d, "motif", "reason")
	if !nonEmptyString(d, "qui") || !nonEmptyString(d, "motif") {
		if qui, motif, ok := parseReopenedLine(content); ok {
			setIfEmptyString(d, "qui", cleanActor(qui))
			setIfEmptyString(d, "motif", motif)
		}
	}
	setIfEmptyString(d, "qui", causedBy)
}

func normalizeRenamedEvent(d map[string]any, content, causedBy string) {
	copyAliasString(d, "qui", "who", "actor")
	copyAliasString(d, "ancien", "old")
	copyAliasString(d, "nouveau", "new")
	if !nonEmptyString(d, "qui") || (!nonEmptyString(d, "session") && (!nonEmptyString(d, "ancien") || !nonEmptyString(d, "nouveau"))) {
		if qui, ancien, nouveau, ok := parseRenamedThreadLine(content); ok {
			setIfEmptyString(d, "qui", cleanActor(qui))
			setIfEmptyString(d, "ancien", cleanQuoted(ancien))
			setIfEmptyString(d, "nouveau", cleanQuoted(nouveau))
		} else if session, role, qui, ok := parseRenamedSessionLine(content); ok {
			setIfEmptyString(d, "session", session)
			setIfEmptyString(d, "role", cleanQuoted(role))
			setIfEmptyString(d, "qui", cleanActor(qui))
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
		if qui, extrait, libelle, bloc, titre, ok := parseBlockStatusLine(content); ok {
			setIfEmptyString(d, "qui", cleanActor(qui))
			setIfEmptyString(d, "extrait", cleanQuoted(extrait))
			setIfEmptyString(d, "libelle", libelle)
			if _, has := d["bloc"]; !has {
				if n, err := strconv.Atoi(bloc); err == nil {
					d["bloc"] = n
				}
			}
			setIfEmptyString(d, "titre", cleanQuoted(titre))
		}
	}
	setIfEmptyString(d, "qui", causedBy)
}

func normalizeBlockRemarkEvent(d map[string]any, content, causedBy string) {
	copyAliasString(d, "qui", "who", "actor")
	copyAliasString(d, "extrait", "excerpt")
	copyAliasAny(d, "bloc", "block")
	if !nonEmptyString(d, "qui") || !nonEmptyString(d, "extrait") {
		if qui, extrait, bloc, titre, ok := parseBlockRemarkLine(content); ok {
			setIfEmptyString(d, "qui", cleanActor(qui))
			setIfEmptyString(d, "extrait", cleanQuoted(extrait))
			if _, has := d["bloc"]; !has {
				if n, err := strconv.Atoi(bloc); err == nil {
					d["bloc"] = n
				}
			}
			setIfEmptyString(d, "titre", cleanQuoted(titre))
		}
	}
	setIfEmptyString(d, "qui", causedBy)
}

func normalizeDocumentRemarkEvent(d map[string]any, content, causedBy string) {
	copyAliasString(d, "qui", "who", "actor")
	copyAliasString(d, "titre", "title")
	if !nonEmptyString(d, "qui") || !nonEmptyString(d, "titre") {
		if qui, titre, ok := parseDocRemarkLine(content); ok {
			setIfEmptyString(d, "qui", cleanActor(qui))
			setIfEmptyString(d, "titre", cleanQuoted(titre))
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
		if n, qui, texte, cadence, ok := parseWakeSetLine(content); ok {
			if num, err := strconv.Atoi(n); err == nil {
				d["n"] = num
			}
			setIfEmptyString(d, "quoi", "pose")
			setIfEmptyString(d, "qui", cleanActor(qui))
			setIfEmptyString(d, "texte", texte)
			setIfEmptyString(d, "cadence", cadence)
		} else if n, raison, ok := parseWakeStopLine(content); ok {
			if num, err := strconv.Atoi(n); err == nil {
				d["n"] = num
			}
			setIfEmptyString(d, "quoi", "arret")
			setIfEmptyString(d, "raison", raison)
		} else if n, ok := parseWakeWithdrawnLine(content); ok {
			if num, err := strconv.Atoi(n); err == nil {
				d["n"] = num
			}
			setIfEmptyString(d, "quoi", "arret")
			setIfEmptyString(d, "raison", "withdrawn")
		} else if n, texte, ok := parseWakeOccLine(content); ok {
			if num, err := strconv.Atoi(n); err == nil {
				d["n"] = num
			}
			setIfEmptyString(d, "texte", texte)
		}
	}
	setIfEmptyString(d, "qui", causedBy)
}

func normalizeQuestionClosedEvent(d map[string]any, content, causedBy string) {
	copyAliasString(d, "qui", "who", "actor")
	copyAliasAny(d, "demande", "request_id")
	if !nonEmptyString(d, "qui") {
		if id, qui, ok := parseQuestionClosedLine(content); ok {
			if _, has := d["demande"]; !has {
				if num, err := strconv.ParseInt(id, 10, 64); err == nil {
					d["demande"] = num
				}
			}
			setIfEmptyString(d, "qui", cleanActor(qui))
		}
	}
	setIfEmptyString(d, "qui", causedBy)
}

func normalizeRequestWithdrawnEvent(d map[string]any, content, causedBy string) {
	copyAliasString(d, "qui", "who", "actor")
	copyAliasString(d, "raison", "reason")
	copyAliasAny(d, "demande", "request_id")
	if !nonEmptyString(d, "qui") {
		if qui, id, raison, ok := parseReqWithdrawnGoLine(content); ok {
			setIfEmptyString(d, "qui", cleanActor(qui))
			if _, has := d["demande"]; !has {
				if num, err := strconv.ParseInt(id, 10, 64); err == nil {
					d["demande"] = num
				}
			}
			setIfEmptyString(d, "raison", raison)
		} else if id, qui, raison, ok := parseReqWithdrawnForeignLine(content); ok {
			if _, has := d["demande"]; !has {
				if num, err := strconv.ParseInt(id, 10, 64); err == nil {
					d["demande"] = num
				}
			}
			setIfEmptyString(d, "qui", cleanActor(qui))
			setIfEmptyString(d, "raison", raison)
		}
	}
	setIfEmptyString(d, "qui", causedBy)
}

func normalizeMandateEvent(d map[string]any, content, causedBy string) {
	copyAliasString(d, "qui", "who", "holder")
	if !nonEmptyString(d, "qui") {
		if qui, ok := parseMandateLine(content); ok {
			setIfEmptyString(d, "qui", cleanActor(qui))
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
