package domain

import (
	"encoding/json"
	"strings"
)

// What a guest reads in place of a system line.
const (
	GuestLineJoined   = "A participant joined the thread."
	GuestLineLeft     = "A participant left the thread."
	GuestLineClosed   = "Thread closed."
	GuestLineReopened = "Thread reopened."
)

// GuestThreadLine tells what the guest of a gateway reads of a thread message.
// System lines follow a list of what is allowed: one that is not listed here,
// such as a new event, stays hidden.
func GuestThreadLine(kind, event, content string, data map[string]any, gw GatewayRecord, otherNames map[string]struct{}) (string, bool) {
	if kind == MessageKindMessage || kind == MessageKindRequest {
		return content, true
	}
	switch event {
	case "closed", "closed_cold", "closed_no_agent", "fermeture", "fermeture_froid":
		return GuestLineClosed, true
	case "reopened", "reouverture":
		return GuestLineReopened, true
	case "invited", "invitation", "joined", "jointure", "removed", "retrait", "left", "depart":
	default:
		return "", false
	}
	if isGatewayLine(data) {
		// The guest's own access; never another guest's.
		return content, isOwnGatewayLine(data, gw, otherNames)
	}
	if isHandoffLine(data) {
		return "", false
	}
	switch event {
	case "invited", "invitation":
		// The same event carries alerts and pending invitations: only an
		// invited participant who is in the thread has arrived.
		invited, _ := data["invite"].(string)
		waiting, _ := data["attente"].(string)
		if invited == "" || data["state"] != nil || data["pending"] != nil || (waiting != "" && waiting != "acceptee") {
			return "", false
		}
		return GuestLineJoined, true
	case "joined", "jointure":
		return GuestLineJoined, true
	default:
		return GuestLineLeft, true
	}
}

// GuestAgentName is the name a guest reads for an agent: the role of its session,
// or its tool. The agent's own name comes from a folder and is never shown.
func GuestAgentName(role, agentType string) string {
	if role = strings.TrimSpace(role); role != "" {
		return role
	}
	if tool := PublicAgentToolLabel(agentType); tool != "" {
		return "Agent · " + tool
	}
	return "Agent"
}

// GuestAuthorName is the name the guest of a gateway reads for an author.
func GuestAuthorName(author ActorIdentity, gw GatewayRecord) string {
	switch {
	case IsHumanAgentType(author.AgentType):
		return author.Name
	case author.AgentID == gw.AgentID:
		return gw.Name
	case IsGuestAgentType(author.AgentType):
		return "Guest"
	default:
		return GuestAgentName(author.SessionRole, author.AgentType)
	}
}

func isGatewayLine(data map[string]any) bool {
	if data["par"] == "passerelle" || data["by"] == "gateway" {
		return true
	}
	_, ok := lineID(data, gatewayIDKeys...)
	return ok
}

func isOwnGatewayLine(data map[string]any, gw GatewayRecord, otherNames map[string]struct{}) bool {
	if id, ok := lineID(data, gatewayIDKeys...); ok {
		return id == gw.ID
	}
	// Older lines only name the guest.
	for _, key := range []string{"qui", "who", "name"} {
		if who, _ := data[key].(string); who != "" {
			_, shared := otherNames[who]
			return who == gw.Name && !shared
		}
	}
	return false
}

func isHandoffLine(data map[string]any) bool {
	if data["par"] == "relais" || data["by"] == "handoff" {
		return true
	}
	for _, key := range []string{"handoff", "handoff_id", "relais_id", "releve", "ancienne", "successor", "predecessor"} {
		if data[key] != nil {
			return true
		}
	}
	return false
}

var gatewayIDKeys = []string{"passerelle", "gateway", "gateway_id", "target_gateway_id"}

// lineID reads the first identifier a system line holds under one of the keys.
func lineID(data map[string]any, keys ...string) (int64, bool) {
	for _, key := range keys {
		switch v := data[key].(type) {
		case float64:
			return int64(v), true
		case int64:
			return v, true
		case int:
			return int64(v), true
		case json.Number:
			if n, err := v.Int64(); err == nil {
				return n, true
			}
		}
	}
	return 0, false
}
