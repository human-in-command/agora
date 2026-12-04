// The served welcome: what the connector serves to a session at startup,
// measured against its tool's cap (contract.WelcomeCap) — beyond it, the
// short welcome sheet; beyond it still, a line —, then pushed to Agora (`PUT
// /api/v3/connector/sessions/{id}/welcome`) to be read again byte for byte (`agora
// fiche --servie`). Before, nothing measured what was served to a tool:
// ZCode received a 55,000-character welcome sheet that its hook cut, and
// nobody could see it again.
package delivery

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"agora/connector/internal/api"
	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

const (
	// servedPushTimeout: the push of the served welcome, at most; it never
	// delays the hook shim (goroutine).
	servedPushTimeout = 10 * time.Second
	// maxServedText: the text kept by Agora, at most (`accueils_servis`).
	maxServedText = 64000
)

// readSheet: the text of the session's welcome sheet, without its trailing
// line breaks.
func (a *Welcome) readSheet(sid int64, short bool) (string, error) {
	sheet, err := a.Call("GET", welcomeSheetPath(sid, short), nil, 10*time.Second, sid)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(pyjson.Str(pyjson.Or(pyjson.Obj(pyjson.Or(sheet, pyjson.New())).Get("text"), "")), "\n"), nil
}

// ReadWelcomeSheet: contract.WelcomeSheetByConnector — the welcome sheet of a session,
// short or full, for a tool that serves the welcome itself.
func (a *Welcome) ReadWelcomeSheet(sid int64, short bool) (string, error) {
	return a.readSheet(sid, short)
}

// sheetText: the line of the welcome sheet in the generic welcome — its
// text, or what prevented it.
func sheetText(sid int64, text string, err error) string {
	var rf *api.Refusal
	switch {
	case err == nil:
		return text
	case errors.As(err, &rf):
		return fmt.Sprintf("Agora — session %d declared, but welcome sheet refused (%s).", sid, RefusalText(rf))
	}
	return fmt.Sprintf("Agora — session %d declared, but welcome sheet unreachable (%s).", sid, err)
}

// ceiling: the welcome cap of the tool (0, 0: unknown).
func (a *Welcome) ceiling(tool string) (int, int) {
	if p, ok := a.tool(tool).(contract.WelcomeCap); ok {
		return p.WelcomeCap()
	}
	return 0, 0
}

// label: the displayed name of the tool, failing that its agent_type.
func (a *Welcome) label(tool string) string {
	if o := a.tool(tool); o != nil {
		return o.Label()
	}
	return tool
}

// excess: the measure that exceeds the cap ("12000 car. > plafond 10000"), ""
// if it fits.
func excess(car, oct, pc, po int) string {
	switch {
	case pc > 0 && car > pc:
		return fmt.Sprintf("%d chars > cap %d", car, pc)
	case po > 0 && oct > po:
		return fmt.Sprintf("%d bytes > cap %d bytes", oct, po)
	}
	return ""
}

// joinWelcome: the non-empty lines, joined.
func joinWelcome(before []string, sheet string, after []string) string {
	var l []string
	for _, x := range append(append(append([]string{}, before...), sheet), after...) {
		if x != "" {
			l = append(l, x)
		}
	}
	return strings.Join(l, "\n")
}

// BoundWelcome: contract.WelcomeContext.
func (a *Welcome) BoundWelcome(tool, source string, sid int64, identity string, before []string, sheet string, after []string) (string, bool) {
	text := joinWelcome(before, sheet, after)
	pc, po := a.ceiling(tool)
	car, oct := contract.MeasureWelcome(text)
	e := excess(car, oct, pc, po)
	if e == "" {
		return text, false
	}
	name, what := a.label(tool), "welcome"
	if source == "startup" {
		what = "full sheet"
		if short, err := a.readSheet(sid, true); err == nil && short != "" {
			a.journal(fmt.Sprintf("full sheet %s from %s: short sheet served (session %d)", e, name, sid))
			text = joinWelcome(before, short, after)
			car, oct = contract.MeasureWelcome(text)
			if e = excess(car, oct, pc, po); e == "" {
				return text, true
			}
			what = "short sheet"
		} else if err != nil {
			a.journal(fmt.Sprintf("session %d: short sheet unreachable (%v)", sid, err))
		}
	}
	a.journal(fmt.Sprintf("%s %s from %s: one-line fallback served (session %d)", what, e, name, sid))
	// the server's identity line leaves with the welcome sheet; the
	// connector's replaces it.
	if identity != "" && (len(before) == 0 || before[0] != identity) {
		before = append([]string{identity}, before...)
	}
	line := fmt.Sprintf("Agora — welcome sheet too long for %s (%d chars): run `agora welcome` to read it", name, car)
	return joinWelcome(before, line, after), true
}

// pushServed: the served welcome goes to Agora in a goroutine bounded to
// servedPushTimeout — the hook shim does not wait for it. A failure is
// written to the log, never in the session. Nothing without PushServed
// (trials) or session.
func (a *Welcome) pushServed(tool, source string, sid int64, text string, short bool) {
	if !a.PushServed || sid <= 0 {
		return
	}
	car, oct := contract.MeasureWelcome(text)
	pc, po := a.ceiling(tool)
	if utf8.RuneCountInString(text) > maxServedText {
		text = string([]rune(text)[:maxServedText])
	}
	if source == "" {
		source = "startup"
	}
	body := pyjson.O("tool", tool, "source", source, "body", text, "characters", car, "bytes", oct,
		"max_characters", pc, "max_bytes", po, "short", short)
	go func() {
		if _, err := a.Call("PUT", fmt.Sprintf("/api/v3/connector/sessions/%d/welcome", sid), body, servedPushTimeout, 0); err != nil {
			a.journal(fmt.Sprintf("session %d: served welcome not pushed to Agora (%v)", sid, err))
		}
	}()
}
