package app

// Handoff service: inputs, shared preparation and finishing helpers, and
// return-status queries.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"odea/server/internal/domain"
	"odea/shared/apiv3"
)

// RequestHandoffInput holds parameters for initiating a session handoff.
type RequestHandoffInput struct {
	Reason       string
	DelayMinutes int
	Tool         string
	Model        string
	Reasoning    string
	Level        string
	Confirm      bool
	// ConfirmExhausted approves an explicit handoff (tool or model named) toward
	// a subscription exhausted or paused for quota, refused with 409
	// account_exhausted otherwise (#912). Separate from Confirm.
	ConfirmExhausted bool
	HandoffNote      string
	TriggerKind      string
	TriggerContext   *int
	TriggerThreshold *int
	// ApprovedBy is the id of the human message approving a max-tier
	// successor requested by an agent (--approved-by); 0 when none is cited.
	ApprovedBy int64
	// UnknownRank is the rank to arbitrate when the session's own rank cannot be
	// read (no recorded model or effort); 0 keeps the session's tool as it is.
	UnknownRank int
	// KeepContinuation asks for the successor to keep the tool, model and effort
	// of the session as they are: no credit arbitration and no refusal when the
	// handoff is requested. The warm hibernation sets it; the wake-up checks the
	// setup and arbitrates only when it is unavailable.
	KeepContinuation bool
}

type preparedHandoff struct {
	Tool           string
	Model          string
	Reasoning      string
	Level          string
	Isolation      string
	Depth          int
	ToolChanged    bool
	Choice         *domain.HandoffChoice
	FallbackCredit bool
	// CurrentTool and CurrentModel describe the outgoing session, to tell a
	// level rise from a continuation.
	CurrentTool   string
	CurrentModel  string
	CurrentEffort string
	// LevelFallback is set when the requested level could not be served.
	LevelFallback *domain.LevelFallback
	// Project carries the data marks of the session's project (#211).
	Project         handoffProject
	TargetInstID    *int64
	TargetAccountID *int64
	Provider        string
	// LaunchChoice says who chose the setup: "odea" when the level arbitration
	// did, so a failed first turn of the successor falls back to the next
	// subscription; empty or "requester" otherwise.
	LaunchChoice string
}

// checkHandoffToolNotSuspended refuses a successor whose tool belongs to a
// suspended provider (#121). The outgoing session itself is left running. A read
// failure refuses too: suspension must never be skipped silently.
func (s *OrchestrationService) checkHandoffToolNotSuspended(ctx context.Context, sess domain.SessionDetail, tool string) error {
	if sess.OwnerUserID <= 0 || strings.TrimSpace(tool) == "" {
		return nil
	}
	accounts, err := s.repo.ListToolAccountsByOwner(ctx, sess.OwnerUserID)
	if err != nil {
		return fmt.Errorf("list tool accounts for owner %d: %w", sess.OwnerUserID, err)
	}
	if len(domain.SuspendedProviders(accounts)) == 0 {
		return nil
	}
	insts, err := s.repo.ListInstallationsByMachine(ctx, sess.MachineID)
	if err != nil {
		return fmt.Errorf("list installations for machine %d: %w", sess.MachineID, err)
	}
	if ref := domain.CheckToolNotSuspended(tool, insts, accounts); ref != nil {
		return ref
	}
	return nil
}

func sessionDisplayLabel(sess domain.SessionDetail) string {
	base := fmt.Sprintf("%s#%s", sess.Handle(), sess.Code)
	if role := strings.TrimSpace(sess.Role); role != "" {
		return fmt.Sprintf(`%s "%s"`, base, role)
	}
	return base
}

func (s *OrchestrationService) prepareHandoffLaunch(
	ctx context.Context,
	sess domain.SessionDetail,
	in RequestHandoffInput,
) (preparedHandoff, error) {
	currentTool := inferSessionTool(sess.Adapter, sess.AgentType)
	rawReqTool := strings.TrimSpace(in.Tool)
	if strings.EqualFold(rawReqTool, "auto") {
		rawReqTool = ""
	}
	reqTool := domain.NormalizeToolAlias(rawReqTool)
	reqModel := strings.TrimSpace(in.Model)
	reqReasoning := strings.TrimSpace(in.Reasoning)
	reqLevel := strings.TrimSpace(in.Level)

	var targetRank int
	if reqLevel != "" {
		rank, refusal := domain.ParseLevel(reqLevel)
		if refusal != nil {
			return preparedHandoff{}, refusal
		}
		targetRank = rank
	}

	project, err := s.loadHandoffProject(ctx, sess)
	if err != nil {
		return preparedHandoff{}, err
	}
	inheritedModel, inheritedReasoning, inheritedLevel, depth, prevSpawnParams := s.inheritedSetup(ctx, sess)

	// Credit arbitration:
	// 1. Explicit --level: arbitrate for that target rank (filtering to reqTool if also provided).
	// 2. Omitted --tool and --model (and no --level): arbitrate for the session's current rank.
	arbitratedTool := ""
	arbitratedModel := ""
	arbitratedEffort := ""
	arbitratedProvider := ""
	levelReason := ""
	levelChoices, levelLegacy := s.levelConfigOf(ctx, sess.OwnerUserID)
	// A model already resolved (the delayed launch of a handoff) is not arbitrated again.
	if sess.OwnerUserID > 0 && reqModel == "" {
		// The level of the launch holds from one relay to the next while the model of the
		// launch still runs; the one named for the handoff wins.
		rankToArbitrate := domain.SuccessorRank(targetRank, inheritedLevel, currentTool, inheritedModel, inheritedReasoning, levelChoices, levelLegacy)
		if rankToArbitrate == 0 {
			rankToArbitrate = in.UnknownRank
		}
		if rankToArbitrate > 0 {
			allInstallations, instErr := s.repo.ListInstallationsByMachine(ctx, sess.MachineID)
			if instErr != nil {
				return preparedHandoff{}, fmt.Errorf("list installations for machine %d: %w", sess.MachineID, instErr)
			}
			// A failed guard read refuses.
			choices, choicesErr := s.repo.ListInventoryChoicesByMachine(ctx, sess.MachineID)
			if choicesErr != nil {
				return preparedHandoff{}, fmt.Errorf("list inventory choices for machine %d: %w", sess.MachineID, choicesErr)
			}
			_, availableInstallations, _ := filterAvailableInstallations(allInstallations, choices)
			installations := availableInstallations
			if reqTool != "" {
				var filtered []domain.Installation
				for _, inst := range availableInstallations {
					if strings.EqualFold(domain.NormalizeToolAlias(inst.Tool), reqTool) {
						filtered = append(filtered, inst)
					}
				}
				installations = filtered
			}
			installations = domain.InstallationsForProject(installations, project.accounts, project.marks)
			if len(installations) > 0 {
				var arbChoice *domain.ArbitrationChoice
				var arbErr error
				if project.marks.ClientZDR {
					arbChoice, arbErr = s.pickForClient(ctx, clientPick{
						OwnerUserID: sess.OwnerUserID, Rank: rankToArbitrate, Installations: installations,
						Kind: "handoff", Project: project.marks, ToolNamed: reqTool != "",
					})
					if arbErr != nil {
						return preparedHandoff{}, arbErr
					}
				} else {
					if reqTool != "" {
						arbChoice, arbErr = s.arbitrateForTool(ctx, sess.OwnerUserID, rankToArbitrate, installations, project.marks, "handoff")
					} else {
						arbChoice, arbErr = s.arbitrateForRank(ctx, sess.OwnerUserID, rankToArbitrate, installations, project.marks, "handoff", nil)
					}
				}
				if arbErr == nil && arbChoice != nil {
					arbitratedTool = domain.NormalizeToolAlias(arbChoice.Model.Tool)
					arbitratedModel = strings.TrimSpace(arbChoice.Model.ID)
					arbitratedEffort = arbChoice.Model.Effort
					arbitratedProvider = strings.ToLower(strings.TrimSpace(arbChoice.Model.Account))
					levelReason = arbChoice.Unavailable
					// A plain continuation on the same model keeps the effort of the
					// session, when it already gives that level.
					if targetRank == 0 && arbChoice.Unavailable == "" && strings.EqualFold(arbitratedTool, currentTool) &&
						domain.CanonicalModelID(arbitratedModel) == domain.CanonicalModelID(inheritedModel) {
						arbitratedEffort = ""
					}
				}
			}
		}
	}

	targetTool := reqTool
	if targetTool == "" && arbitratedTool != "" {
		targetTool = arbitratedTool
	}
	if targetTool == "" {
		targetTool = currentTool
	}
	toolChanged := targetTool != "" && currentTool != "" && !strings.EqualFold(targetTool, currentTool)

	var choice *domain.HandoffChoice
	setChoice := func() *domain.HandoffChoice {
		if choice == nil {
			choice = &domain.HandoffChoice{}
		}
		return choice
	}
	if reqTool != "" || (toolChanged && arbitratedTool != "") {
		setChoice().Tool = targetTool
	}
	if reqModel != "" {
		m := reqModel
		setChoice().Model = &m
	} else if arbitratedModel != "" {
		m := arbitratedModel
		setChoice().Model = &m
	}
	if reqReasoning != "" {
		r := reqReasoning
		setChoice().Reasoning = &r
	} else if arbitratedEffort != "" && reqModel == "" {
		r := arbitratedEffort
		setChoice().Reasoning = &r
	}
	if reqLevel != "" {
		setChoice().Level = reqLevel
	}

	finalModel, finalReasoning := domain.ResolveSuccessorModelEffort(
		choice,
		inheritedModel,
		inheritedReasoning,
		toolChanged,
		targetTool,
	)
	if reqModel == "" && domain.NeedsZDRModel(project.marks, targetTool, finalModel, project.machine, project.accounts) {
		pickRank := targetRank
		if pickRank == 0 {
			pickRank = domain.StandardRank
		}
		zdrChoice, pickErr := s.pickForClient(ctx, clientPick{
			OwnerUserID: sess.OwnerUserID, Rank: pickRank, Installations: installationsOfTool(project.machine, targetTool),
			Kind: "handoff", Project: project.marks, ToolNamed: true,
		})
		// A tool the project refuses is refused as such below.
		if pickErr != nil && domain.CheckProjectTool(project.marks, targetTool, project.machine, project.accounts) == nil {
			return preparedHandoff{}, pickErr
		}
		if zdrChoice != nil {
			finalModel = zdrChoice.Model.ID
			finalReasoning = domain.ReconcileModelEffort(finalModel, finalReasoning)
			arbitratedProvider = strings.ToLower(strings.TrimSpace(zdrChoice.Model.Account))
			setChoice().Model = &finalModel
		}
	}
	if err := s.checkHandoffToolNotSuspended(ctx, sess, targetTool); err != nil {
		return preparedHandoff{}, err
	}
	if ref := domain.CheckProjectTool(project.marks, targetTool, project.machine, project.accounts); ref != nil {
		return preparedHandoff{}, ref
	}
	quad, qErr := s.prepareHandoffQuadruplet(ctx, sess, reqTool, reqModel, targetTool, finalModel, arbitratedProvider, project)
	if qErr != nil {
		return preparedHandoff{}, qErr
	}
	if quad.Refusal != nil {
		return preparedHandoff{}, quad.Refusal
	}
	if quad.Model != "" && quad.Model != finalModel {
		finalModel = quad.Model
		finalReasoning = domain.ReconcileModelEffort(finalModel, finalReasoning)
		setChoice().Model = &finalModel
	}
	// Explicit handoff toward an exhausted or quota-paused subscription (#912),
	// refused once the successor's account and model are resolved, unless
	// confirmed. Handoffs Odea triggers itself stay exempt.
	if err := s.checkHandoffNotExhausted(ctx, sess, in, targetTool, finalModel, quad.AccountID); err != nil {
		return preparedHandoff{}, err
	}
	if ref := domain.CheckProjectModel(project.marks, targetTool, finalModel, project.machine, project.accounts); ref != nil {
		return preparedHandoff{}, ref
	}
	var levelFallback *domain.LevelFallback
	if targetRank > 0 {
		if levelReason == "" && reqReasoning != "" {
			levelReason = "effort " + reqReasoning + " was asked"
		}
		levelFallback = domain.NewLevelFallback(targetRank, targetTool, finalModel, finalReasoning, levelChoices, levelLegacy, levelReason)
		setChoice().Fallback = levelFallback
	}
	isolation := domain.IsolationForSuccessor(prevSpawnParams, targetTool, toolChanged)

	fallbackCredit := strings.TrimSpace(in.HandoffNote) != "" && strings.EqualFold(strings.TrimSpace(in.TriggerKind), "auto")

	// The level kept is recorded on the successor, unless an effort was asked for it: the
	// model it gets may then be of another level, which its own model tells.
	effectiveLevel := reqLevel
	if effectiveLevel == "" && reqModel == "" && reqReasoning == "" {
		effectiveLevel = inheritedLevel
	}

	return preparedHandoff{
		Tool:            targetTool,
		Model:           finalModel,
		Reasoning:       finalReasoning,
		Level:           effectiveLevel,
		Isolation:       isolation,
		CurrentTool:     currentTool,
		CurrentModel:    inheritedModel,
		CurrentEffort:   inheritedReasoning,
		LevelFallback:   levelFallback,
		Project:         project,
		TargetInstID:    quad.InstID,
		TargetAccountID: quad.AccountID,
		Provider:        quad.Provider,
		Depth:           depth,
		ToolChanged:     toolChanged,
		Choice:          choice,
		FallbackCredit:  fallbackCredit,
	}, nil
}

func (s *OrchestrationService) finishOldSession(
	ctx context.Context,
	handoff domain.Handoff,
	oldSess domain.SessionDetail,
	succLabel string,
	gentle bool,
	now time.Time,
) {
	if oldSess.EndedAt != nil {
		_ = s.repo.SetHandoffEnd(ctx, handoff.ID, domain.HandoffEndClosed, nil)
		return
	}

	prevSpawn, _ := s.repo.GetSessionLastSpawnAction(ctx, oldSess.ID)
	launchedByAgora := prevSpawn != nil

	if launchedByAgora {
		if gentle && s.isSessionInTurn(ctx, oldSess.ID) {
			_ = s.repo.SetHandoffPendingEnd(ctx, handoff.ID, now)
			return
		}
		tool := inferSessionTool(oldSess.Adapter, oldSess.AgentType)
		paramsJSON, paramsErr := marshalTerminateActionParams(terminatePayloadInput{
			MachineID:  oldSess.MachineID,
			SessionID:  oldSess.ID,
			Tool:       tool,
			SessionKey: oldSess.SessionKey,
			Code:       oldSess.Code,
			PID:        oldSess.PID,
			CWD:        oldSess.CWD,
			Reason:     fmt.Sprintf("handed off to %s", succLabel),
			EndReason:  apiv3.SessionEndHandoff,
			HandoffID:  handoff.ID,
			SpawnAct:   prevSpawn,
		})
		if paramsErr == nil {
			var targetInstID *int64
			if _, _, instID, mErr := s.repo.GetSessionHandoffMetadata(ctx, oldSess.ID); mErr == nil && instID != nil && *instID > 0 {
				iid := *instID
				targetInstID = &iid
			}
			var (
				termAct domain.Action
				actErr  error
			)
			actErr = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
				sid := oldSess.ID
				var txErr error
				termAct, txErr = s.repo.CreateAction(txCtx, domain.Action{
					Type:                 domain.ActionTypeSessionTerminate,
					TargetSessionID:      &sid,
					TargetInstallationID: targetInstID,
					RequesterKind:        handoff.RequesterKind,
					RequesterAgentID:     handoff.RequesterAgentID,
					RequesterSessionID:   handoff.RequesterSessionID,
					RequesterHandle:      handoff.RequesterHandle,
					Depth:                1,
					State:                domain.ActionStateRequested,
					Parameters:           paramsJSON,
					RequestedAt:          now,
				})
				if txErr != nil {
					return txErr
				}
				aid := termAct.ID
				return s.repo.SetHandoffEnd(txCtx, handoff.ID, domain.HandoffEndTerminated, &aid)
			})
			if actErr == nil {
				s.publishMachineWake(ctx, oldSess.MachineID, "action.requested", map[string]any{
					"action_id":  termAct.ID,
					"type":       termAct.Type,
					"session_id": oldSess.ID,
					"handoff_id": handoff.ID,
				})
				return
			}
		}
	}

	// Externally managed session (terminal/IDE) or terminate queueing fallback:
	// mark handed off and notify the predecessor with a final breadcrumb.
	_ = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		if err := s.repo.SetHandoffEnd(txCtx, handoff.ID, domain.HandoffEndMarked, nil); err != nil {
			return err
		}
		oid := oldSess.ID
		_, err := s.repo.InsertSessionBreadcrumb(txCtx, oldSess.AgentID, &oid, domain.BreadcrumbKindSignal, domain.HandoffLineRelayed(succLabel), now)
		return err
	})
}

// FinishHandoffIfIdle finishes a predecessor session awaiting gentle end once
// it becomes idle or once the 5-minute soft-end wait expires.
func (s *OrchestrationService) FinishHandoffIfIdle(ctx context.Context, sessionID int64) (bool, error) {
	if s.sessions == nil {
		return false, nil
	}
	pending, err := s.repo.GetPendingEndHandoffBySession(ctx, sessionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	now := s.clock.Now().UTC()
	inTurn := s.isSessionInTurn(ctx, sessionID)
	if domain.HandoffSoftEndShouldWait(inTurn, pending.WaitEndsAt, now) {
		return false, nil
	}
	claimed, err := s.repo.TakePendingHandoffEnd(ctx, pending.ID)
	if err != nil || !claimed {
		return false, err
	}
	oldSess, err := s.sessions.GetSessionByID(ctx, pending.SessionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			_ = s.repo.SetHandoffEnd(ctx, pending.ID, domain.HandoffEndClosed, nil)
			return true, nil
		}
		return false, err
	}
	succLabel := "successor"
	if pending.SuccessorSessionID != nil {
		if succ, sErr := s.sessions.GetSessionByID(ctx, *pending.SuccessorSessionID); sErr == nil {
			succLabel = sessionDisplayLabel(succ)
		}
	}
	s.finishOldSession(ctx, pending, oldSess, succLabel, false, now)
	return true, nil
}

// GetHandoffReturnStatus computes whether a completed handoff's successor has
// returned, is still expected, or has gone silent past the return deadline.
func (s *OrchestrationService) GetHandoffReturnStatus(ctx context.Context, handoffID int64, delayMin float64) (*domain.HandoffReturnStatus, error) {
	h, err := s.repo.GetHandoffByID(ctx, handoffID)
	if err != nil {
		return nil, err
	}
	retAt, err := s.repo.GetHandoffReturnTimestamp(ctx, handoffID)
	if err != nil {
		return nil, err
	}
	return domain.EvaluateHandoffReturn(h, retAt, s.clock.Now().UTC(), delayMin), nil
}

// ListSilentHandoffs lists unseen completed handoffs for ownerUserID whose
// successor has not posted back within delayMin minutes.
func (s *OrchestrationService) ListSilentHandoffs(ctx context.Context, ownerUserID int64, delayMin float64) ([]domain.Handoff, error) {
	if delayMin <= 0 {
		delayMin = domain.HandoffDefaultReturnDelayMins
	}
	cutoff := s.clock.Now().UTC().Add(-time.Duration(delayMin * float64(time.Minute)))
	return s.repo.ListSilentDoneHandoffsByOwner(ctx, ownerUserID, cutoff)
}

// IsHandoffReturnCooldownActive reports whether sessionID is within the
// 30-minute AFTER_RETURN anti-loop cooldown window after a handoff takeover.
func (s *OrchestrationService) IsHandoffReturnCooldownActive(ctx context.Context, sessionID int64) (bool, error) {
	retAt, doneAt, err := s.repo.GetSuccessorRecentReturn(ctx, sessionID)
	if err != nil {
		return false, err
	}
	return domain.HandoffReturnCooldownActive(retAt, doneAt, s.clock.Now().UTC()), nil
}
