package httpapi

import (
	"encoding/json"
	"maps"
	"strconv"
	"time"

	"agora/server/internal/domain"
)

// item renders one message of the page.
func (d *messagesPageData) item(actor domain.Actor, m domain.Message, sessionRefs map[string]string, reactionsMap map[string][]reactionGroupJSON) messageItemResponse {
	ex := d.extras[m.ID]
	if ex.evidence == nil {
		ex.evidence = []any{}
	}
	if ex.secretLike == nil {
		ex.secretLike = []any{}
	}
	author, external, deletedBy := d.author(actor, m, ex)

	item := messageItemResponse{
		Author:           author,
		Carrier:          m.Carrier,
		Content:          m.Content,
		CreatedAt:        m.CreatedAt.UTC().Format(time.RFC3339Nano),
		Deleted:          ex.deletedAt != nil,
		DeletedAt:        nullableTimeStr(ex.deletedAt),
		DeletedBy:        deletedBy,
		DeletedReason:    ex.deletedReason,
		Evidence:         ex.evidence,
		External:         external,
		For:              d.addressee(actor, ex),
		Hidden:           ex.hiddenAt != nil,
		HiddenAt:         nullableTimeStr(ex.hiddenAt),
		HiddenBy:         ex.hiddenBy,
		ID:               m.ID,
		Kind:             m.Kind,
		Options:          ex.options,
		Recommended:      ex.recommended,
		RemovedAt:        nullableTimeStr(ex.withdrawnAt),
		ReplyTo:          m.ReplyTo,
		ReplyToDefaulted: ex.replyToDefaulted,
		Request:          d.requestPart(actor, m, ex),
		SecretLike:       ex.secretLike,
		Summary:          nullableStrPtr(m.Summary),
		ThreadID:         m.ThreadID,
		WithdrawnAt:      nullableTimeStr(ex.withdrawnAt),
	}
	if secObj, ok := d.secretsByMsg[m.ID]; ok {
		item.Secret = &secObj
	}
	d.applyEvent(actor, m, ex, &item, sessionRefs)
	if ex.display != nil && *ex.display != "" {
		item.Display = *ex.display
	}
	if dlv, ok := d.delivery[strconv.FormatInt(m.ID, 10)]; ok {
		item.Delivery = &dlv
	}
	if attObj, ok := d.attachmentsByMsg[m.ID]; ok {
		item.Attachment = &attObj
	}
	item.Files = []messageFileResponse{}
	if files := d.filesByMsg[m.ID]; len(files) > 0 {
		item.Files = files
	}
	item.Reactions = []reactionGroupJSON{}
	if len(m.Reactions) > 0 {
		maskedRx := maskReactionsForViewer(m.Reactions, actor.UserID, d.agentsMap)
		item.Reactions = reactionGroupsToJSON(domain.GroupReactions(maskedRx, actor))
		reactionsMap[strconv.FormatInt(m.ID, 10)] = item.Reactions
	}
	return item
}

// author renders the author of a message for the viewer, marks a message of a
// foreign agent or a guest as external, and masks who deleted it when the
// author is foreign.
func (d *messagesPageData) author(actor domain.Actor, m domain.Message, ex messageExtra) (author *agentIdentityResponse, external *messageExternalResponse, deletedBy *string) {
	deletedBy = ex.deletedBy
	if m.AuthorAgent == nil {
		return nil, nil, deletedBy
	}
	ident := d.agentsMap[*m.AuthorAgent]
	if ident.Handle == "" {
		ident = agentIdentityRow{
			Handle:    m.AuthorHandle(),
			Name:      m.AuthorName,
			Machine:   m.AuthorMachine,
			AgentType: "",
			Repo:      "aucun",
		}
	}
	applySessionRuntimeToIdent(&ident, m.AuthorSession, d.sessMap)
	author = ident.toJSONForViewer(actor.UserID)
	isForeign := isForeignOwner(actor.UserID, ident.OwnerUserID)
	isGuest := isGatewayParticipant(ident.AgentType, ident.Machine, ident.Handle)
	foreignAgent := isForeign && !isHumanAgentType(ident.AgentType) && !isGuest
	if isForeign && deletedBy != nil {
		var masked string
		if foreignAgent {
			masked = ident.publicNameForForeign()
		} else {
			masked = maskSignatureForViewer(*deletedBy, false)
		}
		deletedBy = &masked
	}
	if isForeign || isGuest {
		extName := ident.DisplayName
		if foreignAgent {
			extName = ident.publicNameForForeign()
		} else if extName == "" {
			extName = ident.Name
		}
		external = &messageExternalResponse{Name: extName, Team: nullableStrPtr(d.threadTeamName)}
	}
	return author, external, deletedBy
}

// addressee renders the agent a message is addressed to.
func (d *messagesPageData) addressee(actor domain.Actor, ex messageExtra) *agentIdentityResponse {
	if ex.forAgent == nil || *ex.forAgent <= 0 {
		return nil
	}
	ident, ok := d.agentsMap[*ex.forAgent]
	if !ok {
		return nil
	}
	applySessionRuntimeToIdent(&ident, ex.forSession, d.sessMap)
	return ident.toJSONForViewer(actor.UserID)
}

// requestPart renders the request side of a request message: who it was asked
// of, its options and the announcement it carries.
func (d *messagesPageData) requestPart(actor domain.Actor, m domain.Message, ex messageExtra) *messageRequestResponse {
	if m.Kind != domain.MessageKindRequest {
		return nil
	}
	statuses := requestStatusesToJSONForViewer(m.RequestStatuses, actor.UserID, d.agentsMap)
	req := &messageRequestResponse{Recipients: statuses, Statuses: statuses}
	if ex.options != nil {
		req.Options = ex.options
	}
	if ex.recommended != nil {
		req.Recommended = ex.recommended
	}
	if ann, ok := d.announcementsByMsg[m.ID]; ok {
		req.Announcement = &ann
	}
	return req
}

// messageRawEventData is the event data of a message: the decoded extras, or
// the page's own bytes when the extras hold none.
func messageRawEventData(m domain.Message, ex messageExtra) any {
	raw := ex.eventData
	if raw == nil && len(m.EventData) > 0 {
		var parsed any
		if json.Unmarshal(m.EventData, &parsed) == nil {
			raw = parsed
		}
	}
	return raw
}

// applyEvent sets the event and event data of an item, and the masked content
// of a system line. A system event is normalized and its sessions are noted in
// sessionRefs to be named later.
func (d *messagesPageData) applyEvent(actor domain.Actor, m domain.Message, ex messageExtra, item *messageItemResponse, sessionRefs map[string]string) {
	raw := messageRawEventData(m, ex)
	if m.Kind != domain.MessageKindSystem {
		if m.Event != "" {
			item.Event = m.Event
		}
		if raw != nil {
			item.EventData = raw
		}
		return
	}
	masks := masksForSystemMessage(m, ex.eventDataRaw, actor.UserID, d.agentsMap, d.sessMap)
	item.Content = domain.SanitizeSystemText(m.Content, masks)
	if m.Event == "" {
		if raw != nil {
			item.EventData = raw
		}
		return
	}
	normEvent, normData := normalizeSystemEvent(m.Event, raw, item.Content, d.causedByHandle(actor, m))
	if normEvent == "" {
		return
	}
	item.Event = normEvent
	if normData != nil {
		data := sanitizeSystemEventDataWithMasks(normData, masks)
		item.EventData = data
		maps.Copy(sessionRefs, domain.SessionRefsIn(data))
	}
}

// causedByHandle is how a system line names the agent that caused it: its
// public name when foreign, with the role of its session or else its code.
func (d *messagesPageData) causedByHandle(actor domain.Actor, m domain.Message) string {
	if m.CausedByAgent == nil {
		return ""
	}
	ident, ok := d.agentsMap[*m.CausedByAgent]
	if !ok || ident.Handle == "" {
		return ""
	}
	foreignCauser := isForeignOwner(actor.UserID, ident.OwnerUserID) && !isHumanAgentType(ident.AgentType)
	baseHandle := ident.Handle
	if foreignCauser {
		baseHandle = ident.publicNameForForeign()
	}
	if m.CausedBySession == nil {
		return baseHandle
	}
	si, ok := d.sessMap[*m.CausedBySession]
	switch {
	case !ok:
		return baseHandle
	case si.role != "":
		return baseHandle + " « " + si.role + " »"
	case si.code != "" && !foreignCauser:
		return baseHandle + "#" + si.code
	}
	return baseHandle
}
