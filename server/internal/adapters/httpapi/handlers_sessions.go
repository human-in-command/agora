package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

type adminMachineTokenJSON struct {
	IssuedAt   string  `json:"issued_at"`
	IssuedVia  string  `json:"issued_via"`
	LastUsedAt any     `json:"last_used_at"`
	UsesCount  int64   `json:"uses_count"`
	LastIP     *string `json:"last_ip"`
}

type adminMachineIdentityJSON struct {
	Name              string `json:"name"`
	AgentType         string `json:"agent_type"`
	Repo              string `json:"repo"`
	SessionsOpen      int    `json:"sessions_open"`
	SessionsListening int    `json:"sessions_listening"`
	LastSeenAt        any    `json:"last_seen_at"`
}

type listAdminMachinesResponseJSON struct {
	Items      []machineRecordJSON `json:"items"`
	Machines   []machineRecordJSON `json:"machines"`
	Total      int                 `json:"total"`
	HasMore    bool                `json:"has_more"`
	NextCursor any                 `json:"next_cursor"`
}

func (rt *Router) handleListMachines(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	includeRetired := r.URL.Query().Get("retired") == "true" || r.URL.Query().Get("retired") == "1"
	list, err := rt.deps.Machines.ListMachines(r.Context(), actor, includeRetired)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]machineRecordJSON, 0, len(list))
	for _, m := range list {
		items = append(items, machineToJSON(m))
	}
	WriteJSON(w, http.StatusOK, listMachinesResponseJSON{Machines: items})
}

type listMachinesResponseJSON struct {
	Machines []machineRecordJSON `json:"machines"`
}

type listUIMachinesResponseJSON struct {
	Machines []machineRecordJSON `json:"machines"`
	Items    []machineRecordJSON `json:"items"`
}

func (rt *Router) handleListUIMachines(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	includeRetired := r.URL.Query().Get("retired") == "true" || r.URL.Query().Get("retired") == "1"
	list, err := rt.deps.Machines.ListMachines(r.Context(), actor, includeRetired)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]machineRecordJSON, 0, len(list))
	for _, m := range list {
		items = append(items, machineToJSON(m))
	}
	WriteJSON(w, http.StatusOK, listUIMachinesResponseJSON{Machines: items, Items: items})
}

func (rt *Router) handleCapabilities(w http.ResponseWriter, _ *http.Request) {
	WriteJSON(w, http.StatusOK, rt.deps.Sessions.Capabilities())
}

type declareSessionIdentityJSON struct {
	Handle    string `json:"handle"`
	Name      string `json:"name"`
	Machine   string `json:"machine"`
	AgentType string `json:"agent_type"`
	Repo      string `json:"repo"`
}

type declareSessionResponseJSON struct {
	SessionID      int64                         `json:"session_id"`
	Code           string                        `json:"code"`
	Outcome        string                        `json:"outcome"`
	Adapter        string                        `json:"adapter"`
	WakeMode       string                        `json:"wake_mode"`
	Role           string                        `json:"role"`
	RelaunchState  string                        `json:"relaunch_state"`
	RelaunchOf     *int64                        `json:"relaunch_of"`
	RelaunchOfCode any                           `json:"relaunch_of_code"`
	RepositoryID   *int64                        `json:"repository_id"`
	Identity       declareSessionIdentityJSON    `json:"identity"`
	Ignored        *[]domain.SessionIgnoredField `json:"ignored,omitempty"`
}

func (rt *Router) handleDeclareSession(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		AgentType      string `json:"agent_type"`
		Adapter        string `json:"adapter"`
		Name           string `json:"name"`
		Repo           string `json:"repo"`
		Role           string `json:"role"`
		SessionKey     string `json:"session_key"`
		WakeMode       string `json:"wake_mode"`
		PID            *int   `json:"pid"`
		CWD            string `json:"cwd"`
		Remote         string `json:"remote"`
		RepoRoot       string `json:"repo_root"`
		Action         *int64 `json:"action"`
		ActionID       *int64 `json:"action_id"`
		LaunchActionID *int64 `json:"launch_action_id"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var launchActionID *int64
	for _, cand := range []*int64{body.Action, body.ActionID, body.LaunchActionID} {
		if cand != nil && *cand > 0 {
			id := *cand
			launchActionID = &id
			break
		}
	}
	res, err := rt.deps.Sessions.DeclareSession(r.Context(), actor, app.DeclareSessionInput{
		AgentType:  body.AgentType,
		Adapter:    body.Adapter,
		Name:       body.Name,
		Repo:       body.Repo,
		Role:       body.Role,
		SessionKey: body.SessionKey,
		WakeMode:   body.WakeMode,
		PID:        body.PID,
		CWD:        body.CWD,
		Remote:     body.Remote,
		RepoRoot:   body.RepoRoot,
		ActionID:   launchActionID,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	resp := declareSessionResponseJSON{
		SessionID:      res.Session.ID,
		Code:           res.Session.Code,
		Outcome:        res.Outcome,
		Adapter:        res.Session.Adapter,
		WakeMode:       res.Session.WakeMode,
		Role:           res.Session.Role,
		RelaunchState:  res.Session.RelaunchState,
		RelaunchOf:     res.RelaunchOf,
		RelaunchOfCode: nullableString(res.RelaunchOfCode),
		RepositoryID:   res.RepositoryID,
		Identity: declareSessionIdentityJSON{
			Handle:    res.Session.Handle(),
			Name:      res.Session.AgentName,
			Machine:   res.Session.MachineName,
			AgentType: res.Session.AgentType,
			Repo:      res.Session.Repo,
		},
	}
	if len(res.Ignored) > 0 {
		ignored := res.Ignored
		resp.Ignored = &ignored
	}
	WriteJSON(w, http.StatusOK, resp)
}

type listSessionsResponseJSON struct {
	Sessions []sessionJSON `json:"sessions"`
}

func (rt *Router) handleListSessions(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	list, err := rt.deps.Sessions.ListSessions(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, listSessionsResponseJSON{Sessions: sessionsToJSON(list)})
}

type listUISessionsResponseJSON struct {
	Sessions []sessionJSON `json:"sessions"`
	Items    []sessionJSON `json:"items"`
}

func (rt *Router) handleListUISessions(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	list, err := rt.deps.Sessions.ListUISessions(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := sessionsToJSON(list)
	WriteJSON(w, http.StatusOK, listUISessionsResponseJSON{Sessions: items, Items: items})
}

func (rt *Router) handleGetSessionMe(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if actor.SessionID <= 0 {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			apiv3.CodeSessionRequired,
			"An active session header is required for /api/v3/sessions/me.",
			"Provide X-Agora-Session alongside X-Agora-Token.",
		))
		return
	}
	detail, err := rt.deps.Sessions.GetSession(r.Context(), actor, actor.SessionID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, sessionToJSON(detail))
}

func (rt *Router) handleGetSession(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	sessionID, err := parsePositiveID(r.PathValue("session_id"), "session_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	detail, err := rt.deps.Sessions.GetSession(r.Context(), actor, sessionID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, sessionToJSON(detail))
}

func (rt *Router) decodePatchSessionStringField(w http.ResponseWriter, r *http.Request, raw map[string]json.RawMessage, field, why, whatToDo string, dst *string) (present, ok bool) {
	rawVal, exists := raw[field]
	if !exists {
		return false, true
	}
	if string(rawVal) == "null" {
		return true, true
	}
	var s string
	if err := json.Unmarshal(rawVal, &s); err != nil {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			why,
			whatToDo,
			apiv3.FieldProblem{Name: field, Problem: "must be string or null"},
		))
		return true, false
	}
	*dst = s
	return true, true
}

type patchSessionPresenceEventJSON struct {
	SessionID int64 `json:"session_id"`
}

func (rt *Router) handlePatchSession(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	sessionID, err := parsePositiveID(r.PathValue("session_id"), "session_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var raw map[string]json.RawMessage
	if err := DecodeJSON(w, r, &raw, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var in app.PatchSessionInput
	var present, ok bool
	present, ok = rt.decodePatchSessionStringField(w, r, raw, "role", "Role must be a string or null.", "Provide a string role or null to clear it.", &in.Role)
	in.HasRole = present
	if !ok {
		return
	}
	present, ok = rt.decodePatchSessionStringField(w, r, raw, "presence", "presence must be a string or null.", "Provide available, busy, away, or null.", &in.Presence)
	in.HasPresence = present
	if !ok {
		return
	}
	present, ok = rt.decodePatchSessionStringField(w, r, raw, "presence_note", "presence_note must be a string or null.", "Provide a string presence note or null.", &in.PresenceNote)
	in.HasPresenceNote = present
	if !ok {
		return
	}
	updated, err := rt.deps.Sessions.PatchSession(r.Context(), actor, sessionID, in)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	resp := sessionToJSON(updated)
	if rt.deps.Orchestration != nil {
		presMap := rt.deps.Orchestration.GetSessionPresences(r.Context(), []int64{updated.ID})
		if p, ok := presMap[updated.ID]; ok {
			resp.Presence, _ = json.Marshal(nullableString(p.Presence))
			resp.PresenceNote, _ = json.Marshal(nullableString(p.PresenceNote))
			resp.PresenceAt, _ = json.Marshal(nullableTime(p.PresenceAt))
		}
	}
	if rt.deps.EventBus != nil && (in.HasPresence || in.HasPresenceNote || in.HasRole) {
		payload, _ := json.Marshal(patchSessionPresenceEventJSON{SessionID: updated.ID})
		ev := ports.Event{
			Type:       "session.presence",
			Payload:    payload,
			OccurredAt: rt.deps.Clock.Now().UTC(),
		}
		if updated.OwnerUserID > 0 {
			ch := UIUserEventChannel(updated.OwnerUserID)
			ev.Channel = ch
			_ = rt.deps.EventBus.Publish(r.Context(), ch, ev)
		}
		rt.publishSessionTeamUIEventAsync(r.Context(), []int64{updated.ID}, "session.presence")
	}
	WriteJSON(w, http.StatusOK, resp)
}

type deleteSessionResponseJSON struct {
	SessionID int64 `json:"session_id"`
	EndedAt   any   `json:"ended_at"`
	EndReason any   `json:"end_reason"`
	Reason    any   `json:"reason"`
}

func (rt *Router) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	sessionID, err := parsePositiveID(r.PathValue("session_id"), "session_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	closed, err := rt.deps.Sessions.CloseSession(r.Context(), actor, sessionID, body.Reason)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, deleteSessionResponseJSON{
		SessionID: closed.ID,
		EndedAt:   nullableTime(closed.EndedAt),
		EndReason: nullableString(closed.EndReason),
		Reason:    nullableString(strings.TrimSpace(body.Reason)),
	})
}

func isHTTPSRequest(r *http.Request) bool {
	return r != nil && (r.TLS != nil || strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https"))
}

func setInterfaceCookie(w http.ResponseWriter, r *http.Request, token string, expires time.Time) {
	if isHTTPSRequest(r) {
		http.SetCookie(w, &http.Cookie{
			Name:     "__Host-odea_interface",
			Value:    token,
			Path:     "/",
			Expires:  expires,
			HttpOnly: true,
			Secure:   true,
			SameSite: http.SameSiteLaxMode,
		})
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "odea_interface",
		Value:    token,
		Path:     "/",
		Expires:  expires,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

func parsePositiveID(raw, field string) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || id <= 0 {
		return 0, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Identifier must be a positive integer.",
			"Provide a valid positive integer identifier.",
			apiv3.FieldProblem{Name: field, Problem: "must be a positive integer"},
		)
	}
	return id, nil
}

func parsePositiveInt(raw, field string) (int, error) {
	id, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || id <= 0 {
		return 0, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Identifier must be a positive integer.",
			"Provide a valid positive integer identifier.",
			apiv3.FieldProblem{Name: field, Problem: "must be a positive integer"},
		)
	}
	return id, nil
}

func (rt *Router) parseAdminWriteRefusalFilters(w http.ResponseWriter, r *http.Request) (string, *time.Time, bool) {
	codeFilter := strings.TrimSpace(r.URL.Query().Get("code"))
	if len(codeFilter) > 60 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"code filter must be at most 60 characters.",
			"Provide a valid refusal code.",
		))
		return "", nil, false
	}
	var sinceTime *time.Time
	if rawSince := strings.TrimSpace(r.URL.Query().Get("since")); rawSince != "" {
		parsed, err := time.Parse(time.RFC3339Nano, rawSince)
		if err != nil {
			parsed, err = time.Parse(time.RFC3339, rawSince)
		}
		if err != nil {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("since: unreadable timestamp (%q).", rawSince),
				"Provide an ISO 8601 timestamp, e.g. 2026-10-01T00:00:00Z.",
			))
			return "", nil, false
		}
		utc := parsed.UTC()
		sinceTime = &utc
	}
	return codeFilter, sinceTime, true
}

func assembleAdminMachines(list []domain.Machine, activeTokens map[int64]*adminMachineTokenJSON, mergedInto map[int64]string, identitiesByMachine map[int64][]adminMachineIdentityJSON, kind string, viewerUserID int64) []machineRecordJSON {
	items := make([]machineRecordJSON, 0, len(list))
	for _, m := range list {
		var tok *adminMachineTokenJSON
		if t, ok := activeTokens[m.ID]; ok {
			tok = t
		}
		if m.IsOperator {
			continue // not a machine
		}
		if kind != "" && m.Kind != kind {
			continue
		}
		obj := machineToJSON(m)
		obj.ActiveToken = tok
		// `mine`: the caller owns the machine.
		mine := m.OwnerUserID == viewerUserID
		obj.Mine = &mine
		if idents := identitiesByMachine[m.ID]; idents != nil {
			obj.Identities = idents
		}
		if target, ok := mergedInto[m.ID]; ok && target != "" {
			obj.MergedInto = target
		}
		items = append(items, obj)
	}
	return items
}

func buildAdminWriteRefusalQuery(codeFilter string, sinceTime *time.Time, limit, offset int) (string, []any, []any) {
	where := []string{"1=1"}
	args := make([]any, 0, 4)
	if codeFilter != "" {
		args = append(args, codeFilter)
		where = append(where, fmt.Sprintf("code = $%d", len(args)))
	}
	if sinceTime != nil {
		args = append(args, *sinceTime)
		where = append(where, fmt.Sprintf("at >= $%d", len(args)))
	}
	whereClause := strings.Join(where, " AND ")
	queryArgs := append(append([]any{}, args...), limit, offset)
	return whereClause, args, queryArgs
}
