package providers

// The xAI account used by Grok Build (`grok`).
//
// An account is declared ONLY when a readable credential source is present
// (Grok Build's `~/.grok/auth.json` with an active token/key, a configured key
// file `cle_fichier`, or `GROK_CODE_XAI_API_KEY` / `XAI_API_KEY` in the
// environment) AND yields a stable identifier. Secrets (API keys, OAuth access
// or refresh tokens, raw email addresses) never leave this package: the
// identifier is either an explicit account/team ID (`xai:account:…`), a short
// SHA-256 digest of the normalized email (`xai:user:…`), or a short SHA-256
// digest of an API key (`xai:key:…`), never the secret itself nor its prefix.
//
// No quota endpoint is currently measured for xAI / Grok Build subscriptions:
// quotas are reported as unknown (`WhyNot`), while live 429 / quota-exhausted
// refusals during a turn are reported immediately to Agora by the `grok` tool
// adapter (`OnPlanExhausted`).

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
)

const xaiMaxKeyLen = 256

var reXAISegment = regexp.MustCompile(`^[A-Za-z0-9._-]{1,80}$`)

// XAI: the machine's xAI account (Grok Build).
type XAI struct {
	conf   *pyjson.Object
	home   string
	getenv func(string) string
}

func newXAI(conf *pyjson.Object) *XAI {
	return &XAI{conf: conf, home: machine.PersonalFolder(), getenv: os.Getenv}
}

func (*XAI) Name() string  { return "xai" }
func (*XAI) Label() string { return "xAI" }

func (*XAI) WhyNot() map[string]string {
	return map[string]string{
		"agora/account.quota.read":  "no quota endpoint measured for xAI subscriptions",
		"agora/account.models.list": "models are read by the grok tool adapter",
	}
}

func (*XAI) AllMeans() map[string]contract.Means { return nil }

// authPath: where Grok Build stores its OAuth/login credentials (`~/.grok/auth.json`,
// `$GROK_HOME/auth.json`, or the section's `identifiants`).
func (x *XAI) authPath() string {
	if v := x.conf.Get("identifiants"); pyjson.Truthy(v) {
		return machine.Expand(pyjson.Str(v))
	}
	if x.getenv != nil {
		if gh := strings.TrimSpace(x.getenv("GROK_HOME")); gh != "" {
			return filepath.Join(machine.Expand(gh), "auth.json")
		}
	}
	if x.home == "" {
		return ""
	}
	return filepath.Join(x.home, ".grok", "auth.json")
}

// keyFilePath: an optional file holding an xAI API key (`cle_fichier`).
func (x *XAI) keyFilePath() string {
	if v := x.conf.Get("cle_fichier"); pyjson.Truthy(v) {
		return machine.Expand(pyjson.Str(v))
	}
	return ""
}

// readKeyValue reads a single-line secret from a file, returning "" if missing,
// empty, oversized, or containing whitespace.
func readKeyValue(path string) string {
	if path == "" {
		return ""
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return validXAIKey(string(b))
}

func validXAIKey(raw string) string {
	k := strings.TrimSpace(raw)
	if k == "" || len(k) > xaiMaxKeyLen || strings.ContainsAny(k, " \t\r\n") {
		return ""
	}
	return k
}

// envKey returns an xAI API key from the environment, checking Grok Build's
// dedicated variable first, then the standard `XAI_API_KEY`.
func (x *XAI) envKey() string {
	if x.getenv == nil {
		return ""
	}
	for _, name := range []string{"GROK_CODE_XAI_API_KEY", "XAI_API_KEY"} {
		if k := validXAIKey(x.getenv(name)); k != "" {
			return k
		}
	}
	return ""
}

// XAIAuthIdentifier (pure): derives a stable, secret-free account identifier
// from the contents of Grok Build's `auth.json` ("" if no active credential or
// no stable identifier is present). Neither tokens nor keys nor raw email
// addresses are returned.
//
// The document is read at its root first. When the root yields nothing, every
// nested object is read as a credential record of its own: recent Grok Build
// versions store the record under a dynamic key (`"<oidc_issuer>::<uuid>"`)
// that cannot be listed in advance. Records are visited in key order, so the
// result of a file never depends on the order its keys were written in.
func XAIAuthIdentifier(raw []byte) string {
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil || len(doc) == 0 {
		return ""
	}
	if id := xaiRecordIdentifier(doc); id != "" {
		return id
	}
	for _, k := range slices.Sorted(maps.Keys(doc)) {
		if record, ok := doc[k].(map[string]any); ok {
			if id := xaiRecordIdentifier(record); id != "" {
				return id
			}
		}
	}
	return ""
}

// xaiRecordIdentifier: the identifier of one credential record, read at its
// root and inside its common nested objects; "" without an active credential
// or without a stable identifier.
func xaiRecordIdentifier(doc map[string]any) string {
	hasCred := false
	for _, k := range []string{"access_token", "accessToken", "refresh_token", "refreshToken",
		"token", "session_token", "sessionToken", "api_key", "apiKey", "id_token", "idToken", "key"} {
		if s := nestedString(doc, k); s != "" {
			hasCred = true
			break
		}
	}
	if !hasCred {
		return ""
	}
	team := sanitizeSegment(firstString(doc, "team_id", "teamId", "org_id", "orgId", "organization_id", "organizationId", "org"))
	user := sanitizeSegment(firstString(doc, "user_id", "userId", "account_id", "accountId"))
	if team != "" && user != "" {
		return "xai:account:" + team + ":" + user
	}
	if user != "" {
		return "xai:account:" + user
	}
	if team != "" {
		return "xai:account:" + team
	}
	// `key` is the JWT of a record stored under a dynamic key. It is never
	// digested as an API key: a JWT that yields no subject rotates at each
	// refresh, so the record is refused rather than declared unstable.
	for _, tkField := range []string{"id_token", "idToken", "access_token", "accessToken", "token", "key"} {
		if sub, org := jwtSubject(nestedString(doc, tkField)); sub != "" {
			if org != "" {
				return "xai:account:" + org + ":" + sub
			}
			return "xai:account:" + sub
		}
	}
	if email := strings.ToLower(strings.TrimSpace(firstString(doc, "email", "user_email", "userEmail"))); email != "" && strings.Contains(email, "@") {
		sum := sha256.Sum256([]byte(email))
		return "xai:user:" + hex.EncodeToString(sum[:8])
	}
	if apiKey := validXAIKey(firstString(doc, "api_key", "apiKey")); apiKey != "" {
		return xaiKeyDigest(apiKey)
	}
	return ""
}

func xaiKeyDigest(key string) string {
	sum := sha256.Sum256([]byte(key))
	return "xai:key:" + hex.EncodeToString(sum[:8])
}

func sanitizeSegment(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if !reXAISegment.MatchString(s) {
		return ""
	}
	return s
}

func firstString(doc map[string]any, keys ...string) string {
	for _, k := range keys {
		if s := nestedString(doc, k); s != "" {
			return s
		}
	}
	return ""
}

// nestedString looks up a string field at the top level or inside common nested
// objects (`user`, `account`, `oauth`, `auth`, `credentials`).
func nestedString(doc map[string]any, key string) string {
	if s, ok := doc[key].(string); ok && strings.TrimSpace(s) != "" {
		return strings.TrimSpace(s)
	}
	for _, parent := range []string{"user", "account", "oauth", "auth", "credentials"} {
		if sub, ok := doc[parent].(map[string]any); ok {
			if s, ok := sub[key].(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

// jwtSubject extracts sanitized `sub` and optional `org_id`/`team_id` claims
// from a JWT payload without verifying or returning the token itself.
func jwtSubject(tok string) (sub, org string) {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 || parts[1] == "" {
		return "", ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", ""
	}
	var claims map[string]any
	if json.Unmarshal(payload, &claims) != nil {
		return "", ""
	}
	sub = sanitizeSegment(firstString(claims, "sub", "user_id", "account_id"))
	org = sanitizeSegment(firstString(claims, "team_id", "org_id", "org"))
	return sub, org
}

// detectIdentifier resolves a stable identifier from local xAI credentials
// (auth.json, configured key file, or environment key), returning "" if absent.
func (x *XAI) detectIdentifier() string {
	if p := x.authPath(); p != "" && machine.IsRegularFile(p) {
		if raw, err := os.ReadFile(p); err == nil {
			if id := XAIAuthIdentifier(raw); id != "" {
				return id
			}
		}
	}
	if k := readKeyValue(x.keyFilePath()); k != "" {
		return xaiKeyDigest(k)
	}
	if k := x.envKey(); k != "" {
		return xaiKeyDigest(k)
	}
	return ""
}

// MachineAccounts declares one xAI account only when a readable credential
// source yields a stable identifier (never the secret itself).
func (x *XAI) MachineAccounts() ([]contract.LocalAccount, error) {
	ident := x.detectIdentifier()
	if ident == "" {
		return nil, nil
	}
	label := "xAI (Grok Build)"
	if v := x.conf.Get("libelle"); pyjson.Truthy(v) {
		label = contract.Truncate(pyjson.Str(v), 100)
	}
	tools := []string{"grok"}
	if t := texts(x.conf.Get("outils")); len(t) > 0 {
		tools = t
	}
	return []contract.LocalAccount{{
		Provider: "xai",
		Label:    label,
		Type:     "subscription",
		Tools:    tools,
		Conf:     map[string]any{"cle": ident},
	}}, nil
}

// Identifier returns the stable, secret-free identifier (`xai:account:…`,
// `xai:user:…`, or `xai:key:<digest>`).
func (*XAI) Identifier(c contract.LocalAccount) string {
	s, _ := c.Conf["cle"].(string)
	return s
}

var _ contract.Provider = (*XAI)(nil)
