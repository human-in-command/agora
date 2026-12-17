package domain

import (
	"strings"
	"time"
)

// The state a session shows when it will not answer for now (#895): one state,
// not one per cause. What the reader needs is whether an answer can come and
// what to do about it, not a taxonomy of causes.
const SessionStateWillNotAnswer = "will_not_answer"

// The reasons carried with that state, in the order in which they win.
const (
	// AnswerReasonSubscriptionSuspended: the owner suspended the subscription
	// the session draws on; nothing will serve it until it is resumed.
	AnswerReasonSubscriptionSuspended = "subscription_suspended"
	// AnswerReasonSubscriptionPaused: the subscription is out of credit or
	// paused for a quota window, possibly until a known time.
	AnswerReasonSubscriptionPaused = "subscription_paused"
)

// SessionAnswerInput is what the server measured about one open session: every
// field is a reading (database, presence store, tool counters), never an
// inference from an error message. A nil reading means unknown, and unknown is
// never "will not answer".
type SessionAnswerInput struct {
	Now time.Time
	// State is the structural state derived from the runtime: listening, busy,
	// unreachable, inactive, ended, or hibernated when the caller knows it.
	State string
	// Suspended: the session draws on a subscription its owner suspended.
	Suspended bool
	// CreditPaused: the session draws on a subscription out of credit or paused
	// for a quota window, with CreditPausedUntil the end of that pause when the
	// reading carries one.
	CreditPaused      bool
	CreditPausedUntil *time.Time
}

// SessionAnswer is the state to show and, when the session will not answer, why
// and until when.
type SessionAnswer struct {
	State  string
	Reason string
	Until  *time.Time
}

// WillAnswer reports whether an answer can still come from the session.
func (a SessionAnswer) WillAnswer() bool { return a.State != SessionStateWillNotAnswer }

// DecideSessionAnswer decides, for one open session, whether it will answer for
// now and why not. Every surface shows this state: the pulse, the session sheet
// and the interface read this rule, so it exists once.
//
// The order matters. A terminated session, or one whose host is out of reach,
// says nothing about its subscription: that stays the fact to show. Then the
// subscription comes before hibernation: a sleeping session whose subscription
// is suspended would not wake either, and it is the one believed reachable.
// Anything else answers.
//
// A turn that measures nothing is deliberately not a reason: no capability says
// whether a tool counts its usage during the turn or only at its end, so the
// server cannot tell a stalled turn from a working one (#895).
func DecideSessionAnswer(in SessionAnswerInput) SessionAnswer {
	state := strings.ToLower(strings.TrimSpace(in.State))
	switch state {
	case "ended", "unreachable", "inactive":
		return SessionAnswer{State: in.State}
	}
	if in.Suspended {
		return SessionAnswer{State: SessionStateWillNotAnswer, Reason: AnswerReasonSubscriptionSuspended}
	}
	// An end already behind us leaves the subscription free to serve again:
	// answer now rather than wait for the sweeper to notice.
	if in.CreditPaused && (in.CreditPausedUntil == nil || in.CreditPausedUntil.After(in.Now)) {
		return SessionAnswer{State: SessionStateWillNotAnswer, Reason: AnswerReasonSubscriptionPaused, Until: in.CreditPausedUntil}
	}
	if state == "hibernated" {
		return SessionAnswer{State: "hibernated"}
	}
	return SessionAnswer{State: in.State}
}
