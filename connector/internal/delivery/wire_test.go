package delivery

import (
	"agora/connector/internal/pyjson"
	"agora/connector/internal/v3fake"
)

// wireItem: a mailbox item written in the old dialect, as the server serves it.
func wireItem(o *pyjson.Object) *pyjson.Object {
	page := v3fake.Fixture("POST /api/v3/connector/wait",
		pyjson.O("sessions", []any{pyjson.O("items", []any{o})}))
	session := pyjson.Obj(pyjson.List(pyjson.Obj(page).Get("sessions"))[0])
	return pyjson.Obj(pyjson.List(session.Get("items"))[0])
}
