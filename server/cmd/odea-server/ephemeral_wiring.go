package main

import (
	"agora/server/internal/app"
	"agora/server/internal/ports"
)

func wireEphemeralStores(ephemeral ports.EphemeralStore, authSvc *app.AuthService, messagingSvc *app.MessagingService, orchestrationSvc *app.OrchestrationService) {
	authSvc.SetEphemeralStore(ephemeral)
	messagingSvc.SetEphemeralStore(ephemeral)
	orchestrationSvc.SetEphemeralStore(ephemeral)
}
