package app

import (
	"context"
	"errors"
	"fmt"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

// SessionCapabilitiesSnapshot aggregates the durable state required by the
// session capabilities HTTP endpoint.
type SessionCapabilitiesSnapshot struct {
	Row               ports.SessionCapabilitiesRow
	Account           ports.SessionToolAccountSummary
	HasAccount        bool
	DeclaredModelsRaw []ports.InstallationDeclaredModelsRow
	Quotas            []ports.SessionQuotaRow
	Launched          []ports.SessionLaunchedActionRow
}

// GetSessionCapabilitiesSnapshot loads the durable capabilities snapshot for
// sessionID while enforcing strict cross-user sealing (even for platform admins).
func (s *SessionService) GetSessionCapabilitiesSnapshot(
	ctx context.Context,
	actor domain.Actor,
	sessionID int64,
) (SessionCapabilitiesSnapshot, error) {
	if !actor.IsAuthenticated() {
		return SessionCapabilitiesSnapshot{}, domain.Unauthorized(
			apiv3.CodeMissingToken,
			"Authentication is required.",
			"Provide a valid session, machine, or operator credential.",
		)
	}

	row, err := s.sessions.GetSessionCapabilitiesRow(ctx, sessionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return SessionCapabilitiesSnapshot{}, unknownSessionError(sessionID)
		}
		return SessionCapabilitiesSnapshot{}, err
	}

	// Hide sessions belonging to another user (404, no enumeration), even for platform admins.
	if row.OwnerUserID > 0 && actor.UserID > 0 && row.OwnerUserID != actor.UserID {
		return SessionCapabilitiesSnapshot{}, unknownSessionError(sessionID)
	}

	acc, hasAcc, accErr := s.sessions.ResolveSessionToolAccount(
		ctx,
		row.ToolAccountID,
		row.OwnerUserID,
		domain.ProviderOfTool(row.AgentType),
	)
	if accErr != nil {
		acc = ports.SessionToolAccountSummary{}
		hasAcc = false
	}

	modelsRaw, mErr := s.sessions.ListInstallationDeclaredModelsRaw(ctx, row.MachineID)
	if mErr != nil {
		modelsRaw = nil
	}

	var quotas []ports.SessionQuotaRow
	if hasAcc && acc.ID > 0 {
		if q, qErr := s.sessions.ListToolAccountQuotas(ctx, acc.ID); qErr == nil {
			quotas = q
		}
	}

	var launched []ports.SessionLaunchedActionRow
	if l, lErr := s.sessions.ListSessionLaunchedActions(ctx, row.SessionID); lErr == nil {
		launched = l
	}

	return SessionCapabilitiesSnapshot{
		Row:               row,
		Account:           acc,
		HasAccount:        hasAcc && acc.ID > 0,
		DeclaredModelsRaw: modelsRaw,
		Quotas:            quotas,
		Launched:          launched,
	}, nil
}

func unknownSessionError(sessionID int64) error {
	return domain.NotFound(
		apiv3.CodeUnknownSession,
		fmt.Sprintf("Unknown session %d.", sessionID),
		"List live sessions with GET /api/v3/machines.",
	).WithResource("session", sessionID)
}
