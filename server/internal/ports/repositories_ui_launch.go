package ports

import (
	"context"
	"time"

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

// LaunchMachineRow is one active machine of the user with its latest
// connector activity and declared installation count, to say truthfully
// when a connected machine offers no launch (#1039).
type LaunchMachineRow struct {
	MachineID      int64
	Name           string
	Kind           string
	LastActivityAt *time.Time
	Installations  int
}

// UILaunchRepository loads inventory choices, suspended providers, and
// installations required to build launch offers.
type UILaunchRepository interface {
	ListLaunchInventoryChoices(ctx context.Context, userID int64) ([]LaunchInventoryChoice, error)
	ListSuspendedProviders(ctx context.Context, userID int64) (map[string]bool, error)
	ListLaunchInstallations(ctx context.Context, userID int64) ([]LaunchInstallationRow, error)
	ListLaunchMachines(ctx context.Context, userID int64) ([]LaunchMachineRow, error)
	// UserHasAnyThread: the user owns or participates in at least one thread,
	// open or closed (#1039 first-thread folding).
	UserHasAnyThread(ctx context.Context, userID int64) (bool, error)
}
