package app

// Handoff requests: validation, arbitration and repository approval.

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

// checkHandoffMaxLevel applies the max-tier guardrail to a handoff and
// returns the approval to record, 0 when none applies.
func (s *OrchestrationService) checkHandoffMaxLevel(ctx context.Context, actor domain.Actor, sess domain.SessionDetail, prep preparedHandoff, in RequestHandoffInput) (int64, error) {
	if !domain.RequiresMaxLevelApproval(actor, domain.MaxRank) {
		return 0, nil
	}
	choices, legacy := s.levelConfigOf(ctx, sess.OwnerUserID)
	sameTool := strings.EqualFold(domain.NormalizeToolAlias(prep.Tool), domain.NormalizeToolAlias(prep.CurrentTool))
	if sameTool && prep.Model != "" && domain.CanonicalModelID(prep.Model) == domain.CanonicalModelID(prep.CurrentModel) {
		// Same model: a rise only when its effort is ranked max by the owner.
		if r, ok := domain.EffortVariantRank(prep.Tool, prep.Model, prep.Reasoning, choices, legacy); !ok || r != domain.MaxRank {
			return 0, nil
		}
	}
	if r, ok := domain.EffortVariantRank(prep.CurrentTool, prep.CurrentModel, prep.CurrentEffort, choices, legacy); ok {
		if r == domain.MaxRank {
			return 0, nil
		}
	} else if r, known := domain.EffectiveModelRank(prep.CurrentTool, prep.CurrentModel, choices, legacy); known && r == domain.MaxRank {
		return 0, nil
	}
	var levelRank int
	if strings.TrimSpace(in.Level) != "" {
		levelRank, _ = domain.ParseLevel(in.Level)
	}
	var inst *domain.Installation
	if prep.Model == "" {
		if found, err := s.repo.FindInstallationByMachineAndTool(ctx, sess.MachineID, prep.Tool); err == nil {
			inst = &found
		}
	}
	modelRank, unknownModel := guardedModelRank(prep.Tool, prep.Model, prep.Reasoning, inst, levelRank, choices, legacy)
	return s.checkMaxLevelApproval(ctx, actor, in.ApprovedBy, unknownModel, levelRank, modelRank)
}

// RequestHandoff initiates a relay/handoff for a live session.
func (s *OrchestrationService) RequestHandoff(ctx context.Context, actor domain.Actor, sessionID int64, in RequestHandoffInput) (domain.Handoff, error) {
	sess, trigger, err := s.loadHandoffRequestSession(ctx, actor, sessionID, in)
	if err != nil {
		return domain.Handoff{}, err
	}
	prep, approvedBy, err := s.prepareRequestedHandoff(ctx, actor, sess, in)
	if err != nil {
		return domain.Handoff{}, err
	}
	delayMin := in.DelayMinutes
	if delayMin <= 0 {
		delayMin = domain.HandoffDefaultDelayMinutes
	}
	now := s.clock.Now().UTC()
	dueAt := now.Add(time.Duration(delayMin) * time.Minute)
	paramsJSON, err := s.buildRequestHandoffParams(ctx, sess, prep, in, approvedBy)
	if err != nil {
		return domain.Handoff{}, err
	}
	reqAgentID, reqSessionID, handle := requestHandoffRequester(actor, sess)
	ownerID := sess.OwnerUserID
	creation := requestHandoffCreation{
		sess: sess, prep: prep, in: in, trigger: trigger,
		paramsJSON: paramsJSON, dueAt: dueAt, now: now,
		approvedBy: approvedBy, handle: handle,
		reqAgentID: reqAgentID, reqSessionID: reqSessionID,
		delayMin: delayMin, ownerID: ownerID,
	}
	created, launchAction, stageLines, notifiedNote, err := s.createRequestedHandoff(ctx, actor, creation)
	if err != nil {
		recordConductGuardrailBlock(ctx, s.conductRepo, s.logger, actor, 0, &ownerID, "request_handoff", now, err)
		return domain.Handoff{}, err
	}
	s.publishRequestedHandoffResult(ctx, sess, created, launchAction, stageLines, notifiedNote, now)
	if strings.TrimSpace(in.HandoffNote) != "" {
		recordHandoffNoteConduct(ctx, s.conductRepo, s.logger, in.HandoffNote, sess.AgentID, sess.ID, &ownerID, now)
	}
	return created, nil
}

// loadHandoffRequestSession validates the caller and loads the target session.
func (s *OrchestrationService) loadHandoffRequestSession(ctx context.Context, actor domain.Actor, sessionID int64, in RequestHandoffInput) (domain.SessionDetail, string, error) {
	if !actor.IsAuthenticated() || actor.Kind == domain.ActorGateway {
		return domain.SessionDetail{}, "", domain.Forbidden(
			apiv3.CodeAccessDenied,
			"External gateways cannot initiate session handoffs.",
			"Authenticate as a session, machine, or operator.",
		)
	}
	sess, err := s.sessions.GetSessionByID(ctx, sessionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.SessionDetail{}, "", domain.NotFound(
				apiv3.CodeUnknownSession,
				fmt.Sprintf("Session %d was not found.", sessionID),
				"Verify the session identifier.",
			)
		}
		return domain.SessionDetail{}, "", err
	}
	if sess.OwnerUserID != actor.UserID {
		return domain.SessionDetail{}, "", domain.Forbidden(
			apiv3.CodeForeignSession,
			"You cannot initiate a handoff for a session belonging to another owner.",
			"Target a session within your own workspace.",
		)
	}
	if ref := domain.CheckHandoffScope(actor, sess.MachineID); ref != nil {
		return domain.SessionDetail{}, "", ref
	}
	if sess.EndedAt != nil {
		return domain.SessionDetail{}, "", domain.Conflict(
			apiv3.CodeSessionEnded,
			fmt.Sprintf("Session %d has already ended.", sessionID),
			"Start a new session instead of requesting a handoff.",
		)
	}
	ref := sess.Code
	if ref == "" {
		ref = fmt.Sprint(sess.ID)
	}
	if err := domain.CheckHandoffReason(actor, ref, in.Tool, in.Model, in.Reasoning, in.Level, in.ApprovedBy, in.Reason); err != nil {
		return domain.SessionDetail{}, "", err
	}
	trigger := strings.TrimSpace(in.TriggerKind)
	if trigger != domain.HandoffTriggerAuto && trigger != domain.HandoffTriggerHibernate {
		trigger = domain.HandoffTriggerManual
	}
	// 30-minute AFTER_RETURN anti-loop guard for automatic handoffs.
	if trigger == domain.HandoffTriggerAuto {
		if active, cErr := s.IsHandoffReturnCooldownActive(ctx, sess.ID); cErr == nil && active {
			return domain.SessionDetail{}, "", domain.Conflict(
				apiv3.CodeHandoffInProgress,
				fmt.Sprintf("Session %d recently completed a handoff takeover; waiting for the 30-minute post-return cooldown.", sess.ID),
				"Wait until 30 minutes after the successor's return before triggering another automatic handoff.",
			)
		}
	}
	// Checked on the caller's input only: the delayed launch replays the
	// resolved tool with the stored level through prepareHandoffLaunch.
	if ref := domain.CheckLevelWithoutExplicitChoice(in.Level, in.Tool, in.Model); ref != nil {
		return domain.SessionDetail{}, "", ref
	}
	return sess, trigger, nil
}

// prepareRequestedHandoff resolves the successor setup and applies the
// max-level and repository-approval guardrails.
func (s *OrchestrationService) prepareRequestedHandoff(ctx context.Context, actor domain.Actor, sess domain.SessionDetail, in RequestHandoffInput) (preparedHandoff, int64, error) {
	var prep preparedHandoff
	if in.KeepContinuation {
		// A warm hibernation keeps the setup as it is and is never refused for
		// credit or tool: the wake-up checks the setup.
		prep = s.keptSetupHandoff(ctx, sess)
	} else {
		var prepErr error
		prep, prepErr = s.prepareHandoffLaunch(ctx, sess, in)
		prep.LaunchChoice = domain.HandoffLaunchChoice(handoffNamesExplicitChoice(in))
		if prepErr != nil {
			ownerID := sess.OwnerUserID
			recordConductGuardrailBlock(ctx, s.conductRepo, s.logger, actor, 0, &ownerID, "request_handoff", s.clock.Now().UTC(), prepErr)
			return preparedHandoff{}, 0, prepErr
		}
	}
	// Max-tier guardrail on a level rise: the successor's final model (or
	// the target tool's declared default), ranked with the owner's settings.
	// Keeping the same model, or a session already at max, is no rise.
	approvedBy, err := s.checkHandoffMaxLevel(ctx, actor, sess, prep, in)
	if err != nil {
		return preparedHandoff{}, 0, err
	}
	if !in.KeepContinuation {
		if err := s.checkHandoffRepositoryApproved(ctx, actor, sess, prep.Tool); err != nil {
			return preparedHandoff{}, 0, err
		}
	}
	return prep, approvedBy, nil
}

// buildRequestHandoffParams builds the stored handoff parameters JSON.
func (s *OrchestrationService) buildRequestHandoffParams(ctx context.Context, sess domain.SessionDetail, prep preparedHandoff, in RequestHandoffInput, approvedBy int64) ([]byte, error) {
	paramsMap := map[string]any{
		"tool":         prep.Tool,
		"model":        prep.Model,
		"tool_changed": prep.ToolChanged,
		"depth":        prep.Depth,
	}
	originalRole, originalBrief := s.resolveHandoffOriginalContext(ctx, sess)
	addOriginalHandoffContext(paramsMap, originalRole, originalBrief)
	if prep.Reasoning != "" {
		paramsMap["reasoning"] = prep.Reasoning
	}
	if prep.Level != "" {
		paramsMap["level"] = prep.Level
	}
	if prep.LaunchChoice == domain.ChoiceOdea {
		// who chose the setup, kept for the deposit that replays it
		paramsMap["choice"] = domain.ChoiceOdea
	}
	if prep.LevelFallback != nil {
		paramsMap["level_fallback"] = prep.LevelFallback
	}
	if prep.Isolation != "" {
		paramsMap["isolation"] = prep.Isolation
	}
	if prep.FallbackCredit {
		paramsMap["fallback_credit"] = true
	}
	if in.Confirm {
		paramsMap["confirm"] = true
	}
	if approvedBy > 0 {
		paramsMap["approved_by"] = approvedBy
	}
	if prep.Provider != "" {
		paramsMap["provider"] = prep.Provider
	}
	if prep.TargetAccountID != nil && *prep.TargetAccountID > 0 {
		paramsMap["tool_account_id"] = *prep.TargetAccountID
	}
	paramsJSON, err := json.Marshal(paramsMap)
	if err != nil {
		return nil, fmt.Errorf("marshal handoff parameters: %w", err)
	}
	return paramsJSON, nil
}

// requestHandoffRequester resolves the requester IDs and handle for a handoff.
func requestHandoffRequester(actor domain.Actor, sess domain.SessionDetail) (*int64, *int64, string) {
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
	return reqAgentID, reqSessionID, handle
}

// requestHandoffCreation carries everything needed to create a requested handoff.
type requestHandoffCreation struct {
	sess         domain.SessionDetail
	prep         preparedHandoff
	in           RequestHandoffInput
	trigger      string
	paramsJSON   []byte
	dueAt        time.Time
	now          time.Time
	approvedBy   int64
	handle       string
	reqAgentID   *int64
	reqSessionID *int64
	delayMin     int
	ownerID      int64
}

// createRequestedHandoff creates the handoff and, when a note is supplied,
// its launch action, all in one transaction.
func (s *OrchestrationService) createRequestedHandoff(ctx context.Context, actor domain.Actor, c requestHandoffCreation) (domain.Handoff, *domain.Action, []domain.HandoffTransferredThread, bool, error) {
	var created domain.Handoff
	var launchAction *domain.Action
	var notifiedNote bool
	var stageLines []domain.HandoffTransferredThread
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		h, txErr := s.repo.CreateHandoff(txCtx, domain.Handoff{
			SessionID:          c.sess.ID,
			AgentID:            c.sess.AgentID,
			State:              domain.HandoffStateNote,
			RequesterKind:      requesterKindOf(actor),
			RequesterAgentID:   c.reqAgentID,
			RequesterSessionID: c.reqSessionID,
			RequesterHandle:    c.handle,
			OwnerUserID:        &c.ownerID,
			Parameters:         c.paramsJSON,
			Reason:             strings.TrimSpace(c.in.Reason),
			RequestedAt:        c.now,
			DueAt:              &c.dueAt,
			TriggerKind:        c.trigger,
			TriggerContext:     c.in.TriggerContext,
			TriggerThreshold:   c.in.TriggerThreshold,
		})
		if txErr != nil {
			if errors.Is(txErr, domain.ErrConflict) {
				return domain.Conflict(
					apiv3.CodeHandoffInProgress,
					fmt.Sprintf("Session %d already has an active handoff in progress.", c.sess.ID),
					"Wait for the current handoff to complete or deposit its handoff note.",
				)
			}
			return txErr
		}
		created = h
		hid := h.ID
		if txErr = s.consumeMaxLevelApproval(txCtx, actor, c.approvedBy, "handoff", nil, &hid); txErr != nil {
			return txErr
		}
		// If the caller supplied the handoff note immediately (e.g. emergency
		// credit rescue), build the enriched successor prompt and queue launch now.
		if note := strings.TrimSpace(c.in.HandoffNote); note != "" {
			updated, act, lines, err := s.launchRequestedHandoffNote(txCtx, actor, c, h, note)
			if err != nil {
				return err
			}
			created = updated
			launchAction = act
			stageLines = lines
			return nil
		}
		signalBCID, err := s.notifyRequestedHandoffNote(txCtx, c, h.ID)
		if err != nil {
			return err
		}
		if signalBCID > 0 {
			created.NoteSignalBCID = &signalBCID
		}
		notifiedNote = true
		return nil
	})
	if err != nil {
		return domain.Handoff{}, nil, nil, false, err
	}
	return created, launchAction, stageLines, notifiedNote, nil
}

// launchRequestedHandoffNote builds the successor prompt, creates the spawn
// action and marks the handoff launched for an immediate note.
func (s *OrchestrationService) launchRequestedHandoffNote(txCtx context.Context, actor domain.Actor, c requestHandoffCreation, h domain.Handoff, note string) (domain.Handoff, *domain.Action, []domain.HandoffTransferredThread, error) {
	handoffName := strings.TrimSpace(c.sess.Role)
	if handoffName == "" {
		handoffName = strings.TrimSpace(c.sess.AgentName)
	}
	if handoffName == "" {
		handoffName = c.prep.Tool
	}
	instruction := s.buildSuccessorInstruction(txCtx, c.sess, c.handle, note, c.prep.Choice, c.prep.FallbackCredit, c.now, false)
	originalRole, originalBrief := s.resolveHandoffOriginalContext(txCtx, c.sess)
	actParamsMap := map[string]any{
		"machine_id":             c.sess.MachineID,
		"machine":                c.sess.MachineName,
		"handoff_id":             h.ID,
		"predecessor_id":         c.sess.ID,
		"predecessor_session_id": c.sess.ID,
		"tool":                   c.prep.Tool,
		"model":                  c.prep.Model,
		"repository":             c.sess.Repo,
		"repo":                   c.sess.Repo,
		"folder":                 c.sess.CWD,
		"cwd":                    c.sess.CWD,
		"role":                   c.sess.Role,
		"name":                   handoffName,
		"brief":                  note,
		"instruction":            instruction,
	}
	addOriginalHandoffContext(actParamsMap, originalRole, originalBrief)
	applyHandoffOptionalParams(actParamsMap, c.prep, c.approvedBy)
	targetInstID, targetAccountID, resolvedProv, ownerAccounts := s.handoffSpawnActionTarget(txCtx, c.sess, c.prep)
	populateActionAccountParams(actParamsMap, targetAccountID, resolvedProv, ownerAccounts)
	actParams, _ := json.Marshal(actParamsMap)
	act, actErr := s.repo.CreateAction(txCtx, domain.Action{
		Type:                 domain.ActionTypeSessionSpawn,
		TargetSessionID:      nil,
		TargetInstallationID: targetInstID,
		TargetToolAccountID:  targetAccountID,
		RequesterKind:        requesterKindOf(actor),
		RequesterAgentID:     c.reqAgentID,
		RequesterSessionID:   c.reqSessionID,
		RequesterHandle:      c.handle,
		Depth:                c.prep.Depth,
		State:                domain.ActionStateRequested,
		Parameters:           actParams,
		RequestedAt:          c.now,
	})
	if actErr != nil {
		return domain.Handoff{}, nil, nil, actErr
	}
	updated, upErr := s.repo.UpdateHandoffNoteAndLaunch(txCtx, h.ID, note, act.ID, c.now)
	if upErr != nil {
		return domain.Handoff{}, nil, nil, upErr
	}
	lines, lErr := s.postHandoffDepositAndLaunchLinesTx(txCtx, updated, c.sess, act.ID, c.now)
	if lErr != nil {
		return domain.Handoff{}, nil, nil, lErr
	}
	return updated, &act, lines, nil
}

// notifyRequestedHandoffNote posts the request line and memory-aid breadcrumbs.
// The first breadcrumb is the initial handoff signal: its id is recorded on
// the handoff so the delivery cursor acknowledgement can stamp the reminder
// baseline (#858). Recording is part of the same transaction.
func (s *OrchestrationService) notifyRequestedHandoffNote(txCtx context.Context, c requestHandoffCreation, handoffID int64) (int64, error) {
	sid := c.sess.ID
	var reqLine string
	if c.trigger == domain.HandoffTriggerHibernate {
		reqLine = domain.HandoffHibernateLineRequest(float64(c.delayMin))
	} else if c.trigger == domain.HandoffTriggerAuto && c.in.TriggerContext != nil && c.in.TriggerThreshold != nil {
		reqLine = domain.HandoffAutoLineRequest(*c.in.TriggerContext, *c.in.TriggerThreshold, float64(c.delayMin))
	} else {
		reqLine = domain.HandoffLineRequest(c.handle, float64(c.delayMin))
	}
	signalBCID, bErr := s.repo.InsertSessionBreadcrumb(txCtx, c.sess.AgentID, &sid, domain.BreadcrumbKindSignal, reqLine, c.now)
	if bErr != nil {
		return 0, bErr
	}
	if reminderRepo, ok := s.handoffReminderRepo(); ok {
		if rErr := reminderRepo.RecordHandoffNoteSignal(txCtx, handoffID, signalBCID); rErr != nil {
			return 0, rErr
		}
	}
	// Emit open-thread memory aid breadcrumbs so the outgoing session does not
	// have to recall its threads from memory.
	inv, invErr := s.repo.BuildSessionThreadInventory(txCtx, c.sess.ID, c.sess.AgentID, c.now)
	if invErr != nil {
		return 0, invErr
	}
	for _, aidLine := range domain.HandoffMemoryAidLines(inv) {
		if _, bErr := s.repo.InsertSessionBreadcrumb(txCtx, c.sess.AgentID, &sid, domain.BreadcrumbKindSignal, aidLine, c.now); bErr != nil {
			return 0, bErr
		}
	}
	return signalBCID, nil
}

// publishRequestedHandoffResult publishes stage lines and wake notifications.
func (s *OrchestrationService) publishRequestedHandoffResult(ctx context.Context, sess domain.SessionDetail, created domain.Handoff, launchAction *domain.Action, stageLines []domain.HandoffTransferredThread, notifiedNote bool, now time.Time) {
	if launchAction != nil {
		s.publishHandoffStageLines(ctx, created.ID, stageLines, now)
		s.publishMachineWake(ctx, sess.MachineID, "action.requested", map[string]any{
			"action_id":  launchAction.ID,
			"type":       launchAction.Type,
			"handoff_id": created.ID,
		})
	} else if notifiedNote && s.bus != nil && sess.MachineID > 0 {
		raw, _ := json.Marshal(map[string]any{"handoff_id": created.ID, "session_id": sess.ID})
		_ = s.bus.Publish(ctx, machineDeliveryChannel(sess.MachineID), ports.Event{
			Type:       "handoff.requested",
			Payload:    raw,
			OccurredAt: now,
		})
	}
}

// checkHandoffRepositoryApproved applies the launch rule on the project to the
// successor of a session.
func (s *OrchestrationService) checkHandoffRepositoryApproved(ctx context.Context, actor domain.Actor, sess domain.SessionDetail, tool string) error {
	insts, err := s.repo.ListInstallationsByMachine(ctx, sess.MachineID)
	if err != nil {
		return err
	}
	choices, err := s.repo.ListInventoryChoicesByMachine(ctx, sess.MachineID)
	if err != nil {
		return err
	}
	if ref := checkRepositoryApproval(actor, sess.MachineID, sess.MachineName, tool, sess.Repo, sess.CWD, insts, choices); ref != nil {
		return ref
	}
	return nil
}
