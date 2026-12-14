package ports

import (
	"context"

	"agora/server/internal/domain"
)

// LaunchInventoryChoice represents a confirmed or excluded tool/repository
// inventory choice on an active machine owned by the user.
type LaunchInventoryChoice struct {
	MachineID int64
	Kind      string
	Key       string
	State     string
}

// LaunchInstallationRow represents an installation and its linked account
// provider for building UI launch offers.
type LaunchInstallationRow struct {
	Installation    domain.Installation
	Version         *string
	AccountProvider string
	AccountLabel    string
}

// UILaunchRepository loads inventory choices, suspended providers, and
// installations required to build launch offers.
type UILaunchRepository interface {
	ListLaunchInventoryChoices(ctx context.Context, userID int64) ([]LaunchInventoryChoice, error)
	ListSuspendedProviders(ctx context.Context, userID int64) (map[string]bool, error)
	ListLaunchInstallations(ctx context.Context, userID int64) ([]LaunchInstallationRow, error)
}
