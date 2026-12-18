package contract

import (
	"strings"

	"agora/connector/internal/pyjson"
)

// SubCapabilities: optional, the sub-capabilities (`modes`) an adapter holds
// for a present capability, in its context; nil: none.
type SubCapabilities interface {
	Modes(id string, ctx any) []string
}

// ModelCatalog: optional, without capability: the models the tool
// accepts at the spawn of a session (`--model` for Claude Code, the `model`
// field of session/create for ZCode), MaxModels at most, identifiers in the
// tool's dialect — what the connector declares (field `modeles` of the
// installation) and checks again at spawn. Dynamic when the tool allows it,
// static fallback otherwise.
type ModelCatalog interface {
	CatalogModels() []CatalogModel
}

// AccountProvider: optional, without capability: the provider of the single
// subscription account this tool's installation draws on ("": none known, or
// several accounts). The connector wires it before reading the catalogue, so
// a tool that serves several providers lists the models of the account
// actually configured on this machine. Rules that depend on the account
// (zero-cost and the like) stay keyed by the account's provider.
type AccountProvider interface {
	WireAccountProvider(provider string)
}

// MultiAccountCatalog: optional, without capability: returns the model catalog
// for a specific provider (for example "opencode", "openrouter", or a local
// OpenAI-compatible provider) without mutating a single shared provider slot on
// the adapter.
type MultiAccountCatalog interface {
	CatalogModelsFor(provider string) []CatalogModel
}

// ParallelAccounts: optional, without capability: declares whether the tool
// adapter can run sessions against multiple distinct accounts in parallel on
// the same machine installation without cross-account interference.
type ParallelAccounts interface {
	SupportsParallelAccounts() bool
}

// ToolSupportsParallelAccounts reports whether t declares support for running
// multiple distinct accounts in parallel on the same machine installation.
func ToolSupportsParallelAccounts(t Tool) bool {
	if p, ok := t.(ParallelAccounts); ok {
		return p.SupportsParallelAccounts()
	}
	return false
}

// MaxModelWindow: the bound of the declared window, the same as the server
// route (`FENETRE_MODELE_MAX` of `domain/lancement.py`) — beyond it, the
// whole declaration would be refused with a 422.
const MaxModelWindow = 100_000_000

// ConfModels: the catalogue set in the machine's configuration (the
// tool's section, key "modeles") — the static fallback wanted by the user
// ("at worst we will set it statically"): a bare string or a described entry
// `{id, libelle?, defaut?, fenetre?}`, like the declaration on the server
// side (the window of the fallback can be set by hand). nil: nothing set
// (the dynamic catalogue serves).
func ConfModels(conf *pyjson.Object) []CatalogModel {
	l := pyjson.List(conf.Get("modeles"))
	if len(l) == 0 {
		return nil
	}
	var out []CatalogModel
	for _, x := range l {
		if o := pyjson.Obj(x); o != nil {
			if id := cleanModel(pyjson.Str(o.Get("id"))); id != "" {
				window := 0
				if n, ok := pyjson.Int(o.Get("fenetre")); ok && n >= 1 && n <= MaxModelWindow {
					window = int(n)
				}
				out = append(out, CatalogModel{ID: id,
					Label:   strings.TrimSpace(Truncate(pyjson.Str(o.Get("libelle")), MaxModelLabel)),
					Default: pyjson.Truthy(o.Get("defaut")), Window: window})
			}
			continue
		}
		if id := cleanModel(pyjson.Str(x)); id != "" {
			out = append(out, CatalogModel{ID: id})
		}
	}
	return out
}

// cleanModel: an identifier in the dialect of the server route (1 to 100
// characters, bounds of `ModeleIn` / `sessions.modele`).
func cleanModel(s string) string {
	return Truncate(strings.TrimSpace(s), 100)
}
