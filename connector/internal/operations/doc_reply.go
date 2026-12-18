package operations

import (
	"fmt"
	"strings"

	"agora/connector/internal/local"
	"agora/connector/internal/pyjson"
)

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
