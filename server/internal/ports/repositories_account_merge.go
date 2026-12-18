package ports

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

// MergeDefaultAccountParams: fold the default account of a provider into the
// only identified one.
type MergeDefaultAccountParams struct {
	OwnerUserID int64
	GhostID     int64
	GhostKey    string
	TargetID    int64
	Now         time.Time
}

// AccountMergeRepository folds a default tool account into an identified one.
// Every method runs in the caller's transaction.
type AccountMergeRepository interface {
	// ListAccountMergeFacts lists the owner's accounts of one provider with
	// whether a live machine's installation still carries each of them.
	ListAccountMergeFacts(ctx context.Context, ownerUserID int64, provider string) ([]domain.AccountMergeFacts, error)
	// GetToolAccountByID reads one tool account (marks are not loaded).
	GetToolAccountByID(ctx context.Context, id int64) (domain.ToolAccount, error)
	// MergeDefaultAccount moves everything that points at the ghost (sessions,
	// actions, installations, quota history and live quotas, marks, settings)
	// to the target, records the automatic alias and deletes the empty ghost.
	// It returns the ghost marks set aside because the target's mark won.
	MergeDefaultAccount(ctx context.Context, p MergeDefaultAccountParams) (discarded []domain.AccountChoice, err error)
}
