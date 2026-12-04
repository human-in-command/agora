package vibe

// The model catalog of Mistral Vibe (`vibe`).
//
// Resolution order:
//   1. The machine configuration (`outils.vibe.modeles`), when set;
//   2. The user's Vibe configuration (`$VIBE_HOME/config.toml`, defaulting to
//      `~/.vibe/config.toml`): `[[models]]` entries whose provider is `mistral`
//      (local `llamacpp` entries are omitted unless explicitly configured in
//      Agora), with `active_model` marked as default;
//   3. Built-in Mistral Vibe 3.1.x defaults (`mistral-large-4-0` with 1M
//      context and `mistral-medium-3.5` with 256k context), so the machine
//      exposes Mistral models offline even before `config.toml` is written.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"agora/connector/internal/contract"
)

const (
	// mistralWindow1M: Mistral Large 4 context window (measured in Vibe 3.1.5 schema).
	mistralWindow1M = 1_048_576
	// mistralWindow256K: Mistral Medium 3.5 / Devstral context window (256k).
	mistralWindow256K = 262_144
)

// modelRe: a valid Vibe model alias or identifier (no leading dash, no spaces).
var modelRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,99}$`)

// ModelAllowed (pure): nil if the model alias/identifier is safe to pass to Vibe.
func ModelAllowed(model string) error {
	if !modelRe.MatchString(model) || len(model) > 100 {
		return fmt.Errorf("unreadable model %q for vibe", model)
	}
	return nil
}

// DefaultModels (pure): Mistral Vibe 3.1.x built-in Mistral models when no
// custom `config.toml` or machine `modeles` list is present.
func DefaultModels() []contract.CatalogModel {
	return []contract.CatalogModel{
		{ID: "mistral-large-4-0", Label: "Mistral Large 4", Default: true, Window: mistralWindow1M},
		{ID: "mistral-medium-3.5", Label: "Mistral Medium 3.5", Window: mistralWindow256K},
	}
}

// fallbackWindowForModel (pure): default context window when `config.toml`
// omits `max_context_length`.
func fallbackWindowForModel(id string) int {
	low := strings.ToLower(strings.TrimSpace(id))
	if strings.HasPrefix(low, "mistral-large-4") {
		return mistralWindow1M
	}
	return mistralWindow256K
}

type parsedTOMLModel struct {
	name             string
	provider         string
	alias            string
	displayName      string
	maxContextLength int
}

// ParseConfigModels (pure): extracts Mistral models from Vibe's `config.toml`
// (`active_model` and `[[models]]` tables). Non-Mistral providers such as
// `llamacpp` are skipped. Returns nil if no Mistral models are defined.
func ParseConfigModels(configTOML string) []contract.CatalogModel {
	activeModel := ""
	inModels := false
	inTopLevel := true
	var cur *parsedTOMLModel
	var raw []parsedTOMLModel

	flush := func() {
		if cur != nil {
			raw = append(raw, *cur)
			cur = nil
		}
	}

	for _, lineRaw := range strings.Split(configTOML, "\n") {
		line := strings.TrimSpace(lineRaw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			flush()
			inTopLevel = false
			inModels = line == "[[models]]"
			if inModels {
				cur = &parsedTOMLModel{}
			}
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key := strings.TrimSpace(k)
		if inTopLevel && key == "active_model" {
			activeModel = unquoteTOML(v)
			continue
		}
		if !inModels || cur == nil {
			continue
		}
		switch key {
		case "name":
			cur.name = unquoteTOML(v)
		case "provider":
			cur.provider = strings.ToLower(unquoteTOML(v))
		case "alias":
			cur.alias = unquoteTOML(v)
		case "display_name":
			cur.displayName = unquoteTOML(v)
		case "max_context_length", "context_window", "max_context_tokens":
			cur.maxContextLength = parseTOMLInt(v)
		}
	}
	flush()

	var out []contract.CatalogModel
	seen := map[string]bool{}
	hasDefault := false
	for _, m := range raw {
		if m.provider != "" && m.provider != Provider {
			continue
		}
		id := m.alias
		if id == "" {
			id = m.name
		}
		if id == "" || seen[id] || ModelAllowed(id) != nil {
			continue
		}
		seen[id] = true
		win := m.maxContextLength
		if win <= 0 {
			win = fallbackWindowForModel(id)
		}
		if win > contract.MaxModelWindow {
			win = 0
		}
		label := m.displayName
		if label == "" {
			label = id
		}
		isDef := activeModel != "" && (id == activeModel || m.name == activeModel)
		if isDef {
			hasDefault = true
		}
		out = append(out, contract.CatalogModel{
			ID:      id,
			Label:   strings.TrimSpace(contract.Truncate(strings.Join(strings.Fields(label), " "), contract.MaxModelLabel)),
			Default: isDef,
			Window:  win,
		})
		if len(out) >= contract.MaxModels {
			break
		}
	}
	if len(out) > 0 && !hasDefault {
		out[0].Default = true
	}
	return out
}

func unquoteTOML(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') {
		q := s[0]
		if end := strings.IndexByte(s[1:], q); end >= 0 {
			return s[1 : 1+end]
		}
	}
	if i := strings.IndexByte(s, '#'); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

func parseTOMLInt(raw string) int {
	s := unquoteTOML(raw)
	s = strings.ReplaceAll(s, "_", "")
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// CatalogModels: contract.ModelCatalog. Machine configuration first, then
// `$VIBE_HOME/config.toml`, then Vibe's built-in Mistral defaults.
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
	if vh := a.vibeHome(); vh != "" {
		if b, err := os.ReadFile(filepath.Join(vh, "config.toml")); err == nil {
			if l := ParseConfigModels(string(b)); len(l) > 0 {
				return l
			}
		}
	}
	return DefaultModels()
}

// defaultModel: the catalog's default model ("": leave to Vibe's own default).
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

// windowOf: the context window for `model`, falling back to its family window.
func (a *Agent) windowOf(model string) int {
	if model != "" {
		for _, m := range a.CatalogModels() {
			if m.ID == model && m.Window > 0 {
				return m.Window
			}
		}
		return fallbackWindowForModel(model)
	}
	return mistralWindow256K
}
