// Accounts (PUT /api/v3/connector/tool-accounts): the accounts the providers detect on the
// machine, their stable key, their quotas and their push to Agora.
package connector

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/words"
	"agora/shared/apiv3"
)

// AccountKey: the stable identifier of the account at its provider; "" if it
// does not give it. No more local key `<f>:machine:<machine>` — an account
// whose identity is not read is not declared (`comptes`).
func (c *Connector) AccountKey(f contract.Provider, cpt contract.LocalAccount) string {
	return f.Identifier(cpt)
}

func (c *Connector) accountState(f contract.Provider, cpt contract.LocalAccount) string {
	key := c.AccountKey(f, cpt)
	c.mu.Lock()
	defer c.mu.Unlock()
	if key == "" {
		return "detecte"
	}
	return ChosenState(c.choices, "comptes", key)
}

// AccountItems follows `items_comptes`: the machine's accounts, except
// excluded ones.
func (c *Connector) AccountItems(read bool) []*pyjson.Object {
	items, _, _ := c.itemsAndKeys(read, false)
	return items
}

// postpone: did Agora say to wait before reading this account again?
func (c *Connector) postpone(key string, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	t, ok := c.nextOnes[key]
	return ok && now.Before(t)
}

// noteNext: the time returned by Agora for this account; absent or
// unreadable: nothing holds back the next reading.
func (c *Connector) noteNext(key string, v any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.nextOnes == nil {
		c.nextOnes = map[string]time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, pyjson.Str(v)); err == nil && pyjson.Truthy(v) {
		c.nextOnes[key] = t
	} else {
		delete(c.nextOnes, key)
	}
}

// accountsWait: until the nearest next allowed reading, if it falls before
// the normal pace (QuotasS); otherwise QuotasS.
func (c *Connector) accountsWait(now time.Time) time.Duration {
	d := time.Duration(c.QuotasS * float64(time.Second))
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, t := range c.nextOnes {
		if r := t.Sub(now); r > 0 && r < d {
			d = r
		}
	}
	return d
}

// itemsAndKeys: the pushed items and, in the same order, the key of each
// account (Agora's response follows this order). `sonde`: no account is
// read, all are pushed `differe`; the response says when to read again. In
// the probe, an account this machine would read (its time has passed) is
// pushed `demande`: Agora only gives the slot to one machine at a time;
// `demandes` counts them.
func (c *Connector) itemsAndKeys(read, probe bool) (out []*pyjson.Object, keys []string, requests int) {
	for _, x := range c.accounts() {
		currentState := c.accountState(x.f, x.c)
		if currentState == "exclu" {
			continue
		}
		key := c.AccountKey(x.f, x.c)
		states := contract.CapabilitiesOf(x.f, contract.LevelProvider, contract.ScopeAccount, x.c)
		p, a := ToOrderedDeclaration(states)
		toolList := []any{}
		for _, o := range x.c.Tools {
			toolList = append(toolList, o)
		}
		item := pyjson.O("provider", x.f.Name(), "provider_label", x.f.Label(), "label", x.c.Label,
			"type", x.c.Type, "tools", toolList, "identifier", textOrNone(x.f.Identifier(x.c)),
			"state", words.Wire(words.Inventory, currentState),
			"contract", contract.CONTRACT, "present", p, "missing", a, "quotas", []any{}, "plan", nil, "error", nil, "error_code", nil)
		if tier := resolveBillingTier(x.c, ""); tier != "" {
			item.Set("billing_tier", tier)
		}
		q := states[CapQuota]
		if n, ok := q.(contract.No); ok {
			item.Set("error", contract.Truncate(n.Reason, 300))
			code := apiv3.NormalizeQuotaReadCode(string(n.Code))
			if code == "" {
				code = apiv3.QuotaReadUnmeasured
			}
			item.Set("error_code", string(code))
			item.Set("missing_codes", pyjson.O(CapQuota, string(code)))
		} else if _, ok := q.(contract.Yes); !ok {
			item.Set("error", "quotas unreadable")
			item.Set("error_code", string(apiv3.QuotaReadUnmeasured))
		} else if read && (probe || key != "" && c.postpone(key, time.Now())) {
			// another machine (or this one) read it less than 15 min ago (30
			// for Anthropic), or a 429 makes all machines wait.
			item.Set("deferred", true)
			if probe && key != "" && !c.postpone(key, time.Now()) {
				item.Set("request", true)
				requests++
			}
		} else if read {
			read, err := readQuotas(x.f, x.c)
			var e *contract.Failure
			switch {
			case errors.As(err, &e):
				item.Set("error", contract.Truncate(e.Reason, 300))
				code := apiv3.NormalizeQuotaReadCode(string(e.Code))
				if code == "" {
					code = apiv3.QuotaReadReadFailed
				}
				item.Set("error_code", string(code))
			case err != nil:
				item.Set("error", "unreadable ("+err.Error()+")")
				item.Set("error_code", string(apiv3.QuotaReadReadFailed))
			default:
				fen := []any{}
				for _, f := range read.Windows {
					fen = append(fen, pyjson.O("scope", f.Scope, "window", words.Wire(words.Window, f.Window),
						"utilization", f.Utilization, "resets_at", textOrNone(f.ResetAt)))
				}
				item.Set("quotas", fen)
				item.Set("plan", textOrNone(read.Plan))
				if tier := resolveBillingTier(x.c, read.Plan); tier != "" {
					item.Set("billing_tier", tier)
				}
				if read.Reliability != "" {
					item.Set("reliability", read.Reliability)
				}
			}
		}
		out = append(out, item)
		keys = append(keys, key)
	}
	return out, keys, requests
}

func isFreePlan(plan string) bool {
	switch strings.ToLower(strings.TrimSpace(plan)) {
	case "free", "trial", "gratuit", "essai":
		return true
	default:
		return false
	}
}

// resolveBillingTier determines the wire billing_tier ("local", "free", "paid")
// from an account's explicit tier, its type, or a free/trial plan name (either
// read from quotas or cached in account Conf). Returns "" when unclassified so
// the server keeps its default or any owner-assigned tier.
func resolveBillingTier(acc contract.LocalAccount, plan string) string {
	switch strings.ToLower(strings.TrimSpace(acc.BillingTier)) {
	case "local":
		return "local"
	case "free":
		return "free"
	case "paid":
		return "paid"
	}
	if strings.ToLower(strings.TrimSpace(acc.Type)) == "local" {
		return "local"
	}
	if isFreePlan(plan) {
		return "free"
	}
	if confPlan, _ := acc.Conf["plan"].(string); isFreePlan(confPlan) {
		return "free"
	}
	return ""
}

func readQuotas(f contract.Provider, cpt contract.LocalAccount) (q *contract.Quotas, err error) {
	defer func() {
		if r := recover(); r != nil {
			q, err = nil, fmt.Errorf("%T", r)
		}
	}()
	q, err = f.(contract.ReadsQuotas).ReadQuotas(cpt)
	if err != nil {
		var e *contract.Failure
		if !errors.As(err, &e) {
			return nil, fmt.Errorf("%T", err)
		}
	}
	return q, err
}

// PushAccounts follows `pousser_comptes`: ALL the accounts read on the
// machine. Before reading an account whose time has passed, the machine asks
// first (a probe: the same push without reading anything); it only reads the
// accounts whose slot Agora gives it. Before, Agora returned the same time
// to all machines and each one read at that time (observed: two machines,
// two 429 within 11 s). At startup, the machine knows nothing: everything is
// asked (it used to read right away, despite the shared back-off).
func (c *Connector) PushAccounts() error {
	items, keys, requests := c.itemsAndKeys(true, true)
	if requests > 0 {
		if err := c.sendAccounts(items, keys, true); err != nil {
			return err
		}
	}
	items, keys, _ = c.itemsAndKeys(true, false)
	return c.sendAccounts(items, keys, false)
}

// sendAccounts: the push and the reading of the response; a probe writes
// nothing to the log (the push that reads follows at once).
func (c *Connector) sendAccounts(items []*pyjson.Object, keys []string, probe bool) error {
	l := make([]any, len(items))
	for i, x := range items {
		l[i] = x
	}
	r, err := c.call("PUT", "/api/v3/connector/tool-accounts", pyjson.O("tool_accounts", l))
	if err != nil {
		return err
	}
	rep := pyjson.List(pyjson.Obj(r).Get("tool_accounts"))
	if len(rep) == len(keys) {
		// when to read each account again (an older Agora: nothing).
		for i, x := range rep {
			if keys[i] != "" {
				c.noteNext(keys[i], pyjson.Obj(x).Get("next_read_at"))
			}
		}
	}
	if probe {
		return nil
	}
	if len(rep) == 0 {
		rep = l
	}
	var b []string
	for i, x := range rep {
		o := pyjson.Obj(x)
		switch {
		case i < len(items) && pyjson.Truthy(items[i].Get("deferred")):
			b = append(b, pyjson.Str(o.Get("provider"))+" deferred (read recently, or shared backoff)")
		case pyjson.Truthy(o.Get("ignored")):
			b = append(b, pyjson.Str(o.Get("provider"))+" skipped ("+pyjson.Str(o.Get("ignored"))+")")
		case pyjson.Truthy(o.Get("error")):
			prov := pyjson.Str(o.Get("provider"))
			b = append(b, accountErrorText(prov, pyjson.Str(o.Get("error")), c.alreadyProbed(prov)))
		default:
			c.alreadyProbed(pyjson.Str(o.Get("provider")))
			b = append(b, fmt.Sprintf("%s %d window(s)", pyjson.Str(o.Get("provider")), len(pyjson.List(o.Get("quotas")))))
		}
	}
	if len(b) == 0 {
		c.Journal("accounts: none")
	} else {
		c.Journal("accounts: " + strings.Join(b, ", "))
	}
	return nil
}

// accountErrorText: the log line of an unreadable account. At the first
// probe of a provider, a 401 is often the tool's token being renewed:
// "première sonde refusée, nouvel essai…", instead of the most alarming
// message of the log. From the second on, a lasting failure keeps its full
// message.
func accountErrorText(provider, errorValue string, alreadyProbed bool) string {
	if !alreadyProbed && strings.Contains(errorValue, "(401)") {
		return provider + ": first probe refused (401), retrying…"
	}
	return provider + " unavailable (" + errorValue + ")"
}

// alreadyProbed: has this provider already been probed by this service? Set at
// the call.
func (c *Connector) alreadyProbed(provider string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.probes == nil {
		c.probes = map[string]bool{}
	}
	already := c.probes[provider]
	c.probes[provider] = true
	return already
}

// DetectedAccount: an account of the machine, for the installation: its key as
// the connector pushes it (never shown), and its masked identifier
// (showable).
type DetectedAccount struct {
	Provider, ProviderLabel, Label string
	Key, Mask                      string
}

// DetectedAccounts: the machine's accounts and their key. `machineName` is no
// longer used (no account without a stable identifier is declared).
func (c *Connector) DetectedAccounts(machineName string) []DetectedAccount {
	var out []DetectedAccount
	for _, x := range c.accounts() {
		id := x.f.Identifier(x.c)
		key := id
		mask, _ := Hide(id).(string)
		if mask == "" {
			mask = "local to this machine"
		}
		out = append(out, DetectedAccount{Provider: x.f.Name(), ProviderLabel: x.f.Label(),
			Label: x.c.Label, Key: key, Mask: mask})
	}
	return out
}

// ReportOutOfCredit: called by an adapter (zcode, claude, gemini) as soon
// as a 429 / exhausted plan is observed directly. Deduplicates by provider
// (at most one call every 2 min) and warns the server (`POST
// /api/v3/connector/out-of-credit`) in a non-blocking goroutine.
func (c *Connector) ReportOutOfCredit(provider, window string, resumed time.Time, detail string) {
	c.tokenMu.RLock()
	j := c.token
	c.tokenMu.RUnlock()
	if provider == "" || j == "" {
		return
	}
	if window == "" {
		window = "5h"
	}
	now := time.Now()
	c.mu.Lock()
	if c.reportedPlans == nil {
		c.reportedPlans = map[string]time.Time{}
	}
	if before, ok := c.reportedPlans[provider]; ok && now.Sub(before) < 2*time.Minute {
		c.mu.Unlock()
		return
	}
	c.reportedPlans[provider] = now
	c.mu.Unlock()

	body := pyjson.O("provider", provider, "window", words.Wire(words.Window, window))
	if !resumed.IsZero() {
		body.Set("resumes_at", resumed.UTC().Format(time.RFC3339))
	}
	if detail != "" {
		body.Set("detail", contract.Prefix(detail, 200))
	}
	go func() {
		if _, err := c.call("POST", "/api/v3/connector/out-of-credit", body); err != nil {
			c.Journal(fmt.Sprintf("%s credit exhausted: report to Agora refused (%v)", provider, err))
			return
		}
		c.Journal(fmt.Sprintf("%s credit exhausted (%s) reported to Agora", provider, window))
	}()
}
