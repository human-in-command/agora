package app

import (
	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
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
