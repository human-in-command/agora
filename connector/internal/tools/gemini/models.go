package gemini

// agy's models.
//
//   - The catalog: `agy models` (`id<TAB>label`, measured on a Linux server: 27
//     models, the effort in the identifier — `gemini-4-argon-high`), kept in memory
//     as long as the binary does not change (six hours at most); a failure is not
//     retried before five minutes and keeps the last list read; never read: the
//     default alone. The tool's section in the machine configuration can replace
//     everything ("modeles").
//   - The default: DefaultModel (Gemini 4 Argon High), not agy's.
//   - The turn's model: that of the spawn (agy sets it on each turn; the
//     end-of-turn JSON does not repeat it).

import (
	"os"
	"regexp"
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
)

// Rates of the catalog cache.
const (
	modelsFreshness = 6 * time.Hour
	modelsRetry     = 5 * time.Minute
)

// modelRe: a model identifier as the CLI writes it and as Odea accepts it (the
// server's `RE_MODELE`).
var modelRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@+\[\]-]{0,99}$`)

// invisibles: the zero-width characters the CLI leaves at the end of some labels
// (U+200B measured), and their neighbors.
var invisibles = strings.NewReplacer("\u200b", "", "\u200c", "", "\u200d", "", "\u2060", "", "\ufeff", "")

// modelWindows: the context window (in tokens) per base model (lowercase
// identifier, without the effort suffix `reEffort`), measured on a Linux server
// with `agy acp` 1.5.14 (`session/update` → `usage_update.size`, Google AI Ultra
// subscription) and cross-checked with the official documentation:
//   - 1,048,576 (2^20, unified window input + thinking + output) for the Gemini 4
//     models (Neon, Carbon, Argon, Hydrogen), their Orchestrators and Gemini 3.x
//     Flash / 3.1 Pro (ai.google.dev, cloud.google.com and
//     antigravity.google/docs/cli/statusline; antigravity.google/docs/models writes
//     "Up to 512K tokens" under Neon, but agy's server announces 1,048,576 like the
//     Gemini API);
//   - 1,000,000 for Claude Opus / Sonnet 5.5 and 4.6 (agy acp and the Anthropic
//     API);
//   - 131,072 (2^17) for GPT-OSS 120B (agy acp).
//
// Any absent model stays at 0 (unknown window: the `fenetre` field is not sent).
var modelWindows = map[string]int{
	"gemini-4-neon":                 1_048_576,
	"gemini-4-carbon":               1_048_576,
	"gemini-4-argon":                1_048_576,
	"gemini-4-hydrogen":             1_048_576,
	"gemini-pro-orchestrator":       1_048_576,
	"gemini-pro-orchestrator-neon":  1_048_576,
	"gemini-pro-orchestrator-argon": 1_048_576,
	"gemini-3.8-flash":              1_048_576,
	"gemini-3.7-flash":              1_048_576,
	"gemini-3.6-flash":              1_048_576,
	"gemini-3.1-pro":                1_048_576,
	"claude-opus-5-5":               1_000_000,
	"claude-sonnet-5-5":             1_000_000,
	"claude-opus-4-6":               1_000_000,
	"claude-sonnet-4-6":             1_000_000,
	"gpt-oss-120b":                  131_072,
}

// ModelWindow (pure): the known window of an agy identifier, 0 otherwise.
func ModelWindow(id string) int {
	base := reEffort.ReplaceAllString(strings.ToLower(strings.TrimSpace(id)), "")
	return modelWindows[base]
}

// isModelRetired: Argon (an outdated first version, overtaken by Neon and Carbon)
// is removed from the offered catalog.
func isModelRetired(id string) bool {
	base := reEffort.ReplaceAllString(strings.ToLower(strings.TrimSpace(id)), "")
	return base == "gemini-4-argon" || base == "gemini-pro-orchestrator-argon"
}

// fallbackModels: the catalog when the CLI has never answered.
func fallbackModels() []contract.CatalogModel {
	return []contract.CatalogModel{{ID: DefaultModel, Label: "Gemini 4 Neon (Medium)", Default: true,
		Window: ModelWindow(DefaultModel)}}
}

// outputModels: the catalog read from `agy models` — the readable
// `id<TAB>label` lines, in the CLI's order, without duplicates or removed models,
// contract.MaxModels at most; the default is DefaultModel if it is there, otherwise
// the first one. Each entry carries its window when known.
func outputModels(output string) []contract.CatalogModel {
	var out []contract.CatalogModel
	seenSet := map[string]bool{}
	for _, l := range strings.Split(reAnsi.ReplaceAllString(output, ""), "\n") {
		id, label, ok := strings.Cut(strings.TrimSpace(invisibles.Replace(l)), "\t")
		id = strings.TrimSpace(id)
		if !ok || !modelRe.MatchString(id) || seenSet[id] || isModelRetired(id) {
			continue
		}
		if len(out) >= contract.MaxModels {
			break
		}
		label = strings.Join(strings.Fields(label), " ")
		seenSet[id] = true
		out = append(out, contract.CatalogModel{ID: id,
			Label:  strings.TrimSpace(contract.Truncate(label, contract.MaxModelLabel)),
			Window: ModelWindow(id)})
	}
	fallback := -1
	for i := range out {
		if out[i].ID == DefaultModel {
			fallback = i
			break
		}
	}
	if fallback < 0 && len(out) > 0 {
		fallback = 0
	}
	if fallback >= 0 {
		out[fallback].Default = true
	}
	return out
}

// readCLIModels: `<binary> models`, its standard output.
func readCLIModels(bin string) (string, error) {
	cmd, end := machine.CommandWithTimeout(30*time.Second, bin, "models")
	defer end()
	hideWindow(cmd)
	out, err := cmd.Output()
	return string(out), err
}

// CatalogModels: contract.ModelCatalog. The machine configuration first,
// then the CLI (cached), the fallback last.
func (a *Agent) CatalogModels() []contract.CatalogModel {
	if l := contract.ConfModels(a.conf); l != nil {
		return l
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
		if l := outputModels(output); err == nil && len(l) > 0 {
			a.modelsRead = l
		} else {
			a.journal("models not re-read (agy models: %s, %d readable line(s))", exitCode(err), len(l))
		}
		a.binaryModels, a.modelsModTime, a.modelsTriedAt = bin, modTime, time.Now()
	}
	if len(a.modelsRead) == 0 {
		return fallbackModels()
	}
	return append([]contract.CatalogModel(nil), a.modelsRead...)
}

// noteModel: the model of the finished turn (that of the spawn), kept and
// persisted if it changes.
func (a *Agent) noteModel(c *conversation) {
	a.mu.Lock()
	m := c.Model
	changed := m != "" && m != c.TurnModel
	if changed {
		c.TurnModel = m
	}
	a.mu.Unlock()
	if changed {
		a.persist()
	}
}

// ReadModel: contract.ReadsModel — the model of the last finished turn, otherwise
// that of the spawn (known from the start: agy sets it on each turn; a Gemini check
// saw it "unknown" during the whole first turn).
func (a *Agent) ReadModel(s *contract.LocalSession) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if c := a.convs[s.Key]; c != nil {
		if c.TurnModel != "" {
			return c.TurnModel, nil
		}
		return c.Model, nil
	}
	return "", nil
}

// reEffort: the effort at the end of an agy identifier (`gemini-4-argon-high`).
var reEffort = regexp.MustCompile(`-(low|medium|high|xhigh|max)$`)

// ModelEffort (pure): the effort carried by the identifier ("": none — an
// Orchestrator, whose effort cannot be set).
func ModelEffort(m string) string {
	if x := reEffort.FindStringSubmatch(m); x != nil {
		return x[1]
	}
	return ""
}

// ReadReasoning: contract.ReadsReasoning — the effort of the served model.
func (a *Agent) ReadReasoning(s *contract.LocalSession) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if c := a.convs[s.Key]; c != nil {
		m := c.TurnModel
		if m == "" {
			m = c.Model
		}
		return ModelEffort(m)
	}
	return ""
}

// ReadModelCondition: contract.ReadsModel.
func (*Agent) ReadModelCondition(*contract.LocalSession) string { return "" }

// OutOfCreditSign: does the error of a Gemini turn carry a sign of an
// exhausted quota or rate limit? Pure.
func OutOfCreditSign(output string) bool {
	s := strings.ToLower(output)
	for _, m := range []string{
		"resource_exhausted",
		"quota exceeded",
		"usage limit",
		"rate limit",
		"http 429",
		"status 429",
		"code 429",
	} {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}
