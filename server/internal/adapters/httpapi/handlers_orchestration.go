package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

func (rt *Router) registerOrchestrationRoutes() {
	if rt.deps.Orchestration == nil {
		return
	}

	// Session launches (existing thread and new thread).
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/sessions", rt.handleLaunchThreadSession)
	rt.mux.HandleFunc("POST /api/v3/ui/threads/{thread_id}/sessions", rt.handleLaunchThreadSession)
	rt.mux.HandleFunc("POST /api/v3/threads/{thread_id}/launch", rt.handleLaunchThreadSession)
	rt.mux.HandleFunc("POST /api/v3/sessions/launch", rt.handleLaunchNewThreadSession)
	rt.mux.HandleFunc("POST /api/v3/ui/sessions/launch", rt.handleLaunchNewThreadSession)
	rt.mux.HandleFunc("POST /api/v3/sessions/spawn", rt.handleLaunchNewThreadSession)
	rt.mux.HandleFunc("POST /api/v3/ui/sessions/spawn", rt.handleLaunchNewThreadSession)

	// Event-driven connector action delivery, wait loop, config, and results.
	rt.mux.HandleFunc("GET /api/v3/connector/config", rt.handleConnectorConfig)
	rt.mux.HandleFunc("GET /api/v3/connector/folders", rt.handleConnectorFolders)
	rt.mux.HandleFunc("GET /api/v3/connector/actions", rt.handleConnectorActions)
	rt.mux.HandleFunc("POST /api/v3/connector/wait", rt.handleConnectorWait)
	rt.mux.HandleFunc("POST /api/v3/connector/actions/{action_id}/result", rt.handleConnectorActionResult)
	rt.mux.HandleFunc("PUT /api/v3/connector/sessions/metrics", rt.handleConnectorSessionsMetrics)
	rt.mux.HandleFunc("PUT /api/v3/connector/activity", rt.handleConnectorActivity)
	rt.mux.HandleFunc("PUT /api/v3/connector/tool-accounts", rt.handleConnectorToolAccounts)
	rt.mux.HandleFunc("PUT /api/v3/connector/tool-connections", rt.handleConnectorToolConnections)
	rt.mux.HandleFunc("POST /api/v3/connector/rotation", rt.handleConnectorRotation)
	rt.mux.HandleFunc("PUT /api/v3/connector/permissions", rt.handleConnectorPutPermissions)
	rt.mux.HandleFunc("GET /api/v3/connector/permissions/{id}/answer", rt.handleConnectorPermissionAnswer)
	rt.mux.HandleFunc("DELETE /api/v3/connector/permissions/{id}", rt.handleConnectorDeletePermission)
	rt.mux.HandleFunc("GET /api/v3/connector/reconnect", rt.handleConnectorReconnect)
	rt.mux.HandleFunc("POST /api/v3/connector/reconnect/{id}", rt.handleConnectorReconnectStep)
	rt.mux.HandleFunc("POST /api/v3/connector/acks", rt.handleConnectorAcks)
	rt.mux.HandleFunc("POST /api/v3/connector/sessions/{session_id}/delivery", rt.handleConnectorClaimDelivery)
	rt.mux.HandleFunc("DELETE /api/v3/connector/sessions/{session_id}/delivery", rt.handleConnectorReleaseDelivery)
	rt.mux.HandleFunc("POST /api/v3/connector/sessions/{session_id}/pending", rt.handleConnectorPending)
	rt.mux.HandleFunc("POST /api/v3/connector/sessions/{session_id}/pending/{line_id}/delivered", rt.handleConnectorPendingDelivered)
	rt.mux.HandleFunc("GET /api/v3/connector/sessions/{session_id}/welcome", rt.handleSessionWelcome)
	rt.mux.HandleFunc("PUT /api/v3/connector/sessions/{session_id}/welcome", rt.handlePutServedWelcome)
	rt.mux.HandleFunc("PUT /api/v3/connector/choices", rt.handleConnectorChoices)
	rt.mux.HandleFunc("POST /api/v3/ui/permissions/{id}/answer", rt.handleDecidePermission)
	rt.mux.HandleFunc("POST /api/v3/ui/reconnect", rt.handleStartReconnect)

	// Session termination, effort, handoff-note, repository end-check, delivery, and action termination.
	rt.mux.HandleFunc("POST /api/v3/sessions/me/deliver", rt.handleDeliverTask)
	rt.mux.HandleFunc("POST /api/v3/sessions/{session_id}/terminate", rt.handleTerminateSession)
	rt.mux.HandleFunc("POST /api/v3/ui/sessions/{session_id}/terminate", rt.handleTerminateSession)
	rt.mux.HandleFunc("POST /api/v3/sessions/{session_id}/effort", rt.handleSetSessionEffort)
	rt.mux.HandleFunc("POST /api/v3/sessions/{session_id}/handoff-note", rt.handleDepositHandoffNote)
	rt.mux.HandleFunc("POST /api/v3/sessions/{session_id}/repository-end-check", rt.handleRepositoryEndCheck)
	rt.mux.HandleFunc("POST /api/v3/actions/{action_id}/terminate", rt.handleTerminateLaunchAction)

	// Session handoffs / relays.
	rt.mux.HandleFunc("POST /api/v3/sessions/{session_id}/handoff", rt.handleRequestHandoff)
	rt.mux.HandleFunc("POST /api/v3/sessions/{session_id}/handoffs", rt.handleRequestHandoff)
	rt.mux.HandleFunc("POST /api/v3/ui/sessions/{session_id}/handoffs", rt.handleRequestHandoff)
	rt.mux.HandleFunc("GET /api/v3/ui/handoffs", rt.handleListUIHandoffs)
	rt.mux.HandleFunc("GET /api/v3/ui/sessions/handoffs", rt.handleListUIHandoffs)
	rt.mux.HandleFunc("POST /api/v3/ui/handoffs/{handoff_id}/seen", rt.handleMarkHandoffSeen)

	// Connector installations, quotas, out-of-credit, and UI arbitration/accounts views.
	rt.mux.HandleFunc("PUT /api/v3/connector/installations", rt.handlePutConnectorInstallations)
	rt.mux.HandleFunc("PUT /api/v3/connector/quotas", rt.handlePutConnectorQuotas)
	rt.mux.HandleFunc("POST /api/v3/connector/out-of-credit", rt.handlePostConnectorOutOfCredit)
	rt.mux.HandleFunc("POST /api/v3/connector/turn-failures", rt.handlePostConnectorTurnFailure)
	rt.mux.HandleFunc("GET /api/v3/ui/model-selection", rt.handleGetUIModelSelection)
	rt.mux.HandleFunc("GET /api/v3/ui/model-selection/panel", rt.handleGetUILevelsPanel)
	rt.mux.HandleFunc("PUT /api/v3/ui/model-selection/levels", rt.handlePutUIModelSelectionLevels)
	rt.mux.HandleFunc("GET /api/v3/ui/tool-accounts", rt.handleListUIToolAccounts)
}

func (rt *Router) requireConnectorMachine(w http.ResponseWriter, r *http.Request) (domain.Actor, bool) {
	actor, _ := ActorFromContext(r.Context())
	if !actor.IsAuthenticated() || actor.MachineName == "" {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"A machine token is required for connector endpoints.",
			"Authenticate with X-Agora-Token.",
		))
		return domain.Actor{}, false
	}
	return actor, true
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
	insts := make([]map[string]any, 0, len(cfg.Installations))
	for _, inst := range cfg.Installations {
		insts = append(insts, installationToJSON(inst))
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"machine":       cfg.Machine,
		"account":       cfg.Account,
		"version":       cfg.Version,
		"tools":         cfg.Tools,
		"roots":         cfg.Roots,
		"tool_accounts": cfg.ToolAccounts,
		"repositories":  cfg.Repositories,
		"trusted_roots": cfg.TrustedRoots,
		"choices": map[string]any{
			"tools":         cfg.Tools,
			"roots":         cfg.Roots,
			"tool_accounts": cfg.ToolAccounts,
			"repositories":  cfg.Repositories,
			"trusted_roots": cfg.TrustedRoots,
		},
		"folders":         cfg.Folders,
		"installations":   insts,
		"publication_key": rt.publishedPublicKey(),
		"served_version":  rt.servedVersionForMachine(actor.MachineName),
		"confirmed":       true,
	})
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
	WriteJSON(w, http.StatusOK, map[string]any{
		"machine": actor.MachineName,
		"folders": folders,
	})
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
	var body struct {
		Sessions []struct {
			SessionID int64          `json:"session_id"`
			Tool      string         `json:"tool"`
			Version   string         `json:"version"`
			Present   map[string]any `json:"present"`
			Missing   map[string]any `json:"missing"`
			Metrics   struct {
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
		} `json:"sessions"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	batchSize = len(body.Sessions)
	timer.mark("decode")
	items := make([]app.ConnectorSessionMetricInput, 0, len(body.Sessions))
	for _, s := range body.Sessions {
		measuredFor, err := parseOptionalTimestamp(s.Metrics.MeasuredFor, "measured_for")
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		items = append(items, app.ConnectorSessionMetricInput{
			SessionID:    s.SessionID,
			Tool:         s.Tool,
			Version:      s.Version,
			Present:      s.Present,
			Missing:      s.Missing,
			Model:        s.Metrics.Model,
			Reasoning:    s.Metrics.Reasoning,
			ContextUsed:  s.Metrics.ContextUsed,
			ContextMax:   s.Metrics.ContextMax,
			InTurn:       s.Metrics.InTurn,
			Nature:       s.Metrics.Nature,
			MetricState:  s.Metrics.State,
			MetricReason: s.Metrics.Reason,
			MeasuredFor:  measuredFor,
		})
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
	takenIDs := make([]int64, 0, len(acks))
	for _, a := range acks {
		if a.Taken {
			takenIDs = append(takenIDs, a.SessionID)
			if idleSessionIDs[a.SessionID] {
				_, _ = rt.deps.Orchestration.FinishHandoffIfIdle(r.Context(), a.SessionID)
			}
		}
	}
	if len(takenIDs) > 0 {
		rt.publishSessionTeamUIEventAsync(r.Context(), takenIDs, "session.metrics")
	}
	out := make([]map[string]any, 0, len(acks))
	for _, a := range acks {
		entry := map[string]any{
			"session_id": a.SessionID,
			"taken":      a.Taken,
		}
		if !a.Taken {
			entry["code"] = a.Code
			entry["reason"] = a.Reason
		}
		if a.AutoHandoffTriggered {
			entry["auto_handoff_triggered"] = true
		}
		if a.Taken {
			obs := a.ObservedCompactions
			if obs == nil {
				obs = []int64{}
			}
			entry["observed_compactions"] = obs
		}
		out = append(out, entry)
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"sessions": out,
	})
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
	var body struct {
		Sessions []struct {
			SessionID int64 `json:"session_id"`
			Activity  *struct {
				State  string `json:"state"`
				Detail string `json:"detail"`
				Since  string `json:"since"`
				// Permission names the tool a blocked session waits on. The
				// English keys are canonical; the legacy `outil` key is accepted.
				Permission *struct {
					Tool        string `json:"tool"`
					ToolLegacy  string `json:"outil"`
					Description string `json:"description"`
				} `json:"permission"`
			} `json:"activity"`
			Tokens *struct {
				Input      *int64 `json:"input"`
				Output     *int64 `json:"output"`
				CacheRead  *int64 `json:"cache_read"`
				CacheWrite *int64 `json:"cache_write"`
				Requests   *int   `json:"requests"`
			} `json:"tokens"`
		} `json:"sessions"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	batchSize = len(body.Sessions)
	timer.mark("decode")
	items := make([]app.ConnectorActivityInput, 0, len(body.Sessions))
	for _, s := range body.Sessions {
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
			if rawSince := strings.TrimSpace(s.Activity.Since); rawSince != "" {
				if parsed, err := time.Parse(time.RFC3339Nano, rawSince); err == nil {
					ts := parsed.UTC()
					it.Since = &ts
				} else if parsed, err := time.Parse(time.RFC3339, rawSince); err == nil {
					ts := parsed.UTC()
					it.Since = &ts
				}
			}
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
	takenIDs := make([]int64, 0, len(acks))
	out := make([]map[string]any, 0, len(acks))
	for _, a := range acks {
		entry := map[string]any{
			"session_id": a.SessionID,
			"taken":      a.Taken,
		}
		if a.Taken {
			takenIDs = append(takenIDs, a.SessionID)
			if idleSessionIDs[a.SessionID] {
				_, _ = rt.deps.Orchestration.FinishHandoffIfIdle(r.Context(), a.SessionID)
			}
		} else {
			entry["code"] = a.Code
			entry["reason"] = a.Reason
		}
		out = append(out, entry)
	}
	if len(takenIDs) > 0 {
		rt.publishSessionTeamUIEventAsync(r.Context(), takenIDs, "session.activity")
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"sessions": out,
	})
}

func (rt *Router) handleConnectorToolAccounts(w http.ResponseWriter, r *http.Request) {
	actor, ok := rt.requireConnectorMachine(w, r)
	if !ok {
		return
	}
	var body struct {
		ToolAccounts []struct {
			Provider      string            `json:"provider"`
			ProviderLabel string            `json:"provider_label"`
			Label         string            `json:"label"`
			Type          string            `json:"type"`
			BillingTier   string            `json:"billing_tier"`
			Tools         []string          `json:"tools"`
			Identifier    string            `json:"identifier"`
			State         string            `json:"state"`
			Plan          string            `json:"plan"`
			Reliability   string            `json:"reliability"`
			Error         string            `json:"error"`
			ErrorCode     string            `json:"error_code"`
			Deferred      bool              `json:"deferred"`
			Request       bool              `json:"request"`
			Contract      any               `json:"contract"`
			Present       map[string]any    `json:"present"`
			Missing       map[string]any    `json:"missing"`
			MissingCodes  map[string]string `json:"missing_codes"`
			Quotas        []struct {
				Scope       string   `json:"scope"`
				Window      string   `json:"window"`
				WindowName  string   `json:"window_name"`
				Utilization *float64 `json:"utilization"`
				ResetsAt    string   `json:"resets_at"`
			} `json:"quotas"`
		} `json:"tool_accounts"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]app.ConnectorToolAccountInput, 0, len(body.ToolAccounts))
	for _, ta := range body.ToolAccounts {
		qs := make([]app.ConnectorToolAccountQuotaInput, 0, len(ta.Quotas))
		for _, q := range ta.Quotas {
			win := strings.TrimSpace(q.Window)
			if win == "" {
				win = strings.TrimSpace(q.WindowName)
			}
			resetsAt, err := parseOptionalTimestamp(q.ResetsAt, "resets_at")
			if err != nil {
				WriteError(w, r, rt.deps.Logger, err)
				return
			}
			qs = append(qs, app.ConnectorToolAccountQuotaInput{
				Scope: q.Scope, Window: win, Utilization: q.Utilization, ResetsAt: resetsAt,
			})
		}
		items = append(items, app.ConnectorToolAccountInput{
			Provider:      ta.Provider,
			ProviderLabel: ta.ProviderLabel,
			Label:         ta.Label,
			Type:          ta.Type,
			BillingTier:   ta.BillingTier,
			Tools:         ta.Tools,
			Identifier:    ta.Identifier,
			State:         ta.State,
			Plan:          ta.Plan,
			Reliability:   ta.Reliability,
			Error:         ta.Error,
			ErrorCode:     ta.ErrorCode,
			Deferred:      ta.Deferred,
			Request:       ta.Request,
			Contract:      ta.Contract,
			Present:       ta.Present,
			Missing:       ta.Missing,
			MissingCodes:  ta.MissingCodes,
			Quotas:        qs,
		})
	}
	saved, err := rt.deps.Orchestration.PutConnectorToolAccounts(r.Context(), actor, items)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	resp := make([]map[string]any, 0, len(saved))
	for _, s := range saved {
		qs := make([]map[string]any, 0, len(s.Quotas))
		for _, qw := range s.Quotas {
			qs = append(qs, quotaWindowToJSON(qw))
		}
		resp = append(resp, map[string]any{
			"id":           s.ID,
			"provider":     s.Provider,
			"label":        s.Label,
			"quotas":       qs,
			"next_read_at": nullableTime(s.NextReadAt),
			"error":        nullableString(s.Error),
		})
	}
	WriteJSON(w, http.StatusOK, map[string]any{"tool_accounts": resp})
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
	out := make([]map[string]any, 0, len(saved))
	for _, tc := range saved {
		out = append(out, map[string]any{
			"tool":       tc.Tool,
			"state":      tc.State,
			"since":      nullableTime(tc.Since),
			"expires_on": nullableTime(tc.ExpiresOn),
			"reconnect":  tc.Reconnect,
			"reason":     nullableString(tc.Reason),
			"source":     nullableString(tc.Source),
			"pending":    tc.Pending,
			"updated_at": tc.UpdatedAt.UTC().Format(time.RFC3339Nano),
		})
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"tool_connections": out,
	})
}

func (rt *Router) handleConnectorRotation(w http.ResponseWriter, r *http.Request) {
	actor, ok := rt.requireConnectorMachine(w, r)
	if !ok {
		return
	}
	var body struct {
		Force bool `json:"force"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	callerTokenHash := ""
	if rawTok := strings.TrimSpace(r.Header.Get("X-Agora-Token")); rawTok != "" {
		callerTokenHash = app.SHA256Hex(rawTok)
	}
	res, err := rt.deps.Orchestration.RotateMachineToken(r.Context(), actor, callerTokenHash, body.Force)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	payload := map[string]any{
		"renewed": res.Renewed,
		"next_at": res.NextAt.UTC().Format(time.RFC3339Nano),
	}
	if res.Renewed {
		payload["token"] = res.Token
	}
	WriteJSON(w, http.StatusOK, payload)
}

func (rt *Router) handleConnectorPutPermissions(w http.ResponseWriter, r *http.Request) {
	actor, ok := rt.requireConnectorMachine(w, r)
	if !ok {
		return
	}
	var body struct {
		SessionID      int64    `json:"session_id"`
		RequestID      string   `json:"request_id"`
		Type           string   `json:"type"`
		Tool           string   `json:"tool"`
		Input          any      `json:"input"`
		InputTruncated bool     `json:"input_truncated"`
		InputSHA256    string   `json:"input_sha256"`
		Options        []string `json:"options"`
		Since          string   `json:"since"`
		ExpiresOn      string   `json:"expires_on"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	since, err := parseOptionalTimestamp(body.Since, "since")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	expiresOn, err := parseOptionalTimestamp(body.ExpiresOn, "expires_on")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	saved, err := rt.deps.Orchestration.PutConnectorPermission(r.Context(), actor, app.ConnectorPermissionInput{
		SessionID:      body.SessionID,
		RequestID:      body.RequestID,
		Type:           body.Type,
		Tool:           body.Tool,
		Input:          body.Input,
		InputTruncated: body.InputTruncated,
		InputSHA256:    body.InputSHA256,
		Options:        body.Options,
		Since:          since,
		ExpiresOn:      expiresOn,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"id":         saved.ID,
		"request_id": saved.RequestID,
		"state":      saved.State,
	})
}

func (rt *Router) handleConnectorPermissionAnswer(w http.ResponseWriter, r *http.Request) {
	actor, ok := rt.requireConnectorMachine(w, r)
	if !ok {
		return
	}
	requestID := strings.TrimSpace(r.PathValue("id"))
	waitDur, err := parseWaitSeconds(r.URL.Query().Get("wait"), 25*time.Second)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	_ = DisableWriteDeadline(w)

	pr, err := rt.deps.Orchestration.WaitPermissionAnswer(r.Context(), actor, requestID, waitDur)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"request_id":   pr.RequestID,
		"state":        pr.State,
		"decision":     nullableString(pr.Decision),
		"reason":       nullableString(pr.Reason),
		"input_sha256": nullableString(pr.InputSHA256),
		"decided_at":   nullableTime(pr.DecidedAt),
	})
}

func (rt *Router) handleDecidePermission(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	requestRef := strings.TrimSpace(r.PathValue("id"))
	var body struct {
		Decision    string `json:"decision"`
		Reason      string `json:"reason"`
		InputSHA256 string `json:"input_sha256"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	updated, err := rt.deps.Orchestration.DecidePermission(r.Context(), actor, requestRef, body.Decision, body.Reason, body.InputSHA256)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":         updated.ID,
		"request_id": updated.RequestID,
		"state":      updated.State,
		"decision":   nullableString(updated.Decision),
		"reason":     nullableString(updated.Reason),
		"decided_at": nullableTime(updated.DecidedAt),
	})
}

func (rt *Router) handleConnectorDeletePermission(w http.ResponseWriter, r *http.Request) {
	actor, ok := rt.requireConnectorMachine(w, r)
	if !ok {
		return
	}
	requestID := strings.TrimSpace(r.PathValue("id"))
	reason := strings.TrimSpace(r.URL.Query().Get("reason"))
	if err := rt.deps.Orchestration.DeleteConnectorPermission(r.Context(), actor, requestID, reason); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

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
		WriteJSON(w, http.StatusOK, map[string]any{"flow": nil})
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"flow": reconnectStreamToJSON(*flow),
	})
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
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"flow": reconnectStreamToJSON(updated),
	})
}

func (rt *Router) handleStartReconnect(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		MachineID int64  `json:"machine_id"`
		Machine   string `json:"machine"`
		ID        string `json:"id"`
		Tool      string `json:"tool"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	machineID := body.MachineID
	if machineID <= 0 && strings.TrimSpace(body.Machine) != "" && rt.deps.DB != nil {
		_ = rt.deps.DB.QueryRow(r.Context(), `
			SELECT id FROM machines
			WHERE LOWER(name) = LOWER($1)
			  AND merged_into_machine_id IS NULL
			  AND retired_at IS NULL
			  AND owner_user_id = $2
			LIMIT 1
		`, strings.TrimSpace(body.Machine), actor.UserID).Scan(&machineID)
	}
	created, err := rt.deps.Orchestration.StartReconnectStream(r.Context(), actor, machineID, body.ID, body.Tool)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusCreated, map[string]any{
		"flow": reconnectStreamToJSON(created),
	})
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
	ack := make([]map[string]any, 0, len(results))
	for _, res := range results {
		entry := map[string]any{
			"session_id": res.SessionID,
			"taken":      res.Taken,
		}
		if res.Taken {
			entry["cursor"] = res.Cursor
		} else {
			entry["code"] = res.Code
			entry["cause"] = res.Cause
		}
		ack = append(ack, entry)
	}
	WriteJSON(w, http.StatusOK, map[string]any{"acks": ack})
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
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"session_id": claimed.SessionID,
		"deliverer":  claimed.Deliverer,
		"claimed_at": claimed.ClaimedAt.UTC().Format(time.RFC3339Nano),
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
	WriteJSON(w, http.StatusOK, map[string]any{"line_id": lineID})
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
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "placed": placed})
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
	WriteJSON(w, http.StatusOK, map[string]any{
		"session_id":     saved.SessionID,
		"tool":           saved.Tool,
		"source":         saved.Source,
		"characters":     saved.Characters,
		"bytes":          saved.Bytes,
		"max_characters": saved.MaxCharacters,
		"max_bytes":      saved.MaxBytes,
		"short":          saved.IsShort,
		"served_at":      saved.ServedAt.UTC().Format(time.RFC3339Nano),
	})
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
	WriteJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"version":       cfg.Version,
		"tools":         cfg.Tools,
		"roots":         cfg.Roots,
		"tool_accounts": cfg.ToolAccounts,
		"repositories":  cfg.Repositories,
		"trusted_roots": cfg.TrustedRoots,
	})
}

func (rt *Router) handleRepositoryEndCheck(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	sessionID, err := parsePositiveID(r.PathValue("session_id"), "session_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		MergedOnMain  bool   `json:"merged_on_main"`
		MainBranch    string `json:"main_branch"`
		CommitsCount  int    `json:"commits_count"`
		CommandAccess bool   `json:"command_access"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Orchestration.RepositoryEndCheck(r.Context(), actor, sessionID, app.RepositoryEndCheckInput{
		MergedOnMain:  body.MergedOnMain,
		MainBranch:    body.MainBranch,
		CommitsCount:  body.CommitsCount,
		CommandAccess: body.CommandAccess,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !res.Ask {
		WriteJSON(w, http.StatusOK, map[string]any{
			"ask":      false,
			"reason":   res.Reason,
			"question": nil,
		})
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"ask":             true,
		"question":        res.Question,
		"repository_id":   res.RepositoryID,
		"display_name":    res.DisplayName,
		"current_version": res.CurrentVersion,
		"describe":        res.Describe,
		"edit":            res.Edit,
		"verify":          res.Verify,
	})
}

func (rt *Router) handleSetSessionEffort(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	sessionID, err := parsePositiveID(r.PathValue("session_id"), "session_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Reasoning string `json:"reasoning"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	act, err := rt.deps.Orchestration.SetSessionEffort(r.Context(), actor, sessionID, body.Reasoning)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":         act.ID,
		"action_id":  act.ID,
		"state":      act.State,
		"session_id": sessionID,
		"reasoning":  body.Reasoning,
	})
}

func (rt *Router) handleTerminateLaunchAction(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	actionID, err := parsePositiveID(r.PathValue("action_id"), "action_id")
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
	act, sid, err := rt.deps.Orchestration.TerminateLaunchAction(r.Context(), actor, actionID, body.Reason)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	resp := map[string]any{
		"action":    actionToJSON(act),
		"action_id": act.ID,
		"launch":    actionID,
	}
	if sid != nil {
		resp["session_id"] = *sid
	}
	WriteJSON(w, http.StatusAccepted, resp)
}

func reconnectStreamToJSON(rs domain.ReconnectStream) map[string]any {
	return map[string]any{
		"id":            rs.ID,
		"machine_id":    rs.MachineID,
		"tool":          rs.Tool,
		"step":          rs.Step,
		"url":           nullableString(rs.URL),
		"user_code":     nullableString(rs.UserCode),
		"awaiting_code": rs.AwaitingCode,
		"code":          nullableString(rs.Code),
		"message":       nullableString(rs.Message),
		"created_at":    rs.CreatedAt.UTC().Format(time.RFC3339Nano),
		"updated_at":    rs.UpdatedAt.UTC().Format(time.RFC3339Nano),
		"finished_at":   nullableTime(rs.FinishedAt),
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func (rt *Router) verifyThreadLaunchAccess(ctx context.Context, actor domain.Actor, threadID int64) error {
	if threadID <= 0 {
		return nil
	}
	if rt.deps.Messaging != nil {
		if _, err := rt.deps.Messaging.GetThread(ctx, actor, threadID); err != nil {
			return err
		}
		return nil
	}
	if rt.deps.DB != nil && actor.UserID > 0 {
		if _, err := rt.loadVisibleThread(ctx, actor.UserID, threadID); err != nil {
			return err
		}
	}
	return nil
}

func (rt *Router) handleLaunchThreadSession(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	threadID, err := parsePositiveID(r.PathValue("thread_id"), "thread_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.verifyThreadLaunchAccess(r.Context(), actor, threadID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		OriginThreadID int64           `json:"origin_thread_id"`
		Machine        string          `json:"machine"`
		Tool           string          `json:"tool"`
		Model          string          `json:"model"`
		Level          string          `json:"level"`
		Role           string          `json:"role"`
		Brief          string          `json:"brief"`
		Instruction    string          `json:"instruction"`
		Message        string          `json:"message"`
		Repo           string          `json:"repo"`
		Repository     string          `json:"repository"`
		Project        string          `json:"project"`
		CWD            string          `json:"cwd"`
		Folder         string          `json:"folder"`
		Reasoning      string          `json:"reasoning"`
		Effort         string          `json:"effort"`
		Isolation      string          `json:"isolation"`
		Confirm        bool            `json:"confirm"`
		DocIDs         []int64         `json:"doc_ids"`
		DocReadOnly    bool            `json:"doc_readonly"`
		ReadOnly       bool            `json:"readonly"`
		ApprovedBy     int64           `json:"approved_by"`
		Because        string          `json:"because"`
		OutputSchema   json.RawMessage `json:"output_schema"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if domain.HasJSONValue(body.OutputSchema) && strings.HasPrefix(r.URL.Path, "/api/v3/ui/") {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			domain.CodeTaskContractAgentOnly,
			"Ephemeral task contracts (output_schema) are reserved for agent sessions and are not available on UI endpoints.",
			"Omit output_schema from UI launch requests, or spawn the worker from an agent session via POST /api/v3/sessions/spawn.",
		))
		return
	}
	// The thread a refusal is said in: one the caller reads.
	if err := rt.verifyThreadLaunchAccess(r.Context(), actor, body.OriginThreadID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	reqRepo := firstNonEmpty(body.Repository, body.Project, body.Repo)
	reqCWD := firstNonEmpty(body.Folder, body.CWD)
	res, err := rt.deps.Orchestration.LaunchSession(r.Context(), actor, app.LaunchSessionInput{
		ThreadID:       threadID,
		OriginThreadID: body.OriginThreadID,
		Machine:        body.Machine,
		Tool:           body.Tool,
		Model:          body.Model,
		Level:          body.Level,
		Role:           body.Role,
		Brief:          firstNonEmpty(body.Brief, body.Instruction, body.Message),
		Repo:           reqRepo,
		CWD:            reqCWD,
		Reasoning:      firstNonEmpty(body.Reasoning, body.Effort),
		Isolation:      body.Isolation,
		Confirm:        body.Confirm,
		DocIDs:         body.DocIDs,
		DocReadOnly:    body.DocReadOnly || body.ReadOnly,
		ApprovedBy:     body.ApprovedBy,
		Because:        body.Because,
		OutputSchema:   body.OutputSchema,
	})
	if err != nil {
		rt.recordRepositoryApprovalRefusal(r.Context(), actor, body.Machine, body.Tool, reqRepo, reqCWD, err)
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusCreated, launchResultToJSON(res))
}

func (rt *Router) handleLaunchNewThreadSession(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		ThreadID       int64           `json:"thread_id"`
		OriginThreadID int64           `json:"origin_thread_id"`
		Machine        string          `json:"machine"`
		Tool           string          `json:"tool"`
		Model          string          `json:"model"`
		Level          string          `json:"level"`
		Role           string          `json:"role"`
		Brief          string          `json:"brief"`
		Instruction    string          `json:"instruction"`
		Message        string          `json:"message"`
		Repo           string          `json:"repo"`
		Repository     string          `json:"repository"`
		Project        string          `json:"project"`
		CWD            string          `json:"cwd"`
		Folder         string          `json:"folder"`
		Reasoning      string          `json:"reasoning"`
		Effort         string          `json:"effort"`
		Isolation      string          `json:"isolation"`
		Confirm        bool            `json:"confirm"`
		DocIDs         []int64         `json:"doc_ids"`
		DocReadOnly    bool            `json:"doc_readonly"`
		ReadOnly       bool            `json:"readonly"`
		ApprovedBy     int64           `json:"approved_by"`
		Because        string          `json:"because"`
		OutputSchema   json.RawMessage `json:"output_schema"`
		NewThread      *struct {
			Subject      string   `json:"subject"`
			Goal         string   `json:"goal"`
			Participants []string `json:"participants"`
			Access       string   `json:"access"`
			TeamID       *int64   `json:"team_id"`
		} `json:"new_thread"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if domain.HasJSONValue(body.OutputSchema) && strings.HasPrefix(r.URL.Path, "/api/v3/ui/") {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			domain.CodeTaskContractAgentOnly,
			"Ephemeral task contracts (output_schema) are reserved for agent sessions and are not available on UI endpoints.",
			"Omit output_schema from UI launch requests, or spawn the worker from an agent session via POST /api/v3/sessions/spawn.",
		))
		return
	}
	if body.ThreadID > 0 {
		if err := rt.verifyThreadLaunchAccess(r.Context(), actor, body.ThreadID); err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
	}
	var spec *app.NewThreadSpec
	if body.NewThread != nil {
		spec = &app.NewThreadSpec{
			Subject:      body.NewThread.Subject,
			Goal:         body.NewThread.Goal,
			Participants: body.NewThread.Participants,
			Access:       body.NewThread.Access,
			TeamID:       body.NewThread.TeamID,
		}
	}
	// The thread a refusal is said in: one the caller reads.
	if err := rt.verifyThreadLaunchAccess(r.Context(), actor, body.OriginThreadID); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	reqRepo := firstNonEmpty(body.Repository, body.Project, body.Repo)
	reqCWD := firstNonEmpty(body.Folder, body.CWD)
	res, err := rt.deps.Orchestration.LaunchSession(r.Context(), actor, app.LaunchSessionInput{
		ThreadID:       body.ThreadID,
		OriginThreadID: body.OriginThreadID,
		NewThread:      spec,
		Machine:        body.Machine,
		Tool:           body.Tool,
		Model:          body.Model,
		Level:          body.Level,
		Role:           body.Role,
		Brief:          firstNonEmpty(body.Brief, body.Instruction, body.Message),
		Repo:           reqRepo,
		CWD:            reqCWD,
		Reasoning:      firstNonEmpty(body.Reasoning, body.Effort),
		Isolation:      body.Isolation,
		Confirm:        body.Confirm,
		DocIDs:         body.DocIDs,
		DocReadOnly:    body.DocReadOnly || body.ReadOnly,
		ApprovedBy:     body.ApprovedBy,
		Because:        body.Because,
		OutputSchema:   body.OutputSchema,
	})
	if err != nil {
		rt.recordRepositoryApprovalRefusal(r.Context(), actor, body.Machine, body.Tool, reqRepo, reqCWD, err)
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusCreated, launchResultToJSON(res))
}

func (rt *Router) handleDeliverTask(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		ThreadID int64           `json:"thread_id"`
		Output   json.RawMessage `json:"output"`
		Blocked  string          `json:"blocked"`
		Summary  string          `json:"summary"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Orchestration.DeliverTask(r.Context(), actor, app.DeliverTaskInput{
		ThreadID: body.ThreadID,
		Output:   body.Output,
		Blocked:  body.Blocked,
		Summary:  body.Summary,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	resp := map[string]any{
		"status":     res.Status,
		"thread_id":  res.ThreadID,
		"message_id": res.Message.ID,
		"message":    messageToJSON(res.Message, actor),
	}
	if res.Termination.ID > 0 {
		resp["termination"] = actionToJSON(res.Termination)
		resp["termination_action_id"] = res.Termination.ID
	}
	WriteJSON(w, http.StatusOK, resp)
}

func (rt *Router) handleConnectorActions(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	waitDur, err := parseWaitSeconds(r.URL.Query().Get("wait"), 25*time.Second)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	// Long-poll endpoint: exempt from the server's default HTTP write deadline.
	_ = DisableWriteDeadline(w)

	res, err := rt.deps.Orchestration.WaitConnectorActions(r.Context(), actor, r.URL.Query().Get("configuration"), waitDur)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]map[string]any, 0, len(res.Actions))
	for _, a := range res.Actions {
		items = append(items, rt.connectorActionToJSON(r.Context(), a))
	}
	resp := map[string]any{
		"actions":     items,
		"items":       items,
		"server_time": rt.deps.Clock.Now().UTC().Format(time.RFC3339Nano),
	}
	// A connector rereads its configuration when this differs from the version
	// it last read.
	if res.ConfigVersion != "" {
		resp["configuration"] = res.ConfigVersion
	}
	if sv := rt.servedVersionForMachine(actor.MachineName); sv != "" {
		resp["served_version"] = sv
	}
	WriteJSON(w, http.StatusOK, resp)
}

func (rt *Router) handleConnectorWait(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		Wait     *float64 `json:"wait"`
		TimeoutS *float64 `json:"timeout_s"`
		Limit    int      `json:"limit"`
		Sessions []struct {
			SessionID int64   `json:"session_id"`
			After     string  `json:"after"`
			Listening *bool   `json:"listening"`
			State     string  `json:"state"`
			Blocked   *string `json:"blocked"`
		} `json:"sessions"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	waitSec := body.Wait
	if waitSec == nil {
		waitSec = body.TimeoutS
	}
	waitDur := 25 * time.Second
	if waitSec != nil {
		if *waitSec < 0 || *waitSec > 55 {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Wait duration must be between 0 and 55 seconds.",
				"Specify a wait duration between 0 and 55.",
				apiv3.FieldProblem{Name: "wait", Problem: "must be between 0 and 55"},
			))
			return
		}
		waitDur = time.Duration(*waitSec * float64(time.Second))
	}
	_ = DisableWriteDeadline(w)

	sessionsIn := make([]app.ConnectorWaitSessionInput, 0, len(body.Sessions))
	for _, s := range body.Sessions {
		listening := true
		if s.Listening != nil {
			listening = *s.Listening
		}
		sessionsIn = append(sessionsIn, app.ConnectorWaitSessionInput{
			SessionID: s.SessionID,
			After:     s.After,
			Listening: listening,
			State:     s.State,
			Blocked:   s.Blocked,
		})
	}

	res, err := rt.deps.Orchestration.WaitConnectorDelivery(r.Context(), actor, app.ConnectorDeliveryWaitInput{
		Wait:     waitDur,
		Limit:    body.Limit,
		Sessions: sessionsIn,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	sessionPages := make([]map[string]any, 0, len(res.Sessions))
	for _, p := range res.Sessions {
		itemsJSON := make([]map[string]any, 0, len(p.Items))
		for _, it := range p.Items {
			itemsJSON = append(itemsJSON, deliveryItemToJSON(it))
		}
		sessionPages = append(sessionPages, map[string]any{
			"session_id": p.SessionID,
			"items":      itemsJSON,
		})
	}
	rejectedJSON := make([]map[string]any, 0, len(res.Rejected))
	for _, rej := range res.Rejected {
		entry := map[string]any{
			"session_id": rej.SessionID,
			"code":       rej.Code,
			"cause":      rej.Cause,
		}
		if rej.Successor != nil {
			entry["successor"] = *rej.Successor
		}
		rejectedJSON = append(rejectedJSON, entry)
	}
	actionsJSON := make([]map[string]any, 0, len(res.Actions))
	for _, a := range res.Actions {
		actionsJSON = append(actionsJSON, rt.connectorActionToJSON(r.Context(), a))
	}
	resp := map[string]any{
		"sessions":    sessionPages,
		"rejected":    rejectedJSON,
		"actions":     actionsJSON,
		"woken":       res.Woken,
		"to_reread":   res.ToReread,
		"server_time": res.ServerTime.UTC().Format(time.RFC3339Nano),
	}
	if sv := rt.servedVersionForMachine(actor.MachineName); sv != "" {
		resp["served_version"] = sv
	}
	WriteJSON(w, http.StatusOK, resp)
}

func deliveryItemToJSON(it domain.DeliveryItem) map[string]any {
	if it.Kind == "breadcrumb" {
		fromObj := map[string]any{}
		if it.AuthorExternal {
			fromObj["handle"] = nil
			fromObj["external"] = true
			if it.AuthorPublicNameSource != "" {
				fromObj["public_name_source"] = it.AuthorPublicNameSource
			}
			if it.AuthorOwnerName != "" {
				fromObj["owner_display_name"] = it.AuthorOwnerName
			}
			if ref := domain.FormatPublicAgentRef(it.AuthorAgentID); ref != "" && !domain.IsHumanAgentType(it.AuthorType) && !domain.IsGuestAgentType(it.AuthorType) {
				fromObj["ref"] = ref
			}
		} else if it.AuthorHandle != "" {
			fromObj["handle"] = it.AuthorHandle
		}
		if it.AuthorName != "" {
			fromObj["name"] = it.AuthorName
			if it.AuthorExternal {
				fromObj["display_name"] = it.AuthorName
			}
		}
		bcObj := map[string]any{
			"id":         it.BreadcrumbID,
			"kind":       it.BreadcrumbKind,
			"line":       it.Content,
			"created_at": it.CreatedAt.UTC().Format(time.RFC3339Nano),
			"thread": map[string]any{
				"id":      it.ThreadID,
				"subject": it.ThreadSubject,
			},
			"from": fromObj,
		}
		if it.AuthorExternal {
			bcObj["external"] = true
		}
		return map[string]any{
			"kind":       "breadcrumb",
			"cursor":     it.Cursor,
			"breadcrumb": bcObj,
		}
	}
	var authorObj any
	if it.MessageKind != domain.MessageKindSystem && (it.AuthorHandle != "" || it.AuthorName != "") {
		a := map[string]any{
			"name":       it.AuthorName,
			"agent_type": it.AuthorType,
		}
		if it.AuthorExternal {
			a["handle"] = nil
			a["display_name"] = it.AuthorName
			a["external"] = true
			if it.AuthorPublicNameSource != "" {
				a["public_name_source"] = it.AuthorPublicNameSource
			}
			if it.AuthorOwnerName != "" {
				a["owner_display_name"] = it.AuthorOwnerName
			}
			if ref := domain.FormatPublicAgentRef(it.AuthorAgentID); ref != "" && !domain.IsHumanAgentType(it.AuthorType) && !domain.IsGuestAgentType(it.AuthorType) {
				a["ref"] = ref
			}
		} else {
			a["handle"] = it.AuthorHandle
			if it.AuthorRepo != "" {
				a["repo"] = it.AuthorRepo
			}
			if it.AuthorCode != "" {
				a["session_code"] = it.AuthorCode
			}
		}
		if it.AuthorRole != "" {
			a["session_role"] = it.AuthorRole
		}
		authorObj = a
	}
	msgObj := map[string]any{
		"id":         it.MessageID,
		"kind":       it.MessageKind,
		"content":    it.Content,
		"created_at": it.CreatedAt.UTC().Format(time.RFC3339Nano),
		"thread": map[string]any{
			"id":      it.ThreadID,
			"subject": it.ThreadSubject,
		},
		"author": authorObj,
	}
	if it.AuthorExternal {
		msgObj["external"] = true
	}
	if len(it.Files) > 0 {
		msgObj["files"] = messageFilesToJSON(it.Files)
	}
	if it.IsRequest {
		msgObj["request"] = map[string]any{
			"for_me": it.RequestForMe,
		}
	}
	if it.ReplyTo > 0 {
		msgObj["reply_to"] = it.ReplyTo
	}
	if it.AnsweredRequest {
		msgObj["answered_request"] = true
	}
	return map[string]any{
		"kind":    "message",
		"cursor":  it.Cursor,
		"message": msgObj,
	}
}

func (rt *Router) handleConnectorActionResult(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	actionID, err := parsePositiveID(r.PathValue("action_id"), "action_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		State  string         `json:"state"`
		Status string         `json:"status"`
		Result map[string]any `json:"result"`
		Data   map[string]any `json:"data"`
		Error  string         `json:"error"`
		Detail string         `json:"detail"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	state := strings.TrimSpace(body.State)
	if state == "" {
		state = strings.TrimSpace(body.Status)
	}
	if strings.EqualFold(state, "unsupported") {
		state = domain.ActionStateRejected
	}
	resMap := body.Result
	if resMap == nil && body.Data != nil {
		resMap = body.Data
	}
	updated, err := rt.deps.Orchestration.ReportActionResult(r.Context(), actor, actionID, app.ActionResultInput{
		State:  state,
		Result: resMap,
		Detail: strings.TrimSpace(body.Detail),
		Error:  strings.TrimSpace(body.Error),
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"action": actionToJSON(updated),
	})
}

func (rt *Router) resolveSessionPathID(ctx context.Context, actor domain.Actor, raw string) (int64, error) {
	ref := strings.TrimSpace(raw)
	if ref == "" {
		return 0, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Invalid session_id: must be a positive integer, session code, or active role.",
			"Provide a valid session identifier in the path.",
			apiv3.FieldProblem{Name: "session_id", Problem: "required"},
		)
	}
	var (
		parsedID  int64
		isNumeric bool
	)
	if id, err := strconv.ParseInt(ref, 10, 64); err == nil {
		if id <= 0 {
			return 0, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Invalid session_id: must be a positive integer.",
				"Provide a positive numeric ID, session code, or active role.",
				apiv3.FieldProblem{Name: "session_id", Problem: "must be > 0"},
			)
		}
		parsedID = id
		isNumeric = true
	}
	if rt.deps.DB != nil {
		// Qualified forms: "#code" or "agent@machine#code".
		handle, code := "", ref
		if idx := strings.IndexByte(ref, '#'); idx >= 0 {
			handle = strings.TrimSpace(ref[:idx])
			code = strings.TrimSpace(ref[idx+1:])
		}
		type candidate struct {
			id     int64
			handle string
			code   string
			role   string
			byCode bool
			isLive bool
		}
		rows, err := rt.deps.DB.Query(ctx, `
			SELECT s.id, a.name || '@' || m.name, s.code, COALESCE(s.role, ''),
			       LOWER(s.code) = LOWER($3), s.ended_at IS NULL
			FROM sessions s
			JOIN agents a ON a.id = s.agent_id
			JOIN machines m ON m.id = a.machine_id
			WHERE ($1::boolean OR m.owner_user_id = $2)
			  AND (
				LOWER(s.code) = LOWER($3)
				OR ($4::text = '' AND s.ended_at IS NULL AND LOWER(COALESCE(s.role, '')) = LOWER($3))
			  )
			ORDER BY (s.ended_at IS NULL) DESC, s.started_at DESC, s.id DESC
		`, actor.CanAdmin(), actor.UserID, code, handle)
		if err != nil {
			return 0, fmt.Errorf("resolve session %q: %w", ref, err)
		}
		defer rows.Close()
		var byCode, byRole []candidate
		for rows.Next() {
			var c candidate
			if err := rows.Scan(&c.id, &c.handle, &c.code, &c.role, &c.byCode, &c.isLive); err != nil {
				return 0, fmt.Errorf("scan session candidate: %w", err)
			}
			if handle != "" && !strings.EqualFold(c.handle, handle) {
				continue
			}
			if c.byCode {
				byCode = append(byCode, c)
			} else {
				byRole = append(byRole, c)
			}
		}
		if err := rows.Err(); err != nil {
			return 0, fmt.Errorf("iterate session candidates: %w", err)
		}
		if len(byCode) > 0 {
			return byCode[0].id, nil
		}
		if isNumeric {
			return parsedID, nil
		}
		if len(byRole) == 1 {
			return byRole[0].id, nil
		}
		if len(byRole) > 1 {
			items := make([]string, 0, len(byRole))
			for _, c := range byRole {
				items = append(items, fmt.Sprintf("%s#%s %q", c.handle, c.code, c.role))
			}
			return 0, domain.Conflict(
				apiv3.CodeSessionAmbiguous,
				fmt.Sprintf("Role %q matches %d live sessions.", code, len(byRole)),
				"Address one session with its #<code>: "+strings.Join(items, ", ")+".",
			)
		}
	}
	if isNumeric {
		return parsedID, nil
	}
	return 0, domain.NotFound(
		apiv3.CodeUnknownSession,
		"Session was not found.",
		"Verify the session ID, #<code> or agent@machine#<code>.",
	)
}

func (rt *Router) handleTerminateSession(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	sessionID, err := rt.resolveSessionPathID(r.Context(), actor, r.PathValue("session_id"))
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	act, err := rt.deps.Orchestration.TerminateSession(r.Context(), actor, sessionID, body.Reason)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	mode := domain.TerminateModeProcess
	if len(act.Parameters) > 0 {
		var p struct {
			Mode string `json:"mode"`
		}
		if json.Unmarshal(act.Parameters, &p) == nil && p.Mode == domain.TerminateModeAgoraOnly {
			mode = domain.TerminateModeAgoraOnly
		}
	}
	WriteJSON(w, http.StatusAccepted, map[string]any{
		"action":     actionToJSON(act),
		"action_id":  act.ID,
		"session_id": sessionID,
		"mode":       mode,
	})
}

func (rt *Router) handleListUIHandoffs(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	q := r.URL.Query()
	includeSeen := q.Get("all") == "true" || q.Get("all") == "1" || q.Get("include_seen") == "true"
	limit, err := parseOptionalInt(q.Get("limit"), "limit")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	list, err := rt.deps.Orchestration.ListUIHandoffs(r.Context(), actor, includeSeen, limit)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]map[string]any, 0, len(list))
	for _, h := range list {
		var retStatus *domain.HandoffReturnStatus
		if h.State == domain.HandoffStateDone {
			if st, err := rt.deps.Orchestration.GetHandoffReturnStatus(r.Context(), h.ID, 0); err == nil {
				retStatus = st
			}
		}
		items = append(items, handoffToJSON(h, retStatus))
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"handoffs": items,
		"items":    items,
	})
}

func (rt *Router) handleMarkHandoffSeen(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	handoffID, err := parsePositiveID(r.PathValue("handoff_id"), "handoff_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	h, err := rt.deps.Orchestration.MarkHandoffSeen(r.Context(), actor, handoffID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var retStatus *domain.HandoffReturnStatus
	if h.State == domain.HandoffStateDone {
		if st, err := rt.deps.Orchestration.GetHandoffReturnStatus(r.Context(), h.ID, 0); err == nil {
			retStatus = st
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"handoff": handoffToJSON(h, retStatus),
		"seen":    true,
	})
}

func (rt *Router) handlePutConnectorInstallations(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	type rawInstAccount struct {
		Provider       string `json:"provider"`
		AccountKey     string `json:"account_key"`
		Key            string `json:"key"`
		AccountLabel   string `json:"account_label"`
		Label          string `json:"label"`
		AccountType    string `json:"account_type"`
		Type           string `json:"type"`
		BillingTier    string `json:"billing_tier"`
		Models         []any  `json:"models"`
		MaxSlots       *int   `json:"max_slots"`
		AvailableSlots *int   `json:"available_slots"`
		Available      *bool  `json:"available"`
		Status         string `json:"status"`
		Warm           *bool  `json:"warm"`
	}
	type rawInst struct {
		Tool             string           `json:"tool"`
		Version          string           `json:"version"`
		Provider         string           `json:"provider"`
		AccountKey       string           `json:"account_key"`
		AccountLabel     string           `json:"account_label"`
		AccountType      string           `json:"account_type"`
		Accounts         []rawInstAccount `json:"accounts"`
		Capabilities     map[string]any   `json:"capabilities"`
		Present          map[string]any   `json:"present"`
		Missing          map[string]any   `json:"missing"`
		Models           []any            `json:"models"`
		Subscription     string           `json:"subscription"`
		Repositories     []any            `json:"repositories"`
		Permission       string           `json:"permission"`
		Stale            []any            `json:"stale"`
		Gaps             []any            `json:"gaps"`
		TestedMinVersion string           `json:"tested_min_version"`
		TestedMaxVersion string           `json:"tested_max_version"`
		CompatStatus     string           `json:"compat_status"`
	}
	var body struct {
		Contract      any            `json:"contract"`
		Connector     map[string]any `json:"connector"`
		Machine       map[string]any `json:"machine"`
		Roots         []any          `json:"roots"`
		Inventory     map[string]any `json:"inventory"`
		System        map[string]any `json:"system"`
		Installations []rawInst      `json:"installations"`
		Tools         []rawInst      `json:"tools"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	raw := body.Installations
	if len(raw) == 0 {
		raw = body.Tools
	}
	items := make([]app.InstallationItemInput, 0, len(raw))
	for _, it := range raw {
		caps := it.Capabilities
		if len(caps) == 0 && (len(it.Present) > 0 || len(it.Missing) > 0 || len(it.Models) > 0 || len(it.Repositories) > 0 || it.Permission != "") {
			caps = map[string]any{}
			if len(it.Present) > 0 {
				caps["present"] = it.Present
			}
			if len(it.Missing) > 0 {
				caps["missing"] = it.Missing
			}
			if len(it.Models) > 0 {
				caps["models"] = it.Models
			}
			if it.Subscription != "" {
				caps["subscription"] = it.Subscription
			}
			if len(it.Repositories) > 0 {
				caps["repositories"] = it.Repositories
			}
			if it.Permission != "" {
				caps["permission"] = it.Permission
			}
			if len(it.Stale) > 0 {
				caps["stale"] = it.Stale
			}
			if len(it.Gaps) > 0 {
				caps["gaps"] = it.Gaps
			}
		}
		var accountsIn []app.InstallationAccountInput
		for _, a := range it.Accounts {
			accKey := strings.TrimSpace(a.AccountKey)
			if accKey == "" {
				accKey = strings.TrimSpace(a.Key)
			}
			accLabel := strings.TrimSpace(a.AccountLabel)
			if accLabel == "" {
				accLabel = strings.TrimSpace(a.Label)
			}
			accType := strings.TrimSpace(a.AccountType)
			if accType == "" {
				accType = strings.TrimSpace(a.Type)
			}
			accountsIn = append(accountsIn, app.InstallationAccountInput{
				Provider:       a.Provider,
				AccountKey:     accKey,
				AccountLabel:   accLabel,
				AccountType:    accType,
				BillingTier:    a.BillingTier,
				Models:         a.Models,
				MaxSlots:       a.MaxSlots,
				AvailableSlots: a.AvailableSlots,
				Available:      a.Available,
				Status:         a.Status,
				Warm:           a.Warm,
			})
		}
		items = append(items, app.InstallationItemInput{
			Tool:             it.Tool,
			Version:          it.Version,
			Provider:         it.Provider,
			AccountKey:       it.AccountKey,
			AccountLabel:     it.AccountLabel,
			AccountType:      it.AccountType,
			Accounts:         accountsIn,
			Capabilities:     caps,
			TestedMinVersion: it.TestedMinVersion,
			TestedMaxVersion: it.TestedMaxVersion,
			CompatStatus:     it.CompatStatus,
		})
	}
	saved, err := rt.deps.Orchestration.UpsertConnectorInstallations(r.Context(), actor, items)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	// Persist machine-level declaration metadata (connector, capabilities, roots, inventory, system).
	if rt.deps.DB != nil && actor.MachineID > 0 &&
		(body.Contract != nil || len(body.Connector) > 0 || len(body.Machine) > 0 || len(body.Roots) > 0 || len(body.Inventory) > 0 || len(body.System) > 0) {
		nowStr := rt.deps.Clock.Now().UTC().Format(time.RFC3339Nano)
		machCaps := map[string]any{
			"declared_at": nowStr,
		}
		if body.Contract != nil {
			machCaps["contract"] = body.Contract
		}
		if len(body.Connector) > 0 {
			machCaps["connector"] = body.Connector
		}
		if len(body.Machine) > 0 {
			machCaps["machine"] = body.Machine
			if p, ok := body.Machine["present"]; ok {
				machCaps["present"] = p
			}
			if m, ok := body.Machine["missing"]; ok {
				machCaps["missing"] = m
			}
		}
		if len(body.Roots) > 0 {
			machCaps["roots"] = body.Roots
		}
		if len(body.Inventory) > 0 {
			machCaps["inventory"] = body.Inventory
		}
		capsBytes, _ := json.Marshal(machCaps)
		var sysParam any
		if len(body.System) > 0 {
			if b, err := json.Marshal(body.System); err == nil {
				sysParam = b
			}
		}
		_, _ = rt.deps.DB.Exec(r.Context(), `
			UPDATE machines
			SET capabilities = $2::jsonb,
			    system = COALESCE($3::jsonb, system)
			WHERE id = $1
		`, actor.MachineID, capsBytes, sysParam)
	}
	out := make([]map[string]any, 0, len(saved))
	for _, inst := range saved {
		out = append(out, installationToJSON(inst))
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"installations": out,
		"items":         out,
	})
}

func (rt *Router) handlePutConnectorQuotas(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		Quotas []struct {
			Provider     string   `json:"provider"`
			AccountKey   string   `json:"account_key"`
			AccountLabel string   `json:"account_label"`
			Scope        string   `json:"scope"`
			WindowName   string   `json:"window_name"`
			Window       string   `json:"window"`
			Utilization  *float64 `json:"utilization"`
			ResetsAt     string   `json:"resets_at"`
			MeasuredAt   string   `json:"measured_at"`
			Source       string   `json:"source"`
			Reliability  string   `json:"reliability"`
		} `json:"quotas"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]app.QuotaItemInput, 0, len(body.Quotas))
	for _, q := range body.Quotas {
		win := strings.TrimSpace(q.WindowName)
		if win == "" {
			win = strings.TrimSpace(q.Window)
		}
		resetsAt, err := parseOptionalTimestamp(q.ResetsAt, "resets_at")
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		measuredAt, err := parseOptionalTimestamp(q.MeasuredAt, "measured_at")
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		items = append(items, app.QuotaItemInput{
			Provider:     q.Provider,
			AccountKey:   q.AccountKey,
			AccountLabel: q.AccountLabel,
			Scope:        q.Scope,
			WindowName:   win,
			Utilization:  q.Utilization,
			ResetsAt:     resetsAt,
			MeasuredAt:   measuredAt,
			Source:       q.Source,
			Reliability:  q.Reliability,
		})
	}
	saved, err := rt.deps.Orchestration.UpsertConnectorQuotas(r.Context(), actor, items)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	out := make([]map[string]any, 0, len(saved))
	for _, qw := range saved {
		out = append(out, quotaWindowToJSON(qw))
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"quotas": out,
		"items":  out,
	})
}

func (rt *Router) handlePostConnectorOutOfCredit(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		Provider  string `json:"provider"`
		Tool      string `json:"tool"`
		Scope     string `json:"scope"`
		Window    string `json:"window"`
		SessionID *int64 `json:"session_id"`
		ResetsAt  string `json:"resets_at"`
		ResumesAt string `json:"resumes_at"`
		Detail    string `json:"detail"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	rawReset := strings.TrimSpace(body.ResetsAt)
	if rawReset == "" {
		rawReset = strings.TrimSpace(body.ResumesAt)
	}
	resetsAt, err := parseOptionalTimestamp(rawReset, "resets_at")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Orchestration.ReportOutOfCredit(r.Context(), actor, app.OutOfCreditInput{
		Provider:  body.Provider,
		Tool:      body.Tool,
		Scope:     body.Scope,
		Window:    body.Window,
		SessionID: body.SessionID,
		ResetsAt:  resetsAt,
		Detail:    body.Detail,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"recorded":                   res.Recorded,
		"provider":                   res.Provider,
		"scope":                      res.Scope,
		"window":                     res.Window,
		"session_id":                 res.SessionID,
		"auto_switch_on_unavailable": res.AutoSwitchEnabled,
		"failover_eligible":          res.FailoverEligible,
	})
}

func (rt *Router) handlePostConnectorTurnFailure(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		SessionKey string `json:"session_key"`
		Cause      string `json:"cause"`
		SignIn     bool   `json:"sign_in"`
		FirstTurn  bool   `json:"first_turn"`
		GaveUp     bool   `json:"gave_up"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	res, err := rt.deps.Orchestration.ReportTurnFailure(r.Context(), actor, app.TurnFailureInput{
		SessionKey: body.SessionKey, Cause: body.Cause, SignIn: body.SignIn, FirstTurn: body.FirstTurn, GaveUp: body.GaveUp,
	})
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"said": res.Said, "wait": res.Wait})
}

func renderModelSelectionLevelEntry(lv app.ModelSelectionLevelView) map[string]any {
	candidates := make([]map[string]any, 0, len(lv.Candidates))
	for _, c := range lv.Candidates {
		candidates = append(candidates, map[string]any{
			"tool":         c.Tool,
			"model_id":     c.ModelID,
			"provider":     c.Provider,
			"rank":         c.Rank,
			"default_rank": c.DefaultRank,
			"filling":      c.Filling,
			"saturated":    c.Saturated,
			"selected":     c.Selected,
			"eligible":     c.Eligible,
			"overridden":   c.Overridden,
			"reason":       c.Reason,
		})
	}
	entry := map[string]any{
		"rank":        lv.Rank,
		"slug":        lv.Slug,
		"role":        lv.Role,
		"saturated":   lv.Saturated,
		"explanation": lv.Explanation,
		"candidates":  candidates,
	}
	if lv.Choice != nil {
		entry["model"] = lv.Choice.Model.LevelID()
		entry["effort"] = lv.Choice.Model.Effort
		entry["tool"] = lv.Choice.Model.Tool
		entry["tool_account"] = lv.Choice.Model.Account
		entry["filling"] = lv.Choice.Filling
		entry["choice"] = map[string]any{
			"model":    lv.Choice.Model.LevelID(),
			"effort":   lv.Choice.Model.Effort,
			"tool":     lv.Choice.Model.Tool,
			"provider": lv.Choice.Model.Account,
			"rank":     lv.Choice.Model.Rank,
			"filling":  lv.Choice.Filling,
		}
	}
	if lv.Fallback != nil {
		fbRole := domain.LevelRoles[domain.LevelOfRank(lv.Fallback.Model.Rank)]
		entry["fallback"] = map[string]any{
			"model":        lv.Fallback.Model.LevelID(),
			"effort":       lv.Fallback.Model.Effort,
			"tool":         lv.Fallback.Model.Tool,
			"tool_account": lv.Fallback.Model.Account,
			"provider":     lv.Fallback.Model.Account,
			"rank":         lv.Fallback.Model.Rank,
			"slug":         fbRole,
			"role":         fbRole,
			"filling":      lv.Fallback.Filling,
		}
	}
	return entry
}

func renderModelSelectionView(view app.ModelSelectionView) map[string]any {
	accounts := make([]map[string]any, 0, len(view.Accounts))
	for _, a := range view.Accounts {
		accounts = append(accounts, toolAccountViewToJSON(a))
	}
	levels := make(map[string]any)
	tiers := make([]map[string]any, 0, len(view.Levels))
	for _, lv := range view.Levels {
		entry := renderModelSelectionLevelEntry(lv)
		tiers = append(tiers, entry)
		if len(accounts) > 0 {
			levels[strconv.Itoa(lv.Rank)] = entry
		}
	}
	overrides := make([]map[string]any, 0, len(view.Overrides))
	for _, ov := range view.Overrides {
		overrides = append(overrides, map[string]any{
			"tool":       ov.Tool,
			"provider":   ov.Provider,
			"model_id":   ov.ModelID,
			"rank":       ov.Rank,
			"updated_at": ov.UpdatedAt.UTC().Format(time.RFC3339),
		})
	}
	return map[string]any{
		"tool_accounts": accounts,
		"levels":        levels,
		"tiers":         tiers,
		"overrides":     overrides,
	}
}

func (rt *Router) handleGetUIModelSelection(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	view, err := rt.deps.Orchestration.GetUIModelSelection(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, renderModelSelectionView(view))
}

func (rt *Router) handlePutUIModelSelectionLevels(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		Overrides []struct {
			Tool     string `json:"tool"`
			Provider string `json:"provider"`
			ModelID  string `json:"model_id"`
			Rank     *int   `json:"rank"`
		} `json:"overrides"`
	}
	if err := decodeJSONBody(r, &body); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	inputs := make([]app.LevelOverrideInput, 0, len(body.Overrides))
	for _, ov := range body.Overrides {
		inputs = append(inputs, app.LevelOverrideInput{
			Tool:     ov.Tool,
			Provider: ov.Provider,
			ModelID:  ov.ModelID,
			Rank:     ov.Rank,
		})
	}
	view, err := rt.deps.Orchestration.SetUIModelSelectionLevels(r.Context(), actor, inputs)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, renderModelSelectionView(view))
}

func (rt *Router) handleListUIToolAccounts(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	list, err := rt.deps.Orchestration.ListUIToolAccounts(r.Context(), actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	items := make([]map[string]any, 0, len(list))
	for _, a := range list {
		items = append(items, toolAccountViewToJSON(a))
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"tool_accounts": items,
		"items":         items,
	})
}

func parseWaitSeconds(raw string, def time.Duration) (time.Duration, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return def, nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v < 0 || v > 55 {
		return 0, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Query parameter 'wait' must be a number between 0 and 55.",
			"Provide a wait duration between 0 and 55 seconds.",
			apiv3.FieldProblem{Name: "wait", Problem: "must be between 0 and 55"},
		)
	}
	return time.Duration(v * float64(time.Second)), nil
}

func parseOptionalTimestamp(raw, field string) (*time.Time, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t, err = time.Parse(time.RFC3339, s)
		if err != nil {
			return nil, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Timestamp must be formatted in RFC3339.",
				"Provide an ISO-8601 / RFC3339 timestamp.",
				apiv3.FieldProblem{Name: field, Problem: "must be a valid RFC3339 timestamp"},
			)
		}
	}
	u := t.UTC()
	return &u, nil
}

func launchResultToJSON(res app.LaunchSessionResult) map[string]any {
	actObj := actionToJSON(res.Action)
	if res.ThreadID > 0 {
		actObj["thread_id"] = res.ThreadID
	}
	if res.BriefMessageID != nil {
		actObj["brief_message_id"] = *res.BriefMessageID
	}
	if res.ChosenTool != "" {
		actObj["tool"] = res.ChosenTool
	}
	out := map[string]any{
		"id":        res.Action.ID,
		"state":     res.Action.State,
		"action":    actObj,
		"action_id": res.Action.ID,
		"tool":      res.ChosenTool,
		"model":     res.ChosenModel,
		"rank":      res.Rank,
	}
	if res.ThreadID > 0 {
		out["thread_id"] = res.ThreadID
	}
	if res.BriefMessageID != nil {
		out["brief_message_id"] = *res.BriefMessageID
	}
	if len(res.AttachedDocs) > 0 {
		out["attached_docs"] = res.AttachedDocs
		actObj["attached_docs"] = res.AttachedDocs
	}
	if res.ChosenEffort != "" {
		out["effort"] = res.ChosenEffort
	}
	if res.LevelFallback != nil {
		out["level_fallback"] = levelFallbackToJSON(res.LevelFallback)
	}
	copyLaunchAccountMeta(out, actObj)
	if res.TaskContract != nil {
		out["task_contract"] = res.TaskContract
		actObj["task_contract"] = res.TaskContract
	}
	if res.Warning != "" {
		out["warning"] = res.Warning
	}
	return out
}

func levelFallbackToJSON(f *domain.LevelFallback) map[string]any {
	return map[string]any{
		"requested": f.Requested,
		"obtained":  f.Obtained,
		"reason":    f.Reason,
		"line":      f.Line(),
	}
}

// connectorActionToJSON formats a claimed action for the host connector wire
// protocol: resolves repository/folder mutual exclusion, wraps spawn briefs in
// the standard instruction envelope, and assigns a slugified tool session name.
func (rt *Router) connectorActionToJSON(ctx context.Context, a domain.Action) map[string]any {
	out := actionToJSON(a)
	if a.Type != domain.ActionTypeSessionSpawn && a.Type != "launch" {
		return out
	}
	params, ok := out["parameters"].(map[string]any)
	if !ok || params == nil {
		return out
	}

	// Mutual exclusion: when folder is set, do not also send repository (and vice versa).
	folderStr, _ := params["folder"].(string)
	if strings.TrimSpace(folderStr) == "" {
		folderStr, _ = params["cwd"].(string)
	}
	folderStr = strings.TrimSpace(folderStr)
	repoStr, _ := params["repository"].(string)
	if strings.TrimSpace(repoStr) == "" {
		repoStr, _ = params["repo"].(string)
	}
	repoStr = strings.TrimSpace(repoStr)
	if folderStr != "" {
		params["folder"] = folderStr
		delete(params, "repository")
		delete(params, "repo")
	} else if repoStr != "" {
		params["repository"] = repoStr
		delete(params, "folder")
		delete(params, "cwd")
	}

	// Slugified session name for the tool ("agora-<action_id>-<short-role>").
	roleStr, _ := params["role"].(string)
	if strings.TrimSpace(roleStr) == "" {
		roleStr, _ = params["name"].(string)
	}
	params["name"] = domain.FormatSpawnSessionName(roleStr, a.ID)

	// Wrap standard spawn briefs in the instruction envelope (leave handoff/rescue notes intact).
	_, hasHandoff := params["handoff_id"]
	isRescue, _ := params["rescue"].(bool)
	if !hasHandoff && !isRescue {
		var threadID int64
		if a.OriginThreadID != nil && *a.OriginThreadID > 0 {
			threadID = *a.OriginThreadID
		} else if tidF, ok := params["thread_id"].(float64); ok && tidF > 0 {
			threadID = int64(tidF)
		}
		subject, _ := params["thread_subject"].(string)
		if subject == "" && threadID > 0 && rt.deps.DB != nil {
			_ = rt.deps.DB.QueryRow(ctx, `SELECT subject FROM threads WHERE id = $1`, threadID).Scan(&subject)
		}
		brief, _ := params["brief"].(string)
		if strings.TrimSpace(brief) == "" {
			brief, _ = params["instruction"].(string)
		}
		var briefMsgID int64
		if bmF, ok := params["brief_message_id"].(float64); ok && bmF > 0 {
			briefMsgID = int64(bmF)
		}
		instr := domain.FormatSpawnInstruction(threadID, subject, a.RequesterHandle, brief, briefMsgID)
		if rawDocs, ok := params["attached_docs"].([]any); ok && len(rawDocs) > 0 {
			docs := make([]domain.AttachedDocSummary, 0, len(rawDocs))
			for _, item := range rawDocs {
				if m, ok := item.(map[string]any); ok {
					var id int64
					if f, ok := m["id"].(float64); ok {
						id = int64(f)
					}
					title, _ := m["title"].(string)
					mode, _ := m["access_mode"].(string)
					if id > 0 {
						docs = append(docs, domain.AttachedDocSummary{ID: id, Title: title, AccessMode: mode})
					}
				}
			}
			instr = domain.AppendAttachedDocsToInstruction(instr, threadID, docs)
		}
		params["instruction"] = instr
	}

	out["parameters"] = params
	return out
}

func actionToJSON(a domain.Action) map[string]any {
	var params any
	if len(a.Parameters) > 0 {
		_ = json.Unmarshal(a.Parameters, &params)
	}
	var result any
	if len(a.Result) > 0 {
		_ = json.Unmarshal(a.Result, &result)
	}
	out := map[string]any{
		"id":                     a.ID,
		"type":                   a.Type,
		"target_session_id":      a.TargetSessionID,
		"target_installation_id": a.TargetInstallationID,
		"target_tool_account_id": a.TargetToolAccountID,
		"requester_kind":         a.RequesterKind,
		"requester_handle":       a.RequesterHandle,
		"origin_thread_id":       a.OriginThreadID,
		"depth":                  a.Depth,
		"state":                  a.State,
		"parameters":             params,
		"result":                 result,
		"requested_at":           a.RequestedAt.UTC().Format(time.RFC3339Nano),
		"finished_at":            nullableTime(a.FinishedAt),
	}
	if a.OriginThreadID != nil {
		out["thread_id"] = *a.OriginThreadID
	}
	return out
}

func handoffToJSON(h domain.Handoff, ret ...*domain.HandoffReturnStatus) map[string]any {
	out := map[string]any{
		"id":                   h.ID,
		"session_id":           h.SessionID,
		"agent_id":             h.AgentID,
		"state":                h.State,
		"requester_kind":       h.RequesterKind,
		"requester_handle":     h.RequesterHandle,
		"reason":               nullableString(h.Reason),
		"handoff_note":         nullableString(h.HandoffNote),
		"action_id":            h.ActionID,
		"successor_session_id": h.SuccessorSessionID,
		"trigger_kind":         h.TriggerKind,
		"requested_at":         h.RequestedAt.UTC().Format(time.RFC3339Nano),
		"due_at":               nullableTime(h.DueAt),
		"deposited_at":         nullableTime(h.DepositedAt),
		"done_at":              nullableTime(h.DoneAt),
		"abandoned_at":         nullableTime(h.AbandonedAt),
		"seen_at":              nullableTime(h.SeenAt),
	}
	if len(ret) > 0 && ret[0] != nil {
		fb := map[string]any{
			"state": ret[0].State,
		}
		if ret[0].ReturnedAt != nil {
			fb["returned_at"] = ret[0].ReturnedAt.UTC().Format(time.RFC3339Nano)
		}
		if ret[0].Deadline != nil {
			fb["deadline"] = ret[0].Deadline.UTC().Format(time.RFC3339Nano)
		}
		out["feedback"] = fb
	}
	return out
}

func installationToJSON(inst domain.Installation) map[string]any {
	var caps any
	if len(inst.Capabilities) > 0 {
		_ = json.Unmarshal(inst.Capabilities, &caps)
	}
	out := map[string]any{
		"id":                 inst.ID,
		"machine_id":         inst.MachineID,
		"machine":            inst.MachineName,
		"tool":               inst.Tool,
		"version":            nullableString(inst.Version),
		"tool_account_id":    inst.ToolAccountID,
		"capabilities":       caps,
		"measured_at":        nullableTime(inst.MeasuredAt),
		"tested_min_version": nullableString(inst.TestedMinVersion),
		"tested_max_version": nullableString(inst.TestedMaxVersion),
		"compat_status":      inst.CompatStatus,
	}
	if len(inst.Accounts) > 0 {
		accs := make([]map[string]any, 0, len(inst.Accounts))
		for _, ia := range inst.Accounts {
			var models any
			if len(ia.Models) > 0 {
				_ = json.Unmarshal(ia.Models, &models)
			}
			accs = append(accs, map[string]any{
				"tool_account_id": ia.ToolAccountID,
				"models":          models,
				"max_slots":       ia.MaxSlots,
				"available_slots": ia.AvailableSlots,
				"available":       ia.Available,
				"status":          nullableString(ia.Status),
				"warm":            ia.Warm,
				"measured_at":     nullableTime(ia.MeasuredAt),
			})
		}
		out["accounts"] = accs
	}
	return out
}

func quotaWindowToJSON(q domain.QuotaWindow) map[string]any {
	return map[string]any{
		"id":              q.ID,
		"tool_account_id": q.ToolAccountID,
		"scope":           q.Scope,
		"window":          q.WindowName,
		"window_name":     q.WindowName,
		"utilization":     q.Utilization,
		"resets_at":       nullableTime(q.ResetsAt),
		"measured_at":     q.MeasuredAt.UTC().Format(time.RFC3339Nano),
		"source":          q.Source,
		"reliability":     q.Reliability,
		"machine":         nullableString(q.Machine),
	}
}

func toolAccountViewToJSON(v app.ToolAccountView) map[string]any {
	quotas := make([]map[string]any, 0, len(v.Quotas))
	for _, q := range v.Quotas {
		quotas = append(quotas, quotaWindowToJSON(q))
	}
	insts := make([]map[string]any, 0, len(v.Installations))
	for _, inst := range v.Installations {
		insts = append(insts, installationToJSON(inst))
	}
	scopes := make(map[string]any, len(v.Scopes))
	for sc, sv := range v.Scopes {
		scopes[sc] = map[string]any{
			"filling":   sv.Filling,
			"saturated": sv.Saturated,
		}
	}
	detectedTier := domain.NormalizeBillingTier(v.Account.BillingTier, v.Account.Type)
	effectiveTier := domain.EffectiveBillingTier(detectedTier, v.Account.BillingTierOverride)
	return map[string]any{
		"id":                       v.Account.ID,
		"provider":                 v.Account.Provider,
		"label":                    v.Account.Label,
		"type":                     v.Account.Type,
		"billing_tier":             string(effectiveTier),
		"detected_billing_tier":    string(detectedTier),
		"billing_tier_override":    nullableString(string(v.Account.BillingTierOverride)),
		"effective_billing_tier":   string(effectiveTier),
		"billing_tier_override_at": nullableTime(v.Account.BillingTierOverrideAt),
		"preferred_tool":           nullableString(v.Account.PreferredTool),
		"key":                      v.Account.Key,
		"manual_only":              v.Account.ManualOnly,
		"suspended":                v.Account.Suspended,
		"auto_pick":                v.Account.AutoPick,
		"filling":                  v.Filling,
		"saturated":                v.Saturated,
		"active_sessions":          v.ActiveSessions,
		"idle_sessions":            v.IdleSessions,
		"scopes":                   scopes,
		"state":                    v.State,
		"windows":                  quotas,
		"quotas":                   quotas,
		"installations":            insts,
	}
}
