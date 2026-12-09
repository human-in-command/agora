// Panels of a deck: one `agora doc new` or `agora doc add` call writes one
// panel, with its own choices or without any, and every write answers with what
// the human will see.
package operations

import (
	"path/filepath"
	"strconv"
	"strings"

	"agora/connector/internal/pyjson"
)

// panelSummaryMax bounds the summary printed after a write.
const panelSummaryMax = 30

// panelDeposit is what one call writes in a deck.
type panelDeposit struct {
	section string
	text    string // "" without text
	files   []preReadFile
	choices []any // nil without choices
}

func (p panelDeposit) empty() bool {
	return p.section == "" && p.text == "" && len(p.files) == 0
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
	each := a.b("each")
	choices, _, err := panelChoices(a)
	if err != nil {
		return panelDeposit{}, err
	}
	p.choices = choices
	switch {
	case each && files == 0:
		return panelDeposit{}, usage("--each needs files: it makes one panel per --file",
			again+" --file a.png --file b.png --each --choices \"Keep|Redo*\"")
	case each && p.text != "":
		return panelDeposit{}, usage("--each makes one panel per file: the text would belong to none of them",
			"use --caption for each file, or write the text as its own panel in another call")
	case choices != nil && p.text == "" && files == 0:
		return panelDeposit{}, usage("--choices needs something to decide on: text or --file",
			"choices belong to a panel, not to the deck: "+again+" --file a.png --choices \"Keep|Redo*\"")
	case choices != nil && !each && panelContents(p.text, files) > 1:
		return panelDeposit{}, usage("--choices with several contents: which one is decided?",
			"one call per panel; or --each, with files only, for one panel per file with the same choices")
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

// depositPanels writes the section, the text then the files, each with the
// choices of the call (a section has none).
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
	if p.text != "" {
		body := pyjson.O("type", "text", "content", p.text)
		if p.choices != nil {
			body.Set("choices", p.choices)
		}
		br, raw, err := g.sending("POST", base+"/blocks", body)
		if err != nil {
			return d, err
		}
		d.raw = raw
		note(br.Get("round"))
		d.labels = append(d.labels, remember(br, p.text))
	}
	var choices any
	if p.choices != nil {
		choices = pyjson.Dumps(p.choices, -1)
	}
	for _, f := range p.files {
		var caption any
		if f.caption != "" {
			caption = f.caption
		}
		raw, err := g.depositFile(base+"/files"+
			Q(Param{"name", f.name}, Param{"caption", caption}, Param{"choices", choices}), f.data)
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
// one contains and its choices, and how many decisions the deck asks. Beyond
// `limit` lines (0: no limit), the last ones.
func panelSummary(d *pyjson.Object, thread string, limit int) []string {
	docID := s(d.Get("id"))
	var lines []string
	decisions := 0
	for i, x := range iterable(pyjson.Or(d.Get("blocks"), []any{})) {
		b := pyjson.Obj(x)
		if b == nil || pyjson.Truthy(b.Get("archived")) {
			continue
		}
		if s(b.Get("type")) == "section" {
			lines = append(lines, "  "+OneLine(b.Get("heading"), 80))
			continue
		}
		if pyjson.Truthy(b.Get("heading_only")) {
			lines = append(lines, "  "+OneLine(firstLine(s(b.Get("content"))), 80))
			continue
		}
		line := "  " + docID + "." + blockNumber(b, i) + "  " + panelContent(b)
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
