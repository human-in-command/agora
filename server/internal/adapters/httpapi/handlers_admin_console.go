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

type adminConsoleOverviewJSON struct {
	System        adminConsoleSystemJSON         `json:"system"`
	Users         []adminConsoleUserJSON         `json:"users"`
	Organizations []adminConsoleOrganizationJSON `json:"organizations"`
	Machines      []adminConsoleMachineJSON      `json:"machines"`
	GeneratedAt   string                         `json:"generated_at"`
	TotalUsers    int                            `json:"total_users"`
	TotalMachines int                            `json:"total_machines"`
}

type adminConsoleSystemJSON struct {
	Version            string `json:"version"`
	Commit             string `json:"commit"`
	DBOK               bool   `json:"db_ok"`
	ActiveSessions     int64  `json:"active_sessions"`
	ActiveMachines     int64  `json:"active_machines"`
	PendingEnrollments int64  `json:"pending_enrollments"`
}

type adminConsoleUserJSON struct {
	ID            int64  `json:"id"`
	Login         string `json:"login"`
	DisplayName   string `json:"display_name"`
	PlatformAdmin bool   `json:"platform_admin"`
	State         string `json:"state"`
	MachineCount  int64  `json:"machine_count"`
	SessionCount  int64  `json:"session_count"`
	CreatedAt     string `json:"created_at"`
}

type adminConsoleOrganizationJSON struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	MemberCount int64  `json:"member_count"`
	TeamCount   int64  `json:"team_count"`
}

type adminConsoleMachineJSON struct {
	Name       string `json:"name"`
	OwnerLogin string `json:"owner_login"`
	OwnerName  string `json:"owner_name"`
	Online     bool   `json:"online"`
	Retired    bool   `json:"retired"`
	LastSeenAt any    `json:"last_seen_at"`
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

	system := adminConsoleSystemJSON{
		Version:            trimOrDefault(rt.deps.Version, "dev"),
		Commit:             trimOrDefault(rt.deps.Commit, "dev"),
		DBOK:               ov.System.DBOK,
		ActiveSessions:     ov.System.ActiveSessions,
		ActiveMachines:     ov.System.ActiveMachines,
		PendingEnrollments: ov.System.PendingEnrollments,
	}

	users := make([]adminConsoleUserJSON, 0, len(ov.Users))
	for _, u := range ov.Users {
		users = append(users, adminConsoleUserJSON{
			ID:            u.ID,
			Login:         u.Login,
			DisplayName:   u.DisplayName,
			PlatformAdmin: u.PlatformAdmin,
			State:         u.State,
			MachineCount:  u.MachineCount,
			SessionCount:  u.SessionCount,
			CreatedAt:     u.CreatedAt.UTC().Format(time.RFC3339Nano),
		})
	}

	organizations := make([]adminConsoleOrganizationJSON, 0, len(ov.Organizations))
	for _, org := range ov.Organizations {
		organizations = append(organizations, adminConsoleOrganizationJSON{
			ID:          org.ID,
			Name:        org.Name,
			MemberCount: org.MemberCount,
			TeamCount:   org.TeamCount,
		})
	}

	machines := make([]adminConsoleMachineJSON, 0, len(ov.Machines))
	for _, m := range ov.Machines {
		machines = append(machines, adminConsoleMachineJSON{
			Name:       m.Name,
			OwnerLogin: m.OwnerLogin,
			OwnerName:  m.OwnerName,
			Online:     m.Online,
			Retired:    m.Retired,
			LastSeenAt: formatTimePtr(m.LastSeenAt),
		})
	}

	WriteJSON(w, http.StatusOK, adminConsoleOverviewJSON{
		System:        system,
		Users:         users,
		Organizations: organizations,
		Machines:      machines,
		GeneratedAt:   now.Format(time.RFC3339Nano),
		TotalUsers:    len(users),
		TotalMachines: len(machines),
	})
}

func trimOrDefault(raw, fallback string) string {
	if v := strings.TrimSpace(raw); v != "" {
		return v
	}
	return fallback
}
