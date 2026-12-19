package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"odea/server/internal/domain"
)

func (rt *Router) handleUIPeople(w http.ResponseWriter, r *http.Request) {
	actor, err := rt.requireUIOperator(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	contextMode, err := rt.contextModeParam(r)
	if err != nil {
		WriteError(w, r, rt.deps.Logger, err)
		return
	}
	orgs := make([]uiPeopleOrgEntry, 0)
	var mePayload *uiPeopleMe
	if rt.deps.UI != nil {
		if profile, err := rt.deps.UI.GetMe(r.Context(), actor); err == nil {
			mePayload = &uiPeopleMe{
				Login:       profile.User.Login,
				DisplayName: profile.User.DisplayName,
				Email:       profile.User.Email,
			}
		}
	}
	if rt.deps.DB != nil {
		now := rt.deps.Clock.Now().UTC()
		var peopleErr error
		orgs, peopleErr = rt.loadPeopleOrganizations(r.Context(), actor.UserID, actor.CanAdmin(), now)
		if peopleErr != nil {
			WriteError(w, r, rt.deps.Logger, fmt.Errorf("load people organizations: %w", peopleErr))
			return
		}
		// The Work / Personal filter: teams follow their threads and availabilities.
		if contextMode != domain.SpaceKeyAll {
			filterPeopleByContext(orgs, rt.teamsVisibleUnder(r.Context(), actor.UserID, peopleTeamIDs(orgs), contextMode))
		}
	}
	WriteJSON(w, http.StatusOK, uiPeopleResponse{
		Me:            mePayload,
		PlatformAdmin: actor.CanAdmin(),
		Roles:         []string{"owner", "admin", "member", "guest"},
		Organizations: orgs,
	})
}

// peopleInvitationState names the lifecycle state of an invitation.
func peopleInvitationState(revokedAt, usedAt *time.Time, expiresAt, now time.Time) string {
	switch {
	case revokedAt != nil:
		return "revoked"
	case usedAt != nil:
		return "used"
	case !expiresAt.After(now):
		return "expired"
	default:
		return "pending"
	}
}

// loadPeopleOrganizations builds the People screen: the caller's organizations
// with members, teams, invitations (managers only) and removed accounts, then,
// for a platform admin, the other organizations reduced to their counts (a
// freshly created organization has no member yet, so it appears only here).
// peopleOrg is one organization the caller belongs to, as scanned.
type peopleOrg struct {
	id    int64
	name  string
	state string
	role  string
}

// loadMyPeopleOrgs scans the organizations the user belongs to.
func (rt *Router) loadMyPeopleOrgs(ctx context.Context, userID int64) ([]peopleOrg, error) {
	var mine []peopleOrg
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT o.id, o.name, o.state, mb.role
		FROM memberships mb
		JOIN organizations o ON o.id = mb.organization_id
		WHERE mb.user_id = $1
		ORDER BY o.name ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var o peopleOrg
		if err := rows.Scan(&o.id, &o.name, &o.state, &o.role); err != nil {
			rows.Close()
			return nil, err
		}
		mine = append(mine, o)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return mine, nil
}

// loadOrgMembers reads the members of one organization and returns the set of
// their logins alongside.
func (rt *Router) loadOrgMembers(ctx context.Context, orgID, userID int64) ([]uiPeopleMember, map[string]struct{}, error) {
	members := make([]uiPeopleMember, 0)
	logins := make(map[string]struct{})
	mRows, err := rt.deps.DB.Query(ctx, `
		SELECT u.id, u.login, u.display_name, u.email, u.state, m.role, m.created_at
		FROM memberships m
		JOIN users u ON u.id = m.user_id
		WHERE m.organization_id = $1
		ORDER BY u.login ASC
	`, orgID)
	if err != nil {
		return nil, nil, err
	}
	for mRows.Next() {
		var (
			uid                         int64
			login, dname, email, st, rl string
			joinedAt                    time.Time
		)
		if err := mRows.Scan(&uid, &login, &dname, &email, &st, &rl, &joinedAt); err != nil {
			mRows.Close()
			return nil, nil, err
		}
		logins[login] = struct{}{}
		members = append(members, uiPeopleMember{
			Login:       login,
			DisplayName: dname,
			Email:       email,
			State:       st,
			Role:        rl,
			Since:       joinedAt.UTC().Format(time.RFC3339Nano),
			IsMe:        uid == userID,
		})
	}
	mRows.Close()
	if err := mRows.Err(); err != nil {
		return nil, nil, err
	}
	return members, logins, nil
}

// loadOrgTeams reads the teams of one organization, then fills their context
// tags and their member logins.
func (rt *Router) loadOrgTeams(ctx context.Context, orgID int64) ([]uiPeopleTeam, error) {
	teams := make([]uiPeopleTeam, 0)
	teamIdx := make(map[int64]int)
	teamIDs := make([]int64, 0)
	tRows, err := rt.deps.DB.Query(ctx, `
		SELECT t.id, t.name, t.is_default, t.created_at,
		       (SELECT COUNT(*) FROM threads th WHERE th.team_id = t.id) AS thread_count
		FROM teams t
		WHERE t.organization_id = $1
		ORDER BY t.is_default DESC, t.name ASC
	`, orgID)
	if err != nil {
		return nil, err
	}
	for tRows.Next() {
		var (
			tid         int64
			tname       string
			isDef       bool
			createdAt   time.Time
			threadCount int64
		)
		if err := tRows.Scan(&tid, &tname, &isDef, &createdAt, &threadCount); err != nil {
			tRows.Close()
			return nil, err
		}
		teamIdx[tid] = len(teams)
		teamIDs = append(teamIDs, tid)
		teams = append(teams, newUIPeopleTeam(tid, tname, isDef, createdAt, threadCount))
	}
	tRows.Close()
	if err := tRows.Err(); err != nil {
		return nil, err
	}
	teamTags, err := rt.loadTeamContextTagsByIDs(ctx, teamIDs)
	if err != nil {
		return nil, err
	}
	for tid, idx := range teamIdx {
		teams[idx].ContextTags = nonNilContextTags(teamTags[tid])
	}
	if err := rt.fillTeamMembers(ctx, orgID, teams, teamIdx); err != nil {
		return nil, err
	}
	return teams, nil
}

// newUIPeopleTeam builds one uiPeopleTeam row from the columns scanned out of teams.
func newUIPeopleTeam(tid int64, tname string, isDef bool, createdAt time.Time, threadCount int64) uiPeopleTeam {
	return uiPeopleTeam{
		ID:          tid,
		Name:        tname,
		IsDefault:   isDef,
		ThreadCount: threadCount,
		ContextTags: []string{},
		Members:     make([]string, 0),
		CreatedAt:   createdAt.UTC().Format(time.RFC3339Nano),
	}
}

// fillTeamMembers appends each team's member logins to its "members" list.
func (rt *Router) fillTeamMembers(ctx context.Context, orgID int64, teams []uiPeopleTeam, teamIdx map[int64]int) error {
	tmRows, err := rt.deps.DB.Query(ctx, `
		SELECT tm.team_id, u.login
		FROM team_members tm
		JOIN users u ON u.id = tm.user_id
		JOIN teams t ON t.id = tm.team_id
		WHERE t.organization_id = $1
		ORDER BY u.login ASC
	`, orgID)
	if err != nil {
		return err
	}
	for tmRows.Next() {
		var tid int64
		var lg string
		if err := tmRows.Scan(&tid, &lg); err != nil {
			tmRows.Close()
			return err
		}
		if i, ok := teamIdx[tid]; ok {
			teams[i].Members = append(teams[i].Members, lg)
		}
	}
	tmRows.Close()
	return tmRows.Err()
}

// loadOrgInvitations reads the invitations of one organization (managers only)
// and the former members that arrived through them.
func (rt *Router) loadOrgInvitations(ctx context.Context, orgID int64, logins map[string]struct{}, now time.Time) ([]uiPeopleInvitation, []uiPeopleFormer, []uiPeopleFormer, error) {
	invitations := make([]uiPeopleInvitation, 0)
	former := make([]uiPeopleFormer, 0)
	suspended := make([]uiPeopleFormer, 0)
	iRows, err := rt.deps.DB.Query(ctx, `
		SELECT i.id, i.team_id, t.name, i.role, i.label, i.email, i.created_at, i.expires_at,
		       i.used_at, i.revoked_at, cu.login, uu.login
		FROM invitations i
		JOIN users cu ON cu.id = i.created_by_user_id
		LEFT JOIN users uu ON uu.id = i.used_by_user_id
		LEFT JOIN teams t ON t.id = i.team_id
		WHERE i.organization_id = $1
		ORDER BY i.created_at DESC, i.id DESC
	`, orgID)
	if err != nil {
		return nil, nil, nil, err
	}
	for iRows.Next() {
		var (
			iid                  int64
			tid                  *int64
			teamName             *string
			role                 string
			label, email         *string
			createdAt, expiresAt time.Time
			usedAt, revokedAt    *time.Time
			createdBy, usedBy    string
			usedByPtr            *string
		)
		if err := iRows.Scan(&iid, &tid, &teamName, &role, &label, &email, &createdAt, &expiresAt,
			&usedAt, &revokedAt, &createdBy, &usedByPtr); err != nil {
			iRows.Close()
			return nil, nil, nil, err
		}
		if usedByPtr != nil {
			usedBy = *usedByPtr
		}
		// Anonymize whoever is no longer a member: the platform admin who
		// invited a first owner does not appear by login.
		var createdByOut, usedByOut *string
		if _, ok := logins[createdBy]; ok {
			cb := createdBy
			createdByOut = &cb
		}
		if _, ok := logins[usedBy]; ok && usedBy != "" {
			ub := usedBy
			usedByOut = &ub
		}
		invitations = append(invitations, uiPeopleInvitation{
			ID:        iid,
			TeamID:    tid,
			Team:      derefStrPtr(teamName),
			Role:      role,
			Label:     derefStrPtr(label),
			Email:     derefStrPtr(email),
			CreatedAt: createdAt.UTC().Format(time.RFC3339Nano),
			ExpiresAt: expiresAt.UTC().Format(time.RFC3339Nano),
			UsedAt:    timePtrStr(usedAt),
			RevokedAt: timePtrStr(revokedAt),
			State:     peopleInvitationState(revokedAt, usedAt, expiresAt, now),
			CreatedBy: createdByOut,
			UsedBy:    usedByOut,
		})
	}
	iRows.Close()
	if err := iRows.Err(); err != nil {
		return nil, nil, nil, err
	}

	// Accounts that arrived through an invitation of this organization
	// and are no longer members. "elsewhere": another organization still
	// counts them, so this one cannot act on the account.
	fRows, err := rt.deps.DB.Query(ctx, `
		SELECT u.login, u.display_name, u.email, u.state,
		       (SELECT COUNT(*) FROM memberships WHERE user_id = u.id) AS elsewhere
		FROM users u
		WHERE u.platform_admin = FALSE
		  AND u.id IN (SELECT used_by_user_id FROM invitations
		               WHERE organization_id = $1 AND used_by_user_id IS NOT NULL)
		  AND u.id NOT IN (SELECT user_id FROM memberships WHERE organization_id = $1)
		ORDER BY u.login ASC
	`, orgID)
	if err != nil {
		return nil, nil, nil, err
	}
	for fRows.Next() {
		var login, dname, email, st string
		var others int64
		if err := fRows.Scan(&login, &dname, &email, &st, &others); err != nil {
			fRows.Close()
			return nil, nil, nil, err
		}
		item := uiPeopleFormer{
			Login:       login,
			DisplayName: dname,
			Email:       email,
			State:       st,
			Elsewhere:   others > 0,
		}
		former = append(former, item)
		if st == "suspended" {
			suspended = append(suspended, item)
		}
	}
	fRows.Close()
	if err := fRows.Err(); err != nil {
		return nil, nil, nil, err
	}
	return invitations, former, suspended, nil
}

// loadOtherOrgs lists every organization for the platform admin, skipping the
// caller's own (already listed).
func (rt *Router) loadOtherOrgs(ctx context.Context, seen map[int64]struct{}) ([]uiPeopleOrgEntry, error) {
	oRows, err := rt.deps.DB.Query(ctx, `
		SELECT o.id, o.name, o.state,
		       (SELECT COUNT(*) FROM memberships mb WHERE mb.organization_id = o.id),
		       (SELECT COUNT(*) FROM teams t WHERE t.organization_id = o.id)
		FROM organizations o
		ORDER BY o.name ASC
	`)
	if err != nil {
		return nil, err
	}
	orgs := make([]uiPeopleOrgEntry, 0)
	for oRows.Next() {
		var (
			id                     int64
			name, state            string
			memberCount, teamCount int64
		)
		if err := oRows.Scan(&id, &name, &state, &memberCount, &teamCount); err != nil {
			oRows.Close()
			return nil, err
		}
		if _, ok := seen[id]; ok {
			continue
		}
		orgs = append(orgs, uiPeopleOrgAdmin{
			ID:          id,
			Name:        name,
			State:       state,
			MyRole:      nil,
			CanManage:   false,
			MemberCount: memberCount,
			TeamCount:   teamCount,
		})
	}
	oRows.Close()
	if err := oRows.Err(); err != nil {
		return nil, err
	}
	return orgs, nil
}

// ownOrgEntry builds the response object of one organization the caller belongs to.
func ownOrgEntry(o peopleOrg, manager bool, members []uiPeopleMember, teams []uiPeopleTeam, invitations []uiPeopleInvitation, former, suspended []uiPeopleFormer) uiPeopleOrg {
	return uiPeopleOrg{
		ID:          o.id,
		Name:        o.name,
		State:       o.state,
		MyRole:      o.role,
		CanManage:   manager,
		Members:     members,
		Teams:       teams,
		Invitations: invitations,
		Former:      former,
		Suspended:   suspended,
	}
}

// loadPeopleOrganizations builds the People screen: the caller's organizations
// with their members, teams and invitations, plus every organization for the
// platform admin.
func (rt *Router) loadPeopleOrganizations(ctx context.Context, userID int64, platformAdmin bool, now time.Time) ([]uiPeopleOrgEntry, error) {
	mine, err := rt.loadMyPeopleOrgs(ctx, userID)
	if err != nil {
		return nil, err
	}
	orgs := make([]uiPeopleOrgEntry, 0, len(mine))
	seen := make(map[int64]struct{}, len(mine))
	for _, o := range mine {
		seen[o.id] = struct{}{}
		manager := o.role == "owner" || o.role == "admin"

		members, logins, err := rt.loadOrgMembers(ctx, o.id, userID)
		if err != nil {
			return nil, err
		}
		teams, err := rt.loadOrgTeams(ctx, o.id)
		if err != nil {
			return nil, err
		}
		invitations := make([]uiPeopleInvitation, 0)
		former := make([]uiPeopleFormer, 0)
		suspended := make([]uiPeopleFormer, 0)
		if manager {
			invitations, former, suspended, err = rt.loadOrgInvitations(ctx, o.id, logins, now)
			if err != nil {
				return nil, err
			}
		}
		orgs = append(orgs, ownOrgEntry(o, manager, members, teams, invitations, former, suspended))
	}

	if platformAdmin {
		others, err := rt.loadOtherOrgs(ctx, seen)
		if err != nil {
			return nil, err
		}
		orgs = append(orgs, others...)
	}
	return orgs, nil
}

// timePtrStr formats a nullable timestamp: nil stays nil (JSON null).
func timePtrStr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.UTC().Format(time.RFC3339Nano)
	return &s
}
