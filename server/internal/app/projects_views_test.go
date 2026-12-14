package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type projectsViewTestClock struct{ now time.Time }

func (c projectsViewTestClock) Now() time.Time { return c.now }

type projectsViewStubRepo struct {
	ports.ProjectsRepository

	liaison, liaisonCalled bool
	liaisonErr             error
	activeAgents           []ports.ProjectActiveAgentRow
	activeAgentsErr        error
	activeAgentsCalled     bool
	mandates               []ports.RepositoryMandateHistoryRow
	mandatesErr            error
	mandatesCalled         bool
	merged                 []ports.RepositoryMergedSourceRow
	mergedErr              error
	mergedCalled           bool
	authors                ports.SheetVersionAuthorsRow
	authorsErr             error
	authorsCalled          bool
	aliases                []ports.ForgeAliasRow
	aliasesErr             error
	aliasesCalled          bool
	machines               []ports.ProjectMachineRow
	machinesErr            error
	keys                   map[int64]string
	keysErr                error
	keysCalled             bool
	diffs                  map[int64][]byte
	diffsErr               error
	diffsCalled            bool
}

func (r *projectsViewStubRepo) IsSessionLiaison(context.Context, int64) (bool, error) {
	r.liaisonCalled = true
	return r.liaison, r.liaisonErr
}
func (r *projectsViewStubRepo) ListProjectActiveAgents(context.Context, string, int64) ([]ports.ProjectActiveAgentRow, error) {
	r.activeAgentsCalled = true
	return r.activeAgents, r.activeAgentsErr
}
func (r *projectsViewStubRepo) ListRepositoryMandateHistory(context.Context, int64, int64) ([]ports.RepositoryMandateHistoryRow, error) {
	r.mandatesCalled = true
	return r.mandates, r.mandatesErr
}
func (r *projectsViewStubRepo) ListRepositoryMergedSources(context.Context, int64, int64) ([]ports.RepositoryMergedSourceRow, error) {
	r.mergedCalled = true
	return r.merged, r.mergedErr
}
func (r *projectsViewStubRepo) GetSheetVersionAuthors(context.Context, int64) (ports.SheetVersionAuthorsRow, error) {
	r.authorsCalled = true
	return r.authors, r.authorsErr
}
func (r *projectsViewStubRepo) ListForgeAliasesByOwner(context.Context, int64) ([]ports.ForgeAliasRow, error) {
	r.aliasesCalled = true
	return r.aliases, r.aliasesErr
}
func (r *projectsViewStubRepo) ListProjectMachines(context.Context, bool, int64) ([]ports.ProjectMachineRow, error) {
	return r.machines, r.machinesErr
}
func (r *projectsViewStubRepo) ListRepositoryKeysByIDs(context.Context, []int64) (map[int64]string, error) {
	r.keysCalled = true
	return r.keys, r.keysErr
}
func (r *projectsViewStubRepo) ListRepositoryAlertDiffs(context.Context, []int64) (map[int64][]byte, error) {
	r.diffsCalled = true
	return r.diffs, r.diffsErr
}

func TestProjectsViewsEmptyGuardsSkipRepo(t *testing.T) {
	t.Parallel()
	repo := &projectsViewStubRepo{}
	svc := NewProjectsService(nil, repo, projectsViewTestClock{now: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)})
	ctx := context.Background()

	if ok, err := svc.IsSessionLiaison(ctx, 0); err != nil || ok || repo.liaisonCalled {
		t.Fatalf("expected sessionID<=0 to skip repo, got ok=%v err=%v called=%v", ok, err, repo.liaisonCalled)
	}
	if agents, err := svc.ListProjectActiveAgents(ctx, "", 1); err != nil || len(agents) != 0 || repo.activeAgentsCalled {
		t.Fatalf("expected empty display name to skip repo, got len=%d err=%v called=%v", len(agents), err, repo.activeAgentsCalled)
	}
	if mandates, err := svc.ListRepositoryMandateHistory(ctx, 0, 1); err != nil || len(mandates) != 0 || repo.mandatesCalled {
		t.Fatalf("expected repoID<=0 to skip repo, got len=%d err=%v called=%v", len(mandates), err, repo.mandatesCalled)
	}
	if merged, err := svc.ListRepositoryMergedSources(ctx, -1, 1); err != nil || len(merged) != 0 || repo.mergedCalled {
		t.Fatalf("expected repoID<=0 to skip repo, got len=%d err=%v called=%v", len(merged), err, repo.mergedCalled)
	}
	if authors, err := svc.GetSheetVersionAuthors(ctx, 0); err != nil || authors.AuthorAgentID != nil || repo.authorsCalled {
		t.Fatalf("expected versionID<=0 to skip repo, got authors=%+v err=%v called=%v", authors, err, repo.authorsCalled)
	}
	if aliases, err := svc.ListForgeAliasesByOwner(ctx, 0); err != nil || len(aliases) != 0 || repo.aliasesCalled {
		t.Fatalf("expected ownerUserID<=0 to skip repo, got len=%d err=%v called=%v", len(aliases), err, repo.aliasesCalled)
	}
	if keys, err := svc.ListRepositoryKeysByIDs(ctx, nil); err != nil || len(keys) != 0 || repo.keysCalled {
		t.Fatalf("expected empty ids to skip repo, got len=%d err=%v called=%v", len(keys), err, repo.keysCalled)
	}
	if diffs, err := svc.ListRepositoryAlertDiffs(ctx, []int64{}); err != nil || len(diffs) != 0 || repo.diffsCalled {
		t.Fatalf("expected empty alert ids to skip repo, got len=%d err=%v called=%v", len(diffs), err, repo.diffsCalled)
	}
}

func TestListProjectMachinesComputesOnlineLiveness(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	freshConn := now.Add(-30 * time.Second)
	staleConn := now.Add(-5 * time.Minute)
	freshSess := now.Add(-60 * time.Second)
	repo := &projectsViewStubRepo{
		machines: []ports.ProjectMachineRow{
			{ID: 1, Name: "host-a", Kind: "machine", Live: domain.MachineLiveness{ConnectorSeenAt: &freshConn}},
			{ID: 2, Name: "host-b", Kind: "machine", Live: domain.MachineLiveness{ConnectorSeenAt: &staleConn}},
			{ID: 3, Name: "host-c", Kind: "machine", Live: domain.MachineLiveness{SessionSeenAt: &freshSess}},
		},
	}
	svc := NewProjectsService(nil, repo, projectsViewTestClock{now: now})

	items, err := svc.ListProjectMachines(context.Background(), false, 7)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(items) != 3 {
		t.Fatalf("expected 3 machines, got %d", len(items))
	}
	if !items[0].Online || items[1].Online || !items[2].Online {
		t.Fatalf("unexpected online states: %+v", items)
	}
}

func TestProjectsViewsPassThroughAndErrors(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	errBoom := errors.New("boom")

	errRepo := &projectsViewStubRepo{
		liaisonErr:      errBoom,
		activeAgentsErr: errBoom,
		mandatesErr:     errBoom,
		mergedErr:       errBoom,
		authorsErr:      errBoom,
		aliasesErr:      errBoom,
		machinesErr:     errBoom,
		keysErr:         errBoom,
		diffsErr:        errBoom,
	}
	errSvc := NewProjectsService(nil, errRepo, projectsViewTestClock{now: time.Now().UTC()})
	if _, err := errSvc.IsSessionLiaison(ctx, 1); !errors.Is(err, errBoom) {
		t.Fatalf("expected liaison error, got %v", err)
	}
	if _, err := errSvc.ListProjectActiveAgents(ctx, "agora", 1); !errors.Is(err, errBoom) {
		t.Fatalf("expected active agents error, got %v", err)
	}
	if _, err := errSvc.ListRepositoryMandateHistory(ctx, 1, 1); !errors.Is(err, errBoom) {
		t.Fatalf("expected mandates error, got %v", err)
	}
	if _, err := errSvc.ListRepositoryMergedSources(ctx, 1, 1); !errors.Is(err, errBoom) {
		t.Fatalf("expected merged error, got %v", err)
	}
	if _, err := errSvc.GetSheetVersionAuthors(ctx, 1); !errors.Is(err, errBoom) {
		t.Fatalf("expected authors error, got %v", err)
	}
	if _, err := errSvc.ListForgeAliasesByOwner(ctx, 1); !errors.Is(err, errBoom) {
		t.Fatalf("expected aliases error, got %v", err)
	}
	if _, err := errSvc.ListProjectMachines(ctx, true, 1); !errors.Is(err, errBoom) {
		t.Fatalf("expected machines error, got %v", err)
	}
	if _, err := errSvc.ListRepositoryKeysByIDs(ctx, []int64{1}); !errors.Is(err, errBoom) {
		t.Fatalf("expected keys error, got %v", err)
	}
	if _, err := errSvc.ListRepositoryAlertDiffs(ctx, []int64{1}); !errors.Is(err, errBoom) {
		t.Fatalf("expected diffs error, got %v", err)
	}
}
