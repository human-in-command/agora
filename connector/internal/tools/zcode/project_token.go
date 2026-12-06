package zcode

// The project token of the Z.ai plan with OAuth (ZCode 0.17.0 vault).
//
// The 0.17.0 vault logged in through OAuth no longer carries a plan key but an
// OAuth access_token; on the `interaction/requestProviderRuntimeHeaders` callback
// the engine expects a PROJECT TOKEN freshly exchanged against this access_token —
// never the access_token itself (no substitution path in zcode.cjs, from extracts).
// The measured exchange, four calls:
//
// 	1. POST /api/auth/z/login {"token": <access_token>}          → loginToken
// 	2. GET  /api/biz/customer/getCustomerInfo                     → the organization
// 	   (Authorization: loginToken WITHOUT "Bearer")                 "默认机构"
// 	   and its project "默认项目" (failing that: the first ones);
// 	3. GET  /api/biz/v1/organization/<org>/projects/<project>/api_keys   (Bearer)
// 	   → the key named "zcode-api-key" (created if absent) → apiKeyId;
// 	4. POST …/api_keys/<apiKeyId>/access_tokens {"clientType":"zcode",…} (Bearer)
// 	   → data.accessToken: the project token returned in requestAuth.apiKey.
//
// The token lives expiresIn/expiresAt minus a 120 s margin (the engine renews 120 s
// before) and only lives in memory — never written, never logged. NO OAuth
// reconnection mechanism (V1): a stale access_token fails with
// `project_token_login_failed`, it is the reconnection in the ZCode app that renews
// it — the 0.17.0 engine never refreshes it itself either. Accepted measured
// difference: the engine makes 2 login attempts 15 s apart, V1 makes only one (the
// failure goes back to the engine, which decides).

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"sync"
	"time"

	"agora/connector/internal/api"
	"agora/connector/internal/contract"
	"agora/connector/internal/zcodevault"
)

const (
	// zaiOrigin: the plan API for the zai family (xdo in zcode.cjs).
	zaiOrigin = "https://api.z.ai"
	// projectKeyName: the project API key the engine creates and looks for.
	projectKeyName = "zcode-api-key"
	// tokenMargin: the engine's renewal is 120 s ahead of expiry (Cfs/Zta); our cache
	// returns the token up to that margin.
	tokenMargin = 120 * time.Second
	// exchangeTimeout: per HTTP call of the exchange (the engine grants 180 s to the whole
	// callback).
	exchangeTimeout = 20 * time.Second
)

// exchangeClientVersion: the client version declared on call 4 (clientVersion,
// informational on the server side). Variable: acceptance testing may align it with
// the detected CLI version.
var exchangeClientVersion = "0.17.0"

// projectLocation: the organization, project and API key of the plan, memorized
// so as not to redo calls 2 and 3 on each turn (the engine keeps them too,
// `project-key-location:v1:…` — we, in memory only).
type projectLocation struct{ Organization, Project, APIKey string }

// projectToken: the project token returned to the callback — requestAuth.apiKey —
// and the expiry of our cache.
type projectToken struct {
	Token    string
	ApiKeyId string
	Finish   time.Time
}

// accountCache: the project token and its location, IN MEMORY ONLY.
var accountCache struct {
	mu    sync.Mutex
	token projectToken
	loc   projectLocation
}

// The refusals that trigger the vault fallback (app ↔ CLI): A answers 401/403 or a
// refusal envelope — the vault token did not pass auth, so it is a RAW CLI token and
// login must change it into a loginToken.
var (
	errAuthRefused = errors.New("authentication refused by API")
	errRefusalCode = errors.New("refusal code")
)

// tokenFingerprint: sha256 hex — the form of the engine's
// rejectedProjectTokenFingerprint (sha256 of the old accessToken) as of the
// accountScope.
func tokenFingerprint(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// accountScope: the accountScope of the callback — sha256 hex of
// JSON([providerId, accountType, identity, access_token]), the exact writing of the
// engine's JSON.stringify: compact, without HTML escaping.
func accountScope(pid, accountType, identity, access string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.Encode([]string{pid, accountType, identity, access})
	sum := sha256.Sum256(bytes.TrimRight(buf.Bytes(), "\n"))
	return hex.EncodeToString(sum[:])
}

// exchangeProjectToken: the account's project token, from the cache if still valid,
// otherwise the exchange. `rejet`: the callback's rejectedProjectTokenFingerprint —
// if it equals the fingerprint of the cached token (the engine has just had it
// refused by the model), the token is remade. `origine`: injected for tests. No
// response body goes up in an error.
//
// Two writers share the vault and do not have the same contract (acceptance test on
// a Windows machine): the desktop app 3.16.3 exchanges the OAuth token BEFORE
// writing it — `oauth:zai:access_token` there is ALREADY the loginToken, and A/B/C
// start from it as is; the CLI stores the raw token and does POST /api/auth/z/login
// itself. Hence the procedure: A first with the vault token; if auth is refused
// (401/403 or refusal code), it is a CLI vault — login, then A again.
func exchangeProjectToken(origin, access, rejection string) (projectToken, error) {
	accountCache.mu.Lock()
	defer accountCache.mu.Unlock()
	now := time.Now()
	if accountCache.token.Token != "" && now.Before(accountCache.token.Finish) &&
		(rejection == "" || rejection != tokenFingerprint(accountCache.token.Token)) {
		return accountCache.token, nil
	}
	login := access // vault written by the app: already a loginToken
	loc, err := locateProject(origin, login)
	if errors.Is(err, errAuthRefused) { // vault written by the CLI: raw token
		login, err = zaiLogin(origin, access)
		if err != nil {
			return projectToken{}, err
		}
		loc, err = locateProject(origin, login)
	}
	if err != nil {
		return projectToken{}, err
	}
	if accountCache.loc.APIKey == "" {
		key, err := projectAPIKey(origin, login, loc)
		if err != nil {
			return projectToken{}, err
		}
		accountCache.loc.Organization, accountCache.loc.Project, accountCache.loc.APIKey =
			loc.Organization, loc.Project, key
		loc.APIKey = key
	}
	jp, err := projectAccessToken(origin, login, accountCache.loc)
	if err != nil {
		return projectToken{}, err
	}
	jp.ApiKeyId = accountCache.loc.APIKey
	accountCache.token = jp
	clearZaiRefusal() // a successful exchange disproves an outage
	return jp, nil
}

// zaiLogin: call 1 — the OAuth access_token for a loginToken. The response is
// the envelope {code: 0|200, data:{access_token|accessToken, expires_in?}}: the
// loginToken is data.access_token (measured; Qft/ZaiBusinessTokenCache — an earlier
// version looked for `token`, hence "without loginToken" in acceptance testing).
func zaiLogin(origin, access string) (string, error) {
	status, raw, err := api.Request("POST", origin+"/api/auth/z/login",
		jsonBody(map[string]string{"token": access}),
		map[string]string{"Content-Type": "application/json"}, exchangeTimeout, nil)
	if err != nil {
		return "", errors.New("project_token_login_failed (API unreachable)")
	}
	if status == 401 || status == 403 {
		noteZaiRefusal(access)
		return "", tokenRefusal(fmt.Sprintf("project_token_login_failed (HTTP %d)", status))
	}
	if status < 200 || status >= 300 {
		return "", fmt.Errorf("project_token_login_failed (HTTP %d)", status)
	}
	var resp struct {
		Code json.RawMessage `json:"code"`
		Data struct {
			AccessToken    string `json:"access_token"`
			AccessTokenCam string `json:"accessToken"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &resp) != nil {
		return "", errors.New("project_token_login_failed (unreadable response)")
	}
	if !acceptedCode(resp.Code) {
		noteZaiRefusal(access)
		return "", tokenRefusal(fmt.Sprintf("project_token_login_failed (refusal code %s)", envelopeDetail(raw)))
	}
	if login := strings.TrimSpace(resp.Data.AccessToken); login != "" {
		return login, nil
	}
	if login := strings.TrimSpace(resp.Data.AccessTokenCam); login != "" {
		return login, nil
	}
	return "", errors.New("project_token_login_failed (missing loginToken)")
}

// acceptedCode: the `code` of the Z.ai envelopes — absent, null, 0 or 200 (number or
// text).
func acceptedCode(raw json.RawMessage) bool {
	if len(raw) == 0 || string(raw) == "null" {
		return true
	}
	var number float64
	if err := json.Unmarshal(raw, &number); err == nil {
		return number == 0 || number == 200
	}
	code := strings.Trim(string(raw), `"`)
	return code == "0" || code == "200"
}

// envelopeDetail: the code and msg of a refusal, FOR THE LOG — never `data` (the
// token lives there), the msg truncated as on the quota side (the refusal code of
// the login is the missing piece, from acceptance testing).
func envelopeDetail(raw []byte) string {
	var resp struct {
		Code json.RawMessage `json:"code"`
		Msg  string          `json:"msg"`
	}
	if json.Unmarshal(raw, &resp) != nil {
		return "unreadable response"
	}
	detail := strings.TrimSpace(string(resp.Code))
	if detail == "" {
		detail = "no code"
	}
	if m := contract.Truncate(strings.TrimSpace(resp.Msg), 120); m != "" {
		detail += " : " + m
	}
	return detail
}

// locateProject: call 2 — the organization "默认机构" (failing that the first one)
// and its project "默认项目" (failing that the first one). Here only, the
// loginToken travels WITHOUT "Bearer" (measured). An auth refusal (HTTP 401/403 or
// refusal code) returns errAuthRefused: this is the signal of the "CLI vault"
// fallback of exchangeProjectToken.
func locateProject(origin, login string) (projectLocation, error) {
	status, raw, err := api.Request("GET", origin+"/api/biz/customer/getCustomerInfo", nil,
		map[string]string{"Authorization": login, "Content-Type": "application/json"},
		exchangeTimeout, nil)
	if err != nil {
		return projectLocation{}, errors.New("getCustomerInfo exchange: API unreachable")
	}
	if status == 401 || status == 403 {
		return projectLocation{}, fmt.Errorf("%w (getCustomerInfo : HTTP %d — %s)",
			errAuthRefused, status, envelopeDetail(raw))
	}
	data, err := bizEnvelope(status, raw, "getCustomerInfo")
	if err != nil {
		if errors.Is(err, errRefusalCode) {
			return projectLocation{}, fmt.Errorf("%w : %v", errAuthRefused, err)
		}
		return projectLocation{}, err
	}
	object, err := dataObject(data, "getCustomerInfo")
	if err != nil {
		return projectLocation{}, err
	}
	orgs, _ := object["organizations"].([]any)
	var org, project map[string]any
	for _, o := range orgs {
		m, _ := o.(map[string]any)
		if m == nil {
			continue
		}
		if org == nil || strings.Contains(textOf(m["organizationName"]), "默认机构") {
			org = m
		}
	}
	if org == nil {
		return projectLocation{}, errors.New("project_token_project_unavailable (no organization)")
	}
	for _, p := range listOf(org["projects"]) {
		m, _ := p.(map[string]any)
		if m == nil {
			continue
		}
		if project == nil || strings.Contains(textOf(m["projectName"]), "默认项目") {
			project = m
		}
	}
	if project == nil {
		return projectLocation{}, errors.New("project_token_project_unavailable (no project)")
	}
	loc := projectLocation{Organization: textOf(org["organizationId"]), Project: textOf(project["projectId"])}
	if loc.Organization == "" || loc.Project == "" {
		return projectLocation{}, errors.New("project_token_project_unavailable (identifiants absents)")
	}
	return loc, nil
}

// projectAPIKey: call 3 — the project key named "zcode-api-key", created if absent;
// its identifier (apiKeyId) serves the engine's endpoint routing, it must not be
// left out of requestAuth.
func projectAPIKey(origin, login string, loc projectLocation) (string, error) {
	path := apiKeysPath(origin, loc)
	headers := map[string]string{
		"Authorization": "Bearer " + login, "Content-Type": "application/json"}
	status, raw, err := api.Request("GET", path, nil, headers, exchangeTimeout, nil)
	if err != nil {
		return "", errors.New("api_keys exchange: API unreachable")
	}
	data, err := bizEnvelope(status, raw, "api_keys")
	if err != nil {
		return "", err
	}
	list, err := dataListe(data, "api_keys")
	if err != nil {
		return "", err
	}
	for _, k := range list {
		m, _ := k.(map[string]any)
		if m != nil && textOf(m["name"]) == projectKeyName {
			if id := textOf(m["apiKey"]); id != "" {
				return id, nil
			}
		}
	}
	status, raw, err = api.Request("POST", path,
		jsonBody(map[string]any{"name": projectKeyName, "usageScene": 1}),
		headers, exchangeTimeout, nil)
	if err != nil {
		return "", errors.New("api_keys (create) exchange: API unreachable")
	}
	data, err = bizEnvelope(status, raw, "api_keys (create)")
	if err != nil {
		return "", err
	}
	object, err := dataObject(data, "api_keys (create)")
	if err != nil {
		return "", err
	}
	if id := textOf(object["apiKey"]); id != "" {
		return id, nil
	}
	return "", errors.New("api_keys exchange: key without identifier")
}

// projectAccessToken: call 4 — the project token itself, valid
// expiresIn/expiresAt minus the 120 s margin.
func projectAccessToken(origin, login string, loc projectLocation) (projectToken, error) {
	address := apiKeysPath(origin, loc) + "/" + url.PathEscape(loc.APIKey) + "/access_tokens"
	status, raw, err := api.Request("POST", address,
		jsonBody(map[string]string{"clientType": "zcode", "clientVersion": exchangeClientVersion}),
		map[string]string{"Authorization": "Bearer " + login, "Content-Type": "application/json"},
		exchangeTimeout, nil)
	if err != nil {
		return projectToken{}, errors.New("access_tokens exchange: API unreachable")
	}
	data, err := bizEnvelope(status, raw, "access_tokens")
	if err != nil {
		return projectToken{}, err
	}
	object, err := dataObject(data, "access_tokens")
	if err != nil {
		return projectToken{}, err
	}
	if active, ok := object["enable"].(bool); ok && !active {
		return projectToken{}, errors.New("project_token_disabled")
	}
	token := textOf(object["accessToken"])
	if token == "" {
		return projectToken{}, errors.New("access_tokens exchange: missing token")
	}
	// the bound: the shorter of expiresIn and expiresAt; nothing known: the margin
	// alone (after subtraction, the token is not cached).
	bound := time.Time{}
	if n, ok := numberOf(object["expiresIn"]); ok && n > 0 {
		bound = time.Now().Add(time.Duration(n * float64(time.Second)))
	}
	if ea, ok := numberOf(object["expiresAt"]); ok && ea > 0 {
		if f := time.Unix(int64(ea), 0); bound.IsZero() || f.Before(bound) {
			bound = f
		}
	}
	if bound.IsZero() {
		bound = time.Now().Add(tokenMargin)
	}
	return projectToken{Token: token, Finish: bound.Add(-tokenMargin)}, nil
}

// apiKeysPath: {origine}/api/biz/v1/organization/<org>/projects/<project>/api_keys.
func apiKeysPath(origin string, loc projectLocation) string {
	return origin + "/api/biz/v1/organization/" + url.PathEscape(loc.Organization) +
		"/projects/" + url.PathEscape(loc.Project) + "/api_keys"
}

// bizEnvelope: the envelope {code: 200|0|"200"|"0", data} of the biz APIs
// (measured) — RAW data as output (object or list depending on the call), a short
// error otherwise (never the body, never a secret).
func bizEnvelope(status int, raw []byte, step string) (json.RawMessage, error) {
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("%s exchange: HTTP %d", step, status)
	}
	var resp struct {
		Code json.RawMessage `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(raw, &resp) != nil {
		return nil, fmt.Errorf("%s exchange: unreadable response", step)
	}
	if !acceptedCode(resp.Code) {
		return nil, fmt.Errorf("%s exchange: %w (%s)", step, errRefusalCode, envelopeDetail(raw))
	}
	if len(resp.Data) == 0 || string(resp.Data) == "null" {
		return nil, fmt.Errorf("%s exchange: missing data", step)
	}
	return resp.Data, nil
}

// dataObject / dataListe: the envelope's data, according to its shape.
func dataObject(raw json.RawMessage, step string) (map[string]any, error) {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return nil, fmt.Errorf("%s exchange: unexpected data", step)
	}
	return m, nil
}

func dataListe(raw json.RawMessage, step string) ([]any, error) {
	var l []any
	if json.Unmarshal(raw, &l) != nil {
		return nil, fmt.Errorf("%s exchange: unexpected data", step)
	}
	return l, nil
}

// jsonBody: a serialized request body (marshal errors of a map of texts do not
// happen; the null reader is then enough).
func jsonBody(v any) io.Reader {
	b, err := json.Marshal(v)
	if err != nil {
		return bytes.NewReader(nil)
	}
	return bytes.NewReader(b)
}

func textOf(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

func numberOf(v any) (float64, bool) {
	n, ok := v.(float64)
	return n, ok
}

func listOf(v any) []any {
	l, _ := v.([]any)
	return l
}

// -- The callback: which form of authentication? ---------------------------------

// accountAuthentication: the response to the headers callback, re-read on EACH
// callback — the vault's plan key when it exists (0.16.x engines, and an accepted
// form of 0.17.0), otherwise the OAuth exchange of the 0.17.0 vault. No secret goes
// up: an error is in a few words.
func accountAuthentication(params map[string]any) (map[string]any, error) {
	return vaultAccountAuthentication(defaultVault(), zaiOrigin, params)
}

// vaultAccountAuthentication: the same, with the vault path and the API origin
// injected for tests.
func vaultAccountAuthentication(path, origin string, params map[string]any) (map[string]any, error) {
	key, errKey := zcodevault.AccountKey(path)
	if errKey == nil && key != "" {
		return map[string]any{"apiKey": key}, nil
	}
	auth, errOAuth := oauthAuthentication(path, origin, params)
	if errOAuth == nil {
		return auth, nil
	}
	// both forms failed: the message distinguishes absence (the normal state of an
	// empty vault) from a read failure. Both typed errors stay recognizable
	// (errors.Is).
	switch {
	case errors.Is(errKey, zcodevault.ErrNoPlanKey) && errors.Is(errOAuth, zcodevault.ErrNoEntry):
		return nil, fmt.Errorf("no Z.ai plan key or OAuth entry in vault (%w; %w)", errKey, errOAuth)
	case errors.Is(errKey, zcodevault.ErrNoPlanKey):
		return nil, errOAuth
	default:
		return nil, fmt.Errorf("unreadable plan key (%v); OAuth: %v", errKey, errOAuth)
	}
}

// oauthAuthentication: the OAuth form of the callback — the exchanged project
// token (requestAuth.apiKey), the key identifier (requestAuth.apiKeyId) and the
// accountScope (required for the resume after a 401). Refusals expected by the
// engine (CLI reference `_ui`): an expectedAccountScope that differs from ours, or
// a rejected fingerprint without expectedAccountScope.
func oauthAuthentication(path, origin string, params map[string]any) (map[string]any, error) {
	pid := textOf(params["providerId"])
	if pid == "" {
		return nil, errors.New("callback without providerId")
	}
	accountType := string(familyOf(pid))
	if aa, ok := params["accountAccess"].(map[string]any); ok {
		if t := textOf(aa["accountType"]); t != "" {
			accountType = t
		}
	}
	access, err := zcodevault.Entry(path, familyOf(pid).entreeAccessToken())
	if err != nil {
		return nil, err
	}
	identity, err := zcodevault.OAuthIdentity(path, pid)
	if err != nil {
		return nil, err
	}
	if access = textOf(access); access == "" {
		return nil, errors.New("empty access_token in vault")
	}
	if identity = textOf(identity); identity == "" {
		return nil, errors.New("empty account identity in vault")
	}
	scope := accountScope(pid, accountType, identity, access)
	esp, _ := params["expectedAccountScope"].(string)
	rejection, _ := params["rejectedProjectTokenFingerprint"].(string)
	if (esp != "" && esp != scope) || (rejection != "" && esp == "") {
		return nil, errors.New("project_token_scope_invalidated")
	}
	jp, err := exchangeProjectToken(origin, access, rejection)
	if err != nil {
		return nil, err
	}
	return map[string]any{"apiKey": jp.Token, "apiKeyId": jp.ApiKeyId, "accountScope": scope}, nil
}
