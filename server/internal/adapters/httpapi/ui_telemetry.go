package httpapi

import (
	"net/http"

	"agora/server/internal/domain"
)

func (rt *Router) handleUIGetTelemetry(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !actor.PlatformAdmin {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			"not_platform_admin",
			"Reading server telemetry is restricted to the platform administrator.",
			"Sign in as a platform administrator.",
		))
		return
	}
	WriteJSON(w, http.StatusOK, rt.telemetry.Snapshot(rt.deps.Clock.Now().UTC()))
}
