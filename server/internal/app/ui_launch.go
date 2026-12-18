package app

import (
	"context"
	"fmt"
	"strings"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// LaunchOfferEntry represents a single installation offer enriched with
// subscription-shared models and its linked account provider.
type LaunchOfferEntry struct {
	Installation    domain.Installation
	Version         *string
	AccountProvider string
	AccountLabel    string
}

// LaunchOffersSnapshot aggregates inventory choices, suspended providers, and
// eligible installation offers for an operator.
type LaunchOffersSnapshot struct {
	Choices            []ports.LaunchInventoryChoice
	SuspendedProviders map[string]bool
	Offers             []LaunchOfferEntry
	// Machines: every active machine with its connector activity, so the
	// handler can name a connected machine that offers no launch (#1039).
	Machines []ports.LaunchMachineRow
	// HasThread: the user already has a thread, open or closed (#1039).
	HasThread bool
}

// GetLaunchOffersSnapshot loads launch choices, filters suspended providers,
// and shares subscription models across the operator's active installations.
func (s *UIService) GetLaunchOffersSnapshot(ctx context.Context, userID int64) (LaunchOffersSnapshot, error) {
	choices, err := s.repo.ListLaunchInventoryChoices(ctx, userID)
	if err != nil {
		// Best-effort: match legacy queryLaunchOffers behavior if choices fail.
		choices = nil
	}

	suspended, err := s.repo.ListSuspendedProviders(ctx, userID)
	if err != nil {
		return LaunchOffersSnapshot{}, fmt.Errorf("list suspended providers: %w", err)
	}

	rows, err := s.repo.ListLaunchInstallations(ctx, userID)
	if err != nil {
		return LaunchOffersSnapshot{}, fmt.Errorf("list launch installations: %w", err)
	}

	insts := make([]domain.Installation, len(rows))
	for i, row := range rows {
		insts[i] = row.Installation
	}
	shared := domain.ShareSubscriptionModels(insts)
	offers := make([]LaunchOfferEntry, 0, len(shared))
	for i, inst := range shared {
		if len(inst.Accounts) > 0 {
			active := make([]domain.InstallationAccount, 0, len(inst.Accounts))
			for _, ia := range inst.Accounts {
				if !suspended[strings.ToLower(strings.TrimSpace(ia.Provider))] {
					active = append(active, ia)
				}
			}
			if len(active) == 0 {
				continue
			}
			inst.Accounts = active
		} else if isProviderSuspended(suspended, rows[i].AccountProvider, inst.Tool) {
			continue
		}
		offers = append(offers, LaunchOfferEntry{
			Installation:    inst,
			Version:         rows[i].Version,
			AccountProvider: rows[i].AccountProvider,
			AccountLabel:    rows[i].AccountLabel,
		})
	}

	machines, err := s.repo.ListLaunchMachines(ctx, userID)
	if err != nil {
		return LaunchOffersSnapshot{}, fmt.Errorf("list launch machines: %w", err)
	}
	hasThread, err := s.repo.UserHasAnyThread(ctx, userID)
	if err != nil {
		return LaunchOffersSnapshot{}, fmt.Errorf("check user threads: %w", err)
	}

	return LaunchOffersSnapshot{
		Choices:            choices,
		SuspendedProviders: suspended,
		Offers:             offers,
		Machines:           machines,
		HasThread:          hasThread,
	}, nil
}

func isProviderSuspended(suspended map[string]bool, accProvider, tool string) bool {
	if len(suspended) == 0 {
		return false
	}
	prov := accProvider
	if prov == "" {
		prov = domain.ToolProvider(tool)
	}
	return suspended[prov]
}
