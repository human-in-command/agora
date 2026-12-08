// Review decks, made of blocks: assemblage (`travail`, its old name, remains
// as a hidden alias), bloc. A block is designated by its thread and its
// number; it is written without depositing the document again, with the
// version read (--version), mandatory. Remarks on a block (`bloc remarque`,
// text on standard input), and reading shows the block's status (decided by
// the human) and its remarks. `bloc ajouter --fichier <chemin>` drops a file
// directly in the document, without a message in the thread. `travail ouvrir
// --nature lire|trancher` (trancher by default, server side). Sections
// (`bloc ajouter --section`, "══ section #n · Title" at reading, `travail
// lire --section`), `bloc deplacer --avec-blocs` and `bloc restaurer`.
// `travail ouvrir --choix "Oui|Non" [--reprise Non]`. `bloc proposer` (the
// change of another's block); the `proposition` command is in
// proposals.go. `travail lire` shows at the top the document's global
// remarks. `bloc remarque --citation "…"` targets a passage of the block;
// reading shows the quote of each remark ("sur « … »"), and `travail lire`
// shows the remarks of each block under its text. "Resolved": `bloc
// resoudre|rouvrir <fil> <remarque>`, and reading marks "(résolue)" on the
// header of a resolved remark. `bloc remarque --repond <n>` answers remark n
// of this block; the server copies its anchor. The output says the answer,
// or that the target had no passage, and the server's neutral reminder if
// there is one; reading says "sur le même passage que #n". `bloc ajouter
// --section "Titre" --fichier x.png` — the context image carried by the
// section, displayed next to its text.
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

// -- review deck --

func (g *Operations) work(a A, _ *string) (Output, error) {
	thread := a.s("thread")
	switch a.s("operation") {
	case "open":
		if a.s("title") == "" {
			return Output{}, usage("open requires a title", "agora deck open "+thread+" --title \"Test plan\"")
		}
		body := pyjson.O("title", a.v("title"))
		if a.v("kind") != nil {
			body.Set("nature", words.Wire(words.DeckKind, a.v("kind")))
		}
		dest, err := askedAudience(a, "agora deck open")
		if err != nil {
			return Output{}, err
		}
		if dest != nil {
			body.Set("audience", dest)
		}
		choices, err := openingChoices(a, thread)
		if err != nil {
			return Output{}, err
		}
		if choices != nil {
			body.Set("choices", choices)
		}
		if a.v("display") != nil {
			body.Set("display", words.Wire(words.Display, a.v("display")))
		}
		if a.b("pin") {
			body.Set("pinned", true)
		}
		// pre-read the requested files at opening so as to fail before
		// creating an empty review deck if a path is invalid.
		files := pyjson.List(a.v("file"))
		type readyAttachment struct {
			name      string
			bytesList []byte
		}
		var readyOnes []readyAttachment
		if len(files) > 0 {
			if g.depositFile == nil {
				return Output{}, &OperationError{"DepotIndisponible"}
			}
			for _, f := range files {
				path := s(f)
				bytesList, err := ReadFile(path, MaxAttachment)
				if err != nil {
					return Output{}, err
				}
				readyOnes = append(readyOnes, readyAttachment{name: filepath.Base(path), bytesList: bytesList})
			}
		}
		r, raw, err := g.sending("POST", "/api/v3/threads/"+thread+"/decks"+secretOk(a), body)
		if err != nil {
			return Output{}, err
		}
		docID := s(r.Get("id"))
		var secret any
		if a.b("secret_ok") {
			secret = "true"
		}
		for _, p := range readyOnes {
			if _, err := g.depositFile("/api/v3/threads/"+thread+"/decks/"+docID+"/files"+
				Q(Param{"name", p.name}, Param{"allow_secret_like", secret}), p.bytesList); err != nil {
				return Output{}, err
			}
		}
		what := "deck"
		if s(r.Get("nature")) == "read" {
			what = "deck to read"
		}
		t := "ok " + what + " #" + docID + " \"" + OneLine(r.Get("title"), 100) + "\""
		if choices != nil {
			t += " · choices " + strings.Join(choiceLabels(r), " / ")
		}
		if len(readyOnes) == 1 {
			t += " · 1 file deposited"
		} else if len(readyOnes) > 1 {
			t += " · " + s(len(readyOnes)) + " files deposited"
		}
		return Output{Text: t + large(r.Get("display")) + pinMark(r) + " · thread " + thread + afterChoices(r), Raw: raw}, nil
	case "list":
		r, raw, err := g.get("/api/v3/threads/" + thread + "/decks" + Q(Param{"limit", 200}, Param{"archived", zeroArchives(a)}))
		if err != nil {
			return Output{}, err
		}
		var pins, others []string
		for _, x := range iterable(pyjson.Or(r.Get("items"), []any{})) {
			d := pyjson.Obj(x)
			line := "#" + s(d.Get("id")) + " \"" + OneLine(d.Get("title"), 100) + "\"" + archiveMark(d) + pinMark(d) + " · " +
				Who(d.Get("owner")) + " · " + nBlocks(d.Get("block_count")) + " · " + HM(d.Get("modified_at")) + audienceMark(d) + humanStateMark(d)
			if !pyjson.Truthy(d.Get("archived_at")) && pyjson.Truthy(d.Get("pinned_at")) {
				pins = append(pins, line)
			} else {
				others = append(others, line)
			}
		}
		lines := append(pins, others...)
		if len(lines) == 0 {
			return Output{Text: "no decks", Raw: raw}, nil
		}
		return Output{Text: attached(lines), Raw: raw}, nil
	}
	// read
	if a.v("d") == nil {
		return Output{}, usage("read requires the deck number", "agora deck read "+thread+" <n> (list: agora deck list "+thread+")")
	}
	var archives any
	if a.b("archived") {
		archives = "true"
	}
	d, raw, err := g.get("/api/v3/threads/" + thread + "/decks/" + a.s("d") +
		Q(Param{"archived", archives}, Param{"section", a.v("section")}))
	if err != nil {
		return Output{}, err
	}
	lines := []string{"# " + s(d.Get("title")) + " (deck #" + s(d.Get("id")) + pinMark(d) + " · " +
		Who(d.Get("owner")) + " · " + nBlocks(d.Get("block_count")) + audienceMark(d) + humanStateMark(d) + ")"}
	// archived (the human's "I'm done" included), it says so at the top
	if pyjson.Truthy(d.Get("archived_at")) {
		by := ""
		if p := s(pyjson.Or(d.Get("archived_by"), "")); p != "" {
			by = " by " + p
		}
		lines = append(lines, "archived"+by+" · "+HM(d.Get("archived_at"))+
			" — read-only; to reopen: agora restore-file "+thread+" deck "+s(d.Get("id")))
	}
	if l := choiceLabels(d); len(l) > 0 {
		lines = append(lines, "choices: "+strings.Join(l, " · "))
	}
	if globals := remarkLines(d.Get("global_remarks")); len(globals) > 0 {
		lines = append(append(lines, "", "deck remarks:"), globals...)
	}
	labels := documentLabels(d)
	for _, x := range iterable(pyjson.Or(d.Get("blocks"), []any{})) {
		b := pyjson.Obj(x)
		if s(b.Get("type")) == "section" {
			lines = append(lines, "", sectionHeader(b))
			if desc := s(pyjson.Or(b.Get("description"), "")); desc != "" {
				lines = append(lines, desc)
			}
			// the attachment the section carries (the context image)
			if b.Get("attachment") != nil {
				lines = append(lines, readAttachment(b))
			}
			lines = append(lines, blockRemarks(b)...)
			continue
		}
		lines = append(append(lines, "", blockHeader(b, labels), blockBody(b)), blockRemarks(b)...)
	}
	return Output{Text: attached(lines), Raw: raw}, nil
}

// openingChoices: --choix "Oui|Non|Je ne sais pas" as a list of labels;
// those of --reprise become {libelle, reprise}. The server bounds the rest
// (number, length, distinct keys).
func openingChoices(a A, thread string) ([]any, error) {
	if a.v("choice") == nil {
		if a.v("resume") != nil {
			return nil, usage("--resume requires --choice",
				"agora deck open "+thread+" --title \"…\" --choice \"Yes|No|Unsure\" --resume No")
		}
		return nil, nil
	}
	resumedList := map[string]bool{}
	for _, r := range strings.Split(a.s("resume"), "|") {
		if r = strings.TrimSpace(r); r != "" {
			resumedList[r] = true
		}
	}
	var choices []any
	for _, c := range strings.Split(a.s("choice"), "|") {
		c = strings.TrimSpace(c)
		if resumedList[c] {
			choices = append(choices, pyjson.O("label", c, "resume", true))
			delete(resumedList, c)
		} else {
			choices = append(choices, c)
		}
	}
	for r := range resumedList {
		return nil, usage("--resume "+r+" is not in --choice",
			"--resume names one or more of the choices, separated by |")
	}
	return choices, nil
}

// choiceLabels: the labels of the document's choices, in order.
func choiceLabels(d *pyjson.Object) []string {
	var l []string
	for _, x := range iterable(pyjson.Or(d.Get("choices"), []any{})) {
		l = append(l, s(pyjson.Obj(x).Get("label")))
	}
	return l
}

// documentLabels: the key of a choice to its label, in lowercase like
// the earlier statuses ("retenu").
func documentLabels(d *pyjson.Object) map[string]string {
	m := map[string]string{}
	for _, x := range iterable(pyjson.Or(d.Get("choices"), []any{})) {
		c := pyjson.Obj(x)
		m[s(c.Get("key"))] = strings.ToLower(s(c.Get("label")))
	}
	return m
}

// sectionHeader: "══ section #409 · Title · v2 · owner", marked if it is
// archived, with its remarks counted as for a block.
func sectionHeader(b *pyjson.Object) string {
	t := "══ section #" + s(b.Get("id")) + " · " + s(pyjson.Or(b.Get("heading"), "")) + " · v" +
		s(b.Get("version")) + " · " + Who(b.Get("owner"))
	if pyjson.Truthy(b.Get("archived")) {
		t += " · archived"
	}
	return t + nRemarks(b) + nPropositions(b)
}

func nBlocks(n any) string {
	if v, ok := pyjson.Int(n); ok && v == 1 {
		return "1 block"
	}
	return s(pyjson.Or(n, int64(0))) + " blocks"
}

func secretOk(a A) string {
	var p any
	if a.b("secret_ok") {
		p = "true"
	}
	return Q(Param{"allow_secret_like", p})
}

// blockHeader: "── block #412 · v3 · to review · owner · HH:MM", marked if it
// is archived, with the number of its remarks (read by agora block read).
// `labels`: those of the document's choices.
func blockHeader(b *pyjson.Object, labels map[string]string) string {
	t := "── block #" + s(b.Get("id")) + " · v" + s(b.Get("version")) + blockStatus(b, labels) + " · " +
		Who(b.Get("owner")) + " · " + HM(b.Get("modified_at"))
	if pyjson.Truthy(b.Get("archived")) {
		t += " · archived"
	}
	return t + nRemarks(b) + nPropositions(b)
}

func nRemarks(b *pyjson.Object) string {
	return account(len(iterable(pyjson.Or(b.Get("remarks"), []any{}))), "remark")
}

// nPropositions: the block's open proposals, counted.
func nPropositions(b *pyjson.Object) string {
	return account(len(iterable(pyjson.Or(b.Get("open_proposals"), []any{}))), "proposal")
}

func account(n int, what string) string {
	switch n {
	case 0:
		return ""
	case 1:
		return " · 1 " + what
	default:
		return " · " + strconv.Itoa(n) + " " + what + "s"
	}
}

// statusTexts: the status of a block as it reads.
var statusTexts = map[string]string{"to_review": "to review", "kept": "kept", "discarded": "discarded",
	"to_redo": "to redo"}

// blockStatus: "· to redo", nothing if the block carries none. A key outside
// the earlier statuses takes the label of the choice (`labels`), otherwise
// reads as is.
func blockStatus(b *pyjson.Object, labels map[string]string) string {
	st := s(pyjson.Or(b.Get("status"), ""))
	if st == "" {
		return ""
	}
	if l, ok := statusTexts[st]; ok {
		st = l
	} else if l, ok := labels[st]; ok {
		st = l
	}
	return " · " + st
}

// blockProposals: "open proposals: #15, #16", and how to read them; nothing
// if there are none.
func blockProposals(b *pyjson.Object, thread string) []string {
	var ids []string
	for _, x := range iterable(pyjson.Or(b.Get("open_proposals"), []any{})) {
		ids = append(ids, "#"+s(x))
	}
	if len(ids) == 0 {
		return nil
	}
	return []string{"", "open proposals: " + strings.Join(ids, ", ") +
		" (agora proposal read " + thread + " <n>)"}
}

func blockRemarks(b *pyjson.Object) []string {
	return remarkLines(b.Get("remarks"))
}

// remarkLines: each remark, "── remark #5 · who · HH:MM" (followed by
// "(resolved)" if it is), the passage it targets if any, then its text; those
// of a block or those of the document. A remark on the same passage as an
// earlier one (same anchor: a reply by --reply-to) says so, "· on the same
// passage as #403".
func remarkLines(remarks any) []string {
	var lines []string
	firstOne := map[string]string{}
	for _, x := range iterable(pyjson.Or(remarks, []any{})) {
		r := pyjson.Obj(x)
		head := "── remark #" + s(r.Get("id")) + " · " + Who(r.Get("by")) + " · " + HM(r.Get("at"))
		if r.Get("resolved_at") != nil {
			head += " (resolved)"
		}
		lines = append(lines, "", head)
		if c := remarkQuote(r); c != "" {
			key := pyjson.Dumps(r.Get("anchor"), -1)
			if n, ok := firstOne[key]; ok {
				c += " · on the same passage as #" + n
			} else {
				firstOne[key] = s(r.Get("id"))
			}
			lines = append(lines, c)
		}
		lines = append(lines, s(pyjson.Or(r.Get("body"), "")))
	}
	return lines
}

// remarkQuote: "on \"the passage\"", followed by "· passage modified" if the
// block has changed and the passage can no longer be found there; nothing
// without an anchor.
func remarkQuote(r *pyjson.Object) string {
	anchor := pyjson.Obj(r.Get("anchor"))
	if anchor == nil {
		return ""
	}
	t := "on \"" + OneLine(anchor.Get("quote"), 1000) + "\""
	if s(r.Get("anchor_state")) == "modified" {
		t += " · passage modified"
	}
	return t
}

// blockBody: the text of a text block; "[attachment #43 · name · type] caption"
// for an attachment.
func blockBody(b *pyjson.Object) string {
	if s(b.Get("type")) != "attachment" {
		return s(pyjson.Or(b.Get("content"), ""))
	}
	return readAttachment(b)
}

// readAttachment: "[attachment #43 · name · type] caption" — that of an
// attachment block, or the one a section carries.
func readAttachment(b *pyjson.Object) string {
	p := pyjson.Obj(b.Get("attachment"))
	t := "[attachment"
	if p != nil {
		t += " #" + s(p.Get("id")) + " · " + s(pyjson.Or(p.Get("name"), "?")) + " · " + s(pyjson.Or(p.Get("type"), "?"))
		if pyjson.Truthy(p.Get("deleted")) {
			t += " · deleted"
		}
	}
	t += "]"
	if l := s(pyjson.Or(b.Get("caption"), "")); l != "" {
		t += " " + l
	}
	return t
}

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
			"agora block read "+thread+" "+n+" gives the current version; if someone writes in the meantime, Agora refuses (stale_version): re-read, carry over, resend")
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
				"agora block edit "+thread+" "+n+" --version 3 <<'EOF' … EOF (text block); --caption \"…\" (attachment block, empty clears it)")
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
				"agora block move "+thread+" "+n+" --after 409 --version 3")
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
	if a.s("file") != "" && !section {
		if hasText || a.v("attachment") != nil {
			return Output{}, usage("add takes a single content: --file, --attachment, --section or text (standard input)",
				"agora block add "+thread+" "+doc+" --file screenshot.png --caption \"…\"; text goes in its own block")
		}
		return g.blockFile(a)
	}
	var body *pyjson.Object
	switch {
	case section:
		if a.s("file") != "" && a.v("attachment") != nil {
			return Output{}, usage("a section carries a single attachment: --file <path> (attached to the thread) or --attachment <n> (already attached), not both",
				"agora block add "+thread+" "+doc+" --section \"Context\" --file before.png")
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
			return g.fileSection(a, thread, doc, body)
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
		return Output{}, usage("add requires text (standard input), --file or --attachment, one of the three",
			"agora block add "+thread+" "+doc+" <<'EOF' … EOF; or --file screenshot.png --caption \"…\" (deposited in the deck); or --attachment 43 (already attached to the thread)")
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

// fileSection: the attachment first — the file attached to the thread
// (same route as agora attach) — then the section that carries it. A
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
				"\n— resume: agora block add " + thread + " " + doc + " --section \"…\" --attachment " + s(attachment.Get("id")),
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
func (g *Operations) blockFile(a A) (Output, error) {
	if g.depositFile == nil {
		return Output{}, &OperationError{"DepotIndisponible"}
	}
	thread, doc, path := a.s("thread"), a.s("n"), a.s("file")
	bytesList, err := ReadFile(path, MaxAttachment)
	if err != nil {
		return Output{}, err
	}
	var secret, confirm any
	if a.b("secret_ok") {
		secret = "true"
	}
	if a.b("confirm") {
		confirm = "true"
	}
	r, err := g.depositFile("/api/v3/threads/"+thread+"/decks/"+doc+"/files"+Q(Param{"name", filepath.Base(path)},
		Param{"caption", a.v("caption")}, Param{"after", a.v("after")}, Param{"allow_secret_like", secret},
		Param{"confirm", confirm}), bytesList)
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
			"agora block remark "+thread+" "+n+" <<'EOF' … EOF")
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

// blockResolve: resolves or reopens remark n; already in that state, Agora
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
	t := "block #" + s(b.Get("id")) + " · v" + s(b.Get("version")) + " · " + s(words.Wire(words.BlockType, b.Get("type"))) + blockStatus(b, nil) + " · deck #" +
		s(b.Get("document_id")) + " · " + Who(b.Get("owner")) + " · modified " + HM(b.Get("modified_at")) +
		" by " + Who(b.Get("modified_by"))
	if pyjson.Truthy(b.Get("archived")) {
		t += " · archived"
	}
	return t
}
