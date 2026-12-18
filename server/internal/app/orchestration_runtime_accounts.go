package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

// ConnectorToolAccountQuotaInput holds a single quota window inside PUT /api/v3/connector/tool-accounts.
type ConnectorToolAccountQuotaInput struct {
	Scope       string
	Window      string
	Utilization *float64
	ResetsAt    *time.Time
}

// ConnectorToolAccountInput holds a single tool account report from PUT /api/v3/connector/tool-accounts.
type ConnectorToolAccountInput struct {
	Provider      string
	ProviderLabel string
	Label         string
	Type          string
	BillingTier   string
	Tools         []string
	Identifier    string
	State         string
	Plan          string
	Reliability   string
	Error         string
	ErrorCode     string
	Deferred      bool
	Request       bool
	Contract      any
	Present       map[string]any
	Missing       map[string]any
	MissingCodes  map[string]string
	Quotas        []ConnectorToolAccountQuotaInput
}

// ConnectorToolAccountResult holds the server response for one tool account entry.
type ConnectorToolAccountResult struct {
	ID         int64
	Provider   string
	Label      string
	Quotas     []domain.QuotaWindow
	NextReadAt *time.Time
	Error      string
}

func normalizeChoiceKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "outil", "tool":
		return "tool"
	case "racine", "root":
		return "root"
	case "compte", "tool_account":
		return "tool_account"
	case "depot", "repository":
		return "repository"
	case "racine_confiance", "trusted_root":
		return "trusted_root"
	default:
		return strings.TrimSpace(kind)
	}
}

func normalizeChoiceState(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "confirme", "confirmed":
		return "confirmed"
	case "exclu", "excluded":
		return "excluded"
	case "detecte", "detected":
		return "detected"
	default:
		return strings.TrimSpace(state)
	}
}

type quotaCadence struct {
	latestMeasuredByAcc map[int64]time.Time
	usage5hByAcc        map[int64]float64
	usage5hTimeByAcc    map[int64]time.Time
}

func indexesQuotaCadence(existingQuotas []domain.QuotaWindow) quotaCadence {
	cadence := quotaCadence{
		latestMeasuredByAcc: make(map[int64]time.Time),
		usage5hByAcc:        make(map[int64]float64),
		usage5hTimeByAcc:    make(map[int64]time.Time),
	}
	for _, qw := range existingQuotas {
		if prev, ok := cadence.latestMeasuredByAcc[qw.ToolAccountID]; !ok || qw.MeasuredAt.After(prev) {
			cadence.latestMeasuredByAcc[qw.ToolAccountID] = qw.MeasuredAt.UTC()
		}
		if domain.NormalizeQuotaWindow(qw.WindowName) == "5h" && qw.Utilization != nil {
			if prevT, ok := cadence.usage5hTimeByAcc[qw.ToolAccountID]; !ok || qw.MeasuredAt.After(prevT) {
				cadence.usage5hByAcc[qw.ToolAccountID] = *qw.Utilization
				cadence.usage5hTimeByAcc[qw.ToolAccountID] = qw.MeasuredAt.UTC()
			}
		}
	}
	return cadence
}

type connectorToolAccountItem struct {
	provider string
	label    string
	accType  string
	key      string
	errMsg   string
}

func normalizeConnectorToolAccountInput(actor domain.Actor, it ConnectorToolAccountInput) (connectorToolAccountItem, bool) {
	provider := strings.ToLower(strings.TrimSpace(it.Provider))
	if provider == "" {
		return connectorToolAccountItem{}, false
	}
	label := strings.TrimSpace(it.Label)
	if label == "" {
		label = provider
	}
	accType := strings.ToLower(strings.TrimSpace(it.Type))
	if !domain.IsValidAccountType(accType) {
		accType = domain.AccountTypeSubscription
	}
	key := strings.TrimSpace(it.Identifier)
	if len(key) < 3 {
		key = fmt.Sprintf("%s:machine:%s", provider, actor.MachineName)
	}
	return connectorToolAccountItem{
		provider: provider,
		label:    label,
		accType:  accType,
		key:      key,
		errMsg:   strings.TrimSpace(it.Error),
	}, true
}

// PutConnectorToolAccounts persists tool accounts, quotas, and quota history, returning shared-cadence next_read_at slots.
func (s *OrchestrationService) PutConnectorToolAccounts(
	ctx context.Context,
	actor domain.Actor,
	items []ConnectorToolAccountInput,
) ([]ConnectorToolAccountResult, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return nil, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may push tool accounts.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	now := s.clock.Now().UTC()
	out := make([]ConnectorToolAccountResult, 0, len(items))
	autoConfirmed := false
	existingQuotas, err := s.repo.ListQuotasByOwner(ctx, actor.UserID)
	if err != nil {
		return nil, err
	}
	cadence := indexesQuotaCadence(existingQuotas)
	for _, it := range items {
		norm, ok := normalizeConnectorToolAccountInput(actor, it)
		if !ok {
			continue
		}
		acc, savedQuotas, backoff, confirmed, err := s.upsertConnectorToolAccount(ctx, actor, it, norm, now)
		if err != nil {
			return nil, err
		}
		autoConfirmed = autoConfirmed || confirmed
		nextRead := s.connectorToolAccountNextRead(actor, it, acc, norm.provider, savedQuotas, backoff, cadence, now)
		out = append(out, ConnectorToolAccountResult{
			ID:         acc.ID,
			Provider:   acc.Provider,
			Label:      acc.Label,
			Quotas:     savedQuotas,
			NextReadAt: nextRead,
			Error:      norm.errMsg,
		})
	}
	var allSavedQuotas []domain.QuotaWindow
	for _, r := range out {
		allSavedQuotas = append(allSavedQuotas, r.Quotas...)
	}
	if autoConfirmed {
		s.NotifyMachineConfigChanged(ctx, actor.MachineID)
	}
	s.maybeWakeCreditResumed(ctx, actor.UserID, existingQuotas, allSavedQuotas, now)
	return out, nil
}

func (s *OrchestrationService) upsertConnectorToolAccount(ctx context.Context, actor domain.Actor, it ConnectorToolAccountInput, norm connectorToolAccountItem, now time.Time) (domain.ToolAccount, []domain.QuotaWindow, *quotaBackoffState, bool, error) {
	var acc domain.ToolAccount
	var savedQuotas []domain.QuotaWindow
	var backoff *quotaBackoffState
	confirmed := false
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		res, txErr := s.upsertConnectorToolAccountInTx(txCtx, actor, it, norm, now)
		acc = res.acc
		savedQuotas = res.savedQuotas
		backoff = res.backoff
		confirmed = res.confirmed
		return txErr
	})
	if err != nil {
		return domain.ToolAccount{}, nil, nil, false, err
	}
	return acc, savedQuotas, backoff, confirmed, nil
}

type connectorToolAccountUpsert struct {
	acc         domain.ToolAccount
	savedQuotas []domain.QuotaWindow
	backoff     *quotaBackoffState
	confirmed   bool
}

func (s *OrchestrationService) upsertConnectorToolAccountInTx(txCtx context.Context, actor domain.Actor, it ConnectorToolAccountInput, norm connectorToolAccountItem, now time.Time) (connectorToolAccountUpsert, error) {
	acc, txErr := s.repo.UpsertToolAccount(txCtx, domain.ToolAccount{
		OwnerUserID: actor.UserID,
		Provider:    norm.provider,
		Label:       norm.label,
		Type:        norm.accType,
		BillingTier: domain.BillingTier(strings.TrimSpace(it.BillingTier)),
		Key:         norm.key,
	})
	if txErr != nil {
		return connectorToolAccountUpsert{}, txErr
	}
	declState, confirmed, txErr := s.maybeAutoConfirmToolAccount(txCtx, actor.MachineID, norm.key, acc, it.State, now)
	if txErr != nil {
		return connectorToolAccountUpsert{}, txErr
	}
	savedQuotas, txErr := s.persistToolAccountQuotas(txCtx, actor, it, acc, norm.errMsg, now)
	if txErr != nil {
		return connectorToolAccountUpsert{}, txErr
	}
	updatedCaps := domain.MergeToolAccountDeclaration(acc.Capabilities, domain.ToolAccountDeclaration{
		Machine:       actor.MachineName,
		Key:           norm.key,
		ProviderLabel: it.ProviderLabel,
		Plan:          it.Plan,
		Tools:         it.Tools,
		State:         declState,
		Error:         norm.errMsg,
		ErrorCode:     it.ErrorCode,
		Deferred:      it.Deferred,
		Contract:      it.Contract,
		Present:       it.Present,
		Missing:       it.Missing,
		MissingCodes:  it.MissingCodes,
	}, now)
	backoff := readQuotaBackoff(updatedCaps)
	if !it.Deferred && isQuotaRateLimited(it.ErrorCode, norm.errMsg) {
		nextB := advanceQuotaBackoff(backoff, now)
		backoff = &nextB
		updatedCaps = writeQuotaBackoff(updatedCaps, backoff)
	} else if len(savedQuotas) > 0 && backoff != nil {
		backoff = nil
		updatedCaps = writeQuotaBackoff(updatedCaps, nil)
	}
	acc, txErr = s.repo.UpsertToolAccount(txCtx, domain.ToolAccount{
		OwnerUserID:  actor.UserID,
		Provider:     norm.provider,
		Label:        norm.label,
		Type:         norm.accType,
		Capabilities: updatedCaps,
		Key:          norm.key,
	})
	if txErr != nil {
		return connectorToolAccountUpsert{}, txErr
	}
	if !domain.IsDefaultAccountKey(norm.provider, norm.key) {
		if txErr = s.reconcileDefaultAccount(txCtx, actor.UserID, norm.provider, now); txErr != nil {
			return connectorToolAccountUpsert{}, txErr
		}
	}
	return connectorToolAccountUpsert{acc: acc, savedQuotas: savedQuotas, backoff: backoff, confirmed: confirmed}, nil
}

func (s *OrchestrationService) connectorToolAccountNextRead(actor domain.Actor, it ConnectorToolAccountInput, acc domain.ToolAccount, provider string, savedQuotas []domain.QuotaWindow, backoff *quotaBackoffState, cadence quotaCadence, now time.Time) *time.Time {
	if !it.Deferred {
		s.quotaSlots.FreeUp(acc.ID)
	}
	var lastMeasured *time.Time
	if len(savedQuotas) > 0 {
		t := now
		lastMeasured = &t
		cadence.latestMeasuredByAcc[acc.ID] = now
	} else if prev, ok := cadence.latestMeasuredByAcc[acc.ID]; ok {
		t := prev
		lastMeasured = &t
	}
	var usage5h *float64
	for _, q := range savedQuotas {
		if domain.NormalizeQuotaWindow(q.WindowName) == "5h" && q.Utilization != nil {
			v := *q.Utilization
			usage5h = &v
			cadence.usage5hByAcc[acc.ID] = v
			break
		}
	}
	if usage5h == nil {
		if v, ok := cadence.usage5hByAcc[acc.ID]; ok {
			cp := v
			usage5h = &cp
		}
	}
	var backoffUntil *time.Time
	if backoff != nil {
		t := backoff.Until
		backoffUntil = &t
	}
	allowed := nextQuotaReading(lastMeasured, backoffUntil, provider, usage5h)
	return s.quotaSlots.Next(acc.ID, actor.MachineName, allowed, now, it.Deferred && it.Request)
}

// maybeWakeCreditResumed nudges every active machine of ownerUserID on
// machineDeliveryChannel when a fresh quota reading brings a previously
// exhausted window below domain.CreditResumeThreshold (< 95%).
func (s *OrchestrationService) maybeWakeCreditResumed(
	ctx context.Context,
	ownerUserID int64,
	prev, updated []domain.QuotaWindow,
	now time.Time,
) {
	if s.bus == nil || s.machines == nil || !domain.QuotaDroppedBelowResume(prev, updated) {
		return
	}
	machines, err := s.machines.ListMachines(ctx, ownerUserID, false)
	if err != nil {
		return
	}
	raw, _ := json.Marshal(map[string]any{"reason": "credit_resumed"})
	for _, m := range machines {
		if m.ID <= 0 || m.RetiredAt != nil {
			continue
		}
		ch := machineDeliveryChannel(m.ID)
		_ = s.bus.Publish(ctx, ch, ports.Event{
			Channel:    ch,
			Type:       "credit.resumed",
			Payload:    raw,
			OccurredAt: now,
		})
	}
}

// ConnectorToolConnectionInput holds one tool connectivity entry from PUT /api/v3/connector/tool-connections.
type ConnectorToolConnectionInput struct {
	Tool      string
	State     string
	Since     *time.Time
	ExpiresOn *time.Time
	Reconnect bool
	Reason    string
	Source    string
	Pending   *int
}

// PutConnectorToolConnections persists live tool connection states in PostgreSQL.
func (s *OrchestrationService) PutConnectorToolConnections(
	ctx context.Context,
	actor domain.Actor,
	items []ConnectorToolConnectionInput,
) ([]domain.ToolConnection, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return nil, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may push tool connections.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	now := s.clock.Now().UTC()
	saved := make([]domain.ToolConnection, 0, len(items))
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		for _, it := range items {
			tool := strings.TrimSpace(it.Tool)
			if tool == "" {
				continue
			}
			state := strings.ToLower(strings.TrimSpace(it.State))
			switch state {
			case "connected", "disconnected", "unknown", "degraded":
			default:
				state = "unknown"
			}
			tc, err := s.repo.UpsertToolConnection(txCtx, domain.ToolConnection{
				MachineID: actor.MachineID,
				Tool:      tool,
				State:     state,
				Since:     it.Since,
				ExpiresOn: it.ExpiresOn,
				Reconnect: it.Reconnect,
				Reason:    strings.TrimSpace(it.Reason),
				Source:    strings.TrimSpace(it.Source),
				Pending:   it.Pending,
				UpdatedAt: now,
			})
			if err != nil {
				return err
			}
			saved = append(saved, tc)
		}
		return nil
	})
	return saved, err
}

// TokenRotationResult holds the response for POST /api/v3/connector/rotation.
type TokenRotationResult struct {
	Renewed bool
	Token   string
	NextAt  time.Time
}

// RotateMachineToken rotates the machine's bearer token when due (or when forced),
// and handles interrupted-rotation catch-up when called with an already-rotated
// token still inside its overlap window.
func (s *OrchestrationService) RotateMachineToken(ctx context.Context, actor domain.Actor, callerTokenHash string, force bool) (TokenRotationResult, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return TokenRotationResult{}, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may rotate machine tokens.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	if actor.MachineIsInterface {
		return TokenRotationResult{}, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"Interface tokens cannot be rotated through the connector endpoint.",
			"Sign in to the interface instead.",
		)
	}

	var (
		callerTok domain.MachineToken
		err       error
	)
	callerTokenHash = strings.TrimSpace(callerTokenHash)
	if callerTokenHash != "" {
		callerTok, err = s.repo.GetMachineTokenByHash(ctx, actor.MachineID, callerTokenHash)
	} else {
		callerTok, err = s.repo.GetActiveMachineToken(ctx, actor.MachineID)
	}
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return TokenRotationResult{}, domain.Conflict(
				apiv3.RefusalCode("rotation_impossible"),
				"This token is no longer the machine's token: it was replaced or revoked in the meantime.",
				"Re-read the token file or re-enroll the machine.",
			)
		}
		return TokenRotationResult{}, err
	}

	now := s.clock.Now().UTC()
	inOverlap := callerTok.RevokedAt != nil
	if !inOverlap {
		nextAt := callerTok.IssuedAt.Add(defaultTokenRotationPeriod)
		if !force && now.Before(nextAt) {
			return TokenRotationResult{
				Renewed: false,
				NextAt:  nextAt,
			}, nil
		}
	}

	suffix, err := randomHex(32)
	if err != nil {
		return TokenRotationResult{}, fmt.Errorf("generate rotated machine token: %w", err)
	}
	rawToken := "agora2-" + suffix
	tokenHash := SHA256Hex(rawToken)

	if err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		_, txErr := s.repo.RotateMachineToken(txCtx, actor.MachineID, callerTok.ID, tokenHash, now)
		if errors.Is(txErr, domain.ErrConflict) {
			return domain.Conflict(
				apiv3.RefusalCode("rotation_impossible"),
				"This token is no longer the machine's token: it was replaced or revoked in the meantime.",
				"Re-read the token file or re-enroll the machine.",
			)
		}
		return txErr
	}); err != nil {
		return TokenRotationResult{}, err
	}

	return TokenRotationResult{
		Renewed: true,
		Token:   rawToken,
		NextAt:  now.Add(defaultTokenRotationPeriod),
	}, nil
}
