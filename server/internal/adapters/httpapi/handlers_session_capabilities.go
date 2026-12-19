package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"odea/server/internal/domain"
	"odea/server/internal/ports"
	"odea/shared/apiv3"
)

func (rt *Router) handleGetSessionCapabilities(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	if !actor.IsAuthenticated() {
		WriteError(w, r, rt.deps.Logger, domain.Unauthorized(
			apiv3.CodeMissingToken,
			"Authentication is required.",
			"Provide a valid session, machine, or operator credential.",
		))
		return
	}
	sessionID, err := parsePositiveID(r.PathValue("session_id"), "session_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.Sessions == nil {
		WriteError(w, r, rt.deps.Logger, domain.NewRefusal(
			http.StatusServiceUnavailable,
			codeServiceUnavailable,
			"Session service is unavailable.",
			"Retry the request shortly.",
		))
		return
	}
	now := rt.deps.Clock.Now().UTC()

	snap, err := rt.deps.Sessions.GetSessionCapabilitiesSnapshot(r.Context(), actor, sessionID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}

	row := snap.Row
	handle := row.AgentName + "@" + row.MachineName
	caps, declObj, sourceVal := buildSessionEffectiveCapabilitiesFull(effectiveCapabilitiesInput{
		SessionCaps:      row.CapabilitiesRaw,
		InstallationCaps: row.InstallationCapsRaw,
		MachineCaps:      row.MachineCapsRaw,
		AccountCaps:      snap.Account.CapabilitiesRaw,
		HasAccount:       snap.HasAccount,
		EndedAt:          row.EndedAt,
		Deliverer:        row.Deliverer,
	})

	wakeupObj := buildSessionWakeupSummary(row.WakeMode, row.EndedAt, row.Deliverer, caps)
	inTurn := rt.lookupSessionInTurn(r.Context(), row.SessionID)
	instModels := buildDeclaredModelsMapFromRaw(row.MachineID, snap.DeclaredModelsRaw)

	metricsView := buildSessionMetricsView(now, SessionMetricsInput{
		Model:          row.Model,
		AgentType:      row.AgentType,
		ContextUsed:    row.ContextUsed,
		ContextMax:     row.ContextMax,
		Nature:         row.MetricNature,
		State:          row.MetricState,
		Reason:         row.MetricReason,
		MeasuredAt:     row.MeasuredAt,
		MeasuredFor:    row.MeasuredFor,
		InTurn:         inTurn,
		LastSeenAt:     &row.LastSeenAt,
		DeclaredModels: lookupDeclaredModelsForSession(instModels, row.MachineID, row.AgentType),
	})

	WriteJSON(w, http.StatusOK, sessionCapabilitiesResponse{
		AgentType:         row.AgentType,
		Capabilities:      caps,
		Code:              row.Code,
		Declaration:       declObj,
		Effort:            buildSessionEffortSummary(row.Reasoning),
		Handle:            handle,
		Launched:          buildSessionLaunchedSummary(snap.Launched),
		Metrics:           metricsView,
		Quota:             buildSessionQuotaSummary(snap.HasAccount, snap.Account, snap.Quotas),
		SessionID:         row.SessionID,
		Source:            sourceVal,
		Usage:             buildSessionUsageSummary(row),
		VocabularyVersion: 2,
		Waiting:           nil,
		WakeMode:          row.WakeMode,
		Wakeup:            wakeupObj,
	})
}

func (rt *Router) lookupSessionInTurn(ctx context.Context, sessionID int64) *bool {
	if rt.deps.Orchestration == nil {
		return nil
	}
	presences := rt.deps.Orchestration.GetSessionPresences(ctx, []int64{sessionID})
	if presences == nil {
		return nil
	}
	if p, ok := presences[sessionID]; ok {
		return p.InTurn
	}
	return nil
}

func buildDeclaredModelsMapFromRaw(machineID int64, rows []ports.InstallationDeclaredModelsRow) map[machineToolKey][]DeclaredModelWindow {
	out := make(map[machineToolKey][]DeclaredModelWindow, len(rows))
	for _, item := range rows {
		if parsed := parseDeclaredModelsJSON(item.ModelsRaw); len(parsed) > 0 {
			out[machineToolKey{machineID: machineID, tool: item.Tool}] = parsed
		}
	}
	return out
}

func buildSessionWakeupSummary(wakeMode string, endedAt *time.Time, deliverer *string, caps map[string]capabilityEntryJSON) sessionWakeupSummaryJSON {
	hasDeliverer := endedAt == nil && deliverer != nil && *deliverer == "connector"
	wakeSource := "declaration"
	wakeReason := "no active push deliverer"
	wakeYes := hasDeliverer
	if endedAt != nil {
		wakeSource = "ended"
		wakeReason = "session has ended"
		wakeYes = false
	} else if wc, ok := caps["odea/session.wake.push"]; ok {
		switch wc.State {
		case "yes":
			wakeYes = true
			wakeSource = "connector"
			wakeReason = "delivered by connector"
		case "no":
			r := wc.reasonText()
			if wc.ReasonCode != nil && domain.NoticeCodeFromConnectorReason(*wc.ReasonCode) != "" {
				r = *wc.ReasonCode
			}
			if r != "" {
				wakeYes = false
				wakeSource = "connector"
				wakeReason = r
			}
		}
	}
	return sessionWakeupSummaryJSON{
		Mode:   wakeMode,
		Reason: wakeReason,
		Source: wakeSource,
		Yes:    wakeYes,
	}
}

func buildSessionUsageSummary(row ports.SessionCapabilitiesRow) *sessionUsageSummaryJSON {
	if row.TokensInput == nil && row.TokensOutput == nil &&
		row.TokensCacheRead == nil && row.TokensCacheWrite == nil &&
		row.TokensRequestCount == nil {
		return nil
	}
	return &sessionUsageSummaryJSON{
		At:         nullableTimeStr(row.TokensAt),
		CacheRead:  derefInt64Ptr(row.TokensCacheRead),
		CacheWrite: derefInt64Ptr(row.TokensCacheWrite),
		Input:      derefInt64Ptr(row.TokensInput),
		Output:     derefInt64Ptr(row.TokensOutput),
		Requests:   derefIntPtr(row.TokensRequestCount),
	}
}

func buildSessionEffortSummary(reasoning *string) *sessionEffortSummaryJSON {
	if reasoning == nil || strings.TrimSpace(*reasoning) == "" {
		return nil
	}
	return &sessionEffortSummaryJSON{
		Level:  strings.TrimSpace(*reasoning),
		Source: "measured",
	}
}

func buildSessionQuotaSummary(hasAccount bool, acc ports.SessionToolAccountSummary, rows []ports.SessionQuotaRow) *sessionQuotaSummaryJSON {
	if !hasAccount {
		return nil
	}
	type qEntry struct {
		measuredAt time.Time
		payload    sessionQuotaWindowJSON
	}
	byKey := make(map[string]qEntry)
	keys := make([]string, 0)
	for _, q := range rows {
		normSc := strings.ToLower(strings.TrimSpace(q.Scope))
		normW := normalizeQuotaWindow(q.WindowName)
		k := normSc + "\x00" + normW
		item := qEntry{
			measuredAt: q.MeasuredAt.UTC(),
			payload: sessionQuotaWindowJSON{
				MeasuredAt:  q.MeasuredAt.UTC().Format(time.RFC3339Nano),
				ResetsAt:    nullableTimeStr(q.ResetsAt),
				Scope:       normSc,
				Unit:        quotaUnit(normW),
				Utilization: q.Utilization,
				Window:      normW,
			},
		}
		if prev, ok := byKey[k]; !ok {
			byKey[k] = item
			keys = append(keys, k)
		} else if item.measuredAt.After(prev.measuredAt) {
			byKey[k] = item
		}
	}
	wins := make([]sessionQuotaWindowJSON, 0, len(keys))
	for _, k := range keys {
		wins = append(wins, byKey[k].payload)
	}
	return &sessionQuotaSummaryJSON{
		Provider:    acc.Provider,
		ToolAccount: acc.Label,
		Windows:     wins,
	}
}

func buildSessionLaunchedSummary(rows []ports.SessionLaunchedActionRow) []sessionLaunchedItemJSON {
	launched := make([]sessionLaunchedItemJSON, 0, len(rows))
	for _, act := range rows {
		var threadObj *sessionLaunchedThreadJSON
		if act.ThreadID != nil && *act.ThreadID > 0 {
			threadObj = &sessionLaunchedThreadJSON{
				ID:      *act.ThreadID,
				Subject: derefStrPtr(act.ThreadSubject),
			}
		}
		lastActivity := act.RequestedAt.UTC()
		if act.LastActivityAt != nil && act.LastActivityAt.After(lastActivity) {
			lastActivity = act.LastActivityAt.UTC()
		}
		launched = append(launched, sessionLaunchedItemJSON{
			ActionID:     act.ActionID,
			Code:         act.TargetCode,
			Declared:     act.TargetSessionID != nil && *act.TargetSessionID > 0,
			LastActivity: lastActivity.Format(time.RFC3339Nano),
			Role:         act.TargetRole,
			SessionID:    act.TargetSessionID,
			Since:        act.RequestedAt.UTC().Format(time.RFC3339Nano),
			Thread:       threadObj,
		})
	}
	return launched
}

type effectiveCapabilitiesInput struct {
	SessionCaps      []byte
	InstallationCaps []byte
	MachineCaps      []byte
	AccountCaps      []byte
	HasAccount       bool
	EndedAt          *time.Time
	Deliverer        *string
}

func extractDeclarationMaps(raw []byte) (hostMap, presentMap, missingMap map[string]json.RawMessage) {
	hostMap, presentMap, missingMap, _, _ = extractDeclarationParts(raw)
	return hostMap, presentMap, missingMap
}

func extractDeclarationParts(raw []byte) (hostMap, presentMap, missingMap, missingKindsMap, missingCodesMap map[string]json.RawMessage) {
	if len(raw) == 0 {
		return nil, nil, nil, nil, nil
	}
	var root map[string]json.RawMessage
	if json.Unmarshal(raw, &root) != nil || len(root) == 0 {
		return nil, nil, nil, nil, nil
	}
	hostMap = root
	if nested := rawSubMap(root, "poste", "host"); nested != nil {
		hostMap = nested
	}
	presentMap = rawSubMap(hostMap, "present", "presentes")
	missingMap = rawSubMap(hostMap, "missing", "absentes")
	missingKindsMap = rawSubMap(hostMap, "missing_kinds")
	missingCodesMap = rawSubMap(hostMap, "missing_codes")
	return hostMap, presentMap, missingMap, missingKindsMap, missingCodesMap
}

func inferMissingCapabilityKind(reason string) apiv3.CapabilityAbsenceKind {
	return domain.InferMissingCapabilityKind(reason)
}

func applyCapabilityScopeDeclaration(caps map[string]capabilityEntryJSON, scope string, raw []byte, allowAnyScope bool) (declaredKeys map[string]bool) {
	declaredKeys = make(map[string]bool)
	_, presentMap, missingMap, missingKindsMap, missingCodesMap := extractDeclarationParts(raw)
	for k, rawVal := range presentMap {
		if !allowAnyScope && capabilityLevel(k) != scope {
			continue
		}
		declaredKeys[k] = true
		caps[k] = buildPresentCapabilityEntryFromRaw(k, rawVal)
	}
	for k, rawVal := range missingMap {
		if !allowAnyScope && capabilityLevel(k) != scope {
			continue
		}
		declaredKeys[k] = true
		var reason string
		_ = json.Unmarshal(rawVal, &reason)
		kind := resolveMissingCapabilityKindFromRaw(k, reason, missingKindsMap, missingCodesMap)
		caps[k] = absentCapabilityEntry(string(kind), reason, capabilityLevel(k))
	}
	return declaredKeys
}

func rawKeyNonNull(m map[string]json.RawMessage, keys ...string) bool {
	for _, k := range keys {
		if raw, ok := m[k]; ok && len(raw) > 0 && string(raw) != "null" {
			return true
		}
	}
	return false
}

func extractCapabilitiesDeclarationMeta(sessionCaps []byte) (*capabilityDeclarationJSON, *string) {
	hostMap, presentMap, missingMap := extractDeclarationMaps(sessionCaps)
	if hostMap == nil {
		return nil, nil
	}
	toolVal := stringFromRawMap(hostMap, "tool", "outil")
	verVal := stringFromRawMap(hostMap, "version")
	declAt := stringFromRawMap(hostMap, "declared_at", "declare_le")
	contractVal := hostMap["contract"]
	if len(contractVal) == 0 || string(contractVal) == "null" {
		contractVal = hostMap["contrat"]
	}
	if toolVal != "" || verVal != "" || declAt != "" || presentMap != nil || missingMap != nil || rawKeyNonNull(hostMap, "missing", "absentes") {
		return &capabilityDeclarationJSON{
			Contract:   contractVal,
			DeclaredAt: nullableStrPtr(declAt),
			Tool:       nullableStrPtr(toolVal),
			Version:    nullableStrPtr(verVal),
		}, ptrOf("connector")
	}
	return nil, nil
}

func buildSessionEffectiveCapabilitiesFull(in effectiveCapabilitiesInput) (map[string]capabilityEntryJSON, *capabilityDeclarationJSON, *string) {
	caps := defaultSessionCapabilities()
	declObj, sourceVal := extractCapabilitiesDeclarationMeta(in.SessionCaps)

	// Ended sessions have zero effective capabilities.
	if in.EndedAt != nil {
		for k := range caps {
			caps[k] = codedAbsentCapabilityEntry(apiv3.CapabilityUnavailable, "session", domain.NoticeSessionEnded)
		}
		return caps, declObj, sourceVal
	}

	// Apply the 3 parent scopes first: installation, machine, tool_account.
	applyCapabilityScopeDeclaration(caps, "installation", in.InstallationCaps, false)
	applyCapabilityScopeDeclaration(caps, "machine", in.MachineCaps, false)
	if !in.HasAccount {
		for k := range caps {
			if capabilityLevel(k) == "tool_account" {
				caps[k] = codedAbsentCapabilityEntry(apiv3.CapabilityUnavailable, "tool_account", domain.NoticeNoAccountAttached)
			}
		}
	} else {
		applyCapabilityScopeDeclaration(caps, "tool_account", in.AccountCaps, false)
	}

	// Apply session-level declaration (also honors any keys explicitly declared on the session row).
	sessionDeclared := applyCapabilityScopeDeclaration(caps, "session", in.SessionCaps, true)

	// Only fall back to connector-inferred push wake when the connector's session
	// declaration did not already settle odea/session.wake.push (preserving
	// explicit wake refusals such as IDE_TURN "receives on the next IDE turn").
	if !sessionDeclared["odea/session.wake.push"] && in.Deliverer != nil && *in.Deliverer == "connector" {
		caps["odea/session.wake.push"] = presentCapabilityEntry("session")
	}
	return caps, declObj, sourceVal
}

func capabilityLevel(key string) string {
	switch key {
	case "odea/host.session.spawn", "odea/session.terminate", "odea/session.effort.set", "odea/host.sessions.list", "odea/host.models.list":
		return "installation"
	case "odea/host.fs.browse":
		return "machine"
	case "odea/account.quota.read":
		return "tool_account"
	default:
		return "session"
	}
}

func derefInt64Ptr(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

func derefIntPtr(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}
