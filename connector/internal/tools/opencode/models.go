package opencode

// The model catalog and the zero-cost rule.
//
// The OpenRouter account of this machine is a key capped at $0: a paid model is
// refused by OpenRouter itself (HTTP 403, "Key limit exceeded"). The connector
// adds its own guard so that a spawn never even asks for one: an `openrouter/…`
// identifier must be a `:free` variant, at spawn and on each turn. The catalog
// only offers `:free` OpenRouter models whose announced cost is zero.
//
// The catalog is read from `opencode models openrouter --verbose` (measured on
// 1.19.6): for each model, a line `openrouter/<id>` followed by its JSON object
// (`cost`, `limit.context`, `capabilities.toolcall`). The machine configuration
// (`modeles`) replaces it when it is set.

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
	// FreeProvider: the provider whose models must be `:free`.
	FreeProvider = "openrouter"
	freeSuffix   = ":free"

	modelsFreshness = 6 * time.Hour
	modelsRetry     = 5 * time.Minute
)

// modelRe: `provider/model`, as `--model` takes it (the model may itself carry
// slashes and a `:variant`).
var modelRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,39}/[A-Za-z0-9][A-Za-z0-9._:/@+-]{0,98}$`)

// ModelAllowed (pure): nil if the model can be asked of OpenCode — readable,
// and a `:free` variant when it is served by OpenRouter.
func ModelAllowed(model string) error {
	if !modelRe.MatchString(model) || len(model) > 100 {
		return fmt.Errorf("unreadable model %q for opencode (expected provider/model)", model)
	}
	provider, rest, _ := strings.Cut(model, "/")
	if provider == FreeProvider && !strings.HasSuffix(rest, freeSuffix) {
		return fmt.Errorf("model %q refused: only OpenRouter %s models are allowed (key capped at $0)",
			model, freeSuffix)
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
// openrouter --verbose` — `:free`, zero cost, able to call tools — in a stable
// order (the largest window first, then the identifier), contract.MaxModels at
// most. The default is the first one.
func VerboseModels(output string) []contract.CatalogModel {
	var out []contract.CatalogModel
	seen := map[string]bool{}
	lines := strings.Split(output, "\n")
	for n := 0; n < len(lines); n++ {
		id := strings.TrimSpace(lines[n])
		if !strings.HasPrefix(id, FreeProvider+"/") || strings.ContainsAny(id, " {") {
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
		if seen[id] || ModelAllowed(id) != nil || !strings.HasSuffix(id, freeSuffix) {
			continue
		}
		if v.Cost == nil || v.Cost.Input != 0 || v.Cost.Output != 0 || !v.Capabilities.ToolCall {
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

// readCLIModels: `<binary> models openrouter --verbose`, its standard output.
func readCLIModels(bin string) (string, error) {
	cmd, end := machine.CommandWithTimeout(60*time.Second, bin, "models", FreeProvider, "--verbose")
	defer end()
	hideWindow(cmd)
	out, err := cmd.Output()
	return string(out), err
}

// CatalogModels: contract.ModelCatalog. The machine configuration first (its
// OpenRouter entries held to the zero-cost rule), then the CLI (cached).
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
	bin := a.binary("")
	var modTime time.Time
	if st, err := os.Stat(bin); bin != "" && err == nil {
		modTime = st.ModTime()
	}
	a.mmu.Lock()
	defer a.mmu.Unlock()
	changed := bin != a.binaryModels || !modTime.Equal(a.modelsModTime)
	freshEnough := len(a.modelsRead) > 0 && !changed && time.Since(a.modelsTriedAt) < modelsFreshness
	if bin != "" && !freshEnough && (changed || time.Since(a.modelsTriedAt) >= modelsRetry) && a.readModels != nil {
		output, err := a.readModels(bin)
		if l := VerboseModels(output); err == nil && len(l) > 0 {
			a.modelsRead = l
		} else {
			a.journal("models not re-read (opencode models: %s, %d readable free model(s))", exitCode(err), len(l))
		}
		a.binaryModels, a.modelsModTime, a.modelsTriedAt = bin, modTime, time.Now()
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
