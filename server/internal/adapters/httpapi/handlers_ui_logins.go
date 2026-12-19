package httpapi

import (
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"odea/server/internal/domain"
	"odea/shared/apiv3"
)

// uiLoginItem is one sign-in record in GET /api/v3/ui/logins. display_name,
// login and seen_at are null when unset.
type uiLoginItem struct {
	At          string  `json:"at"`
	Browser     string  `json:"browser"`
	DisplayName *string `json:"display_name"`
	ID          int64   `json:"id"`
	IP          string  `json:"ip"`
	Login       *string `json:"login"`
	Method      string  `json:"method"`
	NewIP       bool    `json:"new_ip"`
	OK          bool    `json:"ok"`
	Origin      string  `json:"origin"`
	SeenAt      *string `json:"seen_at"`
}

// uiLoginsResponse is GET /api/v3/ui/logins. items is always [] (never null).
type uiLoginsResponse struct {
	All   bool          `json:"all"`
	Items []uiLoginItem `json:"items"`
}

// uiLoginSeenResponse is POST /api/v3/ui/logins/{login_id}/seen. All fields are
// always present.
type uiLoginSeenResponse struct {
	ID int64 `json:"id"`
	OK bool  `json:"ok"`
}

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
	items := make([]uiLoginItem, 0)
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
		items = append(items, uiLoginItem{
			ID:          id,
			At:          at.UTC().Format(time.RFC3339Nano),
			OK:          ok,
			Login:       textOrNil(login),
			DisplayName: textOrNil(displayName),
			IP:          ip,
			Origin:      origin,
			Browser:     browser,
			NewIP:       newIP,
			Method:      method,
			SeenAt:      timeTextOrNil(seenAt),
		})
	}
	if err := rows.Err(); err != nil {
		WriteError(w, r, rt.deps.Logger, fmt.Errorf("iterate ui logins: %w", err))
		return
	}
	WriteJSON(w, http.StatusOK, uiLoginsResponse{
		Items: items,
		All:   actor.CanAdmin(),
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
	WriteJSON(w, http.StatusOK, uiLoginSeenResponse{OK: true, ID: loginID})
}
