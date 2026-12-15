package httpapi

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type overviewRepoAccum struct {
	key   string
	path  string
	name  string
	tools map[string]bool
}

type machineInstallationsResult struct {
	instsOut          []map[string]any
	instModels        map[machineToolKey][]DeclaredModelWindow
	instLevelByTool   map[string]int
	instCapsByTool    map[string][]byte
	instAccountByTool map[string]int64
	absentTools       map[string]bool
	maxMeasuredAt     *time.Time
	reposByKey        map[string]*overviewRepoAccum
}

func (rt *Router) buildMachineOverviewJSON(
	ctx context.Context,
	actor domain.Actor,
	contextMode string,
	now time.Time,
	detail app.MachineOverviewDetail,
	idx *machinesOverviewIndexes,
	machIdx **domain.ProjectIndex,
) map[string]any {
	mr := detail.Machine
	var machDecl map[string]any
	if len(mr.Capabilities) > 0 {
		_ = json.Unmarshal(mr.Capabilities, &machDecl)
	}
	roots := detail.ConfirmedRoots
	if roots == nil {
		roots = make([]string, 0)
	}

	instRes := buildMachineInstallationsAndRepos(mr.ID, detail.Installations, idx)
	// Access cut: the machine had a token and has none left, so it cannot call
	// Odea until someone reconnects it.
	accessCut := detail.TokenActivity.AccessCut
	instRes.maxMeasuredAt = newestTime(instRes.maxMeasuredAt, detail.TokenActivity.LastUsedAt)

	reposOut, reposToCheck, missingRepos := rt.buildMachineRepositories(ctx, actor.UserID, mr.ID, contextMode, instRes.reposByKey, idx, machIdx)
	connectorObj, inventoryObj, toConfirmCount := buildMachineConnectorAndInventory(
		mr.ID, mr.Name, machDecl, accessCut, instRes.maxMeasuredAt, now, instRes, idx,
	)
	sOut := rt.buildMachineOpenSessionsJSON(ctx, mr, now, detail.OpenSessions, instRes, idx.accountCaps)

	var sysObj any
	if len(mr.System) > 0 {
		_ = json.Unmarshal(mr.System, &sysObj)
	}
	capsObj := buildMachineCapabilitiesJSON(machDecl)

	machAccountIDs := idx.accountIDsByMachine[mr.Name]
	if machAccountIDs == nil {
		machAccountIDs = make([]int64, 0)
	}

	// `mine`: the caller owns the machine, so its inventory choices are theirs to
	// make (POST /api/v3/ui/machines/choices only accepts the owner). The platform
	// administrator also sees other people's machines: `owner` names their owner.
	mine := mr.OwnerUserID == actor.UserID
	machineOut := map[string]any{
		"id":                    mr.ID,
		"machine":               mr.Name,
		"mine":                  mine,
		"kind":                  mr.Kind,
		"system":                sysObj,
		"connector":             connectorObj,
		"access_cut":            accessCut,
		"capabilities":          capsObj,
		"roots":                 roots,
		"inventory":             inventoryObj,
		"installations":         instRes.instsOut,
		"sessions":              sOut,
		"repositories":          reposOut,
		"missing_repositories":  missingRepos,
		"repositories_to_check": reposToCheck,
		"to_confirm":            toConfirmCount,
		"tool_accounts":         machAccountIDs,
	}
	if !mine {
		machineOut["owner"] = mr.OwnerLogin
	} else if actor.Kind == domain.ActorOperator {
		machineOut["launches_elsewhere"] = mr.LaunchesElsewhere
	}
	return machineOut
}

func buildMachineInstallationsAndRepos(
	machineID int64,
	installations []ports.OverviewInstallationRow,
	idx *machinesOverviewIndexes,
) machineInstallationsResult {
	res := machineInstallationsResult{
		instsOut:          make([]map[string]any, 0),
		instModels:        make(map[machineToolKey][]DeclaredModelWindow),
		instLevelByTool:   make(map[string]int),
		instCapsByTool:    make(map[string][]byte),
		instAccountByTool: make(map[string]int64),
		absentTools:       make(map[string]bool),
		reposByKey:        make(map[string]*overviewRepoAccum),
	}
	for _, inst := range installations {
		res.maxMeasuredAt = newestTime(res.maxMeasuredAt, inst.MeasuredAt)
		res.instCapsByTool[strings.ToLower(inst.Tool)] = inst.Capabilities
		if inst.ToolAccountID != nil {
			res.instAccountByTool[strings.ToLower(inst.Tool)] = *inst.ToolAccountID
		}
		var declMap map[string]any
		if len(inst.Capabilities) > 0 {
			_ = json.Unmarshal(inst.Capabilities, &declMap)
			if dm := parseInstallationModelsFromCaps(inst.Capabilities); len(dm) > 0 {
				res.instModels[machineToolKey{machineID: machineID, tool: strings.ToLower(inst.Tool)}] = dm
			}
		}
		instState := idx.chosenState(machineID, "tool", inst.Tool)
		if declMap != nil {
			if rawSt := stringFromAnyMap(declMap, "etat", "state"); rawSt == "absent" {
				instState = "absent"
				res.absentTools[inst.Tool] = true
			}
		}
		lvl, instCapsOut := collectInstallationDecl(inst.Tool, instState, declMap, res.reposByKey)
		res.instLevelByTool[inst.Tool] = lvl
		modelDescs := normalizeInstallationDeclarationModels(declMap, inst.Tool)
		res.instsOut = append(res.instsOut, map[string]any{
			"id":                 inst.ID,
			"tool":               inst.Tool,
			"version":            inst.Version,
			"state":              instState,
			"tool_account_id":    inst.ToolAccountID,
			"capabilities":       instCapsOut,
			"declaration":        declMap,
			"agora_model":        nil,
			"model_descriptions": modelDescs,
			"measured_at":        nullableTime(inst.MeasuredAt),
			"tested_min_version": inst.TestedMinVersion,
			"tested_max_version": inst.TestedMaxVersion,
			"compat_status":      inst.CompatStatus,
			"family":             toolFamilyName(inst.Tool),
			"level":              lvl,
			"deprecated":         false,
		})
	}
	// Include repositories present in inventory_choices even if not currently declared.
	if mc := idx.choicesByMachine[machineID]; mc != nil {
		for key := range mc["repository"] {
			if _, exists := res.reposByKey[key]; !exists {
				res.reposByKey[key] = &overviewRepoAccum{
					key:   key,
					path:  key,
					name:  repoBaseName(key),
					tools: make(map[string]bool),
				}
			}
		}
	}
	return res
}

func collectInstallationDecl(
	tool, instState string,
	declMap map[string]any,
	reposByKey map[string]*overviewRepoAccum,
) (int, map[string]any) {
	// Compute level (spawn=4, terminate=2) and collect declared repositories.
	lvl := 0
	instCapsOut := make(map[string]any)
	if declMap == nil {
		return lvl, instCapsOut
	}
	pres, _ := declMap["presentes"].(map[string]any)
	if pres == nil {
		pres, _ = declMap["present"].(map[string]any)
	}
	abs, _ := declMap["absentes"].(map[string]any)
	if abs == nil {
		abs, _ = declMap["missing"].(map[string]any)
	}
	missingKinds, _ := declMap["missing_kinds"].(map[string]any)
	missingCodes, _ := declMap["missing_codes"].(map[string]any)
	for cid, rawVal := range pres {
		instCapsOut[cid] = buildPresentCapabilityEntry(cid, rawVal)
		switch cid {
		case "agora/host.session.spawn":
			lvl += 4
		case "agora/session.terminate":
			lvl += 2
		}
	}
	for cid, why := range abs {
		if _, exists := instCapsOut[cid]; !exists {
			reason, _ := why.(string)
			kind := resolveMissingCapabilityKind(cid, reason, missingKinds, missingCodes)
			instCapsOut[cid] = map[string]any{
				"state":  "no",
				"kind":   string(kind),
				"reason": why,
				"level":  capabilityLevel(cid),
			}
		}
	}
	if instState != "excluded" && instState != "absent" {
		collectInstallationRepos(tool, declMap, reposByKey)
	}
	return lvl, instCapsOut
}

func collectInstallationRepos(tool string, declMap map[string]any, reposByKey map[string]*overviewRepoAccum) {
	rawDeps := firstInstallationRepoList(declMap)
	for _, item := range rawDeps {
		dm, ok := item.(map[string]any)
		if !ok {
			continue
		}
		rawPath := stringFromAnyMap(dm, "chemin", "path")
		key := domain.RepoPathKey(rawPath)
		if key == "" {
			continue
		}
		acc := reposByKey[key]
		if acc == nil {
			rName := stringFromAnyMap(dm, "nom", "name")
			if rName == "" {
				rName = repoBaseName(key)
			}
			acc = &overviewRepoAccum{
				key:   key,
				path:  rawPath,
				name:  rName,
				tools: make(map[string]bool),
			}
			reposByKey[key] = acc
		}
		acc.tools[tool] = true
	}
}

func firstInstallationRepoList(declMap map[string]any) []any {
	for _, key := range []string{"depots_detail", "repositories_detail", "repositories", "depots"} {
		if raw, ok := declMap[key].([]any); ok && raw != nil {
			return raw
		}
	}
	return nil
}

func (rt *Router) buildMachineRepositories(
	ctx context.Context,
	userID, machineID int64,
	contextMode string,
	reposByKey map[string]*overviewRepoAccum,
	idx *machinesOverviewIndexes,
	machIdx **domain.ProjectIndex,
) ([]map[string]any, int, int) {
	repoKeys := make([]string, 0, len(reposByKey))
	for k := range reposByKey {
		repoKeys = append(repoKeys, k)
	}
	sort.Strings(repoKeys)

	trustedRootsMap := map[string]string{}
	if mc := idx.choicesByMachine[machineID]; mc != nil && mc["trusted_root"] != nil {
		trustedRootsMap = mc["trusted_root"]
	}

	reposOut := make([]map[string]any, 0, len(repoKeys))
	reposToCheck := 0
	missingRepos := 0
	for _, key := range repoKeys {
		acc := reposByKey[key]
		// The Work / Personal filter: a repository of the other context's project is
		// absent, and counts nowhere (to check, missing).
		if !rt.isMachineRepoVisibleInContext(ctx, userID, machineID, contextMode, acc, machIdx) {
			continue
		}
		tList := sortedMapKeys(acc.tools)
		st := idx.chosenState(machineID, "repository", key)
		underRoot := findTrustedRootForRepo(key, trustedRootsMap)
		checked := st == "confirmed" || (st != "excluded" && underRoot != nil)
		declared := len(tList) > 0
		ignored := idx.ignoredByMachine[machineID][key]
		missing := st == "confirmed" && !declared
		if declared && !checked && !ignored {
			reposToCheck++
		}
		if missing {
			missingRepos++
		}
		reposOut = append(reposOut, map[string]any{
			"key":        key,
			"path":       acc.path,
			"name":       acc.name,
			"tools":      tList,
			"state":      st,
			"checked":    checked,
			"under_root": underRoot,
			"declared":   declared,
			"ignored":    ignored,
			"missing":    missing,
		})
	}
	return reposOut, reposToCheck, missingRepos
}

func (rt *Router) isMachineRepoVisibleInContext(
	ctx context.Context,
	userID, machineID int64,
	contextMode string,
	acc *overviewRepoAccum,
	machIdx **domain.ProjectIndex,
) bool {
	if contextMode == domain.SpaceKeyAll {
		return true
	}
	if *machIdx == nil {
		*machIdx = rt.loadProjectIndex(ctx, userID)
	}
	var set domain.SpaceSet
	if p, ok := (*machIdx).Resolve(domain.SessionProjectInput{
		CWD: acc.path, AgentRepo: acc.name, MachineID: machineID,
	}); ok {
		set = domain.SpaceSet{
			Keys:      domain.UnionSpaceKeys([][]string{p.Spaces}),
			AllSpaces: p.AllSpaces,
		}
	}
	return domain.SpaceSetVisible(set, contextMode)
}

func findTrustedRootForRepo(key string, trustedRootsMap map[string]string) any {
	for rk, rv := range trustedRootsMap {
		if rv == "confirmed" && domain.UnderRootPath(key, rk) {
			return rk
		}
	}
	return nil
}

func sortedMapKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func buildMachineConnectorAndInventory(
	machineID int64,
	machineName string,
	machDecl map[string]any,
	accessCut bool,
	maxMeasuredAt *time.Time,
	now time.Time,
	instRes machineInstallationsResult,
	idx *machinesOverviewIndexes,
) (any, any, int) {
	var connectorObj any
	var inventoryObj any
	toConfirmCount := idx.detectedAccountsByMachine[machineName]
	if machDecl == nil {
		return connectorObj, inventoryObj, toConfirmCount
	}

	co, _ := machDecl["connecteur"].(map[string]any)
	if co == nil {
		co, _ = machDecl["connector"].(map[string]any)
	}
	alive := !accessCut && connectorAlive(maxMeasuredAt, now)
	contractVal := machDecl["contract"]
	if contractVal == nil {
		contractVal = machDecl["contrat"]
	}
	declaredAtVal := machDecl["declared_at"]
	if declaredAtVal == nil {
		declaredAtVal = machDecl["declare_le"]
	}
	connectorObj = map[string]any{
		"version":     stringFromAnyMap(co, "version"),
		"fingerprint": stringFromAnyMap(co, "fingerprint", "empreinte"),
		"contract":    contractVal,
		"declared_at": declaredAtVal,
		"seen_at":     nullableTime(maxMeasuredAt),
		"alive":       alive,
	}

	invRaw, hasInv := machDecl["inventory"].(map[string]any)
	if !hasInv {
		invRaw, hasInv = machDecl["inventaire"].(map[string]any)
	}
	if hasInv {
		invTools, toolConfirm := buildInventoryToolsJSON(machineID, invRaw, instRes, idx)
		invRoots, rootConfirm := buildInventoryRootsJSON(machineID, invRaw, idx)
		invAccounts := buildInventoryAccountsJSON(invRaw)
		toConfirmCount += toolConfirm + rootConfirm
		inventoryObj = map[string]any{
			"tools":         invTools,
			"roots":         invRoots,
			"tool_accounts": invAccounts,
		}
	}
	return connectorObj, inventoryObj, toConfirmCount
}
