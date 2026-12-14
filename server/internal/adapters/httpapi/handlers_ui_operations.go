package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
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
	items := make([]map[string]any, 0)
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
			items = append(items, buildUIPermissionCard(uiPermissionRowFromPort(row)))
		}
		inThread = threadSessions
	}
	// Priority per session: open request > wait card > raw activity.
	now := rt.deps.Clock.Now().UTC()
	var waitCards, activityCards []map[string]any
	for _, c := range rt.loadOpenPermissionWaitCards(r.Context(), actor.UserID) {
		waitCards = append(waitCards, buildPermissionWaitCard(c, "action"))
	}
	for _, c := range rt.loadThreadActivityPermissionWaits(r.Context(), actor.UserID, threadID, now) {
		activityCards = append(activityCards, buildPermissionWaitCard(c, "activity"))
	}
	items = mergeThreadPermissionWaits(items, waitCards, activityCards, inThread)
	WriteJSON(w, http.StatusOK, map[string]any{
		"thread_id": threadID,
		"items":     items,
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
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":            res.ID,
		"tool":          res.Tool,
		"step":          res.Step,
		"url":           nil,
		"user_code":     nil,
		"awaiting_code": false,
		"message":       nil,
		"expires_at":    expStr,
		"expires_on":    expStr,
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
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":            view.ID,
		"tool":          view.Tool,
		"step":          view.Step,
		"url":           view.URL,
		"user_code":     view.UserCode,
		"awaiting_code": view.AwaitingCode,
		"message":       view.Message,
		"expires_at":    view.ExpiresAt.UTC().Format(time.RFC3339Nano),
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
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":            updated.ID,
		"tool":          updated.Tool,
		"step":          updated.Step,
		"url":           nullableString(updated.URL),
		"user_code":     nullableString(updated.UserCode),
		"awaiting_code": updated.AwaitingCode,
		"message":       nullableString(updated.Message),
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
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":            updated.ID,
		"tool":          updated.Tool,
		"step":          updated.Step,
		"awaiting_code": updated.AwaitingCode,
		"message":       nullableString(updated.Message),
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
	WriteJSON(w, status, map[string]any{
		"id":           res.ID,
		"type":         res.Type,
		"state":        res.State,
		"session_id":   res.SessionID,
		"lane":         res.Lane,
		"reason":       res.Reason,
		"human_line":   res.HumanLine,
		"percentage":   res.Percentage,
		"requested_at": res.RequestedAt.Format(time.RFC3339Nano),
		"finished_at":  nil,
		"result":       nil,
	})
}
