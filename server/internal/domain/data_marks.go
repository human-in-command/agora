package domain

import (
	"encoding/json"
	"fmt"
	"strings"

	"agora/shared/apiv3"
)

// Data marks (#211): what the owner alone declares about their subscriptions (whether
// each keeps the data it is given, whether a company supervises it) and about their
// projects (done for a client who requires zero data retention, closed to supervised
// subscriptions). Launches and handoffs follow them. Without any mark, nothing changes.
// On a project marked ClientZDR the marks decide alone (fail-closed), and only a
// subscription marked ZDR is accepted.
//
// Marks are stored per account and read per provider, for the reason given in
// account_suspension.go: an installation is linked to its provider, not always to its own
// account. The cautious reading wins: ZDR when every account of the provider is marked
// so, supervised when one is.

// Refusal codes of the data marks.
const (
	CodeClientZDRRequired apiv3.RefusalCode = "client_zdr_required"
	CodeSupervisedRefused apiv3.RefusalCode = "supervised_refused"
)

// ZDRMark says whether a subscription guarantees zero data retention, according to its
// owner. The zero value means "no": an unmarked account is never treated as ZDR.
type ZDRMark string

// The two answers an owner gives.
const (
	ZDRMarkYes ZDRMark = "yes"
	ZDRMarkNo  ZDRMark = "no"
)

// ParseZDRMark reads "yes" or "no"; anything else, including "unknown" and empty, is
// refused.
func ParseZDRMark(raw string) (ZDRMark, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "yes":
		return ZDRMarkYes, true
	case "no":
		return ZDRMarkNo, true
	}
	return "", false
}

// Wire is the name of the mark in the API: "yes" for an explicit ZDR mark, "no" for
// everything else (unmarked, zero value).
func (m ZDRMark) Wire() string {
	if m == ZDRMarkYes {
		return "yes"
	}
	return "no"
}

// ProjectMarks is what a project requires of the subscriptions it runs on. The zero
// value (a project without mark) requires nothing.
type ProjectMarks struct {
	Name         string
	ClientZDR    bool
	NoSupervised bool
	// NoProject: no project of the owner was found. It refuses nothing that is named, but
	// keeps the automatic choice off supervised subscriptions (Arbiter.ForProject).
	NoProject bool
}

// Marks returns what the project requires of subscriptions.
func (r ProjectIndexRepo) Marks() ProjectMarks {
	name := strings.TrimSpace(r.DisplayName)
	if name == "" {
		name = strings.TrimSpace(r.SheetTitle)
	}
	return ProjectMarks{Name: name, ClientZDR: r.ClientZDR, NoSupervised: r.NoSupervised}
}

func providerZDR(provider string, accounts []ToolAccount) bool {
	found := false
	for _, acc := range accounts {
		if provider == "" || !strings.EqualFold(strings.TrimSpace(acc.Provider), provider) {
			continue
		}
		// A free-tier account is never treated as ZDR, however it is marked:
		// free gateways do not guarantee zero data retention.
		if EffectiveAccountBillingTier(acc) == BillingTierFree {
			return false
		}
		if acc.ZDR != ZDRMarkYes {
			return false
		}
		found = true
	}
	return found
}

func providerSupervised(provider string, accounts []ToolAccount) bool {
	for _, acc := range accounts {
		if provider != "" && acc.Supervised && strings.EqualFold(strings.TrimSpace(acc.Provider), provider) {
			return true
		}
	}
	return false
}

// ForProject keeps supervised subscriptions out of the automatic choice when the work is
// for no known project: nothing says the company may see it. When the project requires
// ClientZDR, it enables fail-closed ZDR allowlist filtering via ZDRAllowedProviders.
func (a Arbiter) ForProject(p ProjectMarks, accounts []ToolAccount) Arbiter {
	if p.NoProject {
		a.Supervised = SupervisedProviders(accounts)
	}
	if p.ClientZDR {
		a.ZDROnly = true
		a.ZDRAllowed = ZDRAllowedProviders(accounts)
	}
	return a
}

// accepts reports whether the project may run on a provider of the owner.
func (p ProjectMarks) accepts(provider string, accounts []ToolAccount) bool {
	if p.ClientZDR && !providerZDR(provider, accounts) {
		return false
	}
	return !p.NoSupervised || !providerSupervised(provider, accounts)
}

func accountProvidersByID(accounts []ToolAccount) map[int64]string {
	out := make(map[int64]string, len(accounts))
	for _, acc := range accounts {
		out[acc.ID] = strings.ToLower(strings.TrimSpace(acc.Provider))
	}
	return out
}

// InstallationsForProject drops the installations (and, on a multi-account installation,
// the bound accounts) the project may not run on, so that automatic selection never
// sees them.
func InstallationsForProject(insts []Installation, accounts []ToolAccount, p ProjectMarks) []Installation {
	if !p.ClientZDR && !p.NoSupervised {
		return insts
	}
	accProvByID := accountProvidersByID(accounts)
	out := make([]Installation, 0, len(insts))
	for _, inst := range insts {
		if len(inst.Accounts) > 0 {
			var kept []InstallationAccount
			for _, ia := range inst.Accounts {
				if p.accepts(accProvByID[ia.ToolAccountID], accounts) {
					kept = append(kept, ia)
				}
			}
			if len(kept) == 0 {
				continue
			}
			inst.Accounts = kept
			if !p.accepts(InstallationProvider(inst, accounts), accounts) {
				id := kept[0].ToolAccountID
				inst.ToolAccountID = &id
			}
			out = append(out, inst)
			continue
		}
		if p.accepts(InstallationProvider(inst, accounts), accounts) {
			out = append(out, inst)
		}
	}
	return out
}

// toolProviders returns the providers the installations of a tool draw on; without any,
// the provider of the tool name itself.
func toolProviders(tool string, insts []Installation, accounts []ToolAccount) []string {
	norm := NormalizeToolAlias(strings.TrimSpace(tool))
	var out []string
	for _, inst := range insts {
		if strings.EqualFold(NormalizeToolAlias(inst.Tool), norm) {
			out = append(out, InstallationProvider(inst, accounts))
		}
	}
	if len(out) == 0 {
		out = append(out, ToolProvider(norm))
	}
	return out
}

func (p ProjectMarks) label() string {
	if p.Name == "" {
		return "This project"
	}
	return fmt.Sprintf("Project %q", p.Name)
}

const markZDRAdvice = "Use a subscription the owner marked as ZDR in Subscriptions, or ask the owner to mark this one if it keeps no data."

func (p ProjectMarks) refuseProviderForTool(prov, tool string, accounts []ToolAccount) *Refusal {
	if p.ClientZDR && !providerZDR(prov, accounts) {
		return Conflict(
			CodeClientZDRRequired,
			fmt.Sprintf("%s works for a client under zero data retention: it only runs on subscriptions marked as ZDR, and the one behind %s is not.", p.label(), tool),
			markZDRAdvice,
		)
	}
	if p.NoSupervised && providerSupervised(prov, accounts) {
		return Conflict(
			CodeSupervisedRefused,
			fmt.Sprintf("%s is set to \"No supervised subscription\", and the subscription behind %s is supervised by a company.", p.label(), tool),
			"Use a subscription that is not supervised. Only the owner changes the setting, in Projects.",
		)
	}
	return nil
}

// CheckProjectTool refuses a tool whose subscription the project may not run on.
func CheckProjectTool(p ProjectMarks, tool string, insts []Installation, accounts []ToolAccount) *Refusal {
	if strings.TrimSpace(tool) == "" || (!p.ClientZDR && !p.NoSupervised) {
		return nil
	}
	norm := NormalizeToolAlias(strings.TrimSpace(tool))
	accProvByID := accountProvidersByID(accounts)
	matched := false
	for _, inst := range insts {
		if !strings.EqualFold(NormalizeToolAlias(inst.Tool), norm) {
			continue
		}
		matched = true
		if len(inst.Accounts) > 0 {
			hasZDR, hasUnsupervised, hasAccepted := false, false, false
			for _, ia := range inst.Accounts {
				prov := accProvByID[ia.ToolAccountID]
				if providerZDR(prov, accounts) {
					hasZDR = true
				}
				if !providerSupervised(prov, accounts) {
					hasUnsupervised = true
				}
				if p.accepts(prov, accounts) {
					hasAccepted = true
				}
			}
			if !hasAccepted {
				if p.ClientZDR && !hasZDR {
					return Conflict(
						CodeClientZDRRequired,
						fmt.Sprintf("%s works for a client under zero data retention: it only runs on subscriptions marked as ZDR, and the one behind %s is not.", p.label(), tool),
						markZDRAdvice,
					)
				}
				if p.NoSupervised && !hasUnsupervised {
					return Conflict(
						CodeSupervisedRefused,
						fmt.Sprintf("%s is set to \"No supervised subscription\", and the subscription behind %s is supervised by a company.", p.label(), tool),
						"Use a subscription that is not supervised. Only the owner changes the setting, in Projects.",
					)
				}
				return Conflict(
					CodeClientZDRRequired,
					fmt.Sprintf("%s works for a client under zero data retention: it only runs on subscriptions marked as ZDR, and the one behind %s is not.", p.label(), tool),
					markZDRAdvice,
				)
			}
			continue
		}
		if ref := p.refuseProviderForTool(InstallationProvider(inst, accounts), tool, accounts); ref != nil {
			return ref
		}
	}
	if !matched {
		if ref := p.refuseProviderForTool(ToolProvider(norm), tool, accounts); ref != nil {
			return ref
		}
	}
	return nil
}

// NoToolForProject is the refusal given when no tool of a machine suits the project.
func NoToolForProject(p ProjectMarks, machine string) *Refusal {
	if p.ClientZDR {
		wanted := "marked as ZDR"
		if p.NoSupervised {
			wanted += " and not supervised"
		}
		return Conflict(
			CodeClientZDRRequired,
			fmt.Sprintf("%s works for a client under zero data retention, and no tool available on machine %q runs on a subscription %s.", p.label(), machine, wanted),
			"Launch on another machine, or ask the owner to mark a ZDR subscription in Subscriptions. Odea falls back to no other one.",
		)
	}
	return Conflict(
		CodeSupervisedRefused,
		fmt.Sprintf("%s is set to \"No supervised subscription\", and every tool available on machine %q runs on one supervised by a company.", p.label(), machine),
		"Launch on another machine, with a subscription that is not supervised. Only the owner changes the setting, in Projects.",
	)
}

// NoModelForProject is the refusal given when a level has no model Odea may pick for a
// client project.
func NoModelForProject(p ProjectMarks, level string) *Refusal {
	return Conflict(
		CodeClientZDRRequired,
		fmt.Sprintf("%s works for a client under zero data retention, and no subscription marked as ZDR offers Odea a model to pick for level %s.", p.label(), level),
		"Name a tool of a subscription marked as ZDR with --tool and one of its ZDR models with --model, or ask for another level. Odea falls back to no other subscription.",
	)
}

// NoCreditForProject is the refusal given when the subscriptions a client project may run
// on are out of credit: the work waits.
func NoCreditForProject(p ProjectMarks, provider string, w QuotaWindow) *Refusal {
	wait := "Wait for its credit to come back"
	if w.ResetsAt != nil {
		wait = "Wait for its reset at " + w.ResetsAt.UTC().Format("2006-01-02 15:04 UTC")
	}
	return Conflict(
		CodeClientZDRRequired,
		fmt.Sprintf("%s works for a client under zero data retention, and the ZDR subscription it runs on (%s) has no credit left. Odea does not fall back to another one.", p.label(), provider),
		wait+", or ask the owner to mark another subscription as ZDR in Subscriptions.",
	)
}

// ClientZDRWaits completes the alert of a session out of credit on a client project.
const ClientZDRWaits = "Its project works for a client under zero data retention: Odea moves it to no subscription that is not marked as ZDR. Wait for the credit, or mark another subscription as ZDR in Subscriptions."

// -- models a tool declares as not ZDR ---------------------------------------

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

// CheckProjectModel refuses a model that a project may not run on: on a client project, a
// model declared as not ZDR, a pick left to a tool that may pick a non-ZDR model or
// account, or a model served by a non-ZDR provider; on a project closed to supervised
// subscriptions, a pick left to a tool with a supervised account or a model served by a
// supervised provider.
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
	if p.NoSupervised && isToolOwnPick(modelID) {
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
	}
	if isToolOwnPick(modelID) {
		return nil
	}
	if p.ClientZDR {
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
	}
	for _, prov := range modelProviders(norm, modelID, insts, accounts) {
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

// modelProviders returns the providers serving modelID on a multi-account or
// multi-provider tool. Single-account single-provider installations are already
// checked by CheckProjectTool via InstallationProvider.
func modelProviders(normTool, modelID string, insts []Installation, accounts []ToolAccount) []string {
	want := BareModelID(modelID)
	trimmed := strings.TrimSpace(modelID)
	if want == "" {
		return nil
	}
	accProvByID := accountProvidersByID(accounts)
	var matchingInsts []Installation
	hasMultiAccounts := false
	boundProvs := make(map[string]bool)
	var fromIA []string
	seen := make(map[string]bool)
	addProv := func(dst *[]string, prov string) {
		p := strings.ToLower(strings.TrimSpace(prov))
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		*dst = append(*dst, p)
	}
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
					addProv(&fromIA, prov)
				}
			}
		}
	}
	if len(fromIA) > 0 {
		return fromIA
	}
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
	// Fall back to the model grid for multi-account installations or tools that
	// span multiple providers in the grid.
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
			addProv(&fromGrid, prov)
		}
	}
	if hasMultiAccounts || len(gridProvs) > 1 {
		return fromGrid
	}
	return nil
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
