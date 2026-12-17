package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// adminEnrollmentsWindow parses the state filter (default "pending") and the
// limit (default 50, clamped to [1, 200]) of the enrollments list.
func adminEnrollmentsWindow(r *http.Request) (stateFilter string, limit int) {
	stateFilter = strings.TrimSpace(r.URL.Query().Get("state"))
	if stateFilter == "" {
		stateFilter = "pending"
	}
	limit = queryInt(r, "limit", 50)
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	return stateFilter, limit
}

// loadAdminEnrollments reads the enrollments from the database, or from the
// UI aggregate when no database is configured. Query and scan errors are
// ignored on purpose (as before): the list just stays shorter.
func (rt *Router) loadAdminEnrollments(ctx context.Context, actor domain.Actor, stateFilter string, limit int, now time.Time) []enrollmentJSON {
	items := make([]enrollmentJSON, 0)
	if rt.deps.DB != nil {
		rows, err := rt.deps.DB.Query(ctx, `
			SELECT id, owner_user_id, user_code, machine_name, COALESCE(account, ''),
			       kind, state, requested_at, expires_at, COALESCE(requested_ip, ''),
			       polls_count, decided_at, COALESCE(decided_by, ''), COALESCE(decision_note, '')
			FROM enrollments
			WHERE ($1 = 'all' OR state = $1) AND expires_at > $3
			ORDER BY requested_at DESC, id DESC
			LIMIT $2
		`, stateFilter, limit, now)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var e domain.Enrollment
				if rows.Scan(
					&e.ID, &e.OwnerUserID, &e.UserCode, &e.MachineName, &e.Account,
					&e.Kind, &e.State, &e.RequestedAt, &e.ExpiresAt, &e.RequestedIP,
					&e.PollsCount, &e.DecidedAt, &e.DecidedBy, &e.DecisionNote,
				) == nil {
					items = append(items, enrollmentToJSON(e, now))
				}
			}
		}
		return items
	}
	if rt.deps.UI != nil {
		if data, err := rt.deps.UI.GetForYou(ctx, actor); err == nil {
			for _, e := range data.PendingEnrollments {
				if e.ExpiresAt.After(now) && (stateFilter == "all" || e.State == stateFilter) {
					items = append(items, enrollmentToJSON(e, now))
				}
			}
		}
	}
	return items
}

func (rt *Router) handleAdminListEnrollments(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if !actor.CanAdmin() {
		WriteError(w, r, rt.deps.Logger, domain.Forbidden(
			apiv3.CodeNotPlatformAdmin,
			"Enrollment administration is restricted to the platform administrator.",
			"Authenticate as a platform administrator and retry.",
		))
		return
	}
	now := rt.deps.Clock.Now().UTC()
	stateFilter, limit := adminEnrollmentsWindow(r)
	items := rt.loadAdminEnrollments(r.Context(), actor, stateFilter, limit, now)
	WriteJSON(w, http.StatusOK, uiEnrollmentsResponse{
		Items:      items,
		Total:      len(items),
		HasMore:    false,
		NextCursor: nil,
	})
}
