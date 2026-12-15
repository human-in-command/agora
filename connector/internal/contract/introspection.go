// Introspection: the vocabulary of capabilities, and their computation by
// reflection on an adapter (CapabilitiesOf).
package contract

import (
	"fmt"
	"strings"

	"agora/shared/apiv3"
)

// Levels and scopes (v2/capacites.yaml).
const (
	LevelMachine  = "machine"
	LevelTool     = "outil"
	LevelProvider = "fournisseur"

	ScopeSession      = "session"
	ScopeInstallation = "installation"
	ScopeMachine      = "machine"
	ScopeAccount      = "compte"
)

// Capability: one line of the vocabulary.
type Capability struct {
	ID        string
	Level     string
	Scope     string
	Method    string // the Python name of the method (agreement with capacites.yaml)
	Holds     func(a any) bool
	Condition func(a any, ctx any) string
}

func sess(ctx any) *LocalSession { s, _ := ctx.(*LocalSession); return s }

func account(ctx any) LocalAccount { c, _ := ctx.(LocalAccount); return c }

func inst(ctx any) *Installation { i, _ := ctx.(*Installation); return i }

func rules(ctx any) *Rules { r, _ := ctx.(*Rules); return r }

// Vocabulary: the 15 capabilities, in the order of capacites.yaml.
var Vocabulary = []Capability{
	{"agora/session.wake.push", LevelTool, ScopeSession, "AdaptateurOutil.livrer",
		func(a any) bool { _, ok := a.(Delivers); return ok },
		func(a, c any) string { return a.(Delivers).DeliverCondition(sess(c)) }},
	{"agora/session.context.read", LevelTool, ScopeSession, "AdaptateurOutil.lire_contexte",
		func(a any) bool { _, ok := a.(ReadsContext); return ok },
		func(a, c any) string { return a.(ReadsContext).ReadContextCondition(sess(c)) }},
	{"agora/session.model.read", LevelTool, ScopeSession, "AdaptateurOutil.lire_modele",
		func(a any) bool { _, ok := a.(ReadsModel); return ok },
		func(a, c any) string { return a.(ReadsModel).ReadModelCondition(sess(c)) }},
	{"agora/session.busy.read", LevelTool, ScopeSession, "AdaptateurOutil.lire_etat_du_tour",
		func(a any) bool { _, ok := a.(ReadsTurnState); return ok },
		func(a, c any) string { return a.(ReadsTurnState).ReadTurnStateCondition(sess(c)) }},
	{"agora/session.activity.read", LevelTool, ScopeSession, "AdaptateurOutil.lire_activite",
		func(a any) bool { _, ok := a.(ReadsActivity); return ok },
		func(a, c any) string { return a.(ReadsActivity).ReadActivityCondition(sess(c)) }},
	{"agora/session.tokens.read", LevelTool, ScopeSession, "AdaptateurOutil.lire_tokens",
		func(a any) bool { _, ok := a.(ReadsTokens); return ok },
		func(a, c any) string { return a.(ReadsTokens).ReadTokensCondition(sess(c)) }},
	{"agora/session.permission.answer", LevelTool, ScopeSession, "AdaptateurOutil.repondre_permission",
		func(a any) bool { _, ok := a.(AnswersPermission); return ok },
		func(a, c any) string { return a.(AnswersPermission).AnswerPermissionCondition(sess(c)) }},
	{"agora/session.compact.trigger", LevelTool, ScopeSession, "AdaptateurOutil.compacter",
		func(a any) bool { _, ok := a.(Compacts); return ok },
		func(a, c any) string { return a.(Compacts).CompactCondition(sess(c)) }},
	{"agora/host.session.spawn", LevelTool, ScopeInstallation, "AdaptateurOutil.lancer",
		func(a any) bool { _, ok := a.(Launches); return ok },
		func(a, c any) string { return a.(Launches).LaunchCondition(inst(c)) }},
	{"agora/session.terminate", LevelTool, ScopeInstallation, "AdaptateurOutil.terminer",
		func(a any) bool { _, ok := a.(Terminates); return ok },
		func(a, c any) string { return a.(Terminates).TerminateCondition(inst(c)) }},
	{"agora/session.effort.set", LevelTool, ScopeInstallation, "AdaptateurOutil.poser_raisonnement",
		func(a any) bool { _, ok := a.(SetsReasoning); return ok },
		func(a, c any) string { return a.(SetsReasoning).SetReasoningCondition(sess(c)) }},
	{"agora/host.sessions.list", LevelTool, ScopeInstallation, "AdaptateurOutil.lister_sessions",
		func(a any) bool { _, ok := a.(ListsSessions); return ok },
		func(a, c any) string { return a.(ListsSessions).ListSessionsCondition(inst(c)) }},
	{"agora/host.models.list", LevelTool, ScopeInstallation, "AdaptateurOutil.catalogue_modeles",
		func(a any) bool {
			if _, ok := a.(ModelCatalog); ok {
				return true
			}
			_, ok := a.(MultiAccountCatalog)
			return ok
		},
		func(a, c any) string { return "" }},
	{"agora/host.fs.browse", LevelMachine, ScopeMachine, "AdaptateurMachine.parcourir",
		func(a any) bool { _, ok := a.(Browses); return ok },
		func(a, c any) string { return a.(Browses).BrowseCondition(rules(c)) }},
	{"agora/account.quota.read", LevelProvider, ScopeAccount, "AdaptateurFournisseur.lire_quotas",
		func(a any) bool { _, ok := a.(ReadsQuotas); return ok },
		func(a, c any) string { return a.(ReadsQuotas).ReadQuotasCondition(account(c)) }},
}

// methodName: the part after the dot (`lire_contexte`).
func (c Capability) methodName() string {
	if i := strings.LastIndexByte(c.Method, '.'); i >= 0 {
		return c.Method[i+1:]
	}
	return c.Method
}

// Naming: the name of an adapter for the "non" reasons.
type Naming interface{ Name() string }

// CapabilitiesOf follows `agora_contrat.capacites_de`: for each capability of
// the level (and of the scope, if given), Yes or No. A precondition that
// panics says "non", with the type of the error, never its message.
func CapabilitiesOf(a any, level, scope string, ctx any) map[string]State {
	return capabilitiesOf(a, level, scope, ctx, true)
}

// StaticCapabilitiesOf introspects which capabilities of the level (and scope,
// if given) an adapter implements without evaluating live preconditions.
func StaticCapabilitiesOf(a any, level, scope string) map[string]State {
	return capabilitiesOf(a, level, scope, nil, false)
}

func capabilitiesOf(a any, level, scope string, ctx any, checkConditions bool) map[string]State {
	name := fmt.Sprintf("%T", a)
	if n, ok := a.(Naming); ok && n.Name() != "" {
		name = n.Name()
	}
	var why map[string]string
	if p, ok := a.(WhyNot); ok {
		why = p.WhyNot()
	}
	var notApp map[string]string
	if na, ok := a.(NotApplicable); ok {
		notApp = na.NotApplicable()
	}
	var means map[string]Means
	if m, ok := a.(AllMeans); ok {
		means = m.AllMeans()
	}
	// An unrecognized session (`No`): each precondition of session scope
	// says it first (`if isinstance(session, C.Non): return session.raison`,
	// in each Python adapter).
	var nonCtx *No
	if checkConditions {
		switch x := ctx.(type) {
		case No:
			nonCtx = &x
		case *No:
			nonCtx = x
		}
	}
	out := map[string]State{}
	for _, c := range Vocabulary {
		if c.Level != level || (scope != "" && c.Scope != scope) {
			continue
		}
		meth := c.methodName()
		if !c.Holds(a) {
			if reason, ok := notApp[c.ID]; ok {
				reason = strings.Join(strings.Fields(reason), " ")
				if reason == "" {
					reason = fmt.Sprintf("not applicable to %s", name)
				}
				out[c.ID] = No{
					Reason: Truncate(reason, MaxReason),
					Kind:   apiv3.CapabilityNotApplicable,
				}
				continue
			}
			reason := fmt.Sprintf("adapter %s does not implement %s()", name, meth)
			if more := why[c.ID]; more != "" {
				reason += " : " + more
			}
			no := No{Reason: reason, Kind: apiv3.CapabilityUnsupported}
			if c.ID == "agora/account.quota.read" {
				no.Code = apiv3.QuotaReadUnmeasured
			}
			out[c.ID] = no
			continue
		}
		if checkConditions {
			r := ""
			if nonCtx != nil && c.Scope == ScopeSession {
				r = nonCtx.Reason
			} else {
				r = condition(c, a, ctx, meth)
			}
			if r != "" {
				no := No{
					Reason: Truncate(strings.Join(strings.Fields(r), " "), MaxReason),
					Kind:   apiv3.CapabilityUnavailable,
				}
				if c.ID == "agora/account.quota.read" {
					if coded, ok := a.(ReadsQuotasWithCode); ok {
						no.Code = quotaConditionCode(coded, account(ctx))
					}
					if no.Code == "" {
						no.Code = apiv3.QuotaReadReadFailed
					}
				}
				out[c.ID] = no
				continue
			}
		}
		m, ok := means[c.ID]
		if !ok {
			m = Means{Via: meth, Reliability: Assumed}
		}
		o := Yes{Via: m.Via, Reliability: m.Reliability}
		if checkConditions {
			if p, ok := a.(Details); ok {
				o.Detail = p.Detail(c.ID, ctx)
			}
		}
		if sc, ok := a.(SubCapabilities); ok {
			o.Modes = sc.Modes(c.ID, ctx)
		}
		out[c.ID] = o
	}
	return out
}

func condition(c Capability, a, ctx any, meth string) (r string) {
	defer func() {
		if e := recover(); e != nil {
			r = fmt.Sprintf("unreadable precondition for %s() (%T)", meth, e)
		}
	}()
	return c.Condition(a, ctx)
}

func quotaConditionCode(a ReadsQuotasWithCode, acc LocalAccount) (code apiv3.QuotaReadCode) {
	defer func() {
		if recover() != nil {
			code = apiv3.QuotaReadReadFailed
		}
	}()
	return apiv3.NormalizeQuotaReadCode(string(a.ReadQuotasConditionCode(acc)))
}

// MultipleSessionsPerProcess: optional, one process of the tool carries
// several sessions (ZCode: one `zcode-cli` per workspace). The deliverer
// then does not replace a served session with another of the same process,
// and the PID does not designate a session.
type MultipleSessionsPerProcess interface{ MultipleSessionsPerProcess() bool }
