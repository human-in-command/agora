package contract

import "time"

// The connection state of a tool on the machine — the contract common to all
// tools. Claude implements it first; ZCode, Cursor and Codex will join
// without changing the shape. Never a token, nor an e-mail address: a state,
// since when, why.

// The connection states.
const (
	Connected    = "connected"
	Disconnected = "disconnected"
	// Unknown: the tool cannot say (nothing to read, a failed read). Agora
	// draws nothing from it: neither alert, nor recovery.
	Unknown = "unknown"
)

// ConnectionState: what the tool knows about its connection on the machine.
//   - Since: the start of the disconnection (zero: connected, or unknown);
//   - Reason: why the tool says it is disconnected, in plain words;
//   - Source: how it was learned (file, command);
//   - ExpiresAt: the expiry of the login, when the tool gives it (zero: not said);
//   - Pending: the Agora messages held on the machine for lack of connection (-1: the tool does not count them).
type ConnectionState struct {
	State     string
	Since     time.Time
	Reason    string
	Source    string
	ExpiresAt time.Time
	Pending   int
}

// Connection: optional, the tool says its connection state on the machine.
// Called at each heartbeat of the connector (every few seconds): an
// expensive read spaces itself out.
type Connection interface {
	Connection() ConnectionState
}

// ModelsRefresher: optional, the tool forgets its cached model list so that the next
// declaration reads it again (called when its connection comes back: the list read while it was
// cut is only the fallback).
type ModelsRefresher interface {
	RefreshModels()
}

// Reconnect the tool from the "For You" card (a single "Reconnect" action).
// The connector runs the tool's login on the machine, returns the link to
// open (Agora shows it to the human, owner of the machine), passes on the
// pasted code when the tool expects one (Claude), then reads the state
// again. Never a token: it stays on the machine; the output of the login
// command does not leave the machine (it can carry the account's e-mail
// address).

// Login: a login in progress on the machine.
type Login interface {
	// Link: the address to open in a browser (https).
	Link() string
	// UserCode: the code to type in the browser, if the tool shows
	// one (Codex); empty otherwise.
	UserCode() string
	// AwaitsCode: a code has to be copied back to the machine (Claude).
	AwaitsCode() bool
	// Paste: the code pasted by the human, written into the login
	// (AwaitsCode).
	Paste(code string) error
	// Finish: the outcome of the login, a single value, when it ends (code
	// accepted or refused, connection seen by the tool, timeout,
	// abandonment).
	Finish() <-chan LoginOutcome
	// Abandon: stop the login (cancelled, expired); no effect if it is
	// over.
	Abandon()
}

// LoginOutcome: what the login produced. Message: a sentence for the card,
// written by the adapter (never the raw output of the tool).
type LoginOutcome struct {
	Connected bool
	Message   string
}

// Reconnection: optional, the tool can redo its login on the machine.
type Reconnection interface {
	// Reconnect: runs the login, returns as soon as the link is known (or
	// an error, in plain words, without secret).
	Reconnect() (Login, error)
}
