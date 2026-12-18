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
	req, err := parseDocEdit(a, rest, text)
	if err != nil {
		return Output{}, err
	}
	thread, deckID := req.thread, req.deckID

	var uploadedAttachmentID any
	if req.hasFile {
		if uploadedAttachmentID, err = g.uploadEditFile(thread, s(req.files[0])); err != nil {
			return Output{}, err
		}
	}

	blockID, pos, ver, replaceNotice, err := g.resolveBlockForEdit(thread, deckID, req.blockRef)
	if err != nil {
		return Output{}, err
	}
	r, raw, err := g.patchBlock(a, req, blockID, ver, uploadedAttachmentID)
	if err != nil {
		return Output{}, err
	}
	newVer, _ := pyjson.Int(r.Get("version"))
	if g.blockCache != nil && newVer > 0 {
		newContent := s(pyjson.Or(r.Get("content"), ""))
		if req.hasText && newContent == "" {
			newContent = *req.text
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

// docEditRequest: what `odea doc edit` asks for, read and checked.
type docEditRequest struct {
	thread, deckID, blockRef string
	text                     *string
	hasText                  bool
	captions, files          []any
	hasCaption, hasFile      bool
	choices                  []any
	hasChoices               bool
	beside, below            bool
}

func parseDocEdit(a A, rest []string, text *string) (*docEditRequest, error) {
	if len(rest) < 2 || !isPositiveInt(rest[0]) {
		return nil, usage("doc edit requires <thread> <n>[.<block>]",
			"odea doc edit <thread> <n>[.<block>] [--caption L] [--file F] [--choices \"A|B*\"|none] [--beside|--below] [--force] <<'EOF' … EOF")
	}
	req := &docEditRequest{thread: rest[0], text: text}
	var err error
	req.deckID, req.blockRef, err = parseDocTarget(rest[1])
	if err != nil {
		return nil, err
	}
	req.hasText = text != nil && *text != ""
	req.captions = pyjson.List(a.v("caption"))
	req.hasCaption = len(req.captions) > 0
	req.files = pyjson.List(a.v("file"))
	req.hasFile = len(req.files) > 0
	req.choices, req.hasChoices, err = panelChoices(a)
	if err != nil {
		return nil, err
	}
	if req.choices == nil {
		req.choices = []any{}
	}
	req.beside, req.below = a.b("beside"), a.b("below")
	if a.s("title") != "" {
		return nil, usage("--title goes with doc add: once there, the title is the first line of the panel's text",
			"odea doc edit "+req.thread+" "+rest[1]+" <<'EOF' … EOF, the text starting with ## <title>")
	}
	if req.beside && req.below {
		return nil, usage("--beside and --below are opposites", "keep the one you want")
	}
	if !req.hasText && !req.hasCaption && !req.hasFile && !req.hasChoices && !req.beside && !req.below {
		return nil, usage("doc edit requires new text on standard input, --caption, --file, --choices, --beside or --below",
			"odea doc edit "+req.thread+" "+rest[1]+" <<'EOF' … EOF")
	}
	if len(req.files) > 1 {
		return nil, usage("doc edit accepts at most one --file", "odea doc edit "+req.thread+" "+rest[1]+" --file <path>")
	}
	return req, nil
}

// uploadEditFile: deposits the file of `doc edit --file` and returns the id of the
// attachment created.
func (g *Operations) uploadEditFile(thread, path string) (any, error) {
	if g.depositFile == nil {
		return nil, &OperationError{"DepotIndisponible"}
	}
	data, err := ReadFile(path, MaxAttachment)
	if err != nil {
		return nil, err
	}
	ur, err := g.depositFile("/api/v3/threads/"+thread+"/attachments"+
		Q(Param{"name", filepath.Base(path)}, Param{"carrier", "false"}), data)
	if err != nil {
		return nil, err
	}
	uo, err := obj(ur)
	if err != nil {
		return nil, err
	}
	att := pyjson.Obj(orElse(uo.Get("attachment")))
	id := att.Get("id")
	if id == nil {
		id = uo.Get("id")
	}
	return id, nil
}

func (req *docEditRequest) body(v int64, attachmentID any) *pyjson.Object {
	body := pyjson.O("version", v)
	if req.hasText {
		body.Set("content", *req.text)
	}
	if req.hasCaption {
		body.Set("caption", s(req.captions[0]))
	}
	if attachmentID != nil {
		body.Set("attachment", attachmentID)
	}
	if req.hasChoices {
		body.Set("choices", req.choices)
	}
	if req.beside || req.below {
		body.Set("beside", req.beside)
	}
	return body
}

// patchBlock: sends the edit; on a stale version, retries once with the fresh one
// under --force, otherwise refuses with the diff.
func (g *Operations) patchBlock(a A, req *docEditRequest, blockID string, ver int64, attachmentID any) (*pyjson.Object, any, error) {
	path := "/api/v3/threads/" + req.thread + "/blocks/" + blockID
	r, raw, err := g.sending("PATCH", path, req.body(ver, attachmentID))
	if err == nil {
		return r, raw, nil
	}
	var ra *api.Refusal
	if !errors.As(err, &ra) || ra.ErrorName != "stale_version" {
		return r, raw, err
	}
	curBlock, _, getErr := g.get(path)
	if a.b("force") {
		if getErr == nil && curBlock != nil {
			if freshVer, ok := pyjson.Int(curBlock.Get("version")); ok && freshVer > 0 {
				return g.sending("PATCH", path, req.body(freshVer, attachmentID))
			}
		}
		return r, raw, err
	}
	why := ra.Why()
	if why == "" {
		why = "block was modified since your last read"
	}
	why = "NOT WRITTEN — " + why
	if getErr == nil && curBlock != nil && req.hasText {
		if diff := firstTwoDiffLines(s(pyjson.Or(curBlock.Get("content"), "")), *req.text); len(diff) > 0 {
			why += "\nDiff (server vs your edit, NOT applied):\n" + strings.Join(diff, "\n")
		}
	}
	return nil, nil, &local.LocalRefusal{
		Code:     "stale_version",
		Why:      why,
		WhatToDo: "nothing was saved; re-read with odea doc " + req.thread + " " + req.deckID + ", or retry with --force",
	}
}
