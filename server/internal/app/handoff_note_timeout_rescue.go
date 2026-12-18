package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"agora/server/internal/domain"
)

// expiredHandoffRescueNote is the durable note recorded when a manual handoff
// is rescued without a predecessor note; the instruction carries the context.
const expiredHandoffRescueNote = "Odea emergency relaunch: the predecessor did not deposit a handoff note before the deadline."

// ExpiredHandoffRescuer rescues an expired manual handoff still waiting for a
// handoff note by launching a no-note emergency successor.
type ExpiredHandoffRescuer interface {
	RescueExpiredManualHandoff(ctx context.Context, handoffID int64) (bool, error)
}

// RescueExpiredManualHandoff launches an emergency successor without a handoff
// note when a manual handoff_note handoff reaches its deadline on an open
// session. It returns false without error on guard mismatch or lost race.
func (s *OrchestrationService) RescueExpiredManualHandoff(ctx context.Context, handoffID int64) (bool, error) {
	handoff, err := s.repo.GetHandoffByID(ctx, handoffID)
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	now := s.clock.Now().UTC()
	if handoff.State != domain.HandoffStateNote ||
		handoff.TriggerKind != domain.HandoffTriggerManual ||
		handoff.DueAt == nil || handoff.DueAt.After(now) {
		return false, nil
	}
	sess, err := s.sessions.GetSessionByID(ctx, handoff.SessionID)
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if sess.EndedAt != nil {
		return false, nil
	}
	var handoffParams map[string]any
	if len(handoff.Parameters) > 0 {
		_ = json.Unmarshal(handoff.Parameters, &handoffParams)
	}
	prep, err := s.rescueHandoffSetup(ctx, sess, handoff, handoffParams)
	if err != nil {
		return false, err
	}
	instruction := s.rescueNoteExpiredInstruction(ctx, sess, handoff, prep, now)
	launchAction, updatedHandoff, stageLines, err := s.launchRescuedSuccessor(ctx, sess, handoff, handoffParams, prep, instruction, now)
	if err != nil {
		if errors.Is(err, domain.ErrConflict) {
			// The predecessor deposited its note first: the rescue lost.
			return false, nil
		}
		return false, err
	}
	s.publishHandoffStageLines(ctx, updatedHandoff.ID, stageLines, now)
	s.publishMachineWake(ctx, sess.MachineID, "action.requested", map[string]any{
		"action_id":  launchAction.ID,
		"type":       launchAction.Type,
		"handoff_id": updatedHandoff.ID,
	})
	return true, nil
}

// rescueHandoffSetup prepares the launch from the stored handoff parameters.
func (s *OrchestrationService) rescueHandoffSetup(
	ctx context.Context,
	sess domain.SessionDetail,
	handoff domain.Handoff,
	handoffParams map[string]any,
) (preparedHandoff, error) {
	storedTool, _ := handoffParams["tool"].(string)
	storedModel, _ := handoffParams["model"].(string)
	storedReasoning, _ := handoffParams["reasoning"].(string)
	storedLevel, _ := handoffParams["level"].(string)

	prep, prepErr := s.prepareHandoffLaunch(ctx, sess, RequestHandoffInput{
		Tool:        storedTool,
		Model:       storedModel,
		Reasoning:   storedReasoning,
		Level:       storedLevel,
		Reason:      handoff.Reason,
		TriggerKind: handoff.TriggerKind,
	})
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
		project, err := s.loadHandoffProject(ctx, sess)
		if err != nil {
			return preparedHandoff{}, err
		}
		if err := project.check(prep.Tool, prep.Model); err != nil {
			return preparedHandoff{}, err
		}
		prep.Project = project
	}
	prep.LaunchChoice = domain.ChoiceOfMap(handoffParams)
	rearbitrated, err := s.rearbitrateSetAsideChoice(ctx, sess, handoff, &prep, storedLevel)
	if err != nil {
		return preparedHandoff{}, err
	}
	if !rearbitrated {
		prep.LevelFallback = levelFallbackOf(handoffParams)
		if prep.Choice != nil {
			prep.Choice.Fallback = prep.LevelFallback
		}
	}
	if err := s.checkHandoffToolNotSuspended(ctx, sess, prep.Tool); err != nil {
		return preparedHandoff{}, err
	}
	opActor := domain.Actor{Kind: domain.ActorOperator, UserID: sess.OwnerUserID}
	if err := s.checkHandoffRepositoryApproved(ctx, opActor, sess, prep.Tool); err != nil {
		return preparedHandoff{}, err
	}
	if iso, ok := handoffParams["isolation"].(string); ok && strings.TrimSpace(iso) != "" && prep.Isolation == "" &&
		(!prep.ToolChanged || domain.ToolSupportsIsolation(prep.Tool)) {
		prep.Isolation = strings.TrimSpace(iso)
	}
	return prep, nil
}

// rescueNoteExpiredInstruction builds the emergency successor instruction with
// extended history and the factual no-note cause.
func (s *OrchestrationService) rescueNoteExpiredInstruction(
	ctx context.Context,
	sess domain.SessionDetail,
	handoff domain.Handoff,
	prep preparedHandoff,
	now time.Time,
) string {
	invProv, _ := s.repo.(handoffInventoryProvider)
	loaded := loadHandoffContext(ctx, invProv, sess.ID, sess.AgentID, now)
	originalRole, originalBrief := s.resolveHandoffOriginalContext(ctx, sess)
	requesterLabel := strings.TrimSpace(handoff.RequesterHandle)
	if requesterLabel == "" {
		requesterLabel = "Odea"
	}
	brief := domain.BuildSuccessorInstruction(domain.HandoffInstructionInput{
		Requester:      requesterLabel,
		Automatic:      true,
		OldSession:     sessionDisplayLabel(sess),
		OriginalRole:   originalRole,
		OriginalBrief:  originalBrief,
		EmergencyCause: domain.UnavailableCauseNoteExpired,
		Threads:        loaded.threads,
		Choice:         prep.Choice,
		Launched:       loaded.launched,
		FallbackCredit: true,
	})
	if checker, ok := s.repo.(teamThreadChecker); ok {
		if inTeam, err := checker.TakesPartInTeamThread(ctx, sess.ID); err == nil && inTeam {
			brief = domain.TeamSessionNotice + "\n\n" + brief
		}
	}
	return brief
}

// launchRescuedSuccessor creates the spawn action, links it and posts lines.
func (s *OrchestrationService) launchRescuedSuccessor(
	ctx context.Context,
	sess domain.SessionDetail,
	handoff domain.Handoff,
	handoffParams map[string]any,
	prep preparedHandoff,
	instruction string,
	now time.Time,
) (domain.Action, domain.Handoff, []domain.HandoffTransferredThread, error) {
	handoffName := strings.TrimSpace(sess.Role)
	if handoffName == "" {
		handoffName = strings.TrimSpace(sess.AgentName)
	}
	if handoffName == "" {
		handoffName = prep.Tool
	}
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
		"brief":                  expiredHandoffRescueNote,
		"instruction":            instruction,
		"handoff_note_len":       len(expiredHandoffRescueNote),
	}
	addOriginalHandoffContext(paramsMap, originalRole, originalBrief)
	applyHandoffOptionalParams(paramsMap, prep, parsePositiveInt64Value(handoffParams["approved_by"]))
	var originThreadID *int64
	if tid := parsePositiveInt64Value(handoffParams["thread_id"]); tid > 0 {
		paramsMap["thread_id"] = tid
		originThreadID = &tid
	}
	targetInstID, targetAccountID, resolvedProv, ownerAccounts := s.handoffSpawnActionTarget(ctx, sess, prep)
	populateActionAccountParams(paramsMap, targetAccountID, resolvedProv, ownerAccounts)
	paramsJSON, _ := json.Marshal(paramsMap)

	var launchAction domain.Action
	var updatedHandoff domain.Handoff
	var stageLines []domain.HandoffTransferredThread
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var txErr error
		launchAction, txErr = s.repo.CreateAction(txCtx, domain.Action{
			Type:                 domain.ActionTypeSessionSpawn,
			TargetInstallationID: targetInstID,
			TargetToolAccountID:  targetAccountID,
			RequesterKind:        requesterKindOf(domain.Actor{Kind: domain.ActorOperator, UserID: sess.OwnerUserID}),
			RequesterHandle:      "Odea",
			OriginThreadID:       originThreadID,
			Depth:                prep.Depth,
			State:                domain.ActionStateRequested,
			Parameters:           paramsJSON,
			RequestedAt:          now,
		})
		if txErr != nil {
			return txErr
		}
		updatedHandoff, txErr = s.repo.UpdateHandoffNoteAndLaunch(txCtx, handoff.ID, expiredHandoffRescueNote, launchAction.ID, now)
		if txErr != nil {
			return txErr
		}
		stageLines, txErr = s.postHandoffDepositAndLaunchLinesTx(txCtx, updatedHandoff, sess, launchAction.ID, now)
		return txErr
	})
	if err != nil {
		return domain.Action{}, domain.Handoff{}, nil, err
	}
	return launchAction, updatedHandoff, stageLines, nil
}
