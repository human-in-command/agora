package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type guestMessageMeta struct {
	author  string
	kind    string
	replyTo *int64
	event   *string
	evtData map[string]any
}

func (rt *Router) enrichGuestViewJSON(ctx context.Context, v app.GuestView) guestViewResponse {
	out := guestViewToJSON(v)
	if rt.deps.Sessions == nil || len(v.Messages) == 0 {
		return out
	}
	mids := make([]int64, 0, len(v.Messages))
	for _, m := range v.Messages {
		mids = append(mids, m.ID)
	}
	rows, err := rt.deps.Sessions.ListGuestMessageMeta(ctx, mids)
	if err != nil || len(rows) == 0 {
		return out
	}
	applyGuestMessageMeta(&out, parseGuestMessageMeta(rows))
	return out
}

// applyGuestMessageMeta overlays the stored author, kind, reply target and
// gateway access step on each message that has a metadata row.
func applyGuestMessageMeta(view *guestViewResponse, metaMap map[int64]guestMessageMeta) {
	for i := range view.Messages {
		m := &view.Messages[i]
		gm, exists := metaMap[m.ID]
		if !exists {
			continue
		}
		if gm.author != "" {
			m.Author = gm.author
		}
		m.Kind = gm.kind
		m.AnswerTo = gm.replyTo
		m.Access = guestGatewayAccess(gm.evtData)
	}
}

func parseGuestMessageMeta(rows []ports.GuestMessageMetaRow) map[int64]guestMessageMeta {
	metaMap := make(map[int64]guestMessageMeta, len(rows))
	for _, row := range rows {
		gm := guestMessageMeta{replyTo: row.ReplyTo, event: row.Event}
		if len(row.EventData) > 0 {
			_ = json.Unmarshal(row.EventData, &gm.evtData)
		}
		switch {
		case row.Kind == "system":
			gm.kind = "system"
			gm.author = "Odea"
		case isHumanAgentType(row.AgentType):
			gm.kind = "human"
			if row.AgentName != "" {
				first, size := utf8.DecodeRuneInString(row.AgentName)
				gm.author = strings.ToUpper(string(first)) + row.AgentName[size:]
			} else {
				gm.author = row.UserDisplayName
			}
		case row.AgentType == "invite" || row.AgentType == "guest":
			gm.kind = "guest"
			if row.AgentType == "invite" {
				gm.author = row.AgentName
			}
		default:
			// The view already carries the name the guest may read.
			gm.kind = "agent"
		}
		metaMap[row.ID] = gm
	}
	return metaMap
}

// guestGatewayAccess reads the access step off a gateway event, or returns nil
// when the event was not raised by a gateway.
func guestGatewayAccess(evtData map[string]any) *guestAccessResponse {
	if evtData == nil || (evtData["par"] != "passerelle" && evtData["by"] != "gateway") {
		return nil
	}
	step, _ := evtData["etape"].(string)
	if step == "" {
		step, _ = evtData["stage"].(string)
	}
	if step == "entree" {
		step = "entry"
	}
	by, _ := evtData["par_qui"].(string)
	if by == "" {
		by, _ = evtData["who"].(string)
	}
	expiresOn := evtData["expire_le"]
	if expiresOn == nil {
		expiresOn = evtData["deadline"]
	}
	return &guestAccessResponse{Step: step, By: by, ExpiresOn: expiresOn}
}

type toolOutageKey struct {
	machineID int64
	tool      string
}

func (rt *Router) loadActiveToolOutages(ctx context.Context, machineIDs []int64, now time.Time) map[toolOutageKey]domain.ToolOutage {
	out := make(map[toolOutageKey]domain.ToolOutage)
	if rt.deps.Sessions == nil || len(machineIDs) == 0 {
		return out
	}
	items, err := rt.deps.Sessions.ListActiveToolOutages(ctx, machineIDs, now)
	if err != nil {
		return out
	}
	for _, item := range items {
		out[toolOutageKey{machineID: item.MachineID, tool: item.Tool}] = item
	}
	return out
}

func (rt *Router) requestedSessionLevels(ctx context.Context, sessionIDs []int64) map[int64]string {
	if rt.deps.Sessions == nil || len(sessionIDs) == 0 {
		return make(map[int64]string)
	}
	out, err := rt.deps.Sessions.RequestedSessionLevels(ctx, sessionIDs)
	if err != nil {
		return make(map[int64]string)
	}
	return out
}

func (rt *Router) handleUICandidatesParity(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	contextMode, err := rt.contextModeParam(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var threadID int64
	if raw := r.PathValue("thread_id"); raw != "" {
		threadID, err = parsePositiveID(raw, "thread_id")
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	now := rt.deps.Clock.Now().UTC()
	sessionsOut := rt.buildCandidateSessionItems(r.Context(), actor.UserID, threadID, now)
	agentsOut := rt.buildCandidateAgentItems(r.Context(), actor.UserID, threadID)
	payload := map[string]any{
		"sessions": keepContextItems(sessionsOut, contextMode),
		"agents":   keepContextItems(agentsOut, contextMode),
	}
	if threadID > 0 {
		payload["thread_id"] = threadID
	}
	WriteJSON(w, http.StatusOK, payload)
}

func (rt *Router) buildCandidateSessionItems(ctx context.Context, ownerUserID, threadID int64, now time.Time) []map[string]any {
	if rt.deps.Sessions == nil {
		return make([]map[string]any, 0)
	}
	rows, err := rt.deps.Sessions.ListCandidateOpenSessions(ctx, ownerUserID, threadID)
	if err != nil {
		return make([]map[string]any, 0)
	}
	sessionsOut := make([]map[string]any, 0, len(rows))
	sessionIDs := make([]int64, 0, len(rows))
	for _, row := range rows {
		handle := row.AgentName + "@" + row.MachineName
		dName := row.Role
		if dName == "" {
			dName = row.Code
		}
		addr := handle
		if row.Role != "" {
			addr = handle + " « " + row.Role + " »"
		}
		var warningVal any
		if row.Deliverer == nil || strings.TrimSpace(*row.Deliverer) == "" || row.HeartbeatAt == nil || now.Sub(*row.HeartbeatAt) > 90*time.Second {
			warningVal = "Session has no active push deliverer."
		}
		sessionIDs = append(sessionIDs, row.ID)
		sessionsOut = append(sessionsOut, map[string]any{
			"ref": handle + "#" + row.Code, "handle": handle, "name": row.AgentName,
			"machine": row.MachineName, "agent_type": row.AgentType, "repo": row.Repo,
			"session_id": row.ID, "session_code": row.Code, "session_role": nullableString(row.Role),
			"display_name": dName, "address": addr, "model": row.Model, "warning": warningVal,
		})
	}
	if len(sessionIDs) > 0 {
		sessSpaces := rt.loadSessionSpaces(ctx, ownerUserID, sessionIDs)
		for _, item := range sessionsOut {
			sid, _ := item["session_id"].(int64)
			setItemSpaces(item, sessSpaces[sid])
		}
	}
	return sessionsOut
}

func (rt *Router) buildCandidateAgentItems(ctx context.Context, ownerUserID, threadID int64) []map[string]any {
	if rt.deps.Sessions == nil {
		return make([]map[string]any, 0)
	}
	var spawnableByMachine map[int64][]domain.Installation
	if rt.deps.Orchestration != nil {
		var sErr error
		spawnableByMachine, sErr = rt.deps.Orchestration.SpawnableInstallationsByOwner(ctx, ownerUserID)
		if sErr != nil && rt.deps.Logger != nil {
			rt.deps.Logger.ErrorContext(ctx, "load spawnable installations for candidates failed", "error", sErr, "user_id", ownerUserID)
		}
	}
	rows, err := rt.deps.Sessions.ListCandidateIdleAgents(ctx, ownerUserID, threadID)
	if err != nil {
		if rt.deps.Logger != nil {
			rt.deps.Logger.ErrorContext(ctx, "load candidate agents failed", "error", err, "user_id", ownerUserID, "thread_id", threadID)
		}
		return make([]map[string]any, 0)
	}
	agentsOut := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		handle := row.AgentName + "@" + row.MachineName
		var unavailableVal any
		if !app.CanSpawnToolOnMachine(row.AgentType, spawnableByMachine[row.MachineID]) {
			unavailableVal = "No open session and cannot be spawned on this host."
		}
		agentsOut = append(agentsOut, map[string]any{
			"ref": handle, "handle": handle, "name": row.AgentName, "machine": row.MachineName,
			"agent_type": row.AgentType, "repo": row.Repo, "session_id": nil, "address": handle,
			"last_seen_at": row.LastSeenAt.UTC().Format(time.RFC3339Nano), "warning": nil, "unavailable": unavailableVal,
		})
	}
	if len(agentsOut) > 0 {
		rt.attachCandidateAgentSpaces(ctx, ownerUserID, agentsOut)
	}
	return agentsOut
}

func (rt *Router) attachCandidateAgentSpaces(ctx context.Context, ownerUserID int64, agentsOut []map[string]any) {
	idx := rt.loadProjectIndex(ctx, ownerUserID)
	for _, item := range agentsOut {
		var set domain.SpaceSet
		if repo, _ := item["repo"].(string); repo != "" && repo != "aucun" {
			if p, ok := idx.Resolve(domain.SessionProjectInput{AgentRepo: repo}); ok {
				set = domain.SpaceSet{Keys: domain.UnionSpaceKeys([][]string{p.Spaces}), AllSpaces: p.AllSpaces}
			}
		}
		setItemSpaces(item, set)
	}
}
