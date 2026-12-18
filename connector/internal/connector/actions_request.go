package connector

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"agora/connector/internal/api"
	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

// reLevel: a reasoning level ("max", "high", "xhigh"…).
var reLevel = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)

// requestedReasoning: the reasoning level requested at spawn (parameter
// `reasoning`, set by Odea for a successor: that of the old one); "" —
// absent, null or malformed —: the tool's default. The tool validates it
// against what the model serves.
func requestedReasoning(p *pyjson.Object) string {
	v, ok := p.Get("reasoning").(string)
	if !ok {
		return ""
	}
	v = strings.TrimSpace(v)
	if !reLevel.MatchString(v) || strings.HasPrefix(v, "-") {
		return ""
	}
	return v
}

// requestedIsolation: the isolation requested at spawn (parameter
// `isolation`, set by Odea) — "worktree" or "" (none: the default, absent,
// null or malformed).
func requestedIsolation(p *pyjson.Object) string {
	if v, ok := p.Get("isolation").(string); ok && strings.TrimSpace(v) == "worktree" {
		return "worktree"
	}
	return ""
}

// positiveInt: a number (thread, message) of the parameters; 0: absent,
// null or unreadable.
func positiveInt(v any) int64 {
	if _, b := v.(bool); b {
		return 0
	}
	if n, ok := pyjson.Int(v); ok && n > 0 {
		return n
	}
	return 0
}

// ignoredMode: the `mode` parameter of a spawn coming from a server from
// before modes were removed, for the log ("": absent, null or empty). It
// never goes to the tool.
func ignoredMode(p *pyjson.Object) string {
	v := p.Get("mode")
	if v == nil {
		return ""
	}
	if m, ok := v.(string); ok {
		if m = strings.TrimSpace(m); m != "" {
			return fmt.Sprintf("%q", contract.Truncate(m, 40))
		}
		return ""
	}
	return "unreadable"
}

// strOr: `str(v or "")`.
func strOr(v any) string { return pyjson.Str(pyjson.Or(v, "")) }

// catalogModelFor checks whether model is in the tool's catalog, preferring
// MultiAccountCatalog when provider is set and falling back to ModelCatalog.
func catalogModelFor(o contract.Tool, provider, model string) bool {
	if provider != "" {
		if multi, ok := o.(contract.MultiAccountCatalog); ok {
			for _, m := range multi.CatalogModelsFor(provider) {
				if m.ID == model {
					return true
				}
			}
		}
	}
	return catalogModel(o, model)
}

// coldStartMarginFor returns the cold-start margin for a local launch when the
// target local account reports warm == false. Returns 0 for non-local accounts.
func (c *Connector) coldStartMarginFor(accountKey, provider, accountType string) time.Duration {
	if !strings.EqualFold(accountType, "local") {
		return 0
	}
	for _, x := range c.accounts() {
		if !strings.EqualFold(x.c.Type, "local") {
			continue
		}
		key := c.AccountKey(x.f, x.c)
		if accountKey != "" && key != accountKey {
			continue
		}
		if accountKey == "" && provider != "" && !strings.EqualFold(x.c.Provider, provider) {
			continue
		}
		if x.c.ColdStartMargin > 0 {
			return x.c.ColdStartMargin
		}
		if x.c.LocalStatus != nil && x.c.LocalStatus.Warm != nil && !*x.c.LocalStatus.Warm {
			return 60 * time.Second
		}
	}
	return 0
}

// catalogModel: is the model in the catalogue the tool declares now? A
// tool without a catalogue accepts no choice — Odea already knows it (it
// refuses at the request), the connector holds the same edge. A model absent
// from the list is not refused: the list of one machine is not the whole
// subscription's.
func catalogModel(o contract.Tool, model string) bool {
	cat, ok := o.(contract.ModelCatalog)
	if !ok {
		return false
	}
	for _, m := range cat.CatalogModels() {
		if m.ID == model {
			return true
		}
	}
	return false
}

func runOn(c *Connector, a *pyjson.Object) (res *pyjson.Object) {
	defer func() {
		if r := recover(); r != nil {
			res = result("failed", fmt.Sprintf("%T", r))
		}
	}()
	r, err := c.Run(a)
	if err != nil {
		return result("failed", fmt.Sprintf("%T", err))
	}
	return r
}

// handleAction: a taken action (Loop, GET /api/v3/connector/actions) → its
// report, ALWAYS (once the action is taken by this connector, only it can
// report it — abandoning it on the way would leave it `en_cours` until the
// server sweeper, for no reason if Odea becomes reachable again).
// runOn already recovers a panic during the execution of the tool;
// here, besides:
//   - an unexpected panic during the handling around it (log, access to the result) is recovered too, and reported as "échoué" rather than silencing the connector without a response;
//   - the POST of the result is replayed (reportAction) as long as a passing Odea breakdown prevents it (not on a permanent refusal: see reportAction).
//
// It does not cover one measured cause (connector never warned: the old
// connector stopped, the server's long poll took the action for an already
// dead connection; cause and fix on the server side).
func (c *Connector) handleAction(a *pyjson.Object) {
	id := pyjson.Str(a.Get("id"))
	defer func() {
		if r := recover(); r != nil {
			c.Journal(fmt.Sprintf("action %s: recovered panic (%T)", id, r))
			c.reportAction(id, result("failed", fmt.Sprintf("connector panic (%T)", r)))
		}
	}()
	c.Journal(fmt.Sprintf("action %s %s", id, pyjson.Str(a.Get("type"))))
	res := runOn(c, a)
	c.Journal(fmt.Sprintf("action %s : %s %s", id, pyjson.Str(res.Get("status")), journalDetail(res)))
	c.reportAction(id, res)
	c.WakeSessions(true)
}

// journalDetail: the detail of a result, for the log; a failure in a few
// words.
func journalDetail(res *pyjson.Object) string {
	detail := pyjson.Str(pyjson.Or(res.Get("detail"), ""))
	if pyjson.Str(res.Get("status")) == "failed" && detail != "" {
		return contract.JournalCause(detail)
	}
	return detail
}

// reportAction: POST /api/v3/connector/actions/{id}/result, replayed with an
// increasing back-off (like Loop) until it succeeds — the action is ours
// alone as long as it is `en_cours`; abandoning it at the first network
// failure would leave it en_cours forever.
func (c *Connector) reportAction(id string, res *pyjson.Object) {
	pause := time.Second
	start := time.Now()
	for {
		_, err := c.call("POST", "/api/v3/connector/actions/"+id+"/result", res)
		if err == nil {
			return
		}
		// A 4xx refusal from Odea is permanent (for example the action has
		// already been expired by the server sweeper — "already_closed_request").
		// Replaying it would change nothing: give up at once.
		var r *api.Refusal
		if errors.As(err, &r) && r.Code >= 400 && r.Code < 500 {
			c.Journal(fmt.Sprintf("action %s: report refused (%v); giving up, no retry", id, err))
			return
		}
		if time.Since(start) >= maxReportS {
			c.Journal(fmt.Sprintf("action %s: report still failing after %s (%v); giving up — server sweeper will recover it",
				id, maxReportS, err))
			return
		}
		c.Journal(fmt.Sprintf("action %s: report failed (%v); retrying in %.0f s", id, err, pause.Seconds()))
		time.Sleep(pause)
		pause = min(pause*2, 60*time.Second)
	}
}
