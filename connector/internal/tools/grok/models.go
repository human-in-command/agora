package grok

// Model catalog discovery for Grok Build (`grok`).
//
// Resolution order:
//  1. Explicit machine configuration (`outils.grok.modeles`), when set.
//  2. Models reported by `grok models` (cached up to 6 hours; retried after
//     5 minutes on failure, and read again as soon as the `grok` binary or one
//     of the login, model cache or configuration files changes), enriched with
//     any `[model."..."]` blocks from `~/.grok/config.toml` (or
//     `$GROK_HOME/config.toml`).
//  3. Built-in defaults (`grok-build`, `grok-4.7`) when the CLI has not
//     answered yet (for instance before the user logs in).

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/tools/turnspine"
)

const (
	// DefaultModel: Grok Build's recommended coding default.
	DefaultModel = "grok-build"

	modelsFreshness = 6 * time.Hour
	modelsRetry     = 5 * time.Minute
)

// modelRe: a valid Grok Build model identifier (matches Odea's model regex).
var reAnsi = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)?`)

var modelRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@+-]{0,99}$`)

// modelWindows: known context windows (in tokens) for xAI Grok Build models.
// Explicit windows reported by the CLI or `config.toml` take precedence.
var modelWindows = map[string]int{
	"grok-build":       500_000,
	"grok-4.7":         500_000,
	"grok-4.6":         256_000,
	"grok-4.5":         256_000,
	"grok-code-fast-1": 256_000,
}

// ModelAllowed (pure): nil if `model` is a well-formed Grok Build model ID.
func ModelAllowed(model string) error {
	if !modelRe.MatchString(model) || len(model) > 100 {
		return fmt.Errorf("unreadable model %q for grok", model)
	}
	return nil
}

// ModelWindow (pure): known context window for a Grok model ID, 0 if unknown.
func ModelWindow(id string) int {
	key := strings.ToLower(strings.TrimSpace(id))
	if w, ok := modelWindows[key]; ok {
		return w
	}
	for pref, w := range modelWindows {
		if strings.HasPrefix(key, pref+"-") {
			return w
		}
	}
	return 0
}

// fallbackModels: catalog offered before the CLI answers (e.g. prior to login).
func fallbackModels() []contract.CatalogModel {
	return []contract.CatalogModel{
		{ID: DefaultModel, Label: "Grok Build", Default: true, Window: ModelWindow(DefaultModel)},
		{ID: "grok-4.7", Label: "Grok 4.7", Window: ModelWindow("grok-4.7")},
	}
}

// ParseCLIModels (pure): parses `grok models` output in either JSON format
// (array of strings/objects, or `{"models":[…]}`) or line format (`id\tlabel`,
// bulleted list, or bare model identifiers).
func ParseCLIModels(output string) []contract.CatalogModel {
	trimmed := strings.TrimSpace(reAnsi.ReplaceAllString(output, ""))
	if trimmed == "" {
		return nil
	}
	if strings.HasPrefix(trimmed, "[") || strings.HasPrefix(trimmed, "{") {
		if l := parseJSONModels(trimmed); len(l) > 0 {
			return finalizeCatalog(l, "")
		}
	}
	var out []contract.CatalogModel
	seen := map[string]bool{}
	defID := ""
	for _, raw := range strings.Split(trimmed, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		isDefault := false
		for _, prefix := range []string{"* ", "• ", "- ", "> "} {
			if strings.HasPrefix(line, prefix) {
				if prefix == "* " || prefix == "> " {
					isDefault = true
				}
				line = strings.TrimSpace(line[len(prefix):])
				break
			}
		}
		var id, label string
		if a, b, ok := strings.Cut(line, "\t"); ok {
			id, label = strings.TrimSpace(a), strings.Join(strings.Fields(b), " ")
		} else {
			fields := strings.Fields(line)
			if len(fields) == 0 {
				continue
			}
			id = fields[0]
			if len(fields) > 1 {
				label = strings.Join(fields[1:], " ")
			}
		}
		if reDefaultMark.MatchString(label) {
			isDefault = true
		}
		if !looksLikeModelID(id) || seen[id] {
			continue
		}
		seen[id] = true
		if isDefault && defID == "" {
			defID = id
		}
		out = append(out, contract.CatalogModel{
			ID:     id,
			Label:  modelLabel(label),
			Window: ModelWindow(id),
		})
		if len(out) >= contract.MaxModels {
			break
		}
	}
	return finalizeCatalog(out, defID)
}

// reDefaultMark: the `(default)` / `[default]` marker `grok models` appends to
// the label of the selected model.
var reDefaultMark = regexp.MustCompile(`(?i)[\[(]default[\])]`)

// modelLabel (pure): the label of a `grok models` line without its default
// marker, with single spaces. The marker is removed before truncating, so a
// cut can never leave half of it.
func modelLabel(label string) string {
	return strings.TrimSpace(contract.Truncate(strings.Join(strings.Fields(reDefaultMark.ReplaceAllString(label, " ")), " "), contract.MaxModelLabel))
}

func looksLikeModelID(id string) bool {
	if ModelAllowed(id) != nil {
		return false
	}
	lower := strings.ToLower(id)
	// Reject obvious header words such as "model", "models", "available", "name".
	switch lower {
	case "model", "models", "name", "id", "available", "default", "provider", "active":
		return false
	}
	return strings.ContainsAny(id, "-._:/")
}

func parseJSONModels(raw string) []contract.CatalogModel {
	type entry struct {
		ID            string `json:"id"`
		Model         string `json:"model"`
		Name          string `json:"name"`
		Label         string `json:"label"`
		Default       bool   `json:"default"`
		ContextWindow int    `json:"context_window"`
		Context       int    `json:"context"`
	}
	decodeSlice := func(items []json.RawMessage) []contract.CatalogModel {
		var out []contract.CatalogModel
		seen := map[string]bool{}
		for _, item := range items {
			var s string
			if json.Unmarshal(item, &s) == nil {
				s = strings.TrimSpace(s)
				if ModelAllowed(s) == nil && !seen[s] {
					seen[s] = true
					out = append(out, contract.CatalogModel{ID: s, Window: ModelWindow(s)})
				}
				continue
			}
			var e entry
			if json.Unmarshal(item, &e) != nil {
				continue
			}
			id := strings.TrimSpace(e.ID)
			if id == "" {
				id = strings.TrimSpace(e.Model)
			}
			if ModelAllowed(id) != nil || seen[id] {
				continue
			}
			seen[id] = true
			label := strings.TrimSpace(e.Label)
			if label == "" {
				label = strings.TrimSpace(e.Name)
			}
			w := e.ContextWindow
			if w <= 0 {
				w = e.Context
			}
			if w <= 0 {
				w = ModelWindow(id)
			}
			if w < 0 || w > contract.MaxModelWindow {
				w = 0
			}
			out = append(out, contract.CatalogModel{
				ID:      id,
				Label:   strings.TrimSpace(contract.Truncate(strings.Join(strings.Fields(label), " "), contract.MaxModelLabel)),
				Default: e.Default,
				Window:  w,
			})
			if len(out) >= contract.MaxModels {
				break
			}
		}
		return out
	}

	var arr []json.RawMessage
	if json.Unmarshal([]byte(raw), &arr) == nil {
		return decodeSlice(arr)
	}
	var obj struct {
		Models []json.RawMessage `json:"models"`
		Data   []json.RawMessage `json:"data"`
	}
	if json.Unmarshal([]byte(raw), &obj) == nil {
		if len(obj.Models) > 0 {
			return decodeSlice(obj.Models)
		}
		if len(obj.Data) > 0 {
			return decodeSlice(obj.Data)
		}
	}
	return nil
}

// ParseConfigModels (pure): reads `[models] default = "..."` and `[model."..."]`
// sections from Grok Build's `config.toml`.
func ParseConfigModels(tomlText string) []contract.CatalogModel {
	var out []contract.CatalogModel
	seen := map[string]bool{}
	defID := ""
	section := ""
	curIdx := -1

	addOrSelect := func(id string) int {
		id = strings.TrimSpace(id)
		if ModelAllowed(id) != nil {
			return -1
		}
		for i := range out {
			if out[i].ID == id {
				return i
			}
		}
		if len(out) >= contract.MaxModels {
			return -1
		}
		seen[id] = true
		out = append(out, contract.CatalogModel{ID: id, Window: ModelWindow(id)})
		return len(out) - 1
	}

	for _, raw := range strings.Split(tomlText, "\n") {
		line := strings.TrimSpace(stripTOMLComment(raw))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			hdr := strings.TrimSpace(line[1 : len(line)-1])
			section = hdr
			curIdx = -1
			if strings.HasPrefix(hdr, "model.") {
				key := unquoteTOML(strings.TrimSpace(hdr[len("model."):]))
				curIdx = addOrSelect(key)
			}
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		switch {
		case section == "models" && k == "default":
			if d := unquoteTOML(v); ModelAllowed(d) == nil {
				defID = d
			}
		case curIdx >= 0:
			switch k {
			case "name":
				if lbl := unquoteTOML(v); lbl != "" {
					out[curIdx].Label = strings.TrimSpace(contract.Truncate(strings.Join(strings.Fields(lbl), " "), contract.MaxModelLabel))
				}
			case "context_window":
				clean := strings.ReplaceAll(v, "_", "")
				if n, err := strconv.Atoi(clean); err == nil && n > 0 && n <= contract.MaxModelWindow {
					out[curIdx].Window = n
				}
			}
		}
	}
	if defID != "" && !seen[defID] {
		addOrSelect(defID)
	}
	return finalizeCatalog(out, defID)
}

func stripTOMLComment(line string) string {
	inQuote := false
	for i := 0; i < len(line); i++ {
		if line[i] == '"' && (i == 0 || line[i-1] != '\\') {
			inQuote = !inQuote
		} else if line[i] == '#' && !inQuote {
			return line[:i]
		}
	}
	return line
}

func unquoteTOML(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
		return v[1 : len(v)-1]
	}
	return v
}

func finalizeCatalog(list []contract.CatalogModel, preferredDefault string) []contract.CatalogModel {
	if len(list) == 0 {
		return nil
	}
	if len(list) > contract.MaxModels {
		list = list[:contract.MaxModels]
	}
	hasDef := false
	for i := range list {
		if list[i].Default {
			hasDef = true
			break
		}
	}
	if !hasDef {
		idx := -1
		for _, target := range []string{preferredDefault, DefaultModel} {
			if target == "" {
				continue
			}
			for i := range list {
				if list[i].ID == target {
					idx = i
					break
				}
			}
			if idx >= 0 {
				break
			}
		}
		if idx < 0 {
			idx = 0
		}
		list[idx].Default = true
	}
	return list
}

func mergeCatalogs(primary, secondary []contract.CatalogModel) []contract.CatalogModel {
	if len(primary) == 0 {
		return secondary
	}
	out := append([]contract.CatalogModel(nil), primary...)
	idx := map[string]int{}
	for i, m := range out {
		idx[m.ID] = i
	}
	for _, m := range secondary {
		if i, ok := idx[m.ID]; ok {
			if out[i].Label == "" && m.Label != "" {
				out[i].Label = m.Label
			}
			if out[i].Window <= 0 && m.Window > 0 {
				out[i].Window = m.Window
			}
			continue
		}
		if len(out) >= contract.MaxModels {
			break
		}
		m.Default = false
		idx[m.ID] = len(out)
		out = append(out, m)
	}
	return finalizeCatalog(out, "")
}

// readCLIModels runs `<binary> models` with hardened environment and timeout.
func readCLIModels(bin string) (string, error) {
	cmd, end := machine.CommandWithTimeout(30*time.Second, bin, "models")
	defer end()
	cmd.Env = machine.LaunchEnv(os.Environ(), discardedEnv, nil, "", hardenedEnv...)
	turnspine.HideWindow(cmd)
	out, err := cmd.Output()
	return string(out), err
}

func (a *Agent) configModels() []contract.CatalogModel {
	path := a.configPath()
	if path == "" {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return ParseConfigModels(string(b))
}

// fileStamp: what the catalog cache remembers of a file the catalog depends
// on: presence, size and modification time. Contents are never read for it
// (`auth.json` holds credentials).
type fileStamp struct {
	present bool
	size    int64
	modTime time.Time
}

func (s fileStamp) same(o fileStamp) bool {
	return s.present == o.present && s.size == o.size && s.modTime.Equal(o.modTime)
}

// catalogStamp: the files a catalog read depends on besides the `grok` binary:
// the login, the model cache the CLI keeps, and the configuration.
type catalogStamp struct {
	auth, models, config fileStamp
}

func (s catalogStamp) same(o catalogStamp) bool {
	return s.auth.same(o.auth) && s.models.same(o.models) && s.config.same(o.config)
}

// stampCatalog: the stamp of `auth.json` and `models_cache.json` in `home` and
// of the `config` file, through the injected `stat`. A missing file, a
// directory or a failed stat has the zero stamp.
func stampCatalog(stat func(string) (os.FileInfo, error), home, config string) catalogStamp {
	one := func(path string) fileStamp {
		st, err := stat(path)
		if err != nil || !st.Mode().IsRegular() {
			return fileStamp{}
		}
		return fileStamp{present: true, size: st.Size(), modTime: st.ModTime()}
	}
	var s catalogStamp
	if home != "" {
		s.auth = one(filepath.Join(home, "auth.json"))
		s.models = one(filepath.Join(home, "models_cache.json"))
	}
	if config != "" {
		s.config = one(config)
	}
	return s
}

// homeStamp: the stamp of the files the catalog depends on, in the Grok Build
// home and at the configured `config.toml`.
func (a *Agent) homeStamp() catalogStamp {
	return stampCatalog(os.Stat, a.grokHome(), a.configPath())
}

// CatalogModels: contract.ModelCatalog. Machine configuration first, then CLI
// models merged with `config.toml` (cached), falling back to built-in defaults.
func (a *Agent) CatalogModels() []contract.CatalogModel {
	if l := contract.ConfModels(a.Conf); l != nil {
		var kept []contract.CatalogModel
		for _, m := range l {
			if ModelAllowed(m.ID) == nil {
				if m.Window <= 0 {
					m.Window = ModelWindow(m.ID)
				}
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
	stamp := a.homeStamp()
	a.mmu.Lock()
	defer a.mmu.Unlock()
	changed := bin != a.binaryModels || !modTime.Equal(a.modelsModTime) || !stamp.same(a.modelsStamp)
	freshEnough := len(a.modelsRead) > 0 && !changed && time.Since(a.modelsTriedAt) < modelsFreshness
	if bin != "" && !freshEnough && (changed || time.Since(a.modelsTriedAt) >= modelsRetry) && a.readModels != nil {
		var cliList []contract.CatalogModel
		if output, err := a.readModels(bin); err == nil {
			cliList = ParseCLIModels(output)
		}
		cfgList := a.configModels()
		merged := mergeCatalogs(cliList, cfgList)
		if len(merged) > 0 {
			a.modelsRead = merged
		}
		a.binaryModels, a.modelsModTime, a.modelsTriedAt = bin, modTime, time.Now()
		// Stamped after the read: `grok models` may itself refresh the login or
		// its model cache, and a read must not invalidate itself.
		a.modelsStamp = a.homeStamp()
	}
	if len(a.modelsRead) > 0 {
		return append([]contract.CatalogModel(nil), a.modelsRead...)
	}
	if cfg := a.configModels(); len(cfg) > 0 {
		return cfg
	}
	return fallbackModels()
}

// defaultModel: the model of a spawn that asks for none.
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
	return DefaultModel
}

// windowOf: the context window for a model from the catalog or known table.
func (a *Agent) windowOf(model string) int {
	if model == "" {
		return 0
	}
	a.mmu.Lock()
	l := append([]contract.CatalogModel(nil), a.modelsRead...)
	a.mmu.Unlock()
	if c := contract.ConfModels(a.Conf); c != nil {
		l = c
	}
	for _, m := range l {
		if m.ID == model && m.Window > 0 {
			return m.Window
		}
	}
	return ModelWindow(model)
}
