package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"odea/server/internal/app"
	"odea/server/internal/domain"
	"odea/server/internal/ports"
)

type guestMessageMeta struct {
	author  string
	kind    string
	replyTo *int64
	event   *string
	evtData map[string]json.RawMessage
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
func guestGatewayAccess(evtData map[string]json.RawMessage) *guestAccessResponse {
	if evtData == nil || (rawMapString(evtData, "par") != "passerelle" && rawMapString(evtData, "by") != "gateway") {
		return nil
	}
	step := rawMapString(evtData, "etape")
	if step == "" {
		step = rawMapString(evtData, "stage")
	}
	if step == "entree" {
		step = "entry"
	}
	by := rawMapString(evtData, "par_qui")
	if by == "" {
		by = rawMapString(evtData, "who")
	}
	var expiresOn json.RawMessage
	if raw, ok := evtData["expire_le"]; ok && len(raw) > 0 && string(raw) != "null" {
		expiresOn = raw
	} else if raw, ok := evtData["deadline"]; ok && len(raw) > 0 && string(raw) != "null" {
		expiresOn = raw
	}
	var expiresVal any
	if len(expiresOn) > 0 {
		expiresVal = expiresOn
	}
	return &guestAccessResponse{Step: step, By: by, ExpiresOn: expiresVal}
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
	WriteJSON(w, http.StatusOK, candidatesResponse{
		Agents:   keepContextItems(agentsOut, contextMode),
		Sessions: keepContextItems(sessionsOut, contextMode),
		ThreadID: threadID,
	})
}

func (rt *Router) buildCandidateSessionItems(ctx context.Context, ownerUserID, threadID int64, now time.Time) []candidateSessionItem {
	if rt.deps.Sessions == nil {
		return make([]candidateSessionItem, 0)
	}
	rows, err := rt.deps.Sessions.ListCandidateOpenSessions(ctx, ownerUserID, threadID)
	if err != nil {
		return make([]candidateSessionItem, 0)
	}
	sessionsOut := make([]candidateSessionItem, 0, len(rows))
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
		var warningCode *string
		if row.Deliverer == nil || strings.TrimSpace(*row.Deliverer) == "" || row.HeartbeatAt == nil || now.Sub(*row.HeartbeatAt) > 90*time.Second {
			warningCode = ptrOf(string(domain.NoticeNoPushDeliverer))
		}
		sessionIDs = append(sessionIDs, row.ID)
		sessionsOut = append(sessionsOut, candidateSessionItem{
			Address: addr, AgentType: row.AgentType, DisplayName: dName, Handle: handle,
			Machine: row.MachineName, Model: row.Model, Name: row.AgentName, Ref: handle + "#" + row.Code,
			Repo: row.Repo, SessionCode: row.Code, SessionID: row.ID, SessionRole: nullableStrPtr(row.Role),
			WarningCode: warningCode,
		})
	}
	if len(sessionIDs) > 0 {
		sessSpaces := rt.loadSessionSpaces(ctx, ownerUserID, sessionIDs)
		for i := range sessionsOut {
			sessionsOut[i].setSpaces(sessSpaces[sessionsOut[i].SessionID])
		}
	}
	return sessionsOut
}

func (rt *Router) buildCandidateAgentItems(ctx context.Context, ownerUserID, threadID int64) []candidateAgentItem {
	if rt.deps.Sessions == nil {
		return make([]candidateAgentItem, 0)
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
		return make([]candidateAgentItem, 0)
	}
	agentsOut := make([]candidateAgentItem, 0, len(rows))
	for _, row := range rows {
		handle := row.AgentName + "@" + row.MachineName
		var unavailableCode *string
		if !app.CanSpawnToolOnMachine(row.AgentType, spawnableByMachine[row.MachineID]) {
			unavailableCode = ptrOf(string(domain.NoticeNoOpenOrSpawn))
		}
		agentsOut = append(agentsOut, candidateAgentItem{
			Address: handle, AgentType: row.AgentType, Handle: handle,
			LastSeenAt: row.LastSeenAt.UTC().Format(time.RFC3339Nano), Machine: row.MachineName,
			Name: row.AgentName, Ref: handle, Repo: row.Repo, UnavailableCode: unavailableCode,
		})
	}
	if len(agentsOut) > 0 {
		rt.attachCandidateAgentSpaces(ctx, ownerUserID, agentsOut)
	}
	return agentsOut
}

func (rt *Router) attachCandidateAgentSpaces(ctx context.Context, ownerUserID int64, agentsOut []candidateAgentItem) {
	idx := rt.loadProjectIndex(ctx, ownerUserID)
	for i := range agentsOut {
		var set domain.SpaceSet
		if repo := agentsOut[i].Repo; repo != "" && repo != "aucun" {
			if p, ok := idx.Resolve(domain.SessionProjectInput{AgentRepo: repo}); ok {
				set = domain.SpaceSet{Keys: domain.UnionSpaceKeys([][]string{p.Spaces}), AllSpaces: p.AllSpaces}
			}
		}
		agentsOut[i].setSpaces(set)
	}
}
