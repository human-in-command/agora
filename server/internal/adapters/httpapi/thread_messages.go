package httpapi

import (
	"context"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
)

// messageExtra is what a message carries beyond the page read: evidence,
// options, the soft-delete and hide marks, the addressed agent and the raw
// event data.
type messageExtra struct {
	replyToDefaulted bool
	evidence         []any
	secretLike       []any
	options          any
	recommended      *int
	deletedAt        *time.Time
	deletedBy        *string
	deletedReason    *string
	hiddenAt         *time.Time
	hiddenBy         *string
	withdrawnAt      *time.Time
	forAgent         *int64
	forSession       *int64
	eventData        any
	eventDataRaw     []byte
	display          *string
}

// messagesPageData is everything loaded around a page of messages that the
// items are rendered from.
type messagesPageData struct {
	agentsMap          map[int64]agentIdentityRow
	sessMap            map[int64]sessionRuntimeRow
	extras             map[int64]messageExtra
	attachmentsByMsg   map[int64]messageAttachmentResponse
	filesByMsg         map[int64][]messageFileResponse
	secretsByMsg       map[int64]messageSecretResponse
	secretsMap         map[string]messageSecretResponse
	announcementsByMsg map[int64]announcementResponse
	delivery           map[string]messageDeliveryResponse
	threadTeamName     string
}

// messagePageIDs are the ids a page of messages needs resolved.
type messagePageIDs struct {
	msgIDs                   []int64
	agents, sessions         map[int64]struct{}
	sysHandles, sysBareNames []string
}

// collectMessagePageIDs gathers the messages, agents and sessions a page of
// messages refers to: authors, causers, request recipients, reactors, the
// sessions of entry lines, and the agents a system line names.
func collectMessagePageIDs(items []domain.Message) messagePageIDs {
	ids := messagePageIDs{
		msgIDs:   make([]int64, 0, len(items)),
		agents:   make(map[int64]struct{}),
		sessions: make(map[int64]struct{}),
	}
	for _, m := range items {
		ids.msgIDs = append(ids.msgIDs, m.ID)
		ids.addMessage(m)
	}
	for _, m := range items {
		if m.Kind == domain.MessageKindSystem {
			refs := domain.ExtractSystemEventAgentRefs(m.EventData, m.Content)
			for _, id := range refs.AgentIDs {
				ids.agents[id] = struct{}{}
			}
			ids.sysHandles = append(ids.sysHandles, refs.Handles...)
			ids.sysBareNames = append(ids.sysBareNames, refs.BareNames...)
		}
	}
	return ids
}

// addMessage notes the agents and sessions one message refers to: its author
// and causer, its request recipients, its reactors, and the sessions an entry
// or departure line speaks of (#943).
func (ids *messagePageIDs) addMessage(m domain.Message) {
	addID := func(set map[int64]struct{}, id *int64) {
		if id != nil && *id > 0 {
			set[*id] = struct{}{}
		}
	}
	addID(ids.agents, m.AuthorAgent)
	addID(ids.sessions, m.AuthorSession)
	addID(ids.agents, m.CausedByAgent)
	addID(ids.sessions, m.CausedBySession)
	for _, rs := range m.RequestStatuses {
		addID(ids.agents, &rs.AgentID)
	}
	for _, rx := range m.Reactions {
		addID(ids.agents, &rx.AgentID)
	}
	for _, speaker := range domain.EntryLineSpeakers(m.EventData) {
		addID(ids.sessions, &speaker.SessionID)
	}
}

func (rt *Router) buildMessagesPageJSON(ctx context.Context, actor domain.Actor, threadID int64, page app.MessagePage) messagesPageResponse {
	timer := stageTimerFromContext(ctx)
	ids := collectMessagePageIDs(page.Items)
	msgIDs := ids.msgIDs
	agentIDSet := ids.agents
	if len(ids.sysHandles) > 0 || len(ids.sysBareNames) > 0 {
		for _, id := range rt.resolveThreadAgentIDsByRefs(ctx, threadID, ids.sysHandles, ids.sysBareNames) {
			agentIDSet[id] = struct{}{}
		}
	}
	timer.mark("system_refs")
	msgThreadTeamID := rt.loadMessageThreadAgents(ctx, threadID, agentIDSet)
	agentIDs := int64Keys(agentIDSet)
	sessionIDs := int64Keys(ids.sessions)
	timer.mark("thread_agents")
	agentsMap, sessMap := rt.lookupAgentIdentities(ctx, actor.UserID, agentIDs, sessionIDs)
	timer.mark("agent_identities")
	if msgThreadTeamID > 0 {
		rt.applyAvailabilityRefs(ctx, msgThreadTeamID, agentIDs, agentsMap)
	}

	timer.mark("availability_refs")

	d := &messagesPageData{
		agentsMap:          agentsMap,
		sessMap:            sessMap,
		extras:             make(map[int64]messageExtra, len(msgIDs)),
		attachmentsByMsg:   make(map[int64]messageAttachmentResponse),
		filesByMsg:         make(map[int64][]messageFileResponse),
		secretsByMsg:       make(map[int64]messageSecretResponse),
		secretsMap:         make(map[string]messageSecretResponse),
		announcementsByMsg: rt.buildAnnouncementMap(ctx, actor, msgIDs),
		delivery:           make(map[string]messageDeliveryResponse),
	}
	timer.mark("announcements")

	if rt.deps.DB != nil && len(msgIDs) > 0 {
		rt.loadMessageAttachments(ctx, msgIDs, d)
		timer.mark("attachments")
		rt.loadMessageFiles(ctx, msgIDs, d)
		timer.mark("message_files")
		rt.loadMessageExtras(ctx, actor, threadID, msgIDs, d)
		timer.mark("message_extras")
		rt.loadMessageSecrets(ctx, threadID, d)
		timer.mark("secrets")
		rt.loadMessageDelivery(ctx, actor, threadID, page, d)
	}

	timer.mark("delivery")
	d.threadTeamName = rt.loadMessageThreadTeamName(ctx, threadID)

	timer.mark("team_name")
	items := make([]messageItemResponse, 0, len(page.Items))
	reactionsMap := make(map[string][]reactionGroupJSON)
	sessionRefs := map[string]string{}
	for _, m := range page.Items {
		items = append(items, d.item(actor, m, sessionRefs, reactionsMap))
	}

	rt.shareHandoffLines(ctx, actor.UserID, items)
	if names := rt.sessionNames(ctx, threadID, sessionRefs); len(names) > 0 {
		for i := range items {
			if data, ok := items[i].EventData.(map[string]any); ok && items[i].Kind == domain.MessageKindSystem {
				items[i].EventData = domain.NameSessions(data, names)
			}
		}
	}

	timer.mark("build_items")
	rt.loadThreadReactions(ctx, actor, threadID, agentsMap, reactionsMap)

	timer.mark("thread_reactions")
	resp := messagesPageResponse{
		HasMore:    page.HasMore,
		Items:      items,
		NextCursor: nullableStrPtr(page.NextCursor),
		Reactions:  reactionsMap,
		ReadsFrom:  page.ReadsFrom,
		Total:      page.Total,
	}
	if actor.Kind == domain.ActorSession && page.ReceivedUpto > 0 {
		resp.ReceivedUpto = ptrOf(page.ReceivedUpto)
	}
	if actor.Kind != domain.ActorSession {
		resp.Delivery = &d.delivery
		if len(d.secretsMap) > 0 {
			resp.Secrets = d.secretsMap
		}
		if refs := rt.resolveTextRefs(ctx, actor, messageRefTexts(items)...); refs != nil {
			resp.Refs = refs
		}
		timer.mark("refs")
	}
	return resp
}

// messageRefTexts lists the texts of the items that may hold references: the
// contents, the summaries and the options.
func messageRefTexts(items []messageItemResponse) []string {
	refTexts := make([]string, 0, len(items)*2)
	for _, it := range items {
		if it.Content != "" {
			refTexts = append(refTexts, it.Content)
		}
		if it.Summary != nil && *it.Summary != "" {
			refTexts = append(refTexts, *it.Summary)
		}
		refTexts = appendOptionRefTexts(refTexts, it.Options)
	}
	return refTexts
}

// applyAvailabilityRefs gives the agents of a team the public reference of
// their availability.
func (rt *Router) applyAvailabilityRefs(ctx context.Context, teamID int64, agentIDs []int64, agentsMap map[int64]agentIdentityRow) {
	for id, ref := range rt.lookupAgentAvailabilityRefs(ctx, teamID, agentIDs) {
		if row, ok := agentsMap[id]; ok {
			row.PublicRef = ref
			agentsMap[id] = row
		}
	}
}
