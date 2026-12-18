package operations

import (
	"fmt"
	"strconv"
	"strings"

	"agora/connector/internal/pyjson"
)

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
