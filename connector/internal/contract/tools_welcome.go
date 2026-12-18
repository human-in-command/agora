package contract

import (
	"io"
	"time"
	"unicode/utf16"

	"agora/connector/internal/pyjson"
)

// Watch: optional, the tool's idle watch, held by the session itself
// between two turns (ZCode: `odea attendre`, which holds a connection on
// the service socket to stay "listening").
type Watch interface {
	Wait(argv []string, output io.Writer) int
}

// CustomWelcome: optional, the tool composes itself the welcome sent
// by its hook shim, instead of the generic template of `Welcome.Start`
// (CLAUDE_ENV_FILE, textual welcome sheet specific to Claude Code): ZCode
// has neither — its own welcome sheet, without a token on the hook shim
// side, and its idle watch. `ctx`: WelcomeContext, what the tool reads of
// the generic welcome that calls it (`*livraison.Welcome` today, which
// satisfies it by its shape) — it replaces `ctx any` and the unchecked
// assertion the tool had to do itself (risk of panic).
type CustomWelcome interface {
	StartWelcome(ctx WelcomeContext, sig Signal, peerPID int, aPID bool, liveWatch bool) RenderedWelcome
}

// WelcomeContext: what an CustomWelcome reads of the generic welcome
// that calls it. Each method is named apart from the field it reads on the
// `livraison.Welcome` side (Root, Call, URL, Binary, Deliverer): a type
// cannot carry a field and a method of the same name.
type WelcomeContext interface {
	// RootOf: the repository root of this working folder (GitRoot by
	// default), to resolve the repository of a signal without its root
	// already done (formerly machine.EffectiveRepository).
	RootOf(cwd string) string
	// Declare: POST /api/v3/sessions with the machine's token.
	Declare(sig Signal, repo string) (any, error)
	// Do: a direct call to Odea (welcome sheet, status…).
	Do(method, path string, body any, timeout time.Duration, session int64) (any, error)
	// WelcomeSheetPath: the path of the welcome sheet, the same for all tools
	// (`livraison.WelcomeSheetPath`: the `commande` sheet, short outside
	// startup). ZCode asked for the `api` sheet (55,000 characters with the
	// spec), which its hook cut: it received nothing.
	WelcomeSheetPath(sid int64, source string) string
	// IdentityLine: the displayed label of the declared identity.
	IdentityLine(ident *pyjson.Object, sid int64, code, role string) string
	// Record: the log of the welcome.
	Record(message string)
	// ValidateSignal: validates again an already built Signal, like a signal
	// read from a hook shim (ReadSignal).
	ValidateSignal(sig Signal) (Signal, error)
	// AgoraAddress, BinaryPath: what the custom welcome quotes (its error
	// messages, its watch command).
	AgoraAddress() string
	BinaryPath() string
	// DelivererOf: the machine's deliverer (nil: "livraison": false).
	DelivererOf() DelivererWelcome
	// BoundWelcome: joins `avant`, `fiche` and `apres` into one welcome,
	// bounded to the tool's cap (WelcomeCap): beyond it, the short
	// welcome sheet asked again from Odea (at startup only: elsewhere, it
	// already is); beyond it still, a line in its place. Returns the text
	// and `courte` (true if the sheet was replaced for lack of room); each
	// fallback is written in the machine's log. `identite`: the connector's
	// identity line, which precedes the line put in place of the sheet (the
	// server's one leaves with the sheet).
	BoundWelcome(tool, source string, sid int64, identity string, before []string, sheet string, after []string) (string, bool)
	// WakeupLines: the "Réveil" line of session `sid` (delivered, or not
	// for `raison`), then that of its permissions if the mode is known — the
	// text of all tools (contract/wakeup.go).
	WakeupLines(sig Signal, sid int64, delivered bool, reason string) []string
}

// WelcomeCap: optional, what the tool's welcome channel (the output of
// its startup hook) carries: `caracteres` (counted as JavaScript does, in
// UTF-16 units: MeasureWelcome) and `octets` (the text as a JSON string); 0:
// no known cap. Beyond it, the connector serves the short welcome sheet
// (BoundWelcome).
type WelcomeCap interface {
	WelcomeCap() (characters, bytesRead int)
}

// MeasureWelcome: the measure of a welcome against a WelcomeCap — the
// characters in UTF-16 units (the length of a JavaScript string, the one
// Claude Code and ZCode compare), the bytes of the text as a JSON string
// (UTF-8, escapes and quotes included: what a hook that answers in JSON
// carries).
func MeasureWelcome(text string) (characters, bytesRead int) {
	for _, r := range text {
		characters += utf16.RuneLen(r)
	}
	return characters, len(pyjson.Dumps(text, -1))
}

// DelivererWelcome: optional for WelcomeContext (nil if "livraison": false),
// what a custom welcome reads of the deliverer to hand over its session
// without going through the generic template (`delivery.Deliverer` today,
// which satisfies it by its shape).
type DelivererWelcome interface {
	// ServeSignal: hands over an already built signal (ValidateSignal),
	// without going through the rules specific to Claude Code (wake_mode,
	// messaging socket).
	ServeSignal(sig Signal, peerPID int, aPID bool, resume bool) (string, error)
}

// RenderedWelcome: the response of a custom welcome, same shape as the generic
// response of `livraison.Welcome.Start` — named rather than set by hand
// in a `*pyjson.Object`; the edge (`delivery`) serializes it. SessionID:
// known only if WithSessionID (early returns, before the declaration, have
// none).
type RenderedWelcome struct {
	Code          int
	Output        string
	Served        bool
	SessionID     int64
	WithSessionID bool
	// Short: the welcome sheet was replaced for lack of room
	// (BoundWelcome) — the served welcome pushed to Odea says so.
	Short bool
}
