"""Agora's services: one action = one function, whatever the door (agent session,
operator, interface). The route reads the request, builds the `Acteur`, calls
the service and returns the view; the service decides (rights through
`policy.py`, thread constraints), writes (through `db/`) and emits the typed
event (`domain/events.py`).

The first action plugged in is `fils.fermer`; the others go through the same
path. `garde` (secret guard, bounds) and `ariane` (delivery) are the helpers
shared by the services, with no dependency on the routes.
"""
