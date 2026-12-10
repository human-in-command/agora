package operations

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"agora/connector/internal/api"
	"agora/connector/internal/cmdusage"
	"agora/connector/internal/contract"
	"agora/connector/internal/grammar"
	"agora/connector/internal/local"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/state"
	"agora/connector/internal/words"
)

// Version: the version of the local socket (`agora_local.VERSION`).
const Version = "1"

// Settings (agora_local.py).
const (
	FreshSessionsS  = 5 * time.Second
	SessionsRereadS = 1 * time.Second
	CallS           = 30 * time.Second // timeout of a call to Agora
)

// APICall: Agora's API with the machine's token; `session`: 0 for none.
type APICall func(method, path string, body any, session int64) (any, error)

// Signal: a hook shim signal (`start`, `off`…), (signal, peer pid) →
// the response.
type Signal func(signal any, pid int, aPID bool) (*pyjson.Object, error)

// Service: what the handling of a command needs (formerly the fields of
// `ServeurLocal`).
type Service struct {
	API     APICall
	// APIWithAlias: like API, passing the legacy alias name for X-Agora-Alias.
	APIWithAlias func(alias, method, path string, body any, session int64) (any, error)
	Machine      contract.Machine
	Tools        []contract.Tool
	Grammar      *grammar.Grammar
	Journal      func(string)
	// ToolState: the state the user chose for the tool (`exclu`: refused).
	ToolState func(tool string) string
	Signals   map[string]Signal
	// Download: abinary GET on behalf of a session (`agora attachment`); nil:
	// the command answers that it is unavailable.
	Download          func(path string, session int64) (*api.File, error)
	DownloadWithAlias func(alias, path string, session int64) (*api.File, error)
	// Deposit: abinary POST on behalf of a session (`agora attach`); nil:
	// the command answers that it is unavailable.
	Deposit          func(path string, bytesList []byte, session int64) (any, error)
	DepositWithAlias func(alias, path string, bytesList []byte, session int64) (any, error)
	// BinaryVersion: the version of the binary, said by the ping in
	// "version" ("": nothing, the response of the Python witness).
	// "connector" remains the version of the local socket (0.1.39 had read
	// it as that of the binary).
	BinaryVersion string
	// Wakeup: the wake-up (and permissions) lines the connector would say
	// about this session now — `agora welcome` adds them, like the hook; nil:
	// nothing.
	Wakeup func(session int64) []string
	// FrenchUse: the file counting the French command words still typed
	// ("": not counted).
	FrenchUse string
	// BlockVersionsFile: path to persist per-session block version cache
	// ("": in-memory only).
	BlockVersionsFile string
	// Usage: the totals of the commands served (nil: not counted).
	Usage *cmdusage.Collector

	mu         sync.Mutex
	sessions   []*pyjson.Object
	sessionsAt time.Time
	blockCache *BlockVersionCache
}

func (sv *Service) versionsCache() *BlockVersionCache {
	sv.mu.Lock()
	defer sv.mu.Unlock()
	if sv.blockCache == nil {
		sv.blockCache = NewBlockVersionCache(sv.BlockVersionsFile)
	}
	return sv.blockCache
}

// legacyAliasInfo returns the X-Agora-Alias header value and stderr hint line
// for retired document/file commands.
func legacyAliasInfo(name string, args map[string]any) (aliasName, hint string) {
	op, _ := args["operation"].(string)
	switch name {
	case "deposit":
		if args["replaces"] != nil {
			return "deposit", "→ new name: agora doc edit <thread> <n>"
		}
		return "deposit", "→ new name: agora doc new <thread> \"<title>\" --ready"
	case "documents":
		return "documents", "→ new name: agora doc <thread>"
	case "document":
		return "document", "→ new name: agora doc <thread> <n>"
	case "deck", "travail":
		switch op {
		case "open":
			return name, "→ new name: agora doc new <thread> \"<title>\" --ready"
		case "list":
			return name, "→ new name: agora doc <thread>"
		default:
			return name, "→ new name: agora doc <thread> <n>"
		}
	case "block":
		switch op {
		case "add":
			return "block", "→ new name: agora doc add <thread> <n>"
		case "edit":
			return "block", "→ new name: agora doc edit <thread> <n>.<block>"
		case "read":
			return "block", "→ new name: agora doc <thread> <n>.<block>"
		case "archive":
			return "block", "→ new name: agora doc archive <thread> <n>.<block>"
		case "restore":
			return "block", "→ new name: agora doc restore <thread> <n>.<block>"
		case "remark", "resolve", "reopen":
			return "block", "→ new name: agora doc reply <thread> <n>.<block>"
		case "propose":
			return "", ""
		default:
			return "block", "→ new name: agora doc"
		}
	case "attach":
		return "attach", "→ new name: agora write <thread> --file <path> + text"
	case "attachment":
		return "attachment", "→ new name: agora file <thread> <n>"
	case "archive-file", "delete-file":
		return name, "→ new name: agora doc archive / agora file archive"
	case "restore-file":
		return "restore-file", "→ new name: agora doc restore / agora file restore"
	case "archive-document":
		return "archive-document", "→ new name: agora doc archive <thread> <n>"
	case "restore-document":
		return "restore-document", "→ new name: agora doc restore <thread> <n>"
	case "pin-document":
		return "pin-document", "→ new name: agora doc pin <thread> <n>"
	case "unpin-document":
		return "unpin-document", "→ new name: agora doc unpin <thread> <n>"
	case "display":
		return "display", "→ new name: agora doc"
	default:
		return "", ""
	}
}

func (sv *Service) journal(m string) {
	if sv.Journal != nil {
		sv.Journal(m)
	}
}

// Sessions follows `ServeurLocal.sessions`: the machine's open sessions,
// kept if younger than `fraiches`.
func (sv *Service) Sessions(freshList time.Duration) ([]*pyjson.Object, error) {
	sv.mu.Lock()
	if !sv.sessionsAt.IsZero() && time.Since(sv.sessionsAt) <= freshList {
		s := sv.sessions
		sv.mu.Unlock()
		return s, nil
	}
	sv.mu.Unlock()
	r, err := sv.API("GET", "/api/v3/connector/sessions", nil, 0)
	if err != nil {
		return nil, err
	}
	var readOnes []*pyjson.Object
	for _, x := range iterable(pyjson.Or(pyjson.Obj(orElse(r)).Get("sessions"), []any{})) {
		if o := pyjson.Obj(x); o != nil {
			readOnes = append(readOnes, o)
		}
	}
	sv.mu.Lock()
	sv.sessions, sv.sessionsAt = readOnes, time.Now()
	sv.mu.Unlock()
	return readOnes, nil
}

// Identifier follows `ServeurLocal.identifier`: the list of sessions is read
// again once before refusing (a session just declared).
func (sv *Service) Identifier(pid int, aPID bool, hints map[string]string, explicit string) (*local.Identification, error) {
	var asc []int
	if aPID {
		asc = local.Ancestry(sv.Machine, pid, local.MaxAncestry)
	}
	proc := local.ToolProcesses(sv.Tools)
	sessions, err := sv.Sessions(FreshSessionsS)
	if err != nil {
		return nil, err
	}
	id, err := local.Pick(asc, proc, sessions, sv.Tools, hints, explicit)
	var rl *local.LocalRefusal
	if errors.As(err, &rl) {
		sessions, err = sv.Sessions(SessionsRereadS)
		if err != nil {
			return nil, err
		}
		return local.Pick(asc, proc, sessions, sv.Tools, hints, explicit)
	}
	return id, err
}

func (sv *Service) rep(code int, output string, notes []string) *pyjson.Object {
	n := make([]any, len(notes))
	for i, x := range notes {
		n[i] = x
	}
	return pyjson.O("v", sv.Grammar.Protocol, "code", code, "output", output, "notes", n)
}

// Hint follows `_indice`: what Agora says in routes, said again as a
// command. The thread without a goal is no longer a refusal on Agora's side
// (a reminder, printed by Reminders): only the unread messages remain.
func Hint(e *api.Refusal, args map[string]any) string {
	thread, ok := args["thread"]
	if !ok || thread == nil {
		return ""
	}
	if e.ErrorName == "not_received" {
		return " (agora read " + pyjson.Str(thread) + " --new, then write again)"
	}
	return ""
}

func typeLabel(err error) string {
	var eg *OperationError
	if errors.As(err, &eg) {
		return eg.Type
	}
	return fmt.Sprintf("%T", err)
}

// Handle follows `ServeurLocal.traiter`: a request of the command → `{v,
// code, output, notes}`. Does not panic.
func (sv *Service) Handle(req any, pid int, aPID bool) (out *pyjson.Object) {
	u, start := &use{}, time.Now()
	out = sv.handle(req, pid, aPID, u)
	sv.count(u, out, time.Since(start))
	return out
}

func (sv *Service) handle(req any, pid int, aPID bool, u *use) (out *pyjson.Object) {
	g := sv.Grammar
	m, ok := req.(map[string]any)
	if !ok {
		return sv.rep(grammar.USAGE, "usage: unreadable request (a JSON object is expected)", nil)
	}
	if !pyjson.Equal(m["v"], int64(g.Protocol)) {
		return sv.rep(grammar.REFUSAL, fmt.Sprintf("refusal version: the command speaks protocol %s, "+
			"the connector %d → wait for both to update (next session start), or run agora install again",
			pyjson.Repr(m["v"]), g.Protocol), nil)
	}
	name, _ := m["command"].(string)
	if name == "ping" {
		r := sv.rep(grammar.OK, "pong", nil)
		r.Set("connector", Version)
		if sv.BinaryVersion != "" {
			r.Set("version", sv.BinaryVersion)
		}
		var sig []any
		for _, k := range sortedList(sv.Signals) {
			sig = append(sig, k)
		}
		if sig == nil {
			sig = []any{}
		}
		r.Set("signals", sig)
		return r
	}
	if f, ok := sv.Signals[name]; ok && name != "" {
		return sv.signal(name, f, m["signal"], pid, aPID)
	}
	if g.Resolve(name) == "help" {
		cmd := ""
		if a, ok := m["args"].(map[string]any); ok {
			if c, ok := a["command"].(string); ok {
				cmd = c
			}
		}
		t, err := g.Help(cmd)
		if err != nil {
			return sv.rep(grammar.USAGE, usageLine(err), nil)
		}
		return sv.rep(grammar.OK, strings.TrimRight(t, "\n"), nil)
	}
	shownName := name
	if _, ok := m["command"].(string); !ok {
		shownName = pyjson.Str(m["command"])
	}
	u.command = commandName(g, name)
	args, err := g.Validate(shownName, m["args"])
	if err != nil {
		return sv.rep(grammar.USAGE, usageLine(err), nil)
	}
	if u.command == "projects" {
		op, _ := args["operation"].(string)
		u.command = projectsUsage(op)
	}
	cmd := g.Command(name)
	if sv.FrenchUse != "" {
		var words []string
		if list, ok := m["french"].([]any); ok && len(list) <= 20 {
			for _, x := range list {
				if w, ok := x.(string); ok && len(w) <= 40 {
					words = append(words, w)
				}
			}
		}
		state.CountFrench(sv.FrenchUse, words)
	}
	var text *string
	if t, present := m["body"]; present && t != nil {
		ts, ok := t.(string)
		if !ok || len(ts) > g.Limits.MaxText {
			return sv.rep(grammar.USAGE, fmt.Sprintf("usage: unreadable or too long a text (%d bytes at most)", g.Limits.MaxText), nil)
		}
		text = &ts
	}
	if cmd.Text == "requis" && (text == nil || local.StripPy(*text) == "") {
		return sv.rep(grammar.USAGE, "usage: "+cmd.NameText+" expected on standard input → agora "+cmd.Name+" … <<'EOF' … EOF", nil)
	}
	hints := map[string]string{}
	if rawOnes, ok := m["hints"].(map[string]any); ok {
		for _, k := range g.Hints {
			v, ok := rawOnes[k]
			if !ok {
				continue
			}
			var sv string
			switch x := v.(type) {
			case string:
				sv = x
			default:
				if n, ok := pyjson.Int(x); ok && !isBool(x) {
					sv = fmt.Sprint(n)
				} else {
					continue
				}
			}
			if local.StripPy(sv) != "" {
				hints[k] = sv
			}
		}
	}
	explicit, _ := m["session"].(string)
	ident, err := sv.Identifier(pid, aPID, hints, explicit)
	if err != nil {
		u.err = err
		var rl *local.LocalRefusal
		var ra *api.Refusal
		var inj *api.Unreachable
		switch {
		case errors.As(err, &rl):
			parentDiag := ""
			if rl.Code == "unknown_session" {
				ppid, comm, ok := parentProcessInfo(sv.Machine, pid, aPID)
				parentDiag = formatParentDiagnostic(ppid, comm, ok)
			}
			sv.journal(fmt.Sprintf("command %s refused: %s (pid %s%s)", name, rl.Code, pidText(pid, aPID), parentDiag))
			return sv.rep(grammar.REFUSAL, rl.Line(), nil)
		case errors.As(err, &ra):
			return sv.rep(grammar.REFUSAL, AgoraRefusal(ra), nil)
		case errors.As(err, &inj):
			return sv.rep(grammar.REFUSAL, "refusal agora_unreachable: "+inj.Error()+" → retry in a minute", nil)
		}
		return sv.rep(grammar.REFUSAL, "refusal connector_error: "+typeLabel(err)+" in \""+name+"\" → retry; if it comes back, tell the machine's owner", nil)
	}
	u.session = ident.SessionID
	if sv.ToolState != nil && ident.AgentType != "" && sv.ToolState(ident.AgentType) == "exclu" {
		u.slug = "excluded_tool"
		sv.journal(fmt.Sprintf("command %s refused: tool %s excluded", name, ident.AgentType))
		return sv.rep(grammar.REFUSAL, "refusal excluded_tool: "+ident.AgentType+" is excluded by the owner on this "+
			"machine (Machines view of Agora): its sessions are not served → "+
			"nothing to do here; the owner can confirm it in the Machines view", nil)
	}
	notes := append([]string(nil), ident.Notes...)
	if ident.Source != "ascendance" {
		notes = append(notes, "session "+ident.SessionName()+" recognized by "+ident.Detail)
	}
	for _, n := range ident.Notes {
		sv.journal(fmt.Sprintf("identification: session %d, discrepancy: %s", ident.SessionID, n))
	}
	aliasName, aliasHint := legacyAliasInfo(name, args)
	if aliasHint != "" {
		notes = append(notes, aliasHint)
	}
	gs := NewOnes(func(meth, path string, body any) (any, error) {
		if aliasName != "" && sv.APIWithAlias != nil {
			return sv.APIWithAlias(aliasName, meth, path, body, ident.SessionID)
		}
		return sv.API(meth, path, body, ident.SessionID)
	}, ident, g)
	gs.blockCache = sv.versionsCache()
	if sv.Download != nil || sv.DownloadWithAlias != nil {
		gs.download = func(path string) (*api.File, error) {
			if aliasName != "" && sv.DownloadWithAlias != nil {
				return sv.DownloadWithAlias(aliasName, path, ident.SessionID)
			}
			if sv.Download != nil {
				return sv.Download(path, ident.SessionID)
			}
			return sv.DownloadWithAlias("", path, ident.SessionID)
		}
	}
	if sv.Deposit != nil || sv.DepositWithAlias != nil {
		gs.depositFile = func(path string, bytesList []byte) (any, error) {
			if aliasName != "" && sv.DepositWithAlias != nil {
				return sv.DepositWithAlias(aliasName, path, bytesList, ident.SessionID)
			}
			if sv.Deposit != nil {
				return sv.Deposit(path, bytesList, ident.SessionID)
			}
			return sv.DepositWithAlias("", path, bytesList, ident.SessionID)
		}
	}
	if sv.Wakeup != nil {
		gs.wakeupLines = func() []string { return sv.Wakeup(ident.SessionID) }
	}
	if len(sv.Tools) > 0 {
		gs.localMetric = func() (bool, *pyjson.Object) { return sv.localMetricOf(ident) }
	}
	// the command's temporary folder (its own, not the connector's), where
	// `agora file` / `agora attachment` writes by default.
	if t, ok := m["tmp"].(string); ok && (name == "attachment" || name == "file") {
		args[TempKey] = t
	}
	f := Table[name]
	if f == nil {
		u.slug = "connector_error"
		return sv.rep(grammar.REFUSAL, "refusal connector_error: AttributeError in \""+name+"\" → "+
			"retry; if it comes back, tell the machine's owner", notes)
	}
	s, err := call(f, gs, A(args), text)
	if err != nil {
		u.err = err
		var rl *local.LocalRefusal
		var ra *api.Refusal
		var inj *api.Unreachable
		switch {
		case errors.As(err, &rl):
			if rl.Code == "usage" {
				return sv.rep(grammar.USAGE, "usage: "+rl.Why+" → "+rl.WhatToDo, notes)
			}
			return sv.rep(grammar.REFUSAL, rl.Line(), notes)
		case errors.As(err, &ra):
			sv.journal(fmt.Sprintf("command %s session %d: refusal %s", name, ident.SessionID, ra.ErrorName))
			return sv.rep(grammar.REFUSAL, AgoraRefusal(ra)+Hint(ra, args), notes)
		case errors.As(err, &inj):
			return sv.rep(grammar.REFUSAL, "refusal agora_unreachable: "+inj.Error()+" → retry in a minute; "+
				"if it does not come back, tell the machine's owner outside Agora", notes)
		}
		sv.journal(fmt.Sprintf("command %s: error %s", name, typeLabel(err)))
		return sv.rep(grammar.REFUSAL, "refusal connector_error: "+typeLabel(err)+" in \""+name+"\" → "+
			"retry; if it comes back, tell the machine's owner", notes)
	}
	what := "refusal"
	if s.Code == grammar.OK {
		what = "ok"
	}
	sv.journal(fmt.Sprintf("command %s session %d (%s): %s", name, ident.SessionID, ident.Source, what))
	return sv.rep(s.Code, s.Output(pyjson.Truthy(m["json"])), notes)
}

// call: an operation, a panic becoming an error (a broken operation does
// not cut the connector).
func call(f action, g *Operations, a A, text *string) (s Output, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = &OperationError{fmt.Sprintf("%T", r)}
		}
	}()
	return f(g, a, text)
}

func (sv *Service) signal(name string, f Signal, sig any, pid int, aPID bool) (out *pyjson.Object) {
	defer func() {
		if r := recover(); r != nil {
			sv.journal(fmt.Sprintf("signal %s: error %T", name, r))
			out = sv.rep(grammar.REFUSAL, fmt.Sprintf("refusal connector_error: %T in the signal \"%s\"", r, name), nil)
		}
	}()
	r, err := f(sig, pid, aPID)
	if err != nil {
		sv.journal(fmt.Sprintf("signal %s: error %s", name, typeLabel(err)))
		return sv.rep(grammar.REFUSAL, "refusal connector_error: "+typeLabel(err)+" in the signal \""+name+"\"", nil)
	}
	if r == nil {
		r = pyjson.New()
	}
	code := grammar.REFUSAL
	if n, ok := pyjson.IntValue(r.Get("code")); ok && !isBool(r.Get("code")) {
		code = n
	}
	output := ""
	if r.Has("output") {
		output = pyjson.Str(r.Get("output"))
	}
	out = sv.rep(code, output, nil)
	for _, k := range r.Keys() {
		if k != "code" && k != "output" {
			out.Set(k, r.Get(k))
		}
	}
	return out
}

func isBool(v any) bool { _, ok := v.(bool); return ok }

func pidText(pid int, aPID bool) string {
	if !aPID {
		return "None"
	}
	return fmt.Sprint(pid)
}

func usageLine(err error) string {
	var had *grammar.UsageError
	if errors.As(err, &had) {
		return had.Line()
	}
	return "usage: " + err.Error() + " → agora help"
}

func sortedList(m map[string]Signal) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// localMetricOf: when the Agora server has not yet received the first
// periodic reading of a freshly started session, queries the machine's local
// adapter directly (`contract.ReadsContext`) to serve its share of context
// right away if it already exists, or to say that it is only waiting for the
// first step (`canMeasure = true`).
func (sv *Service) localMetricOf(ident *local.Identification) (bool, *pyjson.Object) {
	if ident == nil || ident.AgentType == "" {
		return false, nil
	}
	var tool contract.Tool
	for _, o := range sv.Tools {
		if o.Name() == ident.AgentType {
			tool = o
			break
		}
	}
	lc, ok := tool.(contract.ReadsContext)
	if !ok {
		return false, nil
	}
	sessions, err := sv.Sessions(FreshSessionsS)
	if err != nil {
		return true, nil
	}
	var line *pyjson.Object
	for _, s := range sessions {
		if n, ok := pyjson.Int(s.Get("session_id")); ok && n == ident.SessionID {
			line = s
			break
		}
	}
	if line == nil {
		if sessions, err = sv.Sessions(SessionsRereadS); err == nil {
			for _, s := range sessions {
				if n, ok := pyjson.Int(s.Get("session_id")); ok && n == ident.SessionID {
					line = s
					break
				}
			}
		}
	}
	if line == nil {
		return true, nil
	}
	key, _ := line.Get("session_key").(string)
	sid := ident.SessionID
	ref := contract.SessionRef{SessionKey: key, AgentType: ident.AgentType, SessionID: &sid}
	if n, ok := pyjson.IntValue(line.Get("pid")); ok {
		p := n
		ref.PID = &p
	}
	var sl *contract.LocalSession
	var no *contract.No
	if ro, ok := tool.(contract.OpenableRegistry); ok {
		sl, no = ro.LocalSessionWithRegistry(ref, ro.OpenRegistry())
	} else {
		sl, no = tool.LocalSession(ref)
	}
	if no != nil || sl == nil {
		return false, nil
	}
	if lc.ReadContextCondition(sl) != "" {
		return false, nil
	}
	cx, err := lc.ReadContext(sl)
	if err != nil {
		return true, pyjson.O("state", words.Wire(words.MetricState, contract.FailureState), "reason", err.Error())
	}
	if cx == nil {
		return true, nil
	}
	if cx.State == contract.FailureState {
		return true, pyjson.O("state", words.Wire(words.MetricState, contract.FailureState), "reason", cx.Reason)
	}
	if cx.Used <= 0 {
		return true, nil
	}
	out := pyjson.O("context_used", cx.Used)
	if cx.Nature != "" {
		out.Set("nature", words.Wire(words.MetricNature, string(cx.Nature)))
	}
	var model string
	if lm, ok := tool.(contract.ReadsModel); ok && lm.ReadModelCondition(sl) == "" {
		model, _ = lm.ReadModel(sl)
		if model != "" {
			out.Set("model", model)
		}
	}
	window := cx.Max
	if window <= 0 && model != "" {
		if cm, ok := tool.(contract.ModelCatalog); ok {
			for _, mc := range cm.CatalogModels() {
				if mc.ID == model && mc.Window > 0 {
					window = int64(mc.Window)
					break
				}
			}
		}
	}
	if window > 0 {
		out.Set("context_max", window)
		if cx.Nature != contract.NatureCumulative {
			pct := int64(math.Round(float64(cx.Used) * 100.0 / float64(window)))
			out.Set("percent", pct)
		}
	}
	return true, out
}
