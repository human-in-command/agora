// Package providers carries the provider adapters (formerly
// `agora_fournisseurs.py`, ported as is): Anthropic, Z.ai.
//
// An account is GLOBAL: it is identified by a STABLE identifier of the
// provider (`Identifier`), never by a token or a fingerprint of a token.
// The login credentials are read at EACH quota reading, in memory, and do
// not leave the method that calls the provider: never logged, returned or
// sent to Agora. An error is said in few words (never the body of a
// response).
package providers

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"agora/connector/internal/api"
	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/tools/claude"
	"agora/connector/internal/zcodevault"
	"agora/shared/apiv3"
)

// Constants taken from the Python. The ~/.claude path lives with its tool
// (claude.Credentials, claude.ConfigJSON); that of ZCode (~/.zcode)
// likewise, but resolved by the connector rather than imported here
// (contract.CredentialsPath — `Zai.zcodeCredentials`).
const (
	HTTPTimeout    = 15 * time.Second
	Agent          = "agora-connecteur/1"
	AnthropicUsage = "https://api.anthropic.com/api/oauth/usage"
	// ZaiQuota: the limits of the GLM Coding Plan (5 h window, week), GET
	// with the plan's API key (read here, glm-agents is retired).
	ZaiQuota = "https://api.z.ai/api/monitor/usage/quota/limit"
)

var (
	reUUID    = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	reZaiKey  = regexp.MustCompile(`^account-provider:coding-plan:account:zai-individual-coding-plan:account:([^:]+):api-key$`)
	reIDCompt = regexp.MustCompile(`^[A-Za-z0-9._-]{1,80}$`)
)

// All: the registered providers, in the order of the Python; `conf`: the
// `comptes` section of the machine's configuration. `zcodeCredentials`:
// contract.CredentialsPath of the ZCode tool, resolved by the caller (this
// avoids importing the ZCode adapter, and its whole SQLite dependency, for
// this single constant); "" if the tool is not registered.
func All(conf *pyjson.Object, zcodeCredentials string) []contract.Provider {
	return []contract.Provider{
		&Anthropic{conf: section(conf, "anthropic")},
		&Zai{conf: section(conf, "zai"), zcodeCredentials: zcodeCredentials},
		newCursor(section(conf, "cursor")),
		newGoogle(section(conf, "google")),
		newOpenCodeZen(section(conf, "opencode")),
		newOpenRouter(section(conf, "openrouter")),
		newKilo(section(conf, "kilo")),
		newRequesty(section(conf, "requesty")),
		newLocalOpenAI(conf.Get("local")),
		newMistral(section(conf, "mistral")),
		newXAI(section(conf, "xai")),
		newOpenAI(section(conf, "openai")),
	}
}

// section follows `conf_fournisseur`: the account's section if it is an
// object, otherwise nil (detection).
func section(conf *pyjson.Object, name string) *pyjson.Object {
	return pyjson.Obj(conf.Get(name))
}

// complete follows `_section`: the defaults, completed by the section.
func complete(conf *pyjson.Object, fallbacks *pyjson.Object) *pyjson.Object {
	out := pyjson.New()
	for _, k := range fallbacks.Keys() {
		out.Set(k, fallbacks.Get(k))
	}
	for _, k := range conf.Keys() {
		out.Set(k, conf.Get(k))
	}
	return out
}

func texts(v any) []string {
	var out []string
	for _, x := range pyjson.List(v) {
		out = append(out, pyjson.Str(x))
	}
	return out
}

// ZaiAccountID follows `id_compte_zai`: the key NAMES of ZCode's credentials
// → the id of the Z.ai account, if there is exactly one.
func ZaiAccountID(names []string) string {
	ids := map[string]bool{}
	for _, k := range names {
		m := reZaiKey.FindStringSubmatch(k)
		if m == nil {
			continue
		}
		i, err := url.PathUnescape(m[1])
		if err != nil {
			i = m[1]
		}
		if reIDCompt.MatchString(i) {
			ids[strings.ToLower(i)] = true
		}
	}
	if len(ids) != 1 {
		return ""
	}
	for i := range ids {
		return i
	}
	return ""
}

// ZaiOAuthAccountID follows the OAuth complement: the entry names of an OAuth
// vault → the providerId carried by the account identity
// (`account-provider:<pid>:identity`, written at ZCode 0.17.0 sign-in) —
// "zai-individual-coding-plan" if there is exactly one. The `account:`
// prefix of the pid, if any, is dropped (the identifier carries no `:`).
func ZaiOAuthAccountID(names []string) string {
	const prefix, suffix = "account-provider:", ":identity"
	ids := map[string]bool{}
	for _, k := range names {
		if !strings.HasPrefix(k, prefix) || !strings.HasSuffix(k, suffix) {
			continue
		}
		pid := k[len(prefix) : len(k)-len(suffix)]
		if i := strings.IndexByte(pid, ':'); i >= 0 {
			pid = pid[i+1:]
		}
		if reIDCompt.MatchString(pid) {
			ids[pid] = true
		}
	}
	if len(ids) != 1 {
		return ""
	}
	for i := range ids {
		return i
	}
	return ""
}

// getJSON follows `_get_json`, through api.Request (a single point of HTTP
// execution for the machine). Measured deviation: the Python distinction
// ValueError / URLError / TimeoutError / OSError loses its last case
// (OSError, a body read that fails after a 200 response was received — never
// seen, not tested): api.Request classifies it like a network failure
// (URLError/TimeoutError), with a reason still free of secrets.
func getJSON(address string, headers map[string]string) (any, error) {
	statut, raw, respHeaders, err := api.RequestHeaders("GET", address, nil, headers, HTTPTimeout, nil)
	if err != nil {
		if errors.Is(err, api.ErrUnreadableAddress) {
			return nil, &contract.Failure{Reason: "provider unreachable (ValueError)", Code: apiv3.QuotaReadReadFailed}
		}
		name := "URLError"
		if errors.Is(err, api.ErrTimeout) {
			name = "TimeoutError"
		}
		return nil, &contract.Failure{Reason: "provider unreachable (" + name + ")", Code: apiv3.QuotaReadReadFailed}
	}
	switch {
	case statut == 401:
		return nil, &contract.Failure{Reason: "credentials refused (401): token expired or revoked", Code: apiv3.QuotaReadAuthFailed}
	case statut == 403:
		return nil, &contract.Failure{Reason: fmt.Sprintf("provider: HTTP %d", statut), Code: apiv3.QuotaReadAuthFailed}
	case statut == 402:
		return nil, &contract.Failure{Reason: "provider: balance exhausted (402)", Code: apiv3.QuotaReadReadFailed}
	case statut == 429:
		return nil, &contract.Failure{Reason: Reason429, RetryAfter: ReadRetryAfter(respHeaders.Get("Retry-After"), time.Now()), Code: apiv3.QuotaReadRateLimited}
	case statut == 502:
		return nil, &contract.Failure{Reason: Reason502, RetryAfter: ReadRetryAfter(respHeaders.Get("Retry-After"), time.Now()), Code: apiv3.QuotaReadReadFailed}
	case statut == 503:
		return nil, &contract.Failure{Reason: Reason503, RetryAfter: ReadRetryAfter(respHeaders.Get("Retry-After"), time.Now()), Code: apiv3.QuotaReadReadFailed}
	case statut >= 400:
		return nil, &contract.Failure{Reason: fmt.Sprintf("provider: HTTP %d", statut), Code: apiv3.QuotaReadReadFailed}
	}
	v, err := pyjson.Load([]byte(strings.ToValidUTF8(string(raw), "�")))
	if err != nil {
		return nil, &contract.Failure{Reason: "unreadable response from provider", Code: apiv3.QuotaReadReadFailed}
	}
	return v, nil
}

// pct follows `_pct`: a number (not a boolean) ≥ 0.
func pct(v any) (float64, bool) {
	if _, ok := v.(bool); ok {
		return 0, false
	}
	f, ok := pyjson.Number(v)
	return f, ok && f >= 0
}

func reset(v any) string {
	if pyjson.Truthy(v) {
		return pyjson.Str(v)
	}
	return ""
}

var reQuotaScope = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,39}$`)

func normalizeScope(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, " ", "-")
	if !reQuotaScope.MatchString(s) {
		return ""
	}
	return s
}

func anthropicLimitWindow(l *pyjson.Object) (string, bool) {
	group, _ := l.Get("group").(string)
	kind, _ := l.Get("kind").(string)
	switch {
	case group == "weekly" || strings.HasPrefix(kind, "weekly"):
		return "semaine", true
	case group == "five_hour" || strings.HasPrefix(kind, "five_hour"):
		return "5h", true
	default:
		return "", false
	}
}

func anthropicLimitScope(l *pyjson.Object) (string, bool) {
	rawScope := l.Get("scope")
	if rawScope == nil {
		return "", true
	}
	sc := pyjson.Obj(rawScope)
	if sc == nil {
		return "", false
	}
	model := pyjson.Obj(sc.Get("model"))
	if model == nil {
		return "", false
	}
	for _, field := range []string{"display_name", "id"} {
		if name, ok := model.Get(field).(string); ok {
			if norm := normalizeScope(name); norm != "" {
				return norm, true
			}
		}
	}
	return "", false
}

// AnthropicWindows parses account-wide and model-scoped limits from
// `/api/oauth/usage`. Prefers the structured `limits` array (which exposes
// model-scoped limits such as Fable) and falls back to the legacy top-level
// keys (`seven_day`, `seven_day_opus`, `seven_day_sonnet`) when `limits` is
// absent.
func AnthropicWindows(body any) []contract.Window {
	var out []contract.Window
	seen := map[[2]string]bool{}
	add := func(scope, window string, util float64, resetAt string) {
		key := [2]string{scope, window}
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, contract.Window{
			Scope: scope, Window: window, Utilization: util, ResetAt: resetAt,
		})
	}
	c := pyjson.Obj(body)
	if f := pyjson.Obj(c.Get("five_hour")); f != nil {
		if p, ok := pct(f.Get("utilization")); ok {
			add("", "5h", p, reset(f.Get("resets_at")))
		}
	}
	fromLimits := false
	for _, x := range pyjson.List(c.Get("limits")) {
		l := pyjson.Obj(x)
		if l == nil {
			continue
		}
		win, okWin := anthropicLimitWindow(l)
		p, okPct := pct(l.Get("percent"))
		sc, okScope := anthropicLimitScope(l)
		if !okWin || !okPct || !okScope {
			continue
		}
		add(sc, win, p, reset(l.Get("resets_at")))
		fromLimits = true
	}
	if !fromLimits {
		for _, spec := range [][3]string{
			{"seven_day", "", "semaine"},
			{"seven_day_opus", "opus", "semaine"},
			{"seven_day_sonnet", "sonnet", "semaine"},
		} {
			f := pyjson.Obj(c.Get(spec[0]))
			if p, ok := pct(f.Get("utilization")); ok && f != nil {
				add(spec[1], spec[2], p, reset(f.Get("resets_at")))
			}
		}
	}
	return out
}

// ZaiWindows follows `fenetres_zai`: (windows, reliability lowered to
// "assumed" if the source is not the API). `glm-agents quota` no longer
// returns a local estimate: silent API, no window, and Agora keeps the last
// real measurement with its time.
func ZaiWindows(snap any) ([]contract.Window, string) {
	s := pyjson.Obj(snap)
	if s == nil {
		return nil, ""
	}
	limits := pyjson.Obj(s.Get("limits"))
	var out []contract.Window
	for _, kv := range [][2]string{{"five_hour", "5h"}, {"week", "semaine"}} {
		l := pyjson.Obj(limits.Get(kv[0]))
		if p, ok := pct(l.Get("percent")); ok && l != nil {
			out = append(out, contract.Window{Window: kv[1], Utilization: p, ResetAt: reset(l.Get("reset_at"))})
		}
	}
	fiab := contract.Assumed
	if src, _ := s.Get("source").(string); src == "api" {
		fiab = ""
	}
	return out, fiab
}

// ZaiNoWindowReason: why `glm-agents quota` returned no window — its
// first error (already free of secrets), otherwise the generic reason.
func ZaiNoWindowReason(snap any) string {
	s := pyjson.Obj(snap)
	if s != nil {
		for _, e := range pyjson.List(s.Get("errors")) {
			if t, ok := e.(string); ok && strings.TrimSpace(t) != "" {
				return "Z.ai: no measurement (" + t + ")"
			}
		}
	}
	return "Z.ai: no readable window"
}

func readJSON(path string) any {
	b, err := os.ReadFile(machine.Expand(path))
	if err != nil {
		return nil
	}
	v, err := pyjson.Load(b)
	if err != nil {
		return nil
	}
	return v
}

func confString(c contract.LocalAccount, key, fallback string) string {
	if v, ok := c.Conf[key]; ok && pyjson.Truthy(v) {
		return pyjson.Str(v)
	}
	return fallback
}

// -- Anthropic ------------------------------------------------------------

// Anthropic: the Claude subscription.
type Anthropic struct {
	conf *pyjson.Object
	// backoff: the wait after a 429 from the usage API; no call while it runs,
	// back to the normal pace at the first success.
	backoff Backoff
}

func (*Anthropic) Name() string  { return "anthropic" }
func (*Anthropic) Label() string { return "Anthropic" }

func (*Anthropic) WhyNot() map[string]string {
	return map[string]string{"agora/account.models.list": "GET /v1/models is not supported with a subscription OAuth token"}
}

func (*Anthropic) AllMeans() map[string]contract.Means {
	return map[string]contract.Means{"agora/account.quota.read": {
		Via: "GET api.anthropic.com/api/oauth/usage (internal endpoint, 5h and 7d windows)", Reliability: contract.Observed}}
}

func (a *Anthropic) fallbacks() *pyjson.Object {
	return pyjson.O("libelle", "Claude", "outils", []any{"claude-code"},
		"identifiants", claude.Credentials, "config", claude.ConfigJSON)
}

// MachineAccounts: the subscription's account if Claude Code's credentials
// file exists (its presence only), or if the configuration names it.
func (a *Anthropic) MachineAccounts() ([]contract.LocalAccount, error) {
	cc := complete(a.conf, a.fallbacks())
	configured := a.conf != nil
	if !configured && !machine.IsRegularFile(machine.Expand(pyjson.Str(cc.Get("identifiants")))) {
		return nil, nil
	}
	return []contract.LocalAccount{{
		Provider: "anthropic", Label: contract.Truncate(pyjson.Str(cc.Get("libelle")), 100), Type: "subscription",
		Tools: texts(cc.Get("outils")),
		Conf:  map[string]any{"identifiants": cc.Get("identifiants"), "config": cc.Get("config"), "url": cc.Get("url")},
	}}, nil
}

// Identifier: `anthropic:<organizationUuid>:<accountUuid>`; "" if missing.
func (a *Anthropic) Identifier(c contract.LocalAccount) string {
	oa := pyjson.Obj(pyjson.Obj(readJSON(confString(c, "config", claude.ConfigJSON))).Get("oauthAccount"))
	org, ok1 := oa.Get("organizationUuid").(string)
	acc, ok2 := oa.Get("accountUuid").(string)
	if ok1 && ok2 && reUUID.MatchString(org) && reUUID.MatchString(acc) {
		return "anthropic:" + strings.ToLower(org) + ":" + strings.ToLower(acc)
	}
	return ""
}

// ReadQuotas: the 5-hour and 7-day windows; *contract.Failure otherwise.
func (a *Anthropic) ReadQuotas(c contract.LocalAccount) (*contract.Quotas, error) {
	if r := claudeReconnection(c); r != "" {
		return nil, &contract.Failure{Reason: r, Code: apiv3.QuotaReadAuthFailed}
	}
	data := readJSON(confString(c, "identifiants", claude.Credentials))
	if data == nil {
		return nil, &contract.Failure{Reason: "Claude credentials missing or unreadable", Code: apiv3.QuotaReadAuthFailed}
	}
	oauth := pyjson.Obj(pyjson.Obj(data).Get("claudeAiOauth"))
	token := oauth.Get("accessToken")
	if !pyjson.Truthy(token) {
		return nil, &contract.Failure{Reason: "no Claude OAuth token on this machine", Code: apiv3.QuotaReadAuthFailed}
	}
	if rest := a.backoff.Waiting(time.Now()); rest > 0 {
		// One more call would keep the limit going: we do not make it, and
		// the cause stays said identically (the interface keeps the last
		// measurement with its age and "429").
		return nil, &contract.Failure{Reason: Reason429, Code: apiv3.QuotaReadRateLimited}
	}
	body, err := getJSON(confString(c, "url", AnthropicUsage), map[string]string{
		"Authorization": "Bearer " + pyjson.Str(token), "anthropic-beta": "oauth-2025-04-20", "User-Agent": Agent})
	token = nil
	if err != nil {
		var e *contract.Failure
		if errors.As(err, &e) && e.Reason == Reason429 {
			a.backoff.Failure429(time.Now(), e.RetryAfter)
		}
		return nil, err
	}
	a.backoff.Success()
	fen := AnthropicWindows(body)
	if len(fen) == 0 {
		return nil, &contract.Failure{Reason: "unexpected response from Claude usage API", Code: apiv3.QuotaReadReadFailed}
	}
	plan, _ := oauth.Get("subscriptionType").(string)
	return &contract.Quotas{Windows: fen, Plan: plan}, nil
}

// claudeReconnection: must the CLI run `claude login` again? The daemon's
// state file is looked for next to the credentials (the same folder: a trial
// with dummy credentials does not read the machine's one).
func claudeReconnection(c contract.LocalAccount) string {
	ident := machine.Expand(confString(c, "identifiants", claude.Credentials))
	return claude.LoginToRedo(ident, filepath.Join(filepath.Dir(ident), "daemon-auth-status.json"))
}

// -- Z.ai -----------------------------------------------------------------

// Zai: the GLM Coding Plan. `zcodeCredentials`: the default of
// `identifiants_zcode` (ZCode's contract.CredentialsPath, resolved by
// `All`).
type Zai struct {
	conf             *pyjson.Object
	zcodeCredentials string
}

func (*Zai) Name() string  { return "zai" }
func (*Zai) Label() string { return "Z.ai" }

func (*Zai) WhyNot() map[string]string {
	return map[string]string{"agora/account.models.list": "no model listing endpoint measured on Z.ai"}
}

func (*Zai) AllMeans() map[string]contract.Means {
	return map[string]contract.Means{"agora/account.quota.read": {
		Via:         "api.z.ai/api/monitor/usage/quota/limit, using the plan key in ZCode vault",
		Reliability: contract.Observed}}
}

func (z *Zai) fallbacks() *pyjson.Object {
	return pyjson.O("libelle", "GLM Coding Plan", "outils", []any{"zcode"},
		"identifiants_zcode", z.zcodeCredentials, "quota_url", ZaiQuota)
}

// MachineAccounts: the plan if ZCode's vault exists, or if the configuration
// names it.
func (z *Zai) MachineAccounts() ([]contract.LocalAccount, error) {
	cc := complete(z.conf, z.fallbacks())
	configured := z.conf != nil
	vault := pyjson.Str(cc.Get("identifiants_zcode"))
	if _, err := os.Stat(machine.Expand(vault)); !configured && (vault == "" || err != nil) {
		return nil, nil
	}
	return []contract.LocalAccount{{
		Provider: "zai", Label: contract.Truncate(pyjson.Str(cc.Get("libelle")), 100), Type: "subscription",
		Tools: texts(cc.Get("outils")),
		Conf:  map[string]any{"identifiants_zcode": cc.Get("identifiants_zcode"), "quota_url": cc.Get("quota_url")},
	}}, nil
}

// Identifier: `zai:<account id>`, read from the NAME of the key of the
// plan's API key (the values, encrypted, are neither kept nor returned). In
// OAuth the plan key no longer exists: the identifier then comes from the
// providerId carried by the identity key `account-provider:<pid>:identity` —
// also stable, also drawn from a NAME of the vault, never from a value.
func (z *Zai) Identifier(c contract.LocalAccount) string {
	data := pyjson.Obj(readJSON(confString(c, "identifiants_zcode", z.zcodeCredentials)))
	names := data.Keys()
	data = nil
	if i := ZaiAccountID(names); i != "" {
		return "zai:" + i
	}
	if i := ZaiOAuthAccountID(names); i != "" {
		return "zai:" + i
	}
	return ""
}

// zaiUnits: (`unit`, `number`) of a limit → the window (same numbering as
// the usage component of the ZCode application).
var zaiUnits = map[[2]int64]string{{3, 5}: "five_hour", {6, 1}: "week"}

// ZaiSnapshot: the response of the quota API → the snapshot ZaiWindows
// reads (`source`, `limits.<window>.{percent, reset_at}`, `level`,
// `errors`). A response without a readable limit: no limit, the error is
// said.
func ZaiSnapshot(statut int, raw []byte) *pyjson.Object {
	snap := pyjson.O("source", nil, "limits", pyjson.New(), "level", nil, "errors", []any{})
	v, err := pyjson.Load(raw)
	body := pyjson.Obj(v)
	if err != nil || body == nil {
		snap.Set("errors", []any{fmt.Sprintf("quota API: HTTP %d without readable body", statut)})
		return snap
	}
	data := pyjson.Obj(body.Get("data"))
	limits := pyjson.New()
	if data != nil && (pyjson.Equal(body.Get("code"), int64(200)) || pyjson.Truthy(body.Get("success"))) {
		for _, x := range pyjson.List(data.Get("limits")) {
			l := pyjson.Obj(x)
			u, _ := pyjson.Int(l.Get("unit"))
			n, _ := pyjson.Int(l.Get("number"))
			key, ok := zaiUnits[[2]int64{u, n}]
			cap, okc := pyjson.Number(l.Get("usage"))
			taken, okp := pyjson.Number(l.Get("currentValue"))
			if !ok || !okc || !okp || cap <= 0 {
				continue
			}
			limits.Set(key, pyjson.O("percent", float64(int64(1000*taken/cap+0.5))/10,
				"reset_at", resetMs(l.Get("nextResetTime"))))
		}
	}
	if len(limits.Keys()) > 0 {
		snap.Set("source", "api")
		snap.Set("limits", limits)
		snap.Set("level", data.Get("level"))
		return snap
	}
	what := fmt.Sprintf("HTTP %d without details", statut)
	if m, ok := body.Get("msg").(string); ok && strings.TrimSpace(m) != "" {
		what = fmt.Sprintf("HTTP %d (%s)", statut, contract.Truncate(m, 120))
	}
	snap.Set("errors", []any{"API quota : " + what})
	return snap
}

// resetMs: `nextResetTime` (milliseconds) as an ISO UTC instant, as
// glm-agents returned it; missing or unreadable: nil (no known reset).
func resetMs(v any) any {
	ms, ok := pyjson.Int(v)
	if !ok || ms <= 0 {
		return nil
	}
	return time.UnixMilli(ms).UTC().Format("2006-01-02T15:04:05.000000Z")
}

// ReadQuotas: Z.ai's quota API, with the plan key read from ZCode's vault
// and decrypted in memory — never logged, never returned. A vault without a
// plan key (ZCode account in OAuth) is said AS SUCH: it is not a read
// failure, the plan's quotas only go through a plan key.
func (z *Zai) ReadQuotas(c contract.LocalAccount) (*contract.Quotas, error) {
	key, err := zcodevault.AccountKey(machine.Expand(confString(c, "identifiants_zcode", z.zcodeCredentials)))
	if err != nil {
		if errors.Is(err, zcodevault.ErrNoPlanKey) {
			return nil, &contract.Failure{Reason: "Z.ai: no Z.ai plan key in vault (ZCode OAuth account: sessions OK, quotas unavailable)", Code: apiv3.QuotaReadAuthFailed}
		}
		return nil, &contract.Failure{Reason: "Z.ai: unreadable plan key in ZCode vault", Code: apiv3.QuotaReadAuthFailed}
	}
	address := confString(c, "quota_url", ZaiQuota)
	statut, raw, err := api.Request("GET", address, nil, map[string]string{
		"Authorization": "Bearer " + key, "User-Agent": Agent}, HTTPTimeout, nil)
	key = ""
	if err != nil {
		return nil, &contract.Failure{Reason: "Z.ai: no measurement (quota API unreachable)", Code: apiv3.QuotaReadReadFailed}
	}
	snap := ZaiSnapshot(statut, raw)
	fen, fiab := ZaiWindows(snap)
	if len(fen) == 0 {
		return nil, &contract.Failure{Reason: ZaiNoWindowReason(snap), Code: apiv3.QuotaReadReadFailed}
	}
	level, _ := snap.Get("level").(string)
	return &contract.Quotas{Windows: fen, Plan: level, Reliability: fiab}, nil
}
