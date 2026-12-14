package providers

// OpenCode Zen Free account detection and optional quota reading.
//
// OpenCode Zen provides free models under the "opencode" provider in OpenCode.
// Detection checks, in order:
//  1. Explicit connector configuration (`comptes.opencode` in config.json).
//  2. OpenCode's auth file (`~/.local/share/opencode/auth.json` or
//     `$XDG_DATA_HOME/opencode/auth.json`) containing an `"opencode"` entry.
//  3. OpenCode's config (`~/.config/opencode/opencode.json` or `.jsonc`)
//     referencing `provider.opencode` or an `opencode/*` model.
//  4. Native CLI auto-detection when the `opencode` binary is installed and
//     `opencode models opencode` lists at least one free OpenCode Zen model.
//
// OpenCode Zen Free does not always expose a quota API: when an optional
// `quota_url` is configured, ReadQuotas polls it with separate 429 and
// 502/503 backoff; otherwise ReadQuotasCondition reports that quota reading is
// unavailable and the account is declared cleanly as an unmeasured free account.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	openCodeZenProvider    = "opencode"
	openCodeZenCacheTTL    = 5 * time.Minute
	openCodeZenCLICacheTTL = 5 * time.Minute
	openCodeZenCLITimeout  = 15 * time.Second
	openCodeZenMaxKeyLen   = 512
)

// OpenCodeZen detects and optionally reads quotas for OpenCode Zen Free accounts.
type OpenCodeZen struct {
	conf          *pyjson.Object
	home          string
	dataHome      string
	now           func() time.Time
	fetch         func(endpoint, token string) (int, []byte, http.Header, error)
	findBin       func(name string) string
	listCLIModels func(bin string) (string, error)
	cliCacheTTL   time.Duration

	backoff   Backoff
	transient TransientBackoff

	cliMu      sync.Mutex
	cliCached  time.Time
	cliHasFree bool

	mu     sync.Mutex
	cached time.Time
	quota  *contract.Quotas
	err    error
}

func newOpenCodeZen(conf *pyjson.Object) *OpenCodeZen {
	return &OpenCodeZen{
		conf:          conf,
		home:          machine.PersonalFolder(),
		dataHome:      os.Getenv("XDG_DATA_HOME"),
		now:           time.Now,
		fetch:         fetchOpenCodeZenQuota,
		findBin:       machine.FindExecutable,
		listCLIModels: runOpenCodeZenModels,
		cliCacheTTL:   openCodeZenCLICacheTTL,
	}
}

func (*OpenCodeZen) Name() string              { return openCodeZenProvider }
func (*OpenCodeZen) Label() string             { return "OpenCode Zen" }
func (*OpenCodeZen) WhyNot() map[string]string { return nil }

func (*OpenCodeZen) AllMeans() map[string]contract.Means {
	return map[string]contract.Means{
		"agora/account.quota.read": {
			Via:         "optional GET quota_url when configured for OpenCode Zen",
			Reliability: contract.Observed,
		},
	}
}

func (o *OpenCodeZen) clock() time.Time {
	if o.now != nil {
		return o.now()
	}
	return time.Now()
}

func (o *OpenCodeZen) disabled() bool {
	if o.conf == nil || !o.conf.Has("enabled") {
		return false
	}
	return !pyjson.Truthy(o.conf.Get("enabled"))
}

func (o *OpenCodeZen) quotaURL() string {
	if o.conf == nil {
		return ""
	}
	if v := o.conf.Get("quota_url"); pyjson.Truthy(v) {
		return strings.TrimSpace(pyjson.Str(v))
	}
	return ""
}

func (o *OpenCodeZen) label() string {
	if o.conf != nil {
		for _, k := range []string{"label", "libelle"} {
			if v := o.conf.Get(k); pyjson.Truthy(v) {
				if s := strings.TrimSpace(pyjson.Str(v)); s != "" {
					return contract.Truncate(s, 100)
				}
			}
		}
	}
	return "OpenCode Zen"
}

func (o *OpenCodeZen) tools() []string {
	if o.conf != nil {
		for _, k := range []string{"tools", "outils"} {
			if t := texts(o.conf.Get(k)); len(t) > 0 {
				return t
			}
		}
	}
	return []string{"opencode"}
}

// authPaths returns candidate locations of OpenCode's auth.json.
func (o *OpenCodeZen) authPaths() []string {
	var paths []string
	if o.conf != nil {
		for _, k := range []string{"auth_file", "identifiants"} {
			if v := o.conf.Get(k); pyjson.Truthy(v) {
				paths = append(paths, machine.Expand(pyjson.Str(v)))
			}
		}
	}
	if o.dataHome != "" {
		paths = append(paths, filepath.Join(o.dataHome, "opencode", "auth.json"))
	}
	if o.home != "" {
		paths = append(paths,
			filepath.Join(o.home, ".local", "share", "opencode", "auth.json"),
			filepath.Join(o.home, ".opencode", "auth.json"),
		)
	}
	return paths
}

// keyFile returns the path to a key file configured in connector config or
// OpenCode's config (`provider.opencode.options.apiKey: "{file:...}"`).
func (o *OpenCodeZen) keyFile() string {
	if o.conf != nil {
		for _, k := range []string{"key_file", "cle_fichier", "token_file"} {
			if v := o.conf.Get(k); pyjson.Truthy(v) {
				return machine.Expand(pyjson.Str(v))
			}
		}
	}
	if o.home == "" {
		return ""
	}
	for _, name := range []string{"opencode.json", "opencode.jsonc"} {
		b, err := os.ReadFile(filepath.Join(o.home, ".config", "opencode", name))
		if err != nil {
			continue
		}
		if p := OpenCodeZenKeyFile(string(b)); p != "" {
			return machine.Expand(p)
		}
	}
	return ""
}

// readToken reads an optional OpenCode Zen API/OAuth token in memory without
// ever logging or storing it in Conf.
func (o *OpenCodeZen) readToken() string {
	if o.conf != nil {
		if v := o.conf.Get("env_var"); pyjson.Truthy(v) {
			if k := cleanSecret(os.Getenv(strings.TrimSpace(pyjson.Str(v))), openCodeZenMaxKeyLen); k != "" {
				return k
			}
		}
	}
	if p := o.keyFile(); p != "" {
		if b, err := os.ReadFile(p); err == nil {
			if k := cleanSecret(string(b), openCodeZenMaxKeyLen); k != "" {
				return k
			}
		}
	}
	for _, p := range o.authPaths() {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if k := ParseOpenCodeZenAuth(b); k != "" {
			return k
		}
	}
	return ""
}

// configMentionsZen reports whether ~/.config/opencode/opencode.json[c]
// configures the `opencode` provider or an `opencode/*` model.
func (o *OpenCodeZen) configMentionsZen() bool {
	if o.home == "" {
		return false
	}
	for _, name := range []string{"opencode.json", "opencode.jsonc"} {
		b, err := os.ReadFile(filepath.Join(o.home, ".config", "opencode", name))
		if err != nil {
			continue
		}
		if OpenCodeConfigHasZen(string(b)) {
			return true
		}
	}
	return false
}

// authMentionsZen reports whether any candidate auth.json has an `"opencode"` entry.
func (o *OpenCodeZen) authMentionsZen() bool {
	for _, p := range o.authPaths() {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if OpenCodeAuthHasZen(b) {
			return true
		}
	}
	return false
}

// cliHasFreeModels probes `opencode models opencode` when the `opencode` binary
// is installed, caching the result for cliCacheTTL so inventory refreshes do
// not spawn a subprocess on every tick.
func (o *OpenCodeZen) cliHasFreeModels() bool {
	if o.findBin == nil || o.listCLIModels == nil {
		return false
	}
	ttl := o.cliCacheTTL
	if ttl <= 0 {
		ttl = openCodeZenCLICacheTTL
	}
	now := o.clock()
	o.cliMu.Lock()
	if !o.cliCached.IsZero() && now.Sub(o.cliCached) < ttl {
		hasFree := o.cliHasFree
		o.cliMu.Unlock()
		return hasFree
	}
	o.cliMu.Unlock()

	hasFree := false
	if bin := o.findBin("opencode"); bin != "" {
		if out, err := o.listCLIModels(bin); err == nil {
			hasFree = OpenCodeCLIHasFreeModels(out)
		}
	}

	o.cliMu.Lock()
	o.cliCached = now
	o.cliHasFree = hasFree
	o.cliMu.Unlock()
	return hasFree
}

func runOpenCodeZenModels(bin string) (string, error) {
	cmd, end := machine.CommandWithTimeout(openCodeZenCLITimeout, bin, "models", openCodeZenProvider)
	defer end()
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// MachineAccounts detects OpenCode Zen Free when explicitly configured, present
// in OpenCode's auth.json, referenced in OpenCode's configuration, or exposed
// as free models by an installed `opencode` CLI.
func (o *OpenCodeZen) MachineAccounts() ([]contract.LocalAccount, error) {
	if o.disabled() {
		return nil, nil
	}
	token := o.readToken()
	configured := o.conf != nil
	detected := configured || token != "" || o.authMentionsZen() || o.configMentionsZen() || o.cliHasFreeModels()
	if !detected {
		return nil, nil
	}

	key := o.accountKey(token)
	accConf := map[string]any{"key": key}
	if u := o.quotaURL(); u != "" {
		accConf["quota_url"] = u
	}
	return []contract.LocalAccount{{
		Provider:    openCodeZenProvider,
		Label:       o.label(),
		Type:        "subscription",
		BillingTier: "free",
		Tools:       o.tools(),
		Conf:        accConf,
	}}, nil
}

func (o *OpenCodeZen) accountKey(token string) string {
	if o.conf != nil {
		for _, k := range []string{"account_key", "key"} {
			if v := o.conf.Get(k); pyjson.Truthy(v) {
				s := strings.TrimSpace(pyjson.Str(v))
				if s != "" {
					if !strings.Contains(s, ":") {
						return openCodeZenProvider + ":" + s
					}
					return s
				}
			}
		}
	}
	if token != "" {
		sum := sha256.Sum256([]byte(token))
		return "opencode:zen:" + hex.EncodeToString(sum[:8])
	}
	return "opencode:zen:free"
}

// Identifier returns the stable account key (`opencode:zen:<digest>` or
// `opencode:zen:free`), never a raw token.
func (*OpenCodeZen) Identifier(c contract.LocalAccount) string {
	s, _ := c.Conf["key"].(string)
	return s
}

// ReadQuotas reads optional OpenCode Zen quota information when `quota_url` is
// configured, keeping 502/503 short backoff separate from 429 quota pauses.
func (o *OpenCodeZen) ReadQuotas(c contract.LocalAccount) (*contract.Quotas, error) {
	endpoint := confString(c, "quota_url", o.quotaURL())
	if endpoint == "" {
		return nil, &contract.Failure{Reason: "OpenCode Zen quota_url not configured", Code: apiv3.QuotaReadNoEndpoint}
	}
	now := o.clock()
	if o.backoff.Waiting(now) > 0 {
		return nil, &contract.Failure{Reason: Reason429, Code: apiv3.QuotaReadRateLimited}
	}
	if o.transient.Waiting(now) > 0 {
		return nil, &contract.Failure{Reason: Reason503, Code: apiv3.QuotaReadReadFailed}
	}

	o.mu.Lock()
	if !o.cached.IsZero() && now.Sub(o.cached) < openCodeZenCacheTTL && o.err == nil && o.quota != nil {
		q := o.quota
		o.mu.Unlock()
		return q, nil
	}
	o.mu.Unlock()

	token := o.readToken()
	status, body, headers, err := o.fetch(endpoint, token)
	token = ""
	if err != nil {
		return nil, &contract.Failure{Reason: "OpenCode Zen quota unreachable", Code: apiv3.QuotaReadReadFailed}
	}
	retryAfter := ReadRetryAfter(headers.Get("Retry-After"), now)
	switch {
	case status == http.StatusTooManyRequests:
		o.backoff.Failure429(now, retryAfter)
		return nil, &contract.Failure{Reason: Reason429, RetryAfter: retryAfter, Code: apiv3.QuotaReadRateLimited}
	case IsTransientHTTPStatus(status):
		o.transient.FailureTransient(now, status, retryAfter)
		reason := Reason503
		if status == http.StatusBadGateway {
			reason = Reason502
		}
		return nil, &contract.Failure{Reason: reason, RetryAfter: retryAfter, Code: apiv3.QuotaReadReadFailed}
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return nil, &contract.Failure{Reason: fmt.Sprintf("credentials refused (%d): token expired or revoked", status), Code: apiv3.QuotaReadAuthFailed}
	case status >= 400:
		return nil, &contract.Failure{Reason: fmt.Sprintf("OpenCode Zen quota: HTTP %d", status), Code: apiv3.QuotaReadReadFailed}
	}

	o.backoff.Success()
	o.transient.Success()

	q, err := OpenCodeZenQuotas(body, now)
	if err != nil {
		return nil, &contract.Failure{Reason: err.Error(), Code: apiv3.QuotaReadReadFailed}
	}
	o.mu.Lock()
	o.cached = now
	o.quota = q
	o.err = nil
	o.mu.Unlock()
	return q, nil
}

func fetchOpenCodeZenQuota(endpoint, token string) (int, []byte, http.Header, error) {
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, nil, nil, errors.New("OpenCode Zen request failed")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", Agent)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client := &http.Client{Timeout: HTTPTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, nil, errors.New("OpenCode Zen unreachable")
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	return resp.StatusCode, body, resp.Header, nil
}

// OpenCodeZenQuotas (pure) parses optional quota JSON from an OpenCode Zen
// quota endpoint. Supports either explicit `windows[]`, a `daily` counter
// (`{used, limit, resets_at}`), or top-level `{used, limit, resets_at}`.
func OpenCodeZenQuotas(body []byte, now time.Time) (*contract.Quotas, error) {
	var doc struct {
		Plan    string `json:"plan"`
		Windows []struct {
			Scope       string  `json:"scope"`
			Window      string  `json:"window"`
			Utilization float64 `json:"utilization"`
			ResetsAt    string  `json:"resets_at"`
		} `json:"windows"`
		Daily *struct {
			Used     float64 `json:"used"`
			Limit    float64 `json:"limit"`
			ResetsAt string  `json:"resets_at"`
		} `json:"daily"`
		Used     float64 `json:"used"`
		Limit    float64 `json:"limit"`
		ResetsAt string  `json:"resets_at"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, errors.New("OpenCode Zen quota: unreadable JSON")
	}
	var wins []contract.Window
	for _, w := range doc.Windows {
		name := strings.TrimSpace(w.Window)
		if name == "" || w.Utilization < 0 {
			continue
		}
		wins = append(wins, contract.Window{
			Scope:       strings.TrimSpace(w.Scope),
			Window:      name,
			Utilization: min(max(w.Utilization, 0), 100),
			ResetAt:     strings.TrimSpace(w.ResetsAt),
		})
	}
	if len(wins) == 0 && doc.Daily != nil && doc.Daily.Limit > 0 {
		u := min(max(doc.Daily.Used/doc.Daily.Limit*100, 0), 100)
		res := strings.TrimSpace(doc.Daily.ResetsAt)
		if res == "" {
			y, m, d := now.UTC().Date()
			res = time.Date(y, m, d+1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339)
		}
		wins = append(wins, contract.Window{Window: "jour", Utilization: u, ResetAt: res})
	}
	if len(wins) == 0 && doc.Limit > 0 {
		u := min(max(doc.Used/doc.Limit*100, 0), 100)
		res := strings.TrimSpace(doc.ResetsAt)
		if res == "" {
			y, m, d := now.UTC().Date()
			res = time.Date(y, m, d+1, 0, 0, 0, 0, time.UTC).Format(time.RFC3339)
		}
		wins = append(wins, contract.Window{Window: "jour", Utilization: u, ResetAt: res})
	}
	if len(wins) == 0 {
		return nil, errors.New("OpenCode Zen quota: no readable quota window")
	}
	return &contract.Quotas{
		Windows:     wins,
		Plan:        strings.TrimSpace(doc.Plan),
		Reliability: contract.Observed,
	}, nil
}

// OpenCodeZenKeyFile (pure) extracts `{file:<path>}` from OpenCode's
// `provider.opencode.options.apiKey` configuration.
func OpenCodeZenKeyFile(config string) string {
	doc := parseOpenCodeConfig(config)
	if doc == nil {
		return ""
	}
	p, ok := doc.Provider["opencode"]
	if !ok {
		return ""
	}
	m := reFileRef.FindStringSubmatch(strings.TrimSpace(p.Options.APIKey))
	if m == nil {
		return ""
	}
	return strings.TrimSpace(m[1])
}

// OpenCodeConfigHasZen (pure) reports whether OpenCode's config mentions the
// `opencode` provider or an `opencode/*` default model.
func OpenCodeConfigHasZen(config string) bool {
	doc := parseOpenCodeConfig(config)
	if doc == nil {
		return false
	}
	if _, ok := doc.Provider["opencode"]; ok {
		return true
	}
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(doc.Model)), "opencode/")
}

// OpenCodeCLIHasFreeModels (pure) reports whether `opencode models opencode`
// output lists at least one free OpenCode Zen model (either a `-free` / `:free`
// variant or the permanent free `big-pickle` model).
func OpenCodeCLIHasFreeModels(output string) bool {
	for _, raw := range strings.Split(output, "\n") {
		line := strings.ToLower(strings.TrimSpace(raw))
		if !strings.HasPrefix(line, "opencode/") || strings.ContainsAny(line, " \t{") {
			continue
		}
		id := strings.TrimPrefix(line, "opencode/")
		if id == "" {
			continue
		}
		if id == "big-pickle" || strings.HasSuffix(id, "-free") || strings.HasSuffix(id, ":free") {
			return true
		}
	}
	return false
}

// OpenCodeAuthHasZen (pure) reports whether OpenCode's auth.json contains an
// `"opencode"` provider entry.
func OpenCodeAuthHasZen(raw []byte) bool {
	var doc map[string]json.RawMessage
	if json.Unmarshal(raw, &doc) != nil {
		return false
	}
	entry, ok := doc["opencode"]
	return ok && len(strings.TrimSpace(string(entry))) > 0 && strings.TrimSpace(string(entry)) != "null"
}

// ParseOpenCodeZenAuth (pure) reads an optional token/key from OpenCode's
// auth.json `"opencode"` entry without returning secrets on malformed input.
func ParseOpenCodeZenAuth(raw []byte) string {
	var doc map[string]struct {
		Key    string `json:"key"`
		Access string `json:"access"`
		Token  string `json:"token"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return ""
	}
	e, ok := doc["opencode"]
	if !ok {
		return ""
	}
	for _, candidate := range []string{e.Key, e.Access, e.Token} {
		if k := cleanSecret(candidate, openCodeZenMaxKeyLen); k != "" {
			return k
		}
	}
	return ""
}

type openCodeConfigDoc struct {
	Model    string `json:"model"`
	Provider map[string]struct {
		Options struct {
			APIKey string `json:"apiKey"`
		} `json:"options"`
		Whitelist []string `json:"whitelist"`
	} `json:"provider"`
}

func parseOpenCodeConfig(config string) *openCodeConfigDoc {
	var lines []string
	for _, l := range strings.Split(config, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(l), "//") {
			lines = append(lines, l)
		}
	}
	var doc openCodeConfigDoc
	if json.Unmarshal([]byte(strings.Join(lines, "\n")), &doc) != nil {
		return nil
	}
	return &doc
}

func cleanSecret(s string, maxLen int) string {
	k := strings.TrimSpace(s)
	if k == "" || len(k) > maxLen || strings.ContainsAny(k, " \t\r\n") {
		return ""
	}
	return k
}

var (
	_ contract.Provider    = (*OpenCodeZen)(nil)
	_ contract.ReadsQuotas = (*OpenCodeZen)(nil)
)
