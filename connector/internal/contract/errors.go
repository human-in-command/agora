// The refusals and failures of the contract.
package contract

import (
	"errors"
	"fmt"
	"time"

	"odea/shared/apiv3"
)

// ErrNotSupported: the primitive does not exist (yet) on this system. The
// capability that depends on it becomes "no, because…".
type ErrNotSupported struct{ What string }

func (e *ErrNotSupported) Error() string { return e.What + ": not supported on this platform" }

// NotSupported builds an ErrNotSupported.
func NotSupported(what string) error { return &ErrNotSupported{What: what} }

// IsNotSupported says whether err comes from an unported primitive.
func IsNotSupported(err error) bool {
	var e *ErrNotSupported
	return errors.As(err, &e)
}

// Refusal: the operation is refused at the time of executing it
// (`agora_contrat.Refus`): the reason, without secret. Kind distinguishes,
// WITHOUT multiplying types, a family of structurally identical refusals of
// which a caller needs to recognize a precise variant (for example
// AlreadyDeliveredRefusal): "" for an ordinary refusal, errors.As still returns the
// Reason, errors.Is spots a given Kind (AlreadyDeliveredRefusal, almost identical to
// Refusal, joined this family instead of being a type of its own).
type Refusal struct {
	Reason string
	Kind   string
	// Code: what the interface writes its own translated sentence from, sent
	// as the action result's reason_code; "" when the Reason is all there is.
	Code apiv3.RefusalCode
}

func (e *Refusal) Error() string { return e.Reason }

// Is: two Refusal of the same (non-empty) Kind are the same sentinel — used
// for errors.Is(err, contract.AlreadyDeliveredRefusal).
func (e *Refusal) Is(target error) bool {
	c, ok := target.(*Refusal)
	return ok && e.Kind != "" && e.Kind == c.Kind
}

// Failure: the operation was attempted and failed (`agora_contrat.Echec`).
// RetryAfter: the wait the provider asked for (`Retry-After` of a 429), 0 if
// nothing is said.
type Failure struct {
	Reason     string
	RetryAfter time.Duration
	Code       apiv3.QuotaReadCode
}

func (e *Failure) Error() string { return e.Reason }

// NewRefusal and NewFailure: with a format.
func NewRefusal(format string, a ...any) error { return &Refusal{Reason: fmt.Sprintf(format, a...)} }

// NewCodedRefusal: a refusal the interface translates, from its code.
func NewCodedRefusal(code apiv3.RefusalCode, format string, a ...any) error {
	return &Refusal{Reason: fmt.Sprintf(format, a...), Code: code}
}

func NewFailure(format string, a ...any) error { return &Failure{Reason: fmt.Sprintf(format, a...)} }

// AlreadyDeliveredRefusal: sentinel (errors.Is) for a *Refusal of Kind "deja_livree" —
// OpenDelivery refuses because another deliverer already holds the lock
// of this session (originally a type of its own, instead of a substring
// comparison on Refusal.Reason, "autre livreur", made by `livraison.ouvrir`,
// so that the adapters (Claude Code, ZCode) report it without depending on a
// precise text).
var AlreadyDeliveredRefusal = &Refusal{Kind: "deja_livree"}

// NewAlreadyDeliveredRefusal: with the reason already formed.
func NewAlreadyDeliveredRefusal(reason string) error {
	return &Refusal{Reason: reason, Kind: "deja_livree"}
}

// ProjectNotApprovedRefusal: sentinel (errors.Is) for a *Refusal of Kind
// "project_not_approved" — a spawn or resumption in a project the human has not
// ticked. The kind stays inside the connector (never sent): the connector tells
// this refusal by its kind, not by reading its text.
var ProjectNotApprovedRefusal = &Refusal{Kind: "project_not_approved"}

// NewProjectNotApprovedRefusal: the refusal of an unapproved project, whatever
// the tool, with its reason already formed.
func NewProjectNotApprovedRefusal(reason string) error {
	return &Refusal{Reason: reason, Kind: "project_not_approved"}
}

// SessionEndedRefusal: sentinel (errors.Is) for a *Refusal of Kind
// "session_ended" — a deposit that crossed the end of its session (the channel
// vanished at the second the session ended). Nothing is lost: the message was
// not taken, it stays to deliver; the deliverer says "session ended", not a
// delivery failure (agora#23).
var SessionEndedRefusal = &Refusal{Kind: "session_ended"}

// NewSessionEndedRefusal: with the reason already formed.
func NewSessionEndedRefusal(reason string) error {
	return &Refusal{Reason: reason, Kind: "session_ended"}
}
