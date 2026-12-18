package opencode

// The model catalog and the zero-cost rule.
//
// The OpenRouter account of this machine is a key capped at $0: a paid model is
// refused by OpenRouter itself (HTTP 403, "Key limit exceeded"). The connector
// adds its own guard so that a spawn never even asks for one: an `openrouter/…`
// identifier must be a `:free` variant or the Free Models Router (FreeRouter),
// at spawn and on each turn. The guard is keyed by the model's provider,
// whatever account this installation draws on. The Kilo Gateway account is
// held to the same rule: a `kilo/…` identifier must be a `:free` variant or
// the Kilo free auto-router (KiloFreeRouter), and a paid Kilo model is never
// offered, whatever cost its `:free` name advertises. Requesty is held to
// its zero-cost whitelist (RequestyWhitelist): any other `requesty/…`
// identifier is refused, whatever cost it advertises.
//
// The catalog is read from `opencode models <provider> --verbose` (measured on
// 1.19.6), the provider wired by the connector from the account this
// installation draws on (default: KeylessProvider): for each model, a line
// `provider/<id>` followed by its JSON object (`cost`, `limit.context`,
// `capabilities.toolcall`). For the zero-cost and Kilo providers only the
// `:free` models and the free router, all at zero announced cost, are
// offered (Requesty: only its whitelist, at zero cost). The machine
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
	"agora/connector/internal/tools/turnspine"
)

const (
	// FreeProvider: the provider whose models must be free (see freeModel).
	FreeProvider = "openrouter"
	freeSuffix   = ":free"
	// KeylessProvider: the provider OpenCode serves without any account
	// (OpenCode Zen). It is what the catalog and a spawn fall back to when the
	// connector wires no account's provider, and then only its models at zero
	// announced cost are read.
	KeylessProvider = "opencode"
	// FreeRouter: OpenRouter's Free Models Router, an exact identifier (it ends
	// with "/free", not with the suffix). Each request goes to a free model
	// available at call time, so a level given to it does not go stale as one
	// given to a `:free` model does when that model leaves the free tier.
	FreeRouter = FreeProvider + "/" + FreeProvider + "/free"
	// KiloProvider: Kilo Gateway, served by OpenCode under this provider. Its
	// account is free-tier only (see kiloFreeModel).
	KiloProvider = "kilo"
	// KiloFreeRouter: Kilo's free auto-router, an exact identifier like
	// FreeRouter (`kilo/kilo-auto/free`).
	KiloFreeRouter = KiloProvider + "/kilo-auto/free"
	// RequestyProvider: Requesty, served by OpenCode under this provider.
	// Its account is free-tier only (see requestyWhitelistedModel).
	RequestyProvider = "requesty"

	modelsFreshness = 6 * time.Hour
	modelsRetry     = 5 * time.Minute
)

// freeModel reports whether id is what the zero-cost account may ask of
// OpenRouter: a `:free` variant, or the Free Models Router.
func freeModel(id string) bool {
	return strings.HasSuffix(id, freeSuffix) || id == FreeRouter
}

// FreeRuleModel reports whether model is what a zero-cost Odea account of
// provider may be launched on, for any tool served by that provider
// (OpenCode, Pi): OpenRouter — a `:free` variant or the Free Models Router;
// Kilo Gateway — a `:free` variant or the free auto-router; Requesty — its
// zero-cost whitelist. Any other provider: true. Shared by the adapters of the
// tools served on those accounts, so the rule lives here once.
func FreeRuleModel(provider, model string) bool {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case FreeProvider:
		return freeModel(model)
	case KiloProvider:
		return kiloFreeModel(model)
	case RequestyProvider:
		return requestyWhitelistedModel(model)
	}
	return true
}

// kiloFreeModel reports whether id is what the free Kilo Gateway account may
// ask of Kilo: a `:free` variant, or the Kilo free auto-router.
func kiloFreeModel(id string) bool {
	return strings.HasSuffix(id, freeSuffix) || id == KiloFreeRouter
}

// RequestyWhitelist: the zero-cost models the free Requesty account may
// ask of Requesty, mirroring `provider.requesty.whitelist` in the machine's
// OpenCode configuration (see the Requesty provider in
// internal/providers). Full identifiers, lowercased.
var RequestyWhitelist = map[string]bool{
	RequestyProvider + "/google/gemma-4-31b-it":                         true,
	RequestyProvider + "/nvidia/nemotron-3-ultra-550b-a55b":             true,
	RequestyProvider + "/nvidia/nemotron-3.5-lightning-30b-a3b":         true,
	RequestyProvider + "/nvidia/nemotron-3-nano-omni-30b-a3b-reasoning": true,
}

// requestyWhitelistedModel reports whether id is on the Requesty whitelist.
func requestyWhitelistedModel(id string) bool {
	return RequestyWhitelist[strings.ToLower(id)]
}

// modelRe: `provider/model`, as `--model` takes it (the model may itself carry
// slashes and a `:variant`).
var modelRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,39}/[A-Za-z0-9][A-Za-z0-9._:/@+-]{0,98}$`)

// ModelAllowed (pure): nil if the model can be asked of OpenCode — readable,
// and free (a `:free` variant or the router) when it is served by OpenRouter
// or by Kilo Gateway, whitelisted when it is served by Requesty.
func ModelAllowed(model string) error {
	if !modelRe.MatchString(model) || len(model) > 100 {
		return fmt.Errorf("unreadable model %q for opencode (expected provider/model)", model)
	}
	provider, _, _ := strings.Cut(model, "/")
	if provider == FreeProvider && !freeModel(model) {
		return fmt.Errorf("model %q refused: only OpenRouter %s models and %s are allowed (key capped at $0)",
			model, freeSuffix, FreeRouter)
	}
	if provider == KiloProvider && !kiloFreeModel(model) {
		return fmt.Errorf("model %q refused: only Kilo %s models and %s are allowed (free tier only)",
			model, freeSuffix, KiloFreeRouter)
	}
	if provider == RequestyProvider && !requestyWhitelistedModel(model) {
		return fmt.Errorf("model %q refused: only the zero-cost Requesty whitelist models are allowed (free tier only)", model)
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
// contract.MaxModels at most. The default is the first one. An error is
// returned when the output is truncated (incomplete trailing JSON block).
func VerboseModels(output string) ([]contract.CatalogModel, error) {
	return VerboseModelsFor(FreeProvider, output)
}

// VerboseModelsFor (pure): the models of one provider in
// `opencode models <provider> --verbose`, able to call tools, in the same
// stable order, contract.MaxModels at most; the default is the first. The
// account's own rules stay keyed by the provider: for the zero-cost account
// (FreeProvider) and for Kilo Gateway (KiloProvider) only the `:free`
// variants and the free router, at zero announced cost, are offered; for
// Requesty (RequestyProvider) only its whitelist, at zero announced cost; for
// OpenCode Zen (KeylessProvider) only models at zero announced cost; another provider's catalogue is what the tool's own configuration serves.
// Returns an error if the output is truncated.
func VerboseModelsFor(provider, output string) ([]contract.CatalogModel, error) {
	if provider == "" {
		provider = FreeProvider
	}
	freeOnly := provider == FreeProvider || provider == KiloProvider || provider == RequestyProvider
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
		closed := false
		m := n + 1
		for ; m < len(lines); m++ {
			obj.WriteString(lines[m])
			obj.WriteByte('\n')
			if strings.HasPrefix(lines[m], "}") {
				closed = true
				break
			}
		}
		n = m
		var v verboseModel
		if !closed || json.Unmarshal([]byte(obj.String()), &v) != nil {
			if !closed || !hasNonBlankLine(lines[m+1:]) {
				return nil, fmt.Errorf("truncated output: incomplete JSON block for %s", id)
			}
			continue
		}
		if seen[id] || ModelAllowed(id) != nil {
			continue
		}
		if !v.Capabilities.ToolCall {
			continue
		}
		if freeOnly && (!freeModel(id) && !kiloFreeModel(id) && !requestyWhitelistedModel(id) || v.Cost == nil || v.Cost.Input != 0 || v.Cost.Output != 0) {
			continue
		}
		if provider == KeylessProvider && (v.Cost == nil || v.Cost.Input != 0 || v.Cost.Output != 0) {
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
	if last := lastNonBlankLine(lines); last != "" && last != "}" {
		return nil, fmt.Errorf("truncated output: listing does not end with a closed JSON block")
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
	return out, nil
}

// ModelsFor (pure): the models of one provider in the output of `opencode
// models`, whichever CLI wrote it: the verbose listing of 1.x (JSON objects), or
// the plain `provider/id` lines of 2.x.
func ModelsFor(provider, output string) ([]contract.CatalogModel, error) {
	for _, l := range strings.Split(output, "\n") {
		if strings.TrimSpace(l) == "{" {
			return VerboseModelsFor(provider, output)
		}
	}
	return PlainModelsFor(provider, output), nil
}

// PlainModelsFor (pure): the models of one provider in the plain listing of
// 2.x, which announces neither cost, window nor capabilities: the zero-cost rule
// goes by identifier. The providers held to it keep their own rule (OpenRouter and
// Kilo: `:free` and the free router; Requesty: its whitelist); OpenCode Zen only
// the identifiers ending in `-free`; another provider's list is what its
// configuration serves. Stable order (identifier), contract.MaxModels at most.
func PlainModelsFor(provider, output string) []contract.CatalogModel {
	if provider == "" {
		provider = KeylessProvider
	}
	var out []contract.CatalogModel
	seen := map[string]bool{}
	for _, raw := range strings.Split(output, "\n") {
		id := strings.TrimSpace(raw)
		if !strings.HasPrefix(id, provider+"/") || strings.ContainsAny(id, " \t{") || seen[id] || ModelAllowed(id) != nil {
			continue
		}
		if provider == KeylessProvider && !strings.HasSuffix(id, "-free") && !strings.HasSuffix(id, freeSuffix) {
			continue
		}
		if (provider == FreeProvider || provider == KiloProvider || provider == RequestyProvider) &&
			!freeModel(id) && !kiloFreeModel(id) && !requestyWhitelistedModel(id) {
			continue
		}
		seen[id] = true
		out = append(out, contract.CatalogModel{ID: id})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	if len(out) > contract.MaxModels {
		out = out[:contract.MaxModels]
	}
	if len(out) > 0 {
		out[0].Default = true
	}
	return out
}

func hasNonBlankLine(lines []string) bool {
	for _, l := range lines {
		if strings.TrimSpace(l) != "" {
			return true
		}
	}
	return false
}

func lastNonBlankLine(lines []string) string {
	for i := len(lines) - 1; i >= 0; i-- {
		if s := strings.TrimSpace(lines[i]); s != "" {
			return s
		}
	}
	return ""
}

// readCLIModels: `<binary> models <provider> --verbose`, its standard output.
// Stdout is written to a temporary file rather than a pipe: with OpenCode
// 1.19.6 (Bun), the process can exit 0 before a pipe is drained, truncating
// the end of the catalog (GH #436).
func readCLIModels(bin, provider string) (string, error) {
	if provider == "" {
		provider = KeylessProvider
	}
	// 2.x: `models` takes no option and lists every provider's `provider/id`.
	args := []string{"models", provider, "--verbose"}
	if ModernCLI(versionOf(bin)) {
		args = []string{"models"}
	}
	return readStdoutViaTempFile("", func(stdout *os.File) error {
		cmd, end := machine.CommandWithTimeout(60*time.Second, bin, args...)
		defer end()
		turnspine.HideWindow(cmd)
		cmd.Stdout = stdout
		return cmd.Run()
	})
}

func readStdoutViaTempFile(tempDir string, run func(stdout *os.File) error) (string, error) {
	f, err := os.CreateTemp(tempDir, "opencode-models-*.out")
	if err != nil {
		return "", err
	}
	path := f.Name()
	defer os.Remove(path)

	runErr := run(f)
	closeErr := f.Close()
	if runErr != nil {
		return "", runErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	out, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// providerCatalogCache holds the cached CLI catalog for a single provider so
// multiple accounts on different providers never clobber each other.
type providerCatalogCache struct {
	models  []contract.CatalogModel
	binary  string
	modTime time.Time
	triedAt time.Time
}

// WireAccountProvider (contract.AccountProvider): the provider of the account
// this installation draws on, wired by the connector before the catalogue is
// read. "" (no unique account known) reads the KeylessProvider catalogue.
func (a *Agent) WireAccountProvider(provider string) {
	a.mmu.Lock()
	if provider != a.AccountProvider {
		a.AccountProvider = provider
		a.modelsRead = nil // another provider's catalogue must not serve as this one's
		a.modelsProvider = ""
	}
	a.mmu.Unlock()
}

// catalogProvider: the provider whose catalogue is read now.
func (a *Agent) catalogProvider() string {
	a.mmu.Lock()
	defer a.mmu.Unlock()
	if a.AccountProvider == "" {
		return KeylessProvider
	}
	return a.AccountProvider
}

// CatalogModels: contract.ModelCatalog. The machine configuration first (its
// entries held to ModelAllowed), then the CLI catalogue of the wired
// provider (cached per provider).
func (a *Agent) CatalogModels() []contract.CatalogModel {
	if l := contract.ConfModels(a.Conf); l != nil {
		var kept []contract.CatalogModel
		for _, m := range l {
			if ModelAllowed(m.ID) == nil {
				kept = append(kept, m)
			}
		}
		return kept
	}
	return a.CatalogModelsFor(a.catalogProvider())
}

// CatalogModelsFor: contract.MultiAccountCatalog. Returns the model catalog
// for a specific provider without mutating a shared provider slot on the
// adapter. Each provider maintains its own cache entry.
func (a *Agent) CatalogModelsFor(provider string) []contract.CatalogModel {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "" {
		provider = KeylessProvider
	}
	if l := contract.ConfModels(a.Conf); l != nil {
		var kept []contract.CatalogModel
		for _, m := range l {
			if ModelAllowed(m.ID) == nil && strings.HasPrefix(m.ID, provider+"/") {
				kept = append(kept, m)
			}
		}
		return kept
	}
	bin := a.binary("")
	var modTime time.Time
	if st, err := os.Stat(bin); bin != "" && err == nil {
		modTime = st.ModTime()
	}
	a.mmu.Lock()
	defer a.mmu.Unlock()
	if a.modelsByProvider == nil {
		a.modelsByProvider = map[string]*providerCatalogCache{}
	}
	entry := a.modelsByProvider[provider]
	if entry == nil {
		entry = &providerCatalogCache{}
		a.modelsByProvider[provider] = entry
	}
	// Honor tests that adjust a.modelsTriedAt directly for the active provider.
	triedAt := entry.triedAt
	if provider == a.modelsProvider && !a.modelsTriedAt.IsZero() && (triedAt.IsZero() || a.modelsTriedAt.Before(triedAt)) {
		triedAt = a.modelsTriedAt
	}
	changed := bin != entry.binary || !modTime.Equal(entry.modTime)
	freshEnough := len(entry.models) > 0 && !changed && time.Since(triedAt) < modelsFreshness
	if bin != "" && !freshEnough && (changed || time.Since(triedAt) >= modelsRetry) && a.readModels != nil {
		output, err := a.readModels(bin, provider)
		var l []contract.CatalogModel
		var parseErr error
		if err == nil {
			l, parseErr = ModelsFor(provider, output)
		}
		if err == nil && parseErr == nil && len(l) > 0 {
			entry.models = l
		} else if parseErr != nil {
			a.SpineJournal("models not re-read (opencode models: %v, for %s)", parseErr, provider)
		} else {
			a.SpineJournal("models not re-read (opencode models: %s, %d readable model(s) for %s)", turnspine.ExitCode(err), len(l), provider)
		}
		now := time.Now()
		entry.binary, entry.modTime, entry.triedAt = bin, modTime, now
		a.binaryModels, a.modelsModTime, a.modelsTriedAt, a.modelsProvider, a.modelsRead = bin, modTime, now, provider, entry.models
	}
	return append([]contract.CatalogModel(nil), entry.models...)
}

// defaultModel: the model of a spawn that asks for none — the catalog's
// default ("": none known, the spawn is refused rather than left to OpenCode's
// own default, which may be a paid model).
func (a *Agent) defaultModel() string {
	return a.defaultModelFor(a.catalogProvider())
}

// defaultModelFor returns the default model for a specific provider.
func (a *Agent) defaultModelFor(provider string) string {
	var l []contract.CatalogModel
	if provider == "" {
		l = a.CatalogModels()
	} else {
		l = a.CatalogModelsFor(provider)
	}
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
	if c := contract.ConfModels(a.Conf); c != nil {
		for _, m := range c {
			if m.ID == model {
				return m.Window
			}
		}
	}
	a.mmu.Lock()
	defer a.mmu.Unlock()
	if prov, _, ok := strings.Cut(model, "/"); ok {
		if entry := a.modelsByProvider[prov]; entry != nil {
			for _, m := range entry.models {
				if m.ID == model {
					return m.Window
				}
			}
		}
	}
	for _, entry := range a.modelsByProvider {
		for _, m := range entry.models {
			if m.ID == model {
				return m.Window
			}
		}
	}
	for _, m := range a.modelsRead {
		if m.ID == model {
			return m.Window
		}
	}
	return 0
}
