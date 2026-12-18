package httpapi

import (
	"strings"
)

// agentIdentityResponse is how an agent shows to a viewer: who they are, and,
// for their own agents, the account behind the session. Keys are in
// alphabetical order, the order the old map encoder wrote them in.
type agentIdentityResponse struct {
	AccountLabel     *string `json:"account_label,omitempty"`
	AgentType        string  `json:"agent_type"`
	DisplayName      *string `json:"display_name,omitempty"`
	External         bool    `json:"external,omitempty"`
	Externe          bool    `json:"externe,omitempty"`
	Handle           *string `json:"handle"`
	Machine          *string `json:"machine"`
	Model            *string `json:"model,omitempty"`
	Name             string  `json:"name"`
	OwnerDisplayName *string `json:"owner_display_name,omitempty"`
	Provider         *string `json:"provider,omitempty"`
	PublicNameSource *string `json:"public_name_source,omitempty"`
	Ref              *string `json:"ref,omitempty"`
	Repo             *string `json:"repo"`
	SessionCode      *string `json:"session_code"`
	SessionID        *int64  `json:"session_id"`
	SessionRole      *string `json:"session_role"`
	ToolAccountID    *int64  `json:"tool_account_id,omitempty"`
}

// toResponse is the agent as its own owner sees it.
func (a agentIdentityRow) toResponse() *agentIdentityResponse {
	out := &agentIdentityResponse{
		AgentType:   a.AgentType,
		Handle:      ptrOf(a.Handle),
		Machine:     ptrOf(a.Machine),
		Name:        a.Name,
		Repo:        ptrOf(a.Repo),
		SessionCode: a.SessionCode,
		SessionID:   a.SessionID,
		SessionRole: a.SessionRole,
	}
	if a.DisplayName != "" {
		out.DisplayName = ptrOf(a.DisplayName)
	}
	return out
}

// toJSONForViewer is the agent as the viewer may see it: a foreign agent shows
// only its public name, a guest is marked external, and an own agent adds the
// account of its session.
func (a agentIdentityRow) toJSONForViewer(viewerUserID int64) *agentIdentityResponse {
	out := a.toResponse()
	isGuest := isGatewayParticipant(a.AgentType, a.Machine, a.Handle)
	switch {
	case isForeignOwner(viewerUserID, a.OwnerUserID):
		if !isHumanAgentType(a.AgentType) && !isGuest {
			a.maskForeignIdentity(out)
		}
		out.Machine = nil
		out.Repo = nil
		out.External = true
		out.Externe = true
	case isGuest:
		out.External = true
		out.Externe = true
	default:
		out.setOwnedAccount(a)
	}
	return out
}

// maskForeignIdentity replaces what identifies a foreign agent by its public
// name.
func (a agentIdentityRow) maskForeignIdentity(out *agentIdentityResponse) {
	pub := a.publicNameForForeign()
	out.Handle = nil
	out.Name = pub
	out.DisplayName = ptrOf(pub)
	out.PublicNameSource = ptrOf(a.publicNameSourceForForeign())
	if a.OwnerDisplayName != "" {
		out.OwnerDisplayName = ptrOf(a.OwnerDisplayName)
	}
	if ref := a.publicRefForForeign(); ref != "" {
		out.Ref = ptrOf(ref)
	}
	out.SessionCode = nil
}

// setOwnedAccount adds the account of the session of an own agent, each key
// only when set.
func (out *agentIdentityResponse) setOwnedAccount(a agentIdentityRow) {
	if a.ToolAccountID != nil && *a.ToolAccountID > 0 {
		out.ToolAccountID = ptrOf(*a.ToolAccountID)
	}
	if p := strings.TrimSpace(a.AccountProvider); p != "" {
		out.Provider = ptrOf(p)
	}
	if l := strings.TrimSpace(a.AccountLabel); l != "" {
		out.AccountLabel = ptrOf(l)
	}
	if a.Model != nil {
		if mv := strings.TrimSpace(*a.Model); mv != "" {
			out.Model = ptrOf(mv)
		}
	}
}

// bareIdentity is the identity of an agent the page does not know, built from
// the handle it was signed with.
func bareIdentity(handle string) *agentIdentityResponse {
	return &agentIdentityResponse{Handle: ptrOf(handle), Machine: ptrOf(""), Name: handle, Repo: ptrOf("aucun")}
}
