package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// handoffContextProvider loads the original launch context (root role/brief,
// bypassing intermediate handoffs) used in successor instructions. It is a narrow consumer-side interface asserted
// from the service repositories; the PostgreSQL adapters implement it.
type handoffContextProvider interface {
	ResolveHandoffOriginalContext(ctx context.Context, sessionID int64) (string, string, error)
}

// handoffInventoryProvider loads the thread inventory and live spawned
// sessions used to build a successor instruction.
type handoffInventoryProvider interface {
	BuildSessionThreadInventory(ctx context.Context, sessionID, agentID int64, now time.Time) ([]domain.HandoffThreadInventory, error)
	ListAliveSpawnedSessions(ctx context.Context, sessionID int64) ([]domain.HandoffLaunchedSession, error)
}

type teamThreadChecker interface {
	TakesPartInTeamThread(ctx context.Context, sessionID int64) (bool, error)
}

type loadedHandoffContext struct {
	threads  []domain.HandoffThreadInventory
	launched []domain.HandoffLaunchedSession
}

func loadHandoffContext(
	ctx context.Context,
	invProv handoffInventoryProvider,
	sessionID, agentID int64,
	now time.Time,
) loadedHandoffContext {
	if invProv == nil {
		return loadedHandoffContext{}
	}
	var loaded loadedHandoffContext
	if inv, err := invProv.BuildSessionThreadInventory(ctx, sessionID, agentID, now); err == nil {
		loaded.threads = inv
	}
	if l, err := invProv.ListAliveSpawnedSessions(ctx, sessionID); err == nil {
		loaded.launched = l
	}
	return loaded
}

// resolveHandoffOriginalContext preserves the launch brief from the root spawn.
// A handoff note is never treated as an original brief.
func (s *OrchestrationService) resolveHandoffOriginalContext(ctx context.Context, sess domain.SessionDetail) (string, string) {
	role := strings.TrimSpace(sess.Role)
	if repo, ok := s.repo.(handoffContextProvider); ok {
		if originalRole, originalBrief, err := repo.ResolveHandoffOriginalContext(ctx, sess.ID); err == nil {
			if strings.TrimSpace(originalRole) != "" {
				role = strings.TrimSpace(originalRole)
			}
			return role, strings.TrimSpace(originalBrief)
		}
	}
	return role, ""
}

func addOriginalHandoffContext(params map[string]any, role, brief string) {
	if strings.TrimSpace(role) != "" {
		params["original_role"] = strings.TrimSpace(role)
	}
	if strings.TrimSpace(brief) != "" {
		params["original_brief"] = strings.TrimSpace(brief)
	}
}

func (s *OrchestrationService) buildSuccessorInstruction(
	ctx context.Context,
	sess domain.SessionDetail,
	requesterLabel string,
	note string,
	choice *domain.HandoffChoice,
	fallbackCredit bool,
	now time.Time,
	automatic bool,
) string {
	var invProv handoffInventoryProvider = s.repo
	loaded := loadHandoffContext(ctx, invProv, sess.ID, sess.AgentID, now)
	originalRole, originalBrief := s.resolveHandoffOriginalContext(ctx, sess)
	brief := domain.BuildSuccessorInstruction(domain.HandoffInstructionInput{
		Requester:      requesterLabel,
		Automatic:      automatic,
		OldSession:     sessionDisplayLabel(sess),
		HandoffNote:    note,
		OriginalRole:   originalRole,
		OriginalBrief:  originalBrief,
		Threads:        loaded.threads,
		Choice:         choice,
		Launched:       loaded.launched,
		FallbackCredit: fallbackCredit,
	})
	if checker, ok := s.repo.(teamThreadChecker); ok {
		if inTeam, err := checker.TakesPartInTeamThread(ctx, sess.ID); err == nil && inTeam {
			brief = domain.TeamSessionNotice + "\n\n" + brief
		}
	}
	return brief
}

func resolveRescueOriginalContext(ctx context.Context, ctxProv handoffContextProvider, sess ports.WorkerCreditSession) (string, string) {
	role, brief := sess.Role, sess.LaunchBrief
	if ctxProv == nil {
		return role, brief
	}
	resolvedRole, resolvedBrief, err := ctxProv.ResolveHandoffOriginalContext(ctx, sess.SessionID)
	if err != nil {
		return role, brief
	}
	if strings.TrimSpace(resolvedRole) != "" {
		role = resolvedRole
	}
	if strings.TrimSpace(resolvedBrief) != "" {
		brief = resolvedBrief
	}
	return role, brief
}

// buildRescueHandoffInstruction builds the emergency successor instruction for
// a credit-exhaustion relaunch, enriching it with the original role/brief when the repository can resolve them.
func (s *WorkerService) buildRescueHandoffInstruction(
	ctx context.Context,
	sess ports.WorkerCreditSession,
	cause domain.UnavailableCause,
	targetTool, targetModel, reasoning string,
	now time.Time,
) string {
	invProv, _ := s.repo.(handoffInventoryProvider)
	ctxProv, _ := s.repo.(handoffContextProvider)
	loaded := loadHandoffContext(ctx, invProv, sess.SessionID, sess.AgentID, now)

	choice := &domain.HandoffChoice{
		Tool: targetTool,
	}
	if targetModel != "" {
		m := targetModel
		choice.Model = &m
	}
	if reasoning != "" {
		r := reasoning
		choice.Reasoning = &r
	}
	oldLabel := fmt.Sprintf("%s@%s#%s", sess.AgentName, sess.MachineName, sess.Code)
	originalRole, originalBrief := resolveRescueOriginalContext(ctx, ctxProv, sess)
	return domain.BuildSuccessorInstruction(domain.HandoffInstructionInput{
		Requester:      "Odea",
		OldSession:     oldLabel,
		OriginalRole:   originalRole,
		OriginalBrief:  originalBrief,
		EmergencyCause: cause,
		Threads:        loaded.threads,
		Choice:         choice,
		Launched:       loaded.launched,
		FallbackCredit: true,
	})
}
