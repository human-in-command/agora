// The connector's actions (extracted from loops.go, which mixed actions,
// background loops and detection): `Run` handles an action read by long
// poll (`GET /api/v3/connector/actions`) — spawn, terminate, browse a folder.
package connector

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"agora/connector/internal/api"
	"agora/connector/internal/contract"
	"agora/connector/internal/incidents"
	"agora/connector/internal/machine"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/words"
)

// maxReportS: the bound of the replay of reportAction — beyond it, the
// server sweeper takes back the expired action; no point looping on it
// indefinitely on this machine (found in acceptance testing: a permanent 4xx
// — for example the action already expired by the sweeper — would otherwise
// block the action loop forever on this single report). A variable, not a
// constant: a demonstration can reduce it without waiting 10 minutes.
var maxReportS = 10 * time.Minute

// AllowedFolder follows `dossier_permis`. A linked git worktree of a
// repository that is itself allowed is allowed too, even under a hidden
// folder (Claude Code keeps its own under `.claude/worktrees/`).
func (c *Connector) AllowedFolder(folder any) (string, bool) {
	d, est := folder.(string)
	if !est {
		return "", false
	}
	if real, ok := c.allowedFolder(d); ok {
		return real, true
	}
	if !filepath.IsAbs(d) { // `C:\…` too
		return "", false
	}
	return c.allowedWorktree(machine.RealPath(d))
}

// allowedFolder: under an allowed root outside exclusions, or a declared
// repository (discovery, configuration).
func (c *Connector) allowedFolder(d string) (string, bool) {
	if r := c.Rules(); r != nil {
		if real, ok := machine.AllowedPath(d, r); ok {
			return real, true
		}
	}
	if filepath.IsAbs(d) {
		real := machine.RealPath(d)
		c.mu.Lock()
		defer c.mu.Unlock()
		for _, dep := range c.repos {
			for _, ch := range dep.paths {
				if ch == real {
					return real, true
				}
			}
		}
	}
	return "", false
}

// allowedWorktree: `reel` is a linked worktree (`.git` file, registered by
// its main repository), its main repository is allowed, and it is itself
// under a root of the machine or under that repository. Not a free pass for
// hidden folders: a hidden folder that is not a worktree stays excluded, and
// the browser (Browse) shows none of them.
//
// A subfolder of such a worktree is allowed too (a session was working in
// `…/.claude/worktrees/x/scripts`, and its successor is spawned there), if
// no component under the worktree root is excluded — what holds for a
// subfolder of an allowed repository.
func (c *Connector) allowedWorktree(real string) (string, bool) {
	if !machine.IsDir(real) {
		return "", false
	}
	root := real
	mainTree := machine.WorktreeOf(root)
	if mainTree == "" {
		// Not the root of a worktree: a subfolder of the closest working
		// tree? (a nested repository has its own: it is nobody's worktree,
		// WorktreeOf refuses it below.)
		tr := machine.WorkRoot(real)
		if tr == "" {
			return "", false
		}
		tr = machine.RealPath(tr)
		if _, inside := machine.UnderRoot(real, []string{tr}); !inside || tr == real {
			return "", false
		}
		if machine.ExcludedUnder(tr, real, c.Rules()) {
			return "", false
		}
		root = tr
		if mainTree = machine.WorktreeOf(root); mainTree == "" {
			return "", false
		}
	}
	mainTree, ok := c.allowedFolder(mainTree)
	if !ok {
		return "", false
	}
	if _, inside := machine.UnderRoot(root, []string{mainTree}); inside {
		return real, true
	}
	if r := c.Rules(); r != nil {
		if _, ok := machine.UnderRoot(root, r.Roots); ok {
			return real, true
		}
	}
	return "", false
}

func result(status string, detail any) *pyjson.Object {
	return pyjson.O("status", status, "detail", detail)
}

func reasonOf(e contract.State) string {
	if n, ok := e.(contract.No); ok {
		return n.Reason
	}
	return "non"
}

func (c *Connector) repoPath(name string, repo any) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if repo == nil {
		return ""
	}
	return c.repos[name].paths[pyjson.Str(repo)]
}

// declaredRepoPaths: the paths of the tool's declared repositories, so
// that the browser judges a folder by the repository that contains it.
func (c *Connector) declaredRepoPaths(name string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	lines := c.repos[name].detail
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		if l.Path != "" {
			out = append(out, l.Path)
		}
	}
	return out
}

func errorStatus(err error) (*pyjson.Object, bool) {
	var r *contract.Refusal
	var e *contract.Failure
	switch {
	case errors.As(err, &r):
		return refusalResult(r), true
	case errors.As(err, &e):
		return result("failed", e.Reason), true
	}
	return nil, false
}

// notApproved: the spawn was refused because its project is not approved
// (contract.RefusalRepositoryNotApproved, whatever the tool).
func notApproved(err error) bool {
	var r *contract.Refusal
	return errors.As(err, &r) && strings.HasPrefix(r.Reason, contract.RefusalRepositoryNotApproved)
}

// rereadAfterNotApproved: a spawn refused for "project not approved" may only
// race with an approval the connector has not read yet (the periodic read is
// every ConfigS). The configuration is reread at once; true when it changed,
// in which case the caller retries the spawn once. Unchanged, or unreadable:
// the refusal stands, without a retry.
func (c *Connector) rereadAfterNotApproved(id string) bool {
	change, err := c.ReadConfig()
	if err != nil {
		c.Journal(fmt.Sprintf("action %s: project not approved; configuration reread failed (%v)", id, err))
		return false
	}
	if !change {
		return false
	}
	c.mu.Lock()
	c.discoveredAt = time.Time{} // the new choices are discovered and declared again (as in Loop)
	c.mu.Unlock()
	select {
	case c.wakeup <- struct{}{}:
	default:
	}
	c.Journal(fmt.Sprintf("action %s: project not approved; configuration changed on reread, retrying the spawn once", id))
	return true
}

// Run follows `executer`: an Odea action → its result.
func (c *Connector) Run(a *pyjson.Object) (out *pyjson.Object, err error) {
	p := pyjson.Obj(a.Get("parameters"))
	if p == nil {
		p = pyjson.New()
	}
	name, _ := p.Get("tool").(string)
	o := c.tool(name)
	if o == nil || !contract.Contains(c.ServedTools(), name) {
		if c.ToolState(name) == "exclu" {
			return rejectedByOwner(name), nil
		}
		return result("rejected", "tool "+pyjson.Str(p.Get("tool"))+" not served by this machine"), nil
	}
	oc := c.toolConf(name)
	typ := pyjson.Str(a.Get("type"))
	if typ == CapBrowse {
		r := c.Rules()
		e := contract.CapabilitiesOf(c.Machine, contract.LevelMachine, contract.ScopeMachine, r)[CapBrowse]
		if _, ok := e.(contract.Yes); !ok {
			return result("unsupported", reasonOf(e)), nil
		}
		if pyjson.Truthy(p.Get("reread")) && c.Reread(true) {
			if err := c.Declare(); err != nil {
				return nil, err
			}
			r = c.Rules()
		}
		var judge func(string) bool
		if j, ok := o.(contract.ApprovalJudge); ok {
			judge = j.ApprovalJudge()
		}
		// a folder takes the value of the declared repository that contains
		// it (the deepest), like the server's `depot_a_approuver`. The
		// tool's judge only knows the path it is given.
		if judge != nil {
			declared := c.declaredRepoPaths(name)
			base := judge
			judge = func(path string) bool {
				return machine.BrowserApproved(path, declared, base)
			}
		}
		path, _ := p.Get("path").(string)
		tree, err := c.Machine.(contract.Browses).Browse(path, r, judge)
		if err != nil {
			if res, ok := errorStatus(err); ok && res.Get("status") == "rejected" {
				return res, nil
			}
			return nil, err
		}
		res := result("done", nil)
		res.Set("data", treeView(tree))
		return res, nil
	}
	e, known := c.InstallationCapabilities(name)[typ]
	if !known {
		return result("unsupported", "unknown action "+typ+" for this connector"), nil
	}
	if n, ok := e.(contract.No); ok {
		return result("rejected", n.Reason), nil
	}
	if typ == CapLaunch {
		var path string
		if pyjson.Truthy(p.Get("starter")) {
			// The starter folder of a newcomer's first thread: only on its own, and only if
			// this connector declared it can prepare it.
			if pyjson.Truthy(p.Get("folder")) || pyjson.Truthy(p.Get("repository")) {
				return result("rejected", "starter folder: a launch names either the starter folder or a project, not both"), nil
			}
			if y, ok := e.(contract.Yes); !ok || !y.HasMode(StarterMode) {
				return result("rejected", "starter folder not available for "+name+" on this machine"), nil
			}
			real, err := c.EnsureStarter()
			if err != nil {
				if res, ok := errorStatus(err); ok {
					return res, nil
				}
				return nil, err
			}
			path = real
		} else if pyjson.Truthy(p.Get("folder")) {
			ch, ok := c.AllowedFolder(p.Get("folder"))
			if !ok {
				// a vanished folder (worktree deleted before the successor)
				// is not "outside the roots": say it as it is.
				if d, _ := p.Get("folder").(string); filepath.IsAbs(d) && !machine.IsDir(d) {
					return result("rejected", "folder "+d+" missing on this machine (deleted?)"), nil
				}
				return result("rejected", "folder "+pyjson.Str(p.Get("folder"))+" outside allowed roots on this machine"), nil
			}
			path = ch
		} else {
			path = c.repoPath(name, p.Get("repository"))
			if path == "" && pyjson.Truthy(p.Get("repository")) && c.Rules() != nil {
				if c.Reread(true) {
					if err := c.Declare(); err != nil {
						return nil, err
					}
				}
				path = c.repoPath(name, p.Get("repository"))
			}
		}
		if path == "" {
			return result("rejected", "repository "+pyjson.Str(p.Get("repository"))+" not allowed on this machine"), nil
		}
		env := map[string]string{}
		eo := pyjson.Obj(oc.Get("env"))
		for _, k := range eo.Keys() {
			env[k] = pyjson.Str(eo.Get(k))
		}
		var args []string
		for _, x := range pyjson.List(oc.Get("args")) {
			s, ok := x.(string)
			if !ok {
				return result("rejected", "args: expected a list of strings"), nil
			}
			args = append(args, s)
		}
		// Remote Control is a choice of the machine (`remote_control` true
		// in its configuration), no longer a default: it notifies the user's
		// phone, and the wake-up does not need it.
		rc := false
		if oc.Has("remote_control") {
			rc = pyjson.Truthy(oc.Get("remote_control"))
		}
		bin := ""
		if v := oc.Get("binaire"); v != nil {
			bin = pyjson.Str(v)
		}
		// the requested model (absent or null: the tool's default — do not
		// read it as an omission), checked again against the catalogue of
		// the moment: Odea validated it at the request, the catalogue may
		// have changed since (like the roots: at both ends).
		provider := strings.TrimSpace(strOr(p.Get("provider")))
		accountKey := strings.TrimSpace(strOr(p.Get("account_key")))
		accountType := strings.TrimSpace(strOr(p.Get("account_type")))
		model := strings.TrimSpace(strOr(p.Get("model")))
		if model != "" {
			if _, ok := o.(contract.ModelCatalog); !ok {
				return result("rejected", "model "+model+" not in "+name+" catalog on this machine"), nil
			}
			if !catalogModelFor(o, provider, model) {
				// Odea knows it from another machine of the same subscription, or this
				// list is old: it is read again, then the tool has the last word.
				if r, ok := o.(contract.ModelsRefresher); ok {
					r.RefreshModels()
				}
				if !catalogModelFor(o, provider, model) {
					c.Journal(fmt.Sprintf("action %s: model %s not in the %s list read on this machine, the tool decides",
						pyjson.Str(a.Get("id")), model, name))
				}
			}
		}
		// no more spawn mode; that of an old server is ignored (the session
		// starts as a full agent), and said in the log.
		if m := ignoredMode(p); m != "" {
			c.Journal(fmt.Sprintf("action %s: mode %s ignored (launch modes have been removed: "+
				"session starts as full agent)", pyjson.Str(a.Get("id")), m))
		}
		requested := contract.Launch{
			Folder: path, Name: strOr(p.Get("name")), Instruction: strOr(p.Get("instruction")), Role: strOr(p.Get("role")),
			Repository: strings.TrimSpace(strOr(p.Get("repository"))),
			Permission: c.LaunchPermission(name), RemoteControl: rc,
			Env: env, Args: args, Binary: bin, Model: model,
			Reasoning:       requestedReasoning(p),
			Isolation:       requestedIsolation(p),
			Thread:          positiveInt(p.Get("thread_id")),
			BriefMsg:        positiveInt(p.Get("brief_message_id")),
			Provider:        provider,
			AccountKey:      accountKey,
			AccountType:     accountType,
			ColdStartMargin: c.coldStartMarginFor(accountKey, provider, accountType),
		}
		// the action number, which the session carries at its declaration.
		if id, ok := pyjson.Int(a.Get("id")); ok && id > 0 {
			requested.Action = id
		}
		launched, err := o.(contract.Launches).Launch(requested)
		if notApproved(err) && c.rereadAfterNotApproved(pyjson.Str(a.Get("id"))) {
			launched, err = o.(contract.Launches).Launch(requested)
		}
		if err != nil {
			incidents.Report(incidents.Incident{
				Kind:     incidents.KindWakeFailure,
				Severity: incidents.SeverityError,
				Agent:    requested.Name,
				Tool:     name,
				Message:  fmt.Sprintf("spawn failed for %s: %v", name, err),
				Details: map[string]any{
					"action_id":  requested.Action,
					"repository": requested.Repository,
				},
			})
			if res, ok := errorStatus(err); ok {
				return res, nil
			}
			return nil, err
		}
		detail := "job " + launched.Job
		if launched.SessionKey == "" {
			detail += " (session key not read: session will not join automatically)"
		}
		if launched.Approval != "" {
			detail += " ; " + launched.Approval
		}
		res := result("done", detail)
		res.Set("data", launchedData(launched))
		return res, nil
	}
	if typ == CapEffort {
		// change on the fly the reasoning level of a living session — the
		// tool key designates the target, like the terminate outside spawn.
		// The capability being "oui" (checked above), the tool implements
		// the operation; its *Refusal/*Fail (conversation not held, turn in
		// flight, level refused by the engine) come up as refuse/echoue.
		key, _ := p.Get("session_key").(string)
		if key == "" {
			return result("rejected", "missing session_key: action does not specify target session"), nil
		}
		level := requestedReasoning(p)
		if level == "" {
			return result("rejected", "reasoning effort missing or malformed (one word: low, high, max…)"), nil
		}
		s, no := o.LocalSession(contract.SessionRef{SessionKey: key, AgentType: name})
		if no != nil {
			return result("rejected", no.Reason), nil
		}
		if err := o.(contract.SetsReasoning).SetReasoning(s, level); err != nil {
			if res, ok := errorStatus(err); ok {
				return res, nil
			}
			return nil, err
		}
		return result("done", "effort "+level+" set on "+key+" (effective on next turn)"), nil
	}
	if typ == CapTerminate && pyjson.Str(words.Local(words.EndMode, p.Get("mode"))) == ModeOutsideLaunch {
		yes, _ := e.(contract.Yes)
		return c.terminateOutsideLaunch(a, p, name, o, yes)
	}
	detail, err := c.terminateAfterFlush(name, o.(contract.Terminates), p, oc)
	if err != nil {
		if res, ok := errorStatus(err); ok {
			return res, nil
		}
		return nil, err
	}
	if c.AfterTerminate != nil {
		if key, ok := p.Get("session_key").(string); ok && key != "" {
			c.AfterTerminate(name, key, "fin rendue par l'action "+pyjson.Str(a.Get("id")))
		}
	}
	res := result("done", detail)
	res.Set("data", pyjson.O("job", p.Get("job")))
	return res, nil
}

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
