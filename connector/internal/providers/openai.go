package providers

// The OpenAI (ChatGPT) account used by Codex (`codex`).
//
// An account is declared ONLY when Codex's `auth.json` (`$CODEX_HOME` or
// `~/.codex`) holds a ChatGPT login (an access or refresh token) AND yields a
// stable identifier. Secrets never leave this package: the identifier is the
// ChatGPT account ID (`openai:account:…`) or, failing that, a short SHA-256
// digest of the normalized email (`openai:user:…`). Never a token, a key, a
// token prefix or a raw email address. A file holding only a pay-as-you-go API
// key is not a ChatGPT plan and is not declared.
//
// The plan (`free`, `plus`, `pro`…) is read from the claims of the login's ID
// token when present; it is not a secret and is only an indication.
//
// Quotas are read from the latest recent `account/rateLimits/updated`
// notification reported by Codex in session (wired by the connector through
// `SessionQuotas`). Without a recent measurement, the read reports that
// nothing was measured rather than returning stale figures.

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/shared/apiv3"
)

// OpenAI: the machine's ChatGPT account (Codex).
type OpenAI struct {
	conf          *pyjson.Object
	home          string
	getenv        func(string) string
	SessionQuotas func() *contract.Quotas
}

func newOpenAI(conf *pyjson.Object) *OpenAI {
	return &OpenAI{conf: conf, home: machine.PersonalFolder(), getenv: os.Getenv}
}

func (*OpenAI) Name() string  { return "openai" }
func (*OpenAI) Label() string { return "OpenAI" }

func (*OpenAI) WhyNot() map[string]string {
	return map[string]string{
		"agora/account.models.list": "models are read by the codex tool adapter",
	}
}

func (*OpenAI) AllMeans() map[string]contract.Means {
	return map[string]contract.Means{
		"agora/account.quota.read": {
			Via:         "Codex daemon (account/rateLimits/updated)",
			Reliability: contract.Observed,
		},
	}
}

// authPath: Codex's login file (the section's `identifiants`, `$CODEX_HOME/auth.json`
// or `~/.codex/auth.json`).
func (o *OpenAI) authPath() string {
	if v := o.conf.Get("identifiants"); pyjson.Truthy(v) {
		return machine.Expand(pyjson.Str(v))
	}
	if o.getenv != nil {
		if ch := strings.TrimSpace(o.getenv("CODEX_HOME")); ch != "" {
			return filepath.Join(machine.Expand(ch), "auth.json")
		}
	}
	if o.home == "" {
		return ""
	}
	return filepath.Join(o.home, ".codex", "auth.json")
}

// OpenAIAuthInfo (pure): the secret-free identifier and the plan read from the
// contents of Codex's `auth.json` ("" and "" if there is no ChatGPT login or
// no stable identifier). Neither tokens nor keys nor raw email addresses are
// returned.
func OpenAIAuthInfo(raw []byte) (ident, plan string) {
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil || len(doc) == 0 {
		return "", ""
	}
	tokens, _ := doc["tokens"].(map[string]any)
	if tokens == nil {
		return "", ""
	}
	if firstString(tokens, "access_token", "refresh_token") == "" {
		return "", ""
	}
	claims := openAIClaims(firstString(tokens, "id_token"))
	auth, _ := claims["https://api.openai.com/auth"].(map[string]any)

	plan = sanitizeSegment(firstString(auth, "chatgpt_plan_type"))
	account := sanitizeSegment(firstString(tokens, "account_id"))
	if account == "" {
		account = sanitizeSegment(firstString(auth, "chatgpt_account_id"))
	}
	if account != "" {
		return "openai:account:" + account, plan
	}
	email := strings.ToLower(strings.TrimSpace(firstString(claims, "email")))
	if email != "" && strings.Contains(email, "@") {
		sum := sha256.Sum256([]byte(email))
		return "openai:user:" + hex.EncodeToString(sum[:8]), plan
	}
	return "", ""
}

// openAIClaims decodes a JWT payload without verifying it; nil if malformed.
func openAIClaims(tok string) map[string]any {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 || parts[1] == "" {
		return nil
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil
	}
	var claims map[string]any
	if json.Unmarshal(payload, &claims) != nil {
		return nil
	}
	return claims
}

func (o *OpenAI) detect() (ident, plan string) {
	p := o.authPath()
	if p == "" || !machine.IsRegularFile(p) {
		return "", ""
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return "", ""
	}
	return OpenAIAuthInfo(raw)
}

// openAILabel: the account's label, with the plan when it is known.
func openAILabel(plan string) string {
	if plan == "" {
		return "OpenAI (ChatGPT)"
	}
	return "OpenAI (ChatGPT " + strings.ToUpper(plan[:1]) + plan[1:] + ")"
}

// MachineAccounts declares one OpenAI account only when Codex holds a ChatGPT
// login yielding a stable identifier (never the secret itself).
func (o *OpenAI) MachineAccounts() ([]contract.LocalAccount, error) {
	ident, plan := o.detect()
	if ident == "" {
		return nil, nil
	}
	label := openAILabel(plan)
	if v := o.conf.Get("libelle"); pyjson.Truthy(v) {
		label = contract.Truncate(pyjson.Str(v), 100)
	}
	tools := []string{"codex"}
	if t := texts(o.conf.Get("outils")); len(t) > 0 {
		tools = t
	}
	conf := map[string]any{"cle": ident}
	if plan != "" {
		conf["plan"] = plan
	}
	tier := ""
	switch strings.ToLower(strings.TrimSpace(plan)) {
	case "free", "trial", "gratuit", "essai":
		tier = "free"
	}
	return []contract.LocalAccount{{
		Provider:    "openai",
		Label:       label,
		Type:        "subscription",
		BillingTier: tier,
		Tools:       tools,
		Conf:        conf,
	}}, nil
}

// Identifier returns the stable, secret-free identifier (`openai:account:…`
// or `openai:user:<digest>`).
func (*OpenAI) Identifier(c contract.LocalAccount) string {
	s, _ := c.Conf["cle"].(string)
	return s
}

// ReadQuotasCondition: contract.ReadsQuotas — ready only when the Codex
// adapter holds a recent `account/rateLimits/updated` measurement.
func (o *OpenAI) ReadQuotasCondition(contract.LocalAccount) string {
	if o.SessionQuotas == nil {
		return "no Codex session quota source"
	}
	if q := o.SessionQuotas(); q == nil || len(q.Windows) == 0 {
		return "no recent Codex session rate limit reported"
	}
	return ""
}

// ReadQuotasConditionCode returns the structured code when ReadQuotasCondition refuses.
func (o *OpenAI) ReadQuotasConditionCode(c contract.LocalAccount) apiv3.QuotaReadCode {
	if o.ReadQuotasCondition(c) != "" {
		return apiv3.QuotaReadNoRecentRateLimit
	}
	return ""
}

// ReadQuotas: contract.ReadsQuotas — returns the rolling windows from the
// latest recent Codex session rate-limit notification, or a Failure when
// nothing recent was measured.
func (o *OpenAI) ReadQuotas(c contract.LocalAccount) (*contract.Quotas, error) {
	if o.SessionQuotas == nil {
		return nil, &contract.Failure{Reason: "no Codex session quota source", Code: apiv3.QuotaReadNoRecentRateLimit}
	}
	q := o.SessionQuotas()
	if q == nil || len(q.Windows) == 0 {
		return nil, &contract.Failure{Reason: "no recent Codex session rate limit reported", Code: apiv3.QuotaReadNoRecentRateLimit}
	}
	out := *q
	if out.Plan == "" {
		out.Plan, _ = c.Conf["plan"].(string)
	}
	if out.Reliability == "" {
		out.Reliability = contract.Observed
	}
	return &out, nil
}

var _ contract.Provider = (*OpenAI)(nil)
var _ contract.ReadsQuotas = (*OpenAI)(nil)
var _ contract.ReadsQuotasWithCode = (*OpenAI)(nil)
