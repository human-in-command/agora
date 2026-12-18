package httpapi

import (
	"strconv"
)

func normalizeDocumentEvent(d eventData, content, causedBy string) {
	copyAliasString(d, "qui", "who", "actor")
	copyAliasString(d, "titre", "title")
	copyAliasAny(d, "fichiers", "files")
	copyAliasAny(d, "travail", "deck")
	copyAliasAny(d, "retours", "feedback")
	copyAliasString(d, "resume", "summary")
	copyAliasAny(d, "fini", "done")
	copyAliasAny(d, "supprime", "deleted")
	copyAliasString(d, "destinataire", "audience")

	if !nonEmptyString(d, "qui") || !nonEmptyString(d, "titre") {
		fillDocumentFromLine(d, firstLine(content))
	}
	setIfEmptyString(d, "qui", causedBy)
}

// documentLineFillers read the line of a document event, in order: the first
// that recognizes it fills the payload and the others are not tried.
var documentLineFillers = []func(d eventData, line string) bool{
	fillDocumentFiles,
	fillDocumentUpdated,
	fillDocumentFinished,
	fillDocumentArchiveAction,
	fillDocumentFeedback,
	fillDocumentOpened,
	fillDocumentDeleted,
}

// fillDocumentFromLine fills what the payload of a document event lacks from
// the text of its line.
func fillDocumentFromLine(d eventData, line string) {
	for _, fill := range documentLineFillers {
		if fill(d, line) {
			return
		}
	}
}

// setDocumentActorTitle sets who did what to which document.
func setDocumentActorTitle(d eventData, qui, titre string) {
	setIfEmptyString(d, "qui", cleanActor(qui))
	setIfEmptyString(d, "titre", cleanQuoted(titre))
}

func fillDocumentFiles(d eventData, line string) bool {
	qui, n, titre, ok := parseDocActorFiles(line)
	if !ok {
		return false
	}
	setDocumentActorTitle(d, qui, titre)
	if _, has := d["fichiers"]; !has {
		if v, err := strconv.Atoi(n); err == nil && v > 0 {
			d["fichiers"] = v
		}
	}
	return true
}

func fillDocumentUpdated(d eventData, line string) bool {
	qui, titre, v, ok := parseDocActorUpdated(line)
	if !ok {
		return false
	}
	setDocumentActorTitle(d, qui, titre)
	if _, has := d["version"]; !has {
		if num, err := strconv.Atoi(v); err == nil {
			d["version"] = num
		}
	}
	return true
}

func fillDocumentFinished(d eventData, line string) bool {
	qui, titre, ok := parseDocActorTitled(line, "finished with", "a fini avec")
	if !ok {
		return false
	}
	setDocumentActorTitle(d, qui, titre)
	setIfEmptyString(d, "archive_doc", "archiver")
	d["fini"] = true
	return true
}

// documentArchiveActions are the verbs that archive, restore, pin or unpin a
// document: the verb in English and French, the key they set and its value.
var documentArchiveActions = []struct{ en, fr, key, value string }{
	{"archived", "a archivé", "archive_doc", "archiver"},
	{"restored", "a restauré", "archive_doc", "restaurer"},
	{"pinned", "a épinglé", "epingle_doc", "epingler"},
	{"unpinned", "a désépinglé", "epingle_doc", "desepingler"},
}

func fillDocumentArchiveAction(d eventData, line string) bool {
	for _, a := range documentArchiveActions {
		if qui, titre, ok := parseDocActorTitled(line, a.en, a.fr); ok {
			setDocumentActorTitle(d, qui, titre)
			setIfEmptyString(d, a.key, a.value)
			return true
		}
	}
	return false
}

func fillDocumentFeedback(d eventData, line string) bool {
	qui, titre, resume, ok := parseDocFeedback(line)
	if !ok {
		return false
	}
	setDocumentActorTitle(d, qui, titre)
	d["retours"] = true
	setIfEmptyString(d, "resume", resume)
	return true
}

func fillDocumentOpened(d eventData, line string) bool {
	titre, qui, _, ok := parseDocHeadTitledBy(line,
		[]string{"Deck", "Dossier", "Cahier"}, []string{"opened by", "ouvert par"})
	if !ok {
		return false
	}
	setIfEmptyString(d, "titre", cleanQuoted(titre))
	setIfEmptyString(d, "qui", cleanActor(qui))
	d["travail"] = true
	return true
}

func fillDocumentDeleted(d eventData, line string) bool {
	titre, qui, verb, ok := parseDocHeadTitledBy(line,
		[]string{"Document"},
		[]string{"deleted by", "supprimé par", "deposited by guest", "deposited by", "déposé par"})
	if !ok {
		return false
	}
	setIfEmptyString(d, "titre", cleanQuoted(titre))
	setIfEmptyString(d, "qui", cleanActor(qui))
	if verb == "deleted by" || verb == "supprimé par" {
		d["supprime"] = true
	}
	return true
}

func normalizeBlockStatusEvent(d eventData, content, causedBy string) {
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

func normalizeBlockRemarkEvent(d eventData, content, causedBy string) {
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

func normalizeDocumentRemarkEvent(d eventData, content, causedBy string) {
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
