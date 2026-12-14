package providers

// Requesty free account detection and optional quota reading.
//
// Served through OpenCode under the "requesty" provider: the machine's
// config declares `provider.requesty` (router address, a `{file:…}` key
// usually, and a `whitelist` of zero-cost models). Only whitelisted models
// are ever offered (see the OpenCode tool's guard), at zero announced cost,
// and the account is a free-tier subscription, never ZDR. At a zero balance
// the gateway refuses excess concurrency ("limit of concurrent requests"):
// at inference time that is a wait the server turns into retry_at, not a
// failure.
//
// Detection, in order: explicit connector config (`comptes.requesty`); a
// readable key (env var, key file, the `{file:…}` of
// `provider.requesty.options.apiKey`, or auth.json's `"requesty"` entry);
// OpenCode's config referencing `provider.requesty` or a `requesty/*`
// model; or `opencode models requesty` listing a whitelisted model. The
// raw key never leaves this file: the identifier is its digest (or the
// stable `requesty:free`, like Kilo Gateway).
//
// No measured quota endpoint is assumed: an optional `quota_url` is polled
// with separate 429 and 502/503 backoff (OpenCode Zen's parser and fetch);
// without it the account is an unmeasured free account.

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
	requestyProvider    = "requesty"
	requestyCacheTTL    = 5 * time.Minute
	requestyCLICacheTTL = 5 * time.Minute
	requestyCLITimeout  = 15 * time.Second
	requestyMaxKeyLen   = 512
)

// requestyDefaultWhitelist is the zero-cost whitelist this connector
// version recognizes, mirroring `provider.requesty.whitelist` in the
// machine's OpenCode configuration. The machine's own list, when readable,
// replaces it for CLI detection; the OpenCode tool's guard holds the same
// shipped list at spawn and in the catalog.
var requestyDefaultWhitelist = []string{
	"google/gemma-4-31b-it",
	"nvidia/nemotron-3-ultra-550b-a55b",
	"nvidia/nemotron-3.5-lightning-30b-a3b",
	"nvidia/nemotron-3-nano-omni-30b-a3b-reasoning",
}

// Requesty detects and optionally reads quotas for Requesty free accounts.
type Requesty struct {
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

func newRequesty(conf *pyjson.Object) *Requesty {
	return &Requesty{
		conf:          conf,
		home:          machine.PersonalFolder(),
		dataHome:      os.Getenv("XDG_DATA_HOME"),
		now:           time.Now,
		fetch:         fetchOpenCodeZenQuota,
		findBin:       machine.FindExecutable,
		listCLIModels: runRequestyModels,
		cliCacheTTL:   requestyCLICacheTTL,
	}
}

func (*Requesty) Name() string              { return requestyProvider }
func (*Requesty) Label() string             { return "Requesty" }
func (*Requesty) WhyNot() map[string]string { return nil }

func (*Requesty) AllMeans() map[string]contract.Means {
	return map[string]contract.Means{
		"agora/account.quota.read": {
			Via:         "optional GET quota_url when configured for Requesty",
			Reliability: contract.Observed,
		},
	}
}

func (r *Requesty) clock() time.Time {
	if r.now != nil {
		return r.now()
	}
	return time.Now()
}

func (r *Requesty) disabled() bool {
	if r.conf == nil || !r.conf.Has("enabled") {
		return false
	}
	return !pyjson.Truthy(r.conf.Get("enabled"))
}

func (r *Requesty) quotaURL() string {
	if r.conf == nil {
		return ""
	}
	if v := r.conf.Get("quota_url"); pyjson.Truthy(v) {
		return strings.TrimSpace(pyjson.Str(v))
	}
	return ""
}

func (r *Requesty) label() string {
	if r.conf != nil {
		for _, key := range []string{"label", "libelle"} {
			if v := r.conf.Get(key); pyjson.Truthy(v) {
				if s := strings.TrimSpace(pyjson.Str(v)); s != "" {
					return contract.Truncate(s, 100)
				}
			}
		}
	}
	return "Requesty"
}

func (r *Requesty) tools() []string {
	if r.conf != nil {
		for _, key := range []string{"tools", "outils"} {
			if t := texts(r.conf.Get(key)); len(t) > 0 {
				return t
			}
		}
	}
	return []string{"opencode"}
}

// authPaths returns candidate locations of OpenCode's auth.json.
func (r *Requesty) authPaths() []string {
	var paths []string
	if r.conf != nil {
		for _, key := range []string{"auth_file", "identifiants"} {
			if v := r.conf.Get(key); pyjson.Truthy(v) {
				paths = append(paths, machine.Expand(pyjson.Str(v)))
			}
		}
	}
	if r.dataHome != "" {
		paths = append(paths, filepath.Join(r.dataHome, "opencode", "auth.json"))
	}
	if r.home != "" {
		paths = append(paths,
			filepath.Join(r.home, ".local", "share", "opencode", "auth.json"),
			filepath.Join(r.home, ".opencode", "auth.json"),
		)
	}
	return paths
}

// keyFile returns the path to a key file configured in connector config or
// OpenCode's config (`provider.requesty.options.apiKey: "{file:...}"`).
func (r *Requesty) keyFile() string {
	if r.conf != nil {
		for _, key := range []string{"key_file", "cle_fichier", "token_file"} {
			if v := r.conf.Get(key); pyjson.Truthy(v) {
				return machine.Expand(pyjson.Str(v))
			}
		}
	}
	if r.home == "" {
		return ""
	}
	for _, name := range []string{"opencode.json", "opencode.jsonc"} {
		b, err := os.ReadFile(filepath.Join(r.home, ".config", "opencode", name))
		if err != nil {
			continue
		}
		if p := RequestyKeyFile(string(b)); p != "" {
			return machine.Expand(p)
		}
	}
	return ""
}

// readToken reads an optional Requesty API/OAuth token in memory without
// ever logging or storing it in Conf.
func (r *Requesty) readToken() string {
	if r.conf != nil {
		if v := r.conf.Get("env_var"); pyjson.Truthy(v) {
			if key := cleanSecret(os.Getenv(strings.TrimSpace(pyjson.Str(v))), requestyMaxKeyLen); key != "" {
				return key
			}
		}
	}
	if p := r.keyFile(); p != "" {
		if b, err := os.ReadFile(p); err == nil {
			if key := cleanSecret(string(b), requestyMaxKeyLen); key != "" {
				return key
			}
		}
	}
	for _, p := range r.authPaths() {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if key := ParseRequestyAuth(b); key != "" {
			return key
		}
	}
	return ""
}

// whitelist returns the machine's declared zero-cost whitelist
// (`provider.requesty.whitelist` in OpenCode's config), or the shipped
// default list when none is readable.
func (r *Requesty) whitelist() []string {
	if r.home != "" {
		for _, name := range []string{"opencode.json", "opencode.jsonc"} {
			b, err := os.ReadFile(filepath.Join(r.home, ".config", "opencode", name))
			if err != nil {
				continue
			}
			if wl := RequestyWhitelist(string(b)); len(wl) > 0 {
				return wl
			}
		}
	}
	if r.conf != nil {
		if wl := NormalizeRequestyWhitelist(texts(r.conf.Get("whitelist"))); len(wl) > 0 {
			return wl
		}
	}
	return requestyDefaultWhitelist
}

// configMentionsRequesty reports whether ~/.config/opencode/opencode.json[c]
// configures the `requesty` provider or a `requesty/*` model.
func (r *Requesty) configMentionsRequesty() bool {
	if r.home == "" {
		return false
	}
	for _, name := range []string{"opencode.json", "opencode.jsonc"} {
		b, err := os.ReadFile(filepath.Join(r.home, ".config", "opencode", name))
		if err != nil {
			continue
		}
		if OpenCodeConfigHasRequesty(string(b)) {
			return true
		}
	}
	return false
}

// authMentionsRequesty reports whether any candidate auth.json has a
// `"requesty"` entry.
func (r *Requesty) authMentionsRequesty() bool {
	for _, p := range r.authPaths() {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if RequestyAuthHas(b) {
			return true
		}
	}
	return false
}

// cliHasWhitelistedModels probes `opencode models requesty` (cached for
// cliCacheTTL so inventory refreshes do not spawn a subprocess per tick).
func (r *Requesty) cliHasWhitelistedModels() bool {
	if r.findBin == nil || r.listCLIModels == nil {
		return false
	}
	ttl := r.cliCacheTTL
	if ttl <= 0 {
		ttl = requestyCLICacheTTL
	}
	now := r.clock()
	r.cliMu.Lock()
	if !r.cliCached.IsZero() && now.Sub(r.cliCached) < ttl {
		hasFree := r.cliHasFree
		r.cliMu.Unlock()
		return hasFree
	}
	r.cliMu.Unlock()

	hasFree := false
	if bin := r.findBin("opencode"); bin != "" {
		if out, err := r.listCLIModels(bin); err == nil {
			hasFree = RequestyCLIHasWhitelistedModels(out, r.whitelist())
		}
	}

	r.cliMu.Lock()
	r.cliCached = now
	r.cliHasFree = hasFree
	r.cliMu.Unlock()
	return hasFree
}

func runRequestyModels(bin string) (string, error) {
	cmd, end := machine.CommandWithTimeout(requestyCLITimeout, bin, "models", requestyProvider)
	defer end()
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// MachineAccounts detects a Requesty free account when explicitly
// configured, present in OpenCode's auth.json, referenced in OpenCode's
// configuration, or exposed as whitelisted models by an installed
// `opencode` CLI.
func (r *Requesty) MachineAccounts() ([]contract.LocalAccount, error) {
	if r.disabled() {
		return nil, nil
	}
	token := r.readToken()
	configured := r.conf != nil
	detected := configured || token != "" || r.authMentionsRequesty() || r.configMentionsRequesty() || r.cliHasWhitelistedModels()
	if !detected {
		return nil, nil
	}

	key := r.accountKey(token)
	accConf := map[string]any{"key": key}
	if u := r.quotaURL(); u != "" {
		accConf["quota_url"] = u
	}
	return []contract.LocalAccount{{
		Provider:    requestyProvider,
		Label:       r.label(),
		Type:        "subscription",
		BillingTier: "free",
		Tools:       r.tools(),
		Conf:        accConf,
	}}, nil
}

func (r *Requesty) accountKey(token string) string {
	if r.conf != nil {
		for _, key := range []string{"account_key", "key"} {
			if v := r.conf.Get(key); pyjson.Truthy(v) {
				s := strings.TrimSpace(pyjson.Str(v))
				if s != "" {
					if !strings.Contains(s, ":") {
						return requestyProvider + ":" + s
					}
					return s
				}
			}
		}
	}
	if token != "" {
		sum := sha256.Sum256([]byte(token))
		return "requesty:key:" + hex.EncodeToString(sum[:8])
	}
	return "requesty:free"
}

// Identifier returns the stable account key (`requesty:key:<digest>` or
// `requesty:free`), never a raw token.
func (*Requesty) Identifier(c contract.LocalAccount) string {
	s, _ := c.Conf["key"].(string)
	return s
}

// ReadQuotasCondition reports why quota reading is skipped when no optional
// quota_url is configured.
func (r *Requesty) ReadQuotasCondition(c contract.LocalAccount) string {
	if confString(c, "quota_url", r.quotaURL()) == "" {
		return "Requesty does not expose a quota endpoint (optional quota_url not configured)"
	}
	return ""
}

// ReadQuotasConditionCode: the structured code when ReadQuotasCondition refuses.
func (r *Requesty) ReadQuotasConditionCode(c contract.LocalAccount) apiv3.QuotaReadCode {
	if r.ReadQuotasCondition(c) != "" {
		return apiv3.QuotaReadNoEndpoint
	}
	return ""
}

// ReadQuotas reads optional Requesty quota information when `quota_url` is
// configured, keeping 502/503 short backoff separate from 429 quota pauses.
func (r *Requesty) ReadQuotas(c contract.LocalAccount) (*contract.Quotas, error) {
	endpoint := confString(c, "quota_url", r.quotaURL())
	if endpoint == "" {
		return nil, &contract.Failure{Reason: "Requesty quota_url not configured", Code: apiv3.QuotaReadNoEndpoint}
	}
	now := r.clock()
	if r.backoff.Waiting(now) > 0 {
		return nil, &contract.Failure{Reason: Reason429, Code: apiv3.QuotaReadRateLimited}
	}
	if r.transient.Waiting(now) > 0 {
		return nil, &contract.Failure{Reason: Reason503, Code: apiv3.QuotaReadReadFailed}
	}

	r.mu.Lock()
	if !r.cached.IsZero() && now.Sub(r.cached) < requestyCacheTTL && r.err == nil && r.quota != nil {
		q := r.quota
		r.mu.Unlock()
		return q, nil
	}
	r.mu.Unlock()

	token := r.readToken()
	status, body, headers, err := r.fetch(endpoint, token)
	token = ""
	if err != nil {
		return nil, &contract.Failure{Reason: "Requesty quota unreachable", Code: apiv3.QuotaReadReadFailed}
	}
	retryAfter := ReadRetryAfter(headers.Get("Retry-After"), now)
	switch {
	case status == http.StatusTooManyRequests:
		r.backoff.Failure429(now, retryAfter)
		return nil, &contract.Failure{Reason: Reason429, RetryAfter: retryAfter, Code: apiv3.QuotaReadRateLimited}
	case IsTransientHTTPStatus(status):
		r.transient.FailureTransient(now, status, retryAfter)
		reason := Reason503
		if status == http.StatusBadGateway {
			reason = Reason502
		}
		return nil, &contract.Failure{Reason: reason, RetryAfter: retryAfter, Code: apiv3.QuotaReadReadFailed}
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return nil, &contract.Failure{Reason: fmt.Sprintf("credentials refused (%d): token expired or revoked", status), Code: apiv3.QuotaReadAuthFailed}
	case status >= 400:
		return nil, &contract.Failure{Reason: fmt.Sprintf("Requesty quota: HTTP %d", status), Code: apiv3.QuotaReadReadFailed}
	}

	r.backoff.Success()
	r.transient.Success()

	q, err := OpenCodeZenQuotas(body, now)
	if err != nil {
		reason := strings.Replace(err.Error(), "OpenCode Zen quota", "Requesty quota", 1)
		return nil, &contract.Failure{Reason: reason, Code: apiv3.QuotaReadReadFailed}
	}
	r.mu.Lock()
	r.cached = now
	r.quota = q
	r.err = nil
	r.mu.Unlock()
	return q, nil
}

// RequestyKeyFile (pure) extracts `{file:<path>}` from OpenCode's
// `provider.requesty.options.apiKey` configuration.
func RequestyKeyFile(config string) string {
	doc := parseOpenCodeConfig(config)
	if doc == nil {
		return ""
	}
	p, ok := doc.Provider["requesty"]
	if !ok {
		return ""
	}
	m := reFileRef.FindStringSubmatch(strings.TrimSpace(p.Options.APIKey))
	if m == nil {
		return ""
	}
	return strings.TrimSpace(m[1])
}

// OpenCodeConfigHasRequesty (pure) reports whether OpenCode's config
// mentions the `requesty` provider or a `requesty/*` default model.
func OpenCodeConfigHasRequesty(config string) bool {
	doc := parseOpenCodeConfig(config)
	if doc == nil {
		return false
	}
	if _, ok := doc.Provider["requesty"]; ok {
		return true
	}
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(doc.Model)), "requesty/")
}

// NormalizeRequestyWhitelist (pure): trimmed, lowercased, without a
// leading `requesty/`; blanks and entries with whitespace or braces
// dropped, duplicates removed in first-seen order.
func NormalizeRequestyWhitelist(entries []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, e := range entries {
		s := strings.ToLower(strings.TrimSpace(e))
		s = strings.TrimPrefix(s, requestyProvider+"/")
		if s == "" || strings.ContainsAny(s, " \t\r\n{}") || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// RequestyWhitelist (pure) reads `provider.requesty.whitelist` from
// OpenCode's config, normalized; empty when none is declared.
func RequestyWhitelist(config string) []string {
	doc := parseOpenCodeConfig(config)
	if doc == nil {
		return nil
	}
	p, ok := doc.Provider["requesty"]
	if !ok {
		return nil
	}
	return NormalizeRequestyWhitelist(p.Whitelist)
}

// RequestyCLIHasWhitelistedModels (pure) reports whether
// `opencode models requesty` output lists at least one whitelisted model.
// An empty whitelist falls back to the shipped default list.
func RequestyCLIHasWhitelistedModels(output string, whitelist []string) bool {
	wl := NormalizeRequestyWhitelist(whitelist)
	if len(wl) == 0 {
		wl = requestyDefaultWhitelist
	}
	allowed := make(map[string]bool, len(wl))
	for _, id := range wl {
		allowed[id] = true
	}
	for _, raw := range strings.Split(output, "\n") {
		line := strings.ToLower(strings.TrimSpace(raw))
		if !strings.HasPrefix(line, requestyProvider+"/") || strings.ContainsAny(line, " \t{") {
			continue
		}
		if allowed[strings.TrimPrefix(line, requestyProvider+"/")] {
			return true
		}
	}
	return false
}

// RequestyAuthHas (pure) reports whether OpenCode's auth.json contains a
// `"requesty"` provider entry.
func RequestyAuthHas(raw []byte) bool {
	var doc map[string]json.RawMessage
	if json.Unmarshal(raw, &doc) != nil {
		return false
	}
	entry, ok := doc["requesty"]
	return ok && len(strings.TrimSpace(string(entry))) > 0 && strings.TrimSpace(string(entry)) != "null"
}

// ParseRequestyAuth (pure) reads an optional token/key from auth.json's
// `"requesty"` entry; malformed input yields none, never a secret.
func ParseRequestyAuth(raw []byte) string {
	var doc map[string]struct {
		Key    string `json:"key"`
		Access string `json:"access"`
		Token  string `json:"token"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return ""
	}
	e, ok := doc["requesty"]
	if !ok {
		return ""
	}
	for _, candidate := range []string{e.Key, e.Access, e.Token} {
		if key := cleanSecret(candidate, requestyMaxKeyLen); key != "" {
			return key
		}
	}
	return ""
}

var (
	_ contract.Provider    = (*Requesty)(nil)
	_ contract.ReadsQuotas = (*Requesty)(nil)
)
