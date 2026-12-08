package app

import (
	"context"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

type postConductCapture struct {
	evaluated            bool
	agentID              int64
	sessionID            *int64
	ownerUserID          *int64
	threadID             int64
	kind                 string
	contentLen           int
	hasOptions           bool
	openQuestion         bool
	isQuestionForHuman   bool
	run                  int
	gapSec               *int
	prevChars            *int
	pendingDeliveryTotal int
	winnerRule           string
	alsoTriggered        []string
	isLongWithSummary    bool
	isGoodHumanQuestion  bool
	journalWaited        bool
	burstClean           bool
}

func optionalPositiveInt64(v int64) *int64 {
	if v <= 0 {
		return nil
	}
	cp := v
	return &cp
}

func resolveOwnerID(preferred *int64, fallback int64) *int64 {
	if preferred != nil && *preferred > 0 {
		cp := *preferred
		return &cp
	}
	return optionalPositiveInt64(fallback)
}

func recordConductGuardrailBlock(
	ctx context.Context,
	repo ports.ConductRepository,
	actor domain.Actor,
	threadID int64,
	ownerUserID *int64,
	action string,
	now time.Time,
	err error,
) {
	if repo == nil || err == nil || actor.Kind != domain.ActorSession {
		return
	}
	status, env := domain.ToErrorResponse(err)
	if !domain.IsConductGuardrailCode(env.Error) {
		return
	}
	meta := map[string]any{}
	if action != "" {
		meta["action"] = action
	}
	_ = repo.RecordConductEvent(ctx, domain.ConductEventRecord{
		At:          now,
		Rule:        string(env.Error),
		Outcome:     domain.ConductOutcomeBlocked,
		AgentID:     optionalPositiveInt64(actor.AgentID),
		SessionID:   optionalPositiveInt64(actor.SessionID),
		ThreadID:    optionalPositiveInt64(threadID),
		OwnerUserID: resolveOwnerID(ownerUserID, actor.UserID),
		HTTPStatus:  &status,
		Meta:        meta,
	})
}

func recordPostMessageConduct(
	ctx context.Context,
	repo ports.ConductRepository,
	c postConductCapture,
	now time.Time,
) {
	if repo == nil || !c.evaluated {
		return
	}
	agentPtr := optionalPositiveInt64(c.agentID)
	threadPtr := optionalPositiveInt64(c.threadID)

	if c.winnerRule != "" {
		meta := map[string]any{
			"kind": c.kind,
		}
		if len(c.alsoTriggered) > 0 {
			meta["also_triggered"] = c.alsoTriggered
		}
		switch c.winnerRule {
		case domain.ConductRuleTooLong:
			meta["char_len"] = c.contentLen
		case domain.ConductRuleQuestionTooThin, domain.ConductRuleOpenQuestion:
			meta["char_len"] = c.contentLen
			meta["has_options"] = c.hasOptions
			meta["open_question"] = c.openQuestion
		case domain.ConductRuleJournal:
			meta["run"] = c.run
			meta["is_question"] = c.isQuestionForHuman
			if c.gapSec != nil {
				meta["gap_sec"] = *c.gapSec
			}
		case domain.ConductRuleBurst:
			if c.gapSec != nil {
				meta["gap_sec"] = *c.gapSec
			}
			if c.prevChars != nil {
				meta["prev_chars"] = *c.prevChars
			}
			meta["pending_delivery_total"] = c.pendingDeliveryTotal
		}
		_ = repo.RecordConductEvent(ctx, domain.ConductEventRecord{
			At:          now,
			Rule:        c.winnerRule,
			Outcome:     domain.ConductOutcomeReminded,
			AgentID:     agentPtr,
			SessionID:   c.sessionID,
			ThreadID:    threadPtr,
			OwnerUserID: c.ownerUserID,
			Meta:        meta,
		})
	}

	if c.sessionID == nil || *c.sessionID <= 0 {
		return
	}
	followed := domain.ConductEventRecord{
		At:          now,
		AgentID:     agentPtr,
		SessionID:   c.sessionID,
		ThreadID:    threadPtr,
		OwnerUserID: c.ownerUserID,
	}
	since := now.Add(-domain.ConductFollowWindowMessage)
	if c.isLongWithSummary {
		_ = repo.ResolveLatestSessionReminder(ctx, *c.sessionID, []string{domain.ConductRuleTooLong}, nil, since, followed)
	}
	if c.isGoodHumanQuestion {
		_ = repo.ResolveLatestSessionReminder(
			ctx,
			*c.sessionID,
			[]string{domain.ConductRuleQuestionTooThin, domain.ConductRuleOpenQuestion},
			nil,
			since,
			followed,
		)
	}
	if c.journalWaited && c.threadID > 0 {
		_ = repo.ResolveLatestSessionReminder(ctx, *c.sessionID, []string{domain.ConductRuleJournal}, threadPtr, since, followed)
	}
	if c.burstClean && c.threadID > 0 {
		_ = repo.ResolveLatestSessionReminder(ctx, *c.sessionID, []string{domain.ConductRuleBurst}, threadPtr, since, followed)
	}
}

func recordGoalConduct(
	ctx context.Context,
	repo ports.ConductRepository,
	threadID int64,
	goal string,
	confirmed bool,
	origin string,
	agentID *int64,
	sessionID *int64,
	ownerUserID *int64,
	now time.Time,
) {
	if repo == nil || threadID <= 0 {
		return
	}
	threadPtr := optionalPositiveInt64(threadID)
	followed := domain.ConductEventRecord{
		At:          now,
		AgentID:     agentID,
		SessionID:   sessionID,
		ThreadID:    threadPtr,
		OwnerUserID: ownerUserID,
	}
	if origin != "create_thread" {
		_ = repo.ResolveThreadReminders(
			ctx,
			threadID,
			domain.ConductRuleGoalStale,
			now.Add(-domain.ConductFollowWindowGoalStale),
			followed,
		)
	}
	if confirmed || strings.TrimSpace(goal) == "" {
		return
	}
	triggers := domain.DetectVolatileGoalTriggers(goal)
	if len(triggers) > 0 {
		_ = repo.RecordConductEvent(ctx, domain.ConductEventRecord{
			At:          now,
			Rule:        domain.ConductRuleVolatileGoal,
			Outcome:     domain.ConductOutcomeReminded,
			AgentID:     agentID,
			SessionID:   sessionID,
			ThreadID:    threadPtr,
			OwnerUserID: ownerUserID,
			Meta: map[string]any{
				"triggers": triggers,
				"origin":   origin,
			},
		})
	} else if origin != "create_thread" {
		_ = repo.ResolveThreadReminders(
			ctx,
			threadID,
			domain.ConductRuleVolatileGoal,
			now.Add(-domain.ConductFollowWindowMessage),
			followed,
		)
	}
}

func recordHandoffNoteConduct(
	ctx context.Context,
	repo ports.ConductRepository,
	note string,
	agentID int64,
	sessionID int64,
	ownerUserID *int64,
	now time.Time,
) {
	if repo == nil || strings.TrimSpace(note) == "" {
		return
	}
	agentPtr := optionalPositiveInt64(agentID)
	sessionPtr := optionalPositiveInt64(sessionID)
	missing := domain.HandoffMissingSectionCount(note)
	if missing > 0 {
		_ = repo.RecordConductEvent(ctx, domain.ConductEventRecord{
			At:          now,
			Rule:        domain.ConductRuleHandoffMissingSections,
			Outcome:     domain.ConductOutcomeReminded,
			AgentID:     agentPtr,
			SessionID:   sessionPtr,
			OwnerUserID: ownerUserID,
			Meta: map[string]any{
				"missing_count": missing,
			},
		})
	} else if agentID > 0 {
		_ = repo.ResolveLatestAgentReminder(
			ctx,
			agentID,
			domain.ConductRuleHandoffMissingSections,
			now.Add(-domain.ConductFollowWindowHandoff),
			domain.ConductEventRecord{
				At:          now,
				AgentID:     agentPtr,
				SessionID:   sessionPtr,
				OwnerUserID: ownerUserID,
			},
		)
	}
}
