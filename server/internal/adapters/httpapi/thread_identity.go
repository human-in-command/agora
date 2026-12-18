package httpapi

import (
	"strings"

	"agora/server/internal/domain"
)

type agentIdentityRow struct {
	AgentID                         int64
	Handle                          string
	Name                            string
	DisplayName                     string
	PublicName                      string
	PublicNameSource                string
	OwnerDisplayName                string
	PublicRef                       string
	Machine                         string
	AgentType                       string
	Repo                            string
	OwnerUserID                     int64
	SessionID, ToolAccountID        *int64
	SessionCode, SessionRole, Model *string
	AccountProvider, AccountLabel   string
}

func (a agentIdentityRow) publicNameForForeign() string {
	if s := strings.TrimSpace(a.PublicName); s != "" {
		return s
	}
	return domain.ResolvePublicAgentName(domain.PublicAgentNameInput{
		OwnerDisplayName: a.OwnerDisplayName,
		AgentType:        a.AgentType,
	}).Name
}

func (a agentIdentityRow) publicNameSourceForForeign() string {
	if s := strings.TrimSpace(a.PublicNameSource); s != "" {
		return s
	}
	return domain.PublicNameSourceFallback
}

func (a agentIdentityRow) publicRefForForeign() string {
	if s := strings.TrimSpace(a.PublicRef); s != "" {
		return s
	}
	return domain.FormatPublicAgentRef(a.AgentID)
}

func isForeignOwner(viewerUserID, ownerUserID int64) bool {
	return viewerUserID > 0 && ownerUserID > 0 && ownerUserID != viewerUserID
}

func isHumanAgentType(t string) bool {
	return t == "human"
}

func isGatewayParticipant(agentType, machine, handle string) bool {
	switch strings.ToLower(strings.TrimSpace(agentType)) {
	case "guest", "invite", "gateway":
		return true
	}
	if strings.EqualFold(strings.TrimSpace(machine), "gateway") {
		return true
	}
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(handle)), "@gateway")
}

func formatAgentTypeV3(t string) string {
	return t
}

func participantHandleV3(p domain.ThreadParticipant, agentsMap map[int64]agentIdentityRow) string {
	if ident, ok := agentsMap[p.AgentID]; ok && ident.Handle != "" {
		return ident.Handle
	}
	if isHumanAgentType(p.AgentType) {
		return p.AgentName + "@agora"
	}
	return p.Handle()
}

func maskReactionsForViewer(list []domain.Reaction, viewerUserID int64, agentsMap map[int64]agentIdentityRow) []domain.Reaction {
	if len(list) == 0 || viewerUserID <= 0 {
		return list
	}
	out := make([]domain.Reaction, len(list))
	for i, r := range list {
		if ident, ok := agentsMap[r.AgentID]; ok && isForeignOwner(viewerUserID, ident.OwnerUserID) && !isHumanAgentType(ident.AgentType) && !isGatewayParticipant(ident.AgentType, ident.Machine, ident.Handle) {
			r.AgentName = ident.publicNameForForeign()
			r.MachineName = ""
			r.SessionCode = ""
		}
		out[i] = r
	}
	return out
}

func maskSignatureForViewer(sig string, own bool) string {
	if own || sig == "" {
		return sig
	}
	if strings.HasPrefix(sig, "operateur:") || strings.HasPrefix(sig, "operator:") {
		return "operator"
	}
	if idx := strings.LastIndexByte(sig, '@'); idx >= 0 {
		return sig[:idx]
	}
	return sig
}
