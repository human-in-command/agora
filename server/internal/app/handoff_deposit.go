package app

// Handoff note deposits: attachment completion and post-attach follow-up.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"odea/server/internal/domain"
	"odea/shared/apiv3"
)

func (s *OrchestrationService) completeHandoffInAttachTx(
	txCtx context.Context,
	act domain.Action,
	sess domain.SessionDetail,
	paramHandoffID int64,
	now time.Time,
) (bool, int64, []domain.HandoffTransferredThread, error) {
	handoff, hasHandoff := s.resolveAttachHandoff(txCtx, act, paramHandoffID)
	if !hasHandoff {
		return false, 0, nil, nil
	}
	oldSess, hasOldSess, predLabel := s.attachPredecessor(txCtx, handoff)
	switch handoff.State {
	case domain.HandoffStateLaunch, domain.HandoffStateNote:
		handled, err := s.checkHandoffAttachmentGuard(txCtx, handoff, oldSess, hasOldSess, sess, predLabel, now)
		if err != nil {
			return false, 0, nil, err
		}
		if handled {
			return false, 0, nil, nil
		}
		done, transferredThreads, err := s.completeAttachedHandoff(txCtx, handoff, oldSess, sess, predLabel, now)
		if err != nil {
			return false, 0, nil, err
		}
		if done {
			return true, handoff.ID, transferredThreads, nil
		}
	case domain.HandoffStateAbandoned:
		if err := s.noteLateSuccessorOnAbandoned(txCtx, handoff, sess, predLabel, now); err != nil {
			return false, 0, nil, err
		}
	}
	return false, 0, nil, nil
}

// resolveAttachHandoff resolves the handoff by param ID first, then by action.
func (s *OrchestrationService) resolveAttachHandoff(txCtx context.Context, act domain.Action, paramHandoffID int64) (domain.Handoff, bool) {
	if paramHandoffID > 0 {
		if h, hErr := s.repo.GetHandoffByID(txCtx, paramHandoffID); hErr == nil {
			return h, true
		}
	}
	if h, hErr := s.repo.GetHandoffByActionID(txCtx, act.ID); hErr == nil {
		return h, true
	}
	return domain.Handoff{}, false
}

// attachPredecessor resolves the predecessor session and its display label.
func (s *OrchestrationService) attachPredecessor(txCtx context.Context, handoff domain.Handoff) (domain.SessionDetail, bool, string) {
	predLabel := fmt.Sprintf("session #%d", handoff.SessionID)
	var oldSess domain.SessionDetail
	hasOldSess := false
	if s.sessions != nil {
		if os, oldErr := s.sessions.GetSessionByID(txCtx, handoff.SessionID); oldErr == nil {
			oldSess = os
			hasOldSess = true
			predLabel = fmt.Sprintf("%s#%s", os.Handle(), os.Code)
		}
	}
	return oldSess, hasOldSess, predLabel
}

// checkHandoffAttachmentGuard guards against cross-agent / mismatched machine
// or repository attachments, abandoning the handoff on a mismatch.
func (s *OrchestrationService) checkHandoffAttachmentGuard(txCtx context.Context, handoff domain.Handoff, oldSess domain.SessionDetail, hasOldSess bool, sess domain.SessionDetail, predLabel string, now time.Time) (bool, error) {
	if !hasOldSess {
		return false, nil
	}
	expectedTool := ""
	if len(handoff.Parameters) > 0 {
		var pMap map[string]any
		if json.Unmarshal(handoff.Parameters, &pMap) == nil {
			if t, ok := pMap["tool"].(string); ok {
				expectedTool = strings.TrimSpace(t)
			}
			if tc, ok := pMap["tool_changed"].(bool); ok && !tc {
				expectedTool = ""
			}
		}
	}
	reason := domain.CheckHandoffAttachment(
		oldSess.AgentID, sess.AgentID,
		oldSess.MachineID, sess.MachineID,
		oldSess.Repo, sess.Repo,
		expectedTool,
	)
	if reason == "" {
		return false, nil
	}
	abandoned, abErr := s.repo.AbandonHandoff(txCtx, handoff.ID, reason, now)
	if abErr != nil {
		return false, abErr
	}
	if abandoned && oldSess.EndedAt == nil {
		oid := oldSess.ID
		if _, bErr := s.repo.InsertSessionBreadcrumb(txCtx, oldSess.AgentID, &oid, domain.BreadcrumbKindSignal, domain.HandoffLineAbandoned(reason), now); bErr != nil {
			return false, bErr
		}
	}
	if err := s.repo.SetAbandonedHandoffSuccessor(txCtx, handoff.ID, sess.ID); err != nil {
		return false, err
	}
	sid := sess.ID
	if _, bErr := s.repo.InsertSessionBreadcrumb(txCtx, sess.AgentID, &sid, domain.BreadcrumbKindSignal, domain.HandoffLineLateSuccessor(predLabel), now); bErr != nil {
		return false, bErr
	}
	return true, nil
}

// completeAttachedHandoff completes the handoff attachment for a successor.
func (s *OrchestrationService) completeAttachedHandoff(txCtx context.Context, handoff domain.Handoff, oldSess domain.SessionDetail, sess domain.SessionDetail, predLabel string, now time.Time) (bool, []domain.HandoffTransferredThread, error) {
	succLabel := fmt.Sprintf("%s#%s", sess.Handle(), sess.Code)
	relayContent := domain.HandoffLineContent(predLabel, succLabel)
	evData := s.handoffEventData(txCtx, handoff, oldSess)
	evData["successor_session_id"] = sess.ID
	evData["predecessor"] = predLabel
	evData["invited"] = succLabel
	relayEvData, _ := json.Marshal(evData)
	done, transferredThreads, txErr := s.repo.CompleteHandoffAttachment(
		txCtx, handoff.ID, handoff.SessionID, sess.AgentID, sess.ID, relayContent, relayEvData, now,
	)
	if txErr != nil {
		return false, nil, txErr
	}
	return done, transferredThreads, nil
}

// noteLateSuccessorOnAbandoned links the successor to an abandoned handoff.
func (s *OrchestrationService) noteLateSuccessorOnAbandoned(txCtx context.Context, handoff domain.Handoff, sess domain.SessionDetail, predLabel string, now time.Time) error {
	if err := s.repo.SetAbandonedHandoffSuccessor(txCtx, handoff.ID, sess.ID); err != nil {
		return err
	}
	sid := sess.ID
	line := domain.HandoffLineLateSuccessor(predLabel)
	if _, bErr := s.repo.InsertSessionBreadcrumb(txCtx, sess.AgentID, &sid, domain.BreadcrumbKindSignal, line, now); bErr != nil {
		return bErr
	}
	return nil
}

// afterHandoffAttached runs post-commit follow-up once a successor attaches to a handoff:
// terminates an idle Odea-spawned predecessor immediately, defers a mid-turn predecessor
// for gentle end (capped at 5m), or marks an externally managed predecessor as handed off.
func (s *OrchestrationService) afterHandoffAttached(ctx context.Context, handoffID int64, succSess domain.SessionDetail, now time.Time) {
	if s.sessions == nil || handoffID <= 0 {
		return
	}
	handoff, err := s.repo.GetHandoffByID(ctx, handoffID)
	if err != nil || handoff.State != domain.HandoffStateDone {
		return
	}
	oldSess, err := s.sessions.GetSessionByID(ctx, handoff.SessionID)
	if err != nil {
		return
	}
	gentle := true
	if len(handoff.Parameters) > 0 {
		var pMap map[string]any
		if json.Unmarshal(handoff.Parameters, &pMap) == nil {
			if fc, ok := pMap["fallback_credit"].(bool); ok && fc {
				gentle = false
			}
			// Its successor starts in the same folder: it ends at once.
			if sw, ok := pMap[domain.HandoffParamCreditSwitch].(bool); ok && sw {
				gentle = false
			}
		}
	}
	if gentle && s.ephemeral == nil {
		// Without a live presence store we cannot confirm whether the predecessor
		// is mid-turn; leave wait_ends_at armed for FinishHandoffIfIdle / sweeper.
		_ = s.repo.SetHandoffPendingEnd(ctx, handoff.ID, now)
		return
	}
	succLabel := sessionDisplayLabel(succSess)
	s.finishOldSession(ctx, handoff, oldSess, succLabel, gentle, now)
}

// DepositHandoffNote deposits a handoff note for an active handoff and launches the successor action.
// Missing continuity headings never block or return 422.
func (s *OrchestrationService) DepositHandoffNote(ctx context.Context, actor domain.Actor, sessionID int64, note string) (domain.Handoff, domain.Action, error) {
	sess, handoff, trimmed, err := s.loadHandoffDepositContext(ctx, actor, sessionID, note)
	if err != nil {
		return domain.Handoff{}, domain.Action{}, err
	}
	now := s.clock.Now().UTC()
	// Warm hibernation: deposit the note, transition to 'hibernated', and
	// immediately terminate the source session without launching a successor.
	if handoff.TriggerKind == domain.HandoffTriggerHibernate {
		return s.depositHibernateHandoffNote(ctx, actor, sess, handoff, trimmed, now)
	}
	var handoffParams map[string]any
	if len(handoff.Parameters) > 0 {
		_ = json.Unmarshal(handoff.Parameters, &handoffParams)
	}
	prep, err := s.prepareHandoffDepositLaunch(ctx, actor, sess, handoff, handoffParams)
	if err != nil {
		return domain.Handoff{}, domain.Action{}, err
	}
	launchParams := s.buildHandoffDepositParams(ctx, actor, sess, handoff, prep, handoffParams, trimmed, now)
	updatedHandoff, launchAction, stageLines, err := s.launchHandoffDeposit(ctx, actor, sess, handoff, prep, trimmed, now, launchParams)
	if err != nil {
		return domain.Handoff{}, domain.Action{}, err
	}
	s.publishHandoffStageLines(ctx, updatedHandoff.ID, stageLines, now)
	s.publishMachineWake(ctx, sess.MachineID, "action.requested", map[string]any{
		"action_id":  launchAction.ID,
		"type":       launchAction.Type,
		"handoff_id": updatedHandoff.ID,
	})
	ownerID := sess.OwnerUserID
	recordHandoffNoteConduct(ctx, s.conductRepo, s.logger, trimmed, sess.AgentID, sess.ID, &ownerID, now)
	return updatedHandoff, launchAction, nil
}

// loadHandoffDepositContext validates the actor and note and loads the
// session and its active handoff note.
func (s *OrchestrationService) loadHandoffDepositContext(ctx context.Context, actor domain.Actor, sessionID int64, note string) (domain.SessionDetail, domain.Handoff, string, error) {
	if !actor.IsAuthenticated() || actor.Kind == domain.ActorGateway {
		return domain.SessionDetail{}, domain.Handoff{}, "", domain.Forbidden(
			apiv3.CodeAccessDenied,
			"Authentication is required to deposit a handoff note.",
			"Authenticate as the owning session or operator.",
		)
	}
	if actor.Kind == domain.ActorSession && actor.SessionID != sessionID {
		return domain.SessionDetail{}, domain.Handoff{}, "", domain.Forbidden(
			apiv3.CodeForeignSession,
			"A session may only deposit its own handoff note.",
			"Target your own session identifier.",
		)
	}
	trimmed := strings.TrimSpace(note)
	if trimmed == "" || len(trimmed) > domain.HandoffNoteMaxBase {
		return domain.SessionDetail{}, domain.Handoff{}, "", domain.InvalidInput(
			apiv3.CodeEmptyHandoffNote,
			"Handoff note must be between 1 and 200000 characters.",
			"Provide a non-empty handoff note.",
			apiv3.FieldProblem{Name: "note", Problem: "must be non-empty and <= 200000 characters"},
		)
	}
	sess, err := s.sessions.GetSessionByID(ctx, sessionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.SessionDetail{}, domain.Handoff{}, "", domain.NotFound(
				apiv3.CodeUnknownSession,
				fmt.Sprintf("Session %d was not found.", sessionID),
				"Verify the session identifier.",
			)
		}
		return domain.SessionDetail{}, domain.Handoff{}, "", err
	}
	if sess.OwnerUserID != actor.UserID {
		return domain.SessionDetail{}, domain.Handoff{}, "", domain.Forbidden(
			apiv3.CodeForeignSession,
			"Session belongs to another owner.",
			"Target a session within your own workspace.",
		)
	}
	if ref := domain.CheckSessionScope(actor, sess.MachineID); ref != nil {
		return domain.SessionDetail{}, domain.Handoff{}, "", ref
	}
	handoff, err := s.repo.GetActiveHandoffBySession(ctx, sessionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.SessionDetail{}, domain.Handoff{}, "", domain.NotFound(
				apiv3.CodeNoHandoff,
				fmt.Sprintf("No active handoff was found for session %d.", sessionID),
				"Request a handoff before depositing a handoff note.",
			)
		}
		return domain.SessionDetail{}, domain.Handoff{}, "", err
	}
	if handoff.State != domain.HandoffStateNote {
		return domain.SessionDetail{}, domain.Handoff{}, "", domain.Conflict(
			apiv3.CodeHandoffInProgress,
			fmt.Sprintf("Handoff %d is already in state %q.", handoff.ID, handoff.State),
			"A handoff note has already been deposited.",
		)
	}
	return sess, handoff, trimmed, nil
}

// depositHibernateHandoffNote deposits a warm-hibernation note and terminates
// the source session without launching a successor.
func (s *OrchestrationService) depositHibernateHandoffNote(ctx context.Context, actor domain.Actor, sess domain.SessionDetail, handoff domain.Handoff, trimmed string, now time.Time) (domain.Handoff, domain.Action, error) {
	var updatedHandoff domain.Handoff
	var stageLines []domain.HandoffTransferredThread
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var txErr error
		updatedHandoff, txErr = s.repo.UpdateHandoffNoteAndHibernate(txCtx, handoff.ID, trimmed, now)
		if txErr != nil {
			return txErr
		}
		stageLines, txErr = s.postHandoffNoteDepositedLinesTx(txCtx, updatedHandoff, sess, true, now)
		return txErr
	})
	if err != nil {
		if errors.Is(err, domain.ErrConflict) {
			return domain.Handoff{}, domain.Action{}, domain.Conflict(
				apiv3.CodeHandoffInProgress,
				fmt.Sprintf("Handoff %d is no longer waiting for a handoff note.", handoff.ID),
				"A handoff note has already been deposited.",
			)
		}
		return domain.Handoff{}, domain.Action{}, err
	}
	s.publishHandoffStageLines(ctx, updatedHandoff.ID, stageLines, now)
	ownerID := sess.OwnerUserID
	recordHandoffNoteConduct(ctx, s.conductRepo, s.logger, trimmed, sess.AgentID, sess.ID, &ownerID, now)
	termAct, termErr := s.terminateSessionWithReason(ctx, actor, sess.ID, "Warm hibernation: handoff note deposited.", apiv3.SessionEndHibernated)
	if termErr != nil {
		var domErr *domain.Refusal
		if !errors.As(termErr, &domErr) || domErr.Code != apiv3.CodeSessionEnded {
			logger := s.logger
			if logger == nil {
				logger = slog.Default()
			}
			logger.Warn("warm hibernation source session terminate failed",
				slog.Int64("handoff_id", updatedHandoff.ID),
				slog.Int64("session_id", sess.ID),
				slog.String("error", termErr.Error()),
			)
		}
	}
	return updatedHandoff, termAct, nil
}

// prepareHandoffDepositLaunch re-prepares the successor launch from the
// stored handoff parameters, falling back cleanly when they no longer pass.
func (s *OrchestrationService) prepareHandoffDepositLaunch(ctx context.Context, actor domain.Actor, sess domain.SessionDetail, handoff domain.Handoff, handoffParams map[string]any) (preparedHandoff, error) {
	storedTool, _ := handoffParams["tool"].(string)
	storedModel, _ := handoffParams["model"].(string)
	storedReasoning, _ := handoffParams["reasoning"].(string)
	storedLevel, _ := handoffParams["level"].(string)
	storedFallback, _ := handoffParams["fallback_credit"].(bool)
	prep, prepErr := s.prepareHandoffLaunch(ctx, sess, RequestHandoffInput{
		Tool:        storedTool,
		Model:       storedModel,
		Reasoning:   storedReasoning,
		Level:       storedLevel,
		Reason:      handoff.Reason,
		TriggerKind: handoff.TriggerKind,
	})
	if prepErr != nil {
		// Fall back cleanly if stored parameters fail re-validation.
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
		// The data marks hold whatever made the preparation fail.
		project, err := s.loadHandoffProject(ctx, sess)
		if err != nil {
			return preparedHandoff{}, err
		}
		if err := project.check(prep.Tool, prep.Model); err != nil {
			return preparedHandoff{}, err
		}
		prep.Project = project
	}
	if storedFallback {
		prep.FallbackCredit = true
	}
	prep.LaunchChoice = domain.ChoiceOfMap(handoffParams)
	// A setup the arbitration chose, whose subscription was set aside since the
	// request (suspended, paused after a usage limit), is arbitrated again at the
	// same level, as a launch would: one arbitration, not a second rule.
	rearbitrated, err := s.rearbitrateSetAsideChoice(ctx, sess, handoff, &prep, storedLevel)
	if err != nil {
		return preparedHandoff{}, err
	}
	if !rearbitrated {
		// The level was arbitrated at the request: what it said then still holds.
		prep.LevelFallback = levelFallbackOf(handoffParams)
		if prep.Choice != nil {
			prep.Choice.Fallback = prep.LevelFallback
		}
	}
	// The account may have been suspended since the handoff was requested.
	if err := s.checkHandoffToolNotSuspended(ctx, sess, prep.Tool); err != nil {
		return preparedHandoff{}, err
	}
	// The project's approval may have changed since the handoff was requested.
	if err := s.checkHandoffRepositoryApproved(ctx, actor, sess, prep.Tool); err != nil {
		return preparedHandoff{}, err
	}
	if iso, ok := handoffParams["isolation"].(string); ok && strings.TrimSpace(iso) != "" && prep.Isolation == "" {
		if !prep.ToolChanged || domain.ToolSupportsIsolation(prep.Tool) {
			prep.Isolation = strings.TrimSpace(iso)
		}
	}
	return prep, nil
}

// handoffDepositLaunchParams holds the built deposit launch parameters.
type handoffDepositLaunchParams struct {
	paramsJSON      []byte
	originThreadID  *int64
	targetInstID    *int64
	targetAccountID *int64
	handle          string
	reqAgentID      *int64
	reqSessionID    *int64
}

// buildHandoffDepositParams builds the spawn action parameters for a deposit.
func (s *OrchestrationService) buildHandoffDepositParams(ctx context.Context, actor domain.Actor, sess domain.SessionDetail, handoff domain.Handoff, prep preparedHandoff, handoffParams map[string]any, trimmed string, now time.Time) handoffDepositLaunchParams {
	handoffName := strings.TrimSpace(sess.Role)
	if handoffName == "" {
		handoffName = strings.TrimSpace(sess.AgentName)
	}
	if handoffName == "" {
		handoffName = prep.Tool
	}
	requesterLabel := strings.TrimSpace(handoff.RequesterHandle)
	if requesterLabel == "" {
		requesterLabel = actor.Handle()
	}
	if requesterLabel == "" {
		requesterLabel = sess.Handle()
	}
	instruction := s.buildSuccessorInstruction(ctx, sess, requesterLabel, trimmed, prep.Choice, prep.FallbackCredit, now, false)
	originalRole, originalBrief := s.resolveHandoffOriginalContext(ctx, sess)
	paramsMap := map[string]any{
		"machine_id":             sess.MachineID,
		"machine":                sess.MachineName,
		"predecessor_id":         sess.ID,
		"predecessor_session_id": sess.ID,
		"handoff_id":             handoff.ID,
		"tool":                   prep.Tool,
		"repo":                   sess.Repo,
		"repository":             sess.Repo,
		"cwd":                    sess.CWD,
		"folder":                 sess.CWD,
		"role":                   sess.Role,
		"name":                   handoffName,
		"brief":                  trimmed,
		"instruction":            instruction,
		"handoff_note_len":       len(trimmed),
	}
	addOriginalHandoffContext(paramsMap, originalRole, originalBrief)
	applyHandoffOptionalParams(paramsMap, prep, parsePositiveInt64Value(handoffParams["approved_by"]))
	var originThreadID *int64
	if rawTID, ok := handoffParams["thread_id"]; ok {
		if tid := parsePositiveInt64Value(rawTID); tid > 0 {
			paramsMap["thread_id"] = tid
			originThreadID = &tid
		}
	}
	targetInstID, targetAccountID, resolvedProv, ownerAccounts := s.handoffSpawnActionTarget(ctx, sess, prep)
	populateActionAccountParams(paramsMap, targetAccountID, resolvedProv, ownerAccounts)
	paramsJSON, _ := json.Marshal(paramsMap)
	var reqAgentID, reqSessionID *int64
	if actor.AgentID > 0 {
		aid := actor.AgentID
		reqAgentID = &aid
	}
	if actor.SessionID > 0 {
		sid := actor.SessionID
		reqSessionID = &sid
	}
	handle := actor.Handle()
	if handle == "" {
		handle = sess.Handle()
	}
	return handoffDepositLaunchParams{
		paramsJSON:      paramsJSON,
		originThreadID:  originThreadID,
		targetInstID:    targetInstID,
		targetAccountID: targetAccountID,
		handle:          handle,
		reqAgentID:      reqAgentID,
		reqSessionID:    reqSessionID,
	}
}

// launchHandoffDeposit creates the successor spawn action and marks the
// handoff note launched, in one transaction.
func (s *OrchestrationService) launchHandoffDeposit(ctx context.Context, actor domain.Actor, sess domain.SessionDetail, handoff domain.Handoff, prep preparedHandoff, trimmed string, now time.Time, launchParams handoffDepositLaunchParams) (domain.Handoff, domain.Action, []domain.HandoffTransferredThread, error) {
	var (
		updatedHandoff domain.Handoff
		launchAction   domain.Action
		stageLines     []domain.HandoffTransferredThread
	)
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var txErr error
		launchAction, txErr = s.repo.CreateAction(txCtx, domain.Action{
			Type:                 domain.ActionTypeSessionSpawn,
			TargetSessionID:      nil,
			TargetInstallationID: launchParams.targetInstID,
			TargetToolAccountID:  launchParams.targetAccountID,
			RequesterKind:        requesterKindOf(actor),
			RequesterAgentID:     launchParams.reqAgentID,
			RequesterSessionID:   launchParams.reqSessionID,
			RequesterHandle:      launchParams.handle,
			OriginThreadID:       launchParams.originThreadID,
			Depth:                prep.Depth,
			State:                domain.ActionStateRequested,
			Parameters:           launchParams.paramsJSON,
			RequestedAt:          now,
		})
		if txErr != nil {
			return txErr
		}
		updatedHandoff, txErr = s.repo.UpdateHandoffNoteAndLaunch(txCtx, handoff.ID, trimmed, launchAction.ID, now)
		if txErr != nil {
			return txErr
		}
		stageLines, txErr = s.postHandoffDepositAndLaunchLinesTx(txCtx, updatedHandoff, sess, launchAction.ID, now)
		return txErr
	})
	if err != nil {
		return domain.Handoff{}, domain.Action{}, nil, err
	}
	return updatedHandoff, launchAction, stageLines, nil
}

// rearbitrateSetAsideChoice replaces the stored setup of a handoff by a fresh
// arbitration at the same level when the arbitration chose it and its
// subscription is set aside now. It reports whether it did. When nothing else
// serves the level, the stored setup stays and the suspension check that follows
// refuses it as before.
func (s *OrchestrationService) rearbitrateSetAsideChoice(ctx context.Context, sess domain.SessionDetail, handoff domain.Handoff, prep *preparedHandoff, level string) (bool, error) {
	if prep.LaunchChoice != domain.ChoiceOdea || sess.OwnerUserID <= 0 {
		return false, nil
	}
	_, _, provider, accounts := s.handoffSpawnActionTarget(ctx, sess, *prep)
	if !domain.StoredChoiceNeedsArbitration(prep.LaunchChoice, provider, accounts, s.clock.Now().UTC()) {
		return false, nil
	}
	alt, err := s.prepareHandoffLaunch(ctx, sess, RequestHandoffInput{
		Level:       level,
		Reason:      handoff.Reason,
		TriggerKind: handoff.TriggerKind,
		UnknownRank: domain.StandardRank,
	})
	if err != nil || strings.TrimSpace(alt.Tool) == "" {
		return false, nil
	}
	alt.LaunchChoice = domain.ChoiceOdea
	alt.FallbackCredit = alt.FallbackCredit || prep.FallbackCredit
	if alt.Isolation == "" {
		alt.Isolation = prep.Isolation
	}
	*prep = alt
	return true, nil
}
