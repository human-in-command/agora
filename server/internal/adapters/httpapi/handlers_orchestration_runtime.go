package httpapi

import (
	"net/http"
	"strings"
	"time"

	"agora/server/internal/app"
)

func (rt *Router) handleConnectorReconnect(w http.ResponseWriter, r *http.Request) {
	actor, ok := rt.requireConnectorMachine(w, r)
	if !ok {
		return
	}
	waitDur, err := parseWaitSeconds(r.URL.Query().Get("wait"), 0)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if waitDur > 25*time.Second {
		waitDur = 25 * time.Second
	}
	_ = DisableWriteDeadline(w)

	known := strings.TrimSpace(r.URL.Query().Get("known"))
	flow, err := rt.deps.Orchestration.WaitConnectorReconnect(r.Context(), actor, known, waitDur)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if flow == nil {
		WriteJSON(w, http.StatusOK, reconnectFlowResponseJSON{Flow: nil})
		return
	}
	stream := reconnectStreamToJSON(*flow)
	WriteJSON(w, http.StatusOK, reconnectFlowResponseJSON{Flow: &stream})
}

type reconnectStepResponseJSON struct {
	OK   bool                `json:"ok"`
	Flow reconnectStreamJSON `json:"flow"`
}

func (rt *Router) handleConnectorReconnectStep(w http.ResponseWriter, r *http.Request) {
	actor, ok := rt.requireConnectorMachine(w, r)
	if !ok {
		return
	}
	streamID := strings.TrimSpace(r.PathValue("id"))
	var body struct {
		Step         string `json:"step"`
		URL          string `json:"url"`
		UserCode     string `json:"user_code"`
		AwaitingCode *bool  `json:"awaiting_code"`
		Message      string `json:"message"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	updated, err := rt.deps.Orchestration.ReportConnectorReconnectStep(r.Context(), actor, streamID, app.ReconnectStepInput{
		Step:         body.Step,
		URL:          body.URL,
		UserCode:     body.UserCode,
		AwaitingCode: body.AwaitingCode,
		Message:      body.Message,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, reconnectStepResponseJSON{
		OK:   true,
		Flow: reconnectStreamToJSON(updated),
	})
}

type connectorAckEntryJSON struct {
	SessionID int64   `json:"session_id"`
	Taken     bool    `json:"taken"`
	Cursor    *string `json:"cursor,omitempty"`
	Code      *string `json:"code,omitempty"`
	Cause     *string `json:"cause,omitempty"`
}

type connectorAcksResponseJSON struct {
	Acks []connectorAckEntryJSON `json:"acks"`
}

func (rt *Router) handleConnectorAcks(w http.ResponseWriter, r *http.Request) {
	actor, ok := rt.requireConnectorMachine(w, r)
	if !ok {
		return
	}
	var body struct {
		Acks []struct {
			SessionID int64  `json:"session_id"`
			UpTo      string `json:"up_to"`
		} `json:"acks"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	in := make([]app.ConnectorAckInput, 0, len(body.Acks))
	for _, a := range body.Acks {
		in = append(in, app.ConnectorAckInput{
			SessionID: a.SessionID,
			UpTo:      a.UpTo,
		})
	}
	results, err := rt.deps.Orchestration.AckConnectorDelivery(r.Context(), actor, in)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	ack := make([]connectorAckEntryJSON, 0, len(results))
	for _, res := range results {
		entry := connectorAckEntryJSON{
			SessionID: res.SessionID,
			Taken:     res.Taken,
		}
		if res.Taken {
			cursor := res.Cursor
			entry.Cursor = &cursor
		} else {
			code := res.Code
			entry.Code = &code
			cause := res.Cause
			entry.Cause = &cause
		}
		ack = append(ack, entry)
	}
	WriteJSON(w, http.StatusOK, connectorAcksResponseJSON{Acks: ack})
}

type claimDeliveryResponseJSON struct {
	OK        bool   `json:"ok"`
	SessionID int64  `json:"session_id"`
	Deliverer string `json:"deliverer"`
	ClaimedAt string `json:"claimed_at"`
}

func (rt *Router) handleConnectorClaimDelivery(w http.ResponseWriter, r *http.Request) {
	actor, ok := rt.requireConnectorMachine(w, r)
	if !ok {
		return
	}
	sessionID, err := parsePositiveID(r.PathValue("session_id"), "session_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Deliverer string `json:"deliverer"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	claimed, err := rt.deps.Orchestration.ClaimSessionDelivery(r.Context(), actor, sessionID, body.Deliverer)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, claimDeliveryResponseJSON{
		OK:        true,
		SessionID: claimed.SessionID,
		Deliverer: claimed.Deliverer,
		ClaimedAt: claimed.ClaimedAt.UTC().Format(time.RFC3339Nano),
	})
}

func (rt *Router) handleConnectorReleaseDelivery(w http.ResponseWriter, r *http.Request) {
	actor, ok := rt.requireConnectorMachine(w, r)
	if !ok {
		return
	}
	sessionID, err := parsePositiveID(r.PathValue("session_id"), "session_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.deps.Orchestration.ReleaseSessionDelivery(r.Context(), actor, sessionID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type pendingLineResponseJSON struct {
	LineID int64 `json:"line_id"`
}

func (rt *Router) handleConnectorPending(w http.ResponseWriter, r *http.Request) {
	actor, ok := rt.requireConnectorMachine(w, r)
	if !ok {
		return
	}
	sessionID, err := parsePositiveID(r.PathValue("session_id"), "session_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		MessageIDs []int64 `json:"message_ids"`
		Since      string  `json:"since"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	sincePtr, err := parseOptionalTimestamp(body.Since, "since")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var since time.Time
	if sincePtr != nil {
		since = *sincePtr
	}
	lineID, err := rt.deps.Orchestration.AnnounceTurnWait(r.Context(), actor, sessionID, body.MessageIDs, since)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, pendingLineResponseJSON{LineID: lineID})
}

type pendingDeliveredResponseJSON struct {
	OK     bool `json:"ok"`
	Placed bool `json:"placed"`
}

func (rt *Router) handleConnectorPendingDelivered(w http.ResponseWriter, r *http.Request) {
	actor, ok := rt.requireConnectorMachine(w, r)
	if !ok {
		return
	}
	sessionID, err := parsePositiveID(r.PathValue("session_id"), "session_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	lineID, err := parsePositiveID(r.PathValue("line_id"), "line_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	placed, err := rt.deps.Orchestration.MarkTurnWaitDelivered(r.Context(), actor, sessionID, lineID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, pendingDeliveredResponseJSON{OK: true, Placed: placed})
}

type servedWelcomeResponseJSON struct {
	SessionID     int64  `json:"session_id"`
	Tool          string `json:"tool"`
	Source        string `json:"source"`
	Characters    int    `json:"characters"`
	Bytes         int    `json:"bytes"`
	MaxCharacters int    `json:"max_characters"`
	MaxBytes      int    `json:"max_bytes"`
	Short         bool   `json:"short"`
	ServedAt      string `json:"served_at"`
}

func (rt *Router) handlePutServedWelcome(w http.ResponseWriter, r *http.Request) {
	actor, ok := rt.requireConnectorMachine(w, r)
	if !ok {
		return
	}
	sessionID, err := parsePositiveID(r.PathValue("session_id"), "session_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Tool          string `json:"tool"`
		Source        string `json:"source"`
		Body          string `json:"body"`
		Characters    int    `json:"characters"`
		Bytes         int    `json:"bytes"`
		MaxCharacters int    `json:"max_characters"`
		MaxBytes      int    `json:"max_bytes"`
		Short         bool   `json:"short"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	saved, err := rt.deps.Orchestration.SaveServedWelcome(r.Context(), actor, sessionID, app.ServedWelcomeInput{
		Tool:          body.Tool,
		Source:        body.Source,
		Body:          body.Body,
		Characters:    body.Characters,
		Bytes:         body.Bytes,
		MaxCharacters: body.MaxCharacters,
		MaxBytes:      body.MaxBytes,
		Short:         body.Short,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, servedWelcomeResponseJSON{
		SessionID:     saved.SessionID,
		Tool:          saved.Tool,
		Source:        saved.Source,
		Characters:    saved.Characters,
		Bytes:         saved.Bytes,
		MaxCharacters: saved.MaxCharacters,
		MaxBytes:      saved.MaxBytes,
		Short:         saved.IsShort,
		ServedAt:      saved.ServedAt.UTC().Format(time.RFC3339Nano),
	})
}

type connectorChoicesResponseJSON struct {
	OK           bool              `json:"ok"`
	Version      string            `json:"version"`
	Tools        map[string]string `json:"tools"`
	Roots        map[string]string `json:"roots"`
	ToolAccounts map[string]string `json:"tool_accounts"`
	Repositories map[string]string `json:"repositories"`
	TrustedRoots map[string]string `json:"trusted_roots"`
}

func (rt *Router) handleConnectorChoices(w http.ResponseWriter, r *http.Request) {
	actor, ok := rt.requireConnectorMachine(w, r)
	if !ok {
		return
	}
	var body struct {
		Tools        map[string]string `json:"tools"`
		Roots        map[string]string `json:"roots"`
		ToolAccounts map[string]string `json:"tool_accounts"`
		Repositories map[string]string `json:"repositories"`
		TrustedRoots map[string]string `json:"trusted_roots"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	cfg, err := rt.deps.Orchestration.PutConnectorChoices(r.Context(), actor, app.ConnectorChoicesInput{
		Tools:        body.Tools,
		Roots:        body.Roots,
		ToolAccounts: body.ToolAccounts,
		Repositories: body.Repositories,
		TrustedRoots: body.TrustedRoots,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, connectorChoicesResponseJSON{
		OK:           true,
		Version:      cfg.Version,
		Tools:        cfg.Tools,
		Roots:        cfg.Roots,
		ToolAccounts: cfg.ToolAccounts,
		Repositories: cfg.Repositories,
		TrustedRoots: cfg.TrustedRoots,
	})
}

type toolConnectionSavedJSON struct {
	Tool      string `json:"tool"`
	State     string `json:"state"`
	Since     any    `json:"since"`
	ExpiresOn any    `json:"expires_on"`
	Reconnect bool   `json:"reconnect"`
	Reason    any    `json:"reason"`
	Source    any    `json:"source"`
	Pending   *int   `json:"pending"`
	UpdatedAt string `json:"updated_at"`
}

type putToolConnectionsResponseJSON struct {
	OK              bool                      `json:"ok"`
	ToolConnections []toolConnectionSavedJSON `json:"tool_connections"`
}

func (rt *Router) handleConnectorToolConnections(w http.ResponseWriter, r *http.Request) {
	actor, ok := rt.requireConnectorMachine(w, r)
	if !ok {
		return
	}
	var body struct {
		ToolConnections []struct {
			Tool      string `json:"tool"`
			State     string `json:"state"`
			Since     string `json:"since"`
			ExpiresOn string `json:"expires_on"`
			Reconnect bool   `json:"reconnect"`
			Reason    string `json:"reason"`
			Source    string `json:"source"`
			Pending   *int   `json:"pending"`
		} `json:"tool_connections"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]app.ConnectorToolConnectionInput, 0, len(body.ToolConnections))
	for _, tc := range body.ToolConnections {
		since, err := parseOptionalTimestamp(tc.Since, "since")
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		expiresOn, err := parseOptionalTimestamp(tc.ExpiresOn, "expires_on")
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		items = append(items, app.ConnectorToolConnectionInput{
			Tool:      tc.Tool,
			State:     tc.State,
			Since:     since,
			ExpiresOn: expiresOn,
			Reconnect: tc.Reconnect,
			Reason:    tc.Reason,
			Source:    tc.Source,
			Pending:   tc.Pending,
		})
	}
	saved, err := rt.deps.Orchestration.PutConnectorToolConnections(r.Context(), actor, items)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	out := make([]toolConnectionSavedJSON, 0, len(saved))
	for _, tc := range saved {
		out = append(out, toolConnectionSavedJSON{
			Tool:      tc.Tool,
			State:     tc.State,
			Since:     nullableTime(tc.Since),
			ExpiresOn: nullableTime(tc.ExpiresOn),
			Reconnect: tc.Reconnect,
			Reason:    nullableString(tc.Reason),
			Source:    nullableString(tc.Source),
			Pending:   tc.Pending,
			UpdatedAt: tc.UpdatedAt.UTC().Format(time.RFC3339Nano),
		})
	}
	WriteJSON(w, http.StatusOK, putToolConnectionsResponseJSON{OK: true, ToolConnections: out})
}
