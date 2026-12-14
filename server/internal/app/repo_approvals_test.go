package app

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type repoApprovalFakeRepo struct {
	*lot1aMachineRepo
	ownerByMachine   map[int64]int64
	activeTarget     ports.MachineOwnerTarget
	findTargetErr    error
	choiceState      string
	choiceStateErr   error
	ignoredKeys      []string
	installRow       ports.MachineInstallationCapsRow
	findInstallErr   error
	updatedInstID    int64
	updatedCaps      []byte
	ownedMachines    []ports.OwnedMachineNameRow
	inventoryChoices []ports.RepoApprovalInventoryChoiceRow
	ignoredRows      []ports.MachineIgnoredRepoRow
	installRows      []ports.MachineInstallationCapsRow
}

func (f *repoApprovalFakeRepo) GetMachineOwnerUserID(_ context.Context, machineID int64) (int64, error) {
	if oid, ok := f.ownerByMachine[machineID]; ok {
		return oid, nil
	}
	return 0, domain.ErrNotFound
}

func (f *repoApprovalFakeRepo) FindActiveMachineForApproval(context.Context, int64, string, int64) (ports.MachineOwnerTarget, error) {
	return f.activeTarget, f.findTargetErr
}

func (f *repoApprovalFakeRepo) GetRepositoryInventoryChoiceState(context.Context, int64, string) (string, error) {
	return f.choiceState, f.choiceStateErr
}

func (f *repoApprovalFakeRepo) ListIgnoredRepoKeysForMachine(context.Context, int64) ([]string, error) {
	return f.ignoredKeys, nil
}

func (f *repoApprovalFakeRepo) FindInstallationForRepoApproval(context.Context, int64, string) (ports.MachineInstallationCapsRow, error) {
	return f.installRow, f.findInstallErr
}

func (f *repoApprovalFakeRepo) UpdateInstallationCapabilities(_ context.Context, id int64, raw []byte) error {
	f.updatedInstID = id
	f.updatedCaps = raw
	return nil
}

func (f *repoApprovalFakeRepo) ListOwnedActiveMachineNames(context.Context, int64) ([]ports.OwnedMachineNameRow, error) {
	return f.ownedMachines, nil
}

func (f *repoApprovalFakeRepo) ListInventoryChoicesForMachines(context.Context, []int64) ([]ports.RepoApprovalInventoryChoiceRow, error) {
	return f.inventoryChoices, nil
}

func (f *repoApprovalFakeRepo) ListIgnoredReposForMachines(context.Context, []int64) ([]ports.MachineIgnoredRepoRow, error) {
	return f.ignoredRows, nil
}

func (f *repoApprovalFakeRepo) ListInstallationsCapsForMachines(context.Context, []int64) ([]ports.MachineInstallationCapsRow, error) {
	return f.installRows, nil
}

func TestRecordRepositoryApprovalRefusal_SkipsConfirmedExcludedAndIgnored(t *testing.T) {
	now := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)

	for _, state := range []string{"confirmed", "excluded"} {
		repo := &repoApprovalFakeRepo{
			lot1aMachineRepo: &lot1aMachineRepo{},
			activeTarget:     ports.MachineOwnerTarget{MachineID: 10, MachineName: "devbox", OwnerUserID: 1},
			choiceState:      state,
		}
		svc := NewMachineService(repo)
		res, err := svc.RecordRepositoryApprovalRefusal(context.Background(), RepoApprovalRefusalInput{
			ActorUserID: 1,
			MachineName: "devbox",
			Tool:        "codex",
			RawPath:     "/srv/repos/app",
			Now:         now,
		})
		if err != nil || res.Recorded {
			t.Fatalf("state=%s: expected Recorded=false, err=nil; got recorded=%v err=%v", state, res.Recorded, err)
		}
	}

	repoIgnored := &repoApprovalFakeRepo{
		lot1aMachineRepo: &lot1aMachineRepo{},
		activeTarget:     ports.MachineOwnerTarget{MachineID: 10, MachineName: "devbox", OwnerUserID: 1},
		choiceStateErr:   domain.ErrNotFound,
		ignoredKeys:      []string{"/srv/repos/ignored"},
	}
	svc := NewMachineService(repoIgnored)
	res, err := svc.RecordRepositoryApprovalRefusal(context.Background(), RepoApprovalRefusalInput{
		ActorUserID: 1,
		MachineName: "devbox",
		Tool:        "codex",
		RawPath:     "/srv/repos/ignored",
		Now:         now,
	})
	if err != nil || res.Recorded {
		t.Fatalf("ignored: expected Recorded=false, err=nil; got recorded=%v err=%v", res.Recorded, err)
	}
}

func TestRecordRepositoryApprovalRefusal_PersistsRequestedAtAndReturnsRecorded(t *testing.T) {
	now := time.Date(2026, 4, 1, 12, 30, 0, 0, time.UTC)
	repo := &repoApprovalFakeRepo{
		lot1aMachineRepo: &lot1aMachineRepo{},
		ownerByMachine:   map[int64]int64{10: 2},
		activeTarget:     ports.MachineOwnerTarget{MachineID: 10, MachineName: "devbox", OwnerUserID: 2},
		choiceStateErr:   domain.ErrNotFound,
		installRow: ports.MachineInstallationCapsRow{
			ID:           42,
			MachineID:    10,
			Tool:         "codex",
			Capabilities: []byte(`{"repositories":[{"name":"other","path":"/srv/other"}]}`),
		},
	}
	svc := NewMachineService(repo)
	res, err := svc.RecordRepositoryApprovalRefusal(context.Background(), RepoApprovalRefusalInput{
		ActorMachineID: 10,
		Tool:           "codex",
		RawPath:        "/srv/repos/agora",
		Now:            now,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.Recorded || res.MachineID != 10 || res.OwnerUserID != 2 || res.Name != "agora" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if repo.updatedInstID != 42 {
		t.Fatalf("expected installation 42 updated, got %d", repo.updatedInstID)
	}
	var updated map[string]any
	if err := json.Unmarshal(repo.updatedCaps, &updated); err != nil {
		t.Fatalf("unmarshal updated caps: %v", err)
	}
	repos, ok := updated["repositories"].([]any)
	if !ok || len(repos) != 2 {
		t.Fatalf("expected 2 repositories in updated caps, got %v", updated["repositories"])
	}
}

func TestListUnapprovedRepositories_MergesFiltersAndSorts(t *testing.T) {
	tOld := time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC)
	tNew := time.Date(2026, 4, 1, 11, 0, 0, 0, time.UTC)
	repo := &repoApprovalFakeRepo{
		lot1aMachineRepo: &lot1aMachineRepo{},
		ownedMachines: []ports.OwnedMachineNameRow{
			{ID: 10, Name: "alpha"},
			{ID: 20, Name: "beta"},
		},
		inventoryChoices: []ports.RepoApprovalInventoryChoiceRow{
			{MachineID: 10, Kind: "tool", Key: "excluded_tool", State: "excluded", DecidedAt: tOld},
			{MachineID: 10, Kind: "repository", Key: "/srv/confirmed", State: "confirmed", DecidedAt: tOld},
			{MachineID: 10, Kind: "repository", Key: "/srv/detected", State: "detected", DecidedAt: tOld},
			{MachineID: 10, Kind: "trusted_root", Key: "/srv/trusted", State: "confirmed", DecidedAt: tOld},
		},
		ignoredRows: []ports.MachineIgnoredRepoRow{
			{MachineID: 10, Key: "/srv/ignored"},
		},
		installRows: []ports.MachineInstallationCapsRow{
			{
				MachineID:    10,
				Tool:         "excluded_tool",
				Capabilities: []byte(`{"repositories":[{"name":"hidden","path":"/srv/hidden"}]}`),
			},
			{
				MachineID:    10,
				Tool:         "absent_tool",
				Capabilities: []byte(`{"state":"absent","repositories":[{"name":"gone","path":"/srv/gone"}]}`),
			},
			{
				MachineID: 10,
				Tool:      "codex",
				Capabilities: []byte(`{"repositories":[
					{"name":"confirmed","path":"/srv/confirmed"},
					{"name":"trusted","path":"/srv/trusted/sub"},
					{"name":"ignored","path":"/srv/ignored"},
					{"name":"zeta","path":"/srv/zeta"}
				]}`),
			},
		},
	}
	svc := NewMachineService(repo)
	res := svc.ListUnapprovedRepositories(context.Background(), 1, []PendingRefusedRepo{
		{MachineID: 20, Key: "/srv/refused", Path: "/srv/refused", Name: "refused", Tool: "claude", RequestedAt: tNew},
		{MachineID: 10, Key: "/srv/confirmed", Path: "/srv/confirmed", Name: "confirmed", Tool: "codex", RequestedAt: tNew},
	})

	if len(res.StaleRefusedKeys) != 3 {
		t.Fatalf("expected 3 stale keys (confirmed, trusted, ignored), got %d: %+v", len(res.StaleRefusedKeys), res.StaleRefusedKeys)
	}
	if len(res.Candidates) != 3 {
		t.Fatalf("expected 3 candidates, got %d: %+v", len(res.Candidates), res.Candidates)
	}
	if res.Candidates[0].Key != "/srv/refused" || res.Candidates[1].Key != "/srv/detected" || res.Candidates[2].Key != "/srv/zeta" {
		t.Fatalf("unexpected candidate order: %+v", res.Candidates)
	}
}
