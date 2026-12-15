package httpapi

import (
	"context"
	"strings"
	"time"

	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

func (rt *Router) buildMachineOpenSessionsJSON(
	ctx context.Context,
	mr ports.OverviewMachineRow,
	now time.Time,
	sessions []ports.OverviewMachineSessionRow,
	instRes machineInstallationsResult,
	accountCaps map[int64][]byte,
) []map[string]any {
	sOut := make([]map[string]any, 0, len(sessions))
	if len(sessions) == 0 && rt.deps.Orchestration == nil {
		return sOut
	}
	sids := make([]int64, 0, len(sessions))
	for _, sr := range sessions {
		sids = append(sids, sr.SessionID)
	}
	var presences map[int64]ports.SessionPresence
	if rt.deps.Orchestration != nil {
		presences = rt.deps.Orchestration.GetSessionPresences(ctx, sids)
	}
	for slotIdx, sr := range sessions {
		var presPtr *ports.SessionPresence
		if p, ok := presences[sr.SessionID]; ok {
			cp := p
			presPtr = &cp
		}
		sOut = append(sOut, buildMachineOpenSessionItem(mr, now, slotIdx, sr, presPtr, instRes, accountCaps))
	}
	return sOut
}

func buildMachineOpenSessionItem(
	mr ports.OverviewMachineRow,
	now time.Time,
	slotIdx int,
	sr ports.OverviewMachineSessionRow,
	presPtr *ports.SessionPresence,
	instRes machineInstallationsResult,
	accountCaps map[int64][]byte,
) map[string]any {
	liveState := deriveSessionLiveState(now, nil, sr.Deliverer, sr.HeartbeatAt, presPtr)
	var inTurn *bool
	var presVal, presNote any
	var presAt *time.Time
	if presPtr != nil {
		inTurn = presPtr.InTurn
		if presPtr.Presence != "" {
			presVal = presPtr.Presence
		}
		if presPtr.PresenceNote != "" {
			presNote = presPtr.PresenceNote
		}
		presAt = presPtr.PresenceAt
	}
	hasDeliverer := sr.Deliverer != nil && *sr.Deliverer == "connector"
	wakeupReason := "no active push deliverer"
	if hasDeliverer {
		wakeupReason = "delivered by connector"
	}
	// What the session can do, from the declarations of its connector: its own,
	// its tool's on this machine, the machine's and its account's.
	toolKey := strings.ToLower(sr.AgentType)
	accID := derefInt64Ptr(sr.ToolAccountID)
	if accID == 0 {
		accID = instRes.instAccountByTool[toolKey]
	}
	accCaps, hasAccount := accountCaps[accID]
	caps, declObj, sourceVal := buildSessionEffectiveCapabilitiesFull(effectiveCapabilitiesInput{
		SessionCaps:      sr.Capabilities,
		InstallationCaps: instRes.instCapsByTool[toolKey],
		MachineCaps:      mr.Capabilities,
		AccountCaps:      accCaps,
		HasAccount:       hasAccount,
		Deliverer:        sr.Deliverer,
	})
	if declObj != nil {
		// Its connector did speak: what is left unsaid is not its absence.
		for _, v := range caps {
			if c, ok := v.(map[string]any); ok && c["reason"] == "not declared: no active connector" {
				c["reason"] = "not declared"
			}
		}
	}
	return map[string]any{
		"session_id":         sr.SessionID,
		"code":               sr.Code,
		"handle":             sr.Handle,
		"agent_type":         sr.AgentType,
		"wake_mode":          sr.WakeMode,
		"wakeup":             map[string]any{"mode": sr.WakeMode, "source": "declaration", "yes": hasDeliverer, "reason": wakeupReason},
		"waiting":            nil,
		"vocabulary_version": 2,
		"declaration":        declObj,
		"source":             sourceVal,
		"capabilities":       caps,
		"metrics": buildSessionMetricsView(now, SessionMetricsInput{
			Model:          sr.Model,
			AgentType:      sr.AgentType,
			ContextUsed:    sr.ContextUsed,
			ContextMax:     sr.ContextMax,
			Nature:         sr.Nature,
			State:          sr.MetricState,
			Reason:         sr.MetricReason,
			MeasuredAt:     sr.MeasuredAt,
			MeasuredFor:    sr.MeasuredFor,
			InTurn:         inTurn,
			LastSeenAt:     &sr.LastSeenAt,
			DeclaredModels: lookupDeclaredModelsForSession(instRes.instModels, mr.ID, sr.AgentType),
		}),
		"role":            nullableString(sr.Role),
		"repo":            sr.Repo,
		"adapter":         sr.Adapter,
		"color_slot":      slotIdx,
		"color_hex":       nil,
		"name":            sr.AgentName,
		"machine":         mr.Name,
		"state":           liveState,
		"presence":        presVal,
		"presence_note":   presNote,
		"presence_at":     nullableTime(presAt),
		"started_at":      sr.StartedAt.UTC().Format(time.RFC3339Nano),
		"last_seen_at":    sr.LastSeenAt.UTC().Format(time.RFC3339Nano),
		"tool_account_id": sr.ToolAccountID,
		"provider":        nullableString(sr.AccountProvider),
		"account_label":   nullableString(sr.AccountLabel),
		"model":           sr.Model,
		"shell":           sr.Shell,
	}
}

func buildMachineCapabilitiesJSON(machDecl map[string]any) any {
	var capsObj any = map[string]any{
		"agora/host.fs.browse": map[string]any{
			"state":  "no",
			"kind":   string(apiv3.CapabilityUnavailable),
			"reason": "no connector on this host",
			"level":  "machine",
		},
	}
	if machDecl == nil {
		return capsObj
	}
	mCaps := make(map[string]any)
	pres, _ := machDecl["presentes"].(map[string]any)
	if pres == nil {
		pres, _ = machDecl["present"].(map[string]any)
	}
	abs, _ := machDecl["absentes"].(map[string]any)
	if abs == nil {
		abs, _ = machDecl["missing"].(map[string]any)
	}
	missingKinds, _ := machDecl["missing_kinds"].(map[string]any)
	missingCodes, _ := machDecl["missing_codes"].(map[string]any)
	for cid, rawVal := range pres {
		entry := buildPresentCapabilityEntry(cid, rawVal)
		entry["level"] = "machine"
		mCaps[cid] = entry
	}
	for cid, why := range abs {
		if _, exists := mCaps[cid]; !exists {
			reason, _ := why.(string)
			kind := resolveMissingCapabilityKind(cid, reason, missingKinds, missingCodes)
			mCaps[cid] = map[string]any{
				"state":  "no",
				"kind":   string(kind),
				"reason": why,
				"level":  "machine",
			}
		}
	}
	if len(mCaps) > 0 {
		return mCaps
	}
	return capsObj
}

func (rt *Router) applyMachineSessionsSpaceFilter(
	ctx context.Context,
	userID int64,
	contextMode string,
	machinesOut []map[string]any,
	allSessIDs []int64,
) {
	if allSessIDs == nil {
		allSessIDs = make([]int64, 0)
	}
	sessSpaces := rt.loadSessionSpaces(ctx, userID, allSessIDs)
	for _, m := range machinesOut {
		if sList, ok := m["sessions"].([]map[string]any); ok {
			for _, s := range sList {
				sid, _ := s["session_id"].(int64)
				setItemSpaces(s, sessSpaces[sid])
			}
			// Space filter: sessions outside the selected space are absent.
			m["sessions"] = keepContextItems(sList, contextMode)
		}
	}
}

func buildInventoryToolsJSON(
	machineID int64,
	invRaw map[string]any,
	instRes machineInstallationsResult,
	idx *machinesOverviewIndexes,
) ([]map[string]any, int) {
	invTools := make([]map[string]any, 0)
	rawTools, okTools := invRaw["tools"].([]any)
	if !okTools {
		rawTools, okTools = invRaw["outils"].([]any)
	}
	if !okTools {
		return invTools, 0
	}
	confirmCount := 0
	for _, item := range rawTools {
		tm, ok := item.(map[string]any)
		if !ok {
			continue
		}
		tName := stringFromAnyMap(tm, "tool", "outil")
		st := idx.chosenState(machineID, "tool", tName)
		installed, okInst := tm["installed"].(bool)
		if !okInst {
			installed, _ = tm["installe"].(bool)
		}
		if st == "detected" && installed && !instRes.absentTools[tName] {
			confirmCount++
		}
		invTools = append(invTools, map[string]any{
			"tool":           tName,
			"state":          st,
			"installed":      installed,
			"version":        tm["version"],
			"source_version": tm["source_version"],
			"family":         toolFamilyName(tName),
			"level":          instRes.instLevelByTool[tName],
			"deprecated":     false,
		})
	}
	return invTools, confirmCount
}

func buildInventoryRootsJSON(
	machineID int64,
	invRaw map[string]any,
	idx *machinesOverviewIndexes,
) ([]map[string]any, int) {
	invRoots := make([]map[string]any, 0)
	rawRoots, okRoots := invRaw["roots"].([]any)
	if !okRoots {
		rawRoots, okRoots = invRaw["racines"].([]any)
	}
	if !okRoots {
		return invRoots, 0
	}
	confirmCount := 0
	for _, item := range rawRoots {
		rm, ok := item.(map[string]any)
		if !ok {
			continue
		}
		rPath := stringFromAnyMap(rm, "path", "chemin")
		st := idx.chosenState(machineID, "root", rPath)
		if st == "detected" {
			confirmCount++
		}
		invRoots = append(invRoots, map[string]any{
			"path":      rPath,
			"state":     st,
			"trust_new": idx.chosenState(machineID, "trusted_root", rPath) == "confirmed",
		})
	}
	return invRoots, confirmCount
}

func buildInventoryAccountsJSON(invRaw map[string]any) []map[string]any {
	invAccounts := make([]map[string]any, 0)
	rawAccs, okAccs := invRaw["accounts"].([]any)
	if !okAccs {
		rawAccs, okAccs = invRaw["comptes"].([]any)
	}
	if !okAccs {
		return invAccounts
	}
	for _, item := range rawAccs {
		am, ok := item.(map[string]any)
		if !ok {
			continue
		}
		lbl := am["label"]
		if lbl == nil {
			lbl = am["libelle"]
		}
		stabID := am["stable_identifier"]
		if stabID == nil {
			stabID = am["identifiant_stable"]
		}
		invAccounts = append(invAccounts, map[string]any{
			"provider":          stringFromAnyMap(am, "provider", "fournisseur"),
			"label":             lbl,
			"state":             normalizeInventoryState(stringFromAnyMap(am, "state", "etat")),
			"stable_identifier": stabID,
		})
	}
	return invAccounts
}
