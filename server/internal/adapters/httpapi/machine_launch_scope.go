package httpapi

import (
	"net/http"

	"odea/server/internal/domain"
	"odea/shared/apiv3"
)

// machineLaunchesElsewhereResponse is the updated launches_elsewhere flag of a machine.
type machineLaunchesElsewhereResponse struct {
	ID                int64  `json:"id"`
	LaunchesElsewhere bool   `json:"launches_elsewhere"`
	Machine           string `json:"machine"`
}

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
	WriteJSON(w, http.StatusOK, machineLaunchesElsewhereResponse{
		ID:                m.ID,
		LaunchesElsewhere: *body.LaunchesElsewhere,
		Machine:           m.Name,
	})
}
