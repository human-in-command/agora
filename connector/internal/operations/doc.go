// Unified document and file operations: `odea doc` and `odea file`.
package operations

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"agora/connector/internal/local"
	"agora/connector/internal/pyjson"
)

func isPositiveInt(v string) bool {
	if v == "" {
		return false
	}
	n, err := strconv.ParseInt(v, 10, 64)
	return err == nil && n >= 0
}

func stringArgs(a A) []string {
	var out []string
	for _, x := range pyjson.List(a.v("args")) {
		out = append(out, s(x))
	}
	return out
}

func parseDocTarget(raw string) (deckID, blockRef string, err error) {
	if i := strings.IndexByte(raw, '.'); i >= 0 {
		deckID, blockRef = raw[:i], raw[i+1:]
		if !isPositiveInt(deckID) || !isPositiveInt(blockRef) {
			return "", "", usage("invalid document target "+raw, "expected <n> or <n>.<block> (positive integers)")
		}
		return deckID, blockRef, nil
	}
	if !isPositiveInt(raw) {
		return "", "", usage("invalid document number "+raw, "expected <n> or <n>.<block>")
	}
	return raw, "", nil
}

func docActionName(raw string) string {
	switch raw {
	case "new", "nouveau":
		return "new"
	case "add", "ajouter":
		return "add"
	case "edit", "modifier":
		return "edit"
	case "reply", "repondre":
		return "reply"
	case "ready", "pret":
		return "ready"
	case "attach", "rattacher":
		return "attach"
	case "detach", "detacher":
		return "detach"
	case "archive", "archiver":
		return "archive"
	case "restore", "restaurer":
		return "restore"
	case "pin", "epingler":
		return "pin"
	case "unpin", "desepingler":
		return "unpin"
	default:
		return ""
	}
}

func (g *Operations) doc(a A, text *string) (Output, error) {
	target := a.s("target")
	rest := stringArgs(a)
	if isPositiveInt(target) {
		if len(rest) == 0 {
			return g.docList(target)
		}
		if len(rest) == 1 {
			return g.docRead(target, rest[0])
		}
		return Output{}, usage("too many arguments for reading a document", "odea doc <thread> [<n>[.<block>]]")
	}
	act := docActionName(target)
	if act == "" {
		return Output{}, usage("unknown doc action "+target, "odea doc <thread> [<n>[.<block>]] | odea doc new|add|edit|reply|ready|attach|detach|archive|restore|pin|unpin …")
	}
	switch act {
	case "new":
		return g.docNew(a, rest, text)
	case "add":
		return g.docAdd(a, rest, text)
	case "edit":
		return g.docEdit(a, rest, text)
	case "reply":
		return g.docReply(a, rest, text)
	case "ready":
		return g.docReady(a, rest)
	case "attach":
		return g.docAttach(a, rest)
	case "detach":
		return g.docDetach(a, rest)
	default:
		return g.docStateAction(act, rest)
	}
}

func docStateLabel(d *pyjson.Object) string {
	st := s(pyjson.Or(d.Get("state"), ""))
	if st == "" {
		return "ready"
	}
	return st
}

func docNatureLabel(d *pyjson.Object) string {
	if s(pyjson.Or(d.Get("nature"), "")) == "read" {
		return "to read"
	}
	return "to decide"
}

func docRoundLabel(d *pyjson.Object) string {
	r, ok := pyjson.Int(d.Get("round"))
	if !ok || r < 1 {
		r = 1
	}
	return "round " + strconv.FormatInt(r, 10)
}

// -- doc list --

func docMultiThreadMark(d *pyjson.Object) string {
	if d == nil {
		return ""
	}
	if d.Has("is_origin") && !pyjson.Truthy(d.Get("is_origin")) {
		var parts []string
		if oid, ok := pyjson.Int(d.Get("origin_thread_id")); ok && oid > 0 {
			parts = append(parts, fmt.Sprintf("from thread #%d", oid))
		}
		if s(pyjson.Or(d.Get("effective_access_mode"), d.Get("access_mode"))) == "read" {
			parts = append(parts, "read-only")
		}
		if len(parts) > 0 {
			return " · " + strings.Join(parts, " · ")
		}
		return ""
	}
	if n, ok := pyjson.Int(d.Get("attached_count")); ok && n > 0 {
		word := "thread"
		if n > 1 {
			word = "threads"
		}
		return fmt.Sprintf(" · +%d %s", n, word)
	}
	return ""
}

func (g *Operations) docList(thread string) (Output, error) {
	r, raw, err := g.get("/api/v3/threads/" + thread + "/decks" + Q(Param{"limit", 200}))
	if err != nil {
		return Output{}, err
	}
	var pins, others []string
	for _, x := range iterable(pyjson.Or(r.Get("items"), []any{})) {
		d := pyjson.Obj(x)
		line := "#" + s(d.Get("id")) + " \"" + OneLine(d.Get("title"), 100) + "\"" + archiveMark(d) + pinMark(d) +
			" · " + docStateLabel(d) + " · " + docNatureLabel(d) + " · " + docRoundLabel(d) +
			" · " + nBlocks(d.Get("block_count")) + " · " + Who(d.Get("owner")) + audienceMark(d) + docMultiThreadMark(d)
		if !pyjson.Truthy(d.Get("archived_at")) && pyjson.Truthy(d.Get("pinned_at")) {
			pins = append(pins, line)
		} else {
			others = append(others, line)
		}
	}
	lines := append(pins, others...)
	if len(lines) == 0 {
		return Output{Text: "no documents", Raw: raw}, nil
	}
	return Output{Text: attached(lines), Raw: raw}, nil
}

// -- doc read --

func blockNumber(b *pyjson.Object, index int) string {
	if p, ok := pyjson.Int(b.Get("position")); ok && p > 0 {
		return strconv.FormatInt(p, 10)
	}
	return strconv.Itoa(index + 1)
}

func (g *Operations) cacheDeckBlocks(thread, deckID string, d *pyjson.Object) {
	if g.blockCache == nil || d == nil {
		return
	}
	var activeBlockID string
	activeCount := 0
	for i, x := range iterable(pyjson.Or(d.Get("blocks"), []any{})) {
		b := pyjson.Obj(x)
		if b == nil {
			continue
		}
		bid := s(b.Get("id"))
		ver, _ := pyjson.Int(b.Get("version"))
		pos := blockNumber(b, i)
		content := s(pyjson.Or(b.Get("content"), ""))
		g.blockCache.RememberBlock(g.sid, thread, deckID, pos, bid, ver, content)
		if !pyjson.Truthy(b.Get("archived")) && s(b.Get("type")) != "section" {
			activeCount++
			activeBlockID = bid
		}
	}
	if activeCount == 1 && activeBlockID != "" {
		g.blockCache.RememberSingleBlock(g.sid, thread, deckID, activeBlockID)
	}
}

func (g *Operations) docRead(thread, rawTarget string) (Output, error) {
	deckID, blockRef, err := parseDocTarget(rawTarget)
	if err != nil {
		return Output{}, err
	}
	d, raw, err := g.get("/api/v3/threads/" + thread + "/decks/" + deckID)
	if err != nil {
		return Output{}, err
	}
	g.cacheDeckBlocks(thread, deckID, d)
	blocks := iterable(pyjson.Or(d.Get("blocks"), []any{}))

	if blockRef != "" {
		b, pos := matchDeckBlock(blocks, blockRef)
		if b == nil {
			return Output{}, &local.LocalRefusal{
				Code:     "not_found",
				Why:      "block " + deckID + "." + blockRef + " not found in document #" + deckID,
				WhatToDo: "read the whole document: odea doc " + thread + " " + deckID,
			}
		}
		lines := formatDocBlock(deckID, pos, b)
		return Output{Text: attached(lines), Raw: raw}, nil
	}

	lines := []string{
		"# " + s(d.Get("title")) + " (doc #" + s(d.Get("id")) + pinMark(d) +
			" · " + docStateLabel(d) + " · " + docNatureLabel(d) + " · " + docRoundLabel(d) +
			" · " + nBlocks(d.Get("block_count")) + " · " + Who(d.Get("owner")) + audienceMark(d) + ")",
	}
	if d.Has("is_origin") && !pyjson.Truthy(d.Get("is_origin")) {
		if oid, ok := pyjson.Int(d.Get("origin_thread_id")); ok && oid > 0 {
			meta := "attached from thread #" + strconv.FormatInt(oid, 10)
			if subj := OneLine(d.Get("origin_thread_subject"), 80); subj != "" {
				meta = "attached from thread \"" + subj + "\" (#" + strconv.FormatInt(oid, 10) + ")"
			}
			if s(pyjson.Or(d.Get("effective_access_mode"), d.Get("access_mode"))) == "read" {
				meta += " · read-only"
			}
			lines = append(lines, meta)
		}
	} else if attached := iterable(pyjson.Or(d.Get("attached_threads"), []any{})); len(attached) > 0 {
		var shared []string
		for _, ax := range attached {
			ao := pyjson.Obj(ax)
			if ao == nil {
				continue
			}
			item := "#" + s(ao.Get("thread_id"))
			if subj := OneLine(ao.Get("thread_subject"), 60); subj != "" {
				item += " \"" + subj + "\""
			}
			if s(ao.Get("access_mode")) == "read" {
				item += " [read-only]"
			}
			shared = append(shared, item)
		}
		if len(shared) > 0 {
			lines = append(lines, "shared in: "+strings.Join(shared, ", "))
		}
	}
	if pyjson.Truthy(d.Get("archived_at")) {
		by := ""
		if p := s(pyjson.Or(d.Get("archived_by"), "")); p != "" {
			by = " by " + p
		}
		lines = append(lines, "archived"+by+" · "+HM(d.Get("archived_at"))+
			" — read-only; to restore: odea doc restore "+thread+" "+s(d.Get("id")))
	}
	if globals := remarkLines(d.Get("global_remarks")); len(globals) > 0 {
		lines = append(append(lines, "", "document remarks:"), globals...)
	}
	for i, x := range blocks {
		b := pyjson.Obj(x)
		pos := blockNumber(b, i)
		lines = append(lines, "")
		lines = append(lines, formatDocBlock(deckID, pos, b)...)
	}
	return Output{Text: attached(lines), Raw: raw}, nil
}

func formatDocBlock(deckID, pos string, b *pyjson.Object) []string {
	label := deckID + "." + pos
	if s(b.Get("type")) == "section" {
		head := "══ " + label + " section · " + s(pyjson.Or(b.Get("heading"), "")) + " · v" +
			s(b.Get("version")) + " · " + Who(b.Get("owner"))
		if pyjson.Truthy(b.Get("archived")) {
			head += " · archived"
		}
		head += nRemarks(b)
		lines := []string{head}
		if desc := s(pyjson.Or(b.Get("description"), "")); desc != "" {
			lines = append(lines, desc)
		}
		if b.Get("attachment") != nil {
			lines = append(lines, readAttachment(b))
		}
		return append(lines, blockRemarks(b)...)
	}
	head := "── " + label + " · v" + s(b.Get("version")) + blockStatus(b, choiceLabels(b)) + " · " +
		Who(b.Get("owner")) + " · " + HM(b.Get("modified_at")) + choicesMark(b) + placeMark(b)
	if pyjson.Truthy(b.Get("archived")) {
		head += " · archived"
	}
	head += nRemarks(b)
	lines := []string{head, blockBody(b)}
	return append(lines, blockRemarks(b)...)
}

func matchDeckBlock(blocks []any, blockRef string) (*pyjson.Object, string) {
	// First match by position / 1-based index (matches <n>.<pos> printed by doc read).
	for i, x := range blocks {
		b := pyjson.Obj(x)
		if b == nil {
			continue
		}
		pos := blockNumber(b, i)
		if pos == blockRef {
			return b, pos
		}
	}
	// Fallback: match by raw block ID.
	for i, x := range blocks {
		b := pyjson.Obj(x)
		if b == nil {
			continue
		}
		if s(b.Get("id")) == blockRef {
			return b, blockNumber(b, i)
		}
	}
	return nil, ""
}

func resolveSingleBlock(blocks []any, deckID string) (*pyjson.Object, string, error) {
	var found *pyjson.Object
	var foundPos string
	count := 0
	for i, x := range blocks {
		b := pyjson.Obj(x)
		if b == nil || pyjson.Truthy(b.Get("archived")) || s(b.Get("type")) == "section" {
			continue
		}
		count++
		found = b
		foundPos = blockNumber(b, i)
	}
	if count == 0 {
		return nil, "", usage("document #"+deckID+" has no editable block", "add a block first with odea doc add")
	}
	if count > 1 {
		return nil, "", usage(fmt.Sprintf("document #%s has %d blocks: specify %s.<block>", deckID, count, deckID),
			"read the document first with odea doc <thread> "+deckID)
	}
	return found, foundPos, nil
}

// -- choice parsing --

var accentFold = map[rune]rune{
	'à': 'a', 'á': 'a', 'â': 'a', 'ã': 'a', 'ä': 'a', 'å': 'a',
	'ç': 'c',
	'è': 'e', 'é': 'e', 'ê': 'e', 'ë': 'e',
	'ì': 'i', 'í': 'i', 'î': 'i', 'ï': 'i',
	'ñ': 'n',
	'ò': 'o', 'ó': 'o', 'ô': 'o', 'õ': 'o', 'ö': 'o',
	'ù': 'u', 'ú': 'u', 'û': 'u', 'ü': 'u',
	'ý': 'y', 'ÿ': 'y',
}

func slugifyChoiceKey(label string) string {
	var b strings.Builder
	prevUnderscore := false
	for _, r := range strings.ToLower(strings.TrimSpace(label)) {
		if mapped, ok := accentFold[r]; ok {
			r = mapped
		}
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			prevUnderscore = false
		case r == '_' || r == '-' || unicode.IsSpace(r):
			if b.Len() > 0 && !prevUnderscore {
				b.WriteByte('_')
				prevUnderscore = true
			}
		}
		if b.Len() >= 40 {
			break
		}
	}
	key := strings.Trim(b.String(), "_")
	switch key {
	case "retenu":
		return "kept"
	case "a_refaire":
		return "to_redo"
	case "ecarte":
		return "discarded"
	case "a_voir":
		return "to_review"
	default:
		return key
	}
}

// parseDocChoices parses `--choices "A|B*|C"` into canonical choice objects
// `[{"key","label","resume"}]`, enforcing 2..4 distinct entries.
func parseDocChoices(raw string) ([]any, error) {
	parts := strings.Split(raw, "|")
	if len(parts) < 2 || len(parts) > 4 {
		return nil, usage("--choices requires 2 to 4 entries separated by |",
			"--choices \"Keep|Redo*|Discard\" (the * marks a choice that sends the panel back to you)")
	}
	seen := map[string]bool{}
	out := make([]any, 0, len(parts))
	for _, p := range parts {
		label := strings.TrimSpace(p)
		resume := false
		if strings.HasSuffix(label, "*") {
			resume = true
			label = strings.TrimSpace(strings.TrimSuffix(label, "*"))
		}
		if label == "" || len([]rune(label)) > 40 {
			return nil, usage("each choice label must be 1 to 40 characters",
				"--choices \"Keep|Redo*|Discard\"")
		}
		key := slugifyChoiceKey(label)
		if key == "" || key == "to_review" {
			return nil, usage("invalid choice key for "+label, "choose another label (to_review is reserved)")
		}
		if seen[key] {
			return nil, usage("duplicate choice key "+key, "every choice must have a distinct key")
		}
		seen[key] = true
		out = append(out, pyjson.O("key", key, "label", label, "resume", resume))
	}
	return out, nil
}

// -- doc new --

type preReadFile struct {
	name    string
	caption string
	data    []byte
}

func preReadDocFiles(a A) ([]preReadFile, error) {
	files := pyjson.List(a.v("file"))
	if len(files) == 0 {
		return nil, nil
	}
	captions := pyjson.List(a.v("caption"))
	out := make([]preReadFile, 0, len(files))
	for i, f := range files {
		path := s(f)
		data, err := ReadFile(path, MaxAttachment)
		if err != nil {
			return nil, err
		}
		capText := ""
		if i < len(captions) {
			capText = s(captions[i])
		}
		out = append(out, preReadFile{name: filepath.Base(path), caption: capText, data: data})
	}
	return out, nil
}

func (g *Operations) docNew(a A, rest []string, text *string) (Output, error) {
	if len(rest) < 2 || !isPositiveInt(rest[0]) {
		return Output{}, usage("doc new requires <thread> and \"<title>\"",
			"odea doc new <thread> \"Title\" [--section \"T\"] [--title \"C\"] [--file F [--caption L]]... [--choices \"A|B*|C\"] [--each [--beside]] [--for agents] [--ready]")
	}
	thread := rest[0]
	title := strings.TrimSpace(strings.Join(rest[1:], " "))
	if title == "" {
		return Output{}, usage("doc new requires a non-empty title", "odea doc new "+thread+" \"Title\"")
	}
	panel, err := readPanelDeposit(a, text, "odea doc new "+thread+" \"Title\"")
	if err != nil {
		return Output{}, err
	}
	if panel.beside && (!panel.each || len(panel.files) < 2) {
		return Output{}, usage("--beside: the first panel of a document has no panel to stand beside",
			"drop --beside, then place the next panel beside this one")
	}
	audience := a.s("for")
	if audience == "agents" && panel.choices != nil {
		return Output{}, usage("--choices on a document for agents: only the human takes decisions",
			"drop --choices, or drop --for agents")
	}
	deliver := a.b("ready") && audience != "agents"
	if deliver && panel.empty() {
		return Output{}, usage("--ready delivers the document: it has no panel yet",
			"add its panels with odea doc add, then odea doc ready "+thread+" <n>")
	}
	if len(panel.files) > 0 && g.depositFile == nil {
		return Output{}, &OperationError{"DepotIndisponible"}
	}
	state := "draft"
	if audience == "agents" {
		state = "ready"
	}
	body := pyjson.O("title", title, "state", state)
	if audience != "" {
		body.Set("audience", audience)
	}
	r, raw, err := g.sending("POST", "/api/v3/threads/"+thread+"/decks", body)
	if err != nil {
		return Output{}, err
	}
	docID := s(r.Get("id"))
	added, err := g.depositPanels(thread, docID, panel)
	if err != nil {
		return Output{}, err
	}
	if deliver {
		// delivered once its panels are there: the thread announces what it really asks.
		if _, _, err := g.sending("POST", "/api/v3/threads/"+thread+"/decks/"+docID+"/ready",
			pyjson.O("withdraw", false)); err != nil {
			return Output{}, err
		}
		state = "ready"
	}
	line := "ok doc #" + docID + " \"" + OneLine(r.Get("title"), 100) + "\" · " + state
	if len(added.labels) > 0 {
		line += " · added " + strings.Join(added.labels, ", ")
	}
	line += " · thread " + thread
	if panel.contents() == 1 {
		g.rememberOnlyBlock(thread, docID, added)
	}
	return Output{Text: g.seenByHuman(line, thread, docID, false), Raw: raw}, nil
}

// -- doc add --

func (g *Operations) docAdd(a A, rest []string, text *string) (Output, error) {
	if len(rest) != 2 || !isPositiveInt(rest[0]) || !isPositiveInt(rest[1]) {
		return Output{}, usage("doc add requires <thread> <n>, and the text on standard input",
			"odea doc add <thread> <n> [--section \"T\"] [--title \"C\"] [--file F [--caption L]]... [--choices \"A|B*|C\"] [--each] [--beside]")
	}
	thread, docID := rest[0], rest[1]
	panel, err := readPanelDeposit(a, text, "odea doc add "+thread+" "+docID)
	if err != nil {
		return Output{}, err
	}
	if panel.empty() {
		return Output{}, usage("doc add requires text on standard input, --file, or --section",
			"odea doc add "+thread+" "+docID+" --file a.png --caption \"…\"")
	}
	if len(panel.files) > 0 && g.depositFile == nil {
		return Output{}, &OperationError{"DepotIndisponible"}
	}
	added, err := g.depositPanels(thread, docID, panel)
	if err != nil {
		return Output{}, err
	}
	line := "ok added " + strings.Join(added.labels, ", ") + " to doc #" + docID
	if added.round > 0 {
		line += fmt.Sprintf(" · round %d", added.round)
	}
	line += " · thread " + thread
	return Output{Text: g.seenByHuman(line, thread, docID, false), Raw: added.raw}, nil
}
