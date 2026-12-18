package providers

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"agora/connector/internal/api"
	"agora/connector/internal/contract"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/zcodevault"
	"agora/shared/apiv3"
)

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

func (*Zai) WhyNot() map[string]string { return nil }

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
