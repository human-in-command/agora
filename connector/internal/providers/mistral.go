package providers

// The Mistral account of Mistral Vibe (`vibe`).
//
// No undocumented HTTP endpoint is probed with the owner's key: quota stays
// unknown on the account itself, and HTTP 429 / quota exhaustion is reported
// live by the `vibe` adapter during turns.
//
// The key is read in memory only to check presence and derive a stable digest
// identifier (`mistral:key:<hex>`): neither the key nor its prefix is ever
// kept, logged, returned, or sent to Agora. The account is declared only when
// a readable credential is present on the machine.
//
// Lookup order (matching Vibe's own resolution, excluding OS keyring):
//   1. `cle_fichier` in `comptes.mistral`;
//   2. `env_file` in `comptes.mistral`, otherwise `$VIBE_HOME/.env` (`~/.vibe/.env`);
//   3. the environment variable (`env_var`, else `api_key_env_var` of `mistral`
//      in `$VIBE_HOME/config.toml`, defaulting to `MISTRAL_API_KEY`).

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
)

const (
	mistralDefaultEnvVar = "MISTRAL_API_KEY"
	mistralMaxKeyLen     = 200
)

// Mistral: the machine's Mistral account (Mistral Vibe CLI).
type Mistral struct {
	conf   *pyjson.Object
	home   string
	getenv func(string) string
}

func newMistral(conf *pyjson.Object) *Mistral {
	return &Mistral{
		conf:   conf,
		home:   machine.PersonalFolder(),
		getenv: os.Getenv,
	}
}

func (*Mistral) Name() string  { return "mistral" }
func (*Mistral) Label() string { return "Mistral" }

func (*Mistral) WhyNot() map[string]string {
	return map[string]string{
		"agora/account.quota.read":  "no documented public quota endpoint for a Mistral API key (exhaustion reported on 429)",
		"agora/account.models.list": "Mistral models are exposed through the vibe tool catalog",
	}
}

func (*Mistral) AllMeans() map[string]contract.Means { return nil }

// vibeHome: `$VIBE_HOME` if set, otherwise `~/.vibe`.
func (m *Mistral) vibeHome() string {
	if m.getenv != nil {
		if vh := strings.TrimSpace(m.getenv("VIBE_HOME")); vh != "" {
			return machine.Expand(vh)
		}
	}
	if m.home == "" {
		return ""
	}
	return filepath.Join(m.home, ".vibe")
}

// envVarName: the environment variable carrying the Mistral API key.
func (m *Mistral) envVarName() string {
	if v := m.conf.Get("env_var"); pyjson.Truthy(v) {
		if s := strings.TrimSpace(pyjson.Str(v)); s != "" {
			return s
		}
	}
	if vh := m.vibeHome(); vh != "" {
		if b, err := os.ReadFile(filepath.Join(vh, "config.toml")); err == nil {
			if name := VibeConfigAPIKeyEnvVar(string(b)); name != "" {
				return name
			}
		}
	}
	return mistralDefaultEnvVar
}

// validMistralKey: non-empty, bounded, and free of whitespace.
func validMistralKey(raw string) string {
	k := strings.TrimSpace(raw)
	if k == "" || len(k) > mistralMaxKeyLen || strings.ContainsAny(k, " \t\r\n") {
		return ""
	}
	return k
}

// key: the API key read from configured file, Vibe's `.env`, or process
// environment ("": none found). Never stored on the struct.
func (m *Mistral) key() string {
	if v := m.conf.Get("cle_fichier"); pyjson.Truthy(v) {
		p := machine.Expand(pyjson.Str(v))
		if b, err := os.ReadFile(p); err == nil {
			if k := validMistralKey(string(b)); k != "" {
				return k
			}
		}
	}
	envVar := m.envVarName()
	envPath := ""
	if v := m.conf.Get("env_file"); pyjson.Truthy(v) {
		envPath = machine.Expand(pyjson.Str(v))
	} else if vh := m.vibeHome(); vh != "" {
		envPath = filepath.Join(vh, ".env")
	}
	if envPath != "" {
		if b, err := os.ReadFile(envPath); err == nil {
			if k := validMistralKey(DotEnvValue(string(b), envVar)); k != "" {
				return k
			}
		}
	}
	if m.getenv != nil {
		if k := validMistralKey(m.getenv(envVar)); k != "" {
			return k
		}
	}
	return ""
}

// MachineAccounts: declares one account only when a readable Mistral
// credential exists on the machine. The key itself never leaves this method.
func (m *Mistral) MachineAccounts() ([]contract.LocalAccount, error) {
	k := m.key()
	if k == "" {
		return nil, nil
	}
	sum := sha256.Sum256([]byte(k))
	k = ""
	label := "Mistral (Vibe)"
	if v := m.conf.Get("libelle"); pyjson.Truthy(v) {
		label = contract.Truncate(pyjson.Str(v), 100)
	}
	return []contract.LocalAccount{{
		Provider: "mistral",
		Label:    label,
		Type:     "subscription",
		Tools:    []string{"vibe"},
		Conf:     map[string]any{"cle": "mistral:key:" + hex.EncodeToString(sum[:8])},
	}}, nil
}

// Identifier: `mistral:key:<digest>` — never the key nor its prefix.
func (*Mistral) Identifier(c contract.LocalAccount) string {
	s, _ := c.Conf["cle"].(string)
	return s
}

// DotEnvValue (pure): reads a single variable from a `.env` file, ignoring
// comments and blank lines, stripping an optional `export ` prefix and
// matching single or double quotes.
func DotEnvValue(content, name string) string {
	if name == "" {
		return ""
	}
	for _, raw := range strings.Split(content, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "export ") || strings.HasPrefix(line, "export\t") {
			line = strings.TrimSpace(line[len("export"):])
		}
		k, val, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(k) != name {
			continue
		}
		val = strings.TrimSpace(val)
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') ||
			(val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		} else if i := strings.Index(val, " #"); i >= 0 {
			val = strings.TrimSpace(val[:i])
		}
		return strings.TrimSpace(val)
	}
	return ""
}

// VibeConfigAPIKeyEnvVar (pure): reads `api_key_env_var` from the `mistral`
// `[[providers]]` block of Vibe's `config.toml`, returning "" if not set.
func VibeConfigAPIKeyEnvVar(config string) string {
	inProviders := false
	curName := ""
	curEnvVar := ""
	flush := func() string {
		if inProviders && curName == "mistral" && curEnvVar != "" {
			return curEnvVar
		}
		return ""
	}
	for _, raw := range strings.Split(config, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			if found := flush(); found != "" {
				return found
			}
			inProviders = line == "[[providers]]"
			curName, curEnvVar = "", ""
			continue
		}
		if !inProviders {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key := strings.TrimSpace(k)
		val := unquoteTOMLString(v)
		switch key {
		case "name":
			curName = val
		case "api_key_env_var":
			curEnvVar = val
		}
	}
	return flush()
}

func unquoteTOMLString(raw string) string {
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
