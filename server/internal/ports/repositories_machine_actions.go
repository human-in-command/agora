package ports

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

// MachineActionsRepository persists operator mutations on machines and their
// inventory choices triggered from /api/v3/admin/machines/* and
// /api/v3/ui/machines/*.
type MachineActionsRepository interface {
	GetOwnedMachine(ctx context.Context, machineID, ownerUserID int64) (domain.Machine, error)
	RevokeMachine(ctx context.Context, machineID int64, now time.Time, revokedBy, reason string) (sessionsEnded int64, err error)
	WithdrawMachine(ctx context.Context, machineID int64, now time.Time, revokedBy, reason string) (sessionsEnded int64, err error)
	MergeMachine(ctx context.Context, srcMachineID, dstMachineID int64, now time.Time, revokedBy, reason string) (sessionsEnded int64, err error)
	GetOwnedToolAccountKey(ctx context.Context, accountID, ownerUserID int64) (string, error)
	UpsertInventoryChoice(ctx context.Context, machineID int64, kind, key, state string, decidedAt time.Time, decidedBy string) error
	SetIgnoredRepository(ctx context.Context, machineID int64, key string, ignored bool, ignoredAt time.Time, ignoredBy string) error
}
