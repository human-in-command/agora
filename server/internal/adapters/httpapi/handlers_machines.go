package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type machinesOverviewIndexes struct {
	machineIDByName           map[string]int64
	choicesByMachine          map[int64]map[string]map[string]string
	ignoredByMachine          map[int64]map[string]bool
	accountIDsByMachine       map[string][]int64
	detectedAccountsByMachine map[string]int
	accountCaps               map[int64][]byte
}

func (idx *machinesOverviewIndexes) chosenState(machineID int64, kind, key string) string {
	if mc := idx.choicesByMachine[machineID]; mc != nil {
		if km := mc[kind]; km != nil {
			if st, ok := km[choiceIndexKey(kind, key)]; ok {
				return st
			}
		}
	}
	return "detected"
}

func (rt *Router) handleMachinesParity(w http.ResponseWriter, r *http.Request) {
	actor, _ := ActorFromContext(r.Context())
	contextMode, err := rt.contextModeParam(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()
	machinesOut := make([]map[string]any, 0)
	allToolAccounts := make([]map[string]any, 0)

	if rt.deps.DB != nil && rt.deps.Machines != nil {
		snap, err := rt.deps.Machines.GetMachinesOverviewSnapshot(r.Context(), actor.PlatformAdmin, actor.UserID)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		// A mark that cannot be read is said so, never shown as absent.
		marksByAccount, err := rt.loadAccountMarks(r.Context(), actor.UserID, actor.PlatformAdmin)
		if err != nil {
			WriteError(w, r, rt.deps.Logger, err)
			return
		}
		machinesOut, allToolAccounts = rt.assembleMachinesOverview(r.Context(), actor, contextMode, now, snap, marksByAccount)
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"vocabulary_version": 2,
		"now":                now.Format(time.RFC3339Nano),
		"machines":           machinesOut,
		"tool_accounts":      allToolAccounts,
	})
}

func (rt *Router) assembleMachinesOverview(ctx context.Context, actor domain.Actor, contextMode string, now time.Time, snap app.MachinesOverviewSnapshot, marksByAccount map[int64]accountMarks) ([]map[string]any, []map[string]any) {
	idx := buildOverviewMachineIndexes(snap)
	allToolAccounts := buildOverviewToolAccounts(now, snap, idx, marksByAccount)

	machinesOut := make([]map[string]any, 0, len(snap.Machines))
	var machIdx *domain.ProjectIndex // loaded on first need, under a context filter
	for _, mr := range snap.Machines {
		detail := snap.DetailsByMachine[mr.ID]
		machinesOut = append(machinesOut, rt.buildMachineOverviewJSON(ctx, actor, contextMode, now, detail, idx, &machIdx))
	}

	rt.applyMachineSessionsSpaceFilter(ctx, actor.UserID, contextMode, machinesOut, snap.AllOpenSessionIDs)
	return machinesOut, allToolAccounts
}

func buildOverviewMachineIndexes(snap app.MachinesOverviewSnapshot) *machinesOverviewIndexes {
	idx := &machinesOverviewIndexes{
		machineIDByName:           make(map[string]int64, len(snap.Machines)),
		choicesByMachine:          make(map[int64]map[string]map[string]string),
		ignoredByMachine:          make(map[int64]map[string]bool),
		accountIDsByMachine:       make(map[string][]int64),
		detectedAccountsByMachine: make(map[string]int),
		accountCaps:               make(map[int64][]byte, len(snap.ToolAccounts)),
	}
	for _, mr := range snap.Machines {
		idx.machineIDByName[mr.Name] = mr.ID
	}
	for _, c := range snap.Choices {
		nk := normalizeInventoryKind(c.Kind)
		ns := normalizeInventoryState(c.State)
		if idx.choicesByMachine[c.MachineID] == nil {
			idx.choicesByMachine[c.MachineID] = make(map[string]map[string]string)
		}
		if idx.choicesByMachine[c.MachineID][nk] == nil {
			idx.choicesByMachine[c.MachineID][nk] = make(map[string]string)
		}
		// Path kinds are indexed by their RepoPathKey: two spellings of one
		// Windows folder are one row, the latest decision wins (ORDER BY).
		idx.choicesByMachine[c.MachineID][nk][choiceIndexKey(nk, c.Key)] = ns
	}
	for _, ig := range snap.IgnoredRepos {
		if idx.ignoredByMachine[ig.MachineID] == nil {
			idx.ignoredByMachine[ig.MachineID] = make(map[string]bool)
		}
		idx.ignoredByMachine[ig.MachineID][domain.RepoPathKey(ig.Key)] = true
	}
	return idx
}

func buildOverviewAccountChoices(rows []ports.OverviewToolAccountChoiceRow) (map[int64]bool, map[int64]bool, map[int64]string) {
	manualOnlyIDs := make(map[int64]bool)
	suspendedIDs := make(map[int64]bool)
	autoPickStates := make(map[int64]string)
	for _, row := range rows {
		switch row.Kind {
		case "suspended":
			if row.State == "confirmed" {
				suspendedIDs[row.ToolAccountID] = true
			}
		case "auto_pick":
			autoPickStates[row.ToolAccountID] = row.State
		default:
			if row.State == "confirmed" {
				manualOnlyIDs[row.ToolAccountID] = true
			}
		}
	}
	return manualOnlyIDs, suspendedIDs, autoPickStates
}

func buildOverviewQuotas(rows []ports.OverviewQuotaRow) (map[int64][]map[string]any, map[int64]*time.Time, []domain.QuotaWindow) {
	quotasByAccount := make(map[int64][]map[string]any)
	latestMeasuredByAccount := make(map[int64]*time.Time)
	var quotaWindows []domain.QuotaWindow
	for _, q := range rows {
		quotaWindows = append(quotaWindows, domain.QuotaWindow{ToolAccountID: q.ToolAccountID, Utilization: q.Utilization, ResetsAt: q.ResetsAt})
		if prev := latestMeasuredByAccount[q.ToolAccountID]; prev == nil || q.MeasuredAt.After(*prev) {
			t := q.MeasuredAt.UTC()
			latestMeasuredByAccount[q.ToolAccountID] = &t
		}
		normRel := normalizeQuotaReliability(q.Reliability)
		unit := "percent"
		winLower := strings.ToLower(q.WindowName)
		if strings.HasPrefix(winLower, "solde") || strings.HasPrefix(winLower, "balance") {
			unit = "amount"
		}
		quotasByAccount[q.ToolAccountID] = append(quotasByAccount[q.ToolAccountID], map[string]any{
			"scope":       q.Scope,
			"window":      normalizeQuotaWindow(q.WindowName),
			"utilization": q.Utilization,
			"unit":        unit,
			"resets_at":   formatTimePtr(q.ResetsAt),
			"measured_at": q.MeasuredAt.UTC().Format(time.RFC3339Nano),
			"source":      q.Source,
			"reliability": normRel,
			"official":    normRel == "official",
			"machine":     derefStrPtr(q.Machine),
		})
	}
	return quotasByAccount, latestMeasuredByAccount, quotaWindows
}

func buildOverviewAliases(rows []ports.OverviewAccountAliasRow) (map[int64][]map[string]any, map[int64]map[string]bool) {
	aliasesByAccount := make(map[int64][]map[string]any)
	aliasMachinesByAccount := make(map[int64]map[string]bool)
	for _, al := range rows {
		aliasesByAccount[al.ToolAccountID] = append(aliasesByAccount[al.ToolAccountID], map[string]any{
			"machine": al.Machine,
			"set_at":  al.SetAt.UTC().Format(time.RFC3339Nano),
			"set_by":  al.SetByUser,
		})
		if aliasMachinesByAccount[al.ToolAccountID] == nil {
			aliasMachinesByAccount[al.ToolAccountID] = make(map[string]bool)
		}
		aliasMachinesByAccount[al.ToolAccountID][al.Machine] = true
	}
	return aliasesByAccount, aliasMachinesByAccount
}

func buildOverviewToolAccounts(now time.Time, snap app.MachinesOverviewSnapshot, idx *machinesOverviewIndexes, marksByAccount map[int64]accountMarks) []map[string]any {
	manualOnlyIDs, suspendedIDs, autoPickStates := buildOverviewAccountChoices(snap.AccountChoices)
	quotasByAccount, latestMeasuredByAccount, quotaWindows := buildOverviewQuotas(snap.Quotas)
	aliasesByAccount, aliasMachinesByAccount := buildOverviewAliases(snap.AccountAliases)

	out := make([]map[string]any, 0, len(snap.ToolAccounts))
	for _, ta := range snap.ToolAccounts {
		idx.accountCaps[ta.ID] = ta.Capabilities
		decl := make(map[string]any)
		if len(ta.Capabilities) > 0 {
			_ = json.Unmarshal(ta.Capabilities, &decl)
		}
		provLabel := stringFromAnyMap(decl, "provider_libelle", "provider_label")
		if provLabel == "" {
			provLabel = providerDisplayLabel(ta.Provider)
		}
		var planVal any
		if p := stringFromAnyMap(decl, "plan"); p != "" {
			planVal = p
		}
		quotaReadable := buildQuotaReadableJSON(decl, latestMeasuredByAccount[ta.ID], now)
		accMachines, mainVal := buildOverviewToolAccountMachines(ta, decl, idx, aliasMachinesByAccount[ta.ID])

		localTo := localMachineFromAccountKey(ta.Key)
		stableID := ta.Key != "" && localTo == nil && !strings.Contains(ta.Key, ":ancien:")
		attachedList := aliasesByAccount[ta.ID]
		if attachedList == nil {
			attachedList = make([]map[string]any, 0)
		}
		quotasList := quotasByAccount[ta.ID]
		if quotasList == nil {
			quotasList = make([]map[string]any, 0)
		}
		cleanDecl := make(map[string]any)
		for k, v := range decl {
			switch k {
			case "identifiant", "identifier", "postes", "machines", "recul", "backoff":
				continue
			}
			cleanDecl[k] = v
		}

		detectedTier := domain.NormalizeBillingTier(domain.BillingTier(ta.BillingTier), ta.Type)
		effectiveTier := domain.EffectiveBillingTier(detectedTier, domain.BillingTier(ta.BillingTierOverride))
		out = append(out, map[string]any{
			"id":                       ta.ID,
			"provider":                 ta.Provider,
			"provider_label":           provLabel,
			"label":                    ta.Label,
			"type":                     ta.Type,
			"billing_tier":             string(effectiveTier),
			"detected_billing_tier":    string(detectedTier),
			"billing_tier_override":    nullableString(ta.BillingTierOverride),
			"effective_billing_tier":   string(effectiveTier),
			"billing_tier_override_at": nullableTime(ta.BillingTierOverrideAt),
			"preferred_tool":           nullableString(ta.PreferredTool),
			"created_at":               ta.CreatedAt.UTC().Format(time.RFC3339Nano),
			"plan":                     planVal,
			"manual_only":              manualOnlyIDs[ta.ID],
			"suspended":                suspendedIDs[ta.ID],
			"auto_pick":                domain.EffectiveAutoPick(autoPickStates[ta.ID], effectiveTier),
			"filling_known": domain.FillingKnown(
				domain.ToolAccount{ID: ta.ID, Provider: ta.Provider, Type: ta.Type, Capabilities: ta.Capabilities},
				quotaWindows,
				now,
			),
			"zdr":               marksByAccount[ta.ID].ZDR.Wire(),
			"supervised":        marksByAccount[ta.ID].Supervised,
			"stable_identifier": stableID,
			"local_to":          localTo,
			"main":              mainVal,
			"quota_readable":    quotaReadable,
			"machines":          accMachines,
			"attached":          attachedList,
			"quotas":            quotasList,
			"declaration":       cleanDecl,
		})
	}
	return out
}

func buildOverviewToolAccountMachines(ta ports.OverviewToolAccountRow, decl map[string]any, idx *machinesOverviewIndexes, aliasMachines map[string]bool) ([]map[string]any, any) {
	postesMap, _ := decl["postes"].(map[string]any)
	if postesMap == nil {
		postesMap, _ = decl["machines"].(map[string]any)
	}
	mainName := stringFromAnyMap(decl, "principale", "main")
	if mainName != "" {
		if _, ok := postesMap[mainName].(map[string]any); !ok {
			mainName = ""
		}
	}
	var mainVal any
	if mainName != "" {
		mainVal = mainName
	}

	mNames := make([]string, 0, len(postesMap))
	for mn := range postesMap {
		mNames = append(mNames, mn)
	}
	sort.Strings(mNames)

	accMachines := make([]map[string]any, 0, len(mNames))
	for _, mn := range mNames {
		pm, ok := postesMap[mn].(map[string]any)
		if !ok {
			continue
		}
		entry, st := buildToolAccountMachineEntry(ta, mn, pm, decl, idx, aliasMachines[mn])
		accMachines = append(accMachines, entry)
		if mainName == "" || mn == mainName {
			idx.accountIDsByMachine[mn] = append(idx.accountIDsByMachine[mn], ta.ID)
			if st == "detected" {
				idx.detectedAccountsByMachine[mn]++
			}
		}
	}
	return accMachines, mainVal
}

func buildToolAccountMachineEntry(ta ports.OverviewToolAccountRow, mn string, pm, decl map[string]any, idx *machinesOverviewIndexes, attached bool) (map[string]any, string) {
	toolsList := make([]string, 0)
	rawTools, _ := pm["outils"].([]any)
	if rawTools == nil {
		rawTools, _ = pm["tools"].([]any)
	}
	for _, rtItem := range rawTools {
		if s, ok := rtItem.(string); ok && s != "" {
			toolsList = append(toolsList, s)
		}
	}
	entryKey := stringFromAnyMap(pm, "cle", "key")
	if entryKey == "" {
		entryKey = ta.Key
	}
	st := normalizeInventoryState(stringFromAnyMap(pm, "etat", "state"))
	if mid, ok := idx.machineIDByName[mn]; ok {
		if mc := idx.choicesByMachine[mid]; mc != nil && mc["tool_account"] != nil {
			if cs, found := mc["tool_account"][entryKey]; found {
				st = cs
			} else if cs, found := mc["tool_account"][strconv.FormatInt(ta.ID, 10)]; found {
				st = cs
			}
		}
	}
	var seenVal, errVal, errCodeVal any
	if v := stringFromAnyMap(pm, "vu_le", "seen_at"); v != "" {
		seenVal = v
	}
	if v := stringFromAnyMap(pm, "erreur", "error"); v != "" {
		errVal = v
	}
	if ec := domain.ExtractMachineErrorCode(pm, decl); ec != "" {
		errCodeVal = string(ec)
	}
	return map[string]any{
		"machine":    mn,
		"tools":      toolsList,
		"seen_at":    seenVal,
		"error":      errVal,
		"error_code": errCodeVal,
		"state":      st,
		"attached":   attached,
	}, st
}

func normalizeInstallationDeclarationModels(declMap map[string]any, tool string) map[string]any {
	descs := make(map[string]any)
	if declMap == nil {
		return descs
	}
	rawList, _ := declMap["models"].([]any)
	if rawList == nil {
		rawList, _ = declMap["modeles"].([]any)
	}
	if len(rawList) == 0 {
		return descs
	}
	normalized := make([]any, 0, len(rawList))
	for _, item := range rawList {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		id := strings.TrimSpace(stringFromAnyMap(m, "id"))
		if id == "" {
			continue
		}
		entry := map[string]any{
			"id": id,
		}
		if def, ok := m["default"].(bool); ok {
			entry["default"] = def
		} else if def, ok := m["defaut"].(bool); ok {
			entry["default"] = def
		}
		if w, ok := m["window"]; ok && w != nil {
			entry["window"] = w
		} else if w, ok := m["fenetre"]; ok && w != nil {
			entry["window"] = w
		}
		normalized = append(normalized, entry)
		descs[id] = map[string]any{
			"rank": domain.ModelRank(tool, id),
		}
	}
	if len(normalized) > 0 {
		declMap["models"] = normalized
	}
	return descs
}
