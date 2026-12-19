package httpapi

import (
	"bytes"
	"context"
	"encoding/json"

	"odea/server/internal/domain"
)

func (rt *Router) maskActorIdentitiesForViewer(ctx context.Context, viewerUserID int64, targets ...*domain.ActorIdentity) {
	if viewerUserID <= 0 || len(targets) == 0 {
		return
	}
	ids := make([]int64, 0, len(targets))
	for _, a := range targets {
		if a != nil && a.AgentID > 0 {
			ids = append(ids, a.AgentID)
		}
	}
	if len(ids) == 0 {
		return
	}
	agentsMap, _ := rt.lookupAgentIdentities(ctx, viewerUserID, ids, nil)
	for _, a := range targets {
		if a == nil || a.AgentID <= 0 {
			continue
		}
		ident, ok := agentsMap[a.AgentID]
		if !ok {
			continue
		}
		if isForeignOwner(viewerUserID, ident.OwnerUserID) && !isHumanAgentType(ident.AgentType) && !isGatewayParticipant(ident.AgentType, ident.Machine, ident.Handle) {
			a.Name = ident.publicNameForForeign()
			a.Machine = ""
			a.Repo = ""
			a.SessionCode = ""
			a.External = true
			a.PublicNameSource = ident.publicNameSourceForForeign()
			a.OwnerDisplayName = ident.OwnerDisplayName
			a.PublicRef = ident.publicRefForForeign()
		}
	}
}

// actorIdentityResponse is the actor identity wire shape. Fields follow the
// sorted JSON names, the order the former map encoder used. An external actor
// shows its public name only: handle, machine, repo and session code are null,
// and the owner and reference keys appear only when set. An internal actor never
// carries the external keys.
type actorIdentityResponse struct {
	AgentType        string  `json:"agent_type"`
	DisplayName      *string `json:"display_name,omitempty"`
	External         *bool   `json:"external,omitempty"`
	Externe          *bool   `json:"externe,omitempty"`
	Handle           *string `json:"handle"`
	Machine          *string `json:"machine"`
	Name             string  `json:"name"`
	OwnerDisplayName string  `json:"owner_display_name,omitempty"`
	PublicNameSource string  `json:"public_name_source,omitempty"`
	Ref              string  `json:"ref,omitempty"`
	Repo             *string `json:"repo"`
	SessionCode      *string `json:"session_code"`
	SessionID        *int64  `json:"session_id"`
	SessionRole      string  `json:"session_role"`
}

func actorIdentityToJSON(a domain.ActorIdentity) actorIdentityResponse {
	if a.External {
		return actorIdentityResponse{
			AgentType:        formatAgentTypeV3(a.AgentType),
			DisplayName:      ptrOf(a.Name),
			External:         ptrOf(true),
			Externe:          ptrOf(true),
			Name:             a.Name,
			OwnerDisplayName: a.OwnerDisplayName,
			PublicNameSource: a.PublicNameSource,
			Ref:              a.PublicRef,
			SessionID:        a.SessionID,
			SessionRole:      a.SessionRole,
		}
	}
	return actorIdentityResponse{
		AgentType:   formatAgentTypeV3(a.AgentType),
		Handle:      ptrOf(a.Handle()),
		Machine:     ptrOf(a.Machine),
		Name:        a.Name,
		Repo:        ptrOf(a.Repo),
		SessionCode: ptrOf(a.SessionCode),
		SessionID:   a.SessionID,
		SessionRole: a.SessionRole,
	}
}

// storedJSON returns a stored JSON value as it goes on the wire, or nil (null)
// when it is empty, null or not valid JSON. The value is decoded and encoded
// again, so object keys come out sorted and compact, as the former decoded-value
// field wrote them; HTML stays unescaped, like WriteJSON.
func storedJSON(raw []byte) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	var decoded any
	if json.Unmarshal(raw, &decoded) != nil || decoded == nil {
		return nil
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if enc.Encode(decoded) != nil {
		return nil
	}
	return bytes.TrimRight(buf.Bytes(), "\n")
}
