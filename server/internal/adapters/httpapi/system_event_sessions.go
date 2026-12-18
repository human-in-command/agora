package httpapi

import (
	"strconv"
	"strings"
)

func normalizeLaunchEvent(d eventData, content, causedBy string) {
	copyAliasString(d, "qui", "who", "requester")
	if !nonEmptyString(d, "qui") {
		if qui, role, ok := parseLaunchReqLine(content); ok {
			setIfEmptyString(d, "qui", cleanActor(qui))
			setIfEmptyString(d, "role", cleanQuoted(role))
		}
	}
	setIfEmptyString(d, "qui", causedBy)
}

func normalizeLaunchDoneEvent(d eventData, content string) {
	if !nonEmptyString(d, "machine") {
		if machine, ok := parseLaunchDoneMachine(content); ok {
			setIfEmptyString(d, "machine", machine)
		}
	}
}

func normalizeLaunchFailedEvent(d eventData, content string) {
	copyAliasString(d, "raison", "reason")
	if !nonEmptyString(d, "raison") {
		if machine, raison, ok := parseLaunchFailLine(content); ok {
			setIfEmptyString(d, "machine", machine)
			setIfEmptyString(d, "raison", raison)
		}
	}
}

func normalizeEndRequestedEvent(d eventData, content, causedBy string) {
	copyAliasString(d, "qui", "who", "requester")
	if !nonEmptyString(d, "qui") || !nonEmptyString(d, "session") {
		if qui, session, ok := parseEndReqLine(content); ok {
			setIfEmptyString(d, "qui", cleanActor(qui))
			setIfEmptyString(d, "session", session)
		}
	}
	setIfEmptyString(d, "qui", causedBy)
}

func normalizeEndDoneEvent(d eventData, content string) {
	if !nonEmptyString(d, "session") {
		if session, ok := parseEndDoneSession(content); ok {
			setIfEmptyString(d, "session", session)
		}
	}
}

func normalizeEndFailedEvent(d eventData, content string) {
	copyAliasString(d, "raison", "reason")
	if !nonEmptyString(d, "session") || !nonEmptyString(d, "raison") {
		if session, raison, ok := parseEndFailLine(content); ok {
			setIfEmptyString(d, "session", session)
			setIfEmptyString(d, "raison", raison)
		}
	}
}

func normalizeWakeEvent(d eventData, content, causedBy string) {
	copyAliasString(d, "qui", "who")
	copyAliasString(d, "texte", "text", "body")
	copyAliasString(d, "raison", "reason")
	inferWakeKind(d)
	if _, ok := d["n"]; !ok {
		fillWakeFromLine(d, content)
	}
	setIfEmptyString(d, "qui", causedBy)
}

// inferWakeKind says whether a wakeup was set or stopped, from the keys it has.
func inferWakeKind(d eventData) {
	if nonEmptyString(d, "quoi") {
		return
	}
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

// setWakeNumber sets the number of a wakeup when it reads as one.
func setWakeNumber(d eventData, n string) {
	if num, err := strconv.Atoi(n); err == nil {
		d["n"] = num
	}
}

// fillWakeFromLine fills the payload of a wakeup event from the text of its line.
func fillWakeFromLine(d eventData, content string) {
	if n, qui, texte, cadence, ok := parseWakeSetLine(content); ok {
		setWakeNumber(d, n)
		setIfEmptyString(d, "quoi", "pose")
		setIfEmptyString(d, "qui", cleanActor(qui))
		setIfEmptyString(d, "texte", texte)
		setIfEmptyString(d, "cadence", cadence)
	} else if n, raison, ok := parseWakeStopLine(content); ok {
		setWakeNumber(d, n)
		setIfEmptyString(d, "quoi", "arret")
		setIfEmptyString(d, "raison", raison)
	} else if n, ok := parseWakeWithdrawnLine(content); ok {
		setWakeNumber(d, n)
		setIfEmptyString(d, "quoi", "arret")
		setIfEmptyString(d, "raison", "withdrawn")
	} else if n, texte, ok := parseWakeOccLine(content); ok {
		setWakeNumber(d, n)
		setIfEmptyString(d, "texte", texte)
	}
}
