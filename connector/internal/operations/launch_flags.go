package operations

import "agora/connector/internal/pyjson"

// setConfirmFlags sets the confirmation flags of a launch or handoff body:
// --confirm (long brief on spawn, arbitration pre-flight on handoff) and
// --confirm-exhausted (launch anyway on a subscription exhausted or paused
// for quota, refused with 409 account_exhausted otherwise, #912) and
// --confirm-running (launch anyway while a chain is alive for the same thread
// and role, refused with 409 launch_chain_running otherwise, #1007 C). The
// flags are separate: confirming one never confirms the other.
func setConfirmFlags(body *pyjson.Object, a A) {
	if a.b("confirm") {
		body.Set("confirm", true)
	}
	if a.b("confirm_exhausted") {
		body.Set("confirm_exhausted", true)
	}
	if a.b("confirm_running") {
		body.Set("confirm_running", true)
	}
}
