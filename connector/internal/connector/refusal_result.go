package connector

import (
	"agora/connector/internal/contract"
	"agora/connector/internal/pyjson"
)

// refusalResult: the result of an action a tool refused. A refusal that carries
// a code lets the interface write its own sentence from it (reason_code).
func refusalResult(r *contract.Refusal) *pyjson.Object {
	res := result("rejected", r.Reason)
	if r.Code != "" {
		res.Set("reason_code", r.Code)
	}
	return res
}
