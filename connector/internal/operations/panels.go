// Panels of a deck: one `agora doc new` or `agora doc add` call writes one
// panel, a title, text and files together, with one set of choices or without
// any, and every write answers with what the human will see.
package operations

import (
	"path/filepath"
	"strconv"
	"strings"

	"agora/connector/internal/pyjson"
)

// panelSummaryMax bounds the summary printed after a write.
const panelSummaryMax = 30

// maxPanelsPerRow: as many panels side by side as the server accepts.
const maxPanelsPerRow = 3

// panelDeposit is what one call writes in a deck.
type panelDeposit struct {
	section string
	text    string // its title included; "" without text
	files   []preReadFile
	choices []any // nil without choices
	each    bool  // one panel per file, instead of one panel for all
	beside  bool  // one panel: beside the previous one; several: side by side
}

func (p panelDeposit) empty() bool {
	return p.section == "" && p.contents() == 0
}

// contents: how many blocks the panel is made of.
func (p panelDeposit) contents() int {
	return panelContents(p.text, len(p.files))
}

// panelChoices reads --choices: given tells whether the option is there, and a
// nil list then means that the panel has no choice ("none").
func panelChoices(a A) (choices []any, given bool, err error) {
	if a.v("choices") == nil {
		return nil, false, nil
	}
	raw := strings.TrimSpace(a.s("choices"))
	if strings.EqualFold(raw, "none") {
		return nil, true, nil
	}
	choices, err = parseDocChoices(raw)
	return choices, true, err
}

// readPanelDeposit checks the options of one call and reads its files, before
// any request: a refused call leaves nothing behind. `again` is the command to
// retry, without its options.
func readPanelDeposit(a A, text *string, again string) (panelDeposit, error) {
	p := panelDeposit{section: a.s("section")}
	if text != nil && strings.TrimSpace(*text) != "" {
		p.text = *text
	}
	files := len(pyjson.List(a.v("file")))
	title := OneLine(a.s("title"), 200)
	each := a.b("each")
	p.each = each
	choices, _, err := panelChoices(a)
	if err != nil {
		return panelDeposit{}, err
	}
	p.choices = choices
	p.beside = a.b("beside")
	contents := panelContents(p.text, files)
	switch {
	case a.b("below"):
		return panelDeposit{}, usage("--below goes with doc edit: a new panel is already below the previous one",
			"drop --below")
	case p.beside && contents == 0:
		return panelDeposit{}, usage("--beside places a panel: it needs text or --file",
			again+" --file b.png --choices \"Keep|Redo*\" --beside")
	case p.beside && !each && p.section != "":
		return panelDeposit{}, usage("--beside with --section: the first panel of a chapter has no panel to stand beside",
			"drop --beside, then place the next panel beside this one")
	case p.beside && each && contents > maxPanelsPerRow:
		return panelDeposit{}, usage("--beside: a row holds "+strconv.Itoa(maxPanelsPerRow)+" panels at most",
			"one call per row")
	case title != "" && contents == 0:
		return panelDeposit{}, usage("--title names a panel: it needs text or --file",
			again+" --title \"Option C\" --file c.png; for a chapter heading: --section")
	case each && title != "":
		return panelDeposit{}, usage("--each makes one panel per file: the title would belong to none of them",
			"use --caption for each file, or drop --each for one panel with all the files")
	case each && files == 0:
		return panelDeposit{}, usage("--each needs files: it makes one panel per --file",
			again+" --file a.png --file b.png --each --choices \"Keep|Redo*\"")
	case each && p.text != "":
		return panelDeposit{}, usage("--each makes one panel per file: the text would belong to none of them",
			"use --caption for each file, or write the text as its own panel in another call")
	case choices != nil && p.text == "" && files == 0:
		return panelDeposit{}, usage("--choices needs something to decide on: text or --file",
			"choices belong to a panel, not to the deck: "+again+" --file a.png --choices \"Keep|Redo*\"")
	}
	if title != "" {
		p.text = strings.TrimRight("## "+title+"\n\n"+p.text, "\n")
	}
	p.files, err = preReadDocFiles(a)
	return p, err
}

func panelContents(text string, files int) int {
	if text != "" {
		return files + 1
	}
	return files
}

// depositedPanels is what the server answered to a deposit.
type depositedPanels struct {
	labels []string // "1700.4", "1700.5 (b.png)", in order
	lastID string   // the last block written, section excepted
	round  int64
	raw    any
}

// depositPanels writes the section, then the panel of the call: its text and
// title, then its files. The first of these blocks opens the panel and carries its
// choices and its place; the others join it. With --each, each file is a panel.
func (g *Operations) depositPanels(thread, docID string, p panelDeposit) (depositedPanels, error) {
	var d depositedPanels
	base := "/api/v3/threads/" + thread + "/decks/" + docID
	note := func(round any) {
		if rv, ok := pyjson.Int(round); ok && rv > 0 {
			d.round = rv
		}
	}
	remember := func(b *pyjson.Object, content string) string {
		pos := blockNumber(b, 0)
		d.lastID = s(b.Get("id"))
		if g.blockCache != nil {
			ver, _ := pyjson.Int(b.Get("version"))
			g.blockCache.RememberBlock(g.sid, thread, docID, pos, d.lastID, ver, content)
		}
		return docID + "." + pos
	}
	if p.section != "" {
		br, raw, err := g.sending("POST", base+"/blocks", pyjson.O("type", "section", "content", "## "+p.section))
		if err != nil {
			return d, err
		}
		d.raw = raw
		note(br.Get("round"))
		d.labels = append(d.labels, "section \""+OneLine(p.section, 60)+"\"")
	}
	opening := "" // the block that opens the panel, once there
	if p.text != "" {
		body := pyjson.O("type", "text", "content", p.text)
		if p.choices != nil {
			body.Set("choices", p.choices)
		}
		if p.beside {
			body.Set("beside", true)
		}
		br, raw, err := g.sending("POST", base+"/blocks", body)
		if err != nil {
			return d, err
		}
		d.raw = raw
		note(br.Get("round"))
		d.labels = append(d.labels, remember(br, p.text))
		opening = d.lastID
	}
	var choices any
	if p.choices != nil {
		choices = pyjson.Dumps(p.choices, -1)
	}
	for i, f := range p.files {
		var caption, beside, panel any
		// --each: the first file opens the row
		if p.beside && (i > 0 || !p.each || len(p.files) == 1) {
			beside = "true"
		}
		if f.caption != "" {
			caption = f.caption
		}
		fileChoices := choices
		if opening != "" {
			panel, fileChoices, beside = opening, nil, nil
		}
		raw, err := g.depositFile(base+"/files"+
			Q(Param{"name", f.name}, Param{"caption", caption}, Param{"choices", fileChoices}, Param{"beside", beside}, Param{"panel", panel}), f.data)
		if err != nil {
			return d, err
		}
		d.raw = raw
		o, err := obj(raw)
		if err != nil {
			continue
		}
		note(o.Get("round"))
		if b := pyjson.Obj(o.Get("block")); b != nil {
			d.labels = append(d.labels, remember(b, "")+" ("+f.name+")")
			if !p.each && opening == "" {
				opening = d.lastID
			}
		} else {
			d.labels = append(d.labels, f.name)
		}
	}
	return d, nil
}

// rememberOnlyBlock lets `agora doc edit <thread> <n>` find the single panel just
// written in a new deck, without reading it again.
func (g *Operations) rememberOnlyBlock(thread, docID string, d depositedPanels) {
	if g.blockCache != nil && d.lastID != "" {
		g.blockCache.RememberSingleBlock(g.sid, thread, docID, d.lastID)
	}
}

// seenByHuman appends to the line of a write what the human will see of the
// deck. The write is already done: a failed reading only says where to look.
func (g *Operations) seenByHuman(line, thread, docID string, full bool) string {
	d, _, err := g.get("/api/v3/threads/" + thread + "/decks/" + docID)
	if err != nil || d == nil || d.Get("blocks") == nil {
		return line + "\nWhat the human will see: agora doc " + thread + " " + docID
	}
	limit := panelSummaryMax
	if full {
		limit = 0
	}
	return line + "\n" + attached(panelSummary(d, thread, limit))
}

// panelSummary: what the human will see of a deck, panel by panel: what each
// one holds (a "+" line for each content beyond the first), its choices and its place,
// and how many decisions the deck asks. Beyond `limit` lines (0: no limit), the last ones.
func panelSummary(d *pyjson.Object, thread string, limit int) []string {
	docID := s(d.Get("id"))
	var lines []string
	decisions := 0
	previous := "" // the panel before, "" at the top of a deck or a chapter
	for i, x := range iterable(pyjson.Or(d.Get("blocks"), []any{})) {
		b := pyjson.Obj(x)
		if b == nil || pyjson.Truthy(b.Get("archived")) {
			continue
		}
		if s(b.Get("type")) == "section" {
			lines = append(lines, "  "+OneLine(b.Get("heading"), 80))
			previous = ""
			continue
		}
		if pyjson.Truthy(b.Get("heading_only")) {
			lines = append(lines, "  "+OneLine(firstLine(s(b.Get("content"))), 80))
			previous = ""
			continue
		}
		label := docID + "." + blockNumber(b, i)
		if b.Get("panel") != nil {
			lines = append(lines, "    + "+label+"  "+panelContent(b))
			continue
		}
		line := "  " + label + "  " + panelContent(b)
		choices := iterable(pyjson.Or(b.Get("choices"), []any{}))
		if len(choices) == 0 {
			line += " · no choices"
		} else {
			decisions++
			line += " · choices: " + choiceList(choices)
			if st := s(pyjson.Or(b.Get("status"), "")); st != "" && st != "to_review" {
				line += " · decided: " + decidedLabel(b, st)
			}
		}
		if previous != "" && pyjson.Truthy(b.Get("beside")) {
			line += " · beside " + previous
		}
		previous = label
		lines = append(lines, line)
	}
	head := "What the human will see"
	if s(d.Get("audience")) == "agents" {
		head = "For agents, not for the human"
	}
	head += " · \"" + OneLine(d.Get("title"), 80) + "\" · "
	if docStateLabel(d) == "draft" {
		head += "draft, not delivered"
	} else {
		head += "delivered"
	}
	switch decisions {
	case 0:
		head += " · no decision asked"
	case 1:
		head += " · 1 decision"
	default:
		head += " · " + strconv.Itoa(decisions) + " decisions"
	}
	if len(lines) == 0 {
		lines = []string{"  (no panel yet)"}
	}
	if limit > 0 && len(lines) > limit {
		cut := len(lines) - limit
		lines = append([]string{"  … " + strconv.Itoa(cut) + " more above (agora doc " + thread + " " + docID + ")"}, lines[cut:]...)
	}
	return append([]string{head}, lines...)
}

// firstLine: the first line of a text that says something, without the hashes
// of a title.
func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return strings.TrimLeft(line, "# ")
}

// panelContent: `text "first words…"`, `image a.png "caption"`, `file a.pdf`.
func panelContent(b *pyjson.Object) string {
	if s(b.Get("type")) != "attachment" {
		return "text \"" + OneLine(firstLine(s(pyjson.Or(b.Get("content"), ""))), 60) + "\""
	}
	p := pyjson.Obj(orElse(b.Get("attachment")))
	name, kind := s(pyjson.Or(p.Get("name"), "?")), "file"
	if strings.HasPrefix(s(pyjson.Or(p.Get("type"), "")), "image/") {
		kind = "image"
	}
	out := kind + " " + filepath.Base(name)
	if c := OneLine(b.Get("caption"), 60); c != "" {
		out += " \"" + c + "\""
	}
	return out
}

// choiceList: "Keep | Redo*", as --choices takes them.
func choiceList(choices []any) string {
	var l []string
	for _, x := range choices {
		c := pyjson.Obj(x)
		label := s(c.Get("label"))
		if pyjson.Truthy(c.Get("resume")) {
			label += "*"
		}
		l = append(l, label)
	}
	return strings.Join(l, " | ")
}

func decidedLabel(b *pyjson.Object, status string) string {
	for _, x := range iterable(pyjson.Or(b.Get("choices"), []any{})) {
		if c := pyjson.Obj(x); s(c.Get("key")) == status {
			return s(c.Get("label"))
		}
	}
	return status
}

// choicesMark: " · choices: Keep | Redo*" on the line of a block, nothing
// without choices.
func choicesMark(b *pyjson.Object) string {
	if choices := iterable(pyjson.Or(b.Get("choices"), []any{})); len(choices) > 0 {
		return " · choices: " + choiceList(choices)
	}
	return ""
}

// placeMark: where a block stands: in the panel above it, or beside it.
func placeMark(b *pyjson.Object) string {
	if b.Get("panel") != nil {
		return " · in the panel above"
	}
	if pyjson.Truthy(b.Get("beside")) {
		return " · beside"
	}
	return ""
}

// choiceLabels: the key of each choice of a block to its label, in lowercase
// like the earlier statuses ("kept").
func choiceLabels(b *pyjson.Object) map[string]string {
	m := map[string]string{}
	for _, x := range iterable(pyjson.Or(b.Get("choices"), []any{})) {
		c := pyjson.Obj(x)
		m[s(c.Get("key"))] = strings.ToLower(s(c.Get("label")))
	}
	return m
}
