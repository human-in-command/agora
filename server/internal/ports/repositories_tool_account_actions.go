package ports

import (
	"context"
	"time"

	"agora/server/internal/domain"
)

// AttachToolAccountParams carries the resolved inputs for aliasing a source
// tool account onto a target tool account.
type AttachToolAccountParams struct {
	OwnerUserID     int64
	SourceAccountID int64
	SourceKey       string
	TargetAccountID int64
	SetAt           time.Time
	SetByUser       string
}

// SetToolAccountBillingTierParams carries the inputs for overriding a tool
// account's billing tier and recording the change in the audit log.
type SetToolAccountBillingTierParams struct {
	OwnerUserID  int64
	AccountID    int64
	NextOverride domain.BillingTier
	Now          time.Time
}

// SetToolAccountBillingTierResult describes the effective billing tier state
// after applying or clearing an override.
type SetToolAccountBillingTierResult struct {
	AccountID     int64
	DetectedTier  domain.BillingTier
	Override      domain.BillingTier
	EffectiveTier domain.BillingTier
	OverrideAt    *time.Time
}

// SetProviderSuspendedParams carries the inputs for suspending or resuming all
// tool accounts of a provider owned by a user.
type SetProviderSuspendedParams struct {
	OwnerUserID int64
	Provider    string
	State       string
	DecidedAt   time.Time
	DecidedBy   string
}

// ToolAccountActionsRepository persists operator mutations on tool accounts
// triggered from /api/v3/ui/tool-accounts/*.
type ToolAccountActionsRepository interface {
	GetToolAccountKeyAndProvider(ctx context.Context, accountID, ownerUserID int64) (key string, provider string, err error)
	GetToolAccountProvider(ctx context.Context, accountID, ownerUserID int64) (string, error)
	AttachToolAccountAlias(ctx context.Context, params AttachToolAccountParams) (machineName string, err error)
	DetachToolAccountAlias(ctx context.Context, ownerUserID, accountID int64, machine string) error
	ToolAccountExists(ctx context.Context, accountID, ownerUserID int64) (bool, error)
	SetToolAccountChoice(ctx context.Context, accountID int64, kind, state string, decidedAt time.Time, decidedBy string) error
	GetToolAccountCandidate(ctx context.Context, accountID, ownerUserID int64) (domain.ToolAccount, error)
	ListParallelToolAccounts(ctx context.Context, ownerUserID, excludeAccountID int64, normTool string) ([]domain.ToolAccount, error)
	UpdateToolAccountPreferredTool(ctx context.Context, accountID, ownerUserID int64, preferredTool string) error
	SetToolAccountBillingTier(ctx context.Context, params SetToolAccountBillingTierParams) (SetToolAccountBillingTierResult, error)
	SetProviderSuspendedChoice(ctx context.Context, params SetProviderSuspendedParams) error
}
