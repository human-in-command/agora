package app

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

const conductRecordTimeout = 2 * time.Second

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
	burstFollowed        bool
}

func conductLogger(l *slog.Logger) *slog.Logger {
	if l != nil {
		return l
	}
	return slog.Default()
}

func detachedConductContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithTimeout(context.WithoutCancel(ctx), conductRecordTimeout)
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
	logger *slog.Logger,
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
	recCtx, cancel := detachedConductContext(ctx)
	defer cancel()
	if recErr := repo.RecordConductEvent(recCtx, domain.ConductEventRecord{
		At:          now,
		Rule:        string(env.Error),
		Outcome:     domain.ConductOutcomeBlocked,
		AgentID:     optionalPositiveInt64(actor.AgentID),
		SessionID:   optionalPositiveInt64(actor.SessionID),
		ThreadID:    optionalPositiveInt64(threadID),
		OwnerUserID: resolveOwnerID(ownerUserID, actor.UserID),
		HTTPStatus:  &status,
		Meta:        meta,
	}); recErr != nil {
		conductLogger(logger).Warn("conduct event recording failed",
			slog.String("op", "record_guardrail_block"),
			slog.String("rule", string(env.Error)),
			slog.Any("error", recErr),
		)
	}
}

func recordPostMessageConduct(
	ctx context.Context,
	repo ports.ConductRepository,
	logger *slog.Logger,
	c postConductCapture,
	now time.Time,
) {
	if repo == nil || !c.evaluated {
		return
	}
	var followRules []string
	if c.sessionID != nil && *c.sessionID > 0 && c.threadID > 0 {
		if c.isLongWithSummary {
			followRules = append(followRules, domain.ConductRuleTooLong)
		}
		if c.isGoodHumanQuestion {
			followRules = append(followRules, domain.ConductRuleQuestionTooThin, domain.ConductRuleOpenQuestion)
		}
		if c.journalWaited {
			followRules = append(followRules, domain.ConductRuleJournal)
		}
		if c.burstFollowed {
			followRules = append(followRules, domain.ConductRuleBurst)
		}
	}
	if c.winnerRule == "" && len(followRules) == 0 {
		return
	}

	recCtx, cancel := detachedConductContext(ctx)
	defer cancel()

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
		if err := repo.RecordConductEvent(recCtx, domain.ConductEventRecord{
			At:          now,
			Rule:        c.winnerRule,
			Outcome:     domain.ConductOutcomeReminded,
			AgentID:     agentPtr,
			SessionID:   c.sessionID,
			ThreadID:    threadPtr,
			OwnerUserID: c.ownerUserID,
			Meta:        meta,
		}); err != nil {
			conductLogger(logger).Warn("conduct event recording failed",
				slog.String("op", "record_post_reminder"),
				slog.String("rule", c.winnerRule),
				slog.Any("error", err),
			)
		}
	}

	if len(followRules) == 0 {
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
	if err := repo.ResolveLatestSessionReminder(recCtx, *c.sessionID, followRules, threadPtr, since, followed); err != nil {
		conductLogger(logger).Warn("conduct event recording failed",
			slog.String("op", "resolve_session_reminders"),
			slog.String("rules", strings.Join(followRules, ",")),
			slog.Any("error", err),
		)
	}
}

func recordGoalConduct(
	ctx context.Context,
	repo ports.ConductRepository,
	logger *slog.Logger,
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
	recCtx, cancel := detachedConductContext(ctx)
	defer cancel()

	threadPtr := optionalPositiveInt64(threadID)
	followed := domain.ConductEventRecord{
		At:          now,
		AgentID:     agentID,
		SessionID:   sessionID,
		ThreadID:    threadPtr,
		OwnerUserID: ownerUserID,
	}
	if origin != "create_thread" {
		if err := repo.ResolveThreadReminders(
			recCtx,
			threadID,
			domain.ConductRuleGoalStale,
			now.Add(-domain.ConductFollowWindowGoalStale),
			followed,
		); err != nil {
			conductLogger(logger).Warn("conduct event recording failed",
				slog.String("op", "resolve_goal_stale"),
				slog.String("rule", domain.ConductRuleGoalStale),
				slog.Any("error", err),
			)
		}
	}
	if confirmed || strings.TrimSpace(goal) == "" {
		return
	}
	triggers := domain.DetectVolatileGoalTriggers(goal)
	if len(triggers) > 0 {
		if err := repo.RecordConductEvent(recCtx, domain.ConductEventRecord{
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
		}); err != nil {
			conductLogger(logger).Warn("conduct event recording failed",
				slog.String("op", "record_volatile_goal"),
				slog.String("rule", domain.ConductRuleVolatileGoal),
				slog.Any("error", err),
			)
		}
	} else if origin != "create_thread" {
		if err := repo.ResolveThreadReminders(
			recCtx,
			threadID,
			domain.ConductRuleVolatileGoal,
			now.Add(-domain.ConductFollowWindowMessage),
			followed,
		); err != nil {
			conductLogger(logger).Warn("conduct event recording failed",
				slog.String("op", "resolve_volatile_goal"),
				slog.String("rule", domain.ConductRuleVolatileGoal),
				slog.Any("error", err),
			)
		}
	}
}

func recordHandoffNoteConduct(
	ctx context.Context,
	repo ports.ConductRepository,
	logger *slog.Logger,
	note string,
	agentID int64,
	sessionID int64,
	ownerUserID *int64,
	now time.Time,
) {
	if repo == nil || strings.TrimSpace(note) == "" {
		return
	}
	recCtx, cancel := detachedConductContext(ctx)
	defer cancel()

	agentPtr := optionalPositiveInt64(agentID)
	sessionPtr := optionalPositiveInt64(sessionID)
	missing := domain.HandoffMissingSectionCount(note)
	if missing > 0 {
		if err := repo.RecordConductEvent(recCtx, domain.ConductEventRecord{
			At:          now,
			Rule:        domain.ConductRuleHandoffMissingSections,
			Outcome:     domain.ConductOutcomeReminded,
			AgentID:     agentPtr,
			SessionID:   sessionPtr,
			OwnerUserID: ownerUserID,
			Meta: map[string]any{
				"missing_count": missing,
			},
		}); err != nil {
			conductLogger(logger).Warn("conduct event recording failed",
				slog.String("op", "record_handoff_missing_sections"),
				slog.String("rule", domain.ConductRuleHandoffMissingSections),
				slog.Any("error", err),
			)
		}
	} else if agentID > 0 {
		if err := repo.ResolveLatestAgentReminder(
			recCtx,
			agentID,
			domain.ConductRuleHandoffMissingSections,
			now.Add(-domain.ConductFollowWindowHandoff),
			domain.ConductEventRecord{
				At:          now,
				AgentID:     agentPtr,
				SessionID:   sessionPtr,
				OwnerUserID: ownerUserID,
			},
		); err != nil {
			conductLogger(logger).Warn("conduct event recording failed",
				slog.String("op", "resolve_handoff_missing_sections"),
				slog.String("rule", domain.ConductRuleHandoffMissingSections),
				slog.Any("error", err),
			)
		}
	}
}
