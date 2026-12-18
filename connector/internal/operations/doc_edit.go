package operations

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"agora/connector/internal/api"
	"agora/connector/internal/local"
	"agora/connector/internal/pyjson"
)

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
