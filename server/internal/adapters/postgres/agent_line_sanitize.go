package postgres

// The read-time sanitizing of system lines: #877 hides another owner's agent
// behind its public name, and an entry or departure line reads the role of the
// session it names (#943). An agent is not a session, so the role is resolved by
// the session id the line stored, never by the agent's latest session.

import (
	"context"
	"strings"

	"agora/server/internal/domain"
)

type systemMessageToSanitize struct {
	ThreadID      int64
	CausedByAgent int64
	Event         string
	EventData     []byte
	Content       string
}

func sanitizeSystemMessagesBatch(
	ctx context.Context,
	q Querier,
	viewerUserID int64,
	foreignAll bool,
	msgs []systemMessageToSanitize,
) []string {
	out := make([]string, len(msgs))
	for i, m := range msgs {
		out[i] = m.Content
	}
	if q == nil || len(msgs) == 0 || (!foreignAll && viewerUserID <= 0) {
		return out
	}
	parsed, allAgentIDs, handlesByThread, bareByThread := parseSanitizeSystemMessages(msgs)
	threadRefIDs, threadIDs := resolveSanitizeThreadRefIDs(ctx, q, handlesByThread, bareByThread)
	allAgentIDs = append(allAgentIDs, threadIDs...)
	uniqueIDs := dedupePositiveIDs(allAgentIDs)
	if len(uniqueIDs) == 0 {
		return out
	}
	metaByID, err := loadSanitizeAgentMeta(ctx, q, uniqueIDs)
	if err != nil {
		return out
	}

	// The roles of the sessions these lines speak of, in one read (#943).
	sessionRoles := loadSanitizeSessionRoles(ctx, q, sanitizeLineSessionIDs(parsed))

	perMsgForeign := make([][]int64, len(msgs))
	perMsgReadable := make([][]int64, len(msgs))
	var allForeignIDs []int64
	readableSeen := false
	for i, pm := range parsed {
		msgForeign, matchedHandles, matchedBare := explicitSanitizeForeignIDs(pm, metaByID, viewerUserID, foreignAll)
		candIDs := threadRefIDs[pm.threadID]
		msgForeign = append(msgForeign, handleSanitizeForeignIDs(pm, candIDs, matchedHandles, metaByID, viewerUserID, foreignAll)...)
		msgForeign = append(msgForeign, bareNameSanitizeForeignIDs(pm, candIDs, matchedBare, metaByID, viewerUserID, foreignAll)...)
		msgForeign = dedupePositiveIDs(msgForeign)
		perMsgForeign[i] = msgForeign
		allForeignIDs = append(allForeignIDs, msgForeign...)
		if domain.IsEntryLineEvent(pm.event) {
			perMsgReadable[i] = readableSanitizeIDs(pm, msgForeign, metaByID, sessionRoles)
			readableSeen = readableSeen || len(perMsgReadable[i]) > 0
		}
	}
	allForeignIDs = dedupePositiveIDs(allForeignIDs)
	if len(allForeignIDs) == 0 && !readableSeen {
		return out
	}

	var pubNames map[int64]domain.PublicAgentName
	if len(allForeignIDs) > 0 {
		pubNames = resolvePublicAgentNames(ctx, q, allForeignIDs, nil)
	}
	for i, m := range msgs {
		if len(perMsgForeign[i]) == 0 && len(perMsgReadable[i]) == 0 {
			continue
		}
		entryLine := domain.IsEntryLineEvent(parsed[i].event)
		masks := buildSanitizeMasks(parsed[i], perMsgForeign[i], metaByID, pubNames, sessionRoles, !foreignAll && entryLine)
		masks = append(masks, buildReadableMasks(parsed[i], perMsgReadable[i], metaByID, sessionRoles)...)
		out[i] = domain.SanitizeSystemText(m.Content, masks)
	}
	return out
}

// sanitizeLineSessionIDs lists the sessions these lines speak of, once.
func sanitizeLineSessionIDs(parsed []systemMsgParsed) []int64 {
	seen := make(map[int64]struct{}, len(parsed))
	ids := make([]int64, 0, len(parsed))
	for _, pm := range parsed {
		for _, speaker := range pm.speakers {
			if speaker.SessionID <= 0 {
				continue
			}
			if _, dup := seen[speaker.SessionID]; dup {
				continue
			}
			seen[speaker.SessionID] = struct{}{}
			ids = append(ids, speaker.SessionID)
		}
	}
	return ids
}

// loadSanitizeSessionRoles reads the role of each session named by a line, ended
// or not: the role a line reads is that one's (#943).
func loadSanitizeSessionRoles(ctx context.Context, q Querier, sessionIDs []int64) map[int64]string {
	roles := make(map[int64]string, len(sessionIDs))
	if q == nil || len(sessionIDs) == 0 {
		return roles
	}
	rows, err := q.Query(ctx, `
		SELECT s.id, COALESCE(s.role, '')
		FROM sessions s
		WHERE s.id = ANY($1::bigint[])
	`, sessionIDs)
	if err != nil {
		return roles
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var role string
		if rows.Scan(&id, &role) == nil {
			roles[id] = strings.TrimSpace(role)
		}
	}
	return roles
}

// readableSanitizeIDs are the agents an entry or departure line names and this
// reader may read: they stay unmasked, so the line reads their role (#943).
func readableSanitizeIDs(pm systemMsgParsed, foreignIDs []int64, metaByID map[int64]systemMsgAgentMeta, sessionRoles map[int64]string) []int64 {
	masked := make(map[int64]struct{}, len(foreignIDs))
	for _, id := range foreignIDs {
		masked[id] = struct{}{}
	}
	seen := make(map[int64]struct{}, len(pm.explicitIDs))
	var out []int64
	for _, id := range pm.explicitIDs {
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		if _, ok := masked[id]; ok {
			continue
		}
		am, ok := metaByID[id]
		if !ok || am.handle == "" || pm.agentRole(id, sessionRoles) == "" {
			continue
		}
		out = append(out, id)
	}
	return out
}

// buildReadableMasks builds the masks of the agents the reader may read.
func buildReadableMasks(pm systemMsgParsed, ids []int64, metaByID map[int64]systemMsgAgentMeta, sessionRoles map[int64]string) []domain.AgentTextMask {
	masks := make([]domain.AgentTextMask, 0, len(ids))
	for _, id := range ids {
		am, ok := metaByID[id]
		if !ok {
			continue
		}
		role := pm.agentRole(id, sessionRoles)
		mask := domain.AgentLineMask(am.handle, am.name, role, "", true)
		if written := pm.writtenRoles[am.handle]; written != "" && written != role {
			mask.WrittenRoles = []string{written}
		}
		masks = append(masks, mask)
	}
	return masks
}

type systemMsgParsed struct {
	threadID     int64
	event        string
	explicitIDs  []int64
	handles      []string
	bareNames    []string
	speakers     []domain.EntryLineSpeaker // the agents the line names, per field
	writtenRoles map[string]string
}

// agentRole is the role every field that names this agent agrees on. A line that
// names no session reads no role, and a handle standing twice through two
// sessions of one agent has none: the text of the line then keeps the plain
// handle rather than guess which session stands where (#943).
func (pm systemMsgParsed) agentRole(agentID int64, roles map[int64]string) string {
	role := ""
	named := false
	for _, speaker := range pm.speakers {
		if speaker.AgentID != agentID {
			continue
		}
		this := ""
		if speaker.SessionID > 0 {
			this = strings.TrimSpace(roles[speaker.SessionID])
		}
		if this == "" || (named && this != role) {
			return ""
		}
		role = this
		named = true
	}
	return role
}

type systemMsgAgentMeta struct {
	id        int64
	name      string
	machine   string
	handle    string
	agentType string
	ownerID   int64
	ownerName string
}

func parseSanitizeSystemMessages(msgs []systemMessageToSanitize) ([]systemMsgParsed, []int64, map[int64][]string, map[int64][]string) {
	parsed := make([]systemMsgParsed, len(msgs))
	var allAgentIDs []int64
	handlesByThread := make(map[int64][]string)
	bareByThread := make(map[int64][]string)

	for i, m := range msgs {
		refs := domain.ExtractSystemEventAgentRefs(m.EventData, m.Content)
		var exp []int64
		if m.CausedByAgent > 0 {
			exp = append(exp, m.CausedByAgent)
		}
		exp = append(exp, refs.AgentIDs...)
		exp = dedupePositiveIDs(exp)
		parsed[i] = systemMsgParsed{
			threadID:     m.ThreadID,
			event:        m.Event,
			explicitIDs:  exp,
			handles:      refs.Handles,
			bareNames:    refs.BareNames,
			speakers:     domain.EntryLineSpeakers(m.EventData),
			writtenRoles: domain.StoredLineRoles(m.EventData),
		}
		allAgentIDs = append(allAgentIDs, exp...)
		if m.ThreadID > 0 {
			if len(refs.Handles) > 0 {
				handlesByThread[m.ThreadID] = append(handlesByThread[m.ThreadID], refs.Handles...)
			}
			if len(refs.BareNames) > 0 {
				bareByThread[m.ThreadID] = append(bareByThread[m.ThreadID], refs.BareNames...)
			}
		}
	}
	return parsed, allAgentIDs, handlesByThread, bareByThread
}

func resolveSanitizeThreadRefIDs(ctx context.Context, q Querier, handlesByThread, bareByThread map[int64][]string) (map[int64][]int64, []int64) {
	var extraIDs []int64
	threadRefIDs := make(map[int64][]int64)
	threadIDsSeen := make(map[int64]struct{})
	for tid := range handlesByThread {
		threadIDsSeen[tid] = struct{}{}
	}
	for tid := range bareByThread {
		threadIDsSeen[tid] = struct{}{}
	}
	for tid := range threadIDsSeen {
		ids := resolveThreadAgentIDsByRefs(ctx, q, tid, handlesByThread[tid], bareByThread[tid])
		if len(ids) > 0 {
			threadRefIDs[tid] = ids
			extraIDs = append(extraIDs, ids...)
		}
	}
	return threadRefIDs, extraIDs
}

func loadSanitizeAgentMeta(ctx context.Context, q Querier, uniqueIDs []int64) (map[int64]systemMsgAgentMeta, error) {
	metaByID := make(map[int64]systemMsgAgentMeta, len(uniqueIDs))
	rows, err := q.Query(ctx, `
		SELECT a.id, a.name, m.name, COALESCE(a.agent_type, ''),
		       COALESCE(a.user_id, m.owner_user_id, 0),
		       COALESCE(NULLIF(ou.display_name, ''), ou.login, '')
		FROM agents a
		JOIN machines m ON m.id = a.machine_id
		LEFT JOIN users ou ON ou.id = COALESCE(a.user_id, m.owner_user_id)
		WHERE a.id = ANY($1::bigint[])
	`, uniqueIDs)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var am systemMsgAgentMeta
		if rows.Scan(&am.id, &am.name, &am.machine, &am.agentType, &am.ownerID, &am.ownerName) == nil {
			am.handle = am.name + "@" + am.machine
			metaByID[am.id] = am
		}
	}
	rows.Close()
	return metaByID, nil
}

func isForeignNonHumanAgent(am systemMsgAgentMeta, viewerUserID int64, foreignAll bool) bool {
	if domain.IsHumanAgentType(am.agentType) || domain.IsGuestAgentType(am.agentType) || strings.EqualFold(am.machine, "gateway") {
		return false
	}
	if foreignAll {
		return true
	}
	return viewerUserID > 0 && am.ownerID > 0 && am.ownerID != viewerUserID
}

func explicitSanitizeForeignIDs(pm systemMsgParsed, metaByID map[int64]systemMsgAgentMeta, viewerUserID int64, foreignAll bool) ([]int64, map[string]struct{}, map[string]struct{}) {
	matchedHandles := make(map[string]struct{}, len(pm.explicitIDs))
	matchedBare := make(map[string]struct{}, len(pm.explicitIDs))
	var msgForeign []int64
	for _, id := range pm.explicitIDs {
		am, ok := metaByID[id]
		if !ok {
			continue
		}
		matchedHandles[am.handle] = struct{}{}
		matchedBare[am.name] = struct{}{}
		if isForeignNonHumanAgent(am, viewerUserID, foreignAll) {
			msgForeign = append(msgForeign, id)
		}
	}
	return msgForeign, matchedHandles, matchedBare
}

func handleSanitizeForeignIDs(pm systemMsgParsed, candIDs []int64, matchedHandles map[string]struct{}, metaByID map[int64]systemMsgAgentMeta, viewerUserID int64, foreignAll bool) []int64 {
	var msgForeign []int64
	for _, h := range pm.handles {
		if _, ok := matchedHandles[h]; ok {
			continue
		}
		if !foreignAll && viewerUserID > 0 {
			viewerOwnsHandle := false
			for _, cid := range candIDs {
				if am, ok := metaByID[cid]; ok && am.handle == h && am.ownerID == viewerUserID {
					viewerOwnsHandle = true
					break
				}
			}
			if viewerOwnsHandle {
				continue
			}
		}
		for _, cid := range candIDs {
			if am, ok := metaByID[cid]; ok && am.handle == h && isForeignNonHumanAgent(am, viewerUserID, foreignAll) {
				msgForeign = append(msgForeign, cid)
			}
		}
	}
	return msgForeign
}

func bareNameSanitizeForeignIDs(pm systemMsgParsed, candIDs []int64, matchedBare map[string]struct{}, metaByID map[int64]systemMsgAgentMeta, viewerUserID int64, foreignAll bool) []int64 {
	var msgForeign []int64
	for _, bn := range pm.bareNames {
		if _, ok := matchedBare[bn]; ok {
			continue
		}
		if !foreignAll && viewerUserID > 0 {
			viewerOwnsBare := false
			for _, cid := range candIDs {
				if am, ok := metaByID[cid]; ok && am.name == bn && am.ownerID == viewerUserID {
					viewerOwnsBare = true
					break
				}
			}
			if viewerOwnsBare {
				continue
			}
		}
		for _, cid := range candIDs {
			if am, ok := metaByID[cid]; ok && am.name == bn && isForeignNonHumanAgent(am, viewerUserID, foreignAll) {
				msgForeign = append(msgForeign, cid)
			}
		}
	}
	return msgForeign
}

// buildSanitizeMasks builds the masks of the agents this reader may not read.
// roleVisible says whether the reader may read a role at all: a gateway guest
// reads neither a role nor a reason (#943), so its masks carry none and its lines
// keep the public name.
func buildSanitizeMasks(pm systemMsgParsed, foreignIDs []int64, metaByID map[int64]systemMsgAgentMeta, pubNames map[int64]domain.PublicAgentName, sessionRoles map[int64]string, roleVisible bool) []domain.AgentTextMask {
	masks := make([]domain.AgentTextMask, 0, len(foreignIDs))
	for _, id := range foreignIDs {
		am, ok := metaByID[id]
		if !ok {
			continue
		}
		pub := ""
		if pn, ok := pubNames[id]; ok && strings.TrimSpace(pn.Name) != "" {
			pub = pn.Name
		} else {
			pub = domain.ResolvePublicAgentName(domain.PublicAgentNameInput{
				OwnerDisplayName: am.ownerName,
				AgentType:        am.agentType,
			}).Name
		}
		role := ""
		if roleVisible {
			role = pm.agentRole(id, sessionRoles)
		}
		mask := domain.AgentLineMask(am.handle, am.name, role, pub, false)
		if written := pm.writtenRoles[am.handle]; written != "" && written != role {
			mask.WrittenRoles = []string{written}
		}
		masks = append(masks, mask)
	}
	return masks
}
