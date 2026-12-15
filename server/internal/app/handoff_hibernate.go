package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"agora/server/internal/domain"
)

// Warm hibernation: the wake-up of a hibernated handoff, and the rules that
// decide which messages wake a sleeping session.

// inheritedSetup returns what a session runs on: its model, effort and level,
// with the depth of its launch chain and the parameters of its last launch.
func (s *OrchestrationService) inheritedSetup(ctx context.Context, sess domain.SessionDetail) (model, reasoning, level string, depth int, prevSpawnParams map[string]any) {
	depth = 1
	if m, rsn, _, mErr := s.repo.GetSessionHandoffMetadata(ctx, sess.ID); mErr == nil {
		model = m
		reasoning = rsn
	}
	if prevSpawn, err := s.repo.GetSessionLastSpawnAction(ctx, sess.ID); err == nil && prevSpawn != nil {
		if prevSpawn.Depth > 0 {
			depth = prevSpawn.Depth
		}
		if len(prevSpawn.Parameters) > 0 {
			_ = json.Unmarshal(prevSpawn.Parameters, &prevSpawnParams)
			level = domain.ParseActionLaunchLevel(prevSpawn.Parameters)
		}
	}
	if model == "" && prevSpawnParams != nil {
		if m, ok := prevSpawnParams["model"].(string); ok {
			model = strings.TrimSpace(m)
		}
	}
	if reasoning == "" && prevSpawnParams != nil {
		if r, ok := prevSpawnParams["reasoning"].(string); ok {
			reasoning = strings.TrimSpace(r)
		}
	}
	return model, reasoning, level, depth, prevSpawnParams
}

// keptSetupHandoff is the setup a warm hibernation keeps for its wake-up: the
// tool, model, effort and level the session runs on. It arbitrates nothing and
// refuses nothing: a sleep costs nothing, and the wake-up checks the setup and
// arbitrates only when it is unavailable.
func (s *OrchestrationService) keptSetupHandoff(ctx context.Context, sess domain.SessionDetail) preparedHandoff {
	tool := inferSessionTool(sess.Adapter, sess.AgentType)
	model, reasoning, level, depth, prevSpawnParams := s.inheritedSetup(ctx, sess)
	return preparedHandoff{
		Tool:          tool,
		Model:         model,
		Reasoning:     reasoning,
		Level:         level,
		Isolation:     domain.IsolationForSuccessor(prevSpawnParams, tool, false),
		CurrentTool:   tool,
		CurrentModel:  model,
		CurrentEffort: reasoning,
		Depth:         depth,
	}
}

// storedToolOutOfCredit reports whether every subscription serving the tool is
// exhausted. A tool that no subscription serves is not out of credit here: the
// launch checks refuse it on their own.
func (s *OrchestrationService) storedToolOutOfCredit(ctx context.Context, sess domain.SessionDetail, tool string, now time.Time) (bool, error) {
	if sess.OwnerUserID <= 0 || strings.TrimSpace(tool) == "" {
		return false, nil
	}
	insts, err := s.repo.ListInstallationsByMachine(ctx, sess.MachineID)
	if err != nil {
		return false, fmt.Errorf("list installations for machine %d: %w", sess.MachineID, err)
	}
	quotas, err := s.repo.ListQuotasByOwner(ctx, sess.OwnerUserID)
	if err != nil {
		return false, fmt.Errorf("list quotas for owner %d: %w", sess.OwnerUserID, err)
	}
	wantTool := domain.NormalizeToolAlias(tool)
	var accountIDs []int64
	seen := make(map[int64]bool)
	addAccount := func(id int64) {
		if id > 0 && !seen[id] {
			seen[id] = true
			accountIDs = append(accountIDs, id)
		}
	}
	for _, inst := range insts {
		if !strings.EqualFold(domain.NormalizeToolAlias(inst.Tool), wantTool) {
			continue
		}
		if inst.ToolAccountID != nil {
			addAccount(*inst.ToolAccountID)
		}
		for _, acc := range inst.Accounts {
			addAccount(acc.ToolAccountID)
		}
	}
	groups := make([][]domain.QuotaWindow, 0, len(accountIDs))
	for _, id := range accountIDs {
		var windows []domain.QuotaWindow
		for _, q := range quotas {
			if q.ToolAccountID == id {
				windows = append(windows, q)
			}
		}
		groups = append(groups, windows)
	}
	return domain.ToolOutOfCredit(groups, now), nil
}

// WakeHibernatedHandoffsForThread atomically wakes all hibernated handoffs
// linked to an open, non-archived thread and spawns their fresh successors
// after re-verifying ZDR, repository approval, and tool suspension policies.
// When excludeSessionID is non-nil, handoffs owned by that session are skipped
// so a session posting while shutting down cannot wake its own hibernated handoff.
func (s *OrchestrationService) WakeHibernatedHandoffsForThread(ctx context.Context, threadID int64, excludeSessionID *int64) (int, error) {
	if threadID <= 0 {
		return 0, nil
	}
	ids, err := s.repo.ListHibernatedHandoffIDsForThread(ctx, threadID, excludeSessionID)
	if err != nil {
		return 0, err
	}
	return s.wakeHibernatedHandoffIDs(ctx, threadID, ids)
}

// WakeHibernatedHandoffsForMessage wakes the hibernated handoffs of a thread
// after a message. A human message wakes all of them. An agent message wakes
// only the sessions it addresses or answers (domain.MessageWakesHibernatedSession).
func (s *OrchestrationService) WakeHibernatedHandoffsForMessage(
	ctx context.Context,
	threadID int64,
	excludeSessionID *int64,
	msg domain.Message,
	replyParentSession *int64,
	humanAuthor bool,
) (int, error) {
	if threadID <= 0 {
		return 0, nil
	}
	ids, err := s.repo.ListHibernatedHandoffIDsForThread(ctx, threadID, excludeSessionID)
	if err != nil {
		return 0, err
	}
	if humanAuthor {
		return s.wakeHibernatedHandoffIDs(ctx, threadID, ids)
	}
	var addressed []int64
	for _, id := range ids {
		h, hErr := s.repo.GetHandoffByID(ctx, id)
		if hErr != nil {
			return 0, hErr
		}
		sess, sErr := s.sessions.GetSessionByID(ctx, h.SessionID)
		if sErr != nil {
			return 0, sErr
		}
		who := domain.SleepingSession{
			SessionID:   h.SessionID,
			AgentID:     h.AgentID,
			AgentName:   sess.AgentName,
			MachineName: sess.MachineName,
			Code:        sess.Code,
		}
		if domain.MessageWakesHibernatedSession(false, msg, who, replyParentSession) {
			addressed = append(addressed, id)
		}
	}
	return s.wakeHibernatedHandoffIDs(ctx, threadID, addressed)
}

// wakeHibernatedHandoffIDs wakes each handoff in turn. A refused wake keeps its
// handoff hibernated and is logged; the first refusal is returned.
func (s *OrchestrationService) wakeHibernatedHandoffIDs(ctx context.Context, threadID int64, ids []int64) (int, error) {
	woken := 0
	var firstErr error
	for _, id := range ids {
		ok, wakeErr := s.wakeHibernatedHandoff(ctx, id, threadID)
		if wakeErr != nil {
			logger := s.logger
			if logger == nil {
				logger = slog.Default()
			}
			logger.Warn("warm hibernation wake refused or failed",
				slog.Int64("handoff_id", id),
				slog.Int64("thread_id", threadID),
				slog.String("error", wakeErr.Error()),
			)
			if firstErr == nil {
				firstErr = wakeErr
			}
			continue
		}
		if ok {
			woken++
		}
	}
	return woken, firstErr
}

func (s *OrchestrationService) wakeHibernatedHandoff(ctx context.Context, handoffID, wakeThreadID int64) (bool, error) {
	now := s.clock.Now().UTC()
	dueAt := now.Add(15 * time.Minute)

	var (
		woken        bool
		sess         domain.SessionDetail
		launchAction domain.Action
		updated      domain.Handoff
		stageLines   []domain.HandoffTransferredThread
	)
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		claimed, claimErr := s.repo.ClaimHibernatedHandoffForLaunch(txCtx, handoffID, dueAt)
		if claimErr != nil {
			if errors.Is(claimErr, domain.ErrConflict) {
				// Another concurrent message or wakeup already claimed this handoff.
				return nil
			}
			return claimErr
		}

		loadedSess, sessErr := s.sessions.GetSessionByID(txCtx, claimed.SessionID)
		if sessErr != nil {
			return sessErr
		}
		sess = loadedSess

		var handoffParams map[string]any
		if len(claimed.Parameters) > 0 {
			_ = json.Unmarshal(claimed.Parameters, &handoffParams)
		}
		storedTool, _ := handoffParams["tool"].(string)
		storedModel, _ := handoffParams["model"].(string)
		storedReasoning, _ := handoffParams["reasoning"].(string)
		storedLevel, _ := handoffParams["level"].(string)
		storedFallback, _ := handoffParams["fallback_credit"].(bool)

		prep, prepErr := s.prepareHandoffLaunch(txCtx, sess, RequestHandoffInput{
			Tool:        storedTool,
			Model:       storedModel,
			Reasoning:   storedReasoning,
			Level:       storedLevel,
			Reason:      claimed.Reason,
			TriggerKind: claimed.TriggerKind,
		})
		// The session's tool, model and effort are kept unless they are
		// unavailable (suspended, absent from the machine, out of credit,
		// refused by the project): only then is another setup arbitrated at
		// the same rank. With a stored model the launch preparation does no
		// credit arbitration, so the credit check is explicit here.
		storedSetup := strings.TrimSpace(storedTool) != "" || strings.TrimSpace(storedModel) != ""
		outOfCredit := false
		if storedSetup {
			var creditErr error
			outOfCredit, creditErr = s.storedToolOutOfCredit(txCtx, sess, storedTool, now)
			if creditErr != nil {
				return creditErr
			}
		}
		if storedSetup && (prepErr != nil || outOfCredit) {
			alt, altErr := s.prepareHandoffLaunch(txCtx, sess, RequestHandoffInput{
				Level:       storedLevel,
				Reason:      claimed.Reason,
				TriggerKind: claimed.TriggerKind,
				UnknownRank: domain.StandardRank,
			})
			if altErr == nil && outOfCredit && strings.EqualFold(domain.NormalizeToolAlias(alt.Tool), domain.NormalizeToolAlias(storedTool)) {
				// Arbitration handed back the exhausted tool itself: no alternative.
				altErr = fmt.Errorf("tool %q is out of credit and no other tool serves session %d", storedTool, sess.ID)
			}
			if altErr == nil {
				prep, prepErr = alt, nil
			} else if outOfCredit {
				// Out of credit with no other setup: the handoff stays hibernated.
				return altErr
			}
		}
		if prepErr != nil {
			prep = preparedHandoff{
				Tool:      strings.TrimSpace(storedTool),
				Model:     strings.TrimSpace(storedModel),
				Reasoning: strings.TrimSpace(storedReasoning),
				Level:     strings.TrimSpace(storedLevel),
				Depth:     1,
			}
			if prep.Tool == "" {
				prep.Tool = inferSessionTool(sess.Adapter, sess.AgentType)
			}
			project, projErr := s.loadHandoffProject(txCtx, sess)
			if projErr != nil {
				return projErr
			}
			if checkErr := project.check(prep.Tool, prep.Model); checkErr != nil {
				return checkErr
			}
			prep.Project = project
		}
		if storedFallback {
			prep.FallbackCredit = true
		}
		prep.LevelFallback = levelFallbackOf(handoffParams)
		if prep.Choice != nil {
			prep.Choice.Fallback = prep.LevelFallback
		}

		// Re-verify non-suspended tool and allowed repository before spawning.
		if err := s.checkHandoffToolNotSuspended(txCtx, sess, prep.Tool); err != nil {
			return err
		}
		opActor := domain.Actor{
			Kind:   domain.ActorOperator,
			UserID: sess.OwnerUserID,
		}
		if err := s.checkHandoffRepositoryApproved(txCtx, opActor, sess, prep.Tool); err != nil {
			return err
		}

		if iso, ok := handoffParams["isolation"].(string); ok && strings.TrimSpace(iso) != "" && prep.Isolation == "" {
			if !prep.ToolChanged || domain.ToolSupportsIsolation(prep.Tool) {
				prep.Isolation = strings.TrimSpace(iso)
			}
		}

		handoffName := strings.TrimSpace(sess.Role)
		if handoffName == "" {
			handoffName = strings.TrimSpace(sess.AgentName)
		}
		if handoffName == "" {
			handoffName = prep.Tool
		}
		requesterLabel := strings.TrimSpace(claimed.RequesterHandle)
		if requesterLabel == "" {
			requesterLabel = sess.Handle()
		}
		note := strings.TrimSpace(claimed.HandoffNote)
		instruction := s.buildSuccessorInstruction(txCtx, sess, requesterLabel, note, prep.Choice, prep.FallbackCredit, now, true)

		originalRole, originalBrief := s.resolveHandoffOriginalContext(txCtx, sess)
		paramsMap := map[string]any{
			"machine_id":             sess.MachineID,
			"machine":                sess.MachineName,
			"predecessor_id":         sess.ID,
			"predecessor_session_id": sess.ID,
			"handoff_id":             claimed.ID,
			"tool":                   prep.Tool,
			"repo":                   sess.Repo,
			"repository":             sess.Repo,
			"cwd":                    sess.CWD,
			"folder":                 sess.CWD,
			"role":                   sess.Role,
			"name":                   handoffName,
			"brief":                  note,
			"instruction":            instruction,
			"handoff_note_len":       len(note),
		}
		addOriginalHandoffContext(paramsMap, originalRole, originalBrief)
		applyHandoffOptionalParams(paramsMap, prep, parsePositiveInt64Value(handoffParams["approved_by"]))
		var originThreadID *int64
		if wakeThreadID > 0 {
			tid := wakeThreadID
			paramsMap["thread_id"] = tid
			originThreadID = &tid
		} else if rawTID, ok := handoffParams["thread_id"]; ok {
			if tid := parsePositiveInt64Value(rawTID); tid > 0 {
				paramsMap["thread_id"] = tid
				originThreadID = &tid
			}
		}
		targetInstID, targetAccountID, resolvedProv, ownerAccounts := s.handoffSpawnActionTarget(txCtx, sess, prep)
		populateActionAccountParams(paramsMap, targetAccountID, resolvedProv, ownerAccounts)
		paramsJSON, _ := json.Marshal(paramsMap)

		var actErr error
		launchAction, actErr = s.repo.CreateAction(txCtx, domain.Action{
			Type:                 domain.ActionTypeSessionSpawn,
			TargetSessionID:      nil,
			TargetInstallationID: targetInstID,
			TargetToolAccountID:  targetAccountID,
			RequesterKind:        "operator",
			RequesterHandle:      requesterLabel,
			OriginThreadID:       originThreadID,
			Depth:                prep.Depth,
			State:                domain.ActionStateRequested,
			Parameters:           paramsJSON,
			RequestedAt:          now,
		})
		if actErr != nil {
			return actErr
		}
		updated, actErr = s.repo.SetHandoffLaunchAction(txCtx, claimed.ID, launchAction.ID)
		if actErr != nil {
			return actErr
		}
		stageLines, actErr = s.postHandoffLaunchRequestedLinesTx(txCtx, updated, sess, launchAction.ID, now)
		if actErr != nil {
			return actErr
		}
		woken = true
		return nil
	})
	if err != nil {
		return false, err
	}
	if !woken {
		return false, nil
	}

	s.publishHandoffStageLines(ctx, updated.ID, stageLines, now)
	s.publishMachineWake(ctx, sess.MachineID, "action.requested", map[string]any{
		"action_id":  launchAction.ID,
		"type":       launchAction.Type,
		"handoff_id": updated.ID,
	})
	return true, nil
}
