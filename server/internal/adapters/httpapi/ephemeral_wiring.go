package httpapi

func wireRouterEphemeral(deps Dependencies) {
	if deps.Ephemeral == nil {
		return
	}
	if deps.Auth != nil {
		deps.Auth.SetEphemeralStore(deps.Ephemeral)
	}
	if deps.Messaging != nil {
		deps.Messaging.SetEphemeralStore(deps.Ephemeral)
	}
}
