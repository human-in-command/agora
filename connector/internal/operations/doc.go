// Unified document and file operations: `odea doc` and `odea file`.
package operations

import (
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"agora/connector/internal/api"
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

// -- doc edit --

func (g *Operations) resolveBlockForEdit(thread, deckID, blockRef string) (blockID, pos string, ver int64, replaceNotice string, err error) {
	if g.blockCache != nil {
		if bid, entry, ok := g.blockCache.ResolveTarget(g.sid, thread, deckID, blockRef); ok && entry.Version > 0 {
			p := blockRef
			if p == "" {
				p = "1"
			}
			return bid, p, entry.Version, "", nil
		}
	}
	d, _, err := g.get("/api/v3/threads/" + thread + "/decks/" + deckID)
	if err != nil {
		return "", "", 0, "", err
	}
	g.cacheDeckBlocks(thread, deckID, d)
	blocks := iterable(pyjson.Or(d.Get("blocks"), []any{}))
	var b *pyjson.Object
	if blockRef == "" {
		b, pos, err = resolveSingleBlock(blocks, deckID)
		if err != nil {
			return "", "", 0, "", err
		}
	} else {
		b, pos = matchDeckBlock(blocks, blockRef)
		if b == nil {
			return "", "", 0, "", &local.LocalRefusal{
				Code:     "not_found",
				Why:      "block " + deckID + "." + blockRef + " not found in document #" + deckID,
				WhatToDo: "read the document first: odea doc " + thread + " " + deckID,
			}
		}
	}
	ver, _ = pyjson.Int(b.Get("version"))
	by := Who(pyjson.Or(b.Get("modified_by"), b.Get("owner")))
	at := HM(b.Get("modified_at"))
	notice := fmt.Sprintf("replacing v%d (%s, %s)", ver, by, at)
	return s(b.Get("id")), pos, ver, notice, nil
}

func firstTwoDiffLines(current, proposed string) []string {
	curLines := strings.Split(strings.TrimRight(current, "\n"), "\n")
	newLines := strings.Split(strings.TrimRight(proposed, "\n"), "\n")
	maxLen := len(curLines)
	if len(newLines) > maxLen {
		maxLen = len(newLines)
	}
	var diff []string
	for i := 0; i < maxLen && len(diff) < 2; i++ {
		var a, b string
		if i < len(curLines) {
			a = curLines[i]
		}
		if i < len(newLines) {
			b = newLines[i]
		}
		if a == b {
			continue
		}
		if i < len(curLines) && len(diff) < 2 {
			diff = append(diff, "- "+a)
		}
		if i < len(newLines) && len(diff) < 2 {
			diff = append(diff, "+ "+b)
		}
	}
	return diff
}

func (g *Operations) docEdit(a A, rest []string, text *string) (Output, error) {
	if len(rest) < 2 || !isPositiveInt(rest[0]) {
		return Output{}, usage("doc edit requires <thread> <n>[.<block>]",
			"odea doc edit <thread> <n>[.<block>] [--caption L] [--file F] [--choices \"A|B*\"|none] [--beside|--below] [--force] <<'EOF' … EOF")
	}
	thread := rest[0]
	deckID, blockRef, err := parseDocTarget(rest[1])
	if err != nil {
		return Output{}, err
	}
	hasText := text != nil && *text != ""
	captions := pyjson.List(a.v("caption"))
	hasCaption := len(captions) > 0
	files := pyjson.List(a.v("file"))
	hasFile := len(files) > 0
	choices, hasChoices, err := panelChoices(a)
	if err != nil {
		return Output{}, err
	}
	if choices == nil {
		choices = []any{}
	}
	beside, below := a.b("beside"), a.b("below")
	if a.s("title") != "" {
		return Output{}, usage("--title goes with doc add: once there, the title is the first line of the panel's text",
			"odea doc edit "+thread+" "+rest[1]+" <<'EOF' … EOF, the text starting with ## <title>")
	}
	if beside && below {
		return Output{}, usage("--beside and --below are opposites", "keep the one you want")
	}
	if !hasText && !hasCaption && !hasFile && !hasChoices && !beside && !below {
		return Output{}, usage("doc edit requires new text on standard input, --caption, --file, --choices, --beside or --below",
			"odea doc edit "+thread+" "+rest[1]+" <<'EOF' … EOF")
	}
	if len(files) > 1 {
		return Output{}, usage("doc edit accepts at most one --file", "odea doc edit "+thread+" "+rest[1]+" --file <path>")
	}

	var uploadedAttachmentID any
	if hasFile {
		if g.depositFile == nil {
			return Output{}, &OperationError{"DepotIndisponible"}
		}
		path := s(files[0])
		data, err := ReadFile(path, MaxAttachment)
		if err != nil {
			return Output{}, err
		}
		ur, err := g.depositFile("/api/v3/threads/"+thread+"/attachments"+
			Q(Param{"name", filepath.Base(path)}, Param{"carrier", "false"}), data)
		if err != nil {
			return Output{}, err
		}
		uo, err := obj(ur)
		if err != nil {
			return Output{}, err
		}
		att := pyjson.Obj(orElse(uo.Get("attachment")))
		uploadedAttachmentID = att.Get("id")
		if uploadedAttachmentID == nil {
			uploadedAttachmentID = uo.Get("id")
		}
	}

	blockID, pos, ver, replaceNotice, err := g.resolveBlockForEdit(thread, deckID, blockRef)
	if err != nil {
		return Output{}, err
	}
	buildBody := func(v int64) *pyjson.Object {
		body := pyjson.O("version", v)
		if hasText {
			body.Set("content", *text)
		}
		if hasCaption {
			body.Set("caption", s(captions[0]))
		}
		if uploadedAttachmentID != nil {
			body.Set("attachment", uploadedAttachmentID)
		}
		if hasChoices {
			body.Set("choices", choices)
		}
		if beside || below {
			body.Set("beside", beside)
		}
		return body
	}

	r, raw, err := g.sending("PATCH", "/api/v3/threads/"+thread+"/blocks/"+blockID, buildBody(ver))
	if err != nil {
		var ra *api.Refusal
		if errors.As(err, &ra) && ra.ErrorName == "stale_version" {
			curBlock, _, getErr := g.get("/api/v3/threads/" + thread + "/blocks/" + blockID)
			if a.b("force") && getErr == nil && curBlock != nil {
				if freshVer, ok := pyjson.Int(curBlock.Get("version")); ok && freshVer > 0 {
					r, raw, err = g.sending("PATCH", "/api/v3/threads/"+thread+"/blocks/"+blockID, buildBody(freshVer))
				}
			} else if !a.b("force") {
				why := ra.Why()
				if why == "" {
					why = "block was modified since your last read"
				}
				why = "NOT WRITTEN — " + why
				if getErr == nil && curBlock != nil && hasText {
					if diff := firstTwoDiffLines(s(pyjson.Or(curBlock.Get("content"), "")), *text); len(diff) > 0 {
						why += "\nDiff (server vs your edit, NOT applied):\n" + strings.Join(diff, "\n")
					}
				}
				return Output{}, &local.LocalRefusal{
					Code:     "stale_version",
					Why:      why,
					WhatToDo: "nothing was saved; re-read with odea doc " + thread + " " + deckID + ", or retry with --force",
				}
			}
		}
	}
	if err != nil {
		return Output{}, err
	}
	newVer, _ := pyjson.Int(r.Get("version"))
	if g.blockCache != nil && newVer > 0 {
		newContent := s(pyjson.Or(r.Get("content"), ""))
		if hasText && newContent == "" {
			newContent = *text
		}
		g.blockCache.RememberBlock(g.sid, thread, deckID, pos, blockID, newVer, newContent)
	}
	out := "ok doc #" + deckID + "." + pos + " v" + s(r.Get("version"))
	if rv, ok := pyjson.Int(r.Get("round")); ok && rv > 0 {
		out += fmt.Sprintf(" · round %d", rv)
	}
	out += " · thread " + thread
	if replaceNotice != "" {
		out = replaceNotice + "\n" + out
	}
	return Output{Text: g.seenByHuman(out, thread, deckID, false), Raw: raw}, nil
}

// -- doc reply --

func (g *Operations) docReply(a A, rest []string, text *string) (Output, error) {
	if len(rest) < 2 || !isPositiveInt(rest[0]) {
		return Output{}, usage("doc reply requires <thread> <n>[.<block>] [\"text\"]",
			"odea doc reply <thread> <n>.<block> \"Done\"")
	}
	thread := rest[0]
	deckID, blockRef, err := parseDocTarget(rest[1])
	if err != nil {
		return Output{}, err
	}
	replyText := strings.TrimSpace(strings.Join(rest[2:], " "))
	if replyText == "" && text != nil {
		replyText = strings.TrimSpace(*text)
	}
	if replyText == "" {
		return Output{}, usage("doc reply requires text (argument or standard input)",
			"odea doc reply "+thread+" "+rest[1]+" \"Done\"")
	}

	d, _, err := g.get("/api/v3/threads/" + thread + "/decks/" + deckID)
	if err != nil {
		return Output{}, err
	}
	g.cacheDeckBlocks(thread, deckID, d)
	blocks := iterable(pyjson.Or(d.Get("blocks"), []any{}))
	var b *pyjson.Object
	var pos string
	if blockRef == "" {
		b, pos, err = resolveSingleBlock(blocks, deckID)
		if err != nil {
			return Output{}, err
		}
	} else {
		b, pos = matchDeckBlock(blocks, blockRef)
		if b == nil {
			return Output{}, &local.LocalRefusal{
				Code:     "not_found",
				Why:      "block " + deckID + "." + blockRef + " not found in document #" + deckID,
				WhatToDo: "read the document first: odea doc " + thread + " " + deckID,
			}
		}
	}

	// Find latest open remark on this block, if any.
	var latestOpenID any
	for _, rx := range iterable(pyjson.Or(b.Get("remarks"), []any{})) {
		rm := pyjson.Obj(rx)
		if rm != nil && rm.Get("resolved_at") == nil {
			latestOpenID = rm.Get("id")
		}
	}
	body := pyjson.O("body", replyText)
	if latestOpenID != nil {
		body.Set("reply_to", latestOpenID)
	}
	r, raw, err := g.sending("POST", "/api/v3/threads/"+thread+"/blocks/"+s(b.Get("id"))+"/remarks", body)
	if err != nil {
		return Output{}, err
	}
	remID := s(pyjson.Obj(orElse(r.Get("remark"))).Get("id"))
	line := "ok remark #" + remID + " on doc #" + deckID + "." + pos
	if latestOpenID != nil {
		line += " (reply to #" + s(latestOpenID) + ")"
	}
	line += " · thread " + thread
	return Output{Text: line, Raw: raw}, nil
}

// -- doc ready --

func (g *Operations) docReady(a A, rest []string) (Output, error) {
	if len(rest) != 2 || !isPositiveInt(rest[0]) || !isPositiveInt(rest[1]) {
		return Output{}, usage("doc ready requires <thread> <n>",
			"odea doc ready <thread> <n> [--withdraw]")
	}
	thread, docID := rest[0], rest[1]
	body := pyjson.O("withdraw", a.b("withdraw"))
	r, raw, err := g.sending("POST", "/api/v3/threads/"+thread+"/decks/"+docID+"/ready", body)
	if err != nil {
		return Output{}, err
	}
	if a.b("withdraw") {
		return Output{Text: "ok doc #" + docID + " back to draft · thread " + thread, Raw: raw}, nil
	}
	roundStr := ""
	if rv, ok := pyjson.Int(r.Get("round")); ok && rv > 0 {
		roundStr = fmt.Sprintf(" (round %d)", rv)
	}
	return Output{Text: g.seenByHuman("ok doc #"+docID+" ready"+roundStr+" · thread "+thread, thread, docID, true), Raw: raw}, nil
}

// -- doc attach|detach --

func parseDocIDList(raw any) ([]int64, error) {
	items := pyjson.List(raw)
	if len(items) == 0 {
		return nil, nil
	}
	out := make([]int64, 0, len(items))
	for _, x := range items {
		if n, ok := pyjson.Int(x); ok && n > 0 {
			out = append(out, n)
			continue
		}
		if n, err := strconv.ParseInt(strings.TrimSpace(s(x)), 10, 64); err == nil && n > 0 {
			out = append(out, n)
			continue
		}
		return nil, usage("invalid document number "+s(x), "pass positive integer IDs with --doc <id>")
	}
	return out, nil
}

func (g *Operations) docAttach(a A, rest []string) (Output, error) {
	var pathThread, docID, targetThread string
	body := pyjson.O()
	switch len(rest) {
	case 2:
		if !isPositiveInt(rest[0]) || !isPositiveInt(rest[1]) {
			return Output{}, usage("doc attach requires <target-thread> <doc>",
				"odea doc attach <target-thread> <doc> [--readonly] [--confirm] [--for human]")
		}
		pathThread, docID, targetThread = rest[0], rest[1], rest[0]
	case 3:
		if !isPositiveInt(rest[0]) || !isPositiveInt(rest[1]) || !isPositiveInt(rest[2]) {
			return Output{}, usage("doc attach requires <source-thread> <doc> <target-thread>",
				"odea doc attach <target-thread> <doc> [--readonly] [--confirm] [--for human]")
		}
		pathThread, docID, targetThread = rest[0], rest[1], rest[2]
		tid, _ := strconv.ParseInt(targetThread, 10, 64)
		body.Set("target_thread_id", tid)
	default:
		return Output{}, usage("doc attach requires <target-thread> <doc>",
			"odea doc attach <target-thread> <doc> [--readonly] [--confirm] [--for human]")
	}
	if a.b("readonly") {
		body.Set("readonly", true)
	}
	if a.b("confirm") {
		body.Set("confirm", true)
	}
	if audience := strings.TrimSpace(a.s("for")); audience != "" {
		if audience != "human" {
			return Output{}, usage("doc attach only supports --for human (got --for "+audience+")",
				"odea doc attach <target-thread> <doc> [--readonly] [--confirm | --for human]")
		}
		body.Set("audience", "human")
	}
	r, raw, err := g.sending("POST", "/api/v3/threads/"+pathThread+"/decks/"+docID+"/attach", body)
	if err != nil {
		return Output{}, err
	}
	resolvedID := s(pyjson.Or(r.Get("document_id"), pyjson.Or(r.Get("deck_id"), docID)))
	title := OneLine(r.Get("title"), 100)
	if pyjson.Truthy(r.Get("already")) {
		return Output{Text: "ok doc #" + resolvedID + " already attached to thread " + targetThread, Raw: raw}, nil
	}
	line := "ok doc #" + resolvedID
	if title != "" {
		line += " \"" + title + "\""
	}
	line += " attached to thread " + targetThread
	if oid, ok := pyjson.Int(r.Get("origin_thread_id")); ok && oid > 0 {
		line += fmt.Sprintf(" (origin: thread #%d)", oid)
	}
	if s(pyjson.Or(r.Get("effective_access_mode"), r.Get("access_mode"))) == "read" {
		line += " [read-only]"
	}
	return Output{Text: line, Raw: raw}, nil
}

func (g *Operations) docDetach(a A, rest []string) (Output, error) {
	var pathThread, docID, targetThread string
	var body *pyjson.Object
	switch len(rest) {
	case 2:
		if !isPositiveInt(rest[0]) || !isPositiveInt(rest[1]) {
			return Output{}, usage("doc detach requires <thread> <doc>",
				"odea doc detach <thread> <doc>")
		}
		pathThread, docID, targetThread = rest[0], rest[1], rest[0]
	case 3:
		if !isPositiveInt(rest[0]) || !isPositiveInt(rest[1]) || !isPositiveInt(rest[2]) {
			return Output{}, usage("doc detach requires <origin-thread> <doc> <target-thread>",
				"odea doc detach <thread> <doc>")
		}
		pathThread, docID, targetThread = rest[0], rest[1], rest[2]
		tid, _ := strconv.ParseInt(targetThread, 10, 64)
		body = pyjson.O("target_thread_id", tid)
	default:
		return Output{}, usage("doc detach requires <thread> <doc>",
			"odea doc detach <thread> <doc>")
	}
	r, raw, err := g.sending("POST", "/api/v3/threads/"+pathThread+"/decks/"+docID+"/detach", body)
	if err != nil {
		return Output{}, err
	}
	resolvedID := s(pyjson.Or(r.Get("document_id"), pyjson.Or(r.Get("deck_id"), docID)))
	title := OneLine(r.Get("title"), 100)
	line := "ok doc #" + resolvedID
	if title != "" {
		line += " \"" + title + "\""
	}
	line += " detached from thread " + targetThread
	return Output{Text: line, Raw: raw}, nil
}

// -- doc archive|restore|pin|unpin --

func (g *Operations) docStateAction(act string, rest []string) (Output, error) {
	if len(rest) != 2 || !isPositiveInt(rest[0]) {
		return Output{}, usage("doc "+act+" requires <thread> <n>[.<block>]",
			"odea doc "+act+" <thread> <n>")
	}
	thread := rest[0]
	deckID, blockRef, err := parseDocTarget(rest[1])
	if err != nil {
		return Output{}, err
	}
	if blockRef != "" {
		if act != "archive" && act != "restore" {
			return Output{}, usage(act+" applies to a whole document, not a single block",
				"odea doc "+act+" "+thread+" "+deckID)
		}
		blockID, pos, ver, _, err := g.resolveBlockForEdit(thread, deckID, blockRef)
		if err != nil {
			return Output{}, err
		}
		r, raw, err := g.sending("POST", "/api/v3/threads/"+thread+"/blocks/"+blockID+"/"+act, pyjson.O("version", ver))
		if err != nil {
			return Output{}, err
		}
		if newVer, ok := pyjson.Int(r.Get("version")); ok && newVer > 0 && g.blockCache != nil {
			g.blockCache.RememberBlock(g.sid, thread, deckID, pos, blockID, newVer, s(pyjson.Or(r.Get("content"), "")))
		}
		done := "archived"
		if act == "restore" {
			done = "restored"
		}
		return Output{Text: "ok doc #" + deckID + "." + pos + " " + done + " (v" + s(r.Get("version")) + ") · thread " + thread, Raw: raw}, nil
	}

	r, raw, err := g.sending("POST", "/api/v3/threads/"+thread+"/decks/"+deckID+"/"+act, nil)
	if err != nil {
		return Output{}, err
	}
	done := map[string]string{
		"archive": "archived",
		"restore": "restored",
		"pin":     "pinned",
		"unpin":   "unpinned",
	}[act]
	title := OneLine(r.Get("title"), 100)
	if title != "" {
		return Output{Text: "ok doc #" + deckID + " \"" + title + "\" " + done + " · thread " + thread, Raw: raw}, nil
	}
	return Output{Text: "ok doc #" + deckID + " " + done + " · thread " + thread, Raw: raw}, nil
}

// -- file command (`odea file` / `agora fichier`) --

func (g *Operations) fileCmd(a A, _ *string) (Output, error) {
	target := a.s("target")
	rest := stringArgs(a)
	if isPositiveInt(target) {
		if len(rest) != 1 || !isPositiveInt(rest[0]) {
			return Output{}, usage("file download requires <thread> <n>", "odea file <thread> <n> [--to <path>]")
		}
		dlArgs := A{
			"thread": target,
			"n":      rest[0],
			"to":     a.v("to"),
			TempKey:  a.v(TempKey),
		}
		return g.attachment(dlArgs, nil)
	}
	act := ""
	switch target {
	case "archive", "archiver":
		act = "archive"
	case "restore", "restaurer":
		act = "restore"
	default:
		return Output{}, usage("unknown file action "+target, "odea file <thread> <n> [--to <path>] | odea file archive|restore <thread> <n>")
	}
	if len(rest) != 2 || !isPositiveInt(rest[0]) || !isPositiveInt(rest[1]) {
		return Output{}, usage("file "+act+" requires <thread> <n>", "odea file "+act+" <thread> <n>")
	}
	r, raw, err := g.sending("POST", "/api/v3/threads/"+rest[0]+"/attachments/"+rest[1]+"/"+act, nil)
	if err != nil {
		return Output{}, err
	}
	done := "archived"
	if act == "restore" {
		done = "restored"
	}
	if pyjson.Truthy(r.Get("already")) {
		return Output{Text: "already " + done, Raw: raw}, nil
	}
	return Output{Text: "file \"" + OneLine(r.Get("name"), 100) + "\" " + done, Raw: raw}, nil
}
