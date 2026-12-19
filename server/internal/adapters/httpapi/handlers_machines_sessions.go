package httpapi

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"odea/server/internal/domain"
	"odea/server/internal/ports"
	"odea/shared/apiv3"
)

func (rt *Router) buildMachineOpenSessionsJSON(
	ctx context.Context,
	mr ports.OverviewMachineRow,
	now time.Time,
	sessions []ports.OverviewMachineSessionRow,
	instRes machineInstallationsResult,
	accountCaps map[int64][]byte,
) []machineSessionItemJSON {
	sOut := make([]machineSessionItemJSON, 0, len(sessions))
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
) machineSessionItemJSON {
	liveState := deriveSessionLiveState(now, nil, sr.Deliverer, sr.HeartbeatAt, presPtr)
	var inTurn *bool
	var presVal, presNote *string
	var presAt *time.Time
	if presPtr != nil {
		inTurn = presPtr.InTurn
		if presPtr.Presence != "" {
			presVal = &presPtr.Presence
		}
		if presPtr.PresenceNote != "" {
			presNote = &presPtr.PresenceNote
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
	var capsAny any = caps
	if declObj != nil {
		// Its connector did speak: what is left unsaid is not its absence.
		capsAny = rewriteCapabilityReasonNotDeclared(caps)
	}
	return machineSessionItemJSON{
		SessionID:         sr.SessionID,
		Code:              sr.Code,
		Handle:            sr.Handle,
		AgentType:         sr.AgentType,
		WakeMode:          sr.WakeMode,
		Wakeup:            machineWakeupJSON{Mode: sr.WakeMode, Source: "declaration", Yes: hasDeliverer, Reason: wakeupReason},
		Waiting:           nil,
		VocabularyVersion: 2,
		Declaration:       declObj,
		Source:            sourceVal,
		Capabilities:      capsAny,
		Metrics: buildSessionMetricsView(now, SessionMetricsInput{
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
		Role:          nullableString(sr.Role),
		Repo:          sr.Repo,
		Adapter:       sr.Adapter,
		ColorSlot:     slotIdx,
		ColorHex:      nil,
		Name:          sr.AgentName,
		Machine:       mr.Name,
		State:         liveState,
		Presence:      presVal,
		PresenceNote:  presNote,
		PresenceAt:    nullableTime(presAt),
		StartedAt:     sr.StartedAt.UTC().Format(time.RFC3339Nano),
		LastSeenAt:    sr.LastSeenAt.UTC().Format(time.RFC3339Nano),
		ToolAccountID: sr.ToolAccountID,
		Provider:      nullableString(sr.AccountProvider),
		AccountLabel:  nullableString(sr.AccountLabel),
		Model:         sr.Model,
		Shell:         sr.Shell,
	}
}

func buildMachineCapabilitiesJSON(machDecl map[string]json.RawMessage) any {
	defaultCaps := map[string]capabilityEntryJSON{
		"odea/host.fs.browse": {
			State:  "no",
			Kind:   string(apiv3.CapabilityUnavailable),
			Reason: json.RawMessage("null"), ReasonCode: ptrOf(string(domain.NoticeNoConnectorHost)),
			Level: "machine",
		},
	}
	if machDecl == nil {
		return defaultCaps
	}
	pres := rawSubMap(machDecl, "presentes", "present")
	abs := rawSubMap(machDecl, "absentes", "missing")
	missingKinds := rawSubMap(machDecl, "missing_kinds")
	missingCodes := rawSubMap(machDecl, "missing_codes")
	mCaps := make(map[string]capabilityEntryJSON)
	for cid, rawVal := range pres {
		entry := buildPresentCapabilityEntryFromRaw(cid, rawVal)
		entry.Level = "machine"
		mCaps[cid] = entry
	}
	for cid, whyRaw := range abs {
		if _, exists := mCaps[cid]; !exists {
			var reason string
			_ = json.Unmarshal(whyRaw, &reason)
			kind := resolveMissingCapabilityKindFromRaw(cid, reason, missingKinds, missingCodes)
			mCaps[cid] = missingCapabilityEntry(string(kind), whyRaw, "machine")
		}
	}
	if len(mCaps) > 0 {
		return mCaps
	}
	return defaultCaps
}

func (rt *Router) applyMachineSessionsSpaceFilter(
	ctx context.Context,
	userID int64,
	contextMode string,
	machinesOut []machineOverviewJSON,
	allSessIDs []int64,
) {
	if allSessIDs == nil {
		allSessIDs = make([]int64, 0)
	}
	sessSpaces := rt.loadSessionSpaces(ctx, userID, allSessIDs)
	for i := range machinesOut {
		for j := range machinesOut[i].Sessions {
			sid := machinesOut[i].Sessions[j].SessionID
			setSessionItemSpaces(&machinesOut[i].Sessions[j], sessSpaces[sid])
		}
		// Space filter: sessions outside the selected space are absent.
		machinesOut[i].Sessions = keepContextSessions(machinesOut[i].Sessions, contextMode)
	}
}

func buildInventoryToolsJSON(
	machineID int64,
	invRaw map[string]json.RawMessage,
	instRes machineInstallationsResult,
	idx *machinesOverviewIndexes,
) ([]inventoryToolJSON, int) {
	invTools := make([]inventoryToolJSON, 0)
	rawTools, okTools := rawMessageList(invRaw, "tools")
	if !okTools {
		rawTools, okTools = rawMessageList(invRaw, "outils")
	}
	if !okTools {
		return invTools, 0
	}
	confirmCount := 0
	for _, item := range rawTools {
		var tm map[string]json.RawMessage
		if json.Unmarshal(item, &tm) != nil || tm == nil {
			continue
		}
		tName := stringFromRawMap(tm, "tool", "outil")
		st := idx.chosenState(machineID, "tool", tName)
		var installed bool
		installedSet := false
		if rawInst, ok := tm["installed"]; ok && string(rawInst) != "null" {
			if json.Unmarshal(rawInst, &installed) == nil {
				installedSet = true
			}
		}
		if !installedSet {
			if rawInst, ok := tm["installe"]; ok {
				_ = json.Unmarshal(rawInst, &installed)
			}
		}
		if st == "detected" && installed && !instRes.absentTools[tName] {
			confirmCount++
		}
		invTools = append(invTools, inventoryToolJSON{
			Tool:          tName,
			State:         st,
			Installed:     installed,
			Version:       tm["version"],
			SourceVersion: tm["source_version"],
			Family:        toolFamilyName(tName),
			Level:         instRes.instLevelByTool[tName],
			Deprecated:    false,
		})
	}
	return invTools, confirmCount
}

func buildInventoryRootsJSON(
	machineID int64,
	invRaw map[string]json.RawMessage,
	idx *machinesOverviewIndexes,
) ([]inventoryRootJSON, int) {
	invRoots := make([]inventoryRootJSON, 0)
	rawRoots, okRoots := rawMessageList(invRaw, "roots")
	if !okRoots {
		rawRoots, okRoots = rawMessageList(invRaw, "racines")
	}
	if !okRoots {
		return invRoots, 0
	}
	confirmCount := 0
	for _, item := range rawRoots {
		var rm map[string]json.RawMessage
		if json.Unmarshal(item, &rm) != nil || rm == nil {
			continue
		}
		rPath := stringFromRawMap(rm, "path", "chemin")
		st := idx.chosenState(machineID, "root", rPath)
		if st == "detected" {
			confirmCount++
		}
		invRoots = append(invRoots, inventoryRootJSON{
			Path:     rPath,
			State:    st,
			TrustNew: idx.chosenState(machineID, "trusted_root", rPath) == "confirmed",
		})
	}
	return invRoots, confirmCount
}

func buildInventoryAccountsJSON(invRaw map[string]json.RawMessage) []inventoryAccountJSON {
	invAccounts := make([]inventoryAccountJSON, 0)
	rawAccs, okAccs := rawMessageList(invRaw, "accounts")
	if !okAccs {
		rawAccs, okAccs = rawMessageList(invRaw, "comptes")
	}
	if !okAccs {
		return invAccounts
	}
	for _, item := range rawAccs {
		var am map[string]json.RawMessage
		if json.Unmarshal(item, &am) != nil || am == nil {
			continue
		}
		lbl, hasLbl := am["label"]
		if !hasLbl || string(lbl) == "null" {
			lbl = am["libelle"]
		}
		stabID, hasStab := am["stable_identifier"]
		if !hasStab || string(stabID) == "null" {
			stabID = am["identifiant_stable"]
		}
		invAccounts = append(invAccounts, inventoryAccountJSON{
			Provider:         stringFromRawMap(am, "provider", "fournisseur"),
			Label:            lbl,
			State:            normalizeInventoryState(stringFromRawMap(am, "state", "etat")),
			StableIdentifier: stabID,
		})
	}
	return invAccounts
}
