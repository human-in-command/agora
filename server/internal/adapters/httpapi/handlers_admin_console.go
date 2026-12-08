package httpapi

import (
	"net/http"
	"strings"
	"time"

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
// requires the platform administrator flag. Operator machines (the
// administration token) stay valid platform principals, exactly like the other
// /api/v3/admin desks (handlers_admin_telemetry.go keeps its own identical
// guard under requirePlatformAdmin).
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

	system := rt.buildAdminSystemOverview(r, now)
	users := rt.buildAdminUserRows(r)
	organizations := rt.buildAdminOrganizationRows(r)
	machines := rt.buildAdminMachineRows(r, pulseCutoff)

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

// buildAdminSystemOverview reports the build identity and the live platform
// counters. Without a database the shape stays intact with zero counters, so
// the console renders a coherent (degraded) screen instead of an error.
func (rt *Router) buildAdminSystemOverview(r *http.Request, now time.Time) map[string]any {
	version := trimOrDefault(rt.deps.Version, "dev")
	commit := trimOrDefault(rt.deps.Commit, "dev")
	dbOK := false
	var activeSessions, activeMachines, pendingEnrollments int64
	if rt.deps.DB != nil {
		if err := rt.deps.DB.Ping(r.Context()); err == nil {
			dbOK = true
		}
		_ = rt.deps.DB.QueryRow(r.Context(),
			`SELECT COUNT(*) FROM sessions WHERE ended_at IS NULL`).Scan(&activeSessions)
		_ = rt.deps.DB.QueryRow(r.Context(),
			`SELECT COUNT(*) FROM machines WHERE retired_at IS NULL`).Scan(&activeMachines)
		_ = rt.deps.DB.QueryRow(r.Context(), `
			SELECT COUNT(*) FROM enrollments
			WHERE state = 'pending' AND expires_at > $1`, now).Scan(&pendingEnrollments)
	}
	return map[string]any{
		"version":             version,
		"commit":              commit,
		"db_ok":               dbOK,
		"active_sessions":     activeSessions,
		"active_machines":     activeMachines,
		"pending_enrollments": pendingEnrollments,
	}
}

// buildAdminUserRows lists every account with its fleet counters. The columns
// are strictly administrative: no email, no thread, no message, no credential.
func (rt *Router) buildAdminUserRows(r *http.Request) []map[string]any {
	users := make([]map[string]any, 0)
	if rt.deps.DB == nil {
		return users
	}
	rows, err := rt.deps.DB.Query(r.Context(), `
		SELECT u.id, u.login, u.display_name, u.platform_admin, u.state, u.created_at,
		       COUNT(DISTINCT m.id) FILTER (
		           WHERE m.retired_at IS NULL
		       ) AS machine_count,
		       COUNT(s.id) FILTER (
		           WHERE s.ended_at IS NULL
		       ) AS session_count
		FROM users u
		LEFT JOIN machines m ON m.owner_user_id = u.id
		LEFT JOIN agents a ON a.machine_id = m.id
		LEFT JOIN sessions s ON s.agent_id = a.id
		GROUP BY u.id
		ORDER BY u.created_at ASC, u.id ASC
		LIMIT 500
	`)
	if err != nil {
		return users
	}
	defer rows.Close()
	for rows.Next() {
		var (
			id, machineCount, sessionCount int64
			login, displayName, state      string
			platformAdmin                  bool
			createdAt                      time.Time
		)
		if err := rows.Scan(&id, &login, &displayName, &platformAdmin, &state, &createdAt,
			&machineCount, &sessionCount); err != nil {
			return users
		}
		users = append(users, map[string]any{
			"id":             id,
			"login":          login,
			"display_name":   displayName,
			"platform_admin": platformAdmin,
			"state":          state,
			"machine_count":  machineCount,
			"session_count":  sessionCount,
			"created_at":     createdAt.UTC().Format(time.RFC3339Nano),
		})
	}
	_ = rows.Err()
	return users
}

// buildAdminOrganizationRows lists organizations with their member and team
// counts.
func (rt *Router) buildAdminOrganizationRows(r *http.Request) []map[string]any {
	organizations := make([]map[string]any, 0)
	if rt.deps.DB == nil {
		return organizations
	}
	rows, err := rt.deps.DB.Query(r.Context(), `
		SELECT o.id, o.name,
		       (SELECT COUNT(*) FROM memberships ms WHERE ms.organization_id = o.id) AS member_count,
		       (SELECT COUNT(*) FROM teams t WHERE t.organization_id = o.id) AS team_count
		FROM organizations o
		ORDER BY o.created_at ASC, o.id ASC
		LIMIT 200
	`)
	if err != nil {
		return organizations
	}
	defer rows.Close()
	for rows.Next() {
		var id, memberCount, teamCount int64
		var name string
		if err := rows.Scan(&id, &name, &memberCount, &teamCount); err != nil {
			return organizations
		}
		organizations = append(organizations, map[string]any{
			"id":           id,
			"name":         name,
			"member_count": memberCount,
			"team_count":   teamCount,
		})
	}
	_ = rows.Err()
	return organizations
}

// buildAdminMachineRows summarizes the enrolled fleet: each machine with its
// owner login, online state (a listening session inside the pulse window),
// retired state and last session sighting. No token hashes, no identities.
func (rt *Router) buildAdminMachineRows(r *http.Request, pulseCutoff time.Time) []map[string]any {
	machines := make([]map[string]any, 0)
	if rt.deps.DB == nil {
		return machines
	}
	rows, err := rt.deps.DB.Query(r.Context(), `
		SELECT m.name, COALESCE(u.login, ''), COALESCE(u.display_name, ''),
		       m.retired_at IS NOT NULL AS retired,
		       EXISTS (
		           SELECT 1
		           FROM sessions s
		           JOIN agents a ON a.id = s.agent_id
		           WHERE a.machine_id = m.id
		             AND s.ended_at IS NULL
		             AND s.last_seen_at >= $1
		       ) AS online,
		       (SELECT MAX(s.last_seen_at)
		        FROM sessions s
		        JOIN agents a ON a.id = s.agent_id
		        WHERE a.machine_id = m.id) AS last_seen_at,
		       m.is_operator
		FROM machines m
		JOIN users u ON u.id = m.owner_user_id
		ORDER BY m.retired_at IS NOT NULL ASC, u.login ASC, m.name ASC
		LIMIT 500
	`, pulseCutoff)
	if err != nil {
		return machines
	}
	defer rows.Close()
	for rows.Next() {
		var name, ownerLogin, ownerDisplayName string
		var retired, online, isOperator bool
		var lastSeen *time.Time
		if err := rows.Scan(&name, &ownerLogin, &ownerDisplayName, &retired, &online,
			&lastSeen, &isOperator); err != nil {
			return machines
		}
		machines = append(machines, map[string]any{
			"name":         name,
			"owner_login":  ownerLogin,
			"owner_name":   ownerDisplayName,
			"online":       online,
			"retired":      retired,
			"last_seen_at": formatTimePtr(lastSeen),
			"is_operator":  isOperator,
		})
	}
	_ = rows.Err()
	return machines
}

func trimOrDefault(raw, fallback string) string {
	if v := strings.TrimSpace(raw); v != "" {
		return v
	}
	return fallback
}
