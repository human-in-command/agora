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
	instsOut          []machineInstallationJSON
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
) machineOverviewJSON {
	mr := detail.Machine
	var machDecl map[string]json.RawMessage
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
	out := machineOverviewJSON{
		ID:                  mr.ID,
		Machine:             mr.Name,
		Mine:                mine,
		Kind:                mr.Kind,
		System:              sysObj,
		Connector:           connectorObj,
		AccessCut:           accessCut,
		Capabilities:        capsObj,
		Roots:               roots,
		Inventory:           inventoryObj,
		Installations:       instRes.instsOut,
		Sessions:            sOut,
		Repositories:        reposOut,
		MissingRepositories: missingRepos,
		RepositoriesToCheck: reposToCheck,
		ToConfirm:           toConfirmCount,
		ToolAccounts:        machAccountIDs,
	}
	if !mine {
		owner := mr.OwnerLogin
		out.Owner = &owner
	} else if actor.Kind == domain.ActorOperator {
		launches := mr.LaunchesElsewhere
		out.LaunchesElsewhere = &launches
	}
	return out
}

func buildMachineInstallationsAndRepos(
	machineID int64,
	installations []ports.OverviewInstallationRow,
	idx *machinesOverviewIndexes,
) machineInstallationsResult {
	res := machineInstallationsResult{
		instsOut:          make([]machineInstallationJSON, 0),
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
		var declMap map[string]json.RawMessage
		if len(inst.Capabilities) > 0 {
			_ = json.Unmarshal(inst.Capabilities, &declMap)
			if dm := parseInstallationModelsFromCaps(inst.Capabilities); len(dm) > 0 {
				res.instModels[machineToolKey{machineID: machineID, tool: strings.ToLower(inst.Tool)}] = dm
			}
		}
		instState := idx.chosenState(machineID, "tool", inst.Tool)
		if declMap != nil {
			if rawSt := stringFromRawMap(declMap, "etat", "state"); rawSt == "absent" {
				instState = "absent"
				res.absentTools[inst.Tool] = true
			}
		}
		lvl, instCapsOut := collectInstallationDecl(inst.Tool, instState, declMap, res.reposByKey)
		res.instLevelByTool[inst.Tool] = lvl
		modelDescs := normalizeInstallationDeclarationModels(declMap, inst.Tool)
		res.instsOut = append(res.instsOut, machineInstallationJSON{
			ID:                inst.ID,
			Tool:              inst.Tool,
			Version:           inst.Version,
			State:             instState,
			ToolAccountID:     inst.ToolAccountID,
			Capabilities:      instCapsOut,
			Declaration:       declMap,
			AgoraModel:        nil,
			ModelDescriptions: modelDescs,
			MeasuredAt:        nullableTime(inst.MeasuredAt),
			TestedMinVersion:  inst.TestedMinVersion,
			TestedMaxVersion:  inst.TestedMaxVersion,
			CompatStatus:      inst.CompatStatus,
			Family:            toolFamilyName(inst.Tool),
			Level:             lvl,
			Deprecated:        false,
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
	declMap map[string]json.RawMessage,
	reposByKey map[string]*overviewRepoAccum,
) (int, map[string]capabilityEntryJSON) {
	// Compute level (spawn=4, terminate=2) and collect declared repositories.
	lvl := 0
	instCapsOut := make(map[string]capabilityEntryJSON)
	if declMap == nil {
		return lvl, instCapsOut
	}
	pres := rawSubMap(declMap, "presentes", "present")
	abs := rawSubMap(declMap, "absentes", "missing")
	missingKinds := rawSubMap(declMap, "missing_kinds")
	missingCodes := rawSubMap(declMap, "missing_codes")
	for cid, rawVal := range pres {
		instCapsOut[cid] = buildPresentCapabilityEntryFromRaw(cid, rawVal)
		switch cid {
		case "agora/host.session.spawn":
			lvl += 4
		case "agora/session.terminate":
			lvl += 2
		}
	}
	for cid, whyRaw := range abs {
		if _, exists := instCapsOut[cid]; !exists {
			var reason string
			_ = json.Unmarshal(whyRaw, &reason)
			kind := resolveMissingCapabilityKindFromRaw(cid, reason, missingKinds, missingCodes)
			instCapsOut[cid] = missingCapabilityEntry(string(kind), whyRaw, capabilityLevel(cid))
		}
	}
	if instState != "excluded" && instState != "absent" {
		collectInstallationRepos(tool, declMap, reposByKey)
	}
	return lvl, instCapsOut
}

func collectInstallationRepos(tool string, declMap map[string]json.RawMessage, reposByKey map[string]*overviewRepoAccum) {
	rawDeps := firstInstallationRepoList(declMap)
	for _, item := range rawDeps {
		var dm map[string]json.RawMessage
		if json.Unmarshal(item, &dm) != nil || dm == nil {
			continue
		}
		rawPath := stringFromRawMap(dm, "chemin", "path")
		key := domain.RepoPathKey(rawPath)
		if key == "" {
			continue
		}
		acc := reposByKey[key]
		if acc == nil {
			rName := stringFromRawMap(dm, "nom", "name")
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

func firstInstallationRepoList(declMap map[string]json.RawMessage) []json.RawMessage {
	for _, key := range []string{"depots_detail", "repositories_detail", "repositories", "depots"} {
		if list, ok := rawMessageList(declMap, key); ok {
			return list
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
) ([]machineRepositoryJSON, int, int) {
	repoKeys := make([]string, 0, len(reposByKey))
	for k := range reposByKey {
		repoKeys = append(repoKeys, k)
	}
	sort.Strings(repoKeys)

	trustedRootsMap := map[string]string{}
	if mc := idx.choicesByMachine[machineID]; mc != nil && mc["trusted_root"] != nil {
		trustedRootsMap = mc["trusted_root"]
	}

	reposOut := make([]machineRepositoryJSON, 0, len(repoKeys))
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
		reposOut = append(reposOut, machineRepositoryJSON{
			Key:       key,
			Path:      acc.path,
			Name:      acc.name,
			Tools:     tList,
			State:     st,
			Checked:   checked,
			UnderRoot: underRoot,
			Declared:  declared,
			Ignored:   ignored,
			Missing:   missing,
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

func findTrustedRootForRepo(key string, trustedRootsMap map[string]string) *string {
	for rk, rv := range trustedRootsMap {
		if rv == "confirmed" && domain.UnderRootPath(key, rk) {
			root := rk
			return &root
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
	machDecl map[string]json.RawMessage,
	accessCut bool,
	maxMeasuredAt *time.Time,
	now time.Time,
	instRes machineInstallationsResult,
	idx *machinesOverviewIndexes,
) (*machineConnectorJSON, *machineInventoryJSON, int) {
	toConfirmCount := idx.detectedAccountsByMachine[machineName]
	if machDecl == nil {
		return nil, nil, toConfirmCount
	}

	co := rawSubMap(machDecl, "connecteur", "connector")
	alive := !accessCut && connectorAlive(maxMeasuredAt, now)
	contractRaw, hasContract := machDecl["contract"]
	if !hasContract || string(contractRaw) == "null" {
		contractRaw = machDecl["contrat"]
	}
	declaredAtRaw, hasDeclared := machDecl["declared_at"]
	if !hasDeclared || string(declaredAtRaw) == "null" {
		declaredAtRaw = machDecl["declare_le"]
	}
	connectorObj := &machineConnectorJSON{
		Version:     stringFromRawMap(co, "version"),
		Fingerprint: stringFromRawMap(co, "fingerprint", "empreinte"),
		Contract:    contractRaw,
		DeclaredAt:  declaredAtRaw,
		SeenAt:      nullableTime(maxMeasuredAt),
		Alive:       alive,
	}

	var inventoryObj *machineInventoryJSON
	invRaw := rawSubMap(machDecl, "inventory", "inventaire")
	if invRaw != nil {
		invTools, toolConfirm := buildInventoryToolsJSON(machineID, invRaw, instRes, idx)
		invRoots, rootConfirm := buildInventoryRootsJSON(machineID, invRaw, idx)
		invAccounts := buildInventoryAccountsJSON(invRaw)
		toConfirmCount += toolConfirm + rootConfirm
		inventoryObj = &machineInventoryJSON{
			Tools:        invTools,
			Roots:        invRoots,
			ToolAccounts: invAccounts,
		}
	}
	return connectorObj, inventoryObj, toConfirmCount
}
