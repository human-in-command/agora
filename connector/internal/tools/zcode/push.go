package zcode

// Pushing the account to the engine — BUILT, never replayed (expert opinion: the
// application's log is frozen and depends on the desktop). On each start of the
// sentinel:
//
//   - the providers come from the LOADED built-in file (that of the pair of
//     variables) — a provider absent from the base does not exist;
//   - `entitled` (and the state) comes from the PRESENCE of the vault key for THIS
//     provider — a string test, not a decryption: the key only lives at the headers
//     callback;
//   - the revision is the composite of the real path: `zcode-builtin:<file
//     revision>:<sha256 of the absolute path>` (formula read in the engine — the
//     hash carries the PATH, not the content).
//
// `provider/updateAccountConfig` expects: {revision, basedOnZCodeBuiltinRevision,
// providers: {pid: {config: {access: {type, entitled}}}}, states: {pid:
// {availability, entitled, current}}}.

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"agora/connector/internal/zcodevault"
)

// VaultPath: where the vault lives (injected for tests).
type VaultPath func() string

func defaultVault() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".zcode", "v2", "credentials.json")
}

// builtinRule: a rule of the built-in file, as it writes them.
type builtinRule struct {
	ProviderID string `json:"providerId"`
	Config     struct {
		Access struct {
			Type        string `json:"type"`
			Mode        string `json:"mode"`
			AccountType string `json:"accountType"`
		} `json:"access"`
		BuiltinModelIDs []string `json:"builtinModelIds"`
	} `json:"config"`
}

// modelRule: a `config.modelConfigRules.modelRules[]` rule of the same file —
// `modelMatch` (a regular expression) and the window
// `config.properties.contextWindow` it sets (0: the rule says nothing about it).
type modelRule struct {
	ModelMatch string `json:"modelMatch"`
	Config     struct {
		Properties struct {
			ContextWindow int `json:"contextWindow"`
		} `json:"properties"`
	} `json:"config"`
}

type builtinFilePath struct {
	Revision int `json:"revision"`
	Config   struct {
		ProviderConfigRules struct {
			ProviderRules []builtinRule `json:"providerRules"`
		} `json:"providerConfigRules"`
		ModelConfigRules struct {
			ModelRules []modelRule `json:"modelRules"`
		} `json:"modelConfigRules"`
	} `json:"config"`
}

// AccountPush: the parameters ready for provider/updateAccountConfig.
type AccountPush struct {
	Revision                    string
	BasedOnZCodeBuiltinRevision string
	Providers                   map[string]map[string]any
	States                      map[string]map[string]any
}

// BuildPush: reads the built-in and the vault, returns the push. A provider
// is `entitled` when its key (`account-provider:…:<pid>:…:api-key`) exists in the
// vault; it is `current` if it is the first entitled one in sorted order (stable
// from one start to the next).
func BuildPush(builtinFile string, vault VaultPath) (*AccountPush, error) {
	if vault == nil {
		vault = defaultVault
	}
	// An empty path must never be read: `filepath.Abs("")` would point to the current
	// directory (seen in acceptance testing).
	if builtinFile == "" {
		return nil, errors.New("ZCode built-in not found: empty path (ZCODE_BUILTIN_PROVIDER_CONFIG_FILE " +
			"missing, no file under ~/.zcode/v2/runtime)")
	}
	abs, err := filepath.Abs(builtinFile)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(abs); err != nil {
		return nil, fmt.Errorf("ZCode built-in not found: %s", abs)
	}
	b, err := os.ReadFile(abs)
	if err != nil {
		return nil, fmt.Errorf("push: unreadable built-in: %w", err)
	}
	var f builtinFilePath
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("push: invalid built-in: %w", err)
	}
	keys := map[string]bool{}
	if raw, err := os.ReadFile(vault()); err == nil {
		var vaultMap map[string]any
		if json.Unmarshal(raw, &vaultMap) == nil {
			for k := range vaultMap {
				keys[k] = true
			}
		} // unreadable vault: nobody is entitled, the sentinel will state its trouble
	}
	composite := fmt.Sprintf("zcode-builtin:%d:%x", f.Revision, sha256.Sum256([]byte(abs)))
	p := &AccountPush{Revision: composite, BasedOnZCodeBuiltinRevision: composite,
		Providers: map[string]map[string]any{}, States: map[string]map[string]any{}}
	withKey := []string{}
	for _, r := range f.Config.ProviderConfigRules.ProviderRules {
		if r.ProviderID == "" || r.Config.Access.Type == "" {
			continue
		}
		entitled := entitleProvider(keys, r.ProviderID)
		entry := map[string]any{
			"access": map[string]any{"type": r.Config.Access.Type, "entitled": entitled}}
		if len(r.Config.BuiltinModelIDs) > 0 {
			entry["builtinModelIds"] = r.Config.BuiltinModelIDs
		}
		p.Providers[r.ProviderID] = entry
		available := "unavailable"
		if entitled {
			available = "available"
			withKey = append(withKey, r.ProviderID)
		}
		p.States[r.ProviderID] = map[string]any{
			"availability": available, "entitled": entitled, "current": false}
	}
	sort.Strings(withKey)
	if len(withKey) > 0 {
		p.States[withKey[0]]["current"] = true
	}
	return p, nil
}

// barePID: the repository name of the provider without its account prefix —
// "account:zai-individual-coding-plan" → "zai-individual-coding-plan".
func barePID(pid string) string {
	for i := 0; i < len(pid); i++ {
		if pid[i] == ':' {
			return pid[i+1:]
		}
	}
	return pid
}

// planProviderID: the providerId of the individual coding plan account provider,
// read in the built-in file — THE source of the pid, since the engine only reads
// `account-provider:<providerId of the catalog>:identity` (acceptance testing:
// `oauth:active_provider` carries the FAMILY "zai", not the pid; an earlier
// completion had therefore written a key nothing reads). Preference: a zhipu-account
// rule in individual-coding-plan mode of the zai family, then any
// individual-coding-plan, then the first zhipu-account rule. "": the built-in says
// nothing about it (completion falls back to the measured form).
func planProviderID(builtinFile string) string {
	b, err := os.ReadFile(builtinFile)
	if err != nil {
		return ""
	}
	var f builtinFilePath
	if json.Unmarshal(b, &f) != nil {
		return ""
	}
	zhipu := []builtinRule{}
	for _, r := range f.Config.ProviderConfigRules.ProviderRules {
		if r.Config.Access.Type == "zhipu-account" {
			zhipu = append(zhipu, r)
		}
	}
	for _, want := range []func(builtinRule) bool{
		func(r builtinRule) bool {
			return r.Config.Access.Mode == "individual-coding-plan" &&
				(r.Config.Access.AccountType == zcodevault.ZaiFamily ||
					strings.Contains(r.ProviderID, zcodevault.ZaiFamily))
		},
		func(r builtinRule) bool { return r.Config.Access.Mode == "individual-coding-plan" },
		func(r builtinRule) bool { return true },
	} {
		for _, r := range zhipu {
			if want(r) {
				return r.ProviderID
			}
		}
	}
	return ""
}

// entitleProvider: a provider is entitled when its key exists in the vault — by
// its exact name or by the account prefix (the push and the model catalog decide
// alike). With OAuth (0.17.0): its account identity AND the access_token of its
// family.
func entitleProvider(keys map[string]bool, pid string) bool {
	return keys["account-provider:coding-plan:account:"+barePID(pid)+":api-key"] ||
		vaultKeysContain(keys, pid) ||
		entitleOAuth(keys, pid)
}

// entitleOAuth: the exact semantics of 0.17.0 for an OAuth account (measured in
// zcode.cjs on a Windows machine, `njn`): `entitled:true` if and only if the
// provider's identity key exists AND the access_token of its family too (absent
// `auth-source` means OAuth; `manual` goes through the former form, already covered
// above). A test of NAMES, never of values.
func entitleOAuth(keys map[string]bool, pid string) bool {
	if !keys[familyOf(pid).entreeAccessToken()] {
		return false
	}
	for _, shape := range zcodevault.IdentityShapes(pid) {
		if keys[shape] {
			return true
		}
	}
	return false
}

// vaultKeysContain: a provider key carries an account between the pid and
// ":api-key" — its uuid is unknown, we look at the prefix.
func vaultKeysContain(keys map[string]bool, pid string) bool {
	prefix := "account-provider:coding-plan:" + pid + ":account:"
	for k := range keys {
		if len(k) > len(prefix)+8 && k[:len(prefix)] == prefix {
			if k[len(k)-len(":api-key"):] == ":api-key" {
				return true
			}
		}
	}
	return false
}
