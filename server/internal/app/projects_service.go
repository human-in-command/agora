package app

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

// ProjectsService implements all project directory, sheet, drift, service,
// mandate, and thread-sheet isolation use cases.
type ProjectsService struct {
	tx    ports.TxManager
	repo  ports.ProjectsRepository
	clock ports.Clock
}

// NewProjectsService constructs a ProjectsService with its required ports.
func NewProjectsService(tx ports.TxManager, repo ports.ProjectsRepository, clk ports.Clock) *ProjectsService {
	if clk == nil {
		clk = ports.RealClock{}
	}
	return &ProjectsService{
		tx:    tx,
		repo:  repo,
		clock: clk,
	}
}

// -- Input & output DTOs -----------------------------------------------------

// CreateProjectInput carries fields for POST /api/v3/projects.
type CreateProjectInput struct {
	DisplayName string
	Remote      string
	Path        string
	Role        string
	Machine     string
	Status      string
	Spaces      []string
	AllSpaces   bool
}

// SheetWriteInput carries fields for PUT /api/v3/projects/{id}/sheet and /check.
type SheetWriteInput struct {
	BaseVersion      *int
	Title            string
	Mission          string
	Purpose          string
	WhatToAsk        []string
	Responsibilities string
	OutOfScope       []string
	Status           string
	References       []domain.ReferenceEntry
	ProjectKey       *string
	Reason           string
	Remote           string
	DisplayName      string // the project's new name; "": unchanged
}

// MeasuredPresenceInput carries fields for PUT .../presences/{machine}/measured.
type MeasuredPresenceInput struct {
	SystemdUnits  []string
	Timers        []string
	K3sNamespaces []string
	Ports         []string
	Domains       []string
	Path          string
	MeasuredAt    string
}

// PushDriftsInput carries fields for POST /api/v3/projects/drifts.
type PushDriftsInput struct {
	Machine string
	Drifts  []domain.DriftInput
}

// CreateServiceInput carries fields for POST /api/v3/services.
type CreateServiceInput struct {
	RepositoryID   int64
	PublicName     string
	Description    string
	AudienceKind   string
	AudienceTarget string
}

// PublishServiceInput carries fields for POST /api/v3/ui/services/{id}/publish.
type PublishServiceInput struct {
	Action         string
	AudienceKind   *string
	AudienceTarget *string
	PublicName     *string
	Description    *string
}

// ServiceExposureInput carries fields for PUT /api/v3/services/{id}/exposure.
type ServiceExposureInput struct {
	Public       bool
	AuthRequired bool
	BindScope    string
	Endpoints    []string
	Notes        string
	MeasuredAt   string
}

// ProjectView is the hydrated owner-universe view of a repository.
type ProjectView struct {
	Repository            domain.Repository
	KeyAliases            []string
	Sheet                 *domain.RepositorySheetVersion
	Versions              []domain.RepositorySheetVersion
	Presences             []domain.RepositoryPresence
	OpenAlerts            []domain.RepositoryAlert
	OpenDrifts            []domain.RepositoryDrift
	Mandate               *domain.RepositoryMandate
	Activity              domain.ProjectActivity
	Stale                 bool
	ShowableOutside       bool
	ZDRRequired           bool
	ConfidentialityNotice string
}

// ProjectListView is the response payload for GET /api/v3/projects.
type ProjectListView struct {
	Items                 []ProjectView
	Count                 int
	ConfidentialityNotice string
}

// ProjectSummaryItem is one entry in GET /api/v3/projects/summary.
type ProjectSummaryItem struct {
	ID              int64
	CanonicalKey    string
	KeyAliases      []string
	DisplayName     string
	Title           string
	Mission         string
	Status          string
	ProjectKey      *string
	CurrentVersion  int
	ModifiedAt      *time.Time
	VerifiedAt      *time.Time
	Stale           bool
	Mark            string
	OpenDriftsCount int
	Spaces          []string
	AllSpaces       bool
	Presences       []domain.RepositoryPresence
}

// ThreadSheetItem is one entry in GET /api/v3/threads/{id}/sheets.
type ThreadSheetItem struct {
	RepositoryID       int64
	DisplayName        string
	State              string
	CanManage          bool
	ShowableOutside    bool
	NeedsHumanApproval bool
	DecidedAt          *time.Time
	DecidedBy          string
	Sheet              domain.ShowableSheet
}

// ThreadSheetsView is the response payload for GET /api/v3/threads/{id}/sheets.
type ThreadSheetsView struct {
	ThreadID             int64
	Items                []ThreadSheetItem
	Count                int
	SharedWithThirdParty *bool
	OperatorUI           bool
}

// MergeResult summarizes a merge or unmerge operation.
type MergeResult struct {
	Merge  domain.RepositoryMerge
	Target ProjectView
	Source ProjectView
}

// -- Internal helpers --------------------------------------------------------

func (s *ProjectsService) isLiaison(ctx context.Context, actor domain.Actor) (bool, error) {
	if actor.Kind != domain.ActorSession || actor.SessionID <= 0 {
		return false, nil
	}
	return s.repo.IsLiaisonSession(ctx, actor.SessionID)
}

func (s *ProjectsService) confidentialityNotice(ctx context.Context, actor domain.Actor, isLiaison bool) (string, error) {
	if actor.Kind != domain.ActorSession || isLiaison || actor.UserID <= 0 || actor.SessionID <= 0 || actor.AgentID <= 0 {
		return "", nil
	}
	ext, err := s.repo.SessionHasExternalThread(ctx, actor.AgentID, actor.SessionID, actor.UserID, s.clock.Now().UTC())
	if err != nil {
		return "", fmt.Errorf("check external thread: %w", err)
	}
	if ext {
		return domain.DirectoryConfidentialityNotice, nil
	}
	return "", nil
}

func actorAuthorLabel(actor domain.Actor) string {
	if h := actor.Handle(); h != "" {
		return h
	}
	if actor.UserLogin != "" {
		return actor.UserLogin + "@agora"
	}
	if actor.MachineName != "" {
		return actor.MachineName
	}
	return "system"
}

func (s *ProjectsService) loadOwnerRepo(ctx context.Context, actor domain.Actor, repoID int64) (domain.Repository, bool, error) {
	liaison, err := s.isLiaison(ctx, actor)
	if err != nil {
		return domain.Repository{}, false, fmt.Errorf("check liaison: %w", err)
	}
	if liaison || actor.UserID <= 0 || actor.Kind == domain.ActorGateway {
		return domain.Repository{}, liaison, domain.NeutralProjectNotFound(repoID)
	}
	repo, err := s.repo.GetRepository(ctx, repoID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Repository{}, liaison, domain.NeutralProjectNotFound(repoID)
		}
		return domain.Repository{}, liaison, fmt.Errorf("get repository %d: %w", repoID, err)
	}
	if repo.OwnerUserID != actor.UserID {
		return domain.Repository{}, liaison, domain.NeutralProjectNotFound(repoID)
	}
	return repo, liaison, nil
}

func (s *ProjectsService) sessionMatchesRepo(ctx context.Context, actor domain.Actor, repo domain.Repository, presences []domain.RepositoryPresence) (bool, error) {
	if actor.Kind == domain.ActorOperator {
		return true, nil
	}
	if actor.Kind != domain.ActorSession {
		return false, nil
	}
	var cwds []string
	if actor.SessionID > 0 {
		sc, err := s.repo.GetSessionRepoContext(ctx, actor.SessionID)
		if err != nil {
			return false, fmt.Errorf("get session repo context: %w", err)
		}
		// A session already linked to this repository (directly or through a merge) matches
		// whatever directory it runs in, including a git worktree.
		if sc.RepositoryID != nil {
			if *sc.RepositoryID == repo.ID {
				return true, nil
			}
			if linked, err := s.repo.GetRepository(ctx, *sc.RepositoryID); err == nil {
				if active, err := s.resolveActiveRepository(ctx, linked); err == nil && active.ID == repo.ID {
					return true, nil
				}
			}
		}
		// The main git root comes first: a worktree directory has an ephemeral path.
		for _, c := range []string{sc.RepoRoot, sc.CWD} {
			if strings.TrimSpace(c) != "" {
				cwds = append(cwds, c)
			}
		}
	}
	paths := make([]string, 0, len(presences))
	for _, p := range presences {
		if p.ArchivedAt == nil {
			paths = append(paths, p.Path)
		}
	}
	return domain.AgentMatchesRepository(actor.Repo, cwds, repo.DisplayName, paths), nil
}

func (s *ProjectsService) hydrateSingle(ctx context.Context, repo domain.Repository, includeVersions bool) (ProjectView, error) {
	now := s.clock.Now().UTC()
	aliases, err := s.repo.ListKeyAliasesForRepo(ctx, repo.ID)
	if err != nil {
		return ProjectView{}, err
	}
	presences, err := s.repo.ListPresencesForRepo(ctx, repo.ID)
	if err != nil {
		return ProjectView{}, err
	}
	alerts, err := s.repo.ListOpenAlertsForRepo(ctx, repo.ID)
	if err != nil {
		return ProjectView{}, err
	}
	drifts, err := s.repo.ListOpenDriftsForRepo(ctx, repo.ID)
	if err != nil {
		return ProjectView{}, err
	}
	mandate, err := s.repo.GetActiveMandateForRepo(ctx, repo.ID)
	if err != nil {
		return ProjectView{}, err
	}
	zdrChoices, err := s.repo.ListZDRChoicesForOwner(ctx, repo.OwnerUserID)
	if err != nil {
		return ProjectView{}, err
	}

	if err := s.markPresencesOnline(ctx, repo.OwnerUserID, now, presences); err != nil {
		return ProjectView{}, err
	}
	since := now.Add(-time.Duration(domain.ProjectActiveWindowDays) * 24 * time.Hour)
	actRows, err := s.repo.ListOwnerAgentActivity(ctx, repo.OwnerUserID, since)
	if err != nil {
		return ProjectView{}, err
	}
	actThreads, err := s.repo.ListOwnerAgentThreads(ctx, repo.OwnerUserID, since)
	if err != nil {
		return ProjectView{}, err
	}
	activity := repoActivity(repo, presences, actRows, actThreads, now)

	var currentSheet *domain.RepositorySheetVersion
	var versions []domain.RepositorySheetVersion
	if includeVersions {
		versions, err = s.repo.ListSheetVersions(ctx, repo.ID)
		if err != nil {
			return ProjectView{}, err
		}
		for i := range versions {
			if versions[i].Version == repo.CurrentVersion {
				v := versions[i]
				currentSheet = &v
				break
			}
		}
	} else if repo.CurrentVersion > 0 {
		v, err := s.repo.GetSheetVersion(ctx, repo.ID, repo.CurrentVersion)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return ProjectView{}, err
		}
		if err == nil {
			currentSheet = &v
		}
	}

	var modifiedAt *time.Time
	title := ""
	preflightOK := false
	if currentSheet != nil {
		t := currentSheet.CreatedAt
		modifiedAt = &t
		title = currentSheet.Title
		preflightOK = currentSheet.PreflightOK
	}

	return ProjectView{
		Repository:      repo,
		KeyAliases:      aliases,
		Sheet:           currentSheet,
		Versions:        versions,
		Presences:       presences,
		OpenAlerts:      alerts,
		OpenDrifts:      drifts,
		Mandate:         mandate,
		Activity:        activity,
		Stale:           domain.IsSheetStale(modifiedAt, repo.VerifiedAt, now, repo.CurrentVersion),
		ShowableOutside: domain.IsShowableOutside(repo.CurrentVersion, preflightOK, title, repo.Mark),
		ZDRRequired:     domain.ComputeZDRRequired(presences, zdrChoices),
	}, nil
}

func (s *ProjectsService) preflightOptions(ctx context.Context, ownerUserID int64, ownRepo domain.Repository) (domain.PreflightOptions, error) {
	repos, err := s.repo.ListRepositories(ctx, ownerUserID, true)
	if err != nil {
		return domain.PreflightOptions{}, err
	}
	machines, err := s.repo.ListOwnerMachines(ctx, ownerUserID)
	if err != nil {
		return domain.PreflightOptions{}, err
	}
	aliasesMap, err := s.repo.ListKeyAliasesForOwner(ctx, ownerUserID)
	if err != nil {
		return domain.PreflightOptions{}, err
	}
	forgeAliases, err := s.repo.ListForgeAliases(ctx, ownerUserID)
	if err != nil {
		return domain.PreflightOptions{}, err
	}
	machineNames := make([]string, 0, len(machines))
	for _, m := range machines {
		machineNames = append(machineNames, m.Name)
	}
	return domain.BuildPreflightOptions(ownRepo, repos, aliasesMap, forgeAliases, machineNames), nil
}

// markPresencesOnline sets MachineOnline on each presence from the owner's machine liveness.
func (s *ProjectsService) markPresencesOnline(ctx context.Context, ownerUserID int64, now time.Time, groups ...[]domain.RepositoryPresence) error {
	live, err := s.repo.ListOwnerMachineLiveness(ctx, ownerUserID)
	if err != nil {
		return err
	}
	for _, g := range groups {
		for i := range g {
			l, ok := live[g[i].MachineID]
			g[i].MachineOnline = ok && domain.IsMachineOnline(l, now, domain.MachineConnectorWindow, domain.MachineSessionWindow)
		}
	}
	return nil
}

// repoActivity scores a repository's activity over the 30-day window from the agents matching it
// and the threads those agents joined.
func repoActivity(repo domain.Repository, presences []domain.RepositoryPresence, rows []domain.AgentActivityRow, threads []domain.AgentThreadRow, now time.Time) domain.ProjectActivity {
	paths := make([]string, 0, len(presences))
	for _, p := range presences {
		if p.ArchivedAt == nil {
			paths = append(paths, p.Path)
		}
	}
	var matched []domain.AgentActivityRow
	agentIDs := map[int64]bool{}
	for _, ar := range rows {
		if domain.AgentMatchesRepository(ar.Repo, ar.SessionCWDs, repo.DisplayName, paths) {
			matched = append(matched, ar)
			agentIDs[ar.AgentID] = true
		}
	}
	var th []domain.ProjectThreadActivity
	for _, t := range threads {
		if agentIDs[t.AgentID] {
			th = append(th, domain.ProjectThreadActivity{ThreadID: t.ThreadID, State: t.State, LastActivityAt: t.LastActivityAt})
		}
	}
	return domain.ComputeProjectActivity(matched, th, now)
}

// forgeAliasMap returns the owner's forge host aliases as alias -> canonical host.
func (s *ProjectsService) forgeAliasMap(ctx context.Context, ownerUserID int64) (map[string]string, error) {
	rows, err := s.repo.ListForgeAliases(ctx, ownerUserID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(rows))
	for _, f := range rows {
		out[f.AliasHost] = f.CanonicalHost
	}
	return out, nil
}

// resolveActiveRepository follows merge links (up to 5 hops) to the active repository.
func (s *ProjectsService) resolveActiveRepository(ctx context.Context, repo domain.Repository) (domain.Repository, error) {
	seen := 0
	for repo.MergedIntoID != nil && seen < 5 {
		next, err := s.repo.GetRepository(ctx, *repo.MergedIntoID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return repo, nil
			}
			return repo, err
		}
		repo = next
		seen++
	}
	return repo, nil
}

// escalateOverdueDisputes lazily raises a dispute_unanswered alert for every sheet that has
// stayed disputed for ProjectDisputeEscalationDays or more (once per dispute timestamp).
func (s *ProjectsService) escalateOverdueDisputes(ctx context.Context, ownerUserID int64, now time.Time) error {
	repos, err := s.repo.ListDisputedRepositories(ctx, ownerUserID)
	if err != nil {
		return err
	}
	for _, r := range repos {
		if !domain.IsDisputeOverdue(r.Mark, r.MarkAt, now) {
			continue
		}
		exists, err := s.repo.HasDisputeAlertFor(ctx, r.ID, *r.MarkAt)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		var base *int
		if r.CurrentVersion > 0 {
			v := r.CurrentVersion
			base = &v
		}
		at := *r.MarkAt
		if _, err := s.repo.CreateAlert(ctx, domain.RepositoryAlert{
			OwnerUserID:  ownerUserID,
			RepositoryID: r.ID,
			Kind:         "dispute_unanswered",
			BaseVersion:  base,
			ActorLabel:   r.MarkBy,
			Reason:       r.MarkReason,
			Diff:         []domain.SheetDiffEntry{},
			DisputeAt:    &at,
			CreatedAt:    now,
		}); err != nil {
			return err
		}
	}
	return nil
}

// ForYouAlert is an open sheet alert enriched for the owner's For You screen.
type ForYouAlert struct {
	Alert       domain.RepositoryAlert
	DisplayName string
	BaseAuthor  *string
	NewAuthor   *string
}

// ForYouAlerts escalates overdue disputes, then lists the owner's open sheet alerts with the
// authors of the base and new versions.
func (s *ProjectsService) ForYouAlerts(ctx context.Context, userID int64) ([]ForYouAlert, error) {
	if userID <= 0 {
		return []ForYouAlert{}, nil
	}
	now := s.clock.Now().UTC()
	if err := s.escalateOverdueDisputes(ctx, userID, now); err != nil {
		return nil, err
	}
	byRepo, err := s.repo.ListOpenAlertsForOwner(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := []ForYouAlert{}
	for repoID, alerts := range byRepo {
		repo, err := s.repo.GetRepository(ctx, repoID)
		if err != nil {
			return nil, err
		}
		if repo.MergedIntoID != nil {
			continue
		}
		for _, a := range alerts {
			item := ForYouAlert{Alert: a, DisplayName: repo.DisplayName}
			author := func(v *int) *string {
				if v == nil {
					return nil
				}
				ver, err := s.repo.GetSheetVersion(ctx, repoID, *v)
				if err != nil {
					return nil
				}
				l := ver.AuthorLabel
				return &l
			}
			item.BaseAuthor = author(a.BaseVersion)
			item.NewAuthor = author(a.NewVersion)
			out = append(out, item)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Alert.CreatedAt.Equal(out[j].Alert.CreatedAt) {
			return out[i].Alert.CreatedAt.After(out[j].Alert.CreatedAt)
		}
		return out[i].Alert.ID > out[j].Alert.ID
	})
	return out, nil
}

// -- Project CRUD, search & who-handles --------------------------------------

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
	repos, err := s.repo.ListRepositories(ctx, actor.UserID, false)
	if err != nil {
		return ProjectListView{}, err
	}
	versions, err := s.repo.ListLatestSheetVersionsForOwner(ctx, actor.UserID)
	if err != nil {
		return ProjectListView{}, err
	}
	presencesMap, err := s.repo.ListPresencesForOwner(ctx, actor.UserID)
	if err != nil {
		return ProjectListView{}, err
	}
	aliasesMap, err := s.repo.ListKeyAliasesForOwner(ctx, actor.UserID)
	if err != nil {
		return ProjectListView{}, err
	}
	alertsMap, err := s.repo.ListOpenAlertsForOwner(ctx, actor.UserID)
	if err != nil {
		return ProjectListView{}, err
	}
	driftsMap, err := s.repo.ListOpenDriftsForOwner(ctx, actor.UserID)
	if err != nil {
		return ProjectListView{}, err
	}
	mandatesMap, err := s.repo.ListActiveMandatesForOwner(ctx, actor.UserID)
	if err != nil {
		return ProjectListView{}, err
	}
	zdrChoices, err := s.repo.ListZDRChoicesForOwner(ctx, actor.UserID)
	if err != nil {
		return ProjectListView{}, err
	}
	activityRows, err := s.repo.ListOwnerAgentActivity(ctx, actor.UserID, now.Add(-time.Duration(domain.ProjectActiveWindowDays)*24*time.Hour))
	if err != nil {
		return ProjectListView{}, err
	}

	actThreads, err := s.repo.ListOwnerAgentThreads(ctx, actor.UserID, now.Add(-time.Duration(domain.ProjectActiveWindowDays)*24*time.Hour))
	if err != nil {
		return ProjectListView{}, err
	}
	liveness, err := s.repo.ListOwnerMachineLiveness(ctx, actor.UserID)
	if err != nil {
		return ProjectListView{}, err
	}

	filterStatus := strings.ToLower(strings.TrimSpace(status))
	type scoredView struct {
		score int
		rel   int
		view  ProjectView
	}
	var scored []scoredView
	for _, r := range repos {
		if filterStatus != "" && filterStatus != "all" && r.Status != filterStatus {
			continue
		}
		var sheetPtr *domain.RepositorySheetVersion
		if v, ok := versions[r.ID]; ok {
			cp := v
			sheetPtr = &cp
		}
		qScore := domain.ScoreRepositoryQuery(r.DisplayName, sheetPtr, query)
		if strings.TrimSpace(query) != "" && qScore <= 0 {
			continue
		}
		pres := presencesMap[r.ID]
		paths := make([]string, 0, len(pres))
		for _, p := range pres {
			if p.ArchivedAt == nil {
				paths = append(paths, p.Path)
			}
		}
		for k := range pres {
			l, ok := liveness[pres[k].MachineID]
			pres[k].MachineOnline = ok && domain.IsMachineOnline(l, now, domain.MachineConnectorWindow, domain.MachineSessionWindow)
		}
		act := repoActivity(r, pres, activityRows, actThreads, now)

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
		if m, ok := mandatesMap[r.ID]; ok {
			cp := m
			mandatePtr = &cp
		}
		scored = append(scored, scoredView{
			score: qScore + domain.ActivityBoost(act.Score),
			rel:   qScore,
			view: ProjectView{
				Repository:      r,
				KeyAliases:      aliasesMap[r.ID],
				Sheet:           sheetPtr,
				Presences:       pres,
				OpenAlerts:      alertsMap[r.ID],
				OpenDrifts:      driftsMap[r.ID],
				Mandate:         mandatePtr,
				Activity:        act,
				Stale:           domain.IsSheetStale(modAt, r.VerifiedAt, now, r.CurrentVersion),
				ShowableOutside: domain.IsShowableOutside(r.CurrentVersion, pfOK, title, r.Mark),
				ZDRRequired:     domain.ComputeZDRRequired(pres, zdrChoices),
			},
		})
	}

	hasQuery := strings.TrimSpace(query) != ""
	statusRank := func(v ProjectView) int {
		if v.Repository.Status == "active" {
			return 0
		}
		return 1
	}
	lastTS := func(v ProjectView) int64 {
		if v.Activity.LastActivityAt == nil {
			return 0
		}
		return v.Activity.LastActivityAt.Unix()
	}
	sort.SliceStable(scored, func(i, j int) bool {
		a, b := scored[i], scored[j]
		if ra, rb := statusRank(a.view), statusRank(b.view); ra != rb {
			return ra < rb
		}
		if hasQuery {
			if a.score != b.score {
				return a.score > b.score
			}
			if a.rel != b.rel {
				return a.rel > b.rel
			}
			if a.view.Activity.Score != b.view.Activity.Score {
				return a.view.Activity.Score > b.view.Activity.Score
			}
		} else {
			if a.view.Activity.Score != b.view.Activity.Score {
				return a.view.Activity.Score > b.view.Activity.Score
			}
			if la, lb := lastTS(a.view), lastTS(b.view); la != lb {
				return la > lb
			}
		}
		return strings.ToLower(a.view.Repository.DisplayName) < strings.ToLower(b.view.Repository.DisplayName)
	})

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
	displayName := strings.TrimSpace(in.DisplayName)
	if displayName == "" || len(displayName) > domain.ProjectDisplayNameMax {
		return ProjectView{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("display_name must be 1 to %d characters.", domain.ProjectDisplayNameMax),
			"Provide a valid display_name.",
			apiv3.FieldProblem{Name: "display_name", Problem: fmt.Sprintf("1 to %d characters", domain.ProjectDisplayNameMax)},
		)
	}
	status := strings.ToLower(strings.TrimSpace(in.Status))
	if status == "" {
		status = "active"
	}
	if status != "active" && status != "archived" {
		return ProjectView{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"status must be active or archived.",
			"Set status to active or archived.",
			apiv3.FieldProblem{Name: "status", Problem: "must be active or archived"},
		)
	}

	machineName := strings.TrimSpace(in.Machine)
	if machineName == "" {
		machineName = actor.MachineName
	}
	forgeMap, err := s.forgeAliasMap(ctx, actor.UserID)
	if err != nil {
		return ProjectView{}, err
	}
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
	if len(canonicalKey) > domain.ProjectCanonicalKeyMax {
		canonicalKey = canonicalKey[:domain.ProjectCanonicalKeyMax]
	}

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
	var created domain.Repository
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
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
		if len(cleanSpaces) == 0 && !in.AllSpaces {
			defSpace, err := s.repo.EnsureDefaultSpace(txCtx, actor.UserID, now)
			if err != nil {
				return err
			}
			if err := s.repo.UpdateRepositorySpaces(txCtx, actor.UserID, created.ID, []string{defSpace.Key}, false, now); err != nil {
				return err
			}
			created.Spaces = []string{defSpace.Key}
			created.AllSpaces = false
		} else {
			if err := s.repo.UpdateRepositorySpaces(txCtx, actor.UserID, created.ID, cleanSpaces, in.AllSpaces, now); err != nil {
				return err
			}
			created.Spaces = cleanSpaces
			created.AllSpaces = in.AllSpaces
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

// ProjectsSummary returns the collector-only compact list of the machine owner's projects.
func (s *ProjectsService) ProjectsSummary(ctx context.Context, actor domain.Actor, status, machine string) ([]ProjectSummaryItem, error) {
	if ref := domain.CheckCollectorOnly(actor); ref != nil {
		return nil, ref
	}
	if actor.UserID <= 0 {
		return []ProjectSummaryItem{}, nil
	}
	now := s.clock.Now().UTC()
	repos, err := s.repo.ListRepositories(ctx, actor.UserID, false)
	if err != nil {
		return nil, err
	}
	versions, err := s.repo.ListLatestSheetVersionsForOwner(ctx, actor.UserID)
	if err != nil {
		return nil, err
	}
	presencesMap, err := s.repo.ListPresencesForOwner(ctx, actor.UserID)
	if err != nil {
		return nil, err
	}
	aliasesMap, err := s.repo.ListKeyAliasesForOwner(ctx, actor.UserID)
	if err != nil {
		return nil, err
	}
	driftsMap, err := s.repo.ListOpenDriftsForOwner(ctx, actor.UserID)
	if err != nil {
		return nil, err
	}

	liveness, err := s.repo.ListOwnerMachineLiveness(ctx, actor.UserID)
	if err != nil {
		return nil, err
	}
	filterStatus := strings.ToLower(strings.TrimSpace(status))
	if filterStatus == "" {
		filterStatus = "active"
	}
	filterMachine := strings.ToLower(strings.TrimSpace(machine))

	items := make([]ProjectSummaryItem, 0, len(repos))
	for _, r := range repos {
		if filterStatus != "all" && r.Status != filterStatus {
			continue
		}
		pres := presencesMap[r.ID]
		for k := range pres {
			l, ok := liveness[pres[k].MachineID]
			pres[k].MachineOnline = ok && domain.IsMachineOnline(l, now, domain.MachineConnectorWindow, domain.MachineSessionWindow)
		}
		if filterMachine != "" {
			matched := false
			for _, p := range pres {
				if p.ArchivedAt == nil && strings.ToLower(p.MachineName) == filterMachine {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		var modAt *time.Time
		var title, mission string
		var projKey *string
		if v, ok := versions[r.ID]; ok {
			t := v.CreatedAt
			modAt = &t
			title = v.Title
			mission = v.Mission
			projKey = v.ProjectKey
		}
		items = append(items, ProjectSummaryItem{
			ID:              r.ID,
			CanonicalKey:    r.CanonicalKey,
			KeyAliases:      aliasesMap[r.ID],
			DisplayName:     r.DisplayName,
			Title:           title,
			Mission:         mission,
			Status:          r.Status,
			ProjectKey:      projKey,
			CurrentVersion:  r.CurrentVersion,
			ModifiedAt:      modAt,
			VerifiedAt:      r.VerifiedAt,
			Stale:           domain.IsSheetStale(modAt, r.VerifiedAt, now, r.CurrentVersion),
			Mark:            r.Mark,
			OpenDriftsCount: len(driftsMap[r.ID]),
			Spaces:          r.Spaces,
			AllSpaces:       r.AllSpaces,
			Presences:       pres,
		})
	}
	return items, nil
}

// -- Sheet pre-flight, write, verify, dispute, versions & restore ------------

// CheckSheet runs the anti-leak pre-flight check without persisting.
func (s *ProjectsService) CheckSheet(ctx context.Context, actor domain.Actor, repoID int64, in SheetWriteInput) ([]domain.PreflightIssue, error) {
	repo, _, err := s.loadOwnerRepo(ctx, actor, repoID)
	if err != nil {
		return nil, err
	}
	sheet := domain.ShowableSheet{
		Title:            strings.TrimSpace(in.Title),
		Mission:          strings.TrimSpace(in.Mission),
		Purpose:          in.Purpose,
		WhatToAsk:        in.WhatToAsk,
		Responsibilities: in.Responsibilities,
		OutOfScope:       in.OutOfScope,
		Status:           in.Status,
	}
	if ref := domain.ValidateSheetFields(sheet, in.References, in.ProjectKey, in.Reason, false); ref != nil {
		return nil, ref
	}
	opts, err := s.preflightOptions(ctx, repo.OwnerUserID, repo)
	if err != nil {
		return nil, err
	}
	issues := domain.CheckSheetPreflight(sheet, opts)
	if issues == nil {
		issues = []domain.PreflightIssue{}
	}
	return issues, nil
}

// WriteSheet validates, pre-flight checks, and writes a new sheet version.
func (s *ProjectsService) WriteSheet(ctx context.Context, actor domain.Actor, repoID int64, in SheetWriteInput) (ProjectView, error) {
	repo, _, err := s.loadOwnerRepo(ctx, actor, repoID)
	if err != nil {
		return ProjectView{}, err
	}
	presences, err := s.repo.ListPresencesForRepo(ctx, repo.ID)
	if err != nil {
		return ProjectView{}, err
	}
	matches, err := s.sessionMatchesRepo(ctx, actor, repo, presences)
	if err != nil {
		return ProjectView{}, err
	}
	if !matches {
		return ProjectView{}, domain.Forbidden(
			apiv3.CodeNotRepositorySession,
			fmt.Sprintf("This session is not declared on project `%s` and cannot modify its sheet.", repo.DisplayName),
			"Only a session working in this project (or the owner via the interface) can update its sheet.",
		)
	}

	status := strings.ToLower(strings.TrimSpace(in.Status))
	if status == "" {
		status = repo.Status
	}
	sheet := domain.ShowableSheet{
		Title:            strings.TrimSpace(in.Title),
		Mission:          strings.TrimSpace(in.Mission),
		Purpose:          in.Purpose,
		WhatToAsk:        in.WhatToAsk,
		Responsibilities: in.Responsibilities,
		OutOfScope:       in.OutOfScope,
		Status:           status,
	}
	if ref := domain.ValidateSheetFields(sheet, in.References, in.ProjectKey, in.Reason, false); ref != nil {
		return ProjectView{}, ref
	}
	var (
		newCanonicalKey       string
		nextDisplayCandidates []string
	)
	if rawRemote := strings.TrimSpace(in.Remote); rawRemote != "" {
		forgeMap, err := s.forgeAliasMap(ctx, repo.OwnerUserID)
		if err != nil {
			return ProjectView{}, err
		}
		normKey := domain.NormalizeRemote(rawRemote, forgeMap)
		if normKey == "" {
			return ProjectView{}, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"remote must be a valid git remote URL.",
				"Provide a valid git remote URL (e.g. git@host:owner/repo.git or https://host/owner/repo).",
				apiv3.FieldProblem{Name: "remote", Problem: "must be a valid git remote URL"},
			)
		}
		normKey = domain.TruncateRunes(normKey, domain.ProjectCanonicalKeyMax)
		if !strings.EqualFold(normKey, repo.CanonicalKey) {
			newCanonicalKey = normKey
			nextDisplayCandidates = domain.NextDisplayNameCandidatesForRemoteChange(repo.DisplayName, repo.CanonicalKey, newCanonicalKey)
		}
	}
	newName := strings.TrimSpace(in.DisplayName)
	if newName != "" {
		nextDisplayCandidates = nil // a chosen name wins over one derived from the remote
		if ref := domain.CheckNewDisplayName(newName); ref != nil {
			return ProjectView{}, ref
		}
	}
	opts, err := s.preflightOptions(ctx, repo.OwnerUserID, repo)
	if err != nil {
		return ProjectView{}, err
	}
	if issues := domain.CheckSheetPreflight(sheet, opts); len(issues) > 0 {
		return ProjectView{}, domain.PreflightRefusal(issues)
	}

	if in.BaseVersion != nil && *in.BaseVersion != repo.CurrentVersion {
		return ProjectView{}, domain.Conflict(
			apiv3.CodeStaleVersion,
			fmt.Sprintf("Sheet version conflict: expected %d, current is %d.", *in.BaseVersion, repo.CurrentVersion),
			"Reload the project sheet and retry with the latest base_version.",
		)
	}

	now := s.clock.Now().UTC()
	authorKind := "agent"
	if actor.Kind == domain.ActorOperator {
		authorKind = "human"
	}
	var authorAgentID, authorSessionID *int64
	if actor.AgentID > 0 {
		id := actor.AgentID
		authorAgentID = &id
	}
	if actor.SessionID > 0 {
		id := actor.SessionID
		authorSessionID = &id
	}

	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		if newCanonicalKey != "" {
			if err := s.repo.PromoteRepositoryCanonicalKey(txCtx, repo.OwnerUserID, repo.ID, newCanonicalKey, repo.CanonicalKey, now); err != nil {
				if errors.Is(err, domain.ErrConflict) {
					return domain.Conflict(
						apiv3.CodeRepositoryExists,
						fmt.Sprintf("A project with key `%s` already exists.", newCanonicalKey),
						"Use the existing project or merge duplicates via POST /api/v3/projects/same.",
					)
				}
				return err
			}
			if len(nextDisplayCandidates) > 0 {
				if _, _, err := s.repo.UpdateRepositoryDisplayNameIfAvailable(txCtx, repo.OwnerUserID, repo.ID, nextDisplayCandidates, now); err != nil {
					return err
				}
			}
		}
		if newName != "" && newName != repo.DisplayName {
			_, renamed, err := s.repo.UpdateRepositoryDisplayNameIfAvailable(txCtx, repo.OwnerUserID, repo.ID, []string{newName}, now)
			if err != nil && !errors.Is(err, domain.ErrConflict) {
				return err
			}
			if !renamed {
				return domain.Conflict(
					apiv3.CodeDisplayNameTaken,
					fmt.Sprintf("A project named `%s` already exists.", newName),
					"Choose a different display_name.",
				)
			}
		}
		var prev *domain.RepositorySheetVersion
		if repo.CurrentVersion > 0 {
			if p, err := s.repo.GetSheetVersion(txCtx, repo.ID, repo.CurrentVersion); err == nil {
				prev = &p
			}
		}
		nextVersion := repo.CurrentVersion + 1
		created, err := s.repo.CreateSheetVersion(txCtx, domain.RepositorySheetVersion{
			RepositoryID:     repo.ID,
			Version:          nextVersion,
			Title:            sheet.Title,
			Mission:          sheet.Mission,
			Purpose:          sheet.Purpose,
			WhatToAsk:        sheet.WhatToAsk,
			Responsibilities: sheet.Responsibilities,
			OutOfScope:       sheet.OutOfScope,
			Status:           status,
			References:       in.References,
			ProjectKey:       in.ProjectKey,
			AuthorKind:       authorKind,
			AuthorLabel:      actorAuthorLabel(actor),
			AuthorAgentID:    authorAgentID,
			AuthorSessionID:  authorSessionID,
			AuthorMachine:    actor.MachineName,
			Reason:           strings.TrimSpace(in.Reason),
			PreflightOK:      true,
			PreflightIssues:  []domain.PreflightIssue{},
			CreatedAt:        now,
		})
		if err != nil {
			return err
		}
		if err := s.repo.UpdateRepositorySheetMeta(txCtx, repo.ID, nextVersion, status, true, now); err != nil {
			return err
		}
		var supersede []string // nil resolves every open alert (a human edit settles them all)
		if authorKind != "human" {
			supersede = []string{"dispute_unanswered"}
		}
		if _, err := s.repo.ResolveOpenAlertsForRepo(txCtx, repo.ID, actorAuthorLabel(actor), "superseded", supersede, now); err != nil {
			return err
		}
		if _, err := s.repo.ResolveOpenDriftsForRepo(txCtx, repo.ID, actorAuthorLabel(actor), "sheet_updated", now); err != nil {
			return err
		}
		if alert := domain.DetectEditAlert(prev, created, now); alert != nil {
			alert.OwnerUserID = repo.OwnerUserID
			if _, err := s.repo.CreateAlert(txCtx, *alert); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return ProjectView{}, err
	}
	updated, err := s.repo.GetRepository(ctx, repo.ID)
	if err != nil {
		return ProjectView{}, err
	}
	return s.hydrateSingle(ctx, updated, true)
}

// VerifySheet marks a repository sheet as verified and resolves open drifts.
func (s *ProjectsService) VerifySheet(ctx context.Context, actor domain.Actor, repoID int64) (ProjectView, error) {
	repo, _, err := s.loadOwnerRepo(ctx, actor, repoID)
	if err != nil {
		return ProjectView{}, err
	}
	presences, err := s.repo.ListPresencesForRepo(ctx, repo.ID)
	if err != nil {
		return ProjectView{}, err
	}
	matches, err := s.sessionMatchesRepo(ctx, actor, repo, presences)
	if err != nil {
		return ProjectView{}, err
	}
	if !matches {
		return ProjectView{}, domain.Forbidden(
			apiv3.CodeNotRepositorySession,
			fmt.Sprintf("This session is not declared on project `%s` and cannot verify its sheet.", repo.DisplayName),
			"Verify the sheet from a session working in this project or from the web interface.",
		)
	}
	if repo.CurrentVersion <= 0 {
		return ProjectView{}, domain.Conflict(
			apiv3.CodeNoVersion,
			fmt.Sprintf("Project `%s` has no sheet to verify yet.", repo.DisplayName),
			"Write a first sheet version before verifying it.",
		)
	}
	now := s.clock.Now().UTC()
	label := actorAuthorLabel(actor)
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		if err := s.repo.VerifyRepository(txCtx, repo.ID, label, now); err != nil {
			return err
		}
		_, err := s.repo.ResolveOpenDriftsForRepo(txCtx, repo.ID, label, "verified", now)
		return err
	})
	if err != nil {
		return ProjectView{}, err
	}
	updated, err := s.repo.GetRepository(ctx, repo.ID)
	if err != nil {
		return ProjectView{}, err
	}
	return s.hydrateSingle(ctx, updated, true)
}

// DisputeSheet marks a repository sheet as disputed with a mandatory reason.
func (s *ProjectsService) DisputeSheet(ctx context.Context, actor domain.Actor, repoID int64, reason string) (ProjectView, error) {
	repo, _, err := s.loadOwnerRepo(ctx, actor, repoID)
	if err != nil {
		return ProjectView{}, err
	}
	cleanReason := strings.TrimSpace(reason)
	if cleanReason == "" || len(cleanReason) > domain.ProjectReasonMax {
		return ProjectView{}, domain.InvalidInput(
			apiv3.CodeReasonRequired,
			fmt.Sprintf("Dispute reason must be 1 to %d characters.", domain.ProjectReasonMax),
			"Provide a concise reason for disputing the sheet.",
			apiv3.FieldProblem{Name: "reason", Problem: fmt.Sprintf("1 to %d characters", domain.ProjectReasonMax)},
		)
	}
	now := s.clock.Now().UTC()
	if err := s.repo.MarkRepository(ctx, repo.ID, "disputed", cleanReason, actorAuthorLabel(actor), now); err != nil {
		return ProjectView{}, err
	}
	updated, err := s.repo.GetRepository(ctx, repo.ID)
	if err != nil {
		return ProjectView{}, err
	}
	return s.hydrateSingle(ctx, updated, true)
}

// ListVersions lists all sheet versions of a repository.
func (s *ProjectsService) ListVersions(ctx context.Context, actor domain.Actor, repoID int64) ([]domain.RepositorySheetVersion, error) {
	repo, _, err := s.loadOwnerRepo(ctx, actor, repoID)
	if err != nil {
		return nil, err
	}
	return s.repo.ListSheetVersions(ctx, repo.ID)
}

// GetVersion returns one sheet version of a repository.
func (s *ProjectsService) GetVersion(ctx context.Context, actor domain.Actor, repoID int64, version int) (domain.RepositorySheetVersion, error) {
	repo, _, err := s.loadOwnerRepo(ctx, actor, repoID)
	if err != nil {
		return domain.RepositorySheetVersion{}, err
	}
	v, err := s.repo.GetSheetVersion(ctx, repo.ID, version)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.RepositorySheetVersion{}, domain.NotFound(
				apiv3.CodeNotFound,
				fmt.Sprintf("Version %d not found for project %d.", version, repo.ID),
				"List available versions with GET /api/v3/projects/{repo_id}/versions.",
			)
		}
		return domain.RepositorySheetVersion{}, err
	}
	return v, nil
}

// RestoreVersion restores an older sheet version as a new version (operator only).
func (s *ProjectsService) RestoreVersion(ctx context.Context, actor domain.Actor, repoID int64, version int, reason string) (ProjectView, error) {
	return s.restoreVersion(ctx, actor, repoID, version, reason, true)
}

func (s *ProjectsService) restoreVersion(ctx context.Context, actor domain.Actor, repoID int64, version int, reason string, resolveAlerts bool) (ProjectView, error) {
	if ref := domain.CheckHumanOperatorOnly(actor, apiv3.CodeNotOperator, "Only the human operator can restore a previous sheet version.", "Use the web interface to restore a sheet version."); ref != nil {
		return ProjectView{}, ref
	}
	repo, _, err := s.loadOwnerRepo(ctx, actor, repoID)
	if err != nil {
		return ProjectView{}, err
	}
	oldVer, err := s.repo.GetSheetVersion(ctx, repo.ID, version)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return ProjectView{}, domain.NotFound(apiv3.CodeNotFound, "Sheet version not found.", "Check the version number.")
		}
		return ProjectView{}, err
	}
	opts, err := s.preflightOptions(ctx, repo.OwnerUserID, repo)
	if err != nil {
		return ProjectView{}, err
	}
	issues := domain.CheckSheetPreflight(domain.ProjectShowableSheet(&oldVer), opts)
	if issues == nil {
		issues = []domain.PreflightIssue{}
	}
	preflightOK := len(issues) == 0 && strings.TrimSpace(oldVer.Title) != ""
	now := s.clock.Now().UTC()
	label := actorAuthorLabel(actor)
	note := strings.TrimSpace(reason)
	if note == "" {
		note = fmt.Sprintf("Restored from v%d", version)
	}
	restoredFrom := oldVer.Version
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		nextVer := repo.CurrentVersion + 1
		if _, err := s.repo.CreateSheetVersion(txCtx, domain.RepositorySheetVersion{
			RepositoryID:     repo.ID,
			Version:          nextVer,
			Title:            oldVer.Title,
			Mission:          oldVer.Mission,
			Purpose:          oldVer.Purpose,
			WhatToAsk:        oldVer.WhatToAsk,
			Responsibilities: oldVer.Responsibilities,
			OutOfScope:       oldVer.OutOfScope,
			Status:           oldVer.Status,
			References:       oldVer.References,
			ProjectKey:       oldVer.ProjectKey,
			AuthorKind:       "human",
			AuthorLabel:      label,
			Reason:           note,
			PreflightOK:      preflightOK,
			PreflightIssues:  issues,
			RestoredFrom:     &restoredFrom,
			CreatedAt:        now,
		}); err != nil {
			return err
		}
		if err := s.repo.UpdateRepositorySheetMeta(txCtx, repo.ID, nextVer, oldVer.Status, true, now); err != nil {
			return err
		}
		if !preflightOK {
			markReason := fmt.Sprintf("Restored from v%d with %d pre-flight issue(s) or empty title", version, len(issues))
			if err := s.repo.MarkRepository(txCtx, repo.ID, "to_review", markReason, label, now); err != nil {
				return err
			}
		}
		if resolveAlerts {
			if _, err := s.repo.ResolveOpenAlertsForRepo(txCtx, repo.ID, label, "superseded", nil, now); err != nil {
				return err
			}
		}
		_, err := s.repo.ResolveOpenDriftsForRepo(txCtx, repo.ID, label, "sheet_updated", now)
		return err
	})
	if err != nil {
		return ProjectView{}, err
	}
	updated, err := s.repo.GetRepository(ctx, repo.ID)
	if err != nil {
		return ProjectView{}, err
	}
	return s.hydrateSingle(ctx, updated, true)
}

// UpdateKeys updates a repository's canonical key and aliases (operator only).
func (s *ProjectsService) UpdateKeys(ctx context.Context, actor domain.Actor, repoID int64, canonicalKey string, aliases []string) (ProjectView, error) {
	if ref := domain.CheckHumanOperatorOnly(actor, apiv3.CodeNotOperator, "Only the human operator can edit repository keys.", "Use the web interface to edit keys."); ref != nil {
		return ProjectView{}, ref
	}
	repo, _, err := s.loadOwnerRepo(ctx, actor, repoID)
	if err != nil {
		return ProjectView{}, err
	}
	cleanKey := strings.TrimSpace(canonicalKey)
	if cleanKey == "" || len(cleanKey) > domain.ProjectCanonicalKeyMax {
		return ProjectView{}, domain.InvalidInput(apiv3.CodeInvalidField, "canonical_key is invalid.", "Provide a non-empty canonical key.")
	}
	now := s.clock.Now().UTC()
	var nextDisplayCandidates []string
	if !strings.EqualFold(cleanKey, repo.CanonicalKey) {
		nextDisplayCandidates = domain.NextDisplayNameCandidatesForRemoteChange(repo.DisplayName, repo.CanonicalKey, cleanKey)
	}
	if err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		if err := s.repo.UpdateRepositoryKeys(txCtx, repo.OwnerUserID, repo.ID, cleanKey, aliases, now); err != nil {
			if errors.Is(err, domain.ErrConflict) {
				return domain.Conflict(
					apiv3.CodeRepositoryExists,
					fmt.Sprintf("A project with key `%s` already exists.", cleanKey),
					"Choose a different canonical key or merge the duplicate repositories.",
				)
			}
			return err
		}
		if len(nextDisplayCandidates) > 0 {
			if _, _, err := s.repo.UpdateRepositoryDisplayNameIfAvailable(txCtx, repo.OwnerUserID, repo.ID, nextDisplayCandidates, now); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return ProjectView{}, err
	}
	updated, err := s.repo.GetRepository(ctx, repo.ID)
	if err != nil {
		return ProjectView{}, err
	}
	return s.hydrateSingle(ctx, updated, true)
}

// SetRepositorySpaces replaces a repository's space memberships and all_spaces flag (operator only).
func (s *ProjectsService) SetRepositorySpaces(ctx context.Context, actor domain.Actor, repoID int64, spaces []string, allSpaces bool) (ProjectView, error) {
	if ref := domain.CheckHumanOperatorOnly(actor, apiv3.CodeNotOperator, "Only the human operator can assign spaces to a project.", "Use the web interface to set project spaces."); ref != nil {
		return ProjectView{}, ref
	}
	repo, _, err := s.loadOwnerRepo(ctx, actor, repoID)
	if err != nil {
		return ProjectView{}, err
	}
	clean, ok := domain.NormalizeSpaceKeys(spaces)
	if !ok {
		return ProjectView{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"spaces contains an invalid space key.",
			"Pass space keys returned by GET /api/v3/ui/spaces.",
			apiv3.FieldProblem{Name: "spaces", Problem: "contains an invalid space key"},
		)
	}
	if err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		return s.repo.UpdateRepositorySpaces(txCtx, repo.OwnerUserID, repo.ID, clean, allSpaces, s.clock.Now().UTC())
	}); err != nil {
		return ProjectView{}, err
	}
	updated, err := s.repo.GetRepository(ctx, repo.ID)
	if err != nil {
		return ProjectView{}, err
	}
	return s.hydrateSingle(ctx, updated, true)
}

// SetClientZDR says whether a project works for a client who requires zero data
// retention (operator only).
func (s *ProjectsService) SetClientZDR(ctx context.Context, actor domain.Actor, repoID int64, clientZDR bool) (ProjectView, error) {
	if ref := domain.CheckHumanOperatorOnly(actor, apiv3.CodeNotOperator, "Only the human operator can mark a project as working for a client under zero data retention.", "Ask the owner of the project to set the mark in the web interface."); ref != nil {
		return ProjectView{}, ref
	}
	repo, _, err := s.loadOwnerRepo(ctx, actor, repoID)
	if err != nil {
		return ProjectView{}, err
	}
	if err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		return s.repo.UpdateRepositoryClientZDR(txCtx, repo.OwnerUserID, repo.ID, clientZDR, s.clock.Now().UTC())
	}); err != nil {
		return ProjectView{}, err
	}
	updated, err := s.repo.GetRepository(ctx, repo.ID)
	if err != nil {
		return ProjectView{}, err
	}
	return s.hydrateSingle(ctx, updated, true)
}

// SetNoSupervised says whether a project refuses the subscriptions a company supervises
// (operator only).
func (s *ProjectsService) SetNoSupervised(ctx context.Context, actor domain.Actor, repoID int64, noSupervised bool) (ProjectView, error) {
	if ref := domain.CheckHumanOperatorOnly(actor, apiv3.CodeNotOperator, "Only the human operator can close a project to supervised subscriptions, or open it again.", "Ask the owner of the project to change the setting in the web interface."); ref != nil {
		return ProjectView{}, ref
	}
	repo, _, err := s.loadOwnerRepo(ctx, actor, repoID)
	if err != nil {
		return ProjectView{}, err
	}
	if err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		return s.repo.UpdateRepositoryNoSupervised(txCtx, repo.OwnerUserID, repo.ID, noSupervised, s.clock.Now().UTC())
	}); err != nil {
		return ProjectView{}, err
	}
	updated, err := s.repo.GetRepository(ctx, repo.ID)
	if err != nil {
		return ProjectView{}, err
	}
	return s.hydrateSingle(ctx, updated, true)
}

// ResolveAlert resolves an open owner review alert (operator only).
func (s *ProjectsService) ResolveAlert(ctx context.Context, actor domain.Actor, alertID int64, action, reason string) (domain.RepositoryAlert, error) {
	if ref := domain.CheckHumanOperatorOnly(actor, apiv3.CodeNotOperator, "Only the human operator can resolve sheet alerts.", "Use the web interface to resolve alerts."); ref != nil {
		return domain.RepositoryAlert{}, ref
	}
	alert, err := s.repo.GetAlert(ctx, alertID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.RepositoryAlert{}, domain.NotFound(apiv3.CodeNotFound, "Alert not found.", "Check the alert identifier.")
		}
		return domain.RepositoryAlert{}, err
	}
	if alert.OwnerUserID != actor.UserID {
		return domain.RepositoryAlert{}, domain.NotFound(apiv3.CodeNotFound, "Alert not found.", "Check the alert identifier.")
	}
	if alert.ResolvedAt != nil {
		return domain.RepositoryAlert{}, domain.Conflict(apiv3.CodeAlreadyResolved, "Alert is already resolved.", "Reload your alerts.")
	}
	act := strings.ToLower(strings.TrimSpace(action))
	var resolution string
	switch act {
	case "keep":
		resolution = "kept"
	case "restore":
		resolution = "restored"
	default:
		return domain.RepositoryAlert{}, domain.InvalidInput(apiv3.CodeInvalidField, "action must be keep or restore.", "Send keep or restore.")
	}
	now := s.clock.Now().UTC()
	if act == "restore" {
		if alert.BaseVersion == nil || alert.Kind == "dispute_unanswered" {
			return domain.RepositoryAlert{}, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"This alert has no previous version to restore.",
				"Use `keep` or edit the project sheet directly.",
			)
		}
		note := strings.TrimSpace(reason)
		if note == "" {
			note = fmt.Sprintf("Restored v%d from review alert", *alert.BaseVersion)
		}
		if _, err := s.restoreVersion(ctx, actor, alert.RepositoryID, *alert.BaseVersion, note, false); err != nil {
			return domain.RepositoryAlert{}, err
		}
		return s.repo.ResolveAlert(ctx, alert.ID, actorAuthorLabel(actor), resolution, now)
	}
	var resolved domain.RepositoryAlert
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var err error
		resolved, err = s.repo.ResolveAlert(txCtx, alert.ID, actorAuthorLabel(actor), resolution, now)
		if err != nil {
			return err
		}
		if alert.Kind == "dispute_unanswered" {
			repo, err := s.repo.GetRepository(txCtx, alert.RepositoryID)
			if err != nil {
				return err
			}
			if repo.Mark == "disputed" {
				return s.repo.ClearRepositoryMark(txCtx, repo.ID, now)
			}
		}
		return nil
	})
	return resolved, err
}

// -- Reversible merges -------------------------------------------------------

// DeclareSame merges two duplicate repositories in the owner's universe reversibly.
func (s *ProjectsService) DeclareSame(ctx context.Context, actor domain.Actor, firstID, secondID int64) (MergeResult, error) {
	if firstID == secondID {
		return MergeResult{}, domain.InvalidInput(apiv3.CodeInvalidField, "Cannot merge a repository with itself.", "Provide two distinct repository IDs.")
	}
	repoA, _, err := s.loadOwnerRepo(ctx, actor, firstID)
	if err != nil {
		return MergeResult{}, err
	}
	repoB, _, err := s.loadOwnerRepo(ctx, actor, secondID)
	if err != nil {
		return MergeResult{}, err
	}
	if repoA.MergedIntoID != nil || repoB.MergedIntoID != nil {
		return MergeResult{}, domain.Conflict(apiv3.CodeAlreadyDecided, "One of the repositories is already merged.", "Unmerge it first if needed.")
	}

	var verA, verB *domain.RepositorySheetVersion
	if repoA.CurrentVersion > 0 {
		if v, err := s.repo.GetSheetVersion(ctx, repoA.ID, repoA.CurrentVersion); err == nil {
			verA = &v
		}
	}
	if repoB.CurrentVersion > 0 {
		if v, err := s.repo.GetSheetVersion(ctx, repoB.ID, repoB.CurrentVersion); err == nil {
			verB = &v
		}
	}
	target, source := domain.ChooseMergeTarget(repoA, verA, repoB, verB)
	now := s.clock.Now().UTC()

	var merge domain.RepositoryMerge
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var err error
		merge, err = s.repo.MergeRepositories(txCtx, actor.UserID, target.ID, source.ID, actorAuthorLabel(actor), now)
		if err != nil {
			return err
		}
		// The absorbed repository no longer owns review items: close them with the merge.
		label := actorAuthorLabel(actor)
		if _, err := s.repo.ResolveOpenAlertsForRepo(txCtx, source.ID, label, "superseded", nil, now); err != nil {
			return err
		}
		_, err = s.repo.ResolveOpenDriftsForRepo(txCtx, source.ID, label, "superseded", now)
		return err
	})
	if err != nil {
		return MergeResult{}, err
	}
	tRepo, err := s.repo.GetRepository(ctx, target.ID)
	if err != nil {
		return MergeResult{}, err
	}
	sRepo, err := s.repo.GetRepository(ctx, source.ID)
	if err != nil {
		return MergeResult{}, err
	}
	tView, err := s.hydrateSingle(ctx, tRepo, false)
	if err != nil {
		return MergeResult{}, err
	}
	sView, err := s.hydrateSingle(ctx, sRepo, false)
	if err != nil {
		return MergeResult{}, err
	}
	return MergeResult{Merge: merge, Target: tView, Source: sView}, nil
}

// UnmergeProject reverses the latest merge of a previously merged repository.
func (s *ProjectsService) UnmergeProject(ctx context.Context, actor domain.Actor, repoID int64) (MergeResult, error) {
	repo, _, err := s.loadOwnerRepo(ctx, actor, repoID)
	if err != nil {
		return MergeResult{}, err
	}
	if repo.MergedIntoID == nil {
		return MergeResult{}, domain.Conflict(apiv3.CodeInvalidField, "This repository is not currently merged.", "Specify the ID of a merged repository.")
	}
	now := s.clock.Now().UTC()
	var merge domain.RepositoryMerge
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var err error
		merge, err = s.repo.UnmergeRepository(txCtx, actor.UserID, repo.ID, actorAuthorLabel(actor), now)
		return err
	})
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return MergeResult{}, domain.NotFound(apiv3.CodeNotFound, "No active merge found for this repository.", "Check the repository merge state.")
		}
		if errors.Is(err, domain.ErrConflict) {
			return MergeResult{}, domain.Conflict(
				apiv3.CodeRepositoryExists,
				"Cannot unmerge: the target repository currently uses this project's original display name or primary remote.",
				"Rename the target repository or change its primary remote, then retry unmerge.",
			)
		}
		return MergeResult{}, err
	}
	tRepo, err := s.repo.GetRepository(ctx, merge.TargetRepositoryID)
	if err != nil {
		return MergeResult{}, err
	}
	sRepo, err := s.repo.GetRepository(ctx, merge.SourceRepositoryID)
	if err != nil {
		return MergeResult{}, err
	}
	tView, err := s.hydrateSingle(ctx, tRepo, false)
	if err != nil {
		return MergeResult{}, err
	}
	sView, err := s.hydrateSingle(ctx, sRepo, false)
	if err != nil {
		return MergeResult{}, err
	}
	return MergeResult{Merge: merge, Target: tView, Source: sView}, nil
}

// -- Presences & collector drifts --------------------------------------------

// WritePresence writes declared presence for a repository on a machine.
func (s *ProjectsService) WritePresence(ctx context.Context, actor domain.Actor, repoID int64, machineName, path, role string) (ProjectView, error) {
	repo, _, err := s.loadOwnerRepo(ctx, actor, repoID)
	if err != nil {
		return ProjectView{}, err
	}
	if actor.Kind != domain.ActorOperator && !strings.EqualFold(actor.MachineName, machineName) {
		return ProjectView{}, domain.Forbidden(
			apiv3.CodeOtherMachine,
			fmt.Sprintf("A session on `%s` cannot write declared presence for `%s`.", actor.MachineName, machineName),
			fmt.Sprintf("Declare presence from a session running on `%s`.", machineName),
		)
	}
	cleanPath := strings.TrimSpace(path)
	if cleanPath == "" || len(cleanPath) > domain.ProjectPathMax {
		return ProjectView{}, domain.InvalidInput(apiv3.CodeInvalidField, "path is required.", "Provide a valid filesystem path.")
	}
	m, err := s.repo.FindMachineByName(ctx, repo.OwnerUserID, machineName)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return ProjectView{}, domain.NotFound(apiv3.CodeNoMachine, fmt.Sprintf("Unknown machine `%s`.", machineName), "Verify the machine name.")
		}
		return ProjectView{}, err
	}
	if _, err := s.repo.UpsertPresence(ctx, domain.RepositoryPresence{
		RepositoryID: repo.ID,
		MachineID:    m.ID,
		Path:         cleanPath,
		Role:         strings.TrimSpace(role),
		UpdatedAt:    s.clock.Now().UTC(),
		UpdatedBy:    actorAuthorLabel(actor),
	}); err != nil {
		return ProjectView{}, err
	}
	return s.hydrateSingle(ctx, repo, false)
}

// WriteMeasuredPresence stores collector-measured host metadata for a repository presence.
func (s *ProjectsService) WriteMeasuredPresence(ctx context.Context, actor domain.Actor, repoID int64, machineName string, in MeasuredPresenceInput) (ProjectView, error) {
	if ref := domain.CheckCollectorOnly(actor); ref != nil {
		return ProjectView{}, ref
	}
	repo, _, err := s.loadOwnerRepo(ctx, actor, repoID)
	if err != nil {
		return ProjectView{}, err
	}
	if !strings.EqualFold(actor.MachineName, machineName) {
		return ProjectView{}, domain.Forbidden(
			apiv3.CodeOtherMachine,
			fmt.Sprintf("Machine `%s` cannot write measured presence for `%s`.", actor.MachineName, machineName),
			fmt.Sprintf("Push measured presence using the token of `%s`.", machineName),
		)
	}
	m, err := s.repo.FindMachineByName(ctx, repo.OwnerUserID, machineName)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return ProjectView{}, domain.NotFound(apiv3.CodeNoMachine, fmt.Sprintf("Unknown machine `%s`.", machineName), "Verify the machine name.")
		}
		return ProjectView{}, err
	}
	norm, ref := domain.NormalizeMeasuredPresence(domain.MeasuredPresence{
		SystemdUnits:  in.SystemdUnits,
		Timers:        in.Timers,
		K3sNamespaces: in.K3sNamespaces,
		Ports:         in.Ports,
		Domains:       in.Domains,
	})
	if ref != nil {
		return ProjectView{}, ref
	}
	now := s.clock.Now().UTC()
	measuredAt := now
	if raw := strings.TrimSpace(in.MeasuredAt); raw != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, raw); err == nil {
			measuredAt = parsed.UTC()
		} else if parsed, err := time.Parse(time.RFC3339, raw); err == nil {
			measuredAt = parsed.UTC()
		}
	}
	if _, err := s.repo.UpsertMeasuredPresence(ctx, repo.ID, m.ID, in.Path, norm, measuredAt, actor.MachineName, now); err != nil {
		return ProjectView{}, err
	}
	return s.hydrateSingle(ctx, repo, false)
}

// PushDrifts records a batch of collector-detected machine drifts.
func (s *ProjectsService) PushDrifts(ctx context.Context, actor domain.Actor, in PushDriftsInput) (PushDriftsResult, error) {
	if ref := domain.CheckCollectorOnly(actor); ref != nil {
		return PushDriftsResult{}, ref
	}
	if len(in.Drifts) > domain.DriftBatchMax {
		return PushDriftsResult{}, domain.InvalidInput(apiv3.CodeInvalidField, fmt.Sprintf("At most %d drifts per batch.", domain.DriftBatchMax), "Split the batch.")
	}
	targetMachine := strings.TrimSpace(in.Machine)
	if targetMachine == "" {
		targetMachine = actor.MachineName
	}
	if !strings.EqualFold(actor.MachineName, targetMachine) {
		return PushDriftsResult{}, domain.Forbidden(
			apiv3.CodeOtherMachine,
			fmt.Sprintf("Machine `%s` cannot push drifts for `%s`.", actor.MachineName, targetMachine),
			"Push drifts from the machine itself.",
		)
	}
	m, err := s.repo.FindMachineByName(ctx, actor.UserID, targetMachine)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return PushDriftsResult{}, domain.NotFound(apiv3.CodeNoMachine, fmt.Sprintf("Unknown machine `%s`.", targetMachine), "Verify the machine name.")
		}
		return PushDriftsResult{}, err
	}

	now := s.clock.Now().UTC()
	forgeMap, err := s.forgeAliasMap(ctx, actor.UserID)
	if err != nil {
		return PushDriftsResult{}, err
	}
	res := PushDriftsResult{Machine: m.Name, Items: make([]PushDriftItem, 0, len(in.Drifts))}
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		for idx, item := range in.Drifts {
			hasTarget := (item.RepositoryID != nil && *item.RepositoryID > 0) ||
				strings.TrimSpace(item.DisplayName) != "" || strings.TrimSpace(item.CanonicalKey) != "" || strings.TrimSpace(item.Path) != ""
			if !hasTarget {
				return domain.InvalidInput(apiv3.CodeInvalidField,
					fmt.Sprintf("drifts[%d] must identify a project via repository_id, display_name, canonical_key, or path.", idx),
					"Provide at least one project identifier on each drift entry.")
			}
			norm, ref := domain.NormalizeDriftItem(item, now)
			if ref != nil {
				return ref
			}
			repo, found, err := s.resolveCollectorTarget(txCtx, actor.UserID, m.ID, forgeMap, item)
			if err != nil {
				return err
			}
			if !found {
				res.Ignored++
				res.Items = append(res.Items, PushDriftItem{Status: "ignored", Fingerprint: norm.Fingerprint})
				continue
			}
			norm.OwnerUserID = actor.UserID
			norm.RepositoryID = repo.ID
			norm.MachineID = m.ID
			norm.CreatedAt = now
			saved, isNew, err := s.repo.InsertDriftIfNew(txCtx, norm)
			if err != nil {
				return err
			}
			status := "deduplicated"
			if isNew {
				res.Created++
				status = "created"
			} else {
				res.Deduplicated++
			}
			res.Items = append(res.Items, PushDriftItem{Status: status, Fingerprint: saved.Fingerprint, Drift: &saved, DisplayName: repo.DisplayName})
		}
		return nil
	})
	if err != nil {
		return PushDriftsResult{}, err
	}
	return res, nil
}

// PushDriftsResult summarizes a pushed drift batch.
type PushDriftsResult struct {
	Machine      string
	Created      int
	Deduplicated int
	Ignored      int
	Items        []PushDriftItem
}

// PushDriftItem is the outcome of one pushed drift.
type PushDriftItem struct {
	Status      string
	Fingerprint string
	DisplayName string
	Drift       *domain.RepositoryDrift
}

// resolveCollectorTarget finds the active repository a collector drift refers to.
// An unknown target is reported as not found (never an error) so one unknown repository
// does not abort the batch.
func (s *ProjectsService) resolveCollectorTarget(ctx context.Context, ownerID, machineID int64, forgeMap map[string]string, item domain.DriftInput) (domain.Repository, bool, error) {
	active := func(r domain.Repository) (domain.Repository, bool, error) {
		r, err := s.resolveActiveRepository(ctx, r)
		return r, err == nil, err
	}
	if item.RepositoryID != nil && *item.RepositoryID > 0 {
		repo, err := s.repo.GetRepository(ctx, *item.RepositoryID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.Repository{}, false, nil
			}
			return domain.Repository{}, false, err
		}
		if repo.OwnerUserID != ownerID {
			return domain.Repository{}, false, nil
		}
		return active(repo)
	}
	if name := strings.TrimSpace(item.DisplayName); name != "" {
		if repo, ok, err := s.repo.GetRepositoryByName(ctx, ownerID, name); err != nil {
			return domain.Repository{}, false, err
		} else if ok {
			return repo, true, nil
		}
	}
	if raw := strings.TrimSpace(item.CanonicalKey); raw != "" {
		key := domain.NormalizeRemote(raw, forgeMap)
		if key == "" {
			key = raw
		}
		if repo, ok, err := s.repo.GetRepositoryByCanonicalKey(ctx, ownerID, key); err != nil {
			return domain.Repository{}, false, err
		} else if ok {
			return active(repo)
		}
	}
	if path := strings.TrimSpace(item.Path); path != "" {
		if repo, ok, err := s.repo.GetRepositoryByPresencePath(ctx, ownerID, machineID, path); err != nil {
			return domain.Repository{}, false, err
		} else if ok {
			return active(repo)
		}
	}
	return domain.Repository{}, false, nil
}

// -- Thread sheet isolation --------------------------------------------------

// ListThreadSheets lists repository sheets for a thread.
// Strictly returns zero sheets for guests (ActorGateway), liaisons, or non-owners.
func (s *ProjectsService) ListThreadSheets(ctx context.Context, actor domain.Actor, threadID int64, isOperatorUI bool) (ThreadSheetsView, error) {
	// Guests and unauthenticated actors NEVER receive any directory sheet, and must not
	// be able to probe thread existence across the instance.
	if actor.Kind == domain.ActorGateway || actor.UserID <= 0 {
		return ThreadSheetsView{ThreadID: threadID, Items: []ThreadSheetItem{}, Count: 0}, nil
	}
	scope, err := s.repo.GetThreadScope(ctx, threadID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return ThreadSheetsView{}, domain.NotFound(apiv3.CodeNotFound, fmt.Sprintf("Thread %d was not found.", threadID), "Check the thread identifier.")
		}
		return ThreadSheetsView{}, err
	}

	// Liaison sessions NEVER receive any directory sheet.
	liaison, err := s.isLiaison(ctx, actor)
	if err != nil {
		return ThreadSheetsView{}, err
	}
	if liaison {
		return ThreadSheetsView{ThreadID: threadID, Items: []ThreadSheetItem{}, Count: 0}, nil
	}
	if !isOperatorUI && scope.OwnerUserID != nil && *scope.OwnerUserID != actor.UserID {
		return ThreadSheetsView{ThreadID: threadID, Items: []ThreadSheetItem{}, Count: 0}, nil
	}

	now := s.clock.Now().UTC()
	participants, err := s.repo.ListThreadParticipantInfo(ctx, threadID)
	if err != nil {
		return ThreadSheetsView{}, err
	}
	activeGateways, err := s.repo.ListActiveGatewaysForThread(ctx, threadID, now)
	if err != nil {
		return ThreadSheetsView{}, err
	}
	visMap, err := s.repo.ListThreadSheetVisibility(ctx, threadID)
	if err != nil {
		return ThreadSheetsView{}, err
	}

	distinctOwners := make(map[int64]struct{})
	for _, p := range participants {
		if p.OwnerUserID != nil {
			distinctOwners[*p.OwnerUserID] = struct{}{}
		}
	}
	hasThirdParty := len(activeGateways) > 0 || scope.Scope == "team" || len(distinctOwners) > 1
	agentOpenedGW := false
	for _, gw := range activeGateways {
		if strings.Contains(gw.CreatedBy, "@") && !strings.HasSuffix(strings.ToLower(gw.CreatedBy), "@agora") {
			agentOpenedGW = true
			break
		}
	}

	ownerRepos, err := s.repo.ListRepositories(ctx, actor.UserID, false)
	if err != nil {
		return ThreadSheetsView{}, err
	}
	presMap, err := s.repo.ListPresencesForOwner(ctx, actor.UserID)
	if err != nil {
		return ThreadSheetsView{}, err
	}
	forgeMap, err := s.forgeAliasMap(ctx, actor.UserID)
	if err != nil {
		return ThreadSheetsView{}, err
	}

	type presentEntry struct {
		repo            domain.Repository
		allAddedByAgent bool
	}
	var order []int64
	present := make(map[int64]*presentEntry)

	for _, p := range participants {
		if p.OwnerUserID == nil || *p.OwnerUserID != actor.UserID {
			continue
		}
		switch strings.ToLower(p.AgentType) {
		case "humain", "human", "application", "invite", "guest":
			continue
		}
		matched, err := s.resolveRepoForParticipant(ctx, p, actor.UserID, forgeMap, ownerRepos, presMap)
		if err != nil {
			return ThreadSheetsView{}, err
		}
		if matched == nil {
			continue
		}
		addedByAgent := (p.AddedByType != "" && !strings.EqualFold(p.AddedByType, "human")) ||
			(p.AddedByType == "" && p.ThreadCreatedByType != "" && !strings.EqualFold(p.ThreadCreatedByType, "human"))
		if existing, ok := present[matched.ID]; ok {
			if !addedByAgent {
				existing.allAddedByAgent = false
			}
		} else {
			order = append(order, matched.ID)
			present[matched.ID] = &presentEntry{repo: *matched, allAddedByAgent: addedByAgent}
		}
	}

	items := make([]ThreadSheetItem, 0, len(order))
	for _, rid := range order {
		entry := present[rid]
		var ver *domain.RepositorySheetVersion
		if entry.repo.CurrentVersion > 0 {
			if v, err := s.repo.GetSheetVersion(ctx, rid, entry.repo.CurrentVersion); err == nil {
				ver = &v
			}
		}
		title := ""
		pfOK := false
		if ver != nil {
			title = ver.Title
			pfOK = ver.PreflightOK
		}
		showable := domain.IsShowableOutside(entry.repo.CurrentVersion, pfOK, title, entry.repo.Mark)
		needsApproval := hasThirdParty && (agentOpenedGW || entry.allAddedByAgent)
		explicitState := ""
		var decidedAt *time.Time
		decidedBy := ""
		if vis, ok := visMap[rid]; ok {
			explicitState = vis.State
			t := vis.DecidedAt
			decidedAt = &t
			decidedBy = vis.DecidedBy
		}
		state := domain.ComputeThreadSheetState(showable, explicitState, needsApproval)
		projected := domain.ProjectShowableSheet(ver)

		if isOperatorUI || state == "approved" {
			items = append(items, ThreadSheetItem{
				RepositoryID:       rid,
				DisplayName:        entry.repo.DisplayName,
				State:              state,
				CanManage:          isOperatorUI,
				ShowableOutside:    showable,
				NeedsHumanApproval: needsApproval,
				DecidedAt:          decidedAt,
				DecidedBy:          decidedBy,
				Sheet:              projected,
			})
		}
	}

	out := ThreadSheetsView{
		ThreadID:   threadID,
		Items:      items,
		Count:      len(items),
		OperatorUI: isOperatorUI,
	}
	if isOperatorUI {
		out.SharedWithThirdParty = &hasThirdParty
	}
	return out, nil
}

// SetThreadSheetVisibility lets the human operator approve or hide a sheet in a thread.
func (s *ProjectsService) SetThreadSheetVisibility(ctx context.Context, actor domain.Actor, threadID, repoID int64, action string) (domain.ThreadSheetVisibility, error) {
	if ref := domain.CheckHumanOperatorOnly(actor, apiv3.CodeNotOperator, "Only the human operator can manage thread sheet visibility.", "Use the web interface to approve or hide sheets."); ref != nil {
		return domain.ThreadSheetVisibility{}, ref
	}
	state, ref := domain.NormalizeThreadSheetAction(action)
	if ref != nil {
		return domain.ThreadSheetVisibility{}, ref
	}
	scope, err := s.repo.GetThreadScope(ctx, threadID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.ThreadSheetVisibility{}, domain.NotFound(apiv3.CodeNotFound, "Thread not found.", "Check the thread identifier.")
		}
		return domain.ThreadSheetVisibility{}, err
	}
	if scope.OwnerUserID != nil && *scope.OwnerUserID != actor.UserID && !actor.CanAdmin() {
		return domain.ThreadSheetVisibility{}, domain.NotFound(apiv3.CodeNotFound, "Thread not found.", "Check the thread identifier.")
	}
	repo, _, err := s.loadOwnerRepo(ctx, actor, repoID)
	if err != nil {
		return domain.ThreadSheetVisibility{}, err
	}
	return s.repo.UpsertThreadSheetVisibility(ctx, domain.ThreadSheetVisibility{
		ThreadID:     threadID,
		RepositoryID: repo.ID,
		OwnerUserID:  actor.UserID,
		State:        state,
		DecidedAt:    s.clock.Now().UTC(),
		DecidedBy:    actorAuthorLabel(actor),
	})
}

// -- Published services ------------------------------------------------------

// ListServices lists the owner's services (draft, published, withdrawn).
func (s *ProjectsService) ListServices(ctx context.Context, actor domain.Actor, repoID *int64, state string) ([]domain.PublishedService, error) {
	state = strings.ToLower(strings.TrimSpace(state))
	if state != "" && !domain.ValidServiceStates[state] {
		return nil, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"state must be one of draft, published, withdrawn.",
			"Filter by draft, published, or withdrawn.",
			apiv3.FieldProblem{Name: "state", Problem: "invalid"},
		)
	}
	if actor.Kind == domain.ActorGateway {
		return []domain.PublishedService{}, nil
	}
	liaison, err := s.isLiaison(ctx, actor)
	if err != nil {
		return nil, err
	}
	now := s.clock.Now().UTC()
	if liaison {
		if state != "" && state != "published" {
			return []domain.PublishedService{}, nil
		}
		teamTargets, linkTargets, err := s.repo.ListLiaisonAudiences(ctx, actor.SessionID, now)
		if err != nil {
			return nil, err
		}
		rows, err := s.repo.ListPublishedServicesForAudiences(ctx, teamTargets, linkTargets, 0)
		if err != nil {
			return nil, err
		}
		out := make([]domain.PublishedService, 0, len(rows))
		for _, r := range rows {
			out = append(out, domain.ProjectExternalService(r))
		}
		return out, nil
	}
	if actor.UserID <= 0 {
		return []domain.PublishedService{}, nil
	}
	own, err := s.repo.ListPublishedServices(ctx, actor.UserID, repoID, state)
	if err != nil {
		return nil, err
	}
	out := append([]domain.PublishedService{}, own...)
	if repoID == nil && (state == "" || state == "published") {
		teams, err := s.repo.ListUserTeams(ctx, actor.UserID)
		if err != nil {
			return nil, err
		}
		var targets []string
		for _, t := range teams {
			targets = append(targets, strconv.FormatInt(t.ID, 10))
			if t.Name != "" {
				targets = append(targets, t.Name)
			}
		}
		ext, err := s.repo.ListPublishedServicesForAudiences(ctx, targets, nil, actor.UserID)
		if err != nil {
			return nil, err
		}
		for _, r := range ext {
			out = append(out, domain.ProjectExternalService(r))
		}
	}
	return out, nil
}

// CreateServiceDraft creates a new service in draft state.
func (s *ProjectsService) CreateServiceDraft(ctx context.Context, actor domain.Actor, in CreateServiceInput) (domain.PublishedService, error) {
	repo, _, err := s.loadOwnerRepo(ctx, actor, in.RepositoryID)
	if err != nil {
		return domain.PublishedService{}, err
	}
	name, desc, kind, target, ref := domain.ValidateServiceFields(in.PublicName, in.Description, in.AudienceKind, in.AudienceTarget)
	if ref != nil {
		return domain.PublishedService{}, ref
	}
	return s.repo.CreatePublishedService(ctx, domain.PublishedService{
		OwnerUserID:    actor.UserID,
		RepositoryID:   repo.ID,
		PublicName:     name,
		Description:    desc,
		AudienceKind:   kind,
		AudienceTarget: target,
		State:          "draft",
		CreatedAt:      s.clock.Now().UTC(),
		CreatedBy:      actorAuthorLabel(actor),
	})
}

// PublishService lets only the human operator publish, withdraw, or update audience of a service.
func (s *ProjectsService) PublishService(ctx context.Context, actor domain.Actor, serviceID int64, in PublishServiceInput) (domain.PublishedService, error) {
	if ref := domain.CheckHumanOperatorOnly(
		actor,
		apiv3.CodeNotOperator,
		"Only the human operator through the interface can publish or withdraw a service.",
		"Use the web interface to publish, change audience, or withdraw this service.",
	); ref != nil {
		return domain.PublishedService{}, ref
	}
	act, ref := domain.NormalizeServicePublishAction(in.Action)
	if ref != nil {
		return domain.PublishedService{}, ref
	}
	svc, err := s.repo.GetPublishedService(ctx, serviceID)
	if err != nil || svc.OwnerUserID != actor.UserID {
		if err == nil || errors.Is(err, domain.ErrNotFound) {
			return domain.PublishedService{}, domain.NotFound(apiv3.CodeNotFound, "Service not found.", "Check the service identifier.")
		}
		return domain.PublishedService{}, err
	}

	pubName := svc.PublicName
	if in.PublicName != nil {
		pubName = *in.PublicName
	}
	desc := svc.Description
	if in.Description != nil {
		desc = *in.Description
	}
	audKind := svc.AudienceKind
	if in.AudienceKind != nil {
		audKind = *in.AudienceKind
	}
	audTarget := svc.AudienceTarget
	if in.AudienceTarget != nil {
		audTarget = *in.AudienceTarget
	}
	name, cleanDesc, kind, target, ref := domain.ValidateServiceFields(pubName, desc, audKind, audTarget)
	if ref != nil {
		return domain.PublishedService{}, ref
	}

	now := s.clock.Now().UTC()
	svc.PublicName = name
	svc.Description = cleanDesc
	svc.AudienceKind = kind
	svc.AudienceTarget = target
	svc.UpdatedAt = now
	switch act {
	case "publish":
		svc.State = "published"
		svc.PublishedAt = &now
		svc.PublishedBy = actorAuthorLabel(actor)
		svc.WithdrawnAt = nil
		svc.WithdrawnBy = ""
	case "withdraw":
		svc.State = "withdrawn"
		svc.WithdrawnAt = &now
		svc.WithdrawnBy = actorAuthorLabel(actor)
	}
	svc.ExposureAudit = domain.AuditServiceExposure(svc.Exposure, svc.AudienceKind, svc.AudienceTarget)
	return s.repo.UpdatePublishedServiceState(ctx, svc)
}

// ListPublishedServicesForCollector returns published services for the machine exposure collector.
func (s *ProjectsService) ListPublishedServicesForCollector(ctx context.Context, actor domain.Actor) ([]domain.PublishedService, error) {
	if ref := domain.CheckCollectorOnly(actor); ref != nil {
		return nil, ref
	}
	if actor.UserID <= 0 {
		return []domain.PublishedService{}, nil
	}
	return s.repo.ListPublishedServices(ctx, actor.UserID, nil, "published")
}

// WriteServiceExposure records collector-measured exposure and updates the exposure audit.
func (s *ProjectsService) WriteServiceExposure(ctx context.Context, actor domain.Actor, serviceID int64, in ServiceExposureInput) (domain.PublishedService, error) {
	if ref := domain.CheckCollectorOnly(actor); ref != nil {
		return domain.PublishedService{}, ref
	}
	svc, err := s.repo.GetPublishedService(ctx, serviceID)
	if err != nil || svc.OwnerUserID != actor.UserID {
		if err == nil || errors.Is(err, domain.ErrNotFound) {
			return domain.PublishedService{}, domain.NotFound(apiv3.CodeNotFound, "Service not found.", "Check the service identifier.")
		}
		return domain.PublishedService{}, err
	}
	exp, ref := domain.NormalizeExposurePayload(domain.ServiceExposure{
		Public:       in.Public,
		AuthRequired: in.AuthRequired,
		BindScope:    in.BindScope,
		Endpoints:    in.Endpoints,
		Notes:        in.Notes,
	})
	if ref != nil {
		return domain.PublishedService{}, ref
	}
	now := s.clock.Now().UTC()
	measuredAt := now
	if raw := strings.TrimSpace(in.MeasuredAt); raw != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, raw); err == nil {
			measuredAt = parsed.UTC()
		} else if parsed, err := time.Parse(time.RFC3339, raw); err == nil {
			measuredAt = parsed.UTC()
		}
	}
	audit := domain.AuditServiceExposure(&exp, svc.AudienceKind, svc.AudienceTarget)
	return s.repo.UpdatePublishedServiceExposure(ctx, svc.ID, exp, measuredAt, actor.MachineName, audit, now)
}

// -- Repository mandates (human operator only) -------------------------------

// SetMandate grants or replaces a repository mandate (human operator only).
func (s *ProjectsService) SetMandate(ctx context.Context, actor domain.Actor, repoID int64, scope, exceptions string) (ProjectView, error) {
	if ref := domain.CheckHumanOperatorOnly(
		actor,
		apiv3.CodeInterfaceOnly,
		"Only the human owner through the web interface can grant, modify, or revoke a repository mandate.",
		"Manage repository mandates from the Projects screen in the web interface.",
	); ref != nil {
		return ProjectView{}, ref
	}
	repo, _, err := s.loadOwnerRepo(ctx, actor, repoID)
	if err != nil {
		return ProjectView{}, err
	}
	cleanScope, cleanExc, ref := domain.ValidateMandateFields(scope, exceptions)
	if ref != nil {
		return ProjectView{}, ref
	}
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		_, err := s.repo.SetRepositoryMandate(txCtx, domain.RepositoryMandate{
			OwnerUserID:  actor.UserID,
			RepositoryID: repo.ID,
			Scope:        cleanScope,
			Exceptions:   cleanExc,
			GrantedAt:    s.clock.Now().UTC(),
			GrantedBy:    actorAuthorLabel(actor),
		})
		return err
	})
	if err != nil {
		return ProjectView{}, err
	}
	return s.hydrateSingle(ctx, repo, true)
}

// RevokeMandate revokes the active repository mandate (human operator only).
func (s *ProjectsService) RevokeMandate(ctx context.Context, actor domain.Actor, repoID int64) (ProjectView, error) {
	if ref := domain.CheckHumanOperatorOnly(
		actor,
		apiv3.CodeInterfaceOnly,
		"Only the human owner through the web interface can grant, modify, or revoke a repository mandate.",
		"Manage repository mandates from the Projects screen in the web interface.",
	); ref != nil {
		return ProjectView{}, ref
	}
	repo, _, err := s.loadOwnerRepo(ctx, actor, repoID)
	if err != nil {
		return ProjectView{}, err
	}
	_, revoked, err := s.repo.RevokeRepositoryMandate(ctx, repo.ID, actorAuthorLabel(actor), s.clock.Now().UTC())
	if err != nil {
		return ProjectView{}, err
	}
	if !revoked {
		return ProjectView{}, domain.NotFound(apiv3.CodeNotFound, "No active mandate exists for this project.", "Grant a mandate before revoking it.")
	}
	return s.hydrateSingle(ctx, repo, true)
}

// resolveRepoForParticipant resolves the owner's active repository a thread participant works in:
// the session's linked repository, then its normalized remote (through key aliases), then its
// main git root and directory against declared presences, and finally the agent/slug fallback.
func (s *ProjectsService) resolveRepoForParticipant(ctx context.Context, p ports.ThreadParticipantRepoInfo, ownerID int64, forgeMap map[string]string, ownerRepos []domain.Repository, presMap map[int64][]domain.RepositoryPresence) (*domain.Repository, error) {
	if p.SessionRepoID != nil {
		repo, err := s.repo.GetRepository(ctx, *p.SessionRepoID)
		if err == nil && repo.OwnerUserID == ownerID {
			active, err := s.resolveActiveRepository(ctx, repo)
			return &active, err
		}
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return nil, err
		}
	}
	if key := domain.NormalizeRemote(p.SessionRepoRemote, forgeMap); key != "" {
		if repo, ok, err := s.repo.GetRepositoryByCanonicalKey(ctx, ownerID, key); err != nil {
			return nil, err
		} else if ok {
			return &repo, nil
		}
	}
	var cwds []string
	for _, c := range []string{p.SessionRepoRoot, p.SessionCWD} {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		cwds = append(cwds, c)
		if p.MachineID > 0 {
			if repo, ok, err := s.repo.GetRepositoryByPresencePath(ctx, ownerID, p.MachineID, c); err != nil {
				return nil, err
			} else if ok {
				return &repo, nil
			}
		}
	}
	for _, r := range ownerRepos {
		paths := make([]string, 0, len(presMap[r.ID]))
		for _, pr := range presMap[r.ID] {
			if pr.ArchivedAt == nil {
				paths = append(paths, pr.Path)
			}
		}
		if domain.AgentMatchesRepository(p.Repo, cwds, r.DisplayName, paths) {
			cp := r
			return &cp, nil
		}
	}
	return nil, nil
}
