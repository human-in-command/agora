package pi

// The model catalog of Pi and its accounts.
//
// Pi serves many providers at once; the models are read from Pi itself (the
// one-shot RPC command `get_available_models`, the same registry `--list-models`
// prints as a table), so the catalog is what Pi really offers, filtered per
// provider for the account wired by the connector (contract.MultiAccountCatalog,
// like OpenCode). Identifiers are `provider/modelId`, the form Pi's `--model`
// takes.
//
// Credentials are Pi's own (`~/.pi/agent/auth.json`, or the provider's
// environment variable): a provider without a key readable by Pi gets no
// catalog and any launch on it is refused with that reason — no key is ever
// copied from another tool's configuration.
//
// The zero-cost rule of the free accounts (OpenRouter `:free` / the free
// router, Kilo, Requesty) is the one OpenCode holds — shared, not copied
// (opencode.FreeRuleModel).

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/tools/opencode"
)

// modelRe: `provider/model`, as `--model` takes it (the model id may itself
// carry slashes, a `:variant`, and a leading `~` — an OpenRouter featured mark).
var modelRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,39}/[~A-Za-z0-9][A-Za-z0-9._:/@+~-]{0,98}$`)

// ModelAllowed (pure): nil if the model can be asked of Pi — readable, and
// zero-cost when it is served by a provider whose Odea accounts are free-tier
// (the shared rule, opencode.FreeRuleModel).
func ModelAllowed(model string) error {
	model = strings.TrimSpace(model)
	if !modelRe.MatchString(model) || len(model) > 100 {
		return fmt.Errorf("unreadable model %q for pi (expected provider/model)", model)
	}
	provider, _, _ := strings.Cut(model, "/")
	if !opencode.FreeRuleModel(provider, model) {
		return fmt.Errorf("model %q refused: only zero-cost models of provider %s may be launched on a free account", model, provider)
	}
	return nil
}

// verboseModel: what the catalog keeps of one model of `get_available_models`.
type verboseModel struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Provider      string `json:"provider"`
	ContextWindow int    `json:"contextWindow"`
}

// ParseModelsRecord (pure): the models of one `get_available_models` response
// record (the `data.models` array).
func ParseModelsRecord(raw []byte) ([]verboseModel, error) {
	var rec struct {
		Type    string `json:"type"`
		Command string `json:"command"`
		Success bool   `json:"success"`
		Data    struct {
			Models []verboseModel `json:"models"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &rec); err != nil {
		return nil, err
	}
	if rec.Type == "response" && !rec.Success {
		return nil, fmt.Errorf("pi refused get_available_models")
	}
	return rec.Data.Models, nil
}

// providerEnvVars: the environment variable each built-in provider reads its API
// key from (Pi's own documentation, providers.md); a provider with its key in
// auth.json or in one of these variables is readable by Pi.
var providerEnvVars = map[string]string{
	"anthropic": "ANTHROPIC_API_KEY", "openai": "OPENAI_API_KEY", "google": "GEMINI_API_KEY",
	"mistral": "MISTRAL_API_KEY", "groq": "GROQ_API_KEY", "cerebras": "CEREBRAS_API_KEY",
	"xai": "XAI_API_KEY", "openrouter": "OPENROUTER_API_KEY", "deepseek": "DEEPSEEK_API_KEY",
	"nvidia": "NVIDIA_API_KEY", "github-copilot": "COPILOT_GITHUB_TOKEN",
	"zai": "ZAI_API_KEY", "zai-cn": "ZAI_CODING_CN_API_KEY", "opencode": "OPENCODE_API_KEY",
	"huggingface": "HF_TOKEN", "fireworks": "FIREWORKS_API_KEY", "together": "TOGETHER_API_KEY",
	"baseten": "BASETEN_API_KEY", "moonshot": "MOONSHOT_API_KEY", "minimax": "MINIMAX_API_KEY",
	"qwen-team": "QWEN_TOKEN_PLAN_TEAM_API_KEY", "qwen-individual": "QWEN_TOKEN_PLAN_INDIVIDUAL_API_KEY",
	"xiaomi": "XIAOMI_API_KEY", "vercel-ai-gateway": "AI_GATEWAY_API_KEY", "radius": "RADIUS_API_KEY",
}

// agentDir: Pi's configuration directory (PI_CODING_AGENT_DIR, else
// ~/.pi/agent).
func (a *Agent) agentDir() string {
	if a.getenv != nil {
		if d := strings.TrimSpace(a.getenv("PI_CODING_AGENT_DIR")); d != "" {
			return machine.Expand(d)
		}
	}
	if a.Home == "" {
		return ""
	}
	return filepath.Join(a.Home, ".pi", "agent")
}

// readAuthProviders: the providers Pi can authenticate or call itself — the
// keys of auth.json (stored credentials) and of models.json `providers` (custom
// endpoints with their own baseUrl/key). Keys only: no value is ever read.
func (a *Agent) readAuthProviders() map[string]bool {
	out := map[string]bool{}
	for _, name := range []string{"auth.json", "models.json"} {
		raw, err := os.ReadFile(filepath.Join(a.agentDir(), name))
		if err != nil {
			continue
		}
		var doc map[string]json.RawMessage
		if json.Unmarshal(raw, &doc) != nil {
			continue
		}
		keys := doc
		if name == "models.json" {
			var wrap struct {
				Providers map[string]json.RawMessage `json:"providers"`
			}
			if json.Unmarshal(raw, &wrap) == nil && wrap.Providers != nil {
				keys = wrap.Providers
			} else {
				continue
			}
		}
		for k := range keys {
			out[strings.ToLower(strings.TrimSpace(k))] = true
		}
	}
	return out
}

// piReadable: whether Pi can authenticate `provider` itself (a stored
// credential, or the provider's environment variable set). No key is copied or
// printed — only the presence is read.
func (a *Agent) piReadable(provider string) bool {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "" {
		return false
	}
	if a.getenv != nil {
		if env, ok := providerEnvVars[provider]; ok && strings.TrimSpace(a.getenv(env)) != "" {
			return true
		}
	}
	if a.readAuth != nil {
		if a.readAuth()[provider] {
			return true
		}
	}
	return false
}

// modelsCache: the catalog read from Pi, cached per binary for hours.
type modelsCache struct {
	mu      sync.Mutex
	binary  string
	modTime time.Time
	triedAt time.Time
	models  []verboseModel
	ok      bool
	// querying: a catalog query is in flight (guarded by Agent.mmu).
	querying bool
}

const (
	modelsFreshness = 6 * time.Hour
	modelsRetry     = 5 * time.Minute
)

// allModels: the models Pi lists, cached (nil when unreadable for now). The
// query runs OUTSIDE the lock and one at a time; while it runs (it can take
// tens of seconds), the previous list is served — a slow Pi must not hold
// every reading of every session (windowOf goes through here).
func (a *Agent) allModels() []verboseModel {
	bin := a.binary("")
	if bin == "" {
		return nil
	}
	var modTime time.Time
	if st, err := os.Stat(bin); err == nil {
		modTime = st.ModTime()
	}
	a.mmu.Lock()
	if a.cache.binary == bin && a.cache.modTime.Equal(modTime) && time.Since(a.cache.triedAt) < modelsFreshness && a.cache.ok {
		models := a.cache.models
		a.mmu.Unlock()
		return models
	}
	if a.cache.binary == bin && a.cache.modTime.Equal(modTime) && time.Since(a.cache.triedAt) < modelsRetry && !a.cache.ok {
		a.mmu.Unlock()
		return nil
	}
	if a.cache.querying {
		// one query at a time: serve the previous list meanwhile
		models := a.cache.models
		a.mmu.Unlock()
		return models
	}
	a.cache.querying = true
	a.mmu.Unlock()
	env := a.turnEnv(a.confEnv(), "")
	models, err := a.queryModels(bin, env)
	a.mmu.Lock()
	a.cache = modelsCache{binary: bin, modTime: modTime, triedAt: time.Now(), models: models, ok: err == nil}
	a.mmu.Unlock()
	return models
}

// WireAccountProvider: contract.AccountProvider — the provider of the single
// subscription account this installation draws on.
func (a *Agent) WireAccountProvider(provider string) {
	a.Mu.Lock()
	a.AccountProvider = strings.ToLower(strings.TrimSpace(provider))
	a.Mu.Unlock()
}

// CatalogModels: contract.ModelCatalog — the catalog of the wired provider.
func (a *Agent) CatalogModels() []contract.CatalogModel {
	a.Mu.Lock()
	prov := a.AccountProvider
	a.Mu.Unlock()
	if prov == "" {
		prov = a.defaultProvider()
	}
	return a.CatalogModelsFor(prov)
}

// CatalogModelsFor: contract.MultiAccountCatalog — the models Pi lists for
// `provider`, as `provider/modelId`. Empty when Pi cannot authenticate that
// provider (no key readable by Pi: the account is then not usable by Pi, with
// that reason at launch).
func (a *Agent) CatalogModelsFor(provider string) []contract.CatalogModel {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "" {
		return nil
	}
	if l := contract.ConfModels(a.Conf); l != nil {
		var kept []contract.CatalogModel
		for _, m := range l {
			if strings.HasPrefix(m.ID, provider+"/") && ModelAllowed(m.ID) == nil {
				kept = append(kept, m)
			}
		}
		return kept
	}
	if !a.piReadable(provider) {
		return nil
	}
	var out []contract.CatalogModel
	for _, m := range a.allModels() {
		if !strings.EqualFold(m.Provider, provider) || m.ID == "" {
			continue
		}
		id := provider + "/" + m.ID
		if ModelAllowed(id) != nil {
			continue
		}
		label := m.Name
		if label == "" {
			label = m.ID
		}
		out = append(out, contract.CatalogModel{
			ID:     id,
			Label:  strings.TrimSpace(contract.Truncate(strings.Join(strings.Fields(label), " "), contract.MaxModelLabel)),
			Window: m.ContextWindow,
		})
	}
	// zero-cost models first (the free router and the `:free` variants), then
	// the largest window: the MaxModels cap must not cut the launchable ones
	sort.SliceStable(out, func(i, j int) bool {
		fi := opencode.FreeRuleModel(provider, out[i].ID)
		fj := opencode.FreeRuleModel(provider, out[j].ID)
		if fi != fj {
			return fi
		}
		if out[i].Window != out[j].Window {
			return out[i].Window > out[j].Window
		}
		return out[i].ID < out[j].ID
	})
	if len(out) > contract.MaxModels {
		out = out[:contract.MaxModels]
	}
	return out
}

// defaultProvider: the wired provider, else the first provider Pi can
// authenticate (deterministic order).
func (a *Agent) defaultProvider() string {
	a.Mu.Lock()
	prov := a.AccountProvider
	a.Mu.Unlock()
	if prov != "" {
		return prov
	}
	var best string
	for _, m := range a.allModels() {
		p := strings.ToLower(m.Provider)
		if p != "" && a.piReadable(p) && (best == "" || p < best) {
			best = p
		}
	}
	return best
}

// windowOf: the context window of `provider/modelId` in Pi's catalog.
func (a *Agent) windowOf(model string) int {
	if model == "" {
		return 0
	}
	provider, id, ok := strings.Cut(model, "/")
	if !ok {
		return 0
	}
	for _, m := range a.allModels() {
		if strings.EqualFold(m.Provider, provider) && m.ID == id {
			return m.ContextWindow
		}
	}
	return 0
}
