// The document operations: documents, document, deposit.
package operations

import (
	"errors"

	"agora/connector/internal/api"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/words"
)

// -- documents --

func (g *Operations) documents(a A, _ *string) (Output, error) {
	filter, err := audienceFilter(a, "agora documents")
	if err != nil {
		return Output{}, err
	}
	r, raw, err := g.get("/api/v3/threads/" + a.s("thread") + "/documents" + Q(Param{"limit", 200}, Param{"archived", zeroArchives(a)}))
	if err != nil {
		return Output{}, err
	}
	var pins, others []string
	for _, x := range iterable(pyjson.Or(r.Get("items"), []any{})) {
		d := pyjson.Obj(x)
		if !audienceGuard(d, filter) {
			continue
		}
		line := "#" + s(d.Get("id")) + " \"" + OneLine(d.Get("title"), 100) + "\"" + archiveMark(d) + pinMark(d) + " · " +
			Who(d.Get("author")) + " · " + HM(d.Get("created_at")) + versionMark(d, 2) + audienceMark(d) + humanStateMark(d)
		if !pyjson.Truthy(d.Get("archived_at")) && pyjson.Truthy(d.Get("pinned_at")) {
			pins = append(pins, line)
		} else {
			others = append(others, line)
		}
	}
	lines := append(pins, others...)
	t := attached(lines)
	if t == "" {
		t = "no documents"
	}
	return Output{Text: t, Raw: raw}, nil
}

func (g *Operations) resolveLegacyDocumentDeck(thread, legacyDocID string) (string, error) {
	r, _, err := g.get("/api/v3/threads/" + thread + "/decks" + Q(Param{"limit", 200}))
	if err != nil {
		return "", err
	}
	for _, x := range iterable(pyjson.Or(r.Get("items"), []any{})) {
		d := pyjson.Obj(x)
		if d != nil && d.Get("legacy_document_id") != nil && s(d.Get("legacy_document_id")) == legacyDocID {
			return s(d.Get("id")), nil
		}
	}
	return "", nil
}

func (g *Operations) document(a A, _ *string) (Output, error) {
	d, raw, err := g.get("/api/v3/threads/" + a.s("thread") + "/documents/" + a.s("d"))
	if err != nil {
		var ra *api.Refusal
		if errors.As(err, &ra) && ra.Code == 404 {
			if deckID, rerr := g.resolveLegacyDocumentDeck(a.s("thread"), a.s("d")); rerr == nil && deckID != "" {
				return g.docRead(a.s("thread"), deckID)
			}
		}
		return Output{}, err
	}
	return Output{Text: "# " + s(d.Get("title")) + " (document #" + s(d.Get("id")) + versionMark(d, 1) + pinMark(d) + " · " + Who(d.Get("author")) + " · " +
		HM(d.Get("created_at")) + audienceMark(d) + humanStateMark(d) + ")\n" + s(pyjson.Or(d.Get("content"), "")), Raw: raw}, nil
}

func (g *Operations) deposit(a A, text *string) (Output, error) {
	if a.v("replaces") != nil {
		return g.replace(a, text)
	}
	if a.v("title") == nil {
		return Output{}, usage("--title is missing",
			"agora deposit: --title is required for a new document; --replaces <d> deposits a new version without a title")
	}
	var p any
	if a.b("secret_ok") {
		p = "true"
	}
	dest, err := askedAudience(a, "agora deposit")
	if err != nil {
		return Output{}, err
	}
	body := pyjson.O("title", a.v("title"), "content", textOf(text))
	if a.v("display") != nil {
		body.Set("display", words.Wire(words.Display, a.v("display")))
	}
	if dest != nil {
		body.Set("audience", dest)
	}
	if a.b("pin") {
		body.Set("pinned", true)
	}
	r, raw, err := g.sending("POST", "/api/v3/threads/"+a.s("thread")+"/documents"+Q(Param{"allow_secret_like", p}), body)
	if err != nil {
		return Output{}, err
	}
	return Output{Text: "ok document #" + s(r.Get("id")) + " \"" + OneLine(r.Get("title"), 100) + "\"" +
		large(r.Get("display")) + pinMark(r) + " · thread " + a.s("thread") + afterChoices(r), Raw: raw}, nil
}

// replace: agora deposit --replaces <d> — a new version of document <d>,
// which keeps its number; --title renames it. Yours only (the server refuses
// otherwise: pas_proprietaire). What the deposit decides (display,
// recipient) does not change with a version: refused before any send.
func (g *Operations) replace(a A, text *string) (Output, error) {
	for _, o := range []struct{ name, flag string }{
		{"note", "--note"}, {"for_human", "--for-human"}, {"display", "--display"},
	} {
		if a.b(o.name) || (o.name == "display" && a.v("display") != nil) {
			return Output{}, usage(o.flag+" cannot be used with --replaces",
				"agora deposit --replaces: a version keeps the document's audience and display; "+
					o.flag+" is set when depositing a new document")
		}
	}
	body := pyjson.O("content", textOf(text))
	if a.v("title") != nil {
		body.Set("title", a.v("title"))
	}
	if a.b("pin") {
		body.Set("pinned", true)
	}
	r, raw, err := g.sending("POST", "/api/v3/threads/"+a.s("thread")+"/documents/"+a.s("replaces")+"/version", body)
	if err != nil {
		var ra *api.Refusal
		if errors.As(err, &ra) && ra.Code == 404 {
			if deckID, rerr := g.resolveLegacyDocumentDeck(a.s("thread"), a.s("replaces")); rerr == nil && deckID != "" {
				return g.docEdit(A{}, []string{a.s("thread"), deckID}, text)
			}
		}
		return Output{}, err
	}
	output := "ok document #" + s(r.Get("id")) + " v" + s(r.Get("version")) + pinMark(r) + " · thread " + a.s("thread")
	if pyjson.Truthy(r.Get("unchanged")) {
		return Output{Text: output + " · unchanged (same title, same text: nothing written)", Raw: raw}, nil
	}
	switch s(pyjson.Or(r.Get("audience"), "")) {
	case "human":
		output += " (" + humanName(r) + " will see it modified)"
	case "agents":
		output += " (agent note)"
	}
	return Output{Text: output, Raw: raw}, nil
}

// versionMark: "· v3" when the document is at version `since` or later (a
// list does not say v1, reading a document does); nothing without a version
// (an older server).
func versionMark(d *pyjson.Object, since int) string {
	if d == nil {
		return ""
	}
	n, ok := pyjson.Int(d.Get("version"))
	if !ok || int(n) < since {
		return ""
	}
	return " · v" + s(n)
}

// -- display --

// large: "· large" when the send is displayed large in the thread;
// nothing for inline, the ordinary display.
func large(v any) string {
	if s(pyjson.Or(v, "")) == "large" {
		return " · large"
	}
	return ""
}

// display: the agent's default, read (without a value) or set.
func (g *Operations) display(a A, _ *string) (Output, error) {
	if a.v("value") == nil {
		r, raw, err := g.get("/api/v3/me/display")
		if err != nil {
			return Output{}, err
		}
		return Output{Text: "default display: " + s(words.Wire(words.Display, r.Get("display"))), Raw: raw}, nil
	}
	r, raw, err := g.sending("PUT", "/api/v3/me/display", pyjson.O("display", words.Wire(words.Display, a.v("value"))))
	if err != nil {
		return Output{}, err
	}
	return Output{Text: "ok default display: " + s(words.Wire(words.Display, r.Get("display"))), Raw: raw}, nil
}

// archiveMark: "(archived)" when the list carries a date.
func archiveMark(d *pyjson.Object) string {
	if d != nil && pyjson.Truthy(d.Get("archived_at")) {
		return " (archived)"
	}
	return ""
}

// pinMark: "· 📌 pinned" when the document is live and pinned.
func pinMark(d *pyjson.Object) string {
	if d != nil && !pyjson.Truthy(d.Get("archived_at")) && pyjson.Truthy(d.Get("pinned_at")) {
		return " · 📌 pinned"
	}
	return ""
}

// zeroArchives: `?archived=0` when --no-archived is set, nothing
// otherwise.
func zeroArchives(a A) any {
	if a.b("no_archived") {
		return "0"
	}
	return nil
}

// archiveDoc and restoreDoc: a POST without a body on the
// Markdown document or the review deck. Any participant. Nothing is erased.
// The server returns the document; an operation already done returns 200.
// The state is read first, to tell "archived" from "already archived".
func (g *Operations) archiveDoc(a A, _ *string) (Output, error) {
	return g.setArchive(a, "archiver")
}

func (g *Operations) restoreDoc(a A, _ *string) (Output, error) {
	return g.setArchive(a, "restaurer")
}

func (g *Operations) setArchive(a A, action string) (Output, error) {
	path := archivePath(a)
	before, _, err := g.get(path)
	if err != nil {
		return Output{}, err
	}
	already := pyjson.Truthy(before.Get("archived_at"))
	r, raw, err := g.sending("POST", path+"/"+routeAction[action], nil)
	if err != nil {
		return Output{}, err
	}
	title := OneLine(r.Get("title"), 100)
	switch {
	case action == "archiver" && already:
		return Output{Text: "already archived", Raw: raw}, nil
	case action == "archiver":
		return Output{Text: "\"" + title + "\" archived", Raw: raw}, nil
	case already:
		return Output{Text: "\"" + title + "\" restored", Raw: raw}, nil
	default:
		return Output{Text: "already restored", Raw: raw}, nil
	}
}

func archivePath(a A) string {
	kind := "documents"
	if a.s("kind") == "deck" {
		kind = "decks"
	}
	return "/api/v3/threads/" + a.s("thread") + "/" + kind + "/" + a.s("n")
}

// routeAction: the path segment of each archive and pin action.
var routeAction = map[string]string{"archiver": "archive", "restaurer": "restore",
	"epingler": "pin", "desepingler": "unpin"}

// pinDoc and unpinDoc: a POST without a body on the
// live Markdown document or review deck of the thread. Any participant.
func (g *Operations) pinDoc(a A, _ *string) (Output, error) {
	return g.setPin(a, "epingler")
}

func (g *Operations) unpinDoc(a A, _ *string) (Output, error) {
	return g.setPin(a, "desepingler")
}

func (g *Operations) setPin(a A, action string) (Output, error) {
	path := archivePath(a)
	before, _, err := g.get(path)
	if err != nil {
		return Output{}, err
	}
	already := pyjson.Truthy(before.Get("pinned_at"))
	r, raw, err := g.sending("POST", path+"/"+routeAction[action], nil)
	if err != nil {
		return Output{}, err
	}
	title := OneLine(r.Get("title"), 100)
	switch {
	case action == "epingler" && already:
		return Output{Text: "already pinned", Raw: raw}, nil
	case action == "epingler":
		return Output{Text: "\"" + title + "\" pinned (📌 given to read at handoffs)", Raw: raw}, nil
	case already:
		return Output{Text: "\"" + title + "\" unpinned", Raw: raw}, nil
	default:
		return Output{Text: "already unpinned", Raw: raw}, nil
	}
}
