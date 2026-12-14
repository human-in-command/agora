package httpapi

import (
	"net/http"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// handleUISetMachineLaunchesElsewhere says whether the agents of a machine may launch
// sessions on its owner's other machines. Only the owner decides, signed in to the
// interface.
func (rt *Router) handleUISetMachineLaunchesElsewhere(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	var body struct {
		LaunchesElsewhere *bool `json:"launches_elsewhere"`
	}
	if err := DecodeJSON(w, r, &body, defaultMaxJSONBytes); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if body.LaunchesElsewhere == nil {
		WriteError(w, r, rt.deps.Logger, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"launches_elsewhere is required.",
			"Provide 'launches_elsewhere': true or false.",
			apiv3.FieldProblem{Name: "launches_elsewhere", Problem: "required"},
		))
		return
	}
	if !rt.ensureUIService(w, r) {
		return
	}
	ctx := r.Context()
	m, err := rt.ownedMachineFromPath(r, actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if err := rt.deps.UI.SetMachineLaunchesElsewhere(ctx, actor.UserID, m.ID, *body.LaunchesElsewhere); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":                 m.ID,
		"machine":            m.Name,
		"launches_elsewhere": *body.LaunchesElsewhere,
	})
}
