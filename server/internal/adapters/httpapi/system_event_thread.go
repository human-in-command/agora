package httpapi

import (
	"strconv"
)

func normalizeOpenedEvent(d eventData, content, causedBy string) {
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

func normalizeGoalEvent(d eventData, content, causedBy string) {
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

func normalizeClosedEvent(d eventData, content, causedBy string) {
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

func normalizeClosedColdEvent(d eventData, content string) {
	copyAliasAny(d, "jours", "days")
	if _, ok := d["jours"]; !ok {
		if digits, ok := parseClosedColdDays(content); ok {
			if n, err := strconv.Atoi(digits); err == nil {
				d["jours"] = n
			}
		}
	}
}

func normalizeReopenedEvent(d eventData, content, causedBy string) {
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

func normalizeRenamedEvent(d eventData, content, causedBy string) {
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

func normalizeMandateEvent(d eventData, content, causedBy string) {
	copyAliasString(d, "qui", "who", "holder")
	if !nonEmptyString(d, "qui") {
		if qui, ok := parseMandateLine(content); ok {
			setIfEmptyString(d, "qui", cleanActor(qui))
		}
	}
	setIfEmptyString(d, "qui", causedBy)
}

func normalizeQuestionClosedEvent(d eventData, content, causedBy string) {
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

func normalizeRequestWithdrawnEvent(d eventData, content, causedBy string) {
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
