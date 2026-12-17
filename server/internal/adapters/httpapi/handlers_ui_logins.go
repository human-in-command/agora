package httpapi

import (
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

func (rt *Router) handleUILogins(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	limit := queryInt(r, "limit", 100)
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	items := make([]map[string]any, 0)
	if rt.deps.DB != nil {
		var rows pgx.Rows
		if actor.CanAdmin() {
			rows, err = rt.deps.DB.Query(r.Context(), `
				SELECT l.id, l.at, l.ok, COALESCE(u.login, ''), COALESCE(u.display_name, ''), l.ip, l.origin, l.browser, l.new_ip, l.method, l.seen_at
				FROM ui_logins l
				LEFT JOIN users u ON u.id = l.user_id
				ORDER BY l.at DESC, l.id DESC
				LIMIT $1
			`, limit)
		} else {
			rows, err = rt.deps.DB.Query(r.Context(), `
				SELECT l.id, l.at, l.ok, COALESCE(u.login, ''), COALESCE(u.display_name, ''), l.ip, l.origin, l.browser, l.new_ip, l.method, l.seen_at
				FROM ui_logins l
				LEFT JOIN users u ON u.id = l.user_id
				WHERE l.user_id = $1
				ORDER BY l.at DESC, l.id DESC
				LIMIT $2
			`, actor.UserID, limit)
		}
		if err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("list ui logins: %w", err))
			return
		}
		defer rows.Close()
		for rows.Next() {
			var (
				id                                              int64
				at                                              time.Time
				ok, newIP                                       bool
				login, displayName, ip, origin, browser, method string
				seenAt                                          *time.Time
			)
			if err := rows.Scan(&id, &at, &ok, &login, &displayName, &ip, &origin, &browser, &newIP, &method, &seenAt); err != nil {
				WriteError(w, r, rt.deps.Logger, fmt.Errorf("scan ui login: %w", err))
				return
			}
			items = append(items, map[string]any{
				"id":           id,
				"at":           at.UTC().Format(time.RFC3339Nano),
				"ok":           ok,
				"login":        emptyToNil(login),
				"display_name": emptyToNil(displayName),
				"ip":           ip,
				"origin":       origin,
				"browser":      browser,
				"new_ip":       newIP,
				"method":       method,
				"seen_at":      formatTimePtr(seenAt),
			})
		}
		if err := rows.Err(); err != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate ui logins: %w", err))
			return
		}
	}
	WriteJSON(w, http.StatusOK, map[string]any{
		"items": items,
		"all":   actor.CanAdmin(),
	})
}

func (rt *Router) handleUILoginSeen(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	loginID, err := parsePositiveID(r.PathValue("login_id"), "login_id")
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	if rt.deps.DB == nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("database not configured"))
		return
	}
	tag, err := rt.deps.DB.Exec(r.Context(), `
		UPDATE ui_logins SET seen_at = $1
		WHERE id = $2 AND user_id = $3
	`, rt.deps.Clock.Now().UTC(), loginID, actor.UserID)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("mark login seen %d: %w", loginID, err))
		return
	}
	if tag.RowsAffected() == 0 {
		WriteError(w, r, rt.deps.Logger, domain.NotFound(apiv3.CodeNotFound, "Login record not found.", "Verify the login ID."))
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "id": loginID})
}
