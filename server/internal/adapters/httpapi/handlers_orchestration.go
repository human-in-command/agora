package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"odea/server/internal/app"
	"odea/server/internal/domain"
	"odea/server/internal/ports"
	"odea/shared/apiv3"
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
	rt.mux.HandleFunc("POST /api/v3/connector/turn-success", rt.handlePostConnectorTurnSuccess)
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
			"Authenticate with X-Odea-Token.",
		))
		return domain.Actor{}, false
	}
	return actor, true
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
	flow := reconnectStreamToJSON(created)
	WriteJSON(w, http.StatusCreated, reconnectFlowResponseJSON{Flow: &flow})
}

type sessionPathCandidate struct {
	id     int64
	handle string
	code   string
	role   string
	byCode bool
	isLive bool
}

func splitSessionPathRef(ref string) (handle, code string) {
	handle, code = "", ref
	if idx := strings.IndexByte(ref, '#'); idx >= 0 {
		handle = strings.TrimSpace(ref[:idx])
		code = strings.TrimSpace(ref[idx+1:])
	}
	return handle, code
}

func ambiguousSessionRoleError(code string, byRole []sessionPathCandidate) error {
	items := make([]string, 0, len(byRole))
	for _, c := range byRole {
		items = append(items, fmt.Sprintf("%s#%s %q", c.handle, c.code, c.role))
	}
	return domain.Conflict(
		apiv3.CodeSessionAmbiguous,
		fmt.Sprintf("Role %q matches %d live sessions.", code, len(byRole)),
		"Address one session with its #<code>: "+strings.Join(items, ", ")+".",
	)
}

func (rt *Router) loadSessionPathCandidates(ctx context.Context, actor domain.Actor, ref, handle, code string) (byCode, byRole []sessionPathCandidate, err error) {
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
		return nil, nil, fmt.Errorf("resolve session %q: %w", ref, err)
	}
	defer rows.Close()
	for rows.Next() {
		var c sessionPathCandidate
		if err := rows.Scan(&c.id, &c.handle, &c.code, &c.role, &c.byCode, &c.isLive); err != nil {
			return nil, nil, fmt.Errorf("scan session candidate: %w", err)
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
		return nil, nil, fmt.Errorf("iterate session candidates: %w", err)
	}
	return byCode, byRole, nil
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
		handle, code := splitSessionPathRef(ref)
		byCode, byRole, err := rt.loadSessionPathCandidates(ctx, actor, ref, handle, code)
		if err != nil {
			return 0, err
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
			return 0, ambiguousSessionRoleError(code, byRole)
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

type connectorInstallationsResponseJSON struct {
	Installations []installationJSON `json:"installations"`
	Items         []installationJSON `json:"items"`
}

type rawInstallationAccount struct {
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

type rawInstallation struct {
	Tool             string                     `json:"tool"`
	Version          string                     `json:"version"`
	Provider         string                     `json:"provider"`
	AccountKey       string                     `json:"account_key"`
	AccountLabel     string                     `json:"account_label"`
	AccountType      string                     `json:"account_type"`
	Accounts         []rawInstallationAccount   `json:"accounts"`
	Capabilities     map[string]json.RawMessage `json:"capabilities"`
	Present          map[string]json.RawMessage `json:"present"`
	Missing          map[string]json.RawMessage `json:"missing"`
	MissingKinds     map[string]string          `json:"missing_kinds"`
	Models           []json.RawMessage          `json:"models"`
	Subscription     string                     `json:"subscription"`
	Repositories     []json.RawMessage          `json:"repositories"`
	Permission       string                     `json:"permission"`
	Stale            []json.RawMessage          `json:"stale"`
	Gaps             []json.RawMessage          `json:"gaps"`
	TestedMinVersion string                     `json:"tested_min_version"`
	TestedMaxVersion string                     `json:"tested_max_version"`
	CompatStatus     string                     `json:"compat_status"`
}

func installationAccountInputs(accounts []rawInstallationAccount) []app.InstallationAccountInput {
	var accountsIn []app.InstallationAccountInput
	for _, a := range accounts {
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
	return accountsIn
}

func (rt *Router) handlePutConnectorInstallations(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	var body struct {
		Contract      json.RawMessage            `json:"contract"`
		Connector     map[string]json.RawMessage `json:"connector"`
		Machine       map[string]json.RawMessage `json:"machine"`
		Roots         []json.RawMessage          `json:"roots"`
		Inventory     map[string]json.RawMessage `json:"inventory"`
		System        map[string]json.RawMessage `json:"system"`
		Installations []rawInstallation          `json:"installations"`
		Tools         []rawInstallation          `json:"tools"`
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
		caps, err := buildInstallationCapsMap(
			it.Capabilities, it.Present, it.Missing, it.MissingKinds,
			it.Models, it.Subscription, it.Repositories, it.Permission, it.Stale, it.Gaps,
		)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Request body is not valid JSON.",
				"Send a valid JSON object matching the API contract.",
			).WithCause(err))
			return
		}
		items = append(items, app.InstallationItemInput{
			Tool:             it.Tool,
			Version:          it.Version,
			Provider:         it.Provider,
			AccountKey:       it.AccountKey,
			AccountLabel:     it.AccountLabel,
			AccountType:      it.AccountType,
			Accounts:         installationAccountInputs(it.Accounts),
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
	hasContract := len(body.Contract) > 0 && string(body.Contract) != "null"
	if rt.deps.DB != nil && actor.MachineID > 0 &&
		(hasContract || len(body.Connector) > 0 || len(body.Machine) > 0 || len(body.Roots) > 0 || len(body.Inventory) > 0 || len(body.System) > 0) {
		nowStr := rt.deps.Clock.Now().UTC().Format(time.RFC3339Nano)
		var contractRaw json.RawMessage
		if hasContract {
			contractRaw = body.Contract
		}
		machCaps := machineDeclarationCaps{
			DeclaredAt: nowStr,
			Contract:   contractRaw,
			Connector:  body.Connector,
			Roots:      body.Roots,
			Inventory:  body.Inventory,
		}
		mergeMachineDeclarationCaps(&machCaps, body.Machine)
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
	out := make([]installationJSON, 0, len(saved))
	for _, inst := range saved {
		out = append(out, installationToJSON(inst))
	}
	WriteJSON(w, http.StatusOK, connectorInstallationsResponseJSON{Installations: out, Items: out})
}

func applyConnectorActionRepoFolderExclusion(params map[string]json.RawMessage) {
	folderStr := strings.TrimSpace(rawMapString(params, "folder"))
	if folderStr == "" {
		folderStr = strings.TrimSpace(rawMapString(params, "cwd"))
	}
	repoStr := strings.TrimSpace(rawMapString(params, "repository"))
	if repoStr == "" {
		repoStr = strings.TrimSpace(rawMapString(params, "repo"))
	}
	if folderStr != "" {
		setRawMapString(params, "folder", folderStr)
		delete(params, "repository")
		delete(params, "repo")
	} else if repoStr != "" {
		setRawMapString(params, "repository", repoStr)
		delete(params, "folder")
		delete(params, "cwd")
	}
}

func (rt *Router) buildSpawnInstruction(ctx context.Context, a domain.Action, params map[string]json.RawMessage) string {
	var threadID int64
	if a.OriginThreadID != nil && *a.OriginThreadID > 0 {
		threadID = *a.OriginThreadID
	} else if tidF, ok := rawMapFloat64(params, "thread_id"); ok && tidF > 0 {
		threadID = int64(tidF)
	}
	subject := rawMapString(params, "thread_subject")
	if subject == "" && threadID > 0 && rt.deps.DB != nil {
		_ = rt.deps.DB.QueryRow(ctx, `SELECT subject FROM threads WHERE id = $1`, threadID).Scan(&subject)
	}
	brief := rawMapString(params, "brief")
	if strings.TrimSpace(brief) == "" {
		brief = rawMapString(params, "instruction")
	}
	var briefMsgID int64
	if bmF, ok := rawMapFloat64(params, "brief_message_id"); ok && bmF > 0 {
		briefMsgID = int64(bmF)
	}
	instr := domain.FormatSpawnInstruction(threadID, subject, a.RequesterHandle, brief, briefMsgID)
	if raw, ok := params["attached_docs"]; ok {
		var rawDocs []struct {
			ID         float64 `json:"id"`
			Title      string  `json:"title"`
			AccessMode string  `json:"access_mode"`
		}
		if err := json.Unmarshal(raw, &rawDocs); err == nil && len(rawDocs) > 0 {
			docs := make([]domain.AttachedDocSummary, 0, len(rawDocs))
			for _, item := range rawDocs {
				if id := int64(item.ID); id > 0 {
					docs = append(docs, domain.AttachedDocSummary{ID: id, Title: item.Title, AccessMode: item.AccessMode})
				}
			}
			instr = domain.AppendAttachedDocsToInstruction(instr, threadID, docs)
		}
	}
	return instr
}

// fullInstruction is a launch's whole brief: standard spawn briefs are wrapped
// in the instruction envelope, handoff and rescue briefs are left intact.
func (rt *Router) fullInstruction(ctx context.Context, a domain.Action, params map[string]json.RawMessage) string {
	if _, hasHandoff := params["handoff_id"]; !hasHandoff && !rawMapBool(params, "rescue") {
		return rt.buildSpawnInstruction(ctx, a, params)
	}
	return rawMapString(params, "instruction")
}

// launchInstruction rebuilds the whole brief of the launch a session answers.
func (rt *Router) launchInstruction(ctx context.Context, l ports.WelcomeLaunchAction) string {
	params, ok := decodeJSONObjectMap(l.Parameters)
	if !ok {
		return ""
	}
	return rt.fullInstruction(ctx, domain.Action{
		ID: l.ActionID, RequesterHandle: l.RequesterHandle, OriginThreadID: l.OriginThreadID,
	}, params)
}

// connectorActionToJSON formats a claimed action for the host connector wire
// protocol: resolves repository/folder mutual exclusion, wraps spawn briefs in
// the standard instruction envelope, and assigns a slugified tool session name.
func (rt *Router) connectorActionToJSON(ctx context.Context, a domain.Action) actionJSON {
	out := actionToJSON(a)
	if a.Type != domain.ActionTypeSessionSpawn && a.Type != "launch" {
		return out
	}
	params, ok := decodeJSONObjectMap(out.Parameters)
	if !ok {
		return out
	}
	// Mutual exclusion: when folder is set, do not also send repository (and vice versa).
	applyConnectorActionRepoFolderExclusion(params)
	// Slugified session name for the tool ("agora-<action_id>-<short-role>").
	roleStr := rawMapString(params, "role")
	if strings.TrimSpace(roleStr) == "" {
		roleStr = rawMapString(params, "name")
	}
	setRawMapString(params, "name", domain.FormatSpawnSessionName(roleStr, a.ID))
	setRawMapString(params, "instruction", domain.LaunchCommandInstruction(rt.fullInstruction(ctx, a, params)))
	if b, err := json.Marshal(params); err == nil {
		out.Parameters = b
	}
	return out
}
