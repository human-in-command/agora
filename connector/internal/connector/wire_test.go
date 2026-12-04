package connector

import (
	"agora/connector/internal/pyjson"
	"agora/connector/internal/v3fake"
)

// servedConfig: a configuration written in the old dialect, as the server
// serves it.
func servedConfig(cfg any) any { return v3fake.Fixture("GET /api/v3/connector/config", cfg) }

// servedAction: an action written in the old dialect, as the server serves it.
func servedAction(a *pyjson.Object) *pyjson.Object {
	r := v3fake.Fixture("GET /api/v3/connector/actions", pyjson.O("actions", []any{a}))
	return pyjson.Obj(pyjson.List(pyjson.Obj(r).Get("actions"))[0])
}
