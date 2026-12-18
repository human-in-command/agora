package httpapi

import (
	"context"
)

type threadTeamMeta struct {
	ID          int64
	Name        string
	OrgID       int64
	OrgName     string
	ContextTags []string
}

func (rt *Router) lookupThreadTeams(ctx context.Context, teamIDs []int64) map[int64]threadTeamMeta {
	teams := make(map[int64]threadTeamMeta)
	if rt.deps.DB == nil || len(teamIDs) == 0 {
		return teams
	}
	rows, err := rt.deps.DB.Query(ctx, `
		SELECT t.id, t.name, t.organization_id, COALESCE(o.name, '')
		FROM teams t
		LEFT JOIN organizations o ON o.id = t.organization_id
		WHERE t.id = ANY($1::bigint[])
	`, teamIDs)
	if err != nil {
		return teams
	}
	defer rows.Close()
	for rows.Next() {
		var m threadTeamMeta
		if err := rows.Scan(&m.ID, &m.Name, &m.OrgID, &m.OrgName); err == nil {
			m.ContextTags = []string{}
			teams[m.ID] = m
		}
	}
	teamTags, tagErr := rt.loadTeamContextTagsByIDs(ctx, teamIDs)
	if tagErr != nil {
		if rt.deps.Logger != nil {
			rt.deps.Logger.ErrorContext(ctx, "load thread team tags failed", "error", tagErr, "team_count", len(teamIDs))
		}
		return teams
	}
	for id, m := range teams {
		m.ContextTags = nonNilContextTags(teamTags[id])
		teams[id] = m
	}
	return teams
}

// threadTeamResponse is the team of a team-scoped thread. When the team could
// not be loaded only its id and an empty tag list are known.
type threadTeamResponse struct {
	ContextTags  []string `json:"context_tags"`
	ID           int64    `json:"id"`
	Name         *string  `json:"name"`
	OrgID        *int64   `json:"org_id"`
	OrgName      *string  `json:"org_name"`
	Organization *string  `json:"organization"`
}

func threadTeamJSON(scope string, teamID *int64, teamsMap map[int64]threadTeamMeta) *threadTeamResponse {
	if scope != "team" || teamID == nil || *teamID <= 0 {
		return nil
	}
	id := *teamID
	meta, ok := teamsMap[id]
	if !ok {
		return &threadTeamResponse{ContextTags: []string{}, ID: id}
	}
	return &threadTeamResponse{
		ContextTags:  nonNilContextTags(meta.ContextTags),
		ID:           meta.ID,
		Name:         nullableStrPtr(meta.Name),
		OrgID:        ptrOf(meta.OrgID),
		OrgName:      nullableStrPtr(meta.OrgName),
		Organization: nullableStrPtr(meta.OrgName),
	}
}
