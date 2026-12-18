package httpapi

import (
	"strings"
)

func normalizeGatewayEvent(d eventData, event, content string) bool {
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

func normalizeJoinedEvent(d eventData, content, causedBy string) {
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

func normalizeRemovedEvent(d eventData, content, causedBy string) {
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

func normalizeLeftEvent(d eventData, content, causedBy string) {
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
