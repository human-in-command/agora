// The machine operations: postes, lancer, terminer.
package operations

import (
	"fmt"
	"net/url"
	"strings"

	"agora/connector/internal/pyjson"
	"agora/connector/internal/words"
)

// -- machines --

func (g *Operations) machines(a A, _ *string) (Output, error) {
	r, raw, err := g.get("/api/v3/machines")
	if err != nil {
		return Output{}, err
	}
	withModels := a.b("models")
	// The served version, to say "en retard" of a machine when it has no
	// binary for its platform. Asked at the first machine: without a
	// machine, no alert is possible (and the Python witness of the empty
	// operation keeps its single call). Nothing published (the call fails):
	// no alert.
	var served *pyjson.Object
	servedOnRequest := false
	var lines []string
	for _, x := range iterable(pyjson.Or(pyjson.Or(r.Get("machines"), r.Get("items")), []any{})) {
		p := pyjson.Obj(x)
		if p == nil {
			continue
		}
		sy := pyjson.Obj(orElse(p.Get("system")))
		var currentState string
		if co := pyjson.Obj(p.Get("connector")); co != nil {
			currentState = "connector v" + s(co.Get("version")) + " "
			if pyjson.Truthy(co.Get("alive")) {
				currentState += "alive"
			} else {
				currentState += "silent"
			}
		} else {
			currentState = "no connector"
		}
		if !servedOnRequest {
			served, _, _ = g.get("/api/v3/onboarding/agora/versions")
			servedOnRequest = true
		}
		if note := Late(served, TargetOf(sy), s(p.Get("machine"))); note != "" {
			currentState += " · behind: " + note
		}
		var tools, models []string
		for _, y := range iterable(pyjson.Or(p.Get("installations"), []any{})) {
			i := pyjson.Obj(y)
			if i == nil {
				continue
			}
			o := strings.TrimFunc(s(i.Get("tool"))+" "+s(pyjson.Or(i.Get("version"), "")), pyjson.PySpace)
			if pyjson.Truthy(i.Get("state")) && !pyjson.Equal(i.Get("state"), "confirmed") {
				o += " (" + s(words.Wire(words.Inventory, i.Get("state"))) + ")"
			}
			tools = append(tools, o)
			if m := ModelLine(i); m != "" {
				models = append(models, "  "+s(i.Get("tool"))+" · "+m)
				if withModels {
					models = append(models, ModelCatalogLines(i)...)
				}
			}
		}
		l := s(p.Get("machine"))
		if sy != nil && pyjson.Truthy(sy.Get("os")) {
			l += strings.TrimRight(" ("+s(sy.Get("os"))+" "+s(pyjson.Or(sy.Get("version"), "")), " )") + ")"
		}
		ol := strings.Join(tools, ", ")
		if ol == "" {
			ol = "none"
		}
		l += " · " + currentState + " · tools: " + ol
		l += fmt.Sprintf(" · %d session(s)", len(iterable(pyjson.Or(p.Get("sessions"), []any{}))))
		lines = append(lines, l)
		lines = append(lines, models...)
	}
	t := attached(lines)
	if t == "" {
		t = "no machines"
	}
	return Output{Text: t, Raw: raw}, nil
}

// TargetOf: the target of a machine from its declared system
// ("windows-amd64"); "" if the os or the arch is missing. The declared
// system mixes vocabularies (the arch of a Linux comes from uname: "x86_64",
// "aarch64"; the targets and Windows say "amd64", "arm64"): we bring it back
// to GOOS-GOARCH, like the connector's machine.BuildTarget.
func TargetOf(sy *pyjson.Object) string {
	if sy == nil || !pyjson.Truthy(sy.Get("os")) || !pyjson.Truthy(sy.Get("arch")) {
		return ""
	}
	os := strings.ToLower(s(sy.Get("os")))
	arch := ""
	switch strings.ToLower(s(sy.Get("arch"))) {
	case "amd64", "x86_64":
		arch = "amd64"
	case "arm64", "aarch64":
		arch = "arm64"
	}
	if os == "" || arch == "" {
		return ""
	}
	return os + "-" + arch
}

// Late: "pas de binaire <target> en <version>" when the served version
// has no binary for a machine's platform — on condition that the version is
// meant for it (without a `machines` list, or with its machine in it: a
// version first set for one server does not concern a Windows machine). The
// incident behind it: four releases without a Windows binary, a Windows
// machine stuck on an old one without anything saying so.
func Late(served *pyjson.Object, target, machine string) string {
	if served == nil || target == "" || !pyjson.Truthy(served.Get("version")) {
		return ""
	}
	v := s(served.Get("version"))
	if served.Has("machines") {
		inside := false
		for _, x := range iterable(served.Get("machines")) {
			if s(x) == machine {
				inside = true
				break
			}
		}
		if !inside {
			return ""
		}
	}
	if cibles := pyjson.Obj(served.Get("targets")); cibles != nil && cibles.Has(target) {
		return ""
	}
	return "no " + target + " binary in " + v
}

// ModelLine: the model that leaves without --model on an installation
// that spawns — `agora_model` (Agora's default, set by the server if it is
// in the catalogue), otherwise the `default` entry of the declared catalogue
// (the tool's default). "": the installation does not spawn.
func ModelLine(i *pyjson.Object) string {
	launch := pyjson.Obj(pyjson.Obj(orElse(i.Get("capabilities"))).Get("agora/host.session.spawn"))
	if launch == nil || !pyjson.Equal(launch.Get("state"), "yes") {
		return ""
	}
	tool := "not declared"
	for _, x := range iterable(pyjson.Or(pyjson.Obj(orElse(i.Get("declaration"))).Get("models"), []any{})) {
		if e := pyjson.Obj(x); e != nil && pyjson.Truthy(e.Get("default")) && pyjson.Truthy(e.Get("id")) {
			tool = s(e.Get("id"))
			break
		}
	}
	if pyjson.Truthy(i.Get("agora_model")) {
		return "model without --model: " + s(i.Get("agora_model")) + " (Agora default); tool default: " + tool
	}
	return "model without --model: " + tool + " (tool default)"
}

// ModelCatalogLines: for `agora postes --modeles`, details the tool's
// models sorted from the lightest to the strongest according to the server's
// `descriptions_modeles`, grouping the effort variants of a same base model
// to stay concise and readable by agents.
func ModelCatalogLines(i *pyjson.Object) []string {
	decl := pyjson.Obj(orElse(i.Get("declaration")))
	if decl == nil {
		return nil
	}
	descriptions := pyjson.Obj(orElse(i.Get("model_descriptions")))
	agoraDefault := s(pyjson.Or(i.Get("agora_model"), ""))
	type group struct {
		base     string
		ids      []string
		efforts  []string
		window   int64
		fallback bool
		agora    bool
		rank     int64
		cout     string
		marker   string
		desc     string
		order    int
	}
	knownEfforts := map[string]bool{"low": true, "medium": true, "high": true, "xhigh": true, "max": true}
	splitEffort := func(id string) (string, string) {
		idx := strings.LastIndexByte(id, '-')
		if idx <= 0 {
			return id, ""
		}
		suf := strings.ToLower(id[idx+1:])
		if knownEfforts[suf] {
			return strings.ToLower(id[:idx]), suf
		}
		return id, ""
	}
	raws := iterable(pyjson.Or(decl.Get("models"), []any{}))
	baseAccount := map[string]int{}
	for _, x := range raws {
		e := pyjson.Obj(x)
		if e == nil || !pyjson.Truthy(e.Get("id")) {
			continue
		}
		b, ef := splitEffort(s(e.Get("id")))
		if ef != "" {
			baseAccount[b]++
		}
	}
	byKey := map[string]*group{}
	var list []*group
	for _, x := range raws {
		e := pyjson.Obj(x)
		if e == nil || !pyjson.Truthy(e.Get("id")) {
			continue
		}
		id := s(e.Get("id"))
		b, ef := splitEffort(id)
		key := id
		if ef != "" && baseAccount[b] >= 2 {
			key = b
		}
		g := byKey[key]
		if g == nil {
			g = &group{base: key, rank: 90, order: len(list)}
			if descriptions != nil {
				f := pyjson.Obj(descriptions.Get(id))
				if key != id {
					if agoraDefault != "" {
						if bAg, _ := splitEffort(agoraDefault); bAg == key {
							if fAg := pyjson.Obj(descriptions.Get(agoraDefault)); fAg != nil {
								f = fAg
							}
						}
					}
					if fMed := pyjson.Obj(descriptions.Get(key + "-medium")); fMed != nil && (agoraDefault == "" || !strings.HasPrefix(strings.ToLower(agoraDefault), key+"-")) {
						f = fMed
					}
				}
				if f != nil {
					if r, ok := pyjson.Int(f.Get("rank")); ok {
						g.rank = r
					}
					g.cout = s(pyjson.Or(f.Get("cost"), ""))
					g.marker = s(pyjson.Or(f.Get("benchmark"), ""))
					g.desc = s(pyjson.Or(f.Get("description"), ""))
				}
			}
			if w, ok := pyjson.Int(e.Get("window")); ok && w > 0 {
				g.window = w
			}
			byKey[key] = g
			list = append(list, g)
		}
		g.ids = append(g.ids, id)
		if ef != "" && baseAccount[b] >= 2 {
			g.efforts = append(g.efforts, ef)
		}
		if pyjson.Truthy(e.Get("default")) {
			g.fallback = true
		}
		if agoraDefault != "" && id == agoraDefault {
			g.agora = true
		}
	}
	// Simple sort by increasing rank (stable insertion).
	for k := 1; k < len(list); k++ {
		cur := list[k]
		j := k - 1
		for j >= 0 && (list[j].rank > cur.rank || (list[j].rank == cur.rank && list[j].order > cur.order)) {
			list[j+1] = list[j]
			j--
		}
		list[j+1] = cur
	}
	var out []string
	for _, g := range list {
		l := "    - " + g.base
		if len(g.efforts) > 0 {
			l += "-{" + strings.Join(g.efforts, ",") + "}"
		}
		var meta []string
		if g.agora {
			meta = append(meta, "★ Agora default")
		} else if g.fallback {
			meta = append(meta, "tool default")
		}
		if g.marker != "" {
			meta = append(meta, g.marker)
		}
		if g.cout != "" {
			meta = append(meta, g.cout)
		}
		if g.window >= 1_000_000 {
			meta = append(meta, "1 M")
		} else if g.window > 0 {
			meta = append(meta, fmt.Sprintf("%d k", g.window/1024))
		}
		if len(meta) > 0 {
			l += " [" + strings.Join(meta, " · ") + "]"
		}
		if g.desc != "" {
			l += " — " + g.desc
		}
		out = append(out, l)
	}
	return out
}

func (g *Operations) launch(a A, text *string) (Output, error) {
	// <thread> or --new-thread, not both, not neither. --goal only goes with
	// the new thread.
	fresh, hasThread := a.b("new_thread"), a.b("thread")
	if fresh == hasThread {
		return Output{}, usage("a <thread> or --new-thread (one of the two)",
			"agora spawn <thread> …; or agora spawn --new-thread \"<subject>\" …")
	}
	if a.b("goal") && !fresh {
		return Output{}, usage("--goal goes with --new-thread",
			"agora spawn --new-thread \"<subject>\" --goal \"<sentence>\" …")
	}
	if a.b("repo") == a.b("folder") {
		return Output{}, usage("--project or --folder (one of the two)", "agora machines: allowed projects on each machine")
	}
	body := pyjson.O("machine", a.v("machine"))
	// --tool is optional (without it, Agora arbitrates according to credits
	// and --level, default standard). Key order preserved for the witnesses.
	if a.b("tool") {
		body.Set("tool", a.v("tool"))
	}
	body.Set("role", a.v("role"))
	if a.b("level") {
		body.Set("level", words.Wire(words.LaunchLevel, a.v("level")))
	}
	if a.b("repo") {
		body.Set("repository", a.v("repo"))
	}
	if a.b("folder") {
		body.Set("folder", a.v("folder"))
	}
	// The model, checked by Agora against what the machine declares (no more
	// mode). The model leaves as soon as it is given, `--model ""` included
	// — the tool's default, when absence means Agora's.
	if a.v("model") != nil {
		body.Set("model", a.v("model"))
	}
	// the reasoning effort, Agora's `reasoning` field.
	if a.b("effort") {
		body.Set("reasoning", a.v("effort"))
	}
	// isolation (`--isolation worktree|none`), Agora's `isolation` field,
	// which Agora checks (claude-code only).
	if a.b("isolation") {
		body.Set("isolation", words.Wire(words.Isolation, a.v("isolation")))
	}
	if a.b("confirm") {
		body.Set("confirm", true)
	}
	// the human message approving a max launch, checked by Agora.
	if a.b("approved_by") {
		body.Set("approved_by", a.v("approved_by"))
	}
	// why an agent imposes its tool, model or effort: Agora shows it in the thread.
	if a.b("because") {
		body.Set("because", a.v("because"))
	}
	docIDs, err := parseDocIDList(a.v("doc"))
	if err != nil {
		return Output{}, err
	}
	if a.b("readonly") && len(docIDs) == 0 {
		return Output{}, usage("--readonly requires at least one --doc",
			"agora spawn <thread> --machine <m> --project <p> --role <r> --doc <id> --readonly")
	}
	if len(docIDs) > 0 {
		rawIDs := make([]any, len(docIDs))
		for i, id := range docIDs {
			rawIDs[i] = id
		}
		body.Set("doc_ids", rawIDs)
		if a.b("readonly") {
			body.Set("doc_readonly", true)
		}
	}
	if text != nil && strings.TrimFunc(*text, pyjson.PySpace) != "" {
		body.Set("brief", *text)
	}
	hasOutputSchema := a.b("output_schema")
	if hasOutputSchema {
		schemaObj, _, err := ResolveOutputSchema(a.s("output_schema"), "")
		if err != nil {
			return Output{}, err
		}
		body.Set("output_schema", schemaObj)
	}
	path := "/api/v3/threads/" + a.s("thread") + "/sessions"
	if fresh {
		nf := pyjson.O("subject", a.v("new_thread"))
		if a.b("goal") {
			nf.Set("goal", a.v("goal"))
		}
		body.Set("new_thread", nf)
		if hasOutputSchema {
			path = "/api/v3/sessions/spawn"
		} else {
			path = "/api/v3/sessions/launch"
		}
	} else if hasOutputSchema {
		body.Set("thread_id", a.v("thread"))
		path = "/api/v3/sessions/spawn"
	}
	r, raw, err := g.sending("POST", path, body)
	if err != nil {
		return Output{}, err
	}
	act := r
	if o := pyjson.Obj(r.Get("action")); o != nil {
		act = o
	}
	id := act.Get("id")
	if !act.Has("id") {
		id = "?"
	}
	thread := a.s("thread")
	if fresh && act.Has("thread_id") {
		thread = s(act.Get("thread_id"))
	}
	tail := "the session will join thread " + thread
	if fresh {
		tail = "thread " + thread + " opened, the session will join it"
	}
	// the brief is dropped in the thread, right after the spawn line; the
	// server returns its number (absent without a brief).
	if pyjson.Truthy(act.Get("brief_message_id")) {
		tail += "; brief posted at msg " + s(act.Get("brief_message_id"))
	}
	if attached := iterable(pyjson.Or(r.Get("attached_docs"), []any{})); len(attached) > 0 {
		word := "doc"
		if len(attached) > 1 {
			word = "docs"
		}
		tail += fmt.Sprintf("; %d %s attached", len(attached), word)
	}
	// remind the life cycle without pushing to kill too early a session
	// likely to receive human feedback or a follow-up.
	n := s(id)
	if n == "?" {
		n = "<n>"
	}
	end := "next: once its lot is delivered, keep it idle while feedback or follow-up is possible; " +
		"once the subject is closed, terminate it (agora terminate --action " + n + ") and close the thread"
	if hasOutputSchema {
		end = "next: ephemeral task worker — once done, it will deliver structured JSON via agora deliver and terminate automatically"
	}
	displayedTool := a.s("tool")
	if displayedTool == "" || strings.EqualFold(displayedTool, "auto") {
		switch {
		case pyjson.Truthy(r.Get("tool")):
			displayedTool = s(r.Get("tool"))
		case pyjson.Truthy(act.Get("tool")):
			displayedTool = s(act.Get("tool"))
		case pyjson.Obj(act.Get("parameters")) != nil && pyjson.Truthy(pyjson.Obj(act.Get("parameters")).Get("tool")):
			displayedTool = s(pyjson.Obj(act.Get("parameters")).Get("tool"))
		case pyjson.Obj(act.Get("parametres")) != nil && pyjson.Truthy(pyjson.Obj(act.Get("parametres")).Get("outil")):
			displayedTool = s(pyjson.Obj(act.Get("parametres")).Get("outil"))
		default:
			displayedTool = "auto"
		}
	}
	// the level asked for could not be served: Agora says which one was and why.
	if f := pyjson.Obj(r.Get("level_fallback")); f != nil && pyjson.Truthy(f.Get("line")) {
		tail += "\n" + s(f.Get("line"))
	}
	// what the owner's marks say of the subscription this session runs on.
	if pyjson.Truthy(r.Get("warning")) {
		tail += "\n" + s(r.Get("warning"))
	}
	targetDesc := displayedTool + " on " + a.s("machine")
	var quadExtra []string
	params := pyjson.Obj(act.Get("parameters"))
	accVal := pyjson.Or(r.Get("account_label"), r.Get("provider"))
	if !pyjson.Truthy(accVal) && params != nil {
		accVal = pyjson.Or(params.Get("account_label"), params.Get("provider"))
	}
	if acc := strings.TrimSpace(s(pyjson.Or(accVal, ""))); acc != "" {
		quadExtra = append(quadExtra, acc)
	}
	modVal := r.Get("model")
	if !pyjson.Truthy(modVal) && params != nil {
		modVal = params.Get("model")
	}
	if mod := strings.TrimSpace(s(pyjson.Or(modVal, ""))); mod != "" {
		quadExtra = append(quadExtra, mod)
	}
	if len(quadExtra) > 0 {
		targetDesc += " (" + strings.Join(quadExtra, " · ") + ")"
	}
	return Output{Text: "ok spawn requested (action " + s(id) + ", " + s(words.Wire(words.ActionState, pyjson.Or(act.Get("state"), "requested"))) + "): " +
		targetDesc + ", role \"" + a.s("role") + "\"; " + tail + "\n" + end,
		Raw: raw}, nil
}

func (g *Operations) finish(a A, _ *string) (Output, error) {
	// a session OR the action of a never declared spawn.
	if a.b("session") == a.b("action") {
		return Output{}, usage("a session or --action (one of the two)", "a declared session: agora terminate <session>; a never-declared spawn: agora terminate --action <spawn action #>")
	}
	if a.b("action") {
		r, raw, err := g.sending("POST", "/api/v3/actions/"+a.s("action")+"/terminate", nil)
		if err != nil {
			return Output{}, err
		}
		act := r
		if o := pyjson.Obj(r.Get("action")); o != nil {
			act = o
		}
		id := act.Get("id")
		if !act.Has("id") {
			id = "?"
		}
		return Output{Text: "ok stop of spawn action " + a.s("action") + " requested (action " + s(id) + ", " +
			s(words.Wire(words.ActionState, pyjson.Or(act.Get("state"), "requested"))) + ")", Raw: raw}, nil
	}
	// `session` can be a role (spaces, accents) — a path segment, not a
	// query string: `url.PathEscape`, not `QueryEscape` (`Q`, format.go),
	// which would encode the space as `+`.
	r, raw, err := g.sending("POST", "/api/v3/sessions/"+url.PathEscape(a.s("session"))+"/terminate", nil)
	if err != nil {
		return Output{}, err
	}
	act := r
	if o := pyjson.Obj(r.Get("action")); o != nil {
		act = o
	}
	id := act.Get("id")
	if !act.Has("id") {
		id = "?"
	}
	return Output{Text: "ok termination of session " + a.s("session") + " requested (action " + s(id) + ", " +
		s(words.Wire(words.ActionState, pyjson.Or(act.Get("state"), "requested"))) + ")", Raw: raw}, nil
}

// -- handing off --

// HandoffLine: the output of `agora handoff` — the number of the handoff and
// the server's sentence (who must write the handoff note, before what time).
func HandoffLine(r *pyjson.Object) string {
	rl := pyjson.Obj(orElse(r.Get("handoff")))
	return "ok handoff #" + s(rl.Get("id")) + " · " + s(pyjson.Or(r.Get("line"), "requested"))
}

// HandoffBody builds the request body of `agora handoff`: reason, tool, model,
// reasoning effort, target intelligence level, confirm flag and the human
// approval of a max successor (approved_by), only when
// provided (`--model ""` selects the tool default); returns nil when none are set.
func HandoffBody(a A) *pyjson.Object {
	if !a.b("reason") && !a.b("tool") && a.v("model") == nil && !a.b("effort") && !a.b("level") && !a.b("confirm") && !a.b("approved_by") {
		return nil
	}
	body := pyjson.O()
	if a.b("reason") {
		body.Set("reason", a.v("reason"))
	}
	if a.b("tool") {
		body.Set("tool", a.v("tool"))
	}
	if a.v("model") != nil {
		body.Set("model", a.v("model"))
	}
	if a.b("effort") {
		body.Set("reasoning", a.v("effort"))
	}
	if a.b("level") {
		body.Set("level", words.Wire(words.LaunchLevel, a.v("level")))
	}
	if a.b("confirm") {
		body.Set("confirm", true)
	}
	if a.b("approved_by") {
		body.Set("approved_by", a.v("approved_by"))
	}
	return body
}

func (g *Operations) handoff(a A, _ *string) (Output, error) {
	// `session` can be a role (spaces, accents): a path segment.
	var body any
	if c := HandoffBody(a); c != nil {
		body = c
	}
	r, raw, err := g.sending("POST", "/api/v3/sessions/"+url.PathEscape(a.s("session"))+"/handoffs", body)
	if err != nil {
		return Output{}, err
	}
	return Output{Text: HandoffLine(r), Raw: raw}, nil
}
