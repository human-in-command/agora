package providers

// Kilo Gateway free account detection and optional quota reading.
//
// Kilo Gateway is served through OpenCode under the "kilo" provider: the
// machine's OpenCode configuration declares `provider.kilo` (its gateway
// address and a key, usually a `{file:…}` reference), and `opencode models
// kilo` lists both paid models and `:free` variants of them. Only the free
// variants are ever offered to Agora (see the OpenCode tool's filter in
// `internal/tools/opencode`), and the account is declared as a free-tier
// subscription, never as ZDR.
//
// Detection checks, in order:
//  1. Explicit connector configuration (`comptes.kilo` in config.json).
//  2. A readable key: the configured env var or key file, the `{file:…}` of
//     `provider.kilo.options.apiKey` in OpenCode's config, or OpenCode's
//     auth file (`~/.local/share/opencode/auth.json` or
//     `$XDG_DATA_HOME/opencode/auth.json`) containing a `"kilo"` entry.
//  3. OpenCode's config (`~/.config/opencode/opencode.json` or `.jsonc`)
//     referencing `provider.kilo` or a `kilo/*` model.
//  4. Native CLI auto-detection when the `opencode` binary is installed and
//     `opencode models kilo` lists at least one free Kilo model.
//
// The raw key never leaves this file: the account identifier carried to
// Agora is a digest of it (or the stable `kilo:free` when no key is
// readable, like OpenCode Zen).
//
// Kilo Gateway does not expose a measured quota endpoint here: when an
// optional `quota_url` is configured, ReadQuotas polls it with separate 429
// and 502/503 backoff (the same pure parser and fetch as OpenCode Zen);
// otherwise ReadQuotasCondition reports that quota reading is unavailable
// and the account is declared cleanly as an unmeasured free account.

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
	kiloProvider    = "kilo"
	kiloCacheTTL    = 5 * time.Minute
	kiloCLICacheTTL = 5 * time.Minute
	kiloCLITimeout  = 15 * time.Second
	kiloMaxKeyLen   = 512
)

// Kilo detects and optionally reads quotas for Kilo Gateway free accounts.
type Kilo struct {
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

func newKilo(conf *pyjson.Object) *Kilo {
	return &Kilo{
		conf:          conf,
		home:          machine.PersonalFolder(),
		dataHome:      os.Getenv("XDG_DATA_HOME"),
		now:           time.Now,
		fetch:         fetchOpenCodeZenQuota,
		findBin:       machine.FindExecutable,
		listCLIModels: runKiloModels,
		cliCacheTTL:   kiloCLICacheTTL,
	}
}

func (*Kilo) Name() string              { return kiloProvider }
func (*Kilo) Label() string             { return "Kilo Gateway" }
func (*Kilo) WhyNot() map[string]string { return nil }

func (*Kilo) AllMeans() map[string]contract.Means {
	return map[string]contract.Means{
		"agora/account.quota.read": {
			Via:         "optional GET quota_url when configured for Kilo Gateway",
			Reliability: contract.Observed,
		},
	}
}

func (k *Kilo) clock() time.Time {
	if k.now != nil {
		return k.now()
	}
	return time.Now()
}

func (k *Kilo) disabled() bool {
	if k.conf == nil || !k.conf.Has("enabled") {
		return false
	}
	return !pyjson.Truthy(k.conf.Get("enabled"))
}

func (k *Kilo) quotaURL() string {
	if k.conf == nil {
		return ""
	}
	if v := k.conf.Get("quota_url"); pyjson.Truthy(v) {
		return strings.TrimSpace(pyjson.Str(v))
	}
	return ""
}

func (k *Kilo) label() string {
	if k.conf != nil {
		for _, key := range []string{"label", "libelle"} {
			if v := k.conf.Get(key); pyjson.Truthy(v) {
				if s := strings.TrimSpace(pyjson.Str(v)); s != "" {
					return contract.Truncate(s, 100)
				}
			}
		}
	}
	return "Kilo Gateway"
}

func (k *Kilo) tools() []string {
	if k.conf != nil {
		for _, key := range []string{"tools", "outils"} {
			if t := texts(k.conf.Get(key)); len(t) > 0 {
				return t
			}
		}
	}
	return []string{"opencode"}
}

// authPaths returns candidate locations of OpenCode's auth.json.
func (k *Kilo) authPaths() []string {
	var paths []string
	if k.conf != nil {
		for _, key := range []string{"auth_file", "identifiants"} {
			if v := k.conf.Get(key); pyjson.Truthy(v) {
				paths = append(paths, machine.Expand(pyjson.Str(v)))
			}
		}
	}
	if k.dataHome != "" {
		paths = append(paths, filepath.Join(k.dataHome, "opencode", "auth.json"))
	}
	if k.home != "" {
		paths = append(paths,
			filepath.Join(k.home, ".local", "share", "opencode", "auth.json"),
			filepath.Join(k.home, ".opencode", "auth.json"),
		)
	}
	return paths
}

// keyFile returns the path to a key file configured in connector config or
// OpenCode's config (`provider.kilo.options.apiKey: "{file:...}"`).
func (k *Kilo) keyFile() string {
	if k.conf != nil {
		for _, key := range []string{"key_file", "cle_fichier", "token_file"} {
			if v := k.conf.Get(key); pyjson.Truthy(v) {
				return machine.Expand(pyjson.Str(v))
			}
		}
	}
	if k.home == "" {
		return ""
	}
	for _, name := range []string{"opencode.json", "opencode.jsonc"} {
		b, err := os.ReadFile(filepath.Join(k.home, ".config", "opencode", name))
		if err != nil {
			continue
		}
		if p := KiloKeyFile(string(b)); p != "" {
			return machine.Expand(p)
		}
	}
	return ""
}

// readToken reads an optional Kilo API/OAuth token in memory without ever
// logging or storing it in Conf.
func (k *Kilo) readToken() string {
	if k.conf != nil {
		if v := k.conf.Get("env_var"); pyjson.Truthy(v) {
			if key := cleanSecret(os.Getenv(strings.TrimSpace(pyjson.Str(v))), kiloMaxKeyLen); key != "" {
				return key
			}
		}
	}
	if p := k.keyFile(); p != "" {
		if b, err := os.ReadFile(p); err == nil {
			if key := cleanSecret(string(b), kiloMaxKeyLen); key != "" {
				return key
			}
		}
	}
	for _, p := range k.authPaths() {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if key := ParseKiloAuth(b); key != "" {
			return key
		}
	}
	return ""
}

// configMentionsKilo reports whether ~/.config/opencode/opencode.json[c]
// configures the `kilo` provider or a `kilo/*` model.
func (k *Kilo) configMentionsKilo() bool {
	if k.home == "" {
		return false
	}
	for _, name := range []string{"opencode.json", "opencode.jsonc"} {
		b, err := os.ReadFile(filepath.Join(k.home, ".config", "opencode", name))
		if err != nil {
			continue
		}
		if OpenCodeConfigHasKilo(string(b)) {
			return true
		}
	}
	return false
}

// authMentionsKilo reports whether any candidate auth.json has a `"kilo"` entry.
func (k *Kilo) authMentionsKilo() bool {
	for _, p := range k.authPaths() {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if KiloAuthHas(b) {
			return true
		}
	}
	return false
}

// cliHasFreeModels probes `opencode models kilo` when the `opencode` binary
// is installed, caching the result for cliCacheTTL so inventory refreshes do
// not spawn a subprocess on every tick.
func (k *Kilo) cliHasFreeModels() bool {
	if k.findBin == nil || k.listCLIModels == nil {
		return false
	}
	ttl := k.cliCacheTTL
	if ttl <= 0 {
		ttl = kiloCLICacheTTL
	}
	now := k.clock()
	k.cliMu.Lock()
	if !k.cliCached.IsZero() && now.Sub(k.cliCached) < ttl {
		hasFree := k.cliHasFree
		k.cliMu.Unlock()
		return hasFree
	}
	k.cliMu.Unlock()

	hasFree := false
	if bin := k.findBin("opencode"); bin != "" {
		if out, err := k.listCLIModels(bin); err == nil {
			hasFree = KiloCLIHasFreeModels(out)
		}
	}

	k.cliMu.Lock()
	k.cliCached = now
	k.cliHasFree = hasFree
	k.cliMu.Unlock()
	return hasFree
}

func runKiloModels(bin string) (string, error) {
	cmd, end := machine.CommandWithTimeout(kiloCLITimeout, bin, "models", kiloProvider)
	defer end()
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// MachineAccounts detects a Kilo Gateway free account when explicitly
// configured, present in OpenCode's auth.json, referenced in OpenCode's
// configuration, or exposed as free models by an installed `opencode` CLI.
func (k *Kilo) MachineAccounts() ([]contract.LocalAccount, error) {
	if k.disabled() {
		return nil, nil
	}
	token := k.readToken()
	configured := k.conf != nil
	detected := configured || token != "" || k.authMentionsKilo() || k.configMentionsKilo() || k.cliHasFreeModels()
	if !detected {
		return nil, nil
	}

	key := k.accountKey(token)
	accConf := map[string]any{"key": key}
	if u := k.quotaURL(); u != "" {
		accConf["quota_url"] = u
	}
	return []contract.LocalAccount{{
		Provider:    kiloProvider,
		Label:       k.label(),
		Type:        "subscription",
		BillingTier: "free",
		Tools:       k.tools(),
		Conf:        accConf,
	}}, nil
}

func (k *Kilo) accountKey(token string) string {
	if k.conf != nil {
		for _, key := range []string{"account_key", "key"} {
			if v := k.conf.Get(key); pyjson.Truthy(v) {
				s := strings.TrimSpace(pyjson.Str(v))
				if s != "" {
					if !strings.Contains(s, ":") {
						return kiloProvider + ":" + s
					}
					return s
				}
			}
		}
	}
	if token != "" {
		sum := sha256.Sum256([]byte(token))
		return "kilo:key:" + hex.EncodeToString(sum[:8])
	}
	return "kilo:free"
}

// Identifier returns the stable account key (`kilo:key:<digest>` or
// `kilo:free`), never a raw token.
func (*Kilo) Identifier(c contract.LocalAccount) string {
	s, _ := c.Conf["key"].(string)
	return s
}

// ReadQuotasCondition reports why quota reading is skipped when no optional
// quota_url is configured.
func (k *Kilo) ReadQuotasCondition(c contract.LocalAccount) string {
	if confString(c, "quota_url", k.quotaURL()) == "" {
		return "Kilo Gateway does not expose a quota endpoint (optional quota_url not configured)"
	}
	return ""
}

// ReadQuotasConditionCode returns the structured code when
// ReadQuotasCondition refuses.
func (k *Kilo) ReadQuotasConditionCode(c contract.LocalAccount) apiv3.QuotaReadCode {
	if k.ReadQuotasCondition(c) != "" {
		return apiv3.QuotaReadNoEndpoint
	}
	return ""
}

// ReadQuotas reads optional Kilo quota information when `quota_url` is
// configured, keeping 502/503 short backoff separate from 429 quota pauses.
func (k *Kilo) ReadQuotas(c contract.LocalAccount) (*contract.Quotas, error) {
	endpoint := confString(c, "quota_url", k.quotaURL())
	if endpoint == "" {
		return nil, &contract.Failure{Reason: "Kilo Gateway quota_url not configured", Code: apiv3.QuotaReadNoEndpoint}
	}
	now := k.clock()
	if k.backoff.Waiting(now) > 0 {
		return nil, &contract.Failure{Reason: Reason429, Code: apiv3.QuotaReadRateLimited}
	}
	if k.transient.Waiting(now) > 0 {
		return nil, &contract.Failure{Reason: Reason503, Code: apiv3.QuotaReadReadFailed}
	}

	k.mu.Lock()
	if !k.cached.IsZero() && now.Sub(k.cached) < kiloCacheTTL && k.err == nil && k.quota != nil {
		q := k.quota
		k.mu.Unlock()
		return q, nil
	}
	k.mu.Unlock()

	token := k.readToken()
	status, body, headers, err := k.fetch(endpoint, token)
	token = ""
	if err != nil {
		return nil, &contract.Failure{Reason: "Kilo Gateway quota unreachable", Code: apiv3.QuotaReadReadFailed}
	}
	retryAfter := ReadRetryAfter(headers.Get("Retry-After"), now)
	switch {
	case status == http.StatusTooManyRequests:
		k.backoff.Failure429(now, retryAfter)
		return nil, &contract.Failure{Reason: Reason429, RetryAfter: retryAfter, Code: apiv3.QuotaReadRateLimited}
	case IsTransientHTTPStatus(status):
		k.transient.FailureTransient(now, status, retryAfter)
		reason := Reason503
		if status == http.StatusBadGateway {
			reason = Reason502
		}
		return nil, &contract.Failure{Reason: reason, RetryAfter: retryAfter, Code: apiv3.QuotaReadReadFailed}
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return nil, &contract.Failure{Reason: fmt.Sprintf("credentials refused (%d): token expired or revoked", status), Code: apiv3.QuotaReadAuthFailed}
	case status >= 400:
		return nil, &contract.Failure{Reason: fmt.Sprintf("Kilo Gateway quota: HTTP %d", status), Code: apiv3.QuotaReadReadFailed}
	}

	k.backoff.Success()
	k.transient.Success()

	q, err := OpenCodeZenQuotas(body, now)
	if err != nil {
		reason := strings.Replace(err.Error(), "OpenCode Zen quota", "Kilo Gateway quota", 1)
		return nil, &contract.Failure{Reason: reason, Code: apiv3.QuotaReadReadFailed}
	}
	k.mu.Lock()
	k.cached = now
	k.quota = q
	k.err = nil
	k.mu.Unlock()
	return q, nil
}

// KiloKeyFile (pure) extracts `{file:<path>}` from OpenCode's
// `provider.kilo.options.apiKey` configuration.
func KiloKeyFile(config string) string {
	doc := parseOpenCodeConfig(config)
	if doc == nil {
		return ""
	}
	p, ok := doc.Provider["kilo"]
	if !ok {
		return ""
	}
	m := reFileRef.FindStringSubmatch(strings.TrimSpace(p.Options.APIKey))
	if m == nil {
		return ""
	}
	return strings.TrimSpace(m[1])
}

// OpenCodeConfigHasKilo (pure) reports whether OpenCode's config mentions
// the `kilo` provider or a `kilo/*` default model.
func OpenCodeConfigHasKilo(config string) bool {
	doc := parseOpenCodeConfig(config)
	if doc == nil {
		return false
	}
	if _, ok := doc.Provider["kilo"]; ok {
		return true
	}
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(doc.Model)), "kilo/")
}

// KiloCLIHasFreeModels (pure) reports whether `opencode models kilo` output
// lists at least one free Kilo model: a `:free` variant, or the free
// auto-router (`kilo/kilo-auto/free`).
func KiloCLIHasFreeModels(output string) bool {
	for _, raw := range strings.Split(output, "\n") {
		line := strings.ToLower(strings.TrimSpace(raw))
		if !strings.HasPrefix(line, "kilo/") || strings.ContainsAny(line, " \t{") {
			continue
		}
		id := strings.TrimPrefix(line, "kilo/")
		if id == "" {
			continue
		}
		if id == "kilo-auto/free" || strings.HasSuffix(id, ":free") {
			return true
		}
	}
	return false
}

// KiloAuthHas (pure) reports whether OpenCode's auth.json contains a
// `"kilo"` provider entry.
func KiloAuthHas(raw []byte) bool {
	var doc map[string]json.RawMessage
	if json.Unmarshal(raw, &doc) != nil {
		return false
	}
	entry, ok := doc["kilo"]
	return ok && len(strings.TrimSpace(string(entry))) > 0 && strings.TrimSpace(string(entry)) != "null"
}

// ParseKiloAuth (pure) reads an optional token/key from OpenCode's
// auth.json `"kilo"` entry without returning secrets on malformed input.
func ParseKiloAuth(raw []byte) string {
	var doc map[string]struct {
		Key    string `json:"key"`
		Access string `json:"access"`
		Token  string `json:"token"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return ""
	}
	e, ok := doc["kilo"]
	if !ok {
		return ""
	}
	for _, candidate := range []string{e.Key, e.Access, e.Token} {
		if key := cleanSecret(candidate, kiloMaxKeyLen); key != "" {
			return key
		}
	}
	return ""
}

var (
	_ contract.Provider    = (*Kilo)(nil)
	_ contract.ReadsQuotas = (*Kilo)(nil)
)
