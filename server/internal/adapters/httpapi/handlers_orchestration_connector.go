package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"agora/server/internal/app"
)

type connectorChoicesNestedJSON struct {
	Tools        map[string]string `json:"tools"`
	Roots        map[string]string `json:"roots"`
	ToolAccounts map[string]string `json:"tool_accounts"`
	Repositories map[string]string `json:"repositories"`
	TrustedRoots map[string]string `json:"trusted_roots"`
}

type connectorConfigResponseJSON struct {
	Machine        string                     `json:"machine"`
	Account        string                     `json:"account"`
	Version        string                     `json:"version"`
	Tools          map[string]string          `json:"tools"`
	Roots          map[string]string          `json:"roots"`
	ToolAccounts   map[string]string          `json:"tool_accounts"`
	Repositories   map[string]string          `json:"repositories"`
	TrustedRoots   map[string]string          `json:"trusted_roots"`
	Choices        connectorChoicesNestedJSON `json:"choices"`
	Folders        []string                   `json:"folders"`
	Installations  []installationJSON         `json:"installations"`
	PublicationKey string                     `json:"publication_key"`
	ServedVersion  string                     `json:"served_version"`
	Confirmed      bool                       `json:"confirmed"`
}

func (rt *Router) handleConnectorConfig(w http.ResponseWriter, r *http.Request) {
	actor, ok := rt.requireConnectorMachine(w, r)
	if !ok {
		return
	}
	cfg, err := rt.deps.Orchestration.GetConnectorConfig(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	insts := make([]installationJSON, 0, len(cfg.Installations))
	for _, inst := range cfg.Installations {
		insts = append(insts, installationToJSON(inst))
	}
	WriteJSON(w, http.StatusOK, connectorConfigResponseJSON{
		Machine:      cfg.Machine,
		Account:      cfg.Account,
		Version:      cfg.Version,
		Tools:        cfg.Tools,
		Roots:        cfg.Roots,
		ToolAccounts: cfg.ToolAccounts,
		Repositories: cfg.Repositories,
		TrustedRoots: cfg.TrustedRoots,
		Choices: connectorChoicesNestedJSON{
			Tools:        cfg.Tools,
			Roots:        cfg.Roots,
			ToolAccounts: cfg.ToolAccounts,
			Repositories: cfg.Repositories,
			TrustedRoots: cfg.TrustedRoots,
		},
		Folders:        cfg.Folders,
		Installations:  insts,
		PublicationKey: rt.publishedPublicKey(),
		ServedVersion:  rt.servedVersionForMachine(actor.MachineName),
		Confirmed:      true,
	})
}

type connectorFoldersResponseJSON struct {
	Machine string   `json:"machine"`
	Folders []string `json:"folders"`
}

func (rt *Router) handleConnectorFolders(w http.ResponseWriter, r *http.Request) {
	actor, ok := rt.requireConnectorMachine(w, r)
	if !ok {
		return
	}
	folders, err := rt.deps.Orchestration.GetConnectorFolders(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, connectorFoldersResponseJSON{
		Machine: actor.MachineName,
		Folders: folders,
	})
}

type sessionMetricAckEntryJSON struct {
	SessionID            int64    `json:"session_id"`
	Taken                bool     `json:"taken"`
	Code                 *string  `json:"code,omitempty"`
	Reason               *string  `json:"reason,omitempty"`
	AutoHandoffTriggered *bool    `json:"auto_handoff_triggered,omitempty"`
	ObservedCompactions  *[]int64 `json:"observed_compactions,omitempty"`
}

type sessionsMetricsResponseJSON struct {
	Sessions []sessionMetricAckEntryJSON `json:"sessions"`
}

type connectorSessionMetricRequest struct {
	SessionID    int64             `json:"session_id"`
	Tool         string            `json:"tool"`
	Version      string            `json:"version"`
	Present      json.RawMessage   `json:"present"`
	Missing      json.RawMessage   `json:"missing"`
	MissingKinds map[string]string `json:"missing_kinds"`
	Metrics      struct {
		Model       string `json:"model"`
		Reasoning   string `json:"reasoning"`
		ContextUsed *int   `json:"context_used"`
		ContextMax  *int   `json:"context_max"`
		InTurn      *bool  `json:"in_turn"`
		Nature      string `json:"nature"`
		State       string `json:"state"`
		Reason      string `json:"reason"`
		MeasuredFor string `json:"measured_for"`
	} `json:"metrics"`
}

type connectorSessionsMetricsRequest struct {
	Sessions []connectorSessionMetricRequest `json:"sessions"`
}

func (rt *Router) decodeRawObjectField(w http.ResponseWriter, r *http.Request, raw json.RawMessage, dst any) bool {
	if len(raw) == 0 {
		return true
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		WriteError(w, r, rt.deps.Logger, invalidRawJSONBodyError(err))
		return false
	}
	return true
}

func (rt *Router) connectorSessionMetricItems(w http.ResponseWriter, r *http.Request, sessions []connectorSessionMetricRequest) ([]app.ConnectorSessionMetricInput, bool) {
	items := make([]app.ConnectorSessionMetricInput, 0, len(sessions))
	for _, s := range sessions {
		item := app.ConnectorSessionMetricInput{
			SessionID:    s.SessionID,
			Tool:         s.Tool,
			Version:      s.Version,
			MissingKinds: s.MissingKinds,
			Model:        s.Metrics.Model,
			Reasoning:    s.Metrics.Reasoning,
			ContextUsed:  s.Metrics.ContextUsed,
			ContextMax:   s.Metrics.ContextMax,
			InTurn:       s.Metrics.InTurn,
			Nature:       s.Metrics.Nature,
			MetricState:  s.Metrics.State,
			MetricReason: s.Metrics.Reason,
		}
		if !rt.decodeRawObjectField(w, r, s.Present, &item.Present) {
			return nil, false
		}
		if !rt.decodeRawObjectField(w, r, s.Missing, &item.Missing) {
			return nil, false
		}
		measuredFor, err := parseOptionalTimestamp(s.Metrics.MeasuredFor, "measured_for")
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return nil, false
		}
		item.MeasuredFor = measuredFor
		items = append(items, item)
	}
	return items, true
}

func (rt *Router) finishIdleTakenSessions(ctx context.Context, acks []app.ConnectorSessionAck, idleSessionIDs map[int64]bool, eventName string) {
	takenIDs := make([]int64, 0, len(acks))
	for _, a := range acks {
		if a.Taken {
			takenIDs = append(takenIDs, a.SessionID)
			if idleSessionIDs[a.SessionID] {
				_, _ = rt.deps.Orchestration.FinishHandoffIfIdle(ctx, a.SessionID)
				_, _ = rt.deps.Orchestration.MaybeSendHandoffNoteReminder(ctx, a.SessionID)
			}
		}
	}
	if len(takenIDs) > 0 {
		rt.publishSessionTeamUIEventAsync(ctx, takenIDs, eventName)
	}
}

func sessionMetricAckEntries(acks []app.ConnectorSessionAck) []sessionMetricAckEntryJSON {
	out := make([]sessionMetricAckEntryJSON, 0, len(acks))
	for _, a := range acks {
		entry := sessionMetricAckEntryJSON{
			SessionID: a.SessionID,
			Taken:     a.Taken,
		}
		if !a.Taken {
			code := a.Code
			entry.Code = &code
			reason := a.Reason
			entry.Reason = &reason
		}
		if a.AutoHandoffTriggered {
			triggered := true
			entry.AutoHandoffTriggered = &triggered
		}
		if a.Taken {
			obs := a.ObservedCompactions
			if obs == nil {
				obs = []int64{}
			}
			entry.ObservedCompactions = &obs
		}
		out = append(out, entry)
	}
	return out
}

func (rt *Router) handleConnectorSessionsMetrics(w http.ResponseWriter, r *http.Request) {
	ctx, timer := newStageTimer(r.Context())
	r = r.WithContext(ctx)
	actor, ok := rt.requireConnectorMachine(w, r)
	if !ok {
		return
	}
	batchSize := 0
	defer func() {
		timer.logBatchIfSlow(rt.deps.Logger, "PUT /api/v3/connector/sessions/metrics", actor.MachineID, batchSize)
	}()
	var body connectorSessionsMetricsRequest
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	batchSize = len(body.Sessions)
	timer.mark("decode")
	items, ok := rt.connectorSessionMetricItems(w, r, body.Sessions)
	if !ok {
		return
	}
	acks, err := rt.deps.Orchestration.PutConnectorSessionMetrics(r.Context(), actor, items)
	timer.mark("persist")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	idleSessionIDs := make(map[int64]bool, len(items))
	for _, it := range items {
		if it.InTurn != nil && !*it.InTurn {
			idleSessionIDs[it.SessionID] = true
		}
	}
	rt.finishIdleTakenSessions(r.Context(), acks, idleSessionIDs, "session.metrics")
	WriteJSON(w, http.StatusOK, sessionsMetricsResponseJSON{Sessions: sessionMetricAckEntries(acks)})
}

type activityAckEntryJSON struct {
	SessionID int64   `json:"session_id"`
	Taken     bool    `json:"taken"`
	Code      *string `json:"code,omitempty"`
	Reason    *string `json:"reason,omitempty"`
}

type connectorActivityResponseJSON struct {
	Sessions []activityAckEntryJSON `json:"sessions"`
}

type connectorActivityPermissionRequest struct {
	Tool        string `json:"tool"`
	ToolLegacy  string `json:"outil"`
	Description string `json:"description"`
}

type connectorActivityStateRequest struct {
	State  string `json:"state"`
	Detail string `json:"detail"`
	Since  string `json:"since"`
	// Permission names the tool a blocked session waits on. The
	// English keys are canonical; the legacy `outil` key is accepted.
	Permission *connectorActivityPermissionRequest `json:"permission"`
}

type connectorActivityTokensRequest struct {
	Input      *int64 `json:"input"`
	Output     *int64 `json:"output"`
	CacheRead  *int64 `json:"cache_read"`
	CacheWrite *int64 `json:"cache_write"`
	Requests   *int   `json:"requests"`
}

type connectorActivitySessionRequest struct {
	SessionID int64                           `json:"session_id"`
	Activity  *connectorActivityStateRequest  `json:"activity"`
	Tokens    *connectorActivityTokensRequest `json:"tokens"`
}

type connectorActivityRequest struct {
	Sessions []connectorActivitySessionRequest `json:"sessions"`
}

func connectorActivitySince(raw string) *time.Time {
	rawSince := strings.TrimSpace(raw)
	if rawSince == "" {
		return nil
	}
	if parsed, err := time.Parse(time.RFC3339Nano, rawSince); err == nil {
		ts := parsed.UTC()
		return &ts
	}
	if parsed, err := time.Parse(time.RFC3339, rawSince); err == nil {
		ts := parsed.UTC()
		return &ts
	}
	return nil
}

func connectorActivityItems(sessions []connectorActivitySessionRequest) []app.ConnectorActivityInput {
	items := make([]app.ConnectorActivityInput, 0, len(sessions))
	for _, s := range sessions {
		it := app.ConnectorActivityInput{SessionID: s.SessionID}
		if s.Activity != nil {
			it.State = s.Activity.State
			it.Detail = s.Activity.Detail
			if p := s.Activity.Permission; p != nil {
				tool := p.Tool
				if strings.TrimSpace(tool) == "" {
					tool = p.ToolLegacy
				}
				it.Permission = &app.ConnectorActivityPermission{Tool: tool, Description: p.Description}
			}
			it.Since = connectorActivitySince(s.Activity.Since)
		}
		if s.Tokens != nil {
			it.InputTokens = s.Tokens.Input
			it.OutputTokens = s.Tokens.Output
			it.CacheReadTokens = s.Tokens.CacheRead
			it.CacheWriteTokens = s.Tokens.CacheWrite
			it.Requests = s.Tokens.Requests
		}
		items = append(items, it)
	}
	return items
}

func activityAckEntries(acks []app.ConnectorSessionAck) []activityAckEntryJSON {
	out := make([]activityAckEntryJSON, 0, len(acks))
	for _, a := range acks {
		entry := activityAckEntryJSON{
			SessionID: a.SessionID,
			Taken:     a.Taken,
		}
		if !a.Taken {
			code := a.Code
			entry.Code = &code
			reason := a.Reason
			entry.Reason = &reason
		}
		out = append(out, entry)
	}
	return out
}

func (rt *Router) handleConnectorActivity(w http.ResponseWriter, r *http.Request) {
	ctx, timer := newStageTimer(r.Context())
	r = r.WithContext(ctx)
	actor, ok := rt.requireConnectorMachine(w, r)
	if !ok {
		return
	}
	batchSize := 0
	defer func() {
		timer.logBatchIfSlow(rt.deps.Logger, "PUT /api/v3/connector/activity", actor.MachineID, batchSize)
	}()
	var body connectorActivityRequest
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	batchSize = len(body.Sessions)
	timer.mark("decode")
	items := connectorActivityItems(body.Sessions)
	acks, err := rt.deps.Orchestration.PutConnectorActivity(r.Context(), actor, items)
	timer.mark("persist")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	idleSessionIDs := make(map[int64]bool, len(items))
	for _, it := range items {
		if strings.EqualFold(strings.TrimSpace(it.State), "idle") {
			idleSessionIDs[it.SessionID] = true
		}
	}
	rt.finishIdleTakenSessions(r.Context(), acks, idleSessionIDs, "session.activity")
	WriteJSON(w, http.StatusOK, connectorActivityResponseJSON{Sessions: activityAckEntries(acks)})
}
