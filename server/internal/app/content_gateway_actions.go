package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"odea/server/internal/domain"
	"odea/shared/apiv3"
)

// Guest gateway extend and rearm actions, and the closed-gateway refusal.

// proposeGatewayAction records a pending rearm, extend, or revoke proposal on an
// existing gateway for operator approval.
func (s *ContentService) proposeGatewayAction(ctx context.Context, actor domain.Actor, threadID, gwID int64, action string, durationHours int, includeHistory *bool) (CreateGatewayResult, error) {
	durH := int(gatewayDuration(durationHours) / time.Hour)
	now := s.clock.Now().UTC()
	var out domain.GatewayProposal
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		thread, err := s.requireThreadReadable(txCtx, actor, threadID)
		if err != nil {
			return err
		}
		if thread.State != "open" {
			return domain.Conflict(apiv3.CodeThreadClosed, "Cannot propose a gateway action on a closed thread.", "Reopen the thread first.")
		}
		gw, err := s.repo.GetGatewayByID(txCtx, gwID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(apiv3.CodeNotFound, "Gateway not found.", "Verify the gateway ID.")
			}
			return err
		}
		if gw.ThreadID != threadID {
			return domain.NotFound(apiv3.CodeNotFound, "Gateway not found.", "Verify the gateway ID.")
		}
		if (action == domain.GatewayProposalActionExtend || action == domain.GatewayProposalActionRevoke) && gw.RevokedAt != nil {
			return domain.NotFound(apiv3.CodeNotFound, "Gateway not found or already revoked.", "Verify the gateway ID.")
		}
		incl := gw.IncludeHistory
		if action == domain.GatewayProposalActionRearm && includeHistory != nil {
			incl = *includeHistory
		}
		agentID, sessionID := actor.AgentID, actor.SessionID
		targetID := gw.ID
		out, err = s.repo.CreateGatewayProposal(txCtx, domain.GatewayProposal{
			ThreadID:         threadID,
			Action:           action,
			TargetGatewayID:  &targetID,
			Name:             gw.Name,
			DurationHours:    durH,
			IncludeHistory:   incl,
			Permissions:      gw.NormalizedPermissions(),
			RequesterAgentID: &agentID,
			RequesterSession: &sessionID,
			RequesterHandle:  actor.Handle(),
		}, now)
		if err != nil {
			return err
		}
		var content string
		switch action {
		case domain.GatewayProposalActionRearm:
			content = fmt.Sprintf("%s proposed rearming guest gateway %q (%dh), waiting for operator approval", actor.Handle(), gw.Name, durH)
		case domain.GatewayProposalActionExtend:
			content = fmt.Sprintf("%s proposed extending guest gateway %q (%dh), waiting for operator approval", actor.Handle(), gw.Name, durH)
		case domain.GatewayProposalActionRevoke:
			content = fmt.Sprintf("%s proposed revoking guest gateway %q, waiting for operator approval", actor.Handle(), gw.Name)
		default:
			content = fmt.Sprintf("%s proposed a guest gateway %q (%dh), waiting for operator approval", actor.Handle(), gw.Name, durH)
		}
		rawEventData, err := marshalEventDataMap(map[string]any{
			"proposal_id":       out.ID,
			"action":            action,
			"target_gateway_id": targetID,
			"name":              gw.Name,
			"duration_h":        durH,
			"requester":         actor.Handle(),
		})
		if err != nil {
			return err
		}
		_, err = s.repo.AppendThreadSystemMessage(txCtx, thread, &agentID, &sessionID, content, "gateway_proposal", rawEventData, now)
		return err
	})
	if err != nil {
		return CreateGatewayResult{}, err
	}
	return CreateGatewayResult{Proposal: &out, Action: action}, nil
}

// ExtendGateway extends the expiration of an active (non-revoked) guest gateway.
// An operator applies the extension immediately; a participating agent session
// files a pending proposal for operator approval.
func (s *ContentService) ExtendGateway(ctx context.Context, actor domain.Actor, threadID, gwID int64, durationHours int) (CreateGatewayResult, error) {
	if actor.Kind != domain.ActorOperator && !actor.CanAdmin() {
		if actor.Kind == domain.ActorSession && actor.SessionID > 0 {
			return s.proposeGatewayAction(ctx, actor, threadID, gwID, "extend", durationHours, nil)
		}
		return CreateGatewayResult{}, domain.Forbidden(
			apiv3.CodeNotOperator,
			"Only an operator can extend a guest gateway.",
			"Authenticate as an operator.",
		)
	}
	return s.applyExtendGateway(ctx, actor, threadID, gwID, durationHours)
}

func (s *ContentService) applyExtendGateway(ctx context.Context, actor domain.Actor, threadID, gwID int64, durationHours int) (CreateGatewayResult, error) {
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return CreateGatewayResult{}, err
	}
	dur := gatewayDuration(durationHours)
	now := s.clock.Now().UTC()
	gw, err := s.repo.ExtendGateway(ctx, threadID, gwID, now.Add(dur))
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return CreateGatewayResult{}, domain.NotFound(apiv3.CodeNotFound, "Gateway not found or already revoked.", "Verify the gateway ID.")
		}
		return CreateGatewayResult{}, err
	}
	return CreateGatewayResult{Gateway: gw, Action: "extend"}, nil
}

// RearmGateway issues a fresh one-time activation code for an existing guest gateway,
// invalidating any previous code or guest bearer token while preserving agent_id and
// read_up_to. A participating agent session files a pending proposal for operator approval.
func (s *ContentService) RearmGateway(ctx context.Context, actor domain.Actor, threadID, gwID int64, durationHours int, includeHistory *bool) (CreateGatewayResult, error) {
	if actor.Kind != domain.ActorOperator && !actor.CanAdmin() {
		if actor.Kind == domain.ActorSession && actor.SessionID > 0 {
			return s.proposeGatewayAction(ctx, actor, threadID, gwID, "rearm", durationHours, includeHistory)
		}
		return CreateGatewayResult{}, domain.Forbidden(
			apiv3.CodeNotOperator,
			"Only an operator can rearm a guest gateway.",
			"Authenticate as an operator.",
		)
	}
	return s.applyRearmGateway(ctx, actor, threadID, gwID, durationHours, includeHistory)
}

func (s *ContentService) applyRearmGateway(ctx context.Context, actor domain.Actor, threadID, gwID int64, durationHours int, includeHistory *bool) (CreateGatewayResult, error) {
	thread, err := s.requireThreadReadable(ctx, actor, threadID)
	if err != nil {
		return CreateGatewayResult{}, err
	}
	dur := gatewayDuration(durationHours)
	salt, err := randomHex(16)
	if err != nil {
		return CreateGatewayResult{}, err
	}
	formattedCode, ok := s.DeriveGatewayCode(salt)
	if !ok {
		rawCode, err := randomFromAlphabet(gatewayCodeAlphabet, 20)
		if err != nil {
			return CreateGatewayResult{}, err
		}
		formattedCode = "agp-" + strings.ToLower(rawCode)
	}
	codeHash := SHA256Hex(formattedCode)
	now := s.clock.Now().UTC()
	var sinceMsgID *int64
	if includeHistory != nil && !*includeHistory {
		sinceMsgID = thread.LastMessageID
	}

	gw, err := s.repo.RearmGateway(ctx, threadID, gwID, salt, codeHash, now.Add(dur), includeHistory, sinceMsgID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return CreateGatewayResult{}, domain.NotFound(apiv3.CodeNotFound, "Gateway not found.", "Verify the gateway ID.")
		}
		return CreateGatewayResult{}, err
	}
	s.pendingCodesMu.Lock()
	s.pendingCodes[gw.ID] = formattedCode
	s.pendingCodesMu.Unlock()
	return CreateGatewayResult{
		Gateway: gw,
		Code:    formattedCode,
		Action:  "rearm",
	}, nil
}

const codeGatewayClosed apiv3.RefusalCode = "gateway_closed"

func gatewayClosedErr() *domain.Refusal {
	return domain.Unauthorized(
		codeGatewayClosed,
		"This guest code or token is invalid (already used, expired, revoked, or unknown).",
		"Ask the person who invited you for a new code; they can find or recreate it from the thread.",
	)
}
