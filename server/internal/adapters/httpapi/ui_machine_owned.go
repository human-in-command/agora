package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

// ownedMachineFromPath reads the {id} of the route and returns that machine.
func (rt *Router) ownedMachineFromPath(r *http.Request, actor domain.Actor) (domain.Machine, error) {
	id, err := parsePositiveID(r.PathValue("id"), "id")
	if err != nil {
		return domain.Machine{}, err
	}
	return rt.ownedMachine(r.Context(), actor, id)
}

// ownedMachine returns the machine of this id when the actor owns it.
func (rt *Router) ownedMachine(ctx context.Context, actor domain.Actor, id int64) (domain.Machine, error) {
	var m domain.Machine
	err := rt.deps.DB.QueryRow(ctx, `
		SELECT id, owner_user_id, name, is_operator, retired_at
		FROM machines
		WHERE id = $1 AND owner_user_id = $2
	`, id, actor.UserID).Scan(&m.ID, &m.OwnerUserID, &m.Name, &m.IsOperator, &m.RetiredAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Machine{}, domain.NotFound(apiv3.CodeNotFound, "Machine not found.", "Choose one of your own machines.")
	}
	if err != nil {
		return domain.Machine{}, fmt.Errorf("lookup machine %d: %w", id, err)
	}
	return m, nil
}

// wakeOwnerDeliveries makes the owner's machines read their deliveries again, so that
// messages held for a suspended subscription go out as soon as it is resumed.
func (rt *Router) wakeOwnerDeliveries(ctx context.Context, ownerUserID int64) {
	if rt.deps.EventBus == nil {
		return
	}
	rows, err := rt.deps.DB.Query(ctx, `SELECT id FROM machines WHERE owner_user_id = $1 AND retired_at IS NULL`, ownerUserID)
	if err != nil {
		return
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return
	}
	for _, id := range ids {
		ch := fmt.Sprintf("machine_%d", id)
		_ = rt.deps.EventBus.Publish(ctx, ch, ports.Event{
			Channel:    ch,
			Type:       "delivery.resumed",
			Payload:    json.RawMessage(`{}`),
			OccurredAt: rt.deps.Clock.Now().UTC(),
		})
	}
}
