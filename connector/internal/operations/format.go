// Package operations carries one method per agent command (formerly
// `agora_local.Gestes`, ported as is), on top of Odea's API, and the
// formatting of the responses: one line per element, HH:MM Paris time, `ok
// #2745 · thread 35`, `refusal <code>: <why> → <what to do>`. The outputs
// were the Python's, byte for byte; the texts are in English since.
//
// It also carries `Handle` (formerly `ServeurLocal.traiter`): a request of
// the `odea` command, arrived through the local socket → the response.
package operations

import (
	"fmt"
	"net/url"
	"strings"
	"time"
	_ "time/tzdata" // Paris time everywhere, Windows included
	"unicode"

	"agora/connector/internal/api"
	"agora/connector/internal/pyjson"
)

// Paris: the user's time zone.
var Paris = func() *time.Location {
	l, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		return time.Local
	}
	return l
}()

// Now: the clock (replaced in tests).
var Now = time.Now

// ISODate follows `_dt`: `datetime.fromisoformat` (a final `Z` accepted);
// without a time zone: UTC.
func ISODate(v any) (time.Time, bool) {
	s, ok := v.(string)
	if !ok {
		return time.Time{}, false
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	if strings.HasSuffix(s, "Z") {
		s = s[:len(s)-1] + "+00:00"
	}
	for _, f := range []string{
		"2006-01-02T15:04:05.999999999-07:00", "2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02T15:04-07:00", "2006-01-02 15:04-07:00",
		"2006-01-02T15:04:05-0700", "2006-01-02T15-07:00",
	} {
		if t, err := time.Parse(f, s); err == nil {
			return t, true
		}
	}
	for _, f := range []string{
		"2006-01-02T15:04:05.999999999", "2006-01-02 15:04:05.999999999",
		"2006-01-02T15:04", "2006-01-02 15:04", "2006-01-02T15", "2006-01-02",
	} {
		if t, err := time.ParseInLocation(f, s, time.UTC); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// HM follows `hm`: HH:MM Paris time; DD/MM HH:MM if it is not today.
func HM(iso any) string {
	t, ok := ISODate(iso)
	if !ok {
		return "?"
	}
	loc := t.In(Paris)
	day := Now().In(Paris)
	if loc.Year() == day.Year() && loc.YearDay() == day.YearDay() {
		return loc.Format("15:04")
	}
	return loc.Format("02/01 15:04")
}

// OneLine follows `une_ligne`: blanks reduced, `n` characters at most (the
// last one becomes "…").
func OneLine(text any, n int) string {
	t := strings.Join(strings.FieldsFunc(pyjson.Str(pyjson.Or(text, "")), pyjson.PySpace), " ")
	r := []rune(t)
	if len(r) <= n {
		return t
	}
	return string(r[:n-1]) + "…"
}

// Who formats an identity as `handle#<code> "<role>"` when a session code is
// present (or `handle#<code>` without role), and `handle` (or `handle "<role>"`)
// otherwise.
func Who(ident any) string {
	o, ok := ident.(*pyjson.Object)
	if !ok || o == nil {
		return "Odea"
	}
	h := pyjson.Str(pyjson.Or(pyjson.Or(o.Get("handle"), o.Get("name")), "?"))
	if code := o.Get("session_code"); pyjson.Truthy(code) {
		h += "#" + pyjson.Str(code)
	}
	if role := o.Get("session_role"); pyjson.Truthy(role) {
		return h + " \"" + pyjson.Str(role) + "\""
	}
	return h
}

// threadRef names a thread the way a human reads it — `"Release checklist"
// (#77)` — the code only where a command takes it. The bare code when the
// response carries no subject: a name is never invented.
func threadRef(id string, subject any) string {
	if subj := OneLine(subject, 100); subj != "" {
		return "\"" + subj + "\" (#" + id + ")"
	}
	return id
}

// AgoraRefusal follows `refus_agora`: an Odea refusal in one line.
func AgoraRefusal(e *api.Refusal) string {
	c := e.PyBody
	why := OneLine(pyjson.Or(c.Get("why"), fmt.Sprintf("HTTP %d", e.Code)), 600)
	what := OneLine(pyjson.Or(c.Get("what_to_do"), ""), 600)
	l := "refusal " + e.ErrorName + ": " + why
	if what != "" {
		l += " → " + what
	}
	return l
}

// Message follows `message`: `[#2750 10:42] author « role »`, then the text.
func Message(m *pyjson.Object) string {
	head := "[#" + pyjson.Str(m.Get("id")) + " " + HM(m.Get("created_at")) + "]"
	if pyjson.Equal(m.Get("kind"), "system") {
		return head + " · " + OneLine(m.Get("content"), 300)
	}
	if pyjson.Truthy(m.Get("deleted")) {
		l := head + " " + Who(m.Get("author")) + " — deleted by " + pyjson.Str(pyjson.Or(m.Get("deleted_by"), "?"))
		if pyjson.Truthy(m.Get("deleted_reason")) {
			l += " (" + OneLine(m.Get("deleted_reason"), 120) + ")"
		}
		return l
	}
	var extra []string
	if pyjson.Truthy(m.Get("reply_to")) && !pyjson.Truthy(m.Get("reply_to_defaulted")) {
		extra = append(extra, "reply to #"+pyjson.Str(m.Get("reply_to")))
	}
	if pyjson.Equal(m.Get("kind"), "request") {
		extra = append(extra, "request")
	}
	if purpose := pyjson.Obj(m.Get("for")); purpose != nil {
		if pyjson.Truthy(purpose.Get("for_me")) {
			extra = append(extra, "for you")
		} else {
			extra = append(extra, "for "+Who(purpose))
		}
	}
	firstOne := head + " " + Who(m.Get("author"))
	if len(extra) > 0 {
		firstOne += " · " + strings.Join(extra, " · ")
	}
	lines := []string{firstOne}
	files := fileLines(m)
	if content := pyjson.Str(pyjson.Or(m.Get("content"), "")); content != "" || len(files) == 0 {
		lines = append(lines, content)
	}
	lines = append(lines, files...)
	lines = append(lines, Options(m)...)
	if req := pyjson.Obj(m.Get("request")); req != nil && pyjson.Truthy(req.Get("text")) {
		for _, l := range SplitLines(pyjson.Str(req.Get("text"))) {
			lines = append(lines, "  → "+l)
		}
	}
	return strings.Join(lines, "\n")
}

// fileLines: one line per file of a message, with the command that reads it.
func fileLines(m *pyjson.Object) []string {
	var out []string
	for _, v := range pyjson.List(m.Get("files")) {
		f := pyjson.Obj(v)
		if f == nil || pyjson.Truthy(f.Get("archived")) {
			continue
		}
		n := pyjson.Str(f.Get("id"))
		out = append(out, "File \""+OneLine(f.Get("name"), 120)+"\" (#"+n+") — to read it: odea file "+pyjson.Str(m.Get("thread_id"))+" "+n)
	}
	return out
}

// SplitLines follows `str.splitlines()`.
func SplitLines(s string) []string {
	var out []string
	r := []rune(s)
	start := 0
	for i := 0; i < len(r); i++ {
		switch r[i] {
		case '\n', '\x0b', '\x0c', '\x1c', '\x1d', '\x1e', '\x85', ' ', ' ':
			out = append(out, string(r[start:i]))
			start = i + 1
		case '\r':
			out = append(out, string(r[start:i]))
			if i+1 < len(r) && r[i+1] == '\n' {
				i++
			}
			start = i + 1
		}
	}
	if start < len(r) {
		out = append(out, string(r[start:]))
	}
	return out
}

// Options follows `_options`.
func Options(m *pyjson.Object) []string {
	var out []string
	reco := m.Get("recommended")
	for i, o := range iterable(pyjson.Or(m.Get("options"), []any{})) {
		l := fmt.Sprintf("  %d. %s", i+1, pyjson.Str(o))
		if reco != nil && pyjson.Equal(reco, int64(i)) {
			l += " (recommended)"
		}
		out = append(out, l)
	}
	return out
}

// iterable: the elements of a list, the keys of an object, the characters of
// a text (what `for x in v` walks in Python).
func iterable(v any) []any {
	switch x := v.(type) {
	case []any:
		return x
	case *pyjson.Object:
		var out []any
		for _, k := range x.Keys() {
			out = append(out, k)
		}
		return out
	case string:
		var out []any
		for _, r := range x {
			out = append(out, string(r))
		}
		return out
	}
	return nil
}

// Reminders follows `_rappels`: the conduct reminders of a write.
func Reminders(r any) []string {
	var out []string
	o := pyjson.Obj(r)
	for _, x := range iterable(pyjson.Or(o.Get("reminders"), []any{})) {
		if xo := pyjson.Obj(x); xo != nil {
			out = append(out, "reminder "+pyjson.Str(pyjson.Or(xo.Get("rule"), ""))+": "+OneLine(xo.Get("line"), 400))
		}
	}
	return out
}

// Output: the text, the raw response (for --json) and the code.
type Output struct {
	Text string
	Raw  any
	Code int
}

// Output follows `Sortie.rendu`.
func (s Output) Output(json bool) string {
	if json && s.Raw != nil {
		return pyjson.Dumps(s.Raw, 1)
	}
	return s.Text
}

// Param: a query parameter (in order).
type Param struct {
	Key string
	Val any
}

// Q follows `_q`: the parameters that are neither None nor False, encoded by
// `urlencode` (quote_plus of `str(v)`).
func Q(params ...Param) string {
	var parts []string
	for _, p := range params {
		if p.Val == nil {
			continue
		}
		if b, ok := p.Val.(bool); ok && !b {
			continue
		}
		parts = append(parts, url.QueryEscape(p.Key)+"="+url.QueryEscape(pyjson.Str(p.Val)))
	}
	if len(parts) == 0 {
		return ""
	}
	return "?" + strings.Join(parts, "&")
}

// HumanTime: the time when the human spoke, HH:MM (today, Paris time) or
// ISO 8601 as is.
func HumanTime(value string) string {
	v := strings.TrimFunc(value, pyjson.PySpace)
	if (len([]rune(v)) == 4 || len([]rune(v)) == 5) && strings.Contains(v, ":") {
		h, mn, _ := strings.Cut(v, ":")
		if digits(h) && digits(mn) {
			hh, mm := atoi(h), atoi(mn)
			if hh < 24 && mm < 60 {
				j := Now().In(Paris)
				t := time.Date(j.Year(), j.Month(), j.Day(), hh, mm, 0, 0, Paris)
				return t.Format("2006-01-02T15:04:05-07:00")
			}
		}
	}
	return v
}

// CompactSize: a number of tokens at a glance — "870", "430 k", "1 M",
// "1.2 M".
func CompactSize(n int64) string {
	if n < 1000 {
		return fmt.Sprintf("%d", n)
	}
	if n < 1_000_000 {
		return fmt.Sprintf("%d k", n/1000)
	}
	d := float64(n) / 1_000_000
	if d >= 10 {
		return fmt.Sprintf("%d M", int64(d+0.5))
	}
	return strings.TrimSuffix(fmt.Sprintf("%.1f", d), ".0") + " M"
}

// HumanDuration: an age in seconds, read at a glance — "12 min", "1 h 05", "2
// h".
func HumanDuration(s int64) string {
	if s < 3600 {
		return fmt.Sprintf("%d min", s/60)
	}
	h, m := s/3600, (s%3600)/60
	if m == 0 {
		return fmt.Sprintf("%d h", h)
	}
	return fmt.Sprintf("%d h %02d", h, m)
}

func digits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

func atoi(s string) int {
	n := 0
	for _, r := range s {
		n = n*10 + int(unicode.ToLower(r)-'0')
		if r < '0' || r > '9' {
			return 99 // non-ASCII digit: out of bounds, returned as is
		}
	}
	return n
}
