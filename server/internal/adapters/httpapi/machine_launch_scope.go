package httpapi

import (
	"fmt"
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
	if err := rt.requireDB(); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	ctx := r.Context()
	m, err := rt.ownedMachineFromPath(r, actor)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	tx, err := rt.deps.DB.Begin(ctx)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("begin launch scope of machine %d: %w", m.ID, err))
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `
		UPDATE machines SET launches_elsewhere = $1
		WHERE id = $2 AND kind = 'machine' AND NOT is_operator AND NOT is_interface AND retired_at IS NULL
	`, *body.LaunchesElsewhere, m.ID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("set launch scope of machine %d: %w", m.ID, err))
		return
	}
	if tag.RowsAffected() == 0 {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Machine not found.", "Choose one of your active machines."))
		return
	}
	uid := actor.UserID
	if err := rt.writeAuditLog(ctx, tx, rt.deps.Clock.Now().UTC(), &uid, "machine.launches_elsewhere", "machine", &m.ID, map[string]any{
		"launches_elsewhere": *body.LaunchesElsewhere,
	}); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("audit launch scope of machine %d: %w", m.ID, err))
		return
	}
	if err := tx.Commit(ctx); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("commit launch scope of machine %d: %w", m.ID, err))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"id":                 m.ID,
		"machine":            m.Name,
		"launches_elsewhere": *body.LaunchesElsewhere,
	})
}
