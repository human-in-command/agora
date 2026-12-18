package operations

import (
	"errors"
	"path/filepath"
	"strconv"
	"strings"

	"agora/connector/internal/api"
	"agora/connector/internal/grammar"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/words"
)

// -- block --

func (g *Operations) block(a A, text *string) (Output, error) {
	thread, n, action := a.s("thread"), a.s("n"), a.s("operation")
	if action == "add" {
		return g.blockAdd(a, text)
	}
	if action == "read" {
		return g.blockRead(a)
	}
	if action == "remark" {
		return g.blockRemark(a, text)
	}
	if action == "resolve" || action == "reopen" {
		return g.blockResolve(a, action)
	}
	if action == "propose" {
		return g.blockPropose(a, text)
	}
	if a.v("version") == nil {
		return Output{}, usage(action+" requires the read version (--version)",
			"odea block read "+thread+" "+n+" gives the current version; if someone writes in the meantime, Odea refuses (stale_version): re-read, carry over, resend")
	}
	path := "/api/v3/threads/" + thread + "/blocks/" + n
	body := pyjson.O("version", a.v("version"))
	method := "POST"
	switch action {
	case "edit":
		hasText := text != nil && *text != ""
		_, hasCaption := a["caption"]
		hasCaption = hasCaption && a.v("caption") != nil
		if hasText == hasCaption {
			return Output{}, usage("edit requires the new text (standard input) or --caption, one of the two",
				"odea block edit "+thread+" "+n+" --version 3 <<'EOF' … EOF (text block); --caption \"…\" (attachment block, empty clears it)")
		}
		method = "PATCH"
		if hasText {
			body.Set("content", *text)
		} else {
			body.Set("caption", a.v("caption"))
		}
		path += secretOk(a)
	case "move":
		if a.v("after") == nil {
			return Output{}, usage("move requires a target: --after <block>, or --after 0 for the top",
				"odea block move "+thread+" "+n+" --after 409 --version 3")
		}
		body.Set("after", a.v("after"))
		if a.b("with_blocks") {
			body.Set("with_blocks", true)
		}
		path += "/move"
	case "archive":
		path += "/archive"
	case "restore":
		path += "/restore"
	}
	r, raw, err := g.sending(method, path, body)
	if err != nil {
		return Output{}, err
	}
	t := "ok block #" + s(r.Get("id")) + " v" + s(r.Get("version"))
	switch action {
	case "move":
		t += " · position " + s(r.Get("position"))
	case "archive":
		t = "ok block #" + s(r.Get("id")) + " archived (v" + s(r.Get("version")) + ")"
	case "restore":
		t = "ok block #" + s(r.Get("id")) + " restored (v" + s(r.Get("version")) + ")"
	}
	return Output{Text: t + " · thread " + thread, Raw: raw}, nil
}

func (g *Operations) blockAdd(a A, text *string) (Output, error) {
	thread, doc := a.s("thread"), a.s("n")
	hasText := text != nil && *text != ""
	section := a.s("section") != ""
	choices, _, err := panelChoices(a)
	if err != nil {
		return Output{}, err
	}
	if err := checkBlockAddOptions(a, thread, doc, section, choices); err != nil {
		return Output{}, err
	}
	if a.s("file") != "" && !section {
		if hasText || a.v("attachment") != nil {
			return Output{}, usage("add takes a single content: --file, --attachment, --section or text (standard input)",
				"odea block add "+thread+" "+doc+" --file screenshot.png --caption \"…\"; text goes in its own block")
		}
		return g.blockFile(a, choices)
	}
	body, early, err := g.blockAddBody(a, thread, doc, text, section)
	if early != nil {
		return *early, err // a section filed with its attachment: its own output, error included
	}
	if err != nil {
		return Output{}, err
	}
	if choices != nil {
		body.Set("choices", choices)
	}
	if a.b("beside") {
		body.Set("beside", true)
	}
	if a.v("after") != nil {
		body.Set("after", a.v("after"))
	}
	// add anyway to an already decided review deck.
	if a.b("confirm") {
		body.Set("confirm", true)
	}
	r, raw, err := g.sending("POST", "/api/v3/threads/"+thread+"/decks/"+doc+"/blocks"+secretOk(a), body)
	if err != nil {
		return Output{}, err
	}
	what := "block"
	if s(r.Get("type")) == "section" {
		what = "section"
	}
	return Output{Text: "ok " + what + " #" + s(r.Get("id")) + " v" + s(r.Get("version")) + " · deck #" +
		s(r.Get("document_id")) + " · position " + s(r.Get("position")) + " · thread " + thread, Raw: raw}, nil
}

// checkBlockAddOptions: the options a section does not take.
func checkBlockAddOptions(a A, thread, doc string, section bool, choices []any) error {
	if section && choices != nil {
		return usage("a section asks no decision: --choices goes on a block below it",
			"odea block add "+thread+" "+doc+" --file screenshot.png --choices \"Keep|Redo*\"")
	}
	if section && a.b("beside") {
		return usage("a section spans the width of the deck: --beside goes on a block below it",
			"odea block add "+thread+" "+doc+" --file screenshot.png --beside")
	}
	return nil
}

// blockAddBody: the body of the block or section to add. A section carrying a file is
// filed at once (fileSection): its output comes back as `early`.
func (g *Operations) blockAddBody(a A, thread, doc string, text *string, section bool) (body *pyjson.Object, early *Output, err error) {
	hasText := text != nil && *text != ""
	switch {
	case section:
		if a.s("file") != "" && a.v("attachment") != nil {
			return nil, nil, usage("a section carries a single attachment: --file <path> (attached to the thread) or --attachment <n> (already attached), not both",
				"odea block add "+thread+" "+doc+" --section \"Context\" --file before.png")
		}
		contents := "## " + a.s("section")
		if hasText {
			contents += "\n\n" + strings.TrimSpace(*text)
		}
		body = pyjson.O("type", "section", "content", contents)
		// the context image — the file attached to the thread, then the
		// section that carries it (displayed next to its text, without a
		// decision, outside the counter).
		if a.s("file") != "" {
			out, err := g.fileSection(a, thread, doc, body)
			return nil, &out, err
		}
		if a.v("attachment") != nil {
			body.Set("attachment", a.v("attachment"))
		}
		if a.v("caption") != nil {
			body.Set("caption", a.v("caption"))
		}
	case hasText && a.v("attachment") == nil:
		body = pyjson.O("type", "text", "content", *text)
	case !hasText && a.v("attachment") != nil:
		body = pyjson.O("type", "attachment", "attachment", a.v("attachment"))
		if a.v("caption") != nil {
			body.Set("caption", a.v("caption"))
		}
	default:
		return nil, nil, usage("add requires text (standard input), --file or --attachment, one of the three",
			"odea block add "+thread+" "+doc+" <<'EOF' … EOF; or --file screenshot.png --caption \"…\" (deposited in the deck); or --attachment 43 (already attached to the thread)")
	}
	return body, nil, nil
}

// fileSection: the attachment first — the file attached to the thread
// (same route as odea attach) — then the section that carries it. A
// refused attachment does not open the section; a refused section leaves the
// attachment: the output says so, with its number to resume (--attachment n).
func (g *Operations) fileSection(a A, thread, doc string, body *pyjson.Object) (Output, error) {
	if g.depositFile == nil {
		return Output{}, &OperationError{"DepotIndisponible"}
	}
	path := a.s("file")
	bytesList, err := ReadFile(path, MaxAttachment)
	if err != nil {
		return Output{}, err
	}
	var secret any
	if a.b("secret_ok") {
		secret = "true"
	}
	pr, err := g.depositFile("/api/v3/threads/"+thread+"/attachments"+Q(Param{"name", filepath.Base(path)},
		Param{"allow_secret_like", secret}), bytesList)
	if err != nil {
		return Output{}, err
	}
	po, err := obj(pr)
	if err != nil {
		return Output{}, err
	}
	attachment := pyjson.Obj(orElse(po.Get("attachment")))
	body.Set("attachment", attachment.Get("id"))
	if a.v("caption") != nil {
		body.Set("caption", a.v("caption"))
	}
	if a.v("after") != nil {
		body.Set("after", a.v("after"))
	}
	if a.b("confirm") {
		body.Set("confirm", true)
	}
	r, _, err := g.sending("POST", "/api/v3/threads/"+thread+"/decks/"+doc+"/blocks"+secretOk(a), body)
	if err != nil {
		var ra *api.Refusal
		if errors.As(err, &ra) {
			return Output{Text: "attachment #" + s(attachment.Get("id")) + " " + s(attachment.Get("name")) + " attached to thread " + thread +
				"; the section was not created:\n" + AgoraRefusal(ra) + Hint(ra, a) +
				"\n— resume: odea block add " + thread + " " + doc + " --section \"…\" --attachment " + s(attachment.Get("id")),
				Raw: pyjson.O("piece", pr), Code: grammar.REFUSAL}, nil
		}
		return Output{}, err
	}
	p := pyjson.Obj(orElse(r.Get("attachment")))
	size, _ := pyjson.IntValue(p.Get("size"))
	return Output{Text: "ok section #" + s(r.Get("id")) + " v" + s(r.Get("version")) + " · file #" +
		s(p.Get("id")) + " " + s(p.Get("name")) + " · " + readableSize(size) + " · deck #" +
		s(r.Get("document_id")) + " · position " + s(r.Get("position")) + " · thread " + thread,
		Raw: pyjson.O("piece", pr, "section", r)}, nil
}

// blockFile: the file read by the connector, dropped directly in the
// document (an attachment without a carrier message, and its block); the
// thread receives a grouped line that wakes nobody.
func (g *Operations) blockFile(a A, choices []any) (Output, error) {
	if g.depositFile == nil {
		return Output{}, &OperationError{"DepotIndisponible"}
	}
	thread, doc, path := a.s("thread"), a.s("n"), a.s("file")
	bytesList, err := ReadFile(path, MaxAttachment)
	if err != nil {
		return Output{}, err
	}
	var secret, confirm, wireChoices, beside any
	if a.b("beside") {
		beside = "true"
	}
	if choices != nil {
		wireChoices = pyjson.Dumps(choices, -1)
	}
	if a.b("secret_ok") {
		secret = "true"
	}
	if a.b("confirm") {
		confirm = "true"
	}
	r, err := g.depositFile("/api/v3/threads/"+thread+"/decks/"+doc+"/files"+Q(Param{"name", filepath.Base(path)},
		Param{"caption", a.v("caption")}, Param{"after", a.v("after")}, Param{"choices", wireChoices}, Param{"beside", beside},
		Param{"allow_secret_like", secret}, Param{"confirm", confirm}), bytesList)
	if err != nil {
		return Output{}, err
	}
	o, err := obj(r)
	if err != nil {
		return Output{}, err
	}
	b, l := pyjson.Obj(orElse(o.Get("block"))), pyjson.Obj(orElse(o.Get("line")))
	p := pyjson.Obj(orElse(b.Get("attachment")))
	size, _ := pyjson.IntValue(p.Get("size"))
	t := "ok block #" + s(b.Get("id")) + " v" + s(b.Get("version")) + " · file #" + s(p.Get("id")) + " " +
		s(p.Get("name")) + " · " + readableSize(size) + " · deck #" + s(b.Get("document_id")) +
		" · position " + s(b.Get("position")) + " · thread " + thread
	if id := l.Get("id"); id != nil {
		t += " (thread line #" + s(id)
		if pyjson.Truthy(l.Get("grouped")) {
			t += ", grouped"
		}
		t += ")"
	}
	return Output{Text: t, Raw: r}, nil
}

func (g *Operations) blockRemark(a A, text *string) (Output, error) {
	thread, n := a.s("thread"), a.s("n")
	if text == nil || *text == "" {
		return Output{}, usage("remark requires text (standard input)",
			"odea block remark "+thread+" "+n+" <<'EOF' … EOF")
	}
	body := pyjson.O("body", *text)
	if a.v("quote") != nil {
		body.Set("anchor", pyjson.O("quote", a.v("quote")))
	}
	if a.v("reply_to") != nil {
		body.Set("reply_ref", a.v("reply_to"))
	}
	r, raw, err := g.sending("POST", "/api/v3/threads/"+thread+"/blocks/"+n+"/remarks"+secretOk(a), body)
	if err != nil {
		return Output{}, err
	}
	t := "ok remark #" + s(pyjson.Obj(r.Get("remark")).Get("id")) + " on block #" + s(r.Get("block_id"))
	if a.v("quote") != nil {
		t += " (passage quoted)"
	}
	if a.v("reply_to") != nil && pyjson.Truthy(r.Get("anchor_resumed")) {
		t += " (reply to #" + s(a.v("reply_to")) + ", on its passage)"
	}
	if who := s(pyjson.Or(r.Get("woken"), "")); who != "" {
		t += " · " + who + " notified"
	}
	t += " · thread " + thread
	// the targeted remark without an anchor, then the server's neutral
	// reminder.
	if a.v("reply_to") != nil && !pyjson.Truthy(r.Get("anchor_resumed")) {
		t += "\n#" + s(a.v("reply_to")) + " does not quote a passage: reply without anchor"
	}
	if rp := pyjson.Obj(r.Get("reminder")); rp != nil {
		t += "\nreminder: " + s(rp.Get("text"))
	}
	return Output{Text: t, Raw: raw}, nil
}

// blockResolve: resolves or reopens remark n; already in that state, Odea
// changes nothing and the output says so.
func (g *Operations) blockResolve(a A, action string) (Output, error) {
	thread, n := a.s("thread"), a.s("n")
	route := "resolve"
	if action == "reopen" {
		route = "reopen"
	}
	r, raw, err := g.sending("POST", "/api/v3/threads/"+thread+"/remarks/"+n+"/"+route, nil)
	if err != nil {
		return Output{}, err
	}
	done, already := "resolved", "resolved"
	if action == "reopen" {
		done, already = "reopened", "open"
	}
	t := "ok remark #" + s(pyjson.Obj(r.Get("remark")).Get("id")) + " " + done
	if pyjson.Truthy(r.Get("already")) {
		t = "remark #" + n + " already " + already + ": nothing changed"
	}
	return Output{Text: t + " · thread " + thread, Raw: raw}, nil
}

func (g *Operations) blockRead(a A) (Output, error) {
	path := "/api/v3/threads/" + a.s("thread") + "/blocks/" + a.s("n")
	if !a.b("versions") {
		b, raw, err := g.get(path)
		if err != nil {
			return Output{}, err
		}
		lines := append([]string{blockHead(b), blockBody(b)}, blockRemarks(b)...)
		lines = append(lines, blockProposals(b, a.s("thread"))...)
		return Output{Text: attached(lines), Raw: raw}, nil
	}
	r, raw, err := g.get(path + "/versions")
	if err != nil {
		return Output{}, err
	}
	b := pyjson.Obj(r.Get("block"))
	if b == nil {
		b = pyjson.New()
	}
	lines := []string{blockHead(b)}
	for _, x := range iterable(pyjson.Or(pyjson.Or(r.Get("versions"), r.Get("items")), []any{})) {
		v := pyjson.Obj(x)
		t := "── v" + s(v.Get("version")) + " · " + s(words.Wire(words.BlockChange, v.Get("operation"))) + " · " + Who(v.Get("by")) + " · " + HM(v.Get("at"))
		if p, ok := pyjson.Int(v.Get("position")); ok {
			t += " · position " + strconv.FormatInt(p, 10)
		}
		if pyjson.Truthy(v.Get("archived")) {
			t += " · archived"
		}
		if s(v.Get("operation")) == "status" {
			t += blockStatus(v, nil)
		}
		if p := v.Get("proposal"); p != nil {
			t += " · proposal #" + s(p)
		}
		body := s(pyjson.Or(v.Get("content"), ""))
		if body == "" {
			body = "[attachment #" + s(pyjson.Or(pyjson.Or(v.Get("attachment"), v.Get("piece_id")), "?")) + "] " + s(pyjson.Or(v.Get("caption"), ""))
		}
		lines = append(lines, "", t, body)
	}
	return Output{Text: attached(lines), Raw: raw}, nil
}

// blockHead: "block #412 · v3 · text · to review · deck #7 · owner · modified
// HH:MM by …".
func blockHead(b *pyjson.Object) string {
	t := "block #" + s(b.Get("id")) + " · v" + s(b.Get("version")) + " · " + s(words.Wire(words.BlockType, b.Get("type"))) + blockStatus(b, choiceLabels(b)) + choicesMark(b) + " · deck #" +
		s(b.Get("document_id")) + " · " + Who(b.Get("owner")) + " · modified " + HM(b.Get("modified_at")) +
		" by " + Who(b.Get("modified_by"))
	if pyjson.Truthy(b.Get("archived")) {
		t += " · archived"
	}
	return t
}
