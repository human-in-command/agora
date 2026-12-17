package providers

// The OpenRouter account of OpenCode, and its quota, read from OpenRouter's
// `GET /api/v1/key` with the key itself (measured): its spending limit
// (`limit`, `limit_remaining`) and the daily allowance of free requests
// (`free_model_daily_requests: {used, limit, remaining}`), which OpenRouter
// resets at midnight UTC. The account is a plain subscription for Odea: one
// window, `jour`, used/limit of that allowance.
//
// The key is read from a file, never from the configuration: the section's
// `cle_fichier`, otherwise the `{file:…}` that OpenCode's own configuration
// gives for `provider.openrouter.options.apiKey`. It is sent to OpenRouter only,
// and its identifier in Odea is a digest of it (neither the key nor its start).

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/shared/apiv3"
)

const (
	// OpenRouterKeyInfo: the key's own state (limit, usage, free allowance).
	OpenRouterKeyInfo   = "https://openrouter.ai/api/v1/key"
	openRouterCacheTTL  = 5 * time.Minute
	openRouterMaxKeyLen = 200
)

// ErrNoOpenRouter: no readable key.
var ErrNoOpenRouter = errors.New("OpenRouter key missing or unreadable")

// reFileRef: `{file:<path>}` in OpenCode's configuration.
var reFileRef = regexp.MustCompile(`^\{file:([^}]+)\}$`)

// OpenRouter: the machine's OpenRouter account (OpenCode).
type OpenRouter struct {
	conf *pyjson.Object
	home string
	// fetch: the body of GET /api/v1/key (replaceable by tests).
	fetch func(key string) ([]byte, error)

	mu     sync.Mutex
	cached time.Time
	quota  *contract.Quotas
	err    error
}

func newOpenRouter(conf *pyjson.Object) *OpenRouter {
	return &OpenRouter{conf: conf, home: machine.PersonalFolder(), fetch: fetchOpenRouterKey}
}

func (*OpenRouter) Name() string              { return "openrouter" }
func (*OpenRouter) Label() string             { return "OpenRouter" }
func (*OpenRouter) WhyNot() map[string]string { return nil }

func (*OpenRouter) AllMeans() map[string]contract.Means {
	return map[string]contract.Means{"agora/account.quota.read": {
		Via: "GET openrouter.ai/api/v1/key with the key: daily free-request allowance", Reliability: contract.Observed,
	}}
}

// keyFile: where the key lives ("": nowhere known).
func (o *OpenRouter) keyFile() string {
	if v := o.conf.Get("cle_fichier"); pyjson.Truthy(v) {
		return machine.Expand(pyjson.Str(v))
	}
	for _, name := range []string{"opencode.json", "opencode.jsonc"} {
		b, err := os.ReadFile(filepath.Join(o.home, ".config", "opencode", name))
		if err != nil {
			continue
		}
		if p := OpenCodeKeyFile(string(b)); p != "" {
			return machine.Expand(p)
		}
	}
	return ""
}

// OpenCodeKeyFile (pure): the file OpenCode's configuration names for the
// OpenRouter key (`"apiKey": "{file:<path>}"`), "" if it names none. Comments
// (`//` lines of the JSONC form) are ignored.
func OpenCodeKeyFile(config string) string {
	var lines []string
	for _, l := range strings.Split(config, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(l), "//") {
			lines = append(lines, l)
		}
	}
	var doc struct {
		Provider map[string]struct {
			Options struct {
				APIKey string `json:"apiKey"`
			} `json:"options"`
		} `json:"provider"`
	}
	if json.Unmarshal([]byte(strings.Join(lines, "\n")), &doc) != nil {
		return ""
	}
	m := reFileRef.FindStringSubmatch(strings.TrimSpace(doc.Provider["openrouter"].Options.APIKey))
	if m == nil {
		return ""
	}
	return strings.TrimSpace(m[1])
}

// key: the key read from its file ("": none).
func (o *OpenRouter) key() string {
	p := o.keyFile()
	if p == "" {
		return ""
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	k := strings.TrimSpace(string(b))
	if k == "" || len(k) > openRouterMaxKeyLen || strings.ContainsAny(k, " \t\r\n") {
		return ""
	}
	return k
}

// MachineAccounts: one account when OpenCode can read a key.
func (o *OpenRouter) MachineAccounts() ([]contract.LocalAccount, error) {
	k := o.key()
	if k == "" {
		return nil, nil
	}
	sum := sha256.Sum256([]byte(k))
	return []contract.LocalAccount{{
		Provider: "openrouter", Label: "OpenRouter (OpenCode)", Type: "subscription", BillingTier: "free",
		Tools: []string{"opencode", "pi", "dsh"},
		Conf:  map[string]any{"cle": "openrouter:key:" + hex.EncodeToString(sum[:8])},
	}}, nil
}

// Identifier: `openrouter:key:<digest>` — neither the key nor its start.
func (*OpenRouter) Identifier(c contract.LocalAccount) string {
	s, _ := c.Conf["cle"].(string)
	return s
}

func (o *OpenRouter) ReadQuotasCondition(contract.LocalAccount) string {
	if o.key() == "" {
		return "OpenRouter key not found (key_file, or {file:…} in OpenCode config)"
	}
	return ""
}

func (o *OpenRouter) ReadQuotasConditionCode(c contract.LocalAccount) apiv3.QuotaReadCode {
	if o.ReadQuotasCondition(c) != "" {
		return apiv3.QuotaReadAuthFailed
	}
	return ""
}

// ReadQuotas: the last reading, run again after five minutes.
func (o *OpenRouter) ReadQuotas(contract.LocalAccount) (*contract.Quotas, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.cached.IsZero() && time.Since(o.cached) < openRouterCacheTTL {
		return o.quota, o.err
	}
	o.cached = time.Now()
	k := o.key()
	if k == "" {
		o.quota, o.err = nil, ErrNoOpenRouter
		return o.quota, o.err
	}
	body, err := o.fetch(k)
	if err != nil {
		o.quota, o.err = nil, err
		return o.quota, o.err
	}
	o.quota, o.err = OpenRouterQuotas(body, time.Now())
	return o.quota, o.err
}

// fetchOpenRouterKey: GET /api/v1/key. The error never carries the key.
func fetchOpenRouterKey(key string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, OpenRouterKeyInfo, nil)
	if err != nil {
		return nil, &contract.Failure{Reason: "OpenRouter request failed", Code: apiv3.QuotaReadReadFailed}
	}
	req.Header.Set("Authorization", "Bearer "+key)
	c := &http.Client{Timeout: 20 * time.Second}
	resp, err := c.Do(req)
	if err != nil {
		return nil, &contract.Failure{Reason: "OpenRouter unreachable", Code: apiv3.QuotaReadReadFailed}
	}
	defer resp.Body.Close()
	var b []byte
	buf := make([]byte, 32<<10)
	for len(b) < 256<<10 {
		n, e := resp.Body.Read(buf)
		b = append(b, buf[:n]...)
		if e != nil {
			break
		}
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, &contract.Failure{Reason: fmt.Sprintf("OpenRouter /api/v1/key : HTTP %d", resp.StatusCode), Code: apiv3.QuotaReadAuthFailed}
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, &contract.Failure{Reason: fmt.Sprintf("OpenRouter /api/v1/key : HTTP %d", resp.StatusCode), Code: apiv3.QuotaReadRateLimited}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &contract.Failure{Reason: fmt.Sprintf("OpenRouter /api/v1/key : HTTP %d", resp.StatusCode), Code: apiv3.QuotaReadReadFailed}
	}
	return b, nil
}

// OpenRouterQuotas (pure): the `jour` window of the free allowance — its use in
// percent, back at the next midnight UTC.
func OpenRouterQuotas(body []byte, now time.Time) (*contract.Quotas, error) {
	var r struct {
		Data struct {
			Free *struct {
				Used  float64 `json:"used"`
				Limit float64 `json:"limit"`
			} `json:"free_model_daily_requests"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &r) != nil || r.Data.Free == nil || r.Data.Free.Limit <= 0 {
		return nil, errors.New("OpenRouter /api/v1/key: unreadable free tier allowance")
	}
	u := r.Data.Free.Used / r.Data.Free.Limit * 100
	u = min(max(u, 0), 100)
	y, m, d := now.UTC().Date()
	reset := time.Date(y, m, d+1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339)
	return &contract.Quotas{Reliability: contract.Observed,
		Windows: []contract.Window{{Window: "jour", Utilization: u, ResetAt: reset}}}, nil
}
