package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"odea/server/internal/domain"
	"odea/server/internal/ports"
	"odea/shared/apiv3"
)

func uiPermissionRowFromPort(row ports.ThreadPermissionRow) uiPermissionRow {
	return uiPermissionRow{
		ID:             row.ID,
		RequestID:      row.RequestID,
		SessionID:      row.SessionID,
		Kind:           row.Kind,
		Tool:           row.Tool,
		InputRaw:       row.InputRaw,
		InputTruncated: row.InputTruncated,
		InputSHA256:    row.InputSHA256,
		OptionsRaw:     row.OptionsRaw,
		State:          row.State,
		Since:          row.Since,
		ExpiresOn:      row.ExpiresOn,
		CreatedAt:      row.CreatedAt,
		SessionCode:    row.SessionCode,
		SessionRole:    row.SessionRole,
		Handle:         row.Handle,
		AgentType:      row.AgentType,
		Repo:           row.Repo,
		Machine:        row.Machine,
	}
}

type threadPermissionsJSON struct {
	ThreadID int64            `json:"thread_id"`
	Items    []permissionCard `json:"items"`
}

type reconnectStartedJSON struct {
	ID           string `json:"id"`
	Tool         string `json:"tool"`
	Step         string `json:"step"`
	URL          any    `json:"url"`
	UserCode     any    `json:"user_code"`
	AwaitingCode bool   `json:"awaiting_code"`
	Message      any    `json:"message"`
	ExpiresAt    string `json:"expires_at"`
	ExpiresOn    string `json:"expires_on"`
}

type reconnectViewJSON struct {
	ID           string  `json:"id"`
	Tool         string  `json:"tool"`
	Step         string  `json:"step"`
	URL          *string `json:"url"`
	UserCode     *string `json:"user_code"`
	AwaitingCode bool    `json:"awaiting_code"`
	Message      *string `json:"message"`
	ExpiresAt    string  `json:"expires_at"`
}

type reconnectPasteJSON struct {
	ID           string `json:"id"`
	Tool         string `json:"tool"`
	Step         string `json:"step"`
	URL          any    `json:"url"`
	UserCode     any    `json:"user_code"`
	AwaitingCode bool   `json:"awaiting_code"`
	Message      any    `json:"message"`
}

type reconnectCancelJSON struct {
	ID           string `json:"id"`
	Tool         string `json:"tool"`
	Step         string `json:"step"`
	AwaitingCode bool   `json:"awaiting_code"`
	Message      any    `json:"message"`
}

type compactRequestJSON struct {
	ID          int64  `json:"id"`
	Type        string `json:"type"`
	State       string `json:"state"`
	SessionID   int64  `json:"session_id"`
	Lane        any    `json:"lane"`
	Reason      any    `json:"reason"`
	HumanLine   any    `json:"human_line"`
	Percentage  any    `json:"percentage"`
	RequestedAt string `json:"requested_at"`
	FinishedAt  any    `json:"finished_at"`
	Result      any    `json:"result"`
}

func (rt *Router) handleUIThreadPermissions(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if _, err := rt.loadVisibleThread(r.Context(), actor.UserID, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]permissionCard, 0)
	inThread := map[int64]struct{}{}
	if rt.deps.DB != nil {
		if !rt.ensureUIService(w, r) {
			return
		}
		rows, threadSessions, err := rt.deps.UI.ListThreadPermissionsSnapshot(r.Context(), actor, threadID)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		for _, row := range rows {
			items = append(items, permissionCard{request: buildUIPermissionCard(uiPermissionRowFromPort(row))})
		}
		inThread = threadSessions
	}
	// Priority per session: open request > wait card > raw activity.
	now := rt.deps.Clock.Now().UTC()
	var waitCards, activityCards []permissionCard
	for _, c := range rt.loadOpenPermissionWaitCards(r.Context(), actor.UserID) {
		waitCards = append(waitCards, permissionCard{wait: buildPermissionWaitCard(c, "action")})
	}
	for _, c := range rt.loadThreadActivityPermissionWaits(r.Context(), actor.UserID, threadID, now) {
		activityCards = append(activityCards, permissionCard{wait: buildPermissionWaitCard(c, "activity")})
	}
	items = mergeThreadPermissionWaits(items, waitCards, activityCards, inThread)
	WriteJSON(w, http.StatusOK, threadPermissionsJSON{
		ThreadID: threadID,
		Items:    items,
	})
}

// parseReconnectCard parses the reconnect "card" field, accepting either an
// integer card ID or a composite "<machine_id>:<tool>" string emitted by For You.
func parseReconnectCard(raw json.RawMessage) (cardID int64, machineID *int64, tool string, err error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return 0, nil, "", nil
	}
	var num int64
	if err := json.Unmarshal(raw, &num); err == nil {
		if num < 0 {
			return 0, nil, "", domain.InvalidInput(apiv3.CodeInvalidField, "Field 'card' must be a non-negative integer or '<machine_id>:<tool>'.", "Provide a valid disconnection card identifier.")
		}
		return num, nil, "", nil
	}
	var str string
	if err := json.Unmarshal(raw, &str); err != nil {
		return 0, nil, "", domain.InvalidInput(apiv3.CodeInvalidField, "Field 'card' must be an integer or '<machine_id>:<tool>' string.", "Provide a valid disconnection card identifier.")
	}
	str = strings.TrimSpace(str)
	if str == "" {
		return 0, nil, "", nil
	}
	if idx := strings.IndexByte(str, ':'); idx >= 0 {
		machPart := strings.TrimSpace(str[:idx])
		toolPart := strings.TrimSpace(str[idx+1:])
		mid, parseErr := strconv.ParseInt(machPart, 10, 64)
		if parseErr != nil || mid <= 0 || toolPart == "" {
			return 0, nil, "", domain.InvalidInput(apiv3.CodeInvalidField, "Field 'card' must match '<machine_id>:<tool>'.", "Provide a valid disconnection card identifier.")
		}
		return 0, &mid, toolPart, nil
	}
	if parsed, parseErr := strconv.ParseInt(str, 10, 64); parseErr == nil && parsed >= 0 {
		return parsed, nil, "", nil
	}
	return 0, nil, "", domain.InvalidInput(apiv3.CodeInvalidField, "Field 'card' must be an integer or '<machine_id>:<tool>' string.", "Provide a valid disconnection card identifier.")
}

func (rt *Router) handleUIStartReconnect(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Card      json.RawMessage `json:"card"`
		MachineID *int64          `json:"machine_id"`
		Tool      string          `json:"tool"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	cardID, cardMachID, cardTool, err := parseReconnectCard(body.Card)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	machineID := body.MachineID
	if machineID == nil && cardMachID != nil {
		machineID = cardMachID
	}
	tool := strings.TrimSpace(body.Tool)
	if tool == "" && cardTool != "" {
		tool = cardTool
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	res, err := rt.deps.UI.StartReconnect(r.Context(), actor, machineID, cardID, tool)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if machineID != nil && rt.deps.Orchestration != nil {
		rt.deps.Orchestration.PublishReconnectWake(r.Context(), *machineID, "reconnect.requested", res.ID, res.Step, res.Tool)
	}
	expStr := res.ExpiresAt.Format(time.RFC3339Nano)
	WriteJSON(w, http.StatusOK, reconnectStartedJSON{
		ID:           res.ID,
		Tool:         res.Tool,
		Step:         res.Step,
		URL:          nil,
		UserCode:     nil,
		AwaitingCode: false,
		Message:      nil,
		ExpiresAt:    expStr,
		ExpiresOn:    expStr,
	})
}

func (rt *Router) handleUIGetReconnect(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	streamID := strings.TrimSpace(r.PathValue("stream_id"))
	if !rt.ensureUIService(w, r) {
		return
	}
	view, err := rt.deps.UI.GetReconnect(r.Context(), actor, streamID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, reconnectViewJSON{
		ID:           view.ID,
		Tool:         view.Tool,
		Step:         view.Step,
		URL:          view.URL,
		UserCode:     view.UserCode,
		AwaitingCode: view.AwaitingCode,
		Message:      view.Message,
		ExpiresAt:    view.ExpiresAt.UTC().Format(time.RFC3339Nano),
	})
}

func (rt *Router) handleUIPasteReconnectCode(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	streamID := strings.TrimSpace(r.PathValue("stream_id"))
	var body struct {
		Code string `json:"code"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	if err := rt.deps.UI.EnsureReconnectTable(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.Orchestration == nil {
		WriteError(w, r, rt.deps.Logger, errors.New("orchestration service is unavailable"))
		return
	}
	updated, err := rt.deps.Orchestration.PasteReconnectCode(r.Context(), actor, streamID, body.Code)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, reconnectPasteJSON{
		ID:           updated.ID,
		Tool:         updated.Tool,
		Step:         updated.Step,
		URL:          nullableString(updated.URL),
		UserCode:     nullableString(updated.UserCode),
		AwaitingCode: updated.AwaitingCode,
		Message:      nullableString(updated.Message),
	})
}

func (rt *Router) handleUICancelReconnect(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	streamID := strings.TrimSpace(r.PathValue("stream_id"))
	if !rt.ensureUIService(w, r) {
		return
	}
	if err := rt.deps.UI.EnsureReconnectTable(r.Context()); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.Orchestration == nil {
		WriteError(w, r, rt.deps.Logger, errors.New("orchestration service is unavailable"))
		return
	}
	updated, err := rt.deps.Orchestration.CancelReconnectStream(r.Context(), actor, streamID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, reconnectCancelJSON{
		ID:           updated.ID,
		Tool:         updated.Tool,
		Step:         updated.Step,
		AwaitingCode: updated.AwaitingCode,
		Message:      nullableString(updated.Message),
	})
}

func (rt *Router) handleUIRequestCompact(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	sessionID, err := strconv.ParseInt(r.PathValue("session_id"), 10, 64)
	if err != nil || sessionID <= 0 {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(apiv3.CodeInvalidField, "Invalid session_id.", "Pass a numeric session ID."))
		return
	}
	var body struct {
		ThreadID *int64 `json:"thread_id"`
		Reason   string `json:"reason"`
	}
	if r.Body != nil {
		_ = DecodeJSON(w, r, &body, defaultMaxJSONBytes)
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	res, err := rt.deps.UI.RequestSessionCompact(r.Context(), actor, sessionID, body.ThreadID, body.Reason)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	status := http.StatusOK
	if res.Created {
		status = http.StatusCreated
	}
	WriteJSON(w, status, compactRequestJSON{
		ID:          res.ID,
		Type:        res.Type,
		State:       res.State,
		SessionID:   res.SessionID,
		Lane:        res.Lane,
		Reason:      res.Reason,
		HumanLine:   res.HumanLine,
		Percentage:  res.Percentage,
		RequestedAt: res.RequestedAt.Format(time.RFC3339Nano),
		FinishedAt:  nil,
		Result:      nil,
	})
}
