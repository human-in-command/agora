// Package delivery is the delivery of messages by the machine's connector
// (formerly `agora_livraison.py`, ported as it was, function by function;
// the texts served to the agents are in English).
//
// A single stream per machine: the connector waits for ALL the sessions it
// serves (`POST /api/v3/connector/wait`), drops off each message through the
// delivery the tool's adapter opened for the session (`Delivery.Deliver`),
// then acknowledges in batches (`POST /api/v3/connector/acks`). The cursors stay
// at Odea's: a connector stopped then resumed loses nothing (at most, what
// was dropped off and not yet acknowledged is dropped off once more).
//
// The welcome (`Welcome`): what the hook shims send to the service
// (`demarrer`); the service declares the session with the machine's
// token, reads the welcome sheet and hands it over to the Deliverer. The hook
// shim reads no token.
package delivery

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"agora/connector/internal/pyjson"
	"agora/connector/internal/words"
)

// Message: a normalized mailbox element (`normaliser`). Missing fields are ""
// (and nil for Request, Pour).
type Message struct {
	Kind      string
	Cursor    string
	ID        string
	Thread    string
	Subject   string
	Author    string
	Code      string
	Role      string
	Content   string
	CreatedAt string
	Request   any
	For       any
	External  any
	// Files: the files of the message, as Odea serves them.
	Files          any
	System         bool
	BreadcrumbKind string
	// AuthorType: the author's `agent_type` ("humain", "invite"…); empty
	// when Odea does not serve it.
	AuthorType string
	// ReplyTo: explicit parent message ID when the message replies to another
	// message (0 for plain free messages).
	ReplyTo int64
	// AnsweredRequest: true when ReplyTo points to a question card whose
	// request has been answered.
	AnsweredRequest bool
}

// LineFor follows `ligne_pour`: the "for" of a message.
func LineFor(purpose any) string {
	if !pyjson.Truthy(purpose) {
		return ""
	}
	p := pyjson.Obj(purpose)
	if pyjson.Truthy(p.Get("for_me")) {
		return " · for you"
	}
	handle := pyjson.Str(pyjson.Or(pyjson.Or(p.Get("handle"), p.Get("name")), "?"))
	if code := p.Get("session_code"); pyjson.Truthy(code) {
		handle += "#" + pyjson.Str(code)
	}
	name := p.Get("session_name")
	who := handle
	if pyjson.Truthy(name) {
		who = "\"" + pyjson.Str(name) + "\" (" + handle + ")"
	}
	end := ""
	if b, ok := p.Get("for_me").(bool); ok && !b {
		end = ", not for you"
	}
	return " · for " + who + end
}

// ExternalLine: the "external" mark of a message written by a user or by
// another owner's agent — "· external (<name>, <team>)". Nothing when Odea
// does not serve it.
func ExternalLine(ext any) string {
	if !pyjson.Truthy(ext) {
		return ""
	}
	e := pyjson.Obj(ext)
	if e == nil {
		return ""
	}
	who := pyjson.Str(pyjson.Or(e.Get("name"), "?"))
	if pyjson.Truthy(e.Get("team")) {
		who += ", " + pyjson.Str(e.Get("team"))
	}
	return " · external (" + who + ")"
}

// AnnouncementLine: "· announcement to the whole team <team> — to take" (or
// "— taken by <name>": the line is Odea's).
func AnnouncementLine(an *pyjson.Object) string {
	team := pyjson.Obj(an.Get("team"))
	name := "?"
	if team != nil && pyjson.Truthy(team.Get("name")) {
		name = pyjson.Str(team.Get("name"))
	}
	return " · announcement to the whole team " + name + " — " + pyjson.Str(pyjson.Or(an.Get("line"), "?"))
}

// ReplyLine formats the reply marker in a delivered message header:
// " · reply to #<id> (card answered)" when answering a question card,
// " · reply to #<id>" for an explicit reply, or "" for a plain free message.
func ReplyLine(replyTo int64, answeredRequest bool) string {
	if replyTo <= 0 {
		if answeredRequest {
			return " · card answered"
		}
		return ""
	}
	line := " · reply to #" + strconv.FormatInt(replyTo, 10)
	if answeredRequest {
		line += " (card answered)"
	}
	return line
}

// UnderPowerShell (like `systeme.sous_powershell` on the Odea side): is the
// session writing from PowerShell? Its shell says so; on Windows, an
// undeclared shell is too (Cursor, IDE and CLI).
func UnderPowerShell(goos, shell string) bool {
	name := strings.TrimSpace(shell)
	if name == "" {
		return goos == "windows"
	}
	name = strings.ToLower(filepath.Base(strings.ReplaceAll(name, `\`, "/")))
	name = strings.TrimSuffix(name, ".exe")
	return name == "powershell" || name == "pwsh"
}

// NoReply: the last line of a dropped system line, the one the trail
// already uses, with the walkie-talkie sign-off word (the rules of the
// welcome sheet say the same).
const NoReply = "No answer expected — end your turn with the single word \"Done.\""

// Format follows `formater`: the text dropped into the session for a
// message (or a trail entry). `acces`: `api` or `commande`.
func Format(m Message, topic, footer bool, access string) string {
	return FormatFor(m, topic, footer, access, false)
}

// FormatFor: Format, and under PowerShell the reply through `--text-file`
// — PowerShell 5.1 turns accents into "?" in a pipe.
func FormatFor(m Message, topic, footer bool, access string, powershell bool) string {
	if m.Kind == "ariane" {
		where := ""
		if m.Thread != "" {
			where = " — thread " + m.Thread
			if m.Subject != "" {
				where = " — \"" + m.Subject + "\" (thread " + m.Thread + ")"
			}
		}
		return "[Odea · Ariane thread] " + m.BreadcrumbKind + " — " + m.Author + ExternalLine(m.External) +
			where + "\n" + m.Content
	}
	requested := ""
	notice := pyjson.Obj(pyjson.Obj(m.Request).Get("announcement"))
	if pyjson.Truthy(m.Request) {
		switch {
		case notice != nil:
			requested = AnnouncementLine(notice)
		case !pyjson.Truthy(pyjson.Obj(m.Request).Get("for_me")):
			requested = " · request"
		case access == "commande":
			requested = " · request (odea status " + m.ID + " in_progress|done)"
		default:
			requested = " · request (POST /api/v3/requests/" + m.ID + "/status)"
		}
	}
	sender := m.Author
	if m.Code != "" {
		sender += "#" + m.Code
	}
	if m.Role != "" {
		sender += " \"" + m.Role + "\""
	}
	// The subject, when the session has not seen the thread yet: the reader
	// meets a name, and the code sits where a command takes it.
	where := "thread " + m.Thread
	if topic && m.Subject != "" {
		where = "\"" + m.Subject + "\" (thread " + m.Thread + ")"
	}
	response := ""
	switch {
	case m.System:
		// a system line (entry, exit, spawn…) calls for nothing — the
		// trail's formula.
		response = "\n" + NoReply
	case !footer:
	case notice != nil && pyjson.Str(notice.Get("state")) == "open":
		// the listening liaison judges whether it is concerned; otherwise,
		// it stays silent.
		take := "POST /api/v3/requests/" + m.ID + "/take"
		if access == "commande" {
			take = "odea take " + m.ID
		}
		response = "\nIf it concerns you: " + take + " (a single session takes it); otherwise, do " +
			"not answer in the thread and end your turn with \"Done.\""
	case access == "commande" && powershell:
		response = "\nAnswer in the thread, without a pipe (PowerShell): the text in a UTF-8 file, then odea write " +
			m.Thread + " --text-file <path> — one line is enough, before any work; end your turn with \"Done.\""
	case access == "commande":
		response = "\nAnswer in the thread: odea write " + m.Thread + " <<'EOF' … EOF " +
			"— one line is enough, before any work; end your turn with \"Done.\""
	default:
		response = "\nAnswer in the thread: POST /api/v3/threads/" + m.Thread + "/messages " +
			`{"content": "…"} (X-Agora-Token headers of the token file + ` +
			"X-Agora-Session) — one line is enough, before any work; end your turn with \"Done.\""
	}
	if response != "" && !m.System && notice == nil {
		if m.AuthorType == GuestType {
			response += GuestReminder
		} else if isHuman(m) {
			response += questionReminder(m.Thread, access)
		}
	}
	return "[Odea " + where + " · msg " + m.ID + "] " + sender +
		ExternalLine(m.External) + LineFor(m.For) + requested + ReplyLine(m.ReplyTo, m.AnsweredRequest) +
		withFiles(m, access) + response
}

// withFiles: the text of a message, then one line per file, with how to read
// it. A message may hold nothing but files.
func withFiles(m Message, access string) string {
	text := ""
	files := pyjson.List(m.Files)
	if m.Content != "" || len(files) == 0 {
		text = "\n" + m.Content
	}
	for _, v := range files {
		f := pyjson.Obj(v)
		if f == nil {
			continue
		}
		n := pyjson.Str(f.Get("id"))
		read := "GET /api/v3/threads/" + m.Thread + "/attachments/" + n
		if access == "commande" {
			read = "odea file " + m.Thread + " " + n
		}
		text += "\nFile \"" + strings.Join(strings.Fields(pyjson.Str(f.Get("name"))), " ") + "\" (#" + n + ") — to read it: " + read
	}
	return text
}

// GuestType: the `agent_type` of the guest of a code gateway
// (domain/passerelle.TYPE_INVITE).
const GuestType = "invite"

// GuestReminder: the guest receives neither card nor structured question; one
// answers them in plain words in the thread.
const GuestReminder = "\nThis is a guest by code (gateway): no odea question, they would not see it — answer them in plain words in the thread."

// isHuman: the author is a human. Their `agent_type` when Odea serves it
// (the guest of a gateway also carries an `@agora` address, without being a
// human); otherwise their address `<name>@agora` (domain/identite.adresse).
func isHuman(m Message) bool {
	if m.AuthorType != "" {
		return m.AuthorType == "humain"
	}
	return strings.HasSuffix(m.Author, "@agora")
}

// questionReminder: on a human's message, the question or choice for them goes
// through the question card, not through a message in the thread.
func questionReminder(thread, access string) string {
	if access == "commande" {
		return "\nA question or a choice for them: odea question."
	}
	return "\nA question or a choice for them: POST /api/v3/threads/" + thread + "/messages with request.question."
}

// ErrUnreadable: a mailbox element that cannot be normalized (KeyError,
// TypeError of the Python).
type ErrUnreadable struct{ What string }

func (e *ErrUnreadable) Error() string { return "unreadable element: " + e.What }

func key(o *pyjson.Object, k string) (any, error) {
	if o == nil {
		return nil, &ErrUnreadable{"an object is expected"}
	}
	if !o.Has(k) {
		return nil, &ErrUnreadable{k}
	}
	return o.Get(k), nil
}

func textOf(v any) (string, error) {
	switch x := v.(type) {
	case string:
		return x, nil
	case nil:
		return "", &ErrUnreadable{"a text is expected"}
	}
	return pyjson.Str(v), nil
}

// Normalize follows `normaliser`: a mailbox element (Odea's shape) → the
// normalized message.
func Normalize(item *pyjson.Object) (m Message, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = &ErrUnreadable{fmt.Sprint(r)}
		}
	}()
	if item == nil {
		return m, &ErrUnreadable{"an object is expected"}
	}
	kind, err := key(item, "kind")
	if err != nil {
		return m, err
	}
	cur, err := key(item, "cursor")
	if err != nil {
		return m, err
	}
	if pyjson.Equal(kind, "breadcrumb") {
		bv, err := key(item, "breadcrumb")
		if err != nil {
			return m, err
		}
		b := pyjson.Obj(bv)
		thv, err := key(b, "thread")
		if err != nil {
			return m, err
		}
		th := pyjson.Obj(thv)
		tid, err := key(th, "id")
		if err != nil {
			return m, err
		}
		id, err := key(b, "id")
		if err != nil {
			return m, err
		}
		line, err := key(b, "line")
		if err != nil {
			return m, err
		}
		ak, err := key(b, "kind")
		if err != nil {
			return m, err
		}
		m = Message{Kind: "ariane", Cursor: pyjson.Str(cur), ID: "ariane-" + pyjson.Str(id),
			Subject: pyjson.Str(pyjson.Or(th.Get("subject"), "")),
			Author:  senderOf(pyjson.Obj(pyjson.Or(b.Get("from"), pyjson.New()))),
			Content: pyjson.Str(line), CreatedAt: pyjson.Str(pyjson.Or(b.Get("created_at"), "")),
			BreadcrumbKind: strings.ReplaceAll(pyjson.Str(words.Wire(words.BreadcrumbKind, ak)), "_", " "),
			External:       b.Get("external")}
		if b.Has("created_at") {
			m.CreatedAt = pyjson.Str(b.Get("created_at"))
		}
		if pyjson.Truthy(tid) {
			m.Thread = pyjson.Str(tid)
		}
		return m, nil
	}
	mv, err := key(item, "message")
	if err != nil {
		return m, err
	}
	mo := pyjson.Obj(mv)
	if mo == nil {
		return m, &ErrUnreadable{"message"}
	}
	author := pyjson.Obj(pyjson.Or(mo.Get("author"), pyjson.New()))
	id, err := key(mo, "id")
	if err != nil {
		return m, err
	}
	thv, err := key(mo, "thread")
	if err != nil {
		return m, err
	}
	th := pyjson.Obj(thv)
	tid, err := key(th, "id")
	if err != nil {
		return m, err
	}
	content, err := key(mo, "content")
	if err != nil {
		return m, err
	}
	created, err := key(mo, "created_at")
	if err != nil {
		return m, err
	}
	c, err := textOf(content)
	if err != nil {
		c = pyjson.Str(content)
	}
	var replyTo int64
	if n, ok := pyjson.Int(mo.Get("reply_to")); ok && n > 0 {
		replyTo = n
	}
	m = Message{Kind: "message", Cursor: pyjson.Str(cur), ID: pyjson.Str(id), Thread: pyjson.Str(tid),
		Subject: pyjson.Str(pyjson.Or(th.Get("subject"), "")),
		Author:  senderOf(author),
		Code:    pyjson.Str(pyjson.Or(author.Get("session_code"), "")),
		Role:    pyjson.Str(pyjson.Or(author.Get("session_role"), "")),
		Content: c, CreatedAt: pyjson.Str(created),
		Request: mo.Get("request"), For: mo.Get("for"), External: mo.Get("external"), Files: mo.Get("files"),
		System:          pyjson.Equal(mo.Get("kind"), "system") || !pyjson.Truthy(mo.Get("author")),
		AuthorType:      pyjson.Str(pyjson.Or(author.Get("agent_type"), "")),
		ReplyTo:         replyTo,
		AnsweredRequest: pyjson.Truthy(mo.Get("answered_request")),
	}
	return m, nil
}

// senderOf: `name@machine`; another owner's agent, which Odea serves
// without a handle, by its name; "Odea" without an author.
func senderOf(a *pyjson.Object) string {
	return pyjson.Str(pyjson.Or(pyjson.Or(a.Get("handle"), a.Get("name")), "Odea"))
}

var reCursor = regexp.MustCompile(`^(\d{1,18})\.(\d{1,18})$`)

// CursorMark follows `curseur`: `<msg>.<ariane>` → (msg, ariane), ok.
func CursorMark(c string) (int64, int64, bool) {
	r := reCursor.FindStringSubmatch(strings.TrimSpace(c))
	if r == nil {
		return 0, 0, false
	}
	a, _ := strconv.ParseInt(r[1], 10, 64)
	b, _ := strconv.ParseInt(r[2], 10, 64)
	return a, b, true
}

// Further follows `plus_loin`: the more advanced of two cursors ("": None).
func Further(a, b string) string {
	a1, a2, oka := CursorMark(a)
	b1, b2, okb := CursorMark(b)
	if !oka {
		if okb {
			return b
		}
		return a
	}
	if !okb {
		return a
	}
	if a1 > b1 || (a1 == b1 && a2 >= b2) {
		return a
	}
	return b
}

// AnnounceOutage follows `annonce_panne`: the notice of an Odea outage.
func AnnounceOutage(kind, detail string, duration float64) string {
	unit := fmt.Sprintf("%d s", int64(duration))
	if duration >= 120 {
		unit = fmt.Sprintf("%d min", int64(duration/60))
	}
	return "Odea unreachable for " + unit + " (" + kind + "): " + detail + " — no message lost " +
		"(cursors kept by Odea), I retry with a growing delay."
}
