package providers

// The Mistral account of Mistral Vibe (`vibe`).
//
// Quotas are read from the public billing API with the same key:
//   GET https://api.mistral.ai/v1/billing/budget -> vibe_budget windows (usage_percentage, resets_at)
//   GET https://api.mistral.ai/v1/billing/subscription -> plan_name, payg_enabled, vibe_payg_enabled
//
// The account is declared when a readable credential is present on the machine.
// The key is read in memory only to check presence and derive a stable digest
// identifier (`mistral:key:<hex>`): neither the key nor its prefix is ever
// kept, logged, returned, or sent to Odea.
//
// Lookup order (matching Vibe's own resolution, excluding OS keyring):
//   1. `cle_fichier` in `comptes.mistral`;
//   2. `env_file` in `comptes.mistral`, otherwise `$VIBE_HOME/.env` (`~/.vibe/.env`);
//   3. the environment variable (`env_var`, else `api_key_env_var` of `mistral`
//      in `$VIBE_HOME/config.toml`, defaulting to `MISTRAL_API_KEY`).

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/shared/apiv3"
)

const (
	mistralDefaultEnvVar   = "MISTRAL_API_KEY"
	mistralMaxKeyLen       = 200
	mistralBudgetURL       = "https://api.mistral.ai/v1/billing/budget"
	mistralSubscriptionURL = "https://api.mistral.ai/v1/billing/subscription"
	mistralCacheTTL        = 5 * time.Minute
	mistralHTTPTimeout     = 20 * time.Second
	mistralMaxBody         = 256 << 10 // 256 KiB
)

// Mistral: the machine's Mistral account (Mistral Vibe CLI).
type Mistral struct {
	conf   *pyjson.Object
	home   string
	getenv func(string) string
	// fetch: GET /v1/billing/budget and /v1/billing/subscription (replaceable by tests).
	fetch func(url, what, key string) ([]byte, error)

	mu     sync.Mutex
	cached time.Time
	quota  *contract.Quotas
	err    error
}

func newMistral(conf *pyjson.Object) *Mistral {
	return &Mistral{
		conf:   conf,
		home:   machine.PersonalFolder(),
		getenv: os.Getenv,
		fetch:  fetchMistral,
	}
}

func (*Mistral) Name() string  { return "mistral" }
func (*Mistral) Label() string { return "Mistral" }

func (*Mistral) WhyNot() map[string]string { return nil }

func (*Mistral) AllMeans() map[string]contract.Means {
	return map[string]contract.Means{"agora/account.quota.read": {
		Via: "GET api.mistral.ai/v1/billing/budget and /subscription with the key", Reliability: contract.Observed,
	}}
}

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
		return m.unreadableKeyAccount(), nil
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

// unreadableKeyAccount: Vibe is set up on this machine (its home folder exists)
// but no key can be read. The account is returned without identity, so that the
// connector says so once in its journal ("identity unreadable, no account
// declared") instead of staying silent; nothing is declared to Odea. The label
// names the places looked at, never a value.
func (m *Mistral) unreadableKeyAccount() []contract.LocalAccount {
	vh := m.vibeHome()
	if vh == "" {
		return nil
	}
	if st, err := os.Stat(vh); err != nil || !st.IsDir() {
		return nil
	}
	return []contract.LocalAccount{{
		Provider: "mistral",
		Label:    "Mistral (Vibe): no key in cle_fichier, <VIBE_HOME>/.env or $" + m.envVarName(),
		Type:     "subscription",
		Tools:    []string{"vibe"},
		Conf:     map[string]any{},
	}}
}

// Identifier: `mistral:key:<digest>` — never the key nor its prefix.
func (*Mistral) Identifier(c contract.LocalAccount) string {
	s, _ := c.Conf["cle"].(string)
	return s
}

// ReadQuotasCondition: contract.ReadsQuotas — ready when a key is present.
func (m *Mistral) ReadQuotasCondition(contract.LocalAccount) string {
	if m.key() == "" {
		return "Mistral key not found (cle_fichier, env_file, VIBE_HOME/.env, or MISTRAL_API_KEY)"
	}
	return ""
}

// ReadQuotasConditionCode returns the structured code when ReadQuotasCondition refuses.
func (m *Mistral) ReadQuotasConditionCode(c contract.LocalAccount) apiv3.QuotaReadCode {
	if m.ReadQuotasCondition(c) != "" {
		return apiv3.QuotaReadAuthFailed
	}
	return ""
}

// ReadQuotas: the last reading, run again after five minutes.
func (m *Mistral) ReadQuotas(contract.LocalAccount) (*contract.Quotas, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.cached.IsZero() && time.Since(m.cached) < mistralCacheTTL {
		return m.quota, m.err
	}
	m.cached = time.Now()
	k := m.key()
	if k == "" {
		m.quota, m.err = nil, &contract.Failure{Reason: "Mistral key not found", Code: apiv3.QuotaReadAuthFailed}
		return m.quota, m.err
	}
	budgetBody, budgetErr := m.fetch(mistralBudgetURL, "budget", k)
	subBody, subErr := m.fetch(mistralSubscriptionURL, "subscription", k)
	m.quota, m.err = MistralQuotas(budgetBody, budgetErr, subBody, subErr)
	return m.quota, m.err
}

// fetchMistral: GET /v1/billing/{budget,subscription}. The error never carries the key.
func fetchMistral(url, what, key string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, &contract.Failure{Reason: fmt.Sprintf("Mistral %s request failed", what), Code: apiv3.QuotaReadReadFailed}
	}
	req.Header.Set("Authorization", "Bearer "+key)
	c := &http.Client{Timeout: mistralHTTPTimeout}
	resp, err := c.Do(req)
	if err != nil {
		return nil, &contract.Failure{Reason: fmt.Sprintf("Mistral %s unreachable", what), Code: apiv3.QuotaReadReadFailed}
	}
	defer func() { _ = resp.Body.Close() }()
	var b []byte
	buf := make([]byte, 32<<10)
	for len(b) < mistralMaxBody {
		n, e := resp.Body.Read(buf)
		b = append(b, buf[:n]...)
		if e != nil {
			break
		}
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, &contract.Failure{Reason: fmt.Sprintf("Mistral /v1/billing/%s: HTTP %d", what, resp.StatusCode), Code: apiv3.QuotaReadAuthFailed}
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, &contract.Failure{Reason: fmt.Sprintf("Mistral /v1/billing/%s: HTTP %d", what, resp.StatusCode), Code: apiv3.QuotaReadRateLimited}
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, &contract.Failure{Reason: fmt.Sprintf("Mistral /v1/billing/%s: HTTP %d", what, resp.StatusCode), Code: apiv3.QuotaReadNoEndpoint}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &contract.Failure{Reason: fmt.Sprintf("Mistral /v1/billing/%s: HTTP %d", what, resp.StatusCode), Code: apiv3.QuotaReadReadFailed}
	}
	return b, nil
}

// MistralQuotas (pure): builds Quotas from the two billing responses.
// budgetBody/budgetErr from /v1/billing/budget; subBody/subErr from /v1/billing/subscription.
// Windows keep their own name (month, day, week, 5h); unknown names are skipped.
// A failed subscription still sends the budget windows with no plan.
// Percentage is clamped to 0–100. Zero initial_budget or missing vibe_budget means unmeasured.
func MistralQuotas(budgetBody []byte, budgetErr error, subBody []byte, subErr error) (*contract.Quotas, error) {
	// Budget error takes precedence — propagate it directly.
	if budgetErr != nil {
		return nil, budgetErr
	}

	windows, parseErr := parseMistralBudget(budgetBody)
	if parseErr != nil {
		return nil, parseErr
	}
	plan := parseMistralSubscription(subBody, subErr)

	if len(windows) == 0 {
		return nil, &contract.Failure{Reason: "Mistral: no measurable budget windows", Code: apiv3.QuotaReadUnmeasured}
	}

	return &contract.Quotas{
		Windows:     windows,
		Plan:        plan,
		Reliability: contract.Observed,
	}, nil
}

// parseMistralBudget parses the budget response and returns quota windows.
// Returns error for invalid JSON (read_failed), nil windows for unmeasured.
func parseMistralBudget(budgetBody []byte) ([]contract.Window, error) {
	if len(budgetBody) == 0 {
		return nil, nil
	}
	var budgetResp struct {
		VibeBudget *struct {
			InitialBudget   float64 `json:"initial_budget"`
			UsagePercentage float64 `json:"usage_percentage"`
			Windows         []struct {
				Name            string  `json:"name"`
				UsagePercentage float64 `json:"usage_percentage"`
				ResetsAt        string  `json:"resets_at"`
			} `json:"windows"`
		} `json:"vibe_budget"`
	}
	if json.Unmarshal(budgetBody, &budgetResp) != nil {
		return nil, &contract.Failure{Reason: "Mistral budget: invalid JSON", Code: apiv3.QuotaReadReadFailed}
	}
	if budgetResp.VibeBudget == nil {
		return nil, nil
	}
	vb := budgetResp.VibeBudget
	if vb.InitialBudget <= 0 || len(vb.Windows) == 0 {
		return nil, nil
	}
	var windows []contract.Window
	for _, w := range vb.Windows {
		name := strings.ToLower(strings.TrimSpace(w.Name))
		if name == "" {
			continue
		}
		// Keep known window names; skip unknown ones to avoid collisions.
		switch name {
		case "month", "day", "week", "5h":
		default:
			continue
		}
		u := w.UsagePercentage
		u = min(max(u, 0), 100)
		resetAt := strings.TrimSpace(w.ResetsAt)
		if resetAt == "" {
			continue
		}
		windows = append(windows, contract.Window{
			Window:      name,
			Utilization: u,
			ResetAt:     resetAt,
		})
	}
	return windows, nil
}

// parseMistralSubscription parses the subscription response and returns the plan.
func parseMistralSubscription(subBody []byte, subErr error) string {
	if subErr != nil || len(subBody) == 0 {
		return ""
	}
	var subResp struct {
		PlanName        string `json:"plan_name"`
		PaygEnabled     bool   `json:"payg_enabled"`
		VibePaygEnabled bool   `json:"vibe_payg_enabled"`
	}
	if json.Unmarshal(subBody, &subResp) != nil {
		return ""
	}
	pn := strings.ToUpper(strings.TrimSpace(subResp.PlanName))
	if pn == "FREE" && !subResp.PaygEnabled && !subResp.VibePaygEnabled {
		return "free"
	}
	return ""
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

var _ contract.Provider = (*Mistral)(nil)
var _ contract.ReadsQuotas = (*Mistral)(nil)
var _ contract.ReadsQuotasWithCode = (*Mistral)(nil)
