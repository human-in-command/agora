package opencode

// The model catalog and the zero-cost rule.
//
// The OpenRouter account of this machine is a key capped at $0: a paid model is
// refused by OpenRouter itself (HTTP 403, "Key limit exceeded"). The connector
// adds its own guard so that a spawn never even asks for one: an `openrouter/…`
// identifier must be a `:free` variant or the Free Models Router (FreeRouter),
// at spawn and on each turn. The guard is keyed by the model's provider,
// whatever account this installation draws on.
//
// The catalog is read from `opencode models <provider> --verbose` (measured on
// 1.19.6), the provider wired by the connector from the account this
// installation draws on (default: openrouter): for each model, a line
// `provider/<id>` followed by its JSON object (`cost`, `limit.context`,
// `capabilities.toolcall`). For the zero-cost provider only the `:free` models
// and the router, all at zero announced cost, are offered. The machine
// configuration (`modeles`) replaces the CLI catalogue when it is set.

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
)

const (
	// FreeProvider: the provider whose models must be free (see freeModel).
	FreeProvider = "openrouter"
	freeSuffix   = ":free"
	// FreeRouter: OpenRouter's Free Models Router, an exact identifier (it ends
	// with "/free", not with the suffix). Each request goes to a free model
	// available at call time, so a level given to it does not go stale as one
	// given to a `:free` model does when that model leaves the free tier.
	FreeRouter = FreeProvider + "/" + FreeProvider + "/free"

	modelsFreshness = 6 * time.Hour
	modelsRetry     = 5 * time.Minute
)

// freeModel reports whether id is what the zero-cost account may ask of
// OpenRouter: a `:free` variant, or the Free Models Router.
func freeModel(id string) bool {
	return strings.HasSuffix(id, freeSuffix) || id == FreeRouter
}

// modelRe: `provider/model`, as `--model` takes it (the model may itself carry
// slashes and a `:variant`).
var modelRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,39}/[A-Za-z0-9][A-Za-z0-9._:/@+-]{0,98}$`)

// ModelAllowed (pure): nil if the model can be asked of OpenCode — readable,
// and free (a `:free` variant or the router) when it is served by OpenRouter.
func ModelAllowed(model string) error {
	if !modelRe.MatchString(model) || len(model) > 100 {
		return fmt.Errorf("unreadable model %q for opencode (expected provider/model)", model)
	}
	provider, _, _ := strings.Cut(model, "/")
	if provider == FreeProvider && !freeModel(model) {
		return fmt.Errorf("model %q refused: only OpenRouter %s models and %s are allowed (key capped at $0)",
			model, freeSuffix, FreeRouter)
	}
	return nil
}

// verboseModel: what the catalog keeps of a model's JSON object.
type verboseModel struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Cost *struct {
		Input  float64 `json:"input"`
		Output float64 `json:"output"`
	} `json:"cost"`
	Limit struct {
		Context int `json:"context"`
	} `json:"limit"`
	Capabilities struct {
		ToolCall bool `json:"toolcall"`
	} `json:"capabilities"`
}

// VerboseModels (pure): the free OpenRouter models of `opencode models
// openrouter --verbose` — `:free` or the router, zero cost, able to call tools
// — in a stable order (the largest window first, then the identifier),
// contract.MaxModels at most. The default is the first one.
func VerboseModels(output string) []contract.CatalogModel {
	return VerboseModelsFor(FreeProvider, output)
}

// VerboseModelsFor (pure): the models of one provider in
// `opencode models <provider> --verbose`, able to call tools, in the same
// stable order, contract.MaxModels at most; the default is the first. The
// account's own rules stay keyed by the provider: for the zero-cost account
// (FreeProvider) only the `:free` variants and the router, at zero announced
// cost, are offered; another provider's catalogue is what the tool's own
// configuration serves.
func VerboseModelsFor(provider, output string) []contract.CatalogModel {
	if provider == "" {
		provider = FreeProvider
	}
	freeOnly := provider == FreeProvider
	var out []contract.CatalogModel
	seen := map[string]bool{}
	lines := strings.Split(output, "\n")
	for n := 0; n < len(lines); n++ {
		id := strings.TrimSpace(lines[n])
		if !strings.HasPrefix(id, provider+"/") || strings.ContainsAny(id, " {") {
			continue
		}
		// The JSON object follows, up to the next closing brace at the start of a line.
		var obj strings.Builder
		m := n + 1
		for ; m < len(lines); m++ {
			obj.WriteString(lines[m])
			obj.WriteByte('\n')
			if strings.HasPrefix(lines[m], "}") {
				break
			}
		}
		n = m
		var v verboseModel
		if json.Unmarshal([]byte(obj.String()), &v) != nil {
			continue
		}
		if seen[id] || ModelAllowed(id) != nil {
			continue
		}
		if !v.Capabilities.ToolCall {
			continue
		}
		if freeOnly && (!freeModel(id) || v.Cost == nil || v.Cost.Input != 0 || v.Cost.Output != 0) {
			continue
		}
		seen[id] = true
		w := v.Limit.Context
		if w < 0 || w > contract.MaxModelWindow {
			w = 0
		}
		out = append(out, contract.CatalogModel{ID: id,
			Label:  strings.TrimSpace(contract.Truncate(strings.Join(strings.Fields(v.Name), " "), contract.MaxModelLabel)),
			Window: w})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Window != out[j].Window {
			return out[i].Window > out[j].Window
		}
		return out[i].ID < out[j].ID
	})
	if len(out) > contract.MaxModels {
		out = out[:contract.MaxModels]
	}
	if len(out) > 0 {
		out[0].Default = true
	}
	return out
}

// readCLIModels: `<binary> models <provider> --verbose`, its standard output.
func readCLIModels(bin, provider string) (string, error) {
	if provider == "" {
		provider = FreeProvider
	}
	cmd, end := machine.CommandWithTimeout(60*time.Second, bin, "models", provider, "--verbose")
	defer end()
	hideWindow(cmd)
	out, err := cmd.Output()
	return string(out), err
}

// WireAccountProvider (contract.AccountProvider): the provider of the account
// this installation draws on, wired by the connector before the catalogue is
// read. "" (no unique account known) reads the default provider's catalogue.
func (a *Agent) WireAccountProvider(provider string) {
	a.mmu.Lock()
	if provider != a.accountProvider {
		a.accountProvider = provider
		a.modelsRead = nil // another provider's catalogue must not serve as this one's
		a.modelsProvider = ""
	}
	a.mmu.Unlock()
}

// catalogProvider: the provider whose catalogue is read now.
func (a *Agent) catalogProvider() string {
	a.mmu.Lock()
	defer a.mmu.Unlock()
	if a.accountProvider == "" {
		return FreeProvider
	}
	return a.accountProvider
}

// CatalogModels: contract.ModelCatalog. The machine configuration first (its
// entries held to ModelAllowed), then the CLI catalogue of the wired
// provider (cached; a provider change re-reads).
func (a *Agent) CatalogModels() []contract.CatalogModel {
	if l := contract.ConfModels(a.conf); l != nil {
		var kept []contract.CatalogModel
		for _, m := range l {
			if ModelAllowed(m.ID) == nil {
				kept = append(kept, m)
			}
		}
		return kept
	}
	provider := a.catalogProvider()
	bin := a.binary("")
	var modTime time.Time
	if st, err := os.Stat(bin); bin != "" && err == nil {
		modTime = st.ModTime()
	}
	a.mmu.Lock()
	defer a.mmu.Unlock()
	changed := bin != a.binaryModels || !modTime.Equal(a.modelsModTime) || provider != a.modelsProvider
	if provider != a.modelsProvider {
		a.modelsRead = nil // another provider's catalogue must not serve as this one's
	}
	freshEnough := len(a.modelsRead) > 0 && !changed && time.Since(a.modelsTriedAt) < modelsFreshness
	if bin != "" && !freshEnough && (changed || time.Since(a.modelsTriedAt) >= modelsRetry) && a.readModels != nil {
		output, err := a.readModels(bin, provider)
		if l := VerboseModelsFor(provider, output); err == nil && len(l) > 0 {
			a.modelsRead = l
		} else {
			a.journal("models not re-read (opencode models: %s, %d readable model(s) for %s)", exitCode(err), len(l), provider)
		}
		a.binaryModels, a.modelsModTime, a.modelsTriedAt, a.modelsProvider = bin, modTime, time.Now(), provider
	}
	return append([]contract.CatalogModel(nil), a.modelsRead...)
}

// defaultModel: the model of a spawn that asks for none — the catalog's
// default ("": none known, the spawn is refused rather than left to OpenCode's
// own default, which may be a paid model).
func (a *Agent) defaultModel() string {
	l := a.CatalogModels()
	for _, m := range l {
		if m.Default {
			return m.ID
		}
	}
	if len(l) > 0 {
		return l[0].ID
	}
	return ""
}

// windowOf: the context window the catalog gives for a model, 0 if unknown.
func (a *Agent) windowOf(model string) int {
	if model == "" {
		return 0
	}
	a.mmu.Lock()
	l := append([]contract.CatalogModel(nil), a.modelsRead...)
	a.mmu.Unlock()
	if c := contract.ConfModels(a.conf); c != nil {
		l = c
	}
	for _, m := range l {
		if m.ID == model {
			return m.Window
		}
	}
	return 0
}
