// Package delivery serves each session (connection, measurements, drop-off
// of messages). Split by responsibility: this file carries the common
// settings, the Call type and Agora's refusals. See signal.go (the signal
// of a hook shim), served_list.go (the served sessions, from their handover to
// their end), persistence.go (the state on the machine), deposit.go (dropping
// off messages), acks.go (the acknowledgements) and stream.go (the long
// poll). The reusable clock (clone of threading.Event) is in event.go.
package delivery

import (
	"errors"
	"regexp"
	"time"

	"agora/connector/internal/api"
	"agora/connector/internal/local"
)

// Settings taken from the Python (agora_livraison.py).
const (
	Version       = "1"
	WaitS         = 25    // long poll of the stream
	QuietOutageS  = 300.0 // an Agora outage is silenced to the session below this
	MaxBackoffS   = 60.0
	LifetimeS     = 1.0  // pulse of the served sessions
	EntriesS      = 1.0  // reading of the real inputs (ZCode)
	RetakeS       = 10.0 // retry of the sessions to be resumed (Agora unreachable)
	Prefix        = "[agora-connecteur]"
	Agent         = "agora-connecteur/livraison-" + Version
	maxStreamWait = 30.0
)

// reKey: a readable tool session key.
var reKey = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,200}$`)

// SignalFields: the kept fields of a signal (`SIGNAL_CHAMPS`), in order.
var SignalFields = []string{"tool", "session_id", "key", "pid", "socket", "token", "mode", "name",
	"repository", "cwd", "access", "mailbox", "signalled_at", "action"}

// Call: Agora's API with the machine's token (errors: *api.Refusal,
// *api.Unreachable). `session`: 0 for none.
type Call func(method, path string, body any, timeout time.Duration, session int64) (any, error)

// DeliveryRefusal: the connector does not take the session.
type DeliveryRefusal = local.DeliveryRefusal

func refusal(code, why string) error { return &DeliveryRefusal{Code: code, Why: why} }

// agoraCode: the code of an Agora error (`e.erreur`, otherwise
// `agora_injoignable`).
func agoraCode(err error) string {
	var r *api.Refusal
	if errors.As(err, &r) {
		return r.ErrorName
	}
	return "agora_injoignable"
}

// isAgora: an Agora error (refusal or unreachable)?
func isAgora(err error) bool {
	var r *api.Refusal
	var i *api.Unreachable
	return errors.As(err, &r) || errors.As(err, &i)
}
