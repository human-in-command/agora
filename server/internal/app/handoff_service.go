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
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

// RequestHandoffInput holds parameters for initiating a session handoff.
type RequestHandoffInput struct {
	Reason           string
	DelayMinutes     int
	Tool             string
	Model            string
	Reasoning        string
	Level            string
	Confirm          bool
	HandoffNote      string
	TriggerKind      string
	TriggerContext   *int
	TriggerThreshold *int
	// ApprovedBy is the id of the human message approving a max-tier
	// successor requested by an agent (--approved-by); 0 when none is cited.
	ApprovedBy int64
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
	Project handoffProject
}

func (s *OrchestrationService) handoffRepo() ports.HandoffRepository {
	if hr, ok := s.repo.(ports.HandoffRepository); ok {
		return hr
	}
	return nil
}

// checkHandoffMaxLevel applies the max-tier guardrail to a handoff and
// returns the approval to record, 0 when none applies.
func (s *OrchestrationService) checkHandoffMaxLevel(ctx context.Context, actor domain.Actor, sess domain.SessionDetail, prep preparedHandoff, in RequestHandoffInput) (int64, error) {
	if !domain.RequiresMaxLevelApproval(actor, domain.MaxRank) {
		return 0, nil
	}
	overrides := s.levelOverridesOf(ctx, sess.OwnerUserID)
	sameTool := strings.EqualFold(domain.NormalizeToolAlias(prep.Tool), domain.NormalizeToolAlias(prep.CurrentTool))
	if sameTool && prep.Model != "" && domain.CanonicalModelID(prep.Model) == domain.CanonicalModelID(prep.CurrentModel) {
		// Same model: a rise only when its effort is ranked max by the owner.
		if r, ok := domain.EffortVariantRank(prep.Tool, prep.Model, prep.Reasoning, overrides); !ok || r != domain.MaxRank {
			return 0, nil
		}
	}
	if r, ok := domain.EffortVariantRank(prep.CurrentTool, prep.CurrentModel, prep.CurrentEffort, overrides); ok {
		if r == domain.MaxRank {
			return 0, nil
		}
	} else if r, known := domain.EffectiveModelRank(prep.CurrentTool, prep.CurrentModel, overrides); known && r == domain.MaxRank {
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
	modelRank, unknownModel := guardedModelRank(prep.Tool, prep.Model, prep.Reasoning, inst, overrides)
	return s.checkMaxLevelApproval(ctx, actor, in.ApprovedBy, unknownModel, levelRank, modelRank)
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
	reqTool := domain.NormalizeToolAlias(strings.TrimSpace(in.Tool))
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

	var (
		prevSpawnParams    map[string]any
		inheritedModel     string
		inheritedReasoning string
	)
	project, err := s.loadHandoffProject(ctx, sess)
	if err != nil {
		return preparedHandoff{}, err
	}
	depth := 1
	if hr := s.handoffRepo(); hr != nil {
		if m, rsn, _, mErr := hr.GetSessionHandoffMetadata(ctx, sess.ID); mErr == nil {
			inheritedModel = m
			inheritedReasoning = rsn
		}
		if prevSpawn, err := hr.GetSessionLastSpawnAction(ctx, sess.ID); err == nil && prevSpawn != nil {
			if prevSpawn.Depth > 0 {
				depth = prevSpawn.Depth
			}
			if len(prevSpawn.Parameters) > 0 {
				_ = json.Unmarshal(prevSpawn.Parameters, &prevSpawnParams)
			}
		}
	}

	if inheritedModel == "" && prevSpawnParams != nil {
		if m, ok := prevSpawnParams["model"].(string); ok {
			inheritedModel = strings.TrimSpace(m)
		}
	}
	if inheritedReasoning == "" && prevSpawnParams != nil {
		if r, ok := prevSpawnParams["reasoning"].(string); ok {
			inheritedReasoning = strings.TrimSpace(r)
		}
	}

	// Credit arbitration:
	// 1. Explicit --level: arbitrate for that target rank (filtering to reqTool if also provided).
	// 2. Omitted --tool and --model (and no --level): arbitrate for the session's current rank.
	arbitratedTool := ""
	arbitratedModel := ""
	arbitratedEffort := ""
	levelReason := ""
	levelOverrides := s.levelOverridesOf(ctx, sess.OwnerUserID)
	// A model already resolved (the delayed launch of a handoff) is not arbitrated again.
	if sess.OwnerUserID > 0 && reqModel == "" {
		rankToArbitrate := targetRank
		if rankToArbitrate == 0 {
			rankToArbitrate = domain.ContinuationRank(currentTool, inheritedModel, inheritedReasoning, levelOverrides)
		}
		if rankToArbitrate > 0 {
			allInstallations, instErr := s.repo.ListInstallationsByMachine(ctx, sess.MachineID)
			if instErr != nil {
				return preparedHandoff{}, fmt.Errorf("list installations for machine %d: %w", sess.MachineID, instErr)
			}
			var choices []domain.InventoryChoice
			if _, ok := s.repo.(ports.OrchestrationAuthzRepository); ok {
				// A failed guard read refuses.
				var choicesErr error
				choices, choicesErr = s.repo.ListInventoryChoicesByMachine(ctx, sess.MachineID)
				if choicesErr != nil {
					return preparedHandoff{}, fmt.Errorf("list inventory choices for machine %d: %w", sess.MachineID, choicesErr)
				}
			}
			zdrRequired := !project.marks.ClientZDR && domain.SessionRequiresZDR(sess.CWD, sess.Repo, allInstallations, choices)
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
						arbChoice, arbErr = s.arbitrateForTool(ctx, sess.OwnerUserID, rankToArbitrate, installations, project.marks, zdrRequired, "handoff")
					} else {
						arbChoice, arbErr = s.arbitrateForRank(ctx, sess.OwnerUserID, rankToArbitrate, installations, project.marks, zdrRequired, "handoff")
					}
				}
				if arbErr == nil && arbChoice != nil {
					arbitratedTool = domain.NormalizeToolAlias(arbChoice.Model.Tool)
					arbitratedModel = strings.TrimSpace(arbChoice.Model.ID)
					arbitratedEffort = arbChoice.Model.Effort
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
			setChoice().Model = &finalModel
		}
	}
	var levelFallback *domain.LevelFallback
	if targetRank > 0 {
		if levelReason == "" && reqReasoning != "" {
			levelReason = "effort " + reqReasoning + " was asked"
		}
		levelFallback = domain.NewLevelFallback(targetRank, targetTool, finalModel, finalReasoning, levelOverrides, levelReason)
		setChoice().Fallback = levelFallback
	}
	isolation := domain.IsolationForSuccessor(prevSpawnParams, targetTool, toolChanged)

	if err := s.checkHandoffToolNotSuspended(ctx, sess, targetTool); err != nil {
		return preparedHandoff{}, err
	}
	if err := project.check(targetTool, finalModel); err != nil {
		return preparedHandoff{}, err
	}

	fallbackCredit := strings.TrimSpace(in.HandoffNote) != "" && strings.EqualFold(strings.TrimSpace(in.TriggerKind), "auto")

	return preparedHandoff{
		Tool:           targetTool,
		Model:          finalModel,
		Reasoning:      finalReasoning,
		Level:          reqLevel,
		Isolation:      isolation,
		CurrentTool:    currentTool,
		CurrentModel:   inheritedModel,
		CurrentEffort:  inheritedReasoning,
		LevelFallback:  levelFallback,
		Project:        project,
		Depth:          depth,
		ToolChanged:    toolChanged,
		Choice:         choice,
		FallbackCredit: fallbackCredit,
	}, nil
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
	var (
		threads  []domain.HandoffThreadInventory
		launched []domain.HandoffLaunchedSession
		recent   map[int64][]domain.HandoffRecentMessage
	)
	if hr := s.handoffRepo(); hr != nil {
		if inv, err := hr.BuildSessionThreadInventory(ctx, sess.ID, sess.AgentID, now); err == nil {
			threads = inv
		}
		if l, err := hr.ListAliveSpawnedSessions(ctx, sess.ID); err == nil {
			launched = l
		}
		if len(threads) > 0 {
			tids := make([]int64, 0, len(threads))
			for _, t := range threads {
				tids = append(tids, t.ID)
			}
			perThread := domain.HandoffLastN
			if fallbackCredit {
				perThread = domain.HandoffFallbackLastN
			}
			if rm, err := hr.ListRecentThreadMessages(ctx, sess.ID, tids, perThread); err == nil {
				recent = rm
			}
		}
	}
	brief := domain.BuildSuccessorInstruction(domain.HandoffInstructionInput{
		Requester:      requesterLabel,
		OldSession:     sessionDisplayLabel(sess),
		HandoffNote:    note,
		Threads:        threads,
		Choice:         choice,
		Launched:       launched,
		RecentMessages: recent,
		FallbackCredit: fallbackCredit,
	})
	if authzRepo, ok := s.repo.(ports.OrchestrationAuthzRepository); ok {
		if inTeam, err := authzRepo.TakesPartInTeamThread(ctx, sess.ID); err == nil && inTeam {
			brief = domain.TeamSessionNotice + "\n\n" + brief
		}
	}
	return brief
}

func (s *OrchestrationService) completeHandoffInAttachTx(
	txCtx context.Context,
	act domain.Action,
	sess domain.SessionDetail,
	paramHandoffID int64,
	now time.Time,
) (bool, int64, []domain.HandoffTransferredThread, error) {
	var (
		handoff    domain.Handoff
		hasHandoff bool
	)
	if paramHandoffID > 0 {
		if h, hErr := s.repo.GetHandoffByID(txCtx, paramHandoffID); hErr == nil {
			handoff = h
			hasHandoff = true
		}
	}
	if !hasHandoff {
		if h, hErr := s.repo.GetHandoffByActionID(txCtx, act.ID); hErr == nil {
			handoff = h
			hasHandoff = true
		}
	}
	if !hasHandoff {
		return false, 0, nil, nil
	}

	var (
		oldSess    domain.SessionDetail
		hasOldSess bool
		predLabel  = fmt.Sprintf("session #%d", handoff.SessionID)
	)
	if s.sessions != nil {
		if os, oldErr := s.sessions.GetSessionByID(txCtx, handoff.SessionID); oldErr == nil {
			oldSess = os
			hasOldSess = true
			predLabel = fmt.Sprintf("%s#%s", os.Handle(), os.Code)
		}
	}

	switch handoff.State {
	case domain.HandoffStateLaunch, domain.HandoffStateNote:
		// Guard against cross-agent / mismatched machine or repository attachments.
		if hasOldSess {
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
			if reason := domain.CheckHandoffAttachment(
				oldSess.AgentID, sess.AgentID,
				oldSess.MachineID, sess.MachineID,
				oldSess.Repo, sess.Repo,
				expectedTool,
			); reason != "" {
				if hr := s.handoffRepo(); hr != nil {
					abandoned, abErr := hr.AbandonHandoff(txCtx, handoff.ID, reason, now)
					if abErr != nil {
						return false, 0, nil, abErr
					}
					if abandoned && oldSess.EndedAt == nil {
						oid := oldSess.ID
						if _, bErr := s.repo.InsertSessionBreadcrumb(txCtx, oldSess.AgentID, &oid, domain.BreadcrumbKindSignal, domain.HandoffLineAbandoned(reason), now); bErr != nil {
							return false, 0, nil, bErr
						}
					}
				}
				if err := s.repo.SetAbandonedHandoffSuccessor(txCtx, handoff.ID, sess.ID); err != nil {
					return false, 0, nil, err
				}
				sid := sess.ID
				if _, bErr := s.repo.InsertSessionBreadcrumb(txCtx, sess.AgentID, &sid, domain.BreadcrumbKindSignal, domain.HandoffLineLateSuccessor(predLabel), now); bErr != nil {
					return false, 0, nil, bErr
				}
				return false, 0, nil, nil
			}
		}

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
			return false, 0, nil, txErr
		}
		if done {
			return true, handoff.ID, transferredThreads, nil
		}
	case domain.HandoffStateAbandoned:
		if err := s.repo.SetAbandonedHandoffSuccessor(txCtx, handoff.ID, sess.ID); err != nil {
			return false, 0, nil, err
		}
		sid := sess.ID
		line := domain.HandoffLineLateSuccessor(predLabel)
		if _, bErr := s.repo.InsertSessionBreadcrumb(txCtx, sess.AgentID, &sid, domain.BreadcrumbKindSignal, line, now); bErr != nil {
			return false, 0, nil, bErr
		}
	}
	return false, 0, nil, nil
}

// handoffEventData gathers what the handoff line of a thread says: who asked,
// and what the successor runs on compared with the predecessor.
func (s *OrchestrationService) handoffEventData(ctx context.Context, h domain.Handoff, old domain.SessionDetail) map[string]any {
	requester := h.RequesterHandle
	if h.RequesterSessionID != nil && *h.RequesterSessionID != h.SessionID && s.sessions != nil {
		if rs, err := s.sessions.GetSessionByID(ctx, *h.RequesterSessionID); err == nil {
			requester = fmt.Sprintf("%s#%s", rs.Handle(), rs.Code)
		}
	}
	var before domain.HandoffSetup
	if old.ID > 0 {
		before.Tool = inferSessionTool(old.Adapter, old.AgentType)
	}
	if hr := s.handoffRepo(); hr != nil {
		if m, r, _, err := hr.GetSessionHandoffMetadata(ctx, h.SessionID); err == nil {
			before.Model, before.Effort = m, r
		}
	}
	var params map[string]any
	_ = json.Unmarshal(h.Parameters, &params)
	text := func(key string) string { v, _ := params[key].(string); return strings.TrimSpace(v) }
	after := domain.HandoffSetup{Tool: text("tool"), Model: text("model"), Effort: text("reasoning")}
	creditSwitch, _ := params[domain.HandoffParamCreditSwitch].(bool)
	return domain.HandoffEventData(h, requester, before, after, creditSwitch)
}

// afterHandoffAttached runs post-commit follow-up once a successor attaches to a handoff:
// terminates an idle Agora-spawned predecessor immediately, defers a mid-turn predecessor
// for gentle end (capped at 5m), or marks an externally managed predecessor as handed off.
func (s *OrchestrationService) afterHandoffAttached(ctx context.Context, handoffID int64, succSess domain.SessionDetail, now time.Time) {
	hr := s.handoffRepo()
	if hr == nil || s.sessions == nil || handoffID <= 0 {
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
		_ = hr.SetHandoffPendingEnd(ctx, handoff.ID, now)
		return
	}
	succLabel := sessionDisplayLabel(succSess)
	s.finishOldSession(ctx, handoff, oldSess, succLabel, gentle, now)
}

func (s *OrchestrationService) isSessionInTurn(ctx context.Context, sessionID int64) bool {
	pm := s.GetSessionPresences(ctx, []int64{sessionID})
	if p, ok := pm[sessionID]; ok && p.InTurn != nil {
		return *p.InTurn
	}
	return false
}

func (s *OrchestrationService) finishOldSession(
	ctx context.Context,
	handoff domain.Handoff,
	oldSess domain.SessionDetail,
	succLabel string,
	gentle bool,
	now time.Time,
) {
	hr := s.handoffRepo()
	if hr == nil {
		return
	}
	if oldSess.EndedAt != nil {
		_ = hr.SetHandoffEnd(ctx, handoff.ID, domain.HandoffEndClosed, nil)
		return
	}

	prevSpawn, _ := hr.GetSessionLastSpawnAction(ctx, oldSess.ID)
	launchedByAgora := prevSpawn != nil

	if launchedByAgora {
		if gentle && s.isSessionInTurn(ctx, oldSess.ID) {
			_ = hr.SetHandoffPendingEnd(ctx, handoff.ID, now)
			return
		}
		tool := inferSessionTool(oldSess.Adapter, oldSess.AgentType)
		termParams := buildTerminateActionParams(terminatePayloadInput{
			MachineID:  oldSess.MachineID,
			SessionID:  oldSess.ID,
			Tool:       tool,
			SessionKey: oldSess.SessionKey,
			Code:       oldSess.Code,
			PID:        oldSess.PID,
			CWD:        oldSess.CWD,
			Reason:     fmt.Sprintf("handed off to %s", succLabel),
			HandoffID:  handoff.ID,
			SpawnAct:   prevSpawn,
		})
		paramsJSON, _ := json.Marshal(termParams)
		var targetInstID *int64
		if _, _, instID, mErr := hr.GetSessionHandoffMetadata(ctx, oldSess.ID); mErr == nil && instID != nil && *instID > 0 {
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
			return hr.SetHandoffEnd(txCtx, handoff.ID, domain.HandoffEndTerminated, &aid)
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

	// Externally managed session (terminal/IDE) or terminate queueing fallback:
	// mark handed off and notify the predecessor with a final breadcrumb.
	_ = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		if err := hr.SetHandoffEnd(txCtx, handoff.ID, domain.HandoffEndMarked, nil); err != nil {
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
	hr := s.handoffRepo()
	if hr == nil || s.sessions == nil {
		return false, nil
	}
	pending, err := hr.GetPendingEndHandoffBySession(ctx, sessionID)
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
	claimed, err := hr.TakePendingHandoffEnd(ctx, pending.ID)
	if err != nil || !claimed {
		return false, err
	}
	oldSess, err := s.sessions.GetSessionByID(ctx, pending.SessionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			_ = hr.SetHandoffEnd(ctx, pending.ID, domain.HandoffEndClosed, nil)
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
	var retAt *time.Time
	if hr := s.handoffRepo(); hr != nil {
		retAt, err = hr.GetHandoffReturnTimestamp(ctx, handoffID)
		if err != nil {
			return nil, err
		}
	}
	return domain.EvaluateHandoffReturn(h, retAt, s.clock.Now().UTC(), delayMin), nil
}

// ListSilentHandoffs lists unseen completed handoffs for ownerUserID whose
// successor has not posted back within delayMin minutes.
func (s *OrchestrationService) ListSilentHandoffs(ctx context.Context, ownerUserID int64, delayMin float64) ([]domain.Handoff, error) {
	hr := s.handoffRepo()
	if hr == nil {
		return nil, nil
	}
	if delayMin <= 0 {
		delayMin = domain.HandoffDefaultReturnDelayMins
	}
	cutoff := s.clock.Now().UTC().Add(-time.Duration(delayMin * float64(time.Minute)))
	return hr.ListSilentDoneHandoffsByOwner(ctx, ownerUserID, cutoff)
}

// IsHandoffReturnCooldownActive reports whether sessionID is within the
// 30-minute AFTER_RETURN anti-loop cooldown window after a handoff takeover.
func (s *OrchestrationService) IsHandoffReturnCooldownActive(ctx context.Context, sessionID int64) (bool, error) {
	hr := s.handoffRepo()
	if hr == nil {
		return false, nil
	}
	retAt, doneAt, err := hr.GetSuccessorRecentReturn(ctx, sessionID)
	if err != nil {
		return false, err
	}
	return domain.HandoffReturnCooldownActive(retAt, doneAt, s.clock.Now().UTC()), nil
}

// RequestHandoff initiates a relay/handoff for a live session.
func (s *OrchestrationService) RequestHandoff(ctx context.Context, actor domain.Actor, sessionID int64, in RequestHandoffInput) (domain.Handoff, error) {
	if !actor.IsAuthenticated() || actor.Kind == domain.ActorGateway {
		return domain.Handoff{}, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"External gateways cannot initiate session handoffs.",
			"Authenticate as a session, machine, or operator.",
		)
	}
	sess, err := s.sessions.GetSessionByID(ctx, sessionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Handoff{}, domain.NotFound(
				apiv3.CodeUnknownSession,
				fmt.Sprintf("Session %d was not found.", sessionID),
				"Verify the session identifier.",
			)
		}
		return domain.Handoff{}, err
	}
	if sess.OwnerUserID != actor.UserID {
		return domain.Handoff{}, domain.Forbidden(
			apiv3.CodeForeignSession,
			"You cannot initiate a handoff for a session belonging to another owner.",
			"Target a session within your own workspace.",
		)
	}
	if ref := domain.CheckHandoffScope(actor, sess.MachineID); ref != nil {
		return domain.Handoff{}, ref
	}
	if sess.EndedAt != nil {
		return domain.Handoff{}, domain.Conflict(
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
		return domain.Handoff{}, err
	}

	trigger := strings.TrimSpace(in.TriggerKind)
	if trigger != domain.HandoffTriggerAuto && trigger != domain.HandoffTriggerHibernate {
		trigger = domain.HandoffTriggerManual
	}

	// 30-minute AFTER_RETURN anti-loop guard for automatic handoffs.
	if trigger == domain.HandoffTriggerAuto {
		if active, cErr := s.IsHandoffReturnCooldownActive(ctx, sess.ID); cErr == nil && active {
			return domain.Handoff{}, domain.Conflict(
				apiv3.CodeHandoffInProgress,
				fmt.Sprintf("Session %d recently completed a handoff takeover; waiting for the 30-minute post-return cooldown.", sess.ID),
				"Wait until 30 minutes after the successor's return before triggering another automatic handoff.",
			)
		}
	}

	// Checked on the caller's input only: the delayed launch replays the
	// resolved tool with the stored level through prepareHandoffLaunch.
	if ref := domain.CheckLevelWithoutExplicitChoice(in.Level, in.Tool, in.Model); ref != nil {
		return domain.Handoff{}, ref
	}

	prep, err := s.prepareHandoffLaunch(ctx, sess, in)
	if err != nil {
		ownerID := sess.OwnerUserID
		recordConductGuardrailBlock(ctx, s.conductRepo, s.logger, actor, 0, &ownerID, "request_handoff", s.clock.Now().UTC(), err)
		return domain.Handoff{}, err
	}

	// Max-tier guardrail on a level rise: the successor's final model (or
	// the target tool's declared default), ranked with the owner's settings.
	// Keeping the same model, or a session already at max, is no rise.
	approvedBy, err := s.checkHandoffMaxLevel(ctx, actor, sess, prep, in)
	if err != nil {
		return domain.Handoff{}, err
	}

	// Enforce ZDR boundary before creating the handoff record.
	if !prep.Project.marks.ClientZDR {
		var (
			insts    []domain.Installation
			accounts []domain.ToolAccount
			choices  []domain.InventoryChoice
		)
		if _, ok := s.repo.(ports.OrchestrationAuthzRepository); ok {
			var instErr, accErr, choicesErr error
			insts, instErr = s.repo.ListInstallationsByMachine(ctx, sess.MachineID)
			if instErr != nil {
				return domain.Handoff{}, fmt.Errorf("list installations for machine %d: %w", sess.MachineID, instErr)
			}
			accounts, accErr = s.repo.ListToolAccountsByOwner(ctx, sess.OwnerUserID)
			if accErr != nil {
				return domain.Handoff{}, fmt.Errorf("list tool accounts for owner %d: %w", sess.OwnerUserID, accErr)
			}
			// A failed guard read refuses.
			choices, choicesErr = s.repo.ListInventoryChoicesByMachine(ctx, sess.MachineID)
			if choicesErr != nil {
				return domain.Handoff{}, fmt.Errorf("list inventory choices for machine %d: %w", sess.MachineID, choicesErr)
			}
		}
		if zdrRef := domain.CheckSessionToolZDRAllowed(prep.Tool, sess.CWD, sess.Repo, insts, accounts, choices); zdrRef != nil {
			return domain.Handoff{}, zdrRef
		}
	}

	if err := s.checkHandoffRepositoryApproved(ctx, actor, sess, prep.Tool); err != nil {
		return domain.Handoff{}, err
	}

	delayMin := in.DelayMinutes
	if delayMin <= 0 {
		delayMin = domain.HandoffDefaultDelayMinutes
	}
	now := s.clock.Now().UTC()
	dueAt := now.Add(time.Duration(delayMin) * time.Minute)

	paramsMap := map[string]any{
		"tool":         prep.Tool,
		"model":        prep.Model,
		"tool_changed": prep.ToolChanged,
		"depth":        prep.Depth,
	}
	if prep.Reasoning != "" {
		paramsMap["reasoning"] = prep.Reasoning
	}
	if prep.Level != "" {
		paramsMap["level"] = prep.Level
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
	paramsJSON, err := json.Marshal(paramsMap)
	if err != nil {
		return domain.Handoff{}, fmt.Errorf("marshal handoff parameters: %w", err)
	}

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
	ownerID := sess.OwnerUserID

	var created domain.Handoff
	var launchAction *domain.Action
	var notifiedNote bool

	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		h, txErr := s.repo.CreateHandoff(txCtx, domain.Handoff{
			SessionID:          sess.ID,
			AgentID:            sess.AgentID,
			State:              domain.HandoffStateNote,
			RequesterKind:      requesterKindOf(actor),
			RequesterAgentID:   reqAgentID,
			RequesterSessionID: reqSessionID,
			RequesterHandle:    handle,
			OwnerUserID:        &ownerID,
			Parameters:         paramsJSON,
			Reason:             strings.TrimSpace(in.Reason),
			RequestedAt:        now,
			DueAt:              &dueAt,
			TriggerKind:        trigger,
			TriggerContext:     in.TriggerContext,
			TriggerThreshold:   in.TriggerThreshold,
		})
		if txErr != nil {
			if errors.Is(txErr, domain.ErrConflict) {
				return domain.Conflict(
					apiv3.CodeHandoffInProgress,
					fmt.Sprintf("Session %d already has an active handoff in progress.", sess.ID),
					"Wait for the current handoff to complete or deposit its handoff note.",
				)
			}
			return txErr
		}
		created = h
		hid := h.ID
		if txErr = s.consumeMaxLevelApproval(txCtx, actor, approvedBy, "handoff", nil, &hid); txErr != nil {
			return txErr
		}

		// If the caller supplied the handoff note immediately (e.g. emergency
		// credit rescue), build the enriched successor prompt and queue launch now.
		if note := strings.TrimSpace(in.HandoffNote); note != "" {
			handoffName := strings.TrimSpace(sess.Role)
			if handoffName == "" {
				handoffName = strings.TrimSpace(sess.AgentName)
			}
			if handoffName == "" {
				handoffName = prep.Tool
			}
			instruction := s.buildSuccessorInstruction(txCtx, sess, handle, note, prep.Choice, prep.FallbackCredit, now)
			actParamsMap := map[string]any{
				"machine_id":             sess.MachineID,
				"machine":                sess.MachineName,
				"handoff_id":             h.ID,
				"predecessor_id":         sess.ID,
				"predecessor_session_id": sess.ID,
				"tool":                   prep.Tool,
				"model":                  prep.Model,
				"repository":             sess.Repo,
				"repo":                   sess.Repo,
				"folder":                 sess.CWD,
				"cwd":                    sess.CWD,
				"role":                   sess.Role,
				"name":                   handoffName,
				"brief":                  note,
				"instruction":            instruction,
			}
			if prep.Reasoning != "" {
				actParamsMap["reasoning"] = prep.Reasoning
			}
			if prep.Level != "" {
				actParamsMap["level"] = prep.Level
			}
			if prep.LevelFallback != nil {
				actParamsMap["level_fallback"] = prep.LevelFallback
			}
			if prep.Isolation != "" {
				actParamsMap["isolation"] = prep.Isolation
			}
			if prep.FallbackCredit {
				actParamsMap["fallback_credit"] = true
			}
			if approvedBy > 0 {
				actParamsMap["approved_by"] = approvedBy
			}
			var (
				targetInstID    *int64
				targetAccountID *int64
			)
			if inst, instErr := s.repo.FindInstallationByMachineAndTool(txCtx, sess.MachineID, prep.Tool); instErr == nil {
				iid := inst.ID
				targetInstID = &iid
				targetAccountID = inst.ToolAccountID
			}
			actParams, _ := json.Marshal(actParamsMap)
			act, actErr := s.repo.CreateAction(txCtx, domain.Action{
				Type:                 domain.ActionTypeSessionSpawn,
				TargetSessionID:      nil,
				TargetInstallationID: targetInstID,
				TargetToolAccountID:  targetAccountID,
				RequesterKind:        requesterKindOf(actor),
				RequesterAgentID:     reqAgentID,
				RequesterSessionID:   reqSessionID,
				RequesterHandle:      handle,
				Depth:                prep.Depth,
				State:                domain.ActionStateRequested,
				Parameters:           actParams,
				RequestedAt:          now,
			})
			if actErr != nil {
				return actErr
			}
			updated, upErr := s.repo.UpdateHandoffNoteAndLaunch(txCtx, h.ID, note, act.ID, now)
			if upErr != nil {
				return upErr
			}
			created = updated
			launchAction = &act
		} else {
			sid := sess.ID
			var reqLine string
			if trigger == domain.HandoffTriggerHibernate {
				reqLine = domain.HandoffHibernateLineRequest(float64(delayMin))
			} else if trigger == domain.HandoffTriggerAuto && in.TriggerContext != nil && in.TriggerThreshold != nil {
				reqLine = domain.HandoffAutoLineRequest(*in.TriggerContext, *in.TriggerThreshold, float64(delayMin))
			} else {
				reqLine = domain.HandoffLineRequest(handle, float64(delayMin))
			}
			if _, bErr := s.repo.InsertSessionBreadcrumb(txCtx, sess.AgentID, &sid, domain.BreadcrumbKindSignal, reqLine, now); bErr != nil {
				return bErr
			}
			// Emit open-thread memory aid breadcrumbs so the outgoing session does not
			// have to recall its threads from memory.
			if hr := s.handoffRepo(); hr != nil {
				inv, invErr := hr.BuildSessionThreadInventory(txCtx, sess.ID, sess.AgentID, now)
				if invErr != nil {
					return invErr
				}
				for _, aidLine := range domain.HandoffMemoryAidLines(inv) {
					if _, bErr := s.repo.InsertSessionBreadcrumb(txCtx, sess.AgentID, &sid, domain.BreadcrumbKindSignal, aidLine, now); bErr != nil {
						return bErr
					}
				}
			}
			notifiedNote = true
		}
		return nil
	})
	if err != nil {
		recordConductGuardrailBlock(ctx, s.conductRepo, s.logger, actor, 0, &ownerID, "request_handoff", now, err)
		return domain.Handoff{}, err
	}

	if launchAction != nil {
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

	if strings.TrimSpace(in.HandoffNote) != "" {
		recordHandoffNoteConduct(ctx, s.conductRepo, s.logger, in.HandoffNote, sess.AgentID, sess.ID, &ownerID, now)
	}
	return created, nil
}

// checkHandoffRepositoryApproved applies the launch rule on the project to the
// successor of a session.
func (s *OrchestrationService) checkHandoffRepositoryApproved(ctx context.Context, actor domain.Actor, sess domain.SessionDetail, tool string) error {
	if _, ok := s.repo.(ports.OrchestrationAuthzRepository); !ok {
		return nil
	}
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

// DepositHandoffNote deposits a handoff note for an active handoff and launches the successor action.
// Missing continuity headings never block or return 422; callers may inspect
// domain.HandoffReminderConsignes(note) for the non-blocking advisory warning.
func (s *OrchestrationService) DepositHandoffNote(ctx context.Context, actor domain.Actor, sessionID int64, note string) (domain.Handoff, domain.Action, error) {
	if !actor.IsAuthenticated() || actor.Kind == domain.ActorGateway {
		return domain.Handoff{}, domain.Action{}, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"Authentication is required to deposit a handoff note.",
			"Authenticate as the owning session or operator.",
		)
	}
	if actor.Kind == domain.ActorSession && actor.SessionID != sessionID {
		return domain.Handoff{}, domain.Action{}, domain.Forbidden(
			apiv3.CodeForeignSession,
			"A session may only deposit its own handoff note.",
			"Target your own session identifier.",
		)
	}
	trimmed := strings.TrimSpace(note)
	if trimmed == "" || len(trimmed) > domain.HandoffNoteMaxBase {
		return domain.Handoff{}, domain.Action{}, domain.InvalidInput(
			apiv3.CodeEmptyHandoffNote,
			"Handoff note must be between 1 and 200000 characters.",
			"Provide a non-empty handoff note.",
			apiv3.FieldProblem{Name: "note", Problem: "must be non-empty and <= 200000 characters"},
		)
	}

	sess, err := s.sessions.GetSessionByID(ctx, sessionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Handoff{}, domain.Action{}, domain.NotFound(
				apiv3.CodeUnknownSession,
				fmt.Sprintf("Session %d was not found.", sessionID),
				"Verify the session identifier.",
			)
		}
		return domain.Handoff{}, domain.Action{}, err
	}
	if sess.OwnerUserID != actor.UserID {
		return domain.Handoff{}, domain.Action{}, domain.Forbidden(
			apiv3.CodeForeignSession,
			"Session belongs to another owner.",
			"Target a session within your own workspace.",
		)
	}

	if ref := domain.CheckSessionScope(actor, sess.MachineID); ref != nil {
		return domain.Handoff{}, domain.Action{}, ref
	}

	handoff, err := s.repo.GetActiveHandoffBySession(ctx, sessionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Handoff{}, domain.Action{}, domain.NotFound(
				apiv3.CodeNoHandoff,
				fmt.Sprintf("No active handoff was found for session %d.", sessionID),
				"Request a handoff before depositing a handoff note.",
			)
		}
		return domain.Handoff{}, domain.Action{}, err
	}
	if handoff.State != domain.HandoffStateNote {
		return domain.Handoff{}, domain.Action{}, domain.Conflict(
			apiv3.CodeHandoffInProgress,
			fmt.Sprintf("Handoff %d is already in state %q.", handoff.ID, handoff.State),
			"A handoff note has already been deposited.",
		)
	}

	now := s.clock.Now().UTC()

	// Warm hibernation: deposit the note, transition to 'hibernated', and
	// immediately terminate the source session without launching a successor.
	if handoff.TriggerKind == domain.HandoffTriggerHibernate {
		whr := s.warmHibernateRepo()
		if whr == nil {
			return domain.Handoff{}, domain.Action{}, fmt.Errorf("warm hibernation repository is not configured")
		}
		var updatedHandoff domain.Handoff
		err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
			var txErr error
			updatedHandoff, txErr = whr.UpdateHandoffNoteAndHibernate(txCtx, handoff.ID, trimmed, now)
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
		ownerID := sess.OwnerUserID
		recordHandoffNoteConduct(ctx, s.conductRepo, s.logger, trimmed, sess.AgentID, sess.ID, &ownerID, now)

		termAct, termErr := s.TerminateSession(ctx, actor, sess.ID, "Warm hibernation: handoff note deposited.")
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

	var handoffParams map[string]any
	if len(handoff.Parameters) > 0 {
		_ = json.Unmarshal(handoff.Parameters, &handoffParams)
	}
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
			return domain.Handoff{}, domain.Action{}, err
		}
		if err := project.check(prep.Tool, prep.Model); err != nil {
			return domain.Handoff{}, domain.Action{}, err
		}
		prep.Project = project
	}
	if storedFallback {
		prep.FallbackCredit = true
	}
	// The level was arbitrated at the request: what it said then still holds.
	prep.LevelFallback = levelFallbackOf(handoffParams)
	if prep.Choice != nil {
		prep.Choice.Fallback = prep.LevelFallback
	}
	// The account may have been suspended since the handoff was requested.
	if err := s.checkHandoffToolNotSuspended(ctx, sess, prep.Tool); err != nil {
		return domain.Handoff{}, domain.Action{}, err
	}
	// Re-verify ZDR boundary before queuing the successor launch action.
	if !prep.Project.marks.ClientZDR {
		if _, ok := s.repo.(ports.OrchestrationAuthzRepository); ok {
			var instErr, accErr, choicesErr error
			insts, instErr := s.repo.ListInstallationsByMachine(ctx, sess.MachineID)
			if instErr != nil {
				return domain.Handoff{}, domain.Action{}, fmt.Errorf("list installations for machine %d: %w", sess.MachineID, instErr)
			}
			accounts, accErr := s.repo.ListToolAccountsByOwner(ctx, sess.OwnerUserID)
			if accErr != nil {
				return domain.Handoff{}, domain.Action{}, fmt.Errorf("list tool accounts for owner %d: %w", sess.OwnerUserID, accErr)
			}
			// A failed guard read refuses.
			choices, choicesErr := s.repo.ListInventoryChoicesByMachine(ctx, sess.MachineID)
			if choicesErr != nil {
				return domain.Handoff{}, domain.Action{}, fmt.Errorf("list inventory choices for machine %d: %w", sess.MachineID, choicesErr)
			}
			if zdrRef := domain.CheckSessionToolZDRAllowed(prep.Tool, sess.CWD, sess.Repo, insts, accounts, choices); zdrRef != nil {
				return domain.Handoff{}, domain.Action{}, zdrRef
			}
		}
	}
	// The project's approval may have changed since the handoff was requested.
	if err := s.checkHandoffRepositoryApproved(ctx, actor, sess, prep.Tool); err != nil {
		return domain.Handoff{}, domain.Action{}, err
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
	requesterLabel := strings.TrimSpace(handoff.RequesterHandle)
	if requesterLabel == "" {
		requesterLabel = actor.Handle()
	}
	if requesterLabel == "" {
		requesterLabel = sess.Handle()
	}

	instruction := s.buildSuccessorInstruction(ctx, sess, requesterLabel, trimmed, prep.Choice, prep.FallbackCredit, now)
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
	if prep.Model != "" {
		paramsMap["model"] = prep.Model
	}
	if prep.Reasoning != "" {
		paramsMap["reasoning"] = prep.Reasoning
	}
	if prep.Level != "" {
		paramsMap["level"] = prep.Level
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
	if approvedBy := parsePositiveInt64Value(handoffParams["approved_by"]); approvedBy > 0 {
		paramsMap["approved_by"] = approvedBy
	}
	var originThreadID *int64
	if rawTID, ok := handoffParams["thread_id"]; ok {
		if tid := parsePositiveInt64Value(rawTID); tid > 0 {
			paramsMap["thread_id"] = tid
			originThreadID = &tid
		}
	}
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

	var (
		updatedHandoff domain.Handoff
		launchAction   domain.Action
	)
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var (
			targetInstID    *int64
			targetAccountID *int64
		)
		if inst, instErr := s.repo.FindInstallationByMachineAndTool(txCtx, sess.MachineID, prep.Tool); instErr == nil {
			iid := inst.ID
			targetInstID = &iid
			targetAccountID = inst.ToolAccountID
		}
		var txErr error
		launchAction, txErr = s.repo.CreateAction(txCtx, domain.Action{
			Type:                 domain.ActionTypeSessionSpawn,
			TargetSessionID:      nil,
			TargetInstallationID: targetInstID,
			TargetToolAccountID:  targetAccountID,
			RequesterKind:        requesterKindOf(actor),
			RequesterAgentID:     reqAgentID,
			RequesterSessionID:   reqSessionID,
			RequesterHandle:      handle,
			OriginThreadID:       originThreadID,
			Depth:                prep.Depth,
			State:                domain.ActionStateRequested,
			Parameters:           paramsJSON,
			RequestedAt:          now,
		})
		if txErr != nil {
			return txErr
		}
		updatedHandoff, txErr = s.repo.UpdateHandoffNoteAndLaunch(txCtx, handoff.ID, trimmed, launchAction.ID, now)
		return txErr
	})
	if err != nil {
		return domain.Handoff{}, domain.Action{}, err
	}

	s.publishMachineWake(ctx, sess.MachineID, "action.requested", map[string]any{
		"action_id":  launchAction.ID,
		"type":       launchAction.Type,
		"handoff_id": updatedHandoff.ID,
	})

	ownerID := sess.OwnerUserID
	recordHandoffNoteConduct(ctx, s.conductRepo, s.logger, trimmed, sess.AgentID, sess.ID, &ownerID, now)
	return updatedHandoff, launchAction, nil
}

func (s *OrchestrationService) warmHibernateRepo() ports.WarmHibernateHandoffRepository {
	if r, ok := s.repo.(ports.WarmHibernateHandoffRepository); ok {
		return r
	}
	return nil
}

// WakeHibernatedHandoffsForThread atomically wakes all hibernated handoffs
// linked to an open, non-archived thread and spawns their fresh successors
// after re-verifying ZDR, repository approval, and tool suspension policies.
// When excludeSessionID is non-nil, handoffs owned by that session are skipped
// so a session posting while shutting down cannot wake its own hibernated handoff.
func (s *OrchestrationService) WakeHibernatedHandoffsForThread(ctx context.Context, threadID int64, excludeSessionID *int64) (int, error) {
	whr := s.warmHibernateRepo()
	if whr == nil || threadID <= 0 {
		return 0, nil
	}
	ids, err := whr.ListHibernatedHandoffIDsForThread(ctx, threadID, excludeSessionID)
	if err != nil {
		return 0, err
	}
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
	whr := s.warmHibernateRepo()
	if whr == nil {
		return false, nil
	}
	now := s.clock.Now().UTC()
	dueAt := now.Add(15 * time.Minute)

	var (
		woken        bool
		sess         domain.SessionDetail
		launchAction domain.Action
		updated      domain.Handoff
	)
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		claimed, claimErr := whr.ClaimHibernatedHandoffForLaunch(txCtx, handoffID, dueAt)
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

		// Re-verify non-suspended tool, ZDR policy, and allowed repository before spawning.
		if err := s.checkHandoffToolNotSuspended(txCtx, sess, prep.Tool); err != nil {
			return err
		}
		if !prep.Project.marks.ClientZDR {
			if _, ok := s.repo.(ports.OrchestrationAuthzRepository); ok {
				insts, instErr := s.repo.ListInstallationsByMachine(txCtx, sess.MachineID)
				if instErr != nil {
					return fmt.Errorf("list installations for machine %d: %w", sess.MachineID, instErr)
				}
				accounts, accErr := s.repo.ListToolAccountsByOwner(txCtx, sess.OwnerUserID)
				if accErr != nil {
					return fmt.Errorf("list tool accounts for owner %d: %w", sess.OwnerUserID, accErr)
				}
				choices, choicesErr := s.repo.ListInventoryChoicesByMachine(txCtx, sess.MachineID)
				if choicesErr != nil {
					return fmt.Errorf("list inventory choices for machine %d: %w", sess.MachineID, choicesErr)
				}
				if zdrRef := domain.CheckSessionToolZDRAllowed(prep.Tool, sess.CWD, sess.Repo, insts, accounts, choices); zdrRef != nil {
					return zdrRef
				}
			}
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
		instruction := s.buildSuccessorInstruction(txCtx, sess, requesterLabel, note, prep.Choice, prep.FallbackCredit, now)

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
		if prep.Model != "" {
			paramsMap["model"] = prep.Model
		}
		if prep.Reasoning != "" {
			paramsMap["reasoning"] = prep.Reasoning
		}
		if prep.Level != "" {
			paramsMap["level"] = prep.Level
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
		if approvedBy := parsePositiveInt64Value(handoffParams["approved_by"]); approvedBy > 0 {
			paramsMap["approved_by"] = approvedBy
		}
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
		paramsJSON, _ := json.Marshal(paramsMap)

		var (
			targetInstID    *int64
			targetAccountID *int64
		)
		if inst, instErr := s.repo.FindInstallationByMachineAndTool(txCtx, sess.MachineID, prep.Tool); instErr == nil {
			iid := inst.ID
			targetInstID = &iid
			targetAccountID = inst.ToolAccountID
		}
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
		updated, actErr = whr.SetHandoffLaunchAction(txCtx, claimed.ID, launchAction.ID)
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

	s.publishMachineWake(ctx, sess.MachineID, "action.requested", map[string]any{
		"action_id":  launchAction.ID,
		"type":       launchAction.Type,
		"handoff_id": updated.ID,
	})
	return true, nil
}
