// The writing operations on a thread: post, write, hide, react.
package operations

import (
	"fmt"
	"net/url"
	"path/filepath"

	"agora/connector/internal/local"
	"agora/connector/internal/pyjson"
)

// -- write --

func (g *Operations) post(thread string, body *pyjson.Object, secretOK bool) (*pyjson.Object, any, error) {
	var p any
	if secretOK {
		p = "true"
	}
	return g.sending("POST", "/api/v3/threads/"+thread+"/messages"+Q(Param{"allow_secret_like", p}), body)
}

func (g *Operations) write(a A, text *string) (Output, error) {
	thread := a.s("thread")
	files := pyjson.List(a.v("file"))
	hasText := text != nil && local.StripPy(*text) != ""
	if !hasText && len(files) == 0 {
		return Output{}, usage("text expected on standard input or --file <path>",
			"agora write "+thread+" <<'EOF' … EOF or agora write "+thread+" --file a.png")
	}

	var fileIDs []any
	if len(files) > 0 {
		if g.depositFile == nil {
			return Output{}, &OperationError{"DepotIndisponible"}
		}
		// Pre-read all files before uploading any so a bad path fails cleanly.
		type pendingFile struct {
			name string
			data []byte
		}
		pending := make([]pendingFile, 0, len(files))
		for _, f := range files {
			path := s(f)
			data, err := ReadFile(path, MaxAttachment)
			if err != nil {
				return Output{}, err
			}
			pending = append(pending, pendingFile{name: filepath.Base(path), data: data})
		}
		var secret any
		if a.b("secret_ok") {
			secret = "true"
		}
		for _, p := range pending {
			ur, err := g.depositFile("/api/v3/threads/"+thread+"/attachments"+
				Q(Param{"name", p.name}, Param{"carrier", "false"}, Param{"allow_secret_like", secret}), p.data)
			if err != nil {
				return Output{}, err
			}
			uo, err := obj(ur)
			if err != nil {
				return Output{}, err
			}
			att := pyjson.Obj(orElse(uo.Get("attachment")))
			id := att.Get("id")
			if id == nil {
				id = uo.Get("id")
			}
			fileIDs = append(fileIDs, id)
		}
	}

	content := textOf(text)
	if content == nil {
		content = ""
	}
	body := pyjson.O("content", content)
	if len(fileIDs) > 0 {
		body.Set("files", fileIDs)
	}
	if a.b("summary") {
		body.Set("summary", a.v("summary"))
	}
	if a.v("reply_to") != nil {
		body.Set("reply_to", a.v("reply_to"))
	}
	r, raw, err := g.post(thread, body, a.b("secret_ok"))
	if err != nil {
		return Output{}, err
	}
	m := pyjson.Obj(orElse(r.Get("message")))
	head := "ok #" + s(m.Get("id"))
	if len(fileIDs) == 1 {
		head += " · 1 file"
	} else if len(fileIDs) > 1 {
		head += fmt.Sprintf(" · %d files", len(fileIDs))
	}
	head += " · thread " + thread
	lines := append([]string{head}, Reminders(r)...)
	if pyjson.Truthy(r.Get("pending_delivery_note")) {
		lines = append(lines, OneLine(r.Get("pending_delivery_note"), 300))
	}
	return Output{Text: attached(lines), Raw: raw}, nil
}

// hide and unhide: nothing is erased, the message keeps its place,
// hidden from reading. `supprimer`, the old name, hides.
func (g *Operations) hide(a A, _ *string) (Output, error) {
	return g.setHidden(a, "hide", "hidden")
}

func (g *Operations) unhide(a A, _ *string) (Output, error) {
	return g.setHidden(a, "unhide", "unhidden")
}

func (g *Operations) setHidden(a A, action, done string) (Output, error) {
	r, raw, err := g.sending("POST", "/api/v3/threads/"+a.s("thread")+"/messages/"+a.s("message")+"/"+action, nil)
	if err != nil {
		return Output{}, err
	}
	already := ""
	if pyjson.Truthy(r.Get("already")) {
		already = " (already done)"
	}
	return Output{Text: "ok #" + a.s("message") + " " + done + already + " · thread " + a.s("thread"), Raw: raw}, nil
}

// react: the session's reaction on a message, PUT to set it, DELETE to
// remove it (`--remove`). The reaction (the emoji or its label) passes as
// is, encoded in the path: only the server knows the palette and reads the
// label.
func (g *Operations) react(a A, _ *string) (Output, error) {
	method := "PUT"
	if a.b("remove") {
		method = "DELETE"
	}
	path := "/api/v3/threads/" + a.s("thread") + "/messages/" + a.s("message") + "/reactions/" + url.PathEscape(a.s("reaction"))
	r, raw, err := g.sending(method, path, nil)
	if err != nil {
		return Output{}, err
	}
	head := "ok #" + a.s("message") + " " + s(r.Get("emoji"))
	change := pyjson.Truthy(r.Get("change"))
	var text string
	if a.b("remove") {
		text = head + " removed"
		if !change {
			text += " (not set)"
		}
		text += " · thread " + a.s("thread")
	} else {
		text = head + " " + s(r.Get("label"))
		if !change {
			text += " (already set)"
		}
		text += " · thread " + a.s("thread")
		if pyjson.Truthy(r.Get("notified")) {
			text += " · author notified"
		}
	}
	return Output{Text: text, Raw: raw}, nil
}
