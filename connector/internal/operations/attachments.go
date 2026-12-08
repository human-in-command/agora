// The attachment operations.
//
// `agora attachment <thread> <n> [--to <path>]`. A "pull" model: the carrier
// message announces the attachment and this command; the agent fetches it
// when it wants. The connector downloads it (machine token, on behalf of the
// session: the thread's scope applies), writes it and returns its path — it
// pushes nothing on its own.
//
// `agora attach <thread> <path>` (at the end of the file): the agent drops a
// local file like the human at the interface; the connector reads it and
// sends it on behalf of the session.
package operations

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"agora/connector/internal/api"
	"agora/connector/internal/grammar"
	"agora/connector/internal/local"
	"agora/connector/internal/pyjson"
	"agora/connector/internal/words"
)

// MaxAttachment: the cap of an attachment read by the connector (the CHECK of the
// `pieces` table on the server side; Agora's config stays below it).
const MaxAttachment = int64(100 * 1024 * 1024)

// TempKey: the private argument Handle adds to the validated arguments —
// the command's temporary folder (its TMPDIR, not the connector's).
const TempKey = "_tmp"

const maxName = 120

var extensions = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif",
	"image/webp": ".webp", "application/pdf": ".pdf", "application/zip": ".zip"}

// Download: a binary GET on behalf of the session (injected by Handle).
type Download func(path string) (*api.File, error)

// SafeName: the file name of an attachment — last segment (/ or \), without
// control characters or path punctuation, without a leading dot, bounded;
// `piece-<n>.<ext>` if nothing remains.
func SafeName(name, n, typ string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune("\"'`;:<>|*?", r) {
			return -1
		}
		return r
	}, name)
	name = strings.TrimLeft(strings.TrimSpace(name), ". ")
	if name == "" {
		name = "piece-" + n + extensions[typ]
	}
	if len(name) > maxName {
		ext := filepath.Ext(name)
		guard := []rune(strings.TrimSuffix(name, ext))
		for len(string(guard))+len(ext) > maxName && len(guard) > 0 {
			guard = guard[:len(guard)-1]
		}
		name = string(guard) + ext
	}
	return name
}

// AbsolutePath: `--vers` made absolute from the command's current folder
// (the connector runs elsewhere); a final separator ("a folder") is kept.
// Empty: empty.
func AbsolutePath(toPath, current string) string {
	if toPath == "" || filepath.IsAbs(toPath) {
		return toPath
	}
	abs := filepath.Join(current, toPath)
	if strings.HasSuffix(toPath, string(filepath.Separator)) || strings.HasSuffix(toPath, "/") {
		abs += string(filepath.Separator)
	}
	return abs
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// destination: the file to write. Without `vers`, a new temporary folder
// under `tmp`; a folder (existing, or noted with a final separator) receives
// the attachment's name; otherwise `vers` is the file itself.
func destination(toPath, tmp, name string) (string, error) {
	if toPath == "" {
		if tmp == "" || !filepath.IsAbs(tmp) {
			tmp = os.TempDir()
		}
		d, err := os.MkdirTemp(tmp, "agora-piece-")
		if err != nil {
			return "", &local.LocalRefusal{Code: "ecriture", Why: "cannot create temporary folder (" + errText(err) + ")",
				WhatToDo: "pass a folder to write to: agora attachment <thread> <n> --to <folder>"}
		}
		return filepath.Join(d, name), nil
	}
	if !filepath.IsAbs(toPath) {
		return "", usage("--to expects an absolute path (got: "+toPath+")",
			"run through the agora command, which resolves it from the current folder")
	}
	if strings.HasSuffix(toPath, string(filepath.Separator)) || strings.HasSuffix(toPath, "/") {
		if err := os.MkdirAll(toPath, 0o700); err != nil {
			return "", &local.LocalRefusal{Code: "ecriture", Why: "cannot create folder (" + errText(err) + ")",
				WhatToDo: "choose another folder with --to"}
		}
		return filepath.Join(toPath, name), nil
	}
	if isDir(toPath) {
		return filepath.Join(toPath, name), nil
	}
	return toPath, nil
}

func errText(err error) string {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

// write: the file, created (never overwritten), mode 600.
func write(path string, bytesList []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return &local.LocalRefusal{Code: "existe", Why: path + " already exists",
			WhatToDo: "choose another path with --to, or use the default (a fresh temporary folder)"}
	}
	if err != nil {
		return &local.LocalRefusal{Code: "ecriture", Why: "cannot write to " + path + " (" + errText(err) + ")",
			WhatToDo: "choose another path with --to"}
	}
	if _, err := f.Write(bytesList); err != nil {
		f.Close()
		os.Remove(path)
		return &local.LocalRefusal{Code: "ecriture", Why: "write interrupted (" + errText(err) + ")",
			WhatToDo: "free up space or choose another path with --to"}
	}
	return f.Close()
}

// advice: what to do with the file next.
func advice(typ string) string {
	if typ == "application/octet-stream" {
		// a file Agora does not recognize by its content (text, Markdown,
		// other archive…), written as is.
		return "A file written as is: Agora does not open it. Read it with the right tool " +
			"(Claude Code: Read on this path for text)."
	}
	if typ == "application/zip" {
		return "A ZIP archive (Office files are ZIPs), written as is: Agora does not open it. " +
			"Unzip or open it with the right tool if needed."
	}
	if typ == "application/pdf" {
		return "Open it with your PDF reading tool (Claude Code: Read on this path)."
	}
	return "Open it with your image reading tool (Claude Code: Read on this path); " +
		"a model without vision will not see the image."
}

func readableSize(n int) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%d KB", (n+512)/1024)
	}
	mb := fmt.Sprintf("%.1f", float64(n)/(1024*1024))
	return strings.TrimSuffix(mb, ".0") + " MB"
}

func (g *Operations) attachment(a A, _ *string) (Output, error) {
	if g.download == nil {
		return Output{}, &OperationError{"TelechargementIndisponible"}
	}
	thread, n := a.s("thread"), a.s("n")
	f, err := g.download("/api/v3/threads/" + thread + "/attachments/" + n)
	if errors.Is(err, api.ErrTooLarge) {
		return Output{}, &local.LocalRefusal{Code: "piece_trop_grosse", Why: err.Error(),
			WhatToDo: "ask the author for a smaller attachment"}
	}
	if err != nil {
		return Output{}, err
	}
	name := SafeName(f.Name, n, f.Type)
	path, err := destination(a.s("to"), a.s(TempKey), name)
	if err != nil {
		return Output{}, err
	}
	if err := write(path, f.Bytes); err != nil {
		return Output{}, err
	}
	raw := pyjson.O("fil", a.v("thread"), "piece", a.v("n"), "nom", name, "type", f.Type,
		"taille", len(f.Bytes), "chemin", path)
	return Output{Text: "ok attachment #" + n + " · " + name + " · " + readableSize(len(f.Bytes)) + " · " +
		f.Type + " → " + path + "\n" + advice(f.Type), Raw: raw}, nil
}

// -- attach ------------------------------------------------------------

// RepositoryType: the Content-Type of a deposit. Agora reads the type from the
// first bytes, never from this header or from the name.
const RepositoryType = "application/octet-stream"

// Deposit: a binary POST on behalf of the session (injected by Handle);
// returns Agora's JSON response.
type Deposit func(path string, bytesList []byte) (any, error)

// ReadFile: the file to attach, `path` absolute (the command completes
// it from its current folder). Local refusals, before any send: not found,
// not a file, unreadable, bigger than `max` (the connector's cap; Agora's,
// lower, is said in its refusal). An empty file leaves: Agora refuses it as
// `piece_vide`, as at the interface.
func ReadFile(path string, max int64) ([]byte, error) {
	if !filepath.IsAbs(path) {
		return nil, usage("file path must be absolute (got: "+path+")",
			"run through the agora command, which resolves it from the current folder")
	}
	fi, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, &local.LocalRefusal{Code: "introuvable", Why: path + " does not exist",
			WhatToDo: "check the path (relative: from the command's current folder)"}
	}
	if err != nil {
		return nil, &local.LocalRefusal{Code: "illisible", Why: path + " is unreadable (" + errText(err) + ")",
			WhatToDo: "check permissions on the file and its folders"}
	}
	if !fi.Mode().IsRegular() {
		return nil, &local.LocalRefusal{Code: "pas_un_fichier", Why: path + " is not a file",
			WhatToDo: "attach a file; a folder can be attached as an archive (ZIP, tar…)"}
	}
	if fi.Size() > max {
		return nil, &local.LocalRefusal{Code: "piece_trop_grosse",
			Why:      path + " is " + readableSize(int(fi.Size())) + ", above the connector cap (" + readableSize(int(max)) + ")",
			WhatToDo: "shrink the file (recompress image, split PDF, split archive)"}
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, &local.LocalRefusal{Code: "illisible", Why: path + " is unreadable (" + errText(err) + ")",
			WhatToDo: "check file permissions"}
	}
	defer f.Close()
	bytesList, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, &local.LocalRefusal{Code: "illisible", Why: "interrupted read of " + path + " (" + errText(err) + ")",
			WhatToDo: "retry; the file may be changing while being read"}
	}
	if int64(len(bytesList)) > max {
		return nil, &local.LocalRefusal{Code: "piece_trop_grosse", Why: path + " grew while being read, above " + readableSize(int(max)),
			WhatToDo: "attach the file once finished"}
	}
	return bytesList, nil
}

// joinPath: the file dropped as an attachment (same route, same rules as the
// interface: type read from the content, cap, cleaned name, guard, carrier
// message), then the text, if any, as an ordinary message — the interface's
// order. A refused text does not cancel the attachment: the output says
// both.
func (g *Operations) joinPath(a A, text *string) (Output, error) {
	if g.depositFile == nil {
		return Output{}, &OperationError{"DepotIndisponible"}
	}
	thread, path := a.s("thread"), a.s("path")
	bytesList, err := ReadFile(path, MaxAttachment)
	if err != nil {
		return Output{}, err
	}
	name := a.s("name")
	if name == "" {
		name = filepath.Base(path)
	}
	var secret any
	if a.b("secret_ok") {
		secret = "true"
	}
	r, err := g.depositFile("/api/v3/threads/"+thread+"/attachments"+Q(Param{"name", name}, Param{"allow_secret_like", secret},
		Param{"display", words.Wire(words.Display, a.v("display"))}), bytesList)
	if err != nil {
		return Output{}, err
	}
	o, err := obj(r)
	if err != nil {
		return Output{}, err
	}
	p, m := pyjson.Obj(orElse(o.Get("attachment"))), pyjson.Obj(orElse(o.Get("message")))
	size, _ := pyjson.IntValue(p.Get("size"))
	line := "ok attachment #" + s(p.Get("id")) + " · " + s(p.Get("name")) + " · " + readableSize(size) + " · " +
		s(p.Get("type")) + large(m.Get("display")) + " · thread " + thread + " (#" + s(m.Get("id")) + ")"
	if text == nil || local.StripPy(*text) == "" {
		return Output{Text: line, Raw: r}, nil
	}
	rm, rawM, err := g.post(thread, pyjson.O("content", *text), a.b("secret_ok"))
	raw := pyjson.O("depot", r, "message", rawM)
	var ra *api.Refusal
	if errors.As(err, &ra) {
		return Output{Text: line + "\n" + AgoraRefusal(ra) + Hint(ra, a) +
			" — the attachment is uploaded, only the message failed: agora write " + thread + " to send it",
			Raw: raw, Code: grammar.REFUSAL}, nil
	}
	if err != nil {
		return Output{}, err
	}
	mm := pyjson.Obj(orElse(rm.Get("message")))
	lines := append([]string{line + " ; message #" + s(mm.Get("id"))}, Reminders(rm)...)
	return Output{Text: attached(lines), Raw: raw}, nil
}

// `agora archive-file <thread> <document|attachment> <n>` and `restore-file`
// (they replace deletion): nothing is erased. A document goes through
// document archiving; an attachment, a POST without a body that the server
// judges (403 `pas_deposant` for another's attachment) and which says
// `already`.
func (g *Operations) archiveFile(a A, _ *string) (Output, error) {
	return g.setFileArchive(a, "archiver")
}

func (g *Operations) restoreFile(a A, _ *string) (Output, error) {
	return g.setFileArchive(a, "restaurer")
}

func (g *Operations) setFileArchive(a A, action string) (Output, error) {
	if a.s("kind") != "attachment" {
		return g.setArchive(a, action)
	}
	r, raw, err := g.sending("POST", "/api/v3/threads/"+a.s("thread")+"/attachments/"+a.s("n")+"/"+routeAction[action], nil)
	if err != nil {
		return Output{}, err
	}
	done := map[string]string{"archiver": "archived", "restaurer": "restored"}[action]
	if pyjson.Truthy(r.Get("already")) {
		return Output{Text: "already " + done, Raw: raw}, nil
	}
	return Output{Text: "attachment \"" + OneLine(r.Get("name"), 100) + "\" " + done, Raw: raw}, nil
}
