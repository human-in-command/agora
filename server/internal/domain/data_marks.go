package domain

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"agora/shared/apiv3"
)

// Data marks (#211): what the owner alone declares about their subscriptions (whether
// each keeps the data it is given, whether a company supervises it) and about their
// projects (done for a client who requires zero data retention). Launches and handoffs
// follow them. Without any mark, nothing changes.
//
// The older "ZDR required" setting of a repository (zdr.go) is untouched: it refuses the
// providers known to keep data, and never reads these marks. On a project marked
// ClientZDR the marks decide alone, and only a subscription marked ZDR is accepted.
//
// Marks are stored per account and read per provider, for the reason given in
// account_suspension.go: an installation is linked to its provider, not always to its own
// account. The cautious reading wins: ZDR when every account of the provider is marked
// so, supervised when one is.

// Refusal codes of the data marks.
const (
	CodeClientZDRRequired  apiv3.RefusalCode = "client_zdr_required"
	CodeSupervisedPersonal apiv3.RefusalCode = "supervised_personal"
)

// ZDRMark says whether a subscription guarantees zero data retention, according to its
// owner. The zero value means the owner has not said.
type ZDRMark string

// The answers an owner gives.
const (
	ZDRMarkUnknown ZDRMark = ""
	ZDRMarkYes     ZDRMark = "yes"
	ZDRMarkNo      ZDRMark = "no"
)

// ParseZDRMark reads "yes", "no" or "unknown".
func ParseZDRMark(raw string) (ZDRMark, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "yes":
		return ZDRMarkYes, true
	case "no":
		return ZDRMarkNo, true
	case "unknown":
		return ZDRMarkUnknown, true
	}
	return ZDRMarkUnknown, false
}

// Wire is the name of the mark in the API.
func (m ZDRMark) Wire() string {
	if m == ZDRMarkUnknown {
		return "unknown"
	}
	return string(m)
}

// ProjectMarks is what a project requires of the subscriptions it runs on. The zero
// value (no project, or no mark) requires nothing.
type ProjectMarks struct {
	Name        string
	ClientZDR   bool
	ContextTags []string
}

// Marks returns what the project requires of subscriptions.
func (r ProjectIndexRepo) Marks() ProjectMarks {
	name := strings.TrimSpace(r.DisplayName)
	if name == "" {
		name = strings.TrimSpace(r.SheetTitle)
	}
	return ProjectMarks{Name: name, ClientZDR: r.ClientZDR, ContextTags: r.ContextTags}
}

func (p ProjectMarks) tagged(tag string) bool {
	for _, t := range p.ContextTags {
		if t == tag {
			return true
		}
	}
	return false
}

// PersonalOnly reports a project tagged personal and not work.
func (p ProjectMarks) PersonalOnly() bool {
	return p.tagged(ContextTagPersonal) && !p.tagged(ContextTagWork)
}

func (p ProjectMarks) mixed() bool {
	return p.tagged(ContextTagPersonal) && p.tagged(ContextTagWork)
}

func providerZDR(provider string, accounts []ToolAccount) bool {
	found := false
	for _, acc := range accounts {
		if provider == "" || !strings.EqualFold(strings.TrimSpace(acc.Provider), provider) {
			continue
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

// accepts reports whether the project may run on a provider of the owner.
func (p ProjectMarks) accepts(provider string, accounts []ToolAccount) bool {
	if p.ClientZDR && !providerZDR(provider, accounts) {
		return false
	}
	return !p.PersonalOnly() || !providerSupervised(provider, accounts)
}

// InstallationsForProject drops the installations the project may not run on, so that
// automatic selection never sees them.
func InstallationsForProject(insts []Installation, accounts []ToolAccount, p ProjectMarks) []Installation {
	if !p.ClientZDR && !p.PersonalOnly() {
		return insts
	}
	out := make([]Installation, 0, len(insts))
	for _, inst := range insts {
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

// CheckProjectTool refuses a tool whose subscription the project may not run on.
func CheckProjectTool(p ProjectMarks, tool string, insts []Installation, accounts []ToolAccount) *Refusal {
	if strings.TrimSpace(tool) == "" || (!p.ClientZDR && !p.PersonalOnly()) {
		return nil
	}
	for _, prov := range toolProviders(tool, insts, accounts) {
		if p.ClientZDR && !providerZDR(prov, accounts) {
			return Conflict(
				CodeClientZDRRequired,
				fmt.Sprintf("%s works for a client under zero data retention: it only runs on subscriptions marked as ZDR, and the one behind %s is not.", p.label(), tool),
				markZDRAdvice,
			)
		}
		if p.PersonalOnly() && providerSupervised(prov, accounts) {
			return Conflict(
				CodeSupervisedPersonal,
				fmt.Sprintf("%s is personal only, and the subscription behind %s is supervised by a company, which can read what it is given.", p.label(), tool),
				"Use a subscription that is not supervised.",
			)
		}
	}
	return nil
}

// NoToolForProject is the refusal given when no tool of a machine suits the project.
func NoToolForProject(p ProjectMarks, machine string) *Refusal {
	if p.ClientZDR {
		return Conflict(
			CodeClientZDRRequired,
			fmt.Sprintf("%s works for a client under zero data retention, and no tool available on machine %q runs on a subscription marked as ZDR.", p.label(), machine),
			"Launch on another machine, or ask the owner to mark a ZDR subscription in Subscriptions. Agora falls back to no other one.",
		)
	}
	return Conflict(
		CodeSupervisedPersonal,
		fmt.Sprintf("%s is personal only, and every tool available on machine %q runs on a subscription supervised by a company.", p.label(), machine),
		"Launch on another machine, with a subscription that is not supervised.",
	)
}

// NoModelForProject is the refusal given when a level has no model Agora may pick for a
// client project.
func NoModelForProject(p ProjectMarks, level string) *Refusal {
	return Conflict(
		CodeClientZDRRequired,
		fmt.Sprintf("%s works for a client under zero data retention, and no subscription marked as ZDR offers Agora a model to pick for level %s.", p.label(), level),
		"Name a tool of a subscription marked as ZDR with --tool and one of its ZDR models with --model, or ask for another level. Agora falls back to no other subscription.",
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
		fmt.Sprintf("%s works for a client under zero data retention, and the ZDR subscription it runs on (%s) has no credit left. Agora does not fall back to another one.", p.label(), provider),
		wait+", or ask the owner to mark another subscription as ZDR in Subscriptions.",
	)
}

// ClientZDRWaits completes the alert of a session out of credit on a client project.
const ClientZDRWaits = "Its project works for a client under zero data retention: Agora moves it to no subscription that is not marked as ZDR. Wait for the credit, or mark another subscription as ZDR in Subscriptions."

// ProjectWarning says what a launch accepted on this tool should still know, "" when
// nothing.
func ProjectWarning(p ProjectMarks, tool string, insts []Installation, accounts []ToolAccount) string {
	if !p.mixed() || strings.TrimSpace(tool) == "" {
		return ""
	}
	for _, prov := range toolProviders(tool, insts, accounts) {
		if providerSupervised(prov, accounts) {
			return fmt.Sprintf("%s is both work and personal, and the subscription behind %s is supervised by a company: keep anything personal out of this session.", p.label(), tool)
		}
	}
	return ""
}

// -- models a tool declares as not ZDR ---------------------------------------

type declaredModel struct{ id, label string }

func declaredModels(capabilities []byte) []declaredModel {
	var doc struct {
		Models []json.RawMessage `json:"models"`
	}
	if len(capabilities) == 0 || json.Unmarshal(capabilities, &doc) != nil {
		return nil
	}
	out := make([]declaredModel, 0, len(doc.Models))
	for _, raw := range doc.Models {
		var obj struct {
			ID    string `json:"id"`
			Label string `json:"label"`
		}
		if json.Unmarshal(raw, &obj) != nil && json.Unmarshal(raw, &obj.ID) != nil {
			continue
		}
		if id := strings.TrimSpace(obj.ID); id != "" {
			out = append(out, declaredModel{id: id, label: obj.Label})
		}
	}
	return out
}

func (m declaredModel) notZDR() bool {
	s := strings.ToLower(m.id + " " + m.label)
	s = strings.NewReplacer("-", " ", "_", " ").Replace(s)
	return strings.Contains(s, "no zdr") || strings.Contains(s, "non zdr") || strings.Contains(s, "not zdr")
}

// declaresNonZDRModels reports whether a tool offers models it declares as not ZDR: its
// own pick ("auto", or none named) may then be one of them.
func declaresNonZDRModels(capabilities []byte) bool {
	for _, m := range declaredModels(capabilities) {
		if m.notZDR() {
			return true
		}
	}
	return false
}

func isToolOwnPick(modelID string) bool {
	m := strings.ToLower(strings.TrimSpace(modelID))
	return m == "" || m == "auto" || m == "default"
}

// NeedsZDRModel reports whether a client project must name the model it starts on this
// tool, whose own pick may not be ZDR.
func NeedsZDRModel(p ProjectMarks, tool, modelID string, insts []Installation) bool {
	if !p.ClientZDR || !isToolOwnPick(modelID) {
		return false
	}
	norm := NormalizeToolAlias(strings.TrimSpace(tool))
	for _, inst := range insts {
		if strings.EqualFold(NormalizeToolAlias(inst.Tool), norm) && declaresNonZDRModels(inst.Capabilities) {
			return true
		}
	}
	return false
}

// CheckProjectModel refuses, on a client project, a model its own tool declares as not
// ZDR, or a pick left to a tool that offers some.
func CheckProjectModel(p ProjectMarks, tool, modelID string, insts []Installation) *Refusal {
	if !p.ClientZDR {
		return nil
	}
	if NeedsZDRModel(p, tool, modelID, insts) {
		return Conflict(
			CodeClientZDRRequired,
			fmt.Sprintf("%s works for a client under zero data retention, and %s would pick its model itself, among some it declares as not ZDR.", p.label(), tool),
			"Name a model with --model, or a level with --level: Agora then picks a ZDR one.",
		)
	}
	norm := NormalizeToolAlias(strings.TrimSpace(tool))
	for _, inst := range insts {
		if !strings.EqualFold(NormalizeToolAlias(inst.Tool), norm) || !modelNotZDR(inst.Capabilities, modelID) {
			continue
		}
		return Conflict(
			CodeClientZDRRequired,
			fmt.Sprintf("%s works for a client under zero data retention, and %s declares model %s as not ZDR.", p.label(), tool, modelID),
			"Name another model of this tool, or a level with --level: Agora then picks a ZDR one.",
		)
	}
	return nil
}

// modelNotZDR reports whether a tool declares a model as not ZDR. A name that is not in
// its catalog but starts declared names counts as the worst of them: the machine
// completes it.
func modelNotZDR(capabilities []byte, modelID string) bool {
	want := BareModelID(modelID)
	if want == "" {
		return false
	}
	exact, exactNotZDR, prefixNotZDR := false, false, false
	for _, m := range declaredModels(capabilities) {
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

// ProjectModels is the list of models Agora may pick for a client project: those of base
// whose tool is among insts (already reduced by InstallationsForProject), plus, for the
// tools the built-in catalog does not list, the models they declare themselves. A model
// declared as not ZDR is left out.
func ProjectModels(base []AvailableModel, insts []Installation, accounts []ToolAccount, overrides []UserLevelOverride) []AvailableModel {
	byTool := make(map[string][]Installation)
	for _, inst := range insts {
		key := strings.ToLower(NormalizeToolAlias(inst.Tool))
		byTool[key] = append(byTool[key], inst)
	}
	notZDR := func(tool, id string) bool {
		for _, inst := range byTool[tool] {
			if modelNotZDR(inst.Capabilities, id) {
				return true
			}
		}
		return false
	}

	var out []AvailableModel
	seen := make(map[string]bool)
	for _, m := range base {
		tool := strings.ToLower(NormalizeToolAlias(m.Tool))
		if len(byTool[tool]) == 0 || notZDR(tool, m.ID) || isToolOwnPick(m.ID) {
			continue
		}
		seen[tool+"|"+strings.ToLower(m.ID)] = true
		out = append(out, m)
	}

	type extra struct {
		model    AvailableModel
		distance int
	}
	var extras []extra
	for _, inst := range insts {
		tool := strings.ToLower(NormalizeToolAlias(inst.Tool))
		if hasBuiltinModels(tool) {
			continue
		}
		for _, d := range declaredModels(inst.Capabilities) {
			key := tool + "|" + strings.ToLower(d.id)
			if seen[key] || isToolOwnPick(d.id) || d.notZDR() || strings.HasSuffix(strings.ToLower(d.id), "-fast") {
				continue
			}
			seen[key] = true
			rank, _ := sessionRank(tool, d.id, "", overrides)
			if rank <= 0 {
				continue
			}
			distance := effortDistance(d.id)
			if _, chosen := LookupUserLevelOverride(overrides, tool, d.id); chosen {
				distance = -1 // the owner ranked this very one
			}
			extras = append(extras, extra{
				model:    AvailableModel{ID: d.id, Rank: rank, Account: InstallationProvider(inst, accounts), Tool: inst.Tool},
				distance: distance,
			})
		}
	}
	// Several variants of one model serve a level: the one at the effort the catalog
	// gives that level comes first.
	sort.SliceStable(extras, func(i, j int) bool { return extras[i].distance < extras[j].distance })
	for _, e := range extras {
		out = append(out, e.model)
	}
	return out
}

func hasBuiltinModels(tool string) bool {
	for _, entry := range BuiltinModelCatalog {
		if strings.EqualFold(entry.Tool, tool) {
			return true
		}
	}
	return false
}

// effortDistance is how far the effort suffix of a model ID is from the one its level
// asks for (medium when the level asks for none).
func effortDistance(modelID string) int {
	id := strings.ToLower(strings.TrimSpace(modelID))
	i := strings.LastIndexByte(id, '-')
	if i < 0 || effortOrder[id[i+1:]] == 0 {
		return 0
	}
	want := effortOrder["medium"]
	if entry, ok := effortVariant("", modelID, ""); ok {
		want = effortOrder[entry.Effort]
	}
	return absInt(effortOrder[id[i+1:]] - want)
}

// ForClientProject lifts the rule that keeps backup providers for the fast level: on a
// client project the owner's ZDR mark is what selects a subscription.
func (a Arbiter) ForClientProject() Arbiter {
	a.BackupProviders = map[string]bool{}
	return a
}
