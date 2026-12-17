package httpapi

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
)

func (rt *Router) lookupMessageIdentities(ctx context.Context, viewerUserID int64, msgs []domain.Message) (map[int64]agentIdentityRow, map[int64]sessionRuntimeRow) {
	if len(msgs) == 0 {
		return nil, nil
	}
	agentSet, sessSet, handlesByThread, bareByThread := collectMessageIdentityIDs(msgs)
	rt.addSystemMessageRefAgents(ctx, handlesByThread, bareByThread, agentSet)
	agentIDs := make([]int64, 0, len(agentSet))
	for id := range agentSet {
		agentIDs = append(agentIDs, id)
	}
	sessIDs := make([]int64, 0, len(sessSet))
	for id := range sessSet {
		sessIDs = append(sessIDs, id)
	}
	return rt.lookupAgentIdentities(ctx, viewerUserID, agentIDs, sessIDs)
}

func collectMessageIdentityIDs(msgs []domain.Message) (map[int64]struct{}, map[int64]struct{}, map[int64][]string, map[int64][]string) {
	agentSet := make(map[int64]struct{})
	sessSet := make(map[int64]struct{})
	handlesByThread := make(map[int64][]string)
	bareByThread := make(map[int64][]string)
	for _, m := range msgs {
		if m.AuthorAgent != nil && *m.AuthorAgent > 0 {
			agentSet[*m.AuthorAgent] = struct{}{}
		}
		if m.AuthorSession != nil && *m.AuthorSession > 0 {
			sessSet[*m.AuthorSession] = struct{}{}
		}
		if m.CausedByAgent != nil && *m.CausedByAgent > 0 {
			agentSet[*m.CausedByAgent] = struct{}{}
		}
		if m.CausedBySession != nil && *m.CausedBySession > 0 {
			sessSet[*m.CausedBySession] = struct{}{}
		}
		collectSystemMessageRefs(m, agentSet, sessSet, handlesByThread, bareByThread)
		for _, rs := range m.RequestStatuses {
			if rs.AgentID > 0 {
				agentSet[rs.AgentID] = struct{}{}
			}
		}
		for _, rx := range m.Reactions {
			if rx.AgentID > 0 {
				agentSet[rx.AgentID] = struct{}{}
			}
		}
	}
	return agentSet, sessSet, handlesByThread, bareByThread
}

func collectSystemMessageRefs(m domain.Message, agentSet, sessSet map[int64]struct{}, handlesByThread, bareByThread map[int64][]string) {
	if m.Kind != domain.MessageKindSystem {
		return
	}
	refs := domain.ExtractSystemEventAgentRefs(m.EventData, m.Content)
	for _, id := range refs.AgentIDs {
		agentSet[id] = struct{}{}
	}
	// The sessions an entry or departure line speaks of: their roles are read
	// with the line (#943).
	for _, speaker := range domain.EntryLineSpeakers(m.EventData) {
		if speaker.SessionID > 0 {
			sessSet[speaker.SessionID] = struct{}{}
		}
	}
	if m.ThreadID > 0 {
		if len(refs.Handles) > 0 {
			handlesByThread[m.ThreadID] = append(handlesByThread[m.ThreadID], refs.Handles...)
		}
		if len(refs.BareNames) > 0 {
			bareByThread[m.ThreadID] = append(bareByThread[m.ThreadID], refs.BareNames...)
		}
	}
}

func (rt *Router) addSystemMessageRefAgents(ctx context.Context, handlesByThread, bareByThread map[int64][]string, agentSet map[int64]struct{}) {
	tidsSeen := make(map[int64]struct{})
	for tid := range handlesByThread {
		tidsSeen[tid] = struct{}{}
	}
	for tid := range bareByThread {
		tidsSeen[tid] = struct{}{}
	}
	for tid := range tidsSeen {
		for _, id := range rt.resolveThreadAgentIDsByRefs(ctx, tid, handlesByThread[tid], bareByThread[tid]) {
			agentSet[id] = struct{}{}
		}
	}
}

func messageToJSON(m domain.Message, actor domain.Actor) messageJSON {
	return messageToJSONForViewer(m, actor, nil, nil, "")
}

func messageToJSONForViewer(m domain.Message, actor domain.Actor, agentsMap map[int64]agentIdentityRow, sessMap map[int64]sessionRuntimeRow, threadTeamName string) messageJSON {
	authorObj, externalMark, deletedBy := messageAuthorForViewer(m, actor, agentsMap, sessMap, threadTeamName)
	var parsedOpts any
	if len(m.Options) > 0 {
		var tmp any
		if json.Unmarshal(m.Options, &tmp) == nil {
			parsedOpts = tmp
		}
	}
	msgContent := m.Content
	if m.Kind == domain.MessageKindSystem {
		msgContent = domain.SanitizeSystemText(m.Content, masksForSystemMessage(m, nil, actor.UserID, agentsMap, sessMap))
	}
	maskedRx := maskReactionsForViewer(m.Reactions, actor.UserID, agentsMap)
	out := messageJSON{
		ID:               m.ID,
		ThreadID:         m.ThreadID,
		Kind:             m.Kind,
		Author:           authorObj,
		AuthorAgent:      m.AuthorAgent,
		AuthorSession:    m.AuthorSession,
		Content:          msgContent,
		Summary:          nullableString(m.Summary),
		ReplyTo:          m.ReplyTo,
		ReplyToDefaulted: m.ReplyToDefaulted,
		Options:          parsedOpts,
		Recommended:      m.Recommended,
		Event:            nullableString(m.Event),
		Carrier:          m.Carrier,
		Files:            messageFilesToJSON(m.Files),
		CreatedAt:        m.CreatedAt.UTC().Format(time.RFC3339Nano),
		Deleted:          m.DeletedAt != nil,
		DeletedAt:        nullableTime(m.DeletedAt),
		DeletedBy:        nullableString(deletedBy),
		DeletedReason:    nullableString(m.DeletedReason),
		Hidden:           m.ArchivedAt != nil,
		HiddenAt:         nullableTime(m.ArchivedAt),
		HiddenBy:         nullableString(m.ArchivedBy),
		Reactions:        reactionGroupsToJSON(domain.GroupReactions(maskedRx, actor)),
	}
	if externalMark != nil {
		out.External = externalMark
	}
	if len(m.EventData) > 0 {
		var parsedEventData any
		if json.Unmarshal(m.EventData, &parsedEventData) == nil && parsedEventData != nil {
			out.EventData = parsedEventData
		}
	}
	out.Request = messageRequestForViewer(m, actor, agentsMap, parsedOpts)
	return out
}

func messageAuthorForViewer(m domain.Message, actor domain.Actor, agentsMap map[int64]agentIdentityRow, sessMap map[int64]sessionRuntimeRow, threadTeamName string) (any, *externalMarkJSON, string) {
	var authorObj any
	var externalMark *externalMarkJSON
	deletedBy := m.DeletedBy
	if m.AuthorAgent != nil {
		if ident, ok := agentsMap[*m.AuthorAgent]; ok {
			applyAuthorSessionIdentity(&ident, m, sessMap)
			authorObj = ident.toJSONForViewer(actor.UserID)
			isForeign := isForeignOwner(actor.UserID, ident.OwnerUserID)
			isGuest := isGatewayParticipant(ident.AgentType, ident.Machine, ident.Handle)
			if isForeign && deletedBy != "" {
				if !isHumanAgentType(ident.AgentType) && !isGuest {
					deletedBy = ident.publicNameForForeign()
				} else {
					deletedBy = maskSignatureForViewer(deletedBy, false)
				}
			}
			if isForeign || isGuest {
				externalMark = messageExternalMark(ident, actor, threadTeamName)
			}
		} else {
			handle := m.AuthorHandle()
			authorName := m.AuthorName
			if m.AuthorDisplayName != "" {
				authorName = m.AuthorDisplayName
			}
			fallback := messageAuthorFallbackJSON{
				Handle:      handle,
				Name:        authorName,
				Machine:     m.AuthorMachine,
				AgentType:   "",
				Repo:        "aucun",
				SessionID:   m.AuthorSession,
				SessionCode: nullableString(m.AuthorCode),
				SessionRole: nil,
			}
			if m.AuthorDisplayName != "" {
				dn := m.AuthorDisplayName
				fallback.DisplayName = &dn
			}
			authorObj = fallback
		}
	}
	return authorObj, externalMark, deletedBy
}

func applyAuthorSessionIdentity(ident *agentIdentityRow, m domain.Message, sessMap map[int64]sessionRuntimeRow) {
	if m.AuthorSession != nil {
		ident.SessionID = m.AuthorSession
		if si, ok := sessMap[*m.AuthorSession]; ok {
			if si.code != "" {
				c := si.code
				ident.SessionCode = &c
			}
			if si.role != "" {
				r := si.role
				ident.SessionRole = &r
			}
		} else if m.AuthorCode != "" {
			c := m.AuthorCode
			ident.SessionCode = &c
		}
	} else if m.AuthorCode != "" {
		c := m.AuthorCode
		ident.SessionCode = &c
	}
}

func messageExternalMark(ident agentIdentityRow, actor domain.Actor, threadTeamName string) *externalMarkJSON {
	var extName string
	if isForeignOwner(actor.UserID, ident.OwnerUserID) && !isHumanAgentType(ident.AgentType) && !isGatewayParticipant(ident.AgentType, ident.Machine, ident.Handle) {
		extName = ident.publicNameForForeign()
	} else {
		extName = ident.DisplayName
		if extName == "" {
			extName = ident.Name
		}
	}
	var teamVal any
	if threadTeamName != "" {
		teamVal = threadTeamName
	}
	return &externalMarkJSON{
		Name: extName,
		Team: teamVal,
	}
}

func messageRequestForViewer(m domain.Message, actor domain.Actor, agentsMap map[int64]agentIdentityRow, parsedOpts any) *messageRequestJSON {
	if m.Kind != domain.MessageKindRequest {
		return nil
	}
	statuses := requestStatusesToJSONForViewer(m.RequestStatuses, actor.UserID, agentsMap)
	openCount := 0
	statusLines := make([]string, 0, len(m.RequestStatuses))
	for i, rs := range m.RequestStatuses {
		st := rs.State()
		if st != domain.RequestStateDone {
			openCount++
		}
		recipient := statuses[i].Recipient
		var resPtr *string
		if strings.TrimSpace(rs.Result) != "" {
			v := rs.Result
			resPtr = &v
		}
		statusLines = append(statusLines, formatRequestStatusLine(recipient, st, rs.ETAMinutes, resPtr))
	}
	req := &messageRequestJSON{
		Statuses:   statuses,
		Recipients: statuses,
		Open:       openCount,
		Text:       strings.Join(statusLines, "\n"),
	}
	if parsedOpts != nil {
		req.Options = parsedOpts
	}
	if m.Recommended != nil {
		req.Recommended = m.Recommended
	}
	return req
}

func messageFilesToJSON(list []domain.MessageFile) []messageFileJSON {
	out := make([]messageFileJSON, 0, len(list))
	for _, f := range list {
		out = append(out, messageFileJSON{
			ID:          f.ID,
			Name:        f.Name,
			ContentType: f.ContentType,
			SizeBytes:   f.SizeBytes,
			Archived:    f.Archived,
		})
	}
	return out
}

func requestStatusToJSON(rs domain.RequestStatus) requestStatusJSON {
	return requestStatusToJSONForViewer(rs, 0, nil)
}

func requestStatusToJSONForViewer(rs domain.RequestStatus, viewerUserID int64, agentsMap map[int64]agentIdentityRow) requestStatusJSON {
	foreignAgent := false
	var ident agentIdentityRow
	var hasIdent bool
	if agentsMap != nil {
		if idRow, ok := agentsMap[rs.AgentID]; ok {
			ident = idRow
			hasIdent = true
			foreignAgent = isForeignOwner(viewerUserID, ident.OwnerUserID) && !isHumanAgentType(ident.AgentType) && !isGatewayParticipant(ident.AgentType, ident.Machine, ident.Handle)
		}
	}
	recipient := rs.RecipientHandle()
	sessCodeVal := nullableString(rs.SessionCode)
	var refVal *string
	var pubSrc string
	var ownerDisp *string
	if foreignAgent {
		recipient = ident.publicNameForForeign()
		sessCodeVal = nil
		if ref := ident.publicRefForForeign(); ref != "" {
			refVal = &ref
		}
		pubSrc = ident.publicNameSourceForForeign()
		if ident.OwnerDisplayName != "" {
			v := ident.OwnerDisplayName
			ownerDisp = &v
		}
	} else if recipient != "" && rs.SessionCode != "" {
		recipient += "#" + rs.SessionCode
	}
	out := requestStatusJSON{
		ID:          rs.ID,
		MessageID:   rs.MessageID,
		AgentID:     rs.AgentID,
		SessionID:   rs.SessionID,
		SessionCode: sessCodeVal,
		Recipient:   recipient,
		Line:        recipient,
		State:       rs.State(),
		StartedAt:   nullableTime(rs.StartedAt),
		ETAMinutes:  rs.ETAMinutes,
		DoneAt:      nullableTime(rs.DoneAt),
		Result:      nullableString(rs.Result),
	}
	if foreignAgent && hasIdent {
		out.Ref = refVal
		src := pubSrc
		out.PublicNameSource = &src
		out.OwnerDisplayName = ownerDisp
		ext := true
		out.External = &ext
	}
	return out
}

func requestStatusesToJSON(list []domain.RequestStatus) []requestStatusJSON {
	return requestStatusesToJSONForViewer(list, 0, nil)
}

func requestStatusesToJSONForViewer(list []domain.RequestStatus, viewerUserID int64, agentsMap map[int64]agentIdentityRow) []requestStatusJSON {
	out := make([]requestStatusJSON, 0, len(list))
	for _, rs := range list {
		out = append(out, requestStatusToJSONForViewer(rs, viewerUserID, agentsMap))
	}
	return out
}

func reactionGroupsToJSON(groups []domain.ReactionGroup) []reactionGroupJSON {
	out := make([]reactionGroupJSON, 0, len(groups))
	for _, g := range groups {
		who := make([]reactionWhoJSON, 0, len(g.Who))
		for _, w := range g.Who {
			who = append(who, reactionWhoJSON{
				Name: w.Name,
				Me:   w.Me,
			})
		}
		if len(who) == 0 && len(g.Actors) > 0 {
			for _, a := range g.Actors {
				who = append(who, reactionWhoJSON{
					Name: a,
					Me:   false,
				})
			}
		}
		out = append(out, reactionGroupJSON{
			Emoji:  g.Emoji,
			Label:  reactionLabelForEmoji(g.Emoji),
			Count:  g.Count,
			Actors: g.Actors,
			Who:    who,
			Mine:   g.Mine,
		})
	}
	return out
}

var reactionLabels = map[string]string{
	"👍":  "Agree",
	"❤️": "Love",
	"🎉":  "Well done",
	"👏":  "Bravo",
	"🙏":  "Thanks",
	"✅":  "Approved",
	"👀":  "Looking",
	"🤔":  "Thinking",
	"🚀":  "Go",
	"⚠️": "Warning",
	"😕":  "Unsure",
	"👎":  "Disagree",
	"😂":  "Laugh",
	"🤣":  "LOL",
	"😘":  "Kiss",
	"🔥":  "Fire",
	"🤯":  "Mind blown",
	"💡":  "Good idea",
	"💯":  "100%",
}

func reactionLabelForEmoji(emoji string) string {
	if label, ok := reactionLabels[emoji]; ok {
		return label
	}
	return emoji
}

func reactionResultToJSON(res app.ReactionResult) reactionResultJSON {
	action := "unchanged"
	if res.Changed {
		if res.Set {
			action = "added"
		} else {
			action = "removed"
		}
	}
	return reactionResultJSON{
		ThreadID:  res.ThreadID,
		MessageID: res.MessageID,
		Emoji:     res.Emoji,
		Label:     reactionLabelForEmoji(res.Emoji),
		Set:       res.Set,
		Change:    res.Changed,
		Changed:   res.Changed,
		Action:    action,
		Notified:  false,
		Reactions: reactionGroupsToJSON(res.Groups),
	}
}
