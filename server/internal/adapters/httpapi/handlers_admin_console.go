package httpapi

import (
	"net/http"
	"strings"
	"time"

	"agora/server/internal/app"
	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// The cloisonned /admin platform console: one read-only overview endpoint that
// answers everything the console needs. It is strictly sealed on the platform
// administrator (any other authenticated user receives 403 not_platform_admin),
// and it deliberately carries fleet metadata only: no thread subjects, no
// message bodies, no credentials of other accounts ever leave the server here.

// adminMachinePulseWindow matches the connector alive window used across the
// admin machine endpoints: a machine is online when one of its sessions was
// seen listening within it.
const adminMachinePulseWindow = 90 * time.Second

// requireAdminConsoleOperator resolves the caller as a UI operator, then
// requires the platform administrator flag, like the other /api/v3/admin desks
// (handlers_admin_telemetry.go keeps its own identical guard under
// requirePlatformAdmin).
func (rt *Router) requireAdminConsoleOperator(r *http.Request) (domain.Actor, error) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		return domain.Actor{}, err
	}
	if !actor.CanAdmin() {
		return domain.Actor{}, domain.Forbidden(
			apiv3.CodeNotPlatformAdmin,
			"The administration console is restricted to the platform administrator.",
			"Authenticate as the platform administrator and retry.",
		)
	}
	return actor, nil
}

func (rt *Router) handleAdminConsoleOverview(w http.ResponseWriter, r *http.Request) {
	if _, err := rt.requireAdminConsoleOperator(r); err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	now := rt.deps.Clock.Now().UTC()
	pulseCutoff := now.Add(-adminMachinePulseWindow)

	var ov app.AdminConsoleOverview
	if rt.deps.Auth != nil {
		ov = rt.deps.Auth.GetAdminConsoleOverview(r.Context(), now, pulseCutoff)
	}

	system := map[string]any{
		"version":             trimOrDefault(rt.deps.Version, "dev"),
		"commit":              trimOrDefault(rt.deps.Commit, "dev"),
		"db_ok":               ov.System.DBOK,
		"active_sessions":     ov.System.ActiveSessions,
		"active_machines":     ov.System.ActiveMachines,
		"pending_enrollments": ov.System.PendingEnrollments,
	}

	users := make([]map[string]any, 0, len(ov.Users))
	for _, u := range ov.Users {
		users = append(users, map[string]any{
			"id":             u.ID,
			"login":          u.Login,
			"display_name":   u.DisplayName,
			"platform_admin": u.PlatformAdmin,
			"state":          u.State,
			"machine_count":  u.MachineCount,
			"session_count":  u.SessionCount,
			"created_at":     u.CreatedAt.UTC().Format(time.RFC3339Nano),
		})
	}

	organizations := make([]map[string]any, 0, len(ov.Organizations))
	for _, org := range ov.Organizations {
		organizations = append(organizations, map[string]any{
			"id":           org.ID,
			"name":         org.Name,
			"member_count": org.MemberCount,
			"team_count":   org.TeamCount,
		})
	}

	machines := make([]map[string]any, 0, len(ov.Machines))
	for _, m := range ov.Machines {
		machines = append(machines, map[string]any{
			"name":         m.Name,
			"owner_login":  m.OwnerLogin,
			"owner_name":   m.OwnerName,
			"online":       m.Online,
			"retired":      m.Retired,
			"last_seen_at": formatTimePtr(m.LastSeenAt),
		})
	}

	WriteJSON(w, http.StatusOK, map[string]any{
		"system":         system,
		"users":          users,
		"organizations":  organizations,
		"machines":       machines,
		"generated_at":   now.Format(time.RFC3339Nano),
		"total_users":    len(users),
		"total_machines": len(machines),
	})
}

func trimOrDefault(raw, fallback string) string {
	if v := strings.TrimSpace(raw); v != "" {
		return v
	}
	return fallback
}
