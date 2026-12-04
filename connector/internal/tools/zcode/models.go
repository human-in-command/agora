// ZCode's model catalog — the `builtinModelIds` of the ENTITLED providers of the
// runtime's built-in file (the presence of their key in the vault, never the value),
// in the form "providerId/modelId" that session/create accepts. 100 % local read,
// refreshed on each ZCode update; the tool's section in the machine configuration
// can replace everything ("modeles"). No static fallback: without a built-in or a
// vault, the tool cannot spawn — the catalog is empty and Agora refuses any choice
// (the tool default remains possible).
//
// Each entry carries its context WINDOW, read from the
// `config.modelConfigRules.modelRules[]` rules of the same built-in file (see
// rulesWindow).
package zcode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"

	"agora/connector/internal/contract"
)

// CatalogModels: contract.ModelCatalog.
func (z *ZCode) CatalogModels() []contract.CatalogModel {
	if l := contract.ConfModels(z.conf); l != nil {
		return l
	}
	builtin := os.Getenv("ZCODE_BUILTIN_PROVIDER_CONFIG_FILE")
	if builtin == "" {
		builtin = defaultBuiltin()
	}
	out := builtinCatalog(builtin, defaultVault)
	fallback := settingsModel()
	for i := range out {
		// the model set in the CLI config is the one the tool serves without a choice —
		// marked when it is in the catalog, never guessed
		if out[i].ID == fallback {
			out[i].Default = true
		}
	}
	return out
}

// rulesWindow: the window of the modelId according to the built-in rules
// (`modelMatch`, `config.properties.contextWindow`). The rules are MERGED in file
// order: the first ( `.*` -> 200000 or 1000000 ) is the generic default, a more
// specific rule that sets contextWindow overwrites it, a matching rule that does not
// set it leaves it alone. As in zcode.cjs (`new RegExp("^(?:" + e + ")$", "i")`),
// `modelMatch` is evaluated against the WHOLE identifier and case-insensitively
// (without anchoring, `(?:.*/)?glm-5(?:-[0-9]{6,8})?` of revision 48 overwrote
// `GLM-5.4` with 200,000 instead of 1,000,000). An unreadable regex is skipped.
// 0: nothing said.
func rulesWindow(rules []modelRule, modelId string) int {
	window := 0
	for _, r := range rules {
		if r.ModelMatch == "" {
			continue
		}
		re, err := regexp.Compile("(?i)^(?:" + r.ModelMatch + ")$")
		if err != nil || !re.MatchString(modelId) {
			continue
		}
		if r.Config.Properties.ContextWindow > 0 {
			window = r.Config.Properties.ContextWindow
		}
	}
	return window
}

// builtinCatalog: the FULL catalog of the built-in — the ids of the entitled
// providers, by sorted provider then in file order, contract.MaxModels at most,
// each with its window; the file is read only once. Built-in not found or silent
// vault: nil.
func builtinCatalog(builtinFile string, vault VaultPath) []contract.CatalogModel {
	if builtinFile == "" {
		return nil
	}
	b, err := os.ReadFile(builtinFile)
	if err != nil {
		return nil
	}
	var f builtinFilePath
	if json.Unmarshal(b, &f) != nil {
		return nil
	}
	keys := map[string]bool{}
	if vault == nil {
		vault = defaultVault
	}
	if raw, err := os.ReadFile(vault()); err == nil {
		var vaultMap map[string]any
		if json.Unmarshal(raw, &vaultMap) == nil {
			for k := range vaultMap {
				keys[k] = true
			}
		}
	}
	var entitleds []string
	rules := map[string][]string{}
	for _, r := range f.Config.ProviderConfigRules.ProviderRules {
		if r.ProviderID == "" || !entitleProvider(keys, r.ProviderID) {
			continue
		}
		entitleds = append(entitleds, r.ProviderID)
		rules[r.ProviderID] = r.Config.BuiltinModelIDs
	}
	sort.Strings(entitleds)
	var out []contract.CatalogModel
	for _, pid := range entitleds {
		for _, m := range rules[pid] {
			if len(out) >= contract.MaxModels {
				return out
			}
			out = append(out, contract.CatalogModel{
				ID:     pid + "/" + m,
				Window: rulesWindow(f.Config.ModelConfigRules.ModelRules, m)})
		}
	}
	return out
}

// settingsModel: the model set in the CLI config (~/.zcode/cli/config.json,
// "model" key) — the one the tool serves without a choice; "" if absent or
// unreadable.
func settingsModel() string {
	raw, err := os.ReadFile(filepath.Join(configFolder(), "config.json"))
	if err != nil {
		return ""
	}
	var r map[string]any
	if json.Unmarshal(raw, &r) != nil {
		return ""
	}
	m, _ := r["model"].(string)
	return m
}
