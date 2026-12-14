package app

import (
	"context"

	"agora/server/internal/ports"
)

// MachineOverviewDetail holds the per-machine projections for GET /api/v3/machines.
type MachineOverviewDetail struct {
	Machine        ports.OverviewMachineRow
	ConfirmedRoots []string
	TokenActivity  ports.MachineTokenActivityRow
	Installations  []ports.OverviewInstallationRow
	OpenSessions   []ports.OverviewMachineSessionRow
}

// MachinesOverviewSnapshot bundles all read projections needed by GET /api/v3/machines.
type MachinesOverviewSnapshot struct {
	Machines          []ports.OverviewMachineRow
	Choices           []ports.MachineInventoryChoiceRow
	IgnoredRepos      []ports.MachineIgnoredRepoRow
	AccountChoices    []ports.OverviewToolAccountChoiceRow
	Quotas            []ports.OverviewQuotaRow
	AccountAliases    []ports.OverviewAccountAliasRow
	ToolAccounts      []ports.OverviewToolAccountRow
	DetailsByMachine  map[int64]MachineOverviewDetail
	AllOpenSessionIDs []int64
}

// GetMachinesOverviewSnapshot loads the machines overview projection using best-effort reads
// matching the legacy handler contract.
func (s *MachineService) GetMachinesOverviewSnapshot(ctx context.Context, platformAdmin bool, userID int64) (MachinesOverviewSnapshot, error) {
	snap := MachinesOverviewSnapshot{
		DetailsByMachine: make(map[int64]MachineOverviewDetail),
	}

	if machines, err := s.machines.ListOverviewMachines(ctx, platformAdmin, userID); err == nil {
		snap.Machines = machines
	}
	if len(snap.Machines) > 0 {
		mIDs := make([]int64, 0, len(snap.Machines))
		for _, mr := range snap.Machines {
			mIDs = append(mIDs, mr.ID)
		}
		if choices, err := s.machines.ListMachineInventoryChoices(ctx, mIDs); err == nil {
			snap.Choices = choices
		}
		if ignored, err := s.machines.ListMachineIgnoredRepos(ctx, mIDs); err == nil {
			snap.IgnoredRepos = ignored
		}
	}

	if accChoices, err := s.machines.ListOverviewToolAccountChoices(ctx, platformAdmin, userID); err == nil {
		snap.AccountChoices = accChoices
	}
	if quotas, err := s.machines.ListOverviewQuotas(ctx, platformAdmin, userID); err == nil {
		snap.Quotas = quotas
	}
	if aliases, err := s.machines.ListOverviewToolAccountAliases(ctx, platformAdmin, userID); err == nil {
		snap.AccountAliases = aliases
	}
	if accounts, err := s.machines.ListOverviewToolAccounts(ctx, platformAdmin, userID); err == nil {
		snap.ToolAccounts = accounts
	}

	for _, mr := range snap.Machines {
		detail := s.loadMachineOverviewDetail(ctx, mr)
		snap.DetailsByMachine[mr.ID] = detail
		for _, sr := range detail.OpenSessions {
			if sr.SessionID > 0 {
				snap.AllOpenSessionIDs = append(snap.AllOpenSessionIDs, sr.SessionID)
			}
		}
	}
	return snap, nil
}

func (s *MachineService) loadMachineOverviewDetail(ctx context.Context, mr ports.OverviewMachineRow) MachineOverviewDetail {
	detail := MachineOverviewDetail{
		Machine:        mr,
		ConfirmedRoots: make([]string, 0),
	}
	if roots, err := s.machines.ListMachineConfirmedRoots(ctx, mr.ID); err == nil && roots != nil {
		detail.ConfirmedRoots = roots
	}
	if tok, err := s.machines.GetMachineTokenActivity(ctx, mr.ID); err == nil {
		detail.TokenActivity = tok
	}
	if insts, err := s.machines.ListMachineOverviewInstallations(ctx, mr.ID); err == nil {
		detail.Installations = insts
	}
	if sessions, err := s.machines.ListMachineOpenSessions(ctx, mr.ID, mr.Name); err == nil {
		detail.OpenSessions = sessions
	}
	return detail
}
