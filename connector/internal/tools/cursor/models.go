package cursor

// cursor-agent's models.
//
//   - The catalog: `cursor-agent models` (`id - label`, "(default)" marking the
//     default; 256 models measured on the Linux server, in 1.6 s), kept in memory
//     as long as the binary does not change (six hours at most); a failure is not
//     retried before five minutes and keeps the last list read; never read: `auto`
//     alone, the CLI default. The tool's section in the machine configuration can
//     replace everything ("modeles").
//   - No spawn mode (the human's decision): the read-only `plan` and `ask` modes
//     of `--mode` are no longer declared; every spawned session works as a full
//     agent.
//   - The turn's model: the "Auto routed to …" line of the result (the
//     end-of-turn JSON has no model field, measured), otherwise the model chosen
//     at spawn.

import (
	"os"
	"regexp"
	"strconv"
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

// AutoModel: the CLI's default model (Cursor's routing).
const AutoModel = "auto"

// modelRe: a model identifier as the CLI writes it and as Agora accepts it (the
// server's `RE_MODELE`).
var modelRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@+\[\]-]{0,99}$`)

// invisibles: the zero-width characters the CLI leaves at the end of some
// labels (U+200B measured), and their neighbors.
var invisibles = strings.NewReplacer("\u200b", "", "\u200c", "", "\u200d", "", "\u2060", "", "\ufeff", "")

// fallbackModels: the catalog when the CLI has never answered.
func fallbackModels() []contract.CatalogModel {
	return []contract.CatalogModel{{ID: AutoModel, Label: "Auto", Default: true}}
}

// outputModels: the catalog read from `cursor-agent models` — the readable
// `id - label` lines, in the CLI's order, without duplicates, contract.MaxModels
// at most; the default is the one the CLI marks "(default)", otherwise `auto`.
func outputModels(output string) []contract.CatalogModel {
	var out []contract.CatalogModel
	seenSet := map[string]bool{}
	fallback := false
	lines := strings.Split(reAnsi.ReplaceAllString(output, ""), "\n")
	skipFast := countFastModels(lines, 0) > 0 && countModels(lines) > contract.MaxModels
	for _, l := range lines {
		id, label, ok := strings.Cut(strings.TrimSpace(invisibles.Replace(l)), " - ")
		id = strings.TrimSpace(id)
		if !ok || !modelRe.MatchString(id) || seenSet[id] {
			continue
		}
		// A list that would be cut at MaxModels loses its `-fast` variants first: Agora never
		// picks them by itself (they stay when there is room: a launch can still name one).
		if skipFast && strings.HasSuffix(strings.ToLower(id), "-fast") {
			continue
		}
		if len(out) >= contract.MaxModels {
			break
		}
		label = strings.Join(strings.Fields(label), " ")
		mark := false
		if b, ok := strings.CutSuffix(label, "(default)"); ok {
			label, mark = strings.TrimSpace(b), true
		}
		m := contract.CatalogModel{ID: id, Label: strings.TrimSpace(contract.Truncate(label, contract.MaxModelLabel)),
			Window: LabelWindow(label)}
		if mark && !fallback {
			m.Default, fallback = true, true
		}
		seenSet[id] = true
		out = append(out, m)
	}
	if !fallback {
		for i := range out {
			if out[i].ID == AutoModel {
				out[i].Default = true
				break
			}
		}
	}
	return out
}

// countModels: the distinct readable models of the lines.
func countModels(lines []string) int { return countFastModels(lines, -1) }

// countFastModels: the distinct readable models of the lines; mode 0 counts only the `-fast`
// ones, -1 all of them.
func countFastModels(lines []string, mode int) int {
	seen := map[string]bool{}
	for _, l := range lines {
		id, _, ok := strings.Cut(strings.TrimSpace(invisibles.Replace(l)), " - ")
		id = strings.TrimSpace(id)
		if !ok || !modelRe.MatchString(id) || seen[id] {
			continue
		}
		if mode == 0 && !strings.HasSuffix(strings.ToLower(id), "-fast") {
			continue
		}
		seen[id] = true
	}
	return len(seen)
}

// windowRe: the window the CLI writes in the label ("1M", "300K").
var windowRe = regexp.MustCompile(`\b(\d+(?:\.\d+)?)([KM])\b`)

// LabelWindow (pure): the context window announced by a model label
// ("Claude Opus 5.5 1M High" → 1,000,000), 0 if the label says nothing.
func LabelWindow(label string) int {
	m := windowRe.FindStringSubmatch(label)
	if m == nil {
		return 0
	}
	n, err := strconv.ParseFloat(m[1], 64)
	if err != nil || n <= 0 {
		return 0
	}
	if m[2] == "M" {
		return int(n * 1_000_000)
	}
	return int(n * 1_000)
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
			a.journal("models not re-read (cursor-agent models: %s, %d readable line(s))", exitCode(err), len(l))
		}
		a.binaryModels, a.modelsModTime, a.modelsTriedAt = bin, modTime, time.Now()
	}
	if len(a.modelsRead) == 0 {
		return fallbackModels()
	}
	return append([]contract.CatalogModel(nil), a.modelsRead...)
}

// RefreshModels: contract.ModelsRefresher. The list is read again at the next declaration.
func (a *Agent) RefreshModels() {
	a.mmu.Lock()
	defer a.mmu.Unlock()
	a.modelsRead, a.modelsTriedAt = nil, time.Time{}
}

// routeRe: the routing line of the `auto` model at the head of the result.
var routeRe = regexp.MustCompile(`(?m)^[ \t]*>?[ \t]*Auto routed to (.+?)[ \t]*$`)

// outsideModelRe: what a model name does not keep as an identifier.
var outsideModelRe = regexp.MustCompile(`[^a-z0-9._:/@+-]+`)

// routedModel: the model `auto` routed the turn to ("Auto routed to Claude Opus
// 5.5" -> "claude-opus-5.5"), as an identifier Agora's measurement accepts; "":
// no routing in the result.
func routedModel(text string) string {
	m := routeRe.FindStringSubmatch(text)
	if m == nil {
		return ""
	}
	s := outsideModelRe.ReplaceAllString(strings.ToLower(m[1]), "-")
	s = strings.TrimFunc(s, func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') })
	s = strings.TrimRight(contract.Truncate(s, 100), "-")
	if !modelRe.MatchString(s) {
		return ""
	}
	return s
}

// noteModel: the model of the finished turn (routing, otherwise the chosen
// model), kept and persisted if it changes.
func (a *Agent) noteModel(c *conversation, text string) {
	m := routedModel(text)
	a.mu.Lock()
	if m == "" && c.Model != AutoModel {
		m = c.Model
	}
	changed := m != "" && m != c.TurnModel
	if changed {
		c.TurnModel = m
	}
	a.mu.Unlock()
	if changed {
		a.persist()
	}
}

// ReadModel: contract.ReadsModel — the model of the last finished turn ("": not
// known yet).
func (a *Agent) ReadModel(s *contract.LocalSession) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if c := a.convs[s.Key]; c != nil {
		return c.TurnModel, nil
	}
	return "", nil
}

// ReadModelCondition: contract.ReadsModel.
func (*Agent) ReadModelCondition(*contract.LocalSession) string { return "" }
