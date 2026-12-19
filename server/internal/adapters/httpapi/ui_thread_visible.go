package httpapi

import (
	"context"
	"fmt"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

type uiThreadMeta struct {
	ID             int64
	Subject        string
	Goal           *string
	State          string
	Scope          string
	OwnerUserID    *int64
	TeamID         *int64
	TeamVisibility string
	Access         string
	CreatedBy      int64
}

func (rt *Router) loadVisibleThread(ctx context.Context, userID, threadID int64) (uiThreadMeta, error) {
	if err := rt.requireDB(); err != nil {
		return uiThreadMeta{}, err
	}
	var m uiThreadMeta
	err := rt.deps.DB.QueryRow(ctx, `
		SELECT t.id, t.subject, t.goal, t.state, t.scope, t.owner_user_id,
		       t.team_id, t.team_visibility, t.access, t.created_by
		FROM threads t
		WHERE t.id = $1
		  AND `+userSeesThreadSQL("t", "$2")+`
	`, threadID, userID).Scan(
		&m.ID, &m.Subject, &m.Goal, &m.State, &m.Scope,
		&m.OwnerUserID, &m.TeamID, &m.TeamVisibility, &m.Access, &m.CreatedBy,
	)
	if err != nil {
		if isNoRows(err) {
			return uiThreadMeta{}, domain.NotFound(apiv3.CodeNotFound, "Thread was not found.", "Verify the thread ID.")
		}
		return uiThreadMeta{}, fmt.Errorf("load thread %d: %w", threadID, err)
	}
	return m, nil
}
