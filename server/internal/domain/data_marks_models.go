package domain

import (
	"encoding/json"
	"fmt"
	"strings"
)

type declaredModel struct {
	id, label string
	zdrFalse  bool
}

func declaredModelsFromArray(rawArray []byte) []declaredModel {
	if len(rawArray) == 0 {
		return nil
	}
	var list []json.RawMessage
	if json.Unmarshal(rawArray, &list) != nil {
		return nil
	}
	out := make([]declaredModel, 0, len(list))
	for _, raw := range list {
		if m, ok := parseDeclaredModel(raw); ok {
			out = append(out, m)
		}
	}
	return out
}

func declaredModels(capabilities []byte) []declaredModel {
	var doc struct {
		Models []json.RawMessage `json:"models"`
	}
	if len(capabilities) == 0 || json.Unmarshal(capabilities, &doc) != nil {
		return nil
	}
	out := make([]declaredModel, 0, len(doc.Models))
	for _, raw := range doc.Models {
		if m, ok := parseDeclaredModel(raw); ok {
			out = append(out, m)
		}
	}
	return out
}

// parseDeclaredModel reads one declared model: a bare name, or {"id", "label", "zdr"}.
func parseDeclaredModel(raw json.RawMessage) (declaredModel, bool) {
	var obj struct {
		ID    string `json:"id"`
		Label string `json:"label"`
		ZDR   *bool  `json:"zdr"`
	}
	if json.Unmarshal(raw, &obj) != nil && json.Unmarshal(raw, &obj.ID) != nil {
		return declaredModel{}, false
	}
	id := strings.TrimSpace(obj.ID)
	return declaredModel{id: id, label: obj.Label, zdrFalse: obj.ZDR != nil && !*obj.ZDR}, id != ""
}

func (m declaredModel) notZDR() bool {
	if m.zdrFalse {
		return true
	}
	s := strings.ToLower(m.id + " " + m.label)
	s = strings.NewReplacer("-", " ", "_", " ").Replace(s)
	return strings.Contains(s, "no zdr") || strings.Contains(s, "non zdr") || strings.Contains(s, "not zdr")
}

func installationDeclaredModels(inst Installation) []declaredModel {
	out := declaredModels(inst.Capabilities)
	for _, ia := range inst.Accounts {
		if len(ia.Models) > 0 {
			out = append(out, declaredModelsFromArray(ia.Models)...)
		}
	}
	return out
}

// instDeclaresNonZDRModels reports whether a tool offers models it declares as not ZDR:
// its own pick ("auto", or none named) may then be one of them.
func instDeclaresNonZDRModels(inst Installation) bool {
	for _, m := range installationDeclaredModels(inst) {
		if m.notZDR() {
			return true
		}
	}
	return false
}

// IsToolOwnPick reports whether a model argument leaves the choice to the tool: none, "auto"
// or "default". Odea never lets such a choice through; it picks the model itself.
func IsToolOwnPick(modelID string) bool { return isToolOwnPick(modelID) }

func isToolOwnPick(modelID string) bool {
	m := strings.ToLower(strings.TrimSpace(modelID))
	return m == "" || m == "auto" || m == "default"
}

// NeedsZDRModel reports whether a client project must name the model it starts on this
// tool, whose own pick may not be ZDR.
func NeedsZDRModel(p ProjectMarks, tool, modelID string, insts []Installation, accounts []ToolAccount) bool {
	if !p.ClientZDR || !isToolOwnPick(modelID) {
		return false
	}
	norm := NormalizeToolAlias(strings.TrimSpace(tool))
	accProvByID := accountProvidersByID(accounts)
	for _, inst := range insts {
		if !strings.EqualFold(NormalizeToolAlias(inst.Tool), norm) {
			continue
		}
		if instDeclaresNonZDRModels(inst) {
			return true
		}
		for _, ia := range inst.Accounts {
			if !providerZDR(accProvByID[ia.ToolAccountID], accounts) {
				return true
			}
		}
	}
	return false
}

func CheckProjectModel(p ProjectMarks, tool, modelID string, insts []Installation, accounts []ToolAccount) *Refusal {
	if !p.ClientZDR && !p.NoSupervised {
		return nil
	}
	norm := NormalizeToolAlias(strings.TrimSpace(tool))
	accProvByID := accountProvidersByID(accounts)
	if p.ClientZDR && NeedsZDRModel(p, tool, modelID, insts, accounts) {
		return Conflict(
			CodeClientZDRRequired,
			fmt.Sprintf("%s works for a client under zero data retention, and %s would pick its model itself, among some it declares as not ZDR.", p.label(), tool),
			"Name a model with --model, or a level with --level: Odea then picks a ZDR one.",
		)
	}
	if ref := supervisedOwnPickRefusal(p, tool, norm, modelID, insts, accProvByID, accounts); ref != nil {
		return ref
	}
	if isToolOwnPick(modelID) {
		return nil
	}
	if ref := declaredNotZDRModelRefusal(p, tool, modelID, norm, insts); ref != nil {
		return ref
	}
	if ref := modelProviderRefusal(p, tool, modelID, modelProviders(norm, modelID, insts, accounts), accounts); ref != nil {
		return ref
	}
	return nil
}

func supervisedOwnPickRefusal(p ProjectMarks, tool, norm, modelID string, insts []Installation, accProvByID map[int64]string, accounts []ToolAccount) *Refusal {
	if !p.NoSupervised || !isToolOwnPick(modelID) {
		return nil
	}
	for _, inst := range insts {
		if !strings.EqualFold(NormalizeToolAlias(inst.Tool), norm) {
			continue
		}
		for _, ia := range inst.Accounts {
			if providerSupervised(accProvByID[ia.ToolAccountID], accounts) {
				return Conflict(
					CodeSupervisedRefused,
					fmt.Sprintf("%s is set to \"No supervised subscription\", and %s would pick its model itself across accounts that include one supervised by a company.", p.label(), tool),
					"Name a model on a subscription that is not supervised with --model, or a level with --level.",
				)
			}
		}
	}
	return nil
}

func declaredNotZDRModelRefusal(p ProjectMarks, tool, modelID, norm string, insts []Installation) *Refusal {
	if !p.ClientZDR {
		return nil
	}
	for _, inst := range insts {
		if !strings.EqualFold(NormalizeToolAlias(inst.Tool), norm) || !instModelNotZDR(inst, modelID) {
			continue
		}
		return Conflict(
			CodeClientZDRRequired,
			fmt.Sprintf("%s works for a client under zero data retention, and %s declares model %s as not ZDR.", p.label(), tool, modelID),
			"Name another model of this tool, or a level with --level: Odea then picks a ZDR one.",
		)
	}
	return nil
}

func modelProviderRefusal(p ProjectMarks, tool, modelID string, provs []string, accounts []ToolAccount) *Refusal {
	for _, prov := range provs {
		if p.ClientZDR && !providerZDR(prov, accounts) {
			return Conflict(
				CodeClientZDRRequired,
				fmt.Sprintf("%s works for a client under zero data retention: it only runs on subscriptions marked as ZDR, and the subscription behind model %s on %s is not.", p.label(), modelID, tool),
				markZDRAdvice,
			)
		}
		if p.NoSupervised && providerSupervised(prov, accounts) {
			return Conflict(
				CodeSupervisedRefused,
				fmt.Sprintf("%s is set to \"No supervised subscription\", and the subscription behind model %s on %s is supervised by a company.", p.label(), modelID, tool),
				"Use a model on a subscription that is not supervised. Only the owner changes the setting, in Projects.",
			)
		}
	}
	return nil
}

func declaredListMatchesModel(list []declaredModel, modelID string) bool {
	want := BareModelID(modelID)
	trimmed := strings.TrimSpace(modelID)
	if want == "" {
		return false
	}
	for _, m := range list {
		have := BareModelID(m.id)
		if have == want || strings.EqualFold(m.id, trimmed) || strings.HasPrefix(have, want+"-") {
			return true
		}
	}
	return false
}

func modelProviders(normTool, modelID string, insts []Installation, accounts []ToolAccount) []string {
	want := BareModelID(modelID)
	trimmed := strings.TrimSpace(modelID)
	if want == "" {
		return nil
	}
	accProvByID := accountProvidersByID(accounts)
	seen := make(map[string]bool)
	matchingInsts, hasMultiAccounts, boundProvs, fromIA := scanModelProviderInstallations(normTool, modelID, insts, accProvByID, seen)
	if len(fromIA) > 0 {
		return fromIA
	}
	if provs := modelProviderFromPrefix(trimmed, boundProvs, accounts); provs != nil {
		return provs
	}
	fromGrid, gridProvs := modelProvidersFromGrid(normTool, modelID, matchingInsts, seen)
	if hasMultiAccounts || len(gridProvs) > 1 {
		return fromGrid
	}
	return nil
}

func normalizeProviderName(prov string) string {
	return strings.ToLower(strings.TrimSpace(prov))
}

func appendUniqueProvider(dst []string, seen map[string]bool, prov string) []string {
	p := normalizeProviderName(prov)
	if p == "" || seen[p] {
		return dst
	}
	seen[p] = true
	return append(dst, p)
}

func scanModelProviderInstallations(normTool, modelID string, insts []Installation, accProvByID map[int64]string, seen map[string]bool) ([]Installation, bool, map[string]bool, []string) {
	var matchingInsts []Installation
	hasMultiAccounts := false
	boundProvs := make(map[string]bool)
	var fromIA []string
	for _, inst := range insts {
		if !strings.EqualFold(NormalizeToolAlias(inst.Tool), normTool) {
			continue
		}
		matchingInsts = append(matchingInsts, inst)
		if len(inst.Accounts) > 0 {
			hasMultiAccounts = true
			for _, ia := range inst.Accounts {
				prov := accProvByID[ia.ToolAccountID]
				if prov != "" {
					boundProvs[prov] = true
				}
				if len(ia.Models) > 0 && declaredListMatchesModel(declaredModelsFromArray(ia.Models), modelID) {
					fromIA = appendUniqueProvider(fromIA, seen, prov)
				}
			}
		}
	}
	return matchingInsts, hasMultiAccounts, boundProvs, fromIA
}

func modelProviderFromPrefix(trimmed string, boundProvs map[string]bool, accounts []ToolAccount) []string {
	// Check explicit provider prefix (e.g. "openrouter/...") against bound accounts
	// and all known owner account providers (for installations whose Accounts slice
	// is not hydrated or for explicit out-of-grid models).
	if prefix, _, ok := strings.Cut(trimmed, "/"); ok {
		if p := strings.ToLower(strings.TrimSpace(prefix)); p != "" {
			if boundProvs[p] {
				return []string{p}
			}
			for _, acc := range accounts {
				if strings.EqualFold(strings.TrimSpace(acc.Provider), p) {
					return []string{p}
				}
			}
		}
	}
	return nil
}

func modelProvidersFromGrid(normTool, modelID string, matchingInsts []Installation, seen map[string]bool) ([]string, map[string]bool) {
	// Fall back to the model grid for multi-account installations or tools that
	// span multiple providers in the grid.
	want := BareModelID(modelID)
	trimmed := strings.TrimSpace(modelID)
	gridProvs := make(map[string]bool)
	var fromGrid []string
	for _, m := range ModelsFor(matchingInsts) {
		if !strings.EqualFold(NormalizeToolAlias(m.Tool), normTool) {
			continue
		}
		prov := strings.ToLower(strings.TrimSpace(m.Account))
		if prov != "" {
			gridProvs[prov] = true
		}
		have := BareModelID(m.ID)
		if have == want || strings.EqualFold(m.ID, trimmed) || strings.HasPrefix(have, want+"-") {
			fromGrid = appendUniqueProvider(fromGrid, seen, prov)
		}
	}
	return fromGrid, gridProvs
}

// modelNotZDR reports whether a tool declares a model as not ZDR. A name that is not in
// its catalog but starts declared names counts as the worst of them: the machine
// completes it.
func modelNotZDR(capabilities []byte, modelID string) bool {
	return declaredModelsNotZDR(declaredModels(capabilities), modelID)
}

func instModelNotZDR(inst Installation, modelID string) bool {
	return declaredModelsNotZDR(installationDeclaredModels(inst), modelID)
}

func declaredModelsNotZDR(list []declaredModel, modelID string) bool {
	want := BareModelID(modelID)
	if want == "" {
		return false
	}
	exact, exactNotZDR, prefixNotZDR := false, false, false
	for _, m := range list {
		have := BareModelID(m.id)
		switch {
		case have == want || strings.EqualFold(m.id, strings.TrimSpace(modelID)):
			exact = true
			exactNotZDR = exactNotZDR || m.notZDR()
		case strings.HasPrefix(have, want+"-"):
			prefixNotZDR = prefixNotZDR || m.notZDR()
		}
	}
	if exact {
		return exactNotZDR
	}
	return prefixNotZDR
}

// ModelsOffered keeps the models of base whose tool is among insts (already reduced by
// InstallationsForProject) and whose provider account is accepted by p. zdrOnly also
// leaves out those their tool declares as not ZDR: a client project, or a folder that
// requires ZDR.
func ModelsOffered(base []AvailableModel, insts []Installation, accounts []ToolAccount, p ProjectMarks, zdrOnly bool) []AvailableModel {
	byTool := make(map[string][]Installation)
	for _, inst := range insts {
		key := strings.ToLower(NormalizeToolAlias(inst.Tool))
		byTool[key] = append(byTool[key], inst)
	}
	notZDR := func(tool, id string) bool {
		for _, inst := range byTool[tool] {
			if instModelNotZDR(inst, id) {
				return true
			}
		}
		return false
	}
	var out []AvailableModel
	for _, m := range base {
		tool := strings.ToLower(NormalizeToolAlias(m.Tool))
		if len(byTool[tool]) == 0 || isToolOwnPick(m.ID) {
			continue
		}
		if (p.ClientZDR || p.NoSupervised) && !p.accepts(m.Account, accounts) {
			continue
		}
		if zdrOnly && notZDR(tool, m.ID) {
			continue
		}
		out = append(out, m)
	}
	return out
}

// ToolNamed lifts what keeps subscriptions out of the automatic choice: someone named the
// tool. A suspended one stays out.
func (a Arbiter) ToolNamed() Arbiter {
	a.ManualOnly = map[string]bool{}
	a.Unknown = map[string]bool{}
	a.Supervised = map[string]bool{}
	a.LocalUnavailable = map[string]string{}
	a.QuotaPaused = map[string]bool{}
	return a
}
