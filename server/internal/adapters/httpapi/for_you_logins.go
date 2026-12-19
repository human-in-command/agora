package httpapi

import (
	"context"
	"time"
)

// forYouLoginJSON is an unseen sign-in from a new address. Fields follow the
// sorted JSON names, the order the former map encoder used.
type forYouLoginJSON struct {
	At      string  `json:"at"`
	Browser *string `json:"browser"`
	ID      int64   `json:"id"`
	IP      *string `json:"ip"`
	Method  *string `json:"method"`
	NewIP   bool    `json:"new_ip"`
	OK      bool    `json:"ok"`
	Origin  *string `json:"origin"`
}

// forYouFactorChangeJSON is an unseen change of sign-in method: a passkey added
// or removed.
type forYouFactorChangeJSON struct {
	Action  string  `json:"action"`
	At      string  `json:"at"`
	Browser *string `json:"browser"`
	ID      int64   `json:"id"`
	IP      *string `json:"ip"`
	Kind    string  `json:"kind"`
	Label   *string `json:"label"`
	Origin  *string `json:"origin"`
	Text    string  `json:"text"`
}

// forYouNewLogins lists the viewer's unseen sign-ins from a new address.
func (rt *Router) forYouNewLogins(ctx context.Context, userID int64) []forYouLoginJSON {
	out := make([]forYouLoginJSON, 0)
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT id, at, ok, COALESCE(ip, ''), COALESCE(origin, ''), COALESCE(browser, ''), new_ip, COALESCE(method, '')
		FROM ui_logins
		WHERE user_id = $1 AND ok = TRUE AND new_ip = TRUE AND seen_at IS NULL
		ORDER BY at DESC, id DESC
		LIMIT 20
	`, userID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var l forYouLoginJSON
		var at time.Time
		var ip, origin, browser, method string
		if err := rows.Scan(&l.ID, &at, &l.OK, &ip, &origin, &browser, &l.NewIP, &method); err != nil {
			continue
		}
		l.At = at.UTC().Format(time.RFC3339Nano)
		l.IP, l.Origin, l.Browser, l.Method = optionalString(ip), optionalString(origin), optionalString(browser), optionalString(method)
		out = append(out, l)
	}
	return out
}

// forYouFactorChanges lists the viewer's unseen passkey additions and removals.
func (rt *Router) forYouFactorChanges(ctx context.Context, userID int64) []forYouFactorChangeJSON {
	out := make([]forYouFactorChangeJSON, 0)
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT id, at, action, kind, COALESCE(label, ''), COALESCE(ip, ''), COALESCE(origin, ''), COALESCE(browser, '')
		FROM ui_factor_alerts
		WHERE user_id = $1 AND seen_at IS NULL
		ORDER BY at DESC, id DESC
		LIMIT 20
	`, userID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var f forYouFactorChangeJSON
		var at time.Time
		var label, ip, origin, browser string
		if err := rows.Scan(&f.ID, &at, &f.Action, &f.Kind, &label, &ip, &origin, &browser); err != nil {
			continue
		}
		f.At = at.UTC().Format(time.RFC3339Nano)
		f.Label, f.IP, f.Origin, f.Browser = optionalString(label), optionalString(ip), optionalString(origin), optionalString(browser)
		f.Text = factorChangeText(f.Action, label)
		out = append(out, f)
	}
	return out
}

// factorChangeText words a passkey change for the card.
func factorChangeText(action, label string) string {
	text := "Sign-in method changed"
	switch action {
	case "added", "ajout":
		text = "Passkey added"
	case "removed", "retrait":
		text = "Passkey removed"
	}
	if label != "" {
		text += " (" + label + ")"
	}
	return text
}
