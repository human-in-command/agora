package app

import (
	"agora/server/internal/domain"
	"context"
	"strings"
	"time"
)

// loadSummaryState runs the owner-scoped reads of the summary in one pass.
func (s *ProjectsService) loadSummaryState(ctx context.Context, ownerUserID int64, now time.Time) (summaryState, error) {
	st := summaryState{now: now}
	var err error
	if st.repos, err = s.repo.ListRepositories(ctx, ownerUserID, false); err != nil {
		return st, err
	}
	if st.versions, err = s.repo.ListLatestSheetVersionsForOwner(ctx, ownerUserID); err != nil {
		return st, err
	}
	if st.presences, err = s.repo.ListPresencesForOwner(ctx, ownerUserID); err != nil {
		return st, err
	}
	if st.aliases, err = s.repo.ListKeyAliasesForOwner(ctx, ownerUserID); err != nil {
		return st, err
	}
	if st.drifts, err = s.repo.ListOpenDriftsForOwner(ctx, ownerUserID); err != nil {
		return st, err
	}
	if st.liveness, err = s.repo.ListOwnerMachineLiveness(ctx, ownerUserID); err != nil {
		return st, err
	}
	return st, nil
}

// onlinePresences returns the repository's presences with machine liveness set.
func onlinePresences(pres []domain.RepositoryPresence, liveness map[int64]domain.MachineLiveness, now time.Time) []domain.RepositoryPresence {
	for k := range pres {
		l, ok := liveness[pres[k].MachineID]
		pres[k].MachineOnline = ok && domain.IsMachineOnline(l, now, domain.MachineConnectorWindow, domain.MachineSessionWindow)
	}
	return pres
}

// presenceOnMachine reports whether one live presence sits on the machine.
func presenceOnMachine(pres []domain.RepositoryPresence, machine string) bool {
	for _, p := range pres {
		if p.ArchivedAt == nil && strings.ToLower(p.MachineName) == machine {
			return true
		}
	}
	return false
}

// summaryItem builds the summary row of one repository; ok is false when the
// status or machine filter excluded it.
func summaryItem(st summaryState, r domain.Repository, filterStatus, filterMachine string) (ProjectSummaryItem, bool) {
	if filterStatus != "all" && r.Status != filterStatus {
		return ProjectSummaryItem{}, false
	}
	pres := onlinePresences(st.presences[r.ID], st.liveness, st.now)
	if filterMachine != "" && !presenceOnMachine(pres, filterMachine) {
		return ProjectSummaryItem{}, false
	}
	var modAt *time.Time
	var title, mission string
	var projKey *string
	if v, ok := st.versions[r.ID]; ok {
		t := v.CreatedAt
		modAt = &t
		title = v.Title
		mission = v.Mission
		projKey = v.ProjectKey
	}
	return ProjectSummaryItem{
		ID:              r.ID,
		CanonicalKey:    r.CanonicalKey,
		KeyAliases:      st.aliases[r.ID],
		DisplayName:     r.DisplayName,
		Title:           title,
		Mission:         mission,
		Status:          r.Status,
		ProjectKey:      projKey,
		CurrentVersion:  r.CurrentVersion,
		ModifiedAt:      modAt,
		VerifiedAt:      r.VerifiedAt,
		Stale:           domain.IsSheetStale(modAt, r.VerifiedAt, st.now, r.CurrentVersion),
		Mark:            r.Mark,
		OpenDriftsCount: len(st.drifts[r.ID]),
		Spaces:          r.Spaces,
		AllSpaces:       r.AllSpaces,
		Presences:       pres,
	}, true
}

// ProjectsSummary lists the owner's projects with sheet, drift and presence highlights.
func (s *ProjectsService) ProjectsSummary(ctx context.Context, actor domain.Actor, status, machine string) ([]ProjectSummaryItem, error) {
	if ref := domain.CheckCollectorOnly(actor); ref != nil {
		return nil, ref
	}
	if actor.UserID <= 0 {
		return []ProjectSummaryItem{}, nil
	}
	now := s.clock.Now().UTC()
	st, err := s.loadSummaryState(ctx, actor.UserID, now)
	if err != nil {
		return nil, err
	}
	filterStatus := strings.ToLower(strings.TrimSpace(status))
	if filterStatus == "" {
		filterStatus = "active"
	}
	filterMachine := strings.ToLower(strings.TrimSpace(machine))

	items := make([]ProjectSummaryItem, 0, len(st.repos))
	for _, r := range st.repos {
		if it, ok := summaryItem(st, r, filterStatus, filterMachine); ok {
			items = append(items, it)
		}
	}
	return items, nil
}
