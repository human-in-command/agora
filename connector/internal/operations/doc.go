// Unified document and file operations: `odea doc` and `odea file`.
package operations

import (
	"fmt"
	"strconv"
	"strings"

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
