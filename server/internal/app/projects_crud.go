package app

import (
	"agora/server/internal/domain"
	"agora/shared/apiv3"
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
)

// -- Project CRUD, search & who-handles --------------------------------------

// projectListState holds every owner-scoped read ListProjects needs.
type projectListState struct {
	now       time.Time
	repos     []domain.Repository
	versions  map[int64]domain.RepositorySheetVersion
	presences map[int64][]domain.RepositoryPresence
	aliases   map[int64][]string
	alerts    map[int64][]domain.RepositoryAlert
	drifts    map[int64][]domain.RepositoryDrift
	mandates  map[int64]domain.RepositoryMandate
	activity  []domain.AgentActivityRow
	threads   []domain.AgentThreadRow
	liveness  map[int64]domain.MachineLiveness
}

// loadProjectListState runs the owner-scoped reads of the project list in one pass.
func (s *ProjectsService) loadProjectListState(ctx context.Context, ownerUserID int64, now time.Time) (projectListState, error) {
	st := projectListState{now: now}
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
	if st.alerts, err = s.repo.ListOpenAlertsForOwner(ctx, ownerUserID); err != nil {
		return st, err
	}
	if st.drifts, err = s.repo.ListOpenDriftsForOwner(ctx, ownerUserID); err != nil {
		return st, err
	}
	if st.mandates, err = s.repo.ListActiveMandatesForOwner(ctx, ownerUserID); err != nil {
		return st, err
	}
	since := now.Add(-time.Duration(domain.ProjectActiveWindowDays) * 24 * time.Hour)
	if st.activity, err = s.repo.ListOwnerAgentActivity(ctx, ownerUserID, since); err != nil {
		return st, err
	}
	if st.threads, err = s.repo.ListOwnerAgentThreads(ctx, ownerUserID, since); err != nil {
		return st, err
	}
	if st.liveness, err = s.repo.ListOwnerMachineLiveness(ctx, ownerUserID); err != nil {
		return st, err
	}
	return st, nil
}

// scoredProject is one list entry with its query and activity ranking scores.
type scoredProject struct {
	score int
	rel   int
	view  ProjectView
}

// scoreProjectItem builds the view of one repository for the list, applying
// the status filter and the optional query score; ok is false when filtered out.
func (s *ProjectsService) scoreProjectItem(st projectListState, r domain.Repository, query, filterStatus string) (scoredProject, bool) {
	if filterStatus != "" && filterStatus != "all" && r.Status != filterStatus {
		return scoredProject{}, false
	}
	var sheetPtr *domain.RepositorySheetVersion
	if v, ok := st.versions[r.ID]; ok {
		cp := v
		sheetPtr = &cp
	}
	qScore := domain.ScoreRepositoryQuery(r.DisplayName, sheetPtr, query)
	if strings.TrimSpace(query) != "" && qScore <= 0 {
		return scoredProject{}, false
	}
	pres := st.presences[r.ID]
	for k := range pres {
		l, ok := st.liveness[pres[k].MachineID]
		pres[k].MachineOnline = ok && domain.IsMachineOnline(l, st.now, domain.MachineConnectorWindow, domain.MachineSessionWindow)
	}
	act := repoActivity(r, pres, st.activity, st.threads, st.now)

	var modAt *time.Time
	title := ""
	pfOK := false
	if sheetPtr != nil {
		t := sheetPtr.CreatedAt
		modAt = &t
		title = sheetPtr.Title
		pfOK = sheetPtr.PreflightOK
	}
	var mandatePtr *domain.RepositoryMandate
	if m, ok := st.mandates[r.ID]; ok {
		cp := m
		mandatePtr = &cp
	}
	return scoredProject{
		score: qScore + domain.ActivityBoost(act.Score),
		rel:   qScore,
		view: ProjectView{
			Repository:      r,
			KeyAliases:      st.aliases[r.ID],
			Sheet:           sheetPtr,
			Presences:       pres,
			OpenAlerts:      st.alerts[r.ID],
			OpenDrifts:      st.drifts[r.ID],
			Mandate:         mandatePtr,
			Activity:        act,
			Stale:           domain.IsSheetStale(modAt, r.VerifiedAt, st.now, r.CurrentVersion),
			ShowableOutside: domain.IsShowableOutside(r.CurrentVersion, pfOK, title, r.Mark),
		},
	}, true
}

// rankProjectView returns the sort keys of one list entry.
func rankProjectView(v ProjectView) (status int, act int, last int64) {
	if v.Repository.Status == "active" {
		status = 0
	} else {
		status = 1
	}
	act = v.Activity.Score
	if v.Activity.LastActivityAt != nil {
		last = v.Activity.LastActivityAt.Unix()
	}
	return status, act, last
}

// lessScoredProject orders two list entries: active first, then query relevance
// or activity recency, then display name.
func lessScoredProject(hasQuery bool, a, b scoredProject) bool {
	sa, aa, la := rankProjectView(a.view)
	sb, ab, lb := rankProjectView(b.view)
	if sa != sb {
		return sa < sb
	}
	if hasQuery {
		if a.score != b.score {
			return a.score > b.score
		}
		if a.rel != b.rel {
			return a.rel > b.rel
		}
		if aa != ab {
			return aa > ab
		}
	} else if aa != ab {
		return aa > ab
	} else if la != lb {
		return la > lb
	}
	return strings.ToLower(a.view.Repository.DisplayName) < strings.ToLower(b.view.Repository.DisplayName)
}

// ListProjects lists the owner's repositories, filtered by optional query and status.
func (s *ProjectsService) ListProjects(ctx context.Context, actor domain.Actor, query, status string) (ProjectListView, error) {
	liaison, err := s.isLiaison(ctx, actor)
	if err != nil {
		return ProjectListView{}, err
	}
	if liaison || actor.UserID <= 0 || actor.Kind == domain.ActorGateway {
		return ProjectListView{Items: []ProjectView{}, Count: 0}, nil
	}
	now := s.clock.Now().UTC()
	if err := s.escalateOverdueDisputes(ctx, actor.UserID, now); err != nil {
		return ProjectListView{}, err
	}
	st, err := s.loadProjectListState(ctx, actor.UserID, now)
	if err != nil {
		return ProjectListView{}, err
	}

	filterStatus := strings.ToLower(strings.TrimSpace(status))
	var scored []scoredProject
	for _, r := range st.repos {
		if sv, ok := s.scoreProjectItem(st, r, query, filterStatus); ok {
			scored = append(scored, sv)
		}
	}
	hasQuery := strings.TrimSpace(query) != ""
	sort.SliceStable(scored, func(i, j int) bool { return lessScoredProject(hasQuery, scored[i], scored[j]) })

	items := make([]ProjectView, 0, len(scored))
	for _, sv := range scored {
		items = append(items, sv.view)
	}
	notice, err := s.confidentialityNotice(ctx, actor, liaison)
	if err != nil {
		return ProjectListView{}, err
	}
	return ProjectListView{
		Items:                 items,
		Count:                 len(items),
		ConfidentialityNotice: notice,
	}, nil
}

// validateCreateProjectInput normalizes and validates the display name and
// status of a project creation request.
func validateCreateProjectInput(in CreateProjectInput) (displayName, status string, err error) {
	displayName = strings.TrimSpace(in.DisplayName)
	if displayName == "" || len(displayName) > domain.ProjectDisplayNameMax {
		return "", "", domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("display_name must be 1 to %d characters.", domain.ProjectDisplayNameMax),
			"Provide a valid display_name.",
			apiv3.FieldProblem{Name: "display_name", Problem: fmt.Sprintf("1 to %d characters", domain.ProjectDisplayNameMax)},
		)
	}
	status = strings.ToLower(strings.TrimSpace(in.Status))
	if status == "" {
		status = "active"
	}
	if status != "active" && status != "archived" {
		return "", "", domain.InvalidInput(
			apiv3.CodeInvalidField,
			"status must be active or archived.",
			"Set status to active or archived.",
			apiv3.FieldProblem{Name: "status", Problem: "must be active or archived"},
		)
	}
	return displayName, status, nil
}

// canonicalProjectKey derives the canonical key of a new project: the
// normalized remote when given, else the machine/path fallback, else a
// display-name based local key.
func canonicalProjectKey(in CreateProjectInput, machineName string, displayName string, forgeMap map[string]string) string {
	canonicalKey := ""
	if strings.TrimSpace(in.Remote) != "" {
		canonicalKey = domain.NormalizeRemote(in.Remote, forgeMap)
	}
	if canonicalKey == "" {
		canonicalKey = domain.FallbackRepoKey(machineName, in.Path)
	}
	if canonicalKey == "" {
		m := strings.ToLower(machineName)
		if m == "" {
			m = "manual"
		}
		canonicalKey = "local:" + m + ":" + strings.ToLower(displayName)
	}
	return domain.TruncateRunes(canonicalKey, domain.ProjectCanonicalKeyMax)
}

// createProjectInTx creates the repository row and its spaces and optional
// machine presence inside one transaction.
func (s *ProjectsService) createProjectInTx(ctx context.Context, actor domain.Actor, in CreateProjectInput, displayName, status, machineName, canonicalKey string, cleanSpaces []string, now time.Time) (domain.Repository, error) {
	var created domain.Repository
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		if _, exists, err := s.repo.GetRepositoryByCanonicalKey(txCtx, actor.UserID, canonicalKey); err != nil {
			return err
		} else if exists {
			return domain.Conflict(
				apiv3.CodeRepositoryExists,
				fmt.Sprintf("A project with key `%s` already exists.", canonicalKey),
				"Use the existing project or merge duplicates via POST /api/v3/projects/same.",
			)
		}
		if _, exists, err := s.repo.GetRepositoryByName(txCtx, actor.UserID, displayName); err != nil {
			return err
		} else if exists {
			return domain.Conflict(
				apiv3.CodeDisplayNameTaken,
				fmt.Sprintf("A project named `%s` already exists.", displayName),
				"Choose a different display_name.",
			)
		}
		var err error
		created, err = s.repo.CreateRepository(txCtx, domain.Repository{
			OwnerUserID:  actor.UserID,
			CanonicalKey: canonicalKey,
			DisplayName:  displayName,
			Status:       status,
			AllSpaces:    in.AllSpaces,
			CreatedAt:    now,
			UpdatedAt:    now,
		})
		if err != nil {
			return err
		}
		if err := s.applyCreateProjectSpaces(txCtx, actor.UserID, created.ID, in.AllSpaces, cleanSpaces, now, &created); err != nil {
			return err
		}
		if strings.TrimSpace(in.Path) != "" && machineName != "" {
			if m, err := s.repo.FindMachineByName(txCtx, actor.UserID, machineName); err == nil {
				_, err = s.repo.UpsertPresence(txCtx, domain.RepositoryPresence{
					RepositoryID: created.ID,
					MachineID:    m.ID,
					Path:         strings.TrimSpace(in.Path),
					Role:         strings.TrimSpace(in.Role),
					UpdatedAt:    now,
					UpdatedBy:    actorAuthorLabel(actor),
				})
				if err != nil {
					return err
				}
			}
		}
		return nil
	})
	return created, err
}

// applyCreateProjectSpaces assigns the requested spaces, defaulting to the
// owner's default space when none was given.
func (s *ProjectsService) applyCreateProjectSpaces(ctx context.Context, ownerUserID, repoID int64, allSpaces bool, cleanSpaces []string, now time.Time, created *domain.Repository) error {
	if len(cleanSpaces) == 0 && !allSpaces {
		defSpace, err := s.repo.EnsureDefaultSpace(ctx, ownerUserID, now)
		if err != nil {
			return err
		}
		if err := s.repo.UpdateRepositorySpaces(ctx, ownerUserID, repoID, []string{defSpace.Key}, false, now); err != nil {
			return err
		}
		created.Spaces = []string{defSpace.Key}
		created.AllSpaces = false
		return nil
	}
	if err := s.repo.UpdateRepositorySpaces(ctx, ownerUserID, repoID, cleanSpaces, allSpaces, now); err != nil {
		return err
	}
	created.Spaces = cleanSpaces
	created.AllSpaces = allSpaces
	return nil
}

// CreateProject creates a new repository in the owner's directory (and optional machine presence).
func (s *ProjectsService) CreateProject(ctx context.Context, actor domain.Actor, in CreateProjectInput) (ProjectView, error) {
	liaison, err := s.isLiaison(ctx, actor)
	if err != nil {
		return ProjectView{}, err
	}
	if liaison || actor.UserID <= 0 || actor.Kind == domain.ActorGateway {
		return ProjectView{}, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"This caller cannot create repositories in the directory.",
			"Authenticate as the owner or a non-liaison session of the owner.",
		)
	}
	displayName, status, err := validateCreateProjectInput(in)
	if err != nil {
		return ProjectView{}, err
	}

	machineName := strings.TrimSpace(in.Machine)
	if machineName == "" {
		machineName = actor.MachineName
	}
	forgeMap, err := s.forgeAliasMap(ctx, actor.UserID)
	if err != nil {
		return ProjectView{}, err
	}
	canonicalKey := canonicalProjectKey(in, machineName, displayName, forgeMap)

	cleanSpaces, ok := domain.NormalizeSpaceKeys(in.Spaces)
	if !ok {
		return ProjectView{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"spaces contains an invalid space key.",
			"Pass space keys returned by GET /api/v3/ui/spaces.",
			apiv3.FieldProblem{Name: "spaces", Problem: "contains an invalid space key"},
		)
	}

	now := s.clock.Now().UTC()
	created, err := s.createProjectInTx(ctx, actor, in, displayName, status, machineName, canonicalKey, cleanSpaces, now)
	if err != nil {
		return ProjectView{}, err
	}
	return s.hydrateSingle(ctx, created, true)
}

// GetProject returns a single project view in the owner's universe.
func (s *ProjectsService) GetProject(ctx context.Context, actor domain.Actor, repoID int64) (ProjectView, error) {
	repo, liaison, err := s.loadOwnerRepo(ctx, actor, repoID)
	if err != nil {
		return ProjectView{}, err
	}
	view, err := s.hydrateSingle(ctx, repo, true)
	if err != nil {
		return ProjectView{}, err
	}
	view.ConfidentialityNotice, err = s.confidentialityNotice(ctx, actor, liaison)
	if err != nil {
		return ProjectView{}, err
	}
	return view, nil
}

// GetProjectByName looks up an owner's project by display_name.
func (s *ProjectsService) GetProjectByName(ctx context.Context, actor domain.Actor, name string) (ProjectView, error) {
	liaison, err := s.isLiaison(ctx, actor)
	if err != nil {
		return ProjectView{}, err
	}
	if liaison || actor.UserID <= 0 || actor.Kind == domain.ActorGateway {
		return ProjectView{}, domain.NeutralProjectNotFound(name)
	}
	repo, found, err := s.repo.GetRepositoryByName(ctx, actor.UserID, name)
	if err != nil {
		return ProjectView{}, err
	}
	if !found {
		return ProjectView{}, domain.NeutralProjectNotFound(name)
	}
	view, err := s.hydrateSingle(ctx, repo, true)
	if err != nil {
		return ProjectView{}, err
	}
	view.ConfidentialityNotice, err = s.confidentialityNotice(ctx, actor, liaison)
	if err != nil {
		return ProjectView{}, err
	}
	return view, nil
}

// WhoHandles ranks active projects in the owner's universe for a topic.
func (s *ProjectsService) WhoHandles(ctx context.Context, actor domain.Actor, topic string) (domain.WhoHandlesResponse, error) {
	listed, err := s.ListProjects(ctx, actor, "", "")
	if err != nil {
		return domain.WhoHandlesResponse{}, err
	}
	entries := make([]domain.RepoSearchEntry, 0, len(listed.Items))
	for _, item := range listed.Items {
		entry := domain.RepoSearchEntry{
			RepositoryID:  item.Repository.ID,
			DisplayName:   item.Repository.DisplayName,
			Status:        item.Repository.Status,
			ActivityScore: item.Activity.Score,
		}
		if item.Sheet != nil {
			entry.Title = item.Sheet.Title
			entry.Mission = item.Sheet.Mission
			entry.Purpose = item.Sheet.Purpose
			entry.WhatToAsk = item.Sheet.WhatToAsk
			entry.Responsibilities = item.Sheet.Responsibilities
			entry.OutOfScope = item.Sheet.OutOfScope
			entry.References = item.Sheet.References
		}
		for _, p := range item.Presences {
			if p.ArchivedAt == nil {
				entry.Machines = append(entry.Machines, domain.RepoMachineSummary{Machine: p.MachineName, Online: p.MachineOnline})
			}
		}
		entries = append(entries, entry)
	}
	res := domain.RankWhoHandles(entries, topic)
	res.ConfidentialityNotice = listed.ConfidentialityNotice
	return res, nil
}

// summaryState holds the owner-scoped reads of the projects summary.
type summaryState struct {
	now       time.Time
	repos     []domain.Repository
	versions  map[int64]domain.RepositorySheetVersion
	presences map[int64][]domain.RepositoryPresence
	aliases   map[int64][]string
	drifts    map[int64][]domain.RepositoryDrift
	liveness  map[int64]domain.MachineLiveness
}
