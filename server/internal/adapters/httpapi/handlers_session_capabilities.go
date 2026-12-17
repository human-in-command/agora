package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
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

	// Fallback when no direct DB pool is wired (service-only unit tests).
	if rt.deps.DB == nil {
		rt.handleGetSessionCapabilitiesFallback(w, r, actor, sessionID)
		return
	}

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

	WriteJSON(w, http.StatusOK, map[string]any{
		"session_id":         row.SessionID,
		"code":               row.Code,
		"handle":             handle,
		"agent_type":         row.AgentType,
		"wake_mode":          row.WakeMode,
		"wakeup":             wakeupObj,
		"waiting":            nil,
		"vocabulary_version": 2,
		"declaration":        declObj,
		"source":             sourceVal,
		"capabilities":       caps,
		"metrics":            metricsView,
		"launched":           buildSessionLaunchedSummary(snap.Launched),
		"usage":              buildSessionUsageSummary(row),
		"quota":              buildSessionQuotaSummary(snap.HasAccount, snap.Account, snap.Quotas),
		"effort":             buildSessionEffortSummary(row.Reasoning),
	})
}

func (rt *Router) handleGetSessionCapabilitiesFallback(w http.ResponseWriter, r *http.Request, actor domain.Actor, sessionID int64) {
	detail, err := rt.deps.Sessions.GetSession(r.Context(), actor, sessionID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	caps := defaultSessionCapabilitiesMap()
	wakeYes := detail.EndedAt == nil && strings.EqualFold(detail.WakeMode, "push")
	wakeReason := "no active push deliverer"
	if wakeYes {
		wakeReason = "delivered by connector"
		caps["agora/session.wake.push"] = map[string]any{
			"state":  "yes",
			"kind":   "yes",
			"reason": nil,
			"level":  "session",
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"session_id":         detail.ID,
		"code":               detail.Code,
		"handle":             detail.Handle(),
		"agent_type":         detail.AgentType,
		"wake_mode":          detail.WakeMode,
		"wakeup":             map[string]any{"mode": detail.WakeMode, "source": "declaration", "yes": wakeYes, "reason": wakeReason},
		"waiting":            nil,
		"vocabulary_version": 2,
		"declaration":        nil,
		"source":             nil,
		"capabilities":       caps,
		"metrics":            nil,
		"launched":           []map[string]any{},
		"usage":              nil,
		"quota":              nil,
		"effort":             nil,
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

func buildSessionWakeupSummary(wakeMode string, endedAt *time.Time, deliverer *string, caps map[string]any) map[string]any {
	hasDeliverer := endedAt == nil && deliverer != nil && *deliverer == "connector"
	wakeSource := "declaration"
	wakeReason := "no active push deliverer"
	wakeYes := hasDeliverer
	if endedAt != nil {
		wakeSource = "ended"
		wakeReason = "session has ended"
		wakeYes = false
	} else if wc, ok := caps["agora/session.wake.push"].(map[string]any); ok {
		if st, _ := wc["state"].(string); st == "yes" {
			wakeYes = true
			wakeSource = "connector"
			wakeReason = "delivered by connector"
		} else if st == "no" {
			if r, _ := wc["reason"].(string); r != "" && r != "not declared: no active connector" {
				wakeYes = false
				wakeSource = "connector"
				wakeReason = r
			}
		}
	}
	return map[string]any{
		"mode":   wakeMode,
		"source": wakeSource,
		"yes":    wakeYes,
		"reason": wakeReason,
	}
}

func buildSessionUsageSummary(row ports.SessionCapabilitiesRow) any {
	if row.TokensInput == nil && row.TokensOutput == nil &&
		row.TokensCacheRead == nil && row.TokensCacheWrite == nil &&
		row.TokensRequestCount == nil {
		return nil
	}
	return map[string]any{
		"input":       derefInt64Ptr(row.TokensInput),
		"output":      derefInt64Ptr(row.TokensOutput),
		"cache_read":  derefInt64Ptr(row.TokensCacheRead),
		"cache_write": derefInt64Ptr(row.TokensCacheWrite),
		"requests":    derefIntPtr(row.TokensRequestCount),
		"at":          nullableTime(row.TokensAt),
	}
}

func buildSessionEffortSummary(reasoning *string) any {
	if reasoning == nil || strings.TrimSpace(*reasoning) == "" {
		return nil
	}
	return map[string]any{
		"level":  strings.TrimSpace(*reasoning),
		"source": "measured",
	}
}

func buildSessionQuotaSummary(hasAccount bool, acc ports.SessionToolAccountSummary, rows []ports.SessionQuotaRow) any {
	if !hasAccount {
		return nil
	}
	type qEntry struct {
		measuredAt time.Time
		payload    map[string]any
	}
	byKey := make(map[string]qEntry)
	keys := make([]string, 0)
	for _, q := range rows {
		normSc := strings.ToLower(strings.TrimSpace(q.Scope))
		normW := normalizeQuotaWindow(q.WindowName)
		k := normSc + "\x00" + normW
		item := qEntry{
			measuredAt: q.MeasuredAt.UTC(),
			payload: map[string]any{
				"scope":       normSc,
				"window":      normW,
				"utilization": q.Utilization,
				"unit":        quotaUnit(normW),
				"resets_at":   formatTimePtr(q.ResetsAt),
				"measured_at": q.MeasuredAt.UTC().Format(time.RFC3339Nano),
			},
		}
		if prev, ok := byKey[k]; !ok {
			byKey[k] = item
			keys = append(keys, k)
		} else if item.measuredAt.After(prev.measuredAt) {
			byKey[k] = item
		}
	}
	wins := make([]map[string]any, 0, len(keys))
	for _, k := range keys {
		wins = append(wins, byKey[k].payload)
	}
	return map[string]any{
		"provider":     acc.Provider,
		"tool_account": acc.Label,
		"windows":      wins,
	}
}

func buildSessionLaunchedSummary(rows []ports.SessionLaunchedActionRow) []map[string]any {
	launched := make([]map[string]any, 0, len(rows))
	for _, act := range rows {
		var threadObj any
		if act.ThreadID != nil && *act.ThreadID > 0 {
			threadObj = map[string]any{
				"id":      *act.ThreadID,
				"subject": derefStrPtr(act.ThreadSubject),
			}
		}
		lastActivity := act.RequestedAt.UTC()
		if act.LastActivityAt != nil && act.LastActivityAt.After(lastActivity) {
			lastActivity = act.LastActivityAt.UTC()
		}
		launched = append(launched, map[string]any{
			"action_id":     act.ActionID,
			"session_id":    act.TargetSessionID,
			"code":          act.TargetCode,
			"role":          act.TargetRole,
			"thread":        threadObj,
			"since":         act.RequestedAt.UTC().Format(time.RFC3339Nano),
			"declared":      act.TargetSessionID != nil && *act.TargetSessionID > 0,
			"last_activity": lastActivity.Format(time.RFC3339Nano),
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

func extractDeclarationMaps(raw []byte) (hostMap, presentMap, missingMap map[string]any) {
	hostMap, presentMap, missingMap, _, _ = extractDeclarationParts(raw)
	return hostMap, presentMap, missingMap
}

func extractDeclarationParts(raw []byte) (hostMap, presentMap, missingMap, missingKindsMap, missingCodesMap map[string]any) {
	if len(raw) == 0 {
		return nil, nil, nil, nil, nil
	}
	var root map[string]any
	if json.Unmarshal(raw, &root) != nil || len(root) == 0 {
		return nil, nil, nil, nil, nil
	}
	hostMap = root
	if nested, ok := root["poste"].(map[string]any); ok {
		hostMap = nested
	} else if nested, ok := root["host"].(map[string]any); ok {
		hostMap = nested
	}
	presentMap, _ = hostMap["present"].(map[string]any)
	if presentMap == nil {
		presentMap, _ = hostMap["presentes"].(map[string]any)
	}
	missingMap, _ = hostMap["missing"].(map[string]any)
	if missingMap == nil {
		missingMap, _ = hostMap["absentes"].(map[string]any)
	}
	missingKindsMap, _ = hostMap["missing_kinds"].(map[string]any)
	missingCodesMap, _ = hostMap["missing_codes"].(map[string]any)
	return hostMap, presentMap, missingMap, missingKindsMap, missingCodesMap
}

func resolveMissingCapabilityKind(key, reason string, missingKinds, missingCodes map[string]any) apiv3.CapabilityAbsenceKind {
	if missingKinds != nil {
		if raw, ok := missingKinds[key].(string); ok {
			if k := apiv3.NormalizeCapabilityAbsenceKind(raw); k != "" {
				return k
			}
		}
	}
	if missingCodes != nil {
		if raw, ok := missingCodes[key].(string); ok {
			if code := apiv3.NormalizeQuotaReadCode(raw); code != "" {
				if code == apiv3.QuotaReadUnmeasured {
					return apiv3.CapabilityUnsupported
				}
				return apiv3.CapabilityUnavailable
			}
		}
	}
	return inferMissingCapabilityKind(reason)
}

func inferMissingCapabilityKind(reason string) apiv3.CapabilityAbsenceKind {
	r := strings.ToLower(strings.TrimSpace(reason))
	if r == "" {
		return apiv3.CapabilityUnavailable
	}
	if strings.Contains(r, "does not implement") ||
		strings.Contains(r, "n'implémente pas") ||
		strings.Contains(r, "not supported") {
		return apiv3.CapabilityUnsupported
	}
	if strings.HasPrefix(r, "not declared") ||
		strings.HasPrefix(r, "session has ended") ||
		strings.HasPrefix(r, "no account attached") ||
		strings.HasPrefix(r, "tool detected") ||
		strings.HasPrefix(r, "tool excluded") ||
		r == "tool_to_confirm" ||
		r == "tool_excluded" ||
		strings.HasPrefix(r, "no connector") ||
		strings.HasPrefix(r, "no deliverer") ||
		strings.HasPrefix(r, "no recent ") ||
		strings.HasPrefix(r, "unreadable ") ||
		strings.Contains(r, "not found") ||
		strings.Contains(r, "unreachable") ||
		strings.Contains(r, "hook missing") ||
		strings.Contains(r, "registry missing") ||
		strings.Contains(r, "rate limit") {
		return apiv3.CapabilityUnavailable
	}
	return apiv3.CapabilityUnsupported
}

func buildPresentCapabilityEntry(key string, rawVal any) map[string]any {
	entry := map[string]any{
		"state":  "yes",
		"kind":   "yes",
		"reason": nil,
		"level":  capabilityLevel(key),
	}
	vm, ok := rawVal.(map[string]any)
	if !ok {
		return entry
	}
	if via := stringFromAnyMap(vm, "via"); via != "" {
		entry["via"] = via
	}
	if rel := normalizeReliability(stringFromAnyMap(vm, "reliability", "fiabilite")); rel != "" {
		entry["reliability"] = rel
	}
	if prec := stringFromAnyMap(vm, "precision"); prec != "" {
		entry["precision"] = prec
	}
	if modes, ok := vm["modes"]; ok && modes != nil {
		entry["modes"] = modes
	}
	return entry
}

func applyCapabilityScopeDeclaration(caps map[string]any, scope string, raw []byte, allowAnyScope bool) (declaredKeys map[string]bool) {
	declaredKeys = make(map[string]bool)
	_, presentMap, missingMap, missingKindsMap, missingCodesMap := extractDeclarationParts(raw)
	for k, rawVal := range presentMap {
		if !allowAnyScope && capabilityLevel(k) != scope {
			continue
		}
		declaredKeys[k] = true
		caps[k] = buildPresentCapabilityEntry(k, rawVal)
	}
	for k, rawVal := range missingMap {
		if !allowAnyScope && capabilityLevel(k) != scope {
			continue
		}
		declaredKeys[k] = true
		reason, _ := rawVal.(string)
		kind := resolveMissingCapabilityKind(k, reason, missingKindsMap, missingCodesMap)
		caps[k] = map[string]any{
			"state":  "no",
			"kind":   string(kind),
			"reason": reason,
			"level":  capabilityLevel(k),
		}
	}
	return declaredKeys
}

func extractCapabilitiesDeclarationMeta(sessionCaps []byte) (declObj any, sourceVal any) {
	hostMap, presentMap, _ := extractDeclarationMaps(sessionCaps)
	if hostMap == nil {
		return nil, nil
	}
	toolVal := stringFromAnyMap(hostMap, "tool", "outil")
	verVal := stringFromAnyMap(hostMap, "version")
	declAt := stringFromAnyMap(hostMap, "declared_at", "declare_le")
	contractVal := hostMap["contract"]
	if contractVal == nil {
		contractVal = hostMap["contrat"]
	}
	if toolVal != "" || verVal != "" || declAt != "" || presentMap != nil || hostMap["missing"] != nil || hostMap["absentes"] != nil {
		declObj = map[string]any{
			"tool":        nullableString(toolVal),
			"version":     nullableString(verVal),
			"contract":    contractVal,
			"declared_at": nullableString(declAt),
		}
		sourceVal = "connector"
	}
	return declObj, sourceVal
}

func buildSessionEffectiveCapabilitiesFull(in effectiveCapabilitiesInput) (map[string]any, any, any) {
	caps := defaultSessionCapabilitiesMap()
	declObj, sourceVal := extractCapabilitiesDeclarationMeta(in.SessionCaps)

	// Ended sessions have zero effective capabilities.
	if in.EndedAt != nil {
		for k := range caps {
			caps[k] = map[string]any{
				"state":  "no",
				"kind":   string(apiv3.CapabilityUnavailable),
				"reason": "session has ended",
				"level":  "session",
			}
		}
		return caps, declObj, sourceVal
	}

	// Apply the 3 parent scopes first: installation, machine, tool_account.
	applyCapabilityScopeDeclaration(caps, "installation", in.InstallationCaps, false)
	applyCapabilityScopeDeclaration(caps, "machine", in.MachineCaps, false)
	if !in.HasAccount {
		for k := range caps {
			if capabilityLevel(k) == "tool_account" {
				caps[k] = map[string]any{
					"state":  "no",
					"kind":   string(apiv3.CapabilityUnavailable),
					"reason": "no account attached to this session",
					"level":  "tool_account",
				}
			}
		}
	} else {
		applyCapabilityScopeDeclaration(caps, "tool_account", in.AccountCaps, false)
	}

	// Apply session-level declaration (also honors any keys explicitly declared on the session row).
	sessionDeclared := applyCapabilityScopeDeclaration(caps, "session", in.SessionCaps, true)

	// Only fall back to connector-inferred push wake when the connector's session
	// declaration did not already settle agora/session.wake.push (preserving
	// explicit wake refusals such as IDE_TURN "receives on the next IDE turn").
	if !sessionDeclared["agora/session.wake.push"] && in.Deliverer != nil && *in.Deliverer == "connector" {
		caps["agora/session.wake.push"] = map[string]any{
			"state":  "yes",
			"kind":   "yes",
			"reason": nil,
			"level":  "session",
		}
	}
	return caps, declObj, sourceVal
}

func buildSessionEffectiveCapabilities(capsRaw []byte, endedAt *time.Time, deliverer *string) (map[string]any, any, any) {
	return buildSessionEffectiveCapabilitiesFull(effectiveCapabilitiesInput{
		SessionCaps: capsRaw,
		EndedAt:     endedAt,
		Deliverer:   deliverer,
	})
}

func capabilityLevel(key string) string {
	switch key {
	case "agora/host.session.spawn", "agora/session.terminate", "agora/session.effort.set", "agora/host.sessions.list", "agora/host.models.list":
		return "installation"
	case "agora/host.fs.browse":
		return "machine"
	case "agora/account.quota.read":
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
