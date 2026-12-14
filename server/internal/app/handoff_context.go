package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

// handoffContextProvider loads durable decisions and the original launch
// context (root role/brief, bypassing intermediate handoffs) used to enrich
// successor instructions. It is a narrow consumer-side interface asserted
// from the service repositories; the PostgreSQL adapters implement it.
type handoffContextProvider interface {
	ListHandoffDecisions(ctx context.Context, sessionID int64, threadIDs []int64) (map[int64][]domain.HandoffDecision, error)
	ResolveHandoffOriginalContext(ctx context.Context, sessionID int64) (string, string, error)
}

// handoffInventoryProvider loads the thread inventory, live spawned sessions,
// and recent messages used to build a successor instruction.
type handoffInventoryProvider interface {
	BuildSessionThreadInventory(ctx context.Context, sessionID, agentID int64, now time.Time) ([]domain.HandoffThreadInventory, error)
	ListAliveSpawnedSessions(ctx context.Context, sessionID int64) ([]domain.HandoffLaunchedSession, error)
	ListRecentThreadMessages(ctx context.Context, sessionID int64, threadIDs []int64, perThread int) (map[int64][]domain.HandoffRecentMessage, error)
}

type teamThreadChecker interface {
	TakesPartInTeamThread(ctx context.Context, sessionID int64) (bool, error)
}

type loadedHandoffContext struct {
	threads   []domain.HandoffThreadInventory
	launched  []domain.HandoffLaunchedSession
	recent    map[int64][]domain.HandoffRecentMessage
	decisions map[int64][]domain.HandoffDecision
}

func loadHandoffContext(
	ctx context.Context,
	invProv handoffInventoryProvider,
	ctxProv handoffContextProvider,
	sessionID, agentID int64,
	perThread int,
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
	if len(loaded.threads) == 0 {
		return loaded
	}
	tids := make([]int64, 0, len(loaded.threads))
	for _, t := range loaded.threads {
		tids = append(tids, t.ID)
	}
	if rm, err := invProv.ListRecentThreadMessages(ctx, sessionID, tids, perThread); err == nil {
		loaded.recent = rm
	}
	if ctxProv != nil {
		if d, err := ctxProv.ListHandoffDecisions(ctx, sessionID, tids); err == nil {
			loaded.decisions = d
		}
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
) string {
	perThread := domain.HandoffLastN
	if fallbackCredit {
		perThread = domain.HandoffFallbackLastN
	}
	var invProv handoffInventoryProvider
	if hr := s.handoffRepo(); hr != nil {
		invProv = hr
	}
	ctxProv, _ := s.repo.(handoffContextProvider)
	loaded := loadHandoffContext(ctx, invProv, ctxProv, sess.ID, sess.AgentID, perThread, now)
	originalRole, originalBrief := s.resolveHandoffOriginalContext(ctx, sess)
	brief := domain.BuildSuccessorInstruction(domain.HandoffInstructionInput{
		Requester:      requesterLabel,
		OldSession:     sessionDisplayLabel(sess),
		HandoffNote:    note,
		OriginalRole:   originalRole,
		OriginalBrief:  originalBrief,
		Threads:        loaded.threads,
		Choice:         choice,
		Launched:       loaded.launched,
		RecentMessages: loaded.recent,
		Decisions:      loaded.decisions,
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
// a credit-exhaustion relaunch, enriching it with the original role/brief and
// durable thread decisions when the repository can resolve them.
func (s *WorkerService) buildRescueHandoffInstruction(
	ctx context.Context,
	sess ports.WorkerCreditSession,
	cause domain.UnavailableCause,
	targetTool, targetModel, reasoning string,
	now time.Time,
) string {
	invProv, _ := s.repo.(handoffInventoryProvider)
	ctxProv, _ := s.repo.(handoffContextProvider)
	loaded := loadHandoffContext(ctx, invProv, ctxProv, sess.SessionID, sess.AgentID, domain.HandoffFallbackLastN, now)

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
		Requester:      "Agora",
		OldSession:     oldLabel,
		OriginalRole:   originalRole,
		OriginalBrief:  originalBrief,
		EmergencyCause: cause,
		Threads:        loaded.threads,
		Choice:         choice,
		Launched:       loaded.launched,
		RecentMessages: loaded.recent,
		Decisions:      loaded.decisions,
		FallbackCredit: true,
	})
}
