package httpapi

import (
	"agora/server/internal/domain"
)

func normalizeInvitedEvent(d eventData, content, causedBy string) {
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
	par, _ := d["par"].(string)
	switch par {
	case "wake_failed":
		return
	case "credit_epuise":
		normalizeCreditExhaustedInvite(d)
		return
	case "relais":
		normalizeHandoffInvite(d)
		return
	}

	copyAliasString(d, "invite", "invited", "target")
	copyAliasString(d, "qui", "who", "inviter")
	if !nonEmptyString(d, "invite") || !nonEmptyString(d, "qui") {
		fillInvitedFromLine(d, content)
	}
	setIfEmptyString(d, "qui", causedBy)
}

// copyAliasIfAbsent sets dst from the first present alias key when dst is absent.
func copyAliasIfAbsent(d eventData, dst, alias string) {
	if _, ok := d[dst]; ok {
		return
	}
	if v, has := d[alias]; has {
		d[dst] = v
	}
}

// normalizeCreditExhaustedInvite names the keys of an invitation made because
// a credit ran out.
func normalizeCreditExhaustedInvite(d eventData) {
	copyAliasString(d, "fenetre", "window")
	copyAliasIfAbsent(d, "utilisation", "utilization")
}

// normalizeHandoffInvite names the keys of an invitation made to hand a
// session over.
func normalizeHandoffInvite(d eventData) {
	copyAliasString(d, "releve", "invited", "successor")
	copyAliasString(d, "ancienne", "predecessor")
	copyAliasString(d, "declencheur", "trigger")
	copyAliasString(d, "outil", "tool")
	copyAliasString(d, "modele", "model")
	copyAliasString(d, "raisonnement", "reasoning")
	copyAliasIfAbsent(d, "contexte", "context")
	copyAliasIfAbsent(d, "seuil", "threshold")
}

// fillInvitedFromLine fills who invited whom, and why, from the text of the
// line of an invitation.
func fillInvitedFromLine(d eventData, content string) {
	if invite, qui, ok := parseInvitedExpLine(content); ok {
		setInvite(d, invite, qui)
		setIfEmptyString(d, "attente", "expiree")
	} else if invite, qui, ok := parseInvitedAccLine(content); ok {
		setInvite(d, invite, qui)
		setIfEmptyString(d, "attente", "acceptee")
	} else if invite, qui, ok := parseInvitedSpawnLine(content); ok {
		setInvite(d, invite, qui)
		setIfEmptyString(d, "par", "lancement")
	} else if invite, qui, ok := parseInvitedByLine(content); ok {
		setInvite(d, invite, qui)
	} else if invite, ok := parseJoinedLine(content); ok {
		// MessagingService.InviteParticipant writes "<target> joined the thread." with Event="invited".
		setIfEmptyString(d, "invite", cleanActor(invite))
	}
}

func setInvite(d eventData, invite, qui string) {
	setIfEmptyString(d, "invite", cleanActor(invite))
	setIfEmptyString(d, "qui", cleanActor(qui))
}
