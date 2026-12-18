// Review decks, made of blocks: assemblage (`travail`, its old name, remains
// as a hidden alias), bloc. A block is designated by its thread and its
// number; it is written without depositing the document again, with the
// version read (--version), mandatory. Remarks on a block (`bloc remarque`,
// text on standard input), and reading shows the block's status (decided by
// the human) and its remarks. `bloc ajouter --fichier <chemin>` drops a file
// directly in the document, without a message in the thread. Sections
// (`bloc ajouter --section`, "══ section #n · Title" at reading, `travail
// lire --section`), `bloc deplacer --avec-blocs` and `bloc restaurer`.
// `bloc ajouter --choix "Oui|Non*"`: the choices of this block. `bloc proposer` (the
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
	"path/filepath"
	"strconv"
	"strings"

	"agora/connector/internal/pyjson"
	"agora/connector/internal/words"
)

// -- review deck --

func (g *Operations) work(a A, _ *string) (Output, error) {
	thread := a.s("thread")
	switch a.s("operation") {
	case "open":
		if a.s("title") == "" {
			return Output{}, usage("open requires a title", "odea deck open "+thread+" --title \"Test plan\"")
		}
		body := pyjson.O("title", a.v("title"))
		dest, err := askedAudience(a, "odea deck open")
		if err != nil {
			return Output{}, err
		}
		if dest != nil {
			body.Set("audience", dest)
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
		t := "ok deck #" + docID + " \"" + OneLine(r.Get("title"), 100) + "\""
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
		return Output{}, usage("read requires the deck number", "odea deck read "+thread+" <n> (list: odea deck list "+thread+")")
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
			" — read-only; to reopen: odea restore-file "+thread+" deck "+s(d.Get("id")))
	}
	if globals := remarkLines(d.Get("global_remarks")); len(globals) > 0 {
		lines = append(append(lines, "", "deck remarks:"), globals...)
	}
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
		lines = append(append(lines, "", blockHeader(b), blockBody(b)), blockRemarks(b)...)
	}
	return Output{Text: attached(lines), Raw: raw}, nil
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
// is archived, with the number of its remarks (read by odea block read).
func blockHeader(b *pyjson.Object) string {
	t := "── block #" + s(b.Get("id")) + " · v" + s(b.Get("version")) + blockStatus(b, choiceLabels(b)) + " · " +
		Who(b.Get("owner")) + " · " + HM(b.Get("modified_at")) + choicesMark(b) + placeMark(b)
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
		" (odea proposal read " + thread + " <n>)"}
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
