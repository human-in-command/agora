package app

import (
	"context"
	"errors"
	"fmt"
	"sort"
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
		cwd, err := s.repo.GetSessionCWD(ctx, actor.SessionID)
		if err != nil {
			return false, fmt.Errorf("get session cwd: %w", err)
		}
		if cwd != "" {
			cwds = append(cwds, cwd)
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
	otherNames := make([]string, 0, len(repos))
	otherKeys := make([]string, 0, len(repos))
	forgeHosts := make([]string, 0, len(repos))
	for _, r := range repos {
		if r.ID != ownRepo.ID {
			otherNames = append(otherNames, r.DisplayName)
			otherKeys = append(otherKeys, r.CanonicalKey)
		}
		if !strings.HasPrefix(r.CanonicalKey, "local:") {
			if host, _, ok := strings.Cut(r.CanonicalKey, "/"); ok && host != "" {
				forgeHosts = append(forgeHosts, host)
			}
		}
	}
	machineNames := make([]string, 0, len(machines))
	for _, m := range machines {
		machineNames = append(machineNames, m.Name)
	}
	return domain.PreflightOptions{
		OwnDisplayName:    ownRepo.DisplayName,
		OtherDisplayNames: otherNames,
		MachineNames:      machineNames,
		ForgeHosts:        forgeHosts,
		OtherKeys:         otherKeys,
	}, nil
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

	filterStatus := strings.ToLower(strings.TrimSpace(status))
	type scoredView struct {
		score int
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
		var matchedRows []domain.AgentActivityRow
		for _, ar := range activityRows {
			if domain.AgentMatchesRepository(ar.Repo, ar.SessionCWDs, r.DisplayName, paths) {
				matchedRows = append(matchedRows, ar)
			}
		}
		act := domain.ComputeProjectActivity(matchedRows, nil, now)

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

	if strings.TrimSpace(query) != "" {
		sort.Slice(scored, func(i, j int) bool {
			if scored[i].score != scored[j].score {
				return scored[i].score > scored[j].score
			}
			return strings.ToLower(scored[i].view.Repository.DisplayName) < strings.ToLower(scored[j].view.Repository.DisplayName)
		})
	}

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
	canonicalKey := domain.NormalizeRemote(in.Remote, nil)
	if canonicalKey == "" {
		canonicalKey = domain.FallbackRepoKey(machineName, in.Path)
	}
	if canonicalKey == "" {
		canonicalKey = "manual:" + strings.ToLower(displayName)
	}
	if len(canonicalKey) > domain.ProjectCanonicalKeyMax {
		canonicalKey = canonicalKey[:domain.ProjectCanonicalKeyMax]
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
			CreatedAt:    now,
			UpdatedAt:    now,
		})
		if err != nil {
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
				entry.Machines = append(entry.Machines, domain.RepoMachineSummary{Machine: p.MachineName})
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
	now := s.clock.Now().UTC()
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
			AuthorLabel:      actorAuthorLabel(actor),
			Reason:           strings.TrimSpace(reason),
			PreflightOK:      oldVer.PreflightOK,
			PreflightIssues:  oldVer.PreflightIssues,
			RestoredFrom:     &restoredFrom,
			CreatedAt:        now,
		}); err != nil {
			return err
		}
		return s.repo.UpdateRepositorySheetMeta(txCtx, repo.ID, nextVer, oldVer.Status, true, now)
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
	if err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		return s.repo.UpdateRepositoryKeys(txCtx, repo.OwnerUserID, repo.ID, cleanKey, aliases, s.clock.Now().UTC())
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
	if act == "restore" && alert.BaseVersion != nil {
		if _, err := s.RestoreVersion(ctx, actor, alert.RepositoryID, *alert.BaseVersion, reason); err != nil {
			return domain.RepositoryAlert{}, err
		}
	}
	return s.repo.ResolveAlert(ctx, alert.ID, actorAuthorLabel(actor), resolution, s.clock.Now().UTC())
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
	if !actor.MachineIsOperator && !strings.EqualFold(actor.MachineName, machineName) {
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
func (s *ProjectsService) PushDrifts(ctx context.Context, actor domain.Actor, in PushDriftsInput) ([]domain.RepositoryDrift, error) {
	if ref := domain.CheckCollectorOnly(actor); ref != nil {
		return nil, ref
	}
	if len(in.Drifts) > domain.DriftBatchMax {
		return nil, domain.InvalidInput(apiv3.CodeInvalidField, fmt.Sprintf("At most %d drifts per batch.", domain.DriftBatchMax), "Split the batch.")
	}
	targetMachine := strings.TrimSpace(in.Machine)
	if targetMachine == "" {
		targetMachine = actor.MachineName
	}
	if !actor.MachineIsOperator && !strings.EqualFold(actor.MachineName, targetMachine) {
		return nil, domain.Forbidden(
			apiv3.CodeOtherMachine,
			fmt.Sprintf("Machine `%s` cannot push drifts for `%s`.", actor.MachineName, targetMachine),
			"Push drifts from the machine itself.",
		)
	}
	m, err := s.repo.FindMachineByName(ctx, actor.UserID, targetMachine)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, domain.NotFound(apiv3.CodeNoMachine, fmt.Sprintf("Unknown machine `%s`.", targetMachine), "Verify the machine name.")
		}
		return nil, err
	}

	now := s.clock.Now().UTC()
	recorded := make([]domain.RepositoryDrift, 0, len(in.Drifts))
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		for _, item := range in.Drifts {
			norm, ref := domain.NormalizeDriftItem(item, now)
			if ref != nil {
				return ref
			}
			var repoID int64
			if item.RepositoryID != nil && *item.RepositoryID > 0 {
				repo, err := s.repo.GetRepository(txCtx, *item.RepositoryID)
				if err != nil || repo.OwnerUserID != actor.UserID {
					return domain.NeutralProjectNotFound(*item.RepositoryID)
				}
				repoID = repo.ID
			} else if item.CanonicalKey != "" {
				repo, ok, err := s.repo.GetRepositoryByCanonicalKey(txCtx, actor.UserID, item.CanonicalKey)
				if err != nil {
					return err
				}
				if !ok {
					return domain.NeutralProjectNotFound(item.CanonicalKey)
				}
				repoID = repo.ID
			} else if item.DisplayName != "" {
				repo, ok, err := s.repo.GetRepositoryByName(txCtx, actor.UserID, item.DisplayName)
				if err != nil {
					return err
				}
				if !ok {
					return domain.NeutralProjectNotFound(item.DisplayName)
				}
				repoID = repo.ID
			} else {
				return domain.InvalidInput(apiv3.CodeInvalidField, "Each drift must specify repository_id, canonical_key, or display_name.", "Include a repository identifier on each drift.")
			}

			norm.OwnerUserID = actor.UserID
			norm.RepositoryID = repoID
			norm.MachineID = m.ID
			norm.CreatedAt = now
			saved, err := s.repo.UpsertDrift(txCtx, norm)
			if err != nil {
				return err
			}
			recorded = append(recorded, saved)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return recorded, nil
}

// -- Thread sheet isolation --------------------------------------------------

// ListThreadSheets lists repository sheets for a thread.
// Strictly returns zero sheets for guests (ActorGateway), liaisons, or non-owners.
func (s *ProjectsService) ListThreadSheets(ctx context.Context, actor domain.Actor, threadID int64, isOperatorUI bool) (ThreadSheetsView, error) {
	scope, err := s.repo.GetThreadScope(ctx, threadID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return ThreadSheetsView{}, domain.NotFound(apiv3.CodeNotFound, fmt.Sprintf("Thread %d was not found.", threadID), "Check the thread identifier.")
		}
		return ThreadSheetsView{}, err
	}

	// Guests, unauthenticated, or liaison sessions NEVER receive any directory sheet.
	liaison, err := s.isLiaison(ctx, actor)
	if err != nil {
		return ThreadSheetsView{}, err
	}
	if actor.Kind == domain.ActorGateway || actor.UserID <= 0 || liaison {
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
	repoByID := make(map[int64]domain.Repository, len(ownerRepos))
	for _, r := range ownerRepos {
		repoByID[r.ID] = r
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
		var matched *domain.Repository
		if p.SessionRepoID != nil {
			if r, ok := repoByID[*p.SessionRepoID]; ok {
				cp := r
				matched = &cp
			}
		}
		if matched == nil {
			var cwds []string
			if p.SessionCWD != "" {
				cwds = []string{p.SessionCWD}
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
					matched = &cp
					break
				}
			}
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
	if _, err := s.repo.GetThreadScope(ctx, threadID); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.ThreadSheetVisibility{}, domain.NotFound(apiv3.CodeNotFound, "Thread not found.", "Check the thread identifier.")
		}
		return domain.ThreadSheetVisibility{}, err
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
	liaison, err := s.isLiaison(ctx, actor)
	if err != nil {
		return nil, err
	}
	if liaison || actor.UserID <= 0 || actor.Kind == domain.ActorGateway {
		return []domain.PublishedService{}, nil
	}
	return s.repo.ListPublishedServices(ctx, actor.UserID, repoID, strings.ToLower(strings.TrimSpace(state)))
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
