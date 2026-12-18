package app

// LaunchSession phases: tool and model selection, project guards, thread
// creation, and launch action persistence.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

type launchProjectResult struct {
	sel          launchSelection
	resolvedRepo string
	resolvedCWD  string
	project      domain.ProjectMarks
	usable       []domain.Installation
}

func (s *OrchestrationService) launchMatchExplicitToolAndProject(ctx context.Context, actor domain.Actor, in LaunchSessionInput, rc launchRefusalContext, mach domain.Machine, snap launchMachineSnapshot, sel launchSelection, prepared launchPrepared) (launchProjectResult, error) {
	if prepared.rawTool != "" && len(snap.declared) > 0 {
		matched := matchInstalledTool(prepared.rawTool, prepared.normalizedTool, snap.unsuspended)
		if matched == nil {
			// The tool is only served here by a suspended account.
			if inst := matchInstalledTool(prepared.rawTool, prepared.normalizedTool, snap.available); inst != nil {
				if ref := domain.CheckInstallationNotSuspended(*inst, snap.ownerAccounts); ref != nil {
					s.notifyLaunchRefusal(ctx, rc, sel, ref)
					return launchProjectResult{}, ref
				}
			}
			// The tool is declared on the machine but the owner's decision
			// keeps it out (#971): the refusal names the gesture and who can
			// do it, instead of the generic "not served".
			if inst := matchInstalledTool(prepared.rawTool, prepared.normalizedTool, snap.declared); inst != nil {
				if state := ownerKeptOutState(*inst, snap.choices); state != "" {
					ref := ownerKeptOutRefusal(actor, mach.Name, *inst, state)
					s.notifyLaunchRefusal(ctx, rc, sel, ref)
					return launchProjectResult{}, ref
				}
			}
			why := fmt.Sprintf("Tool %q is not served by machine %q (no available tools).", sel.tool, mach.Name)
			whatToDo := fmt.Sprintf("Verify tool installations and exclusions on machine %q.", mach.Name)
			if len(snap.availableTools) > 0 {
				availList := strings.Join(snap.availableTools, ", ")
				why = fmt.Sprintf("Tool %q is not served by machine %q (available: %s).", sel.tool, mach.Name, availList)
				whatToDo = fmt.Sprintf("Choose one of the available tools on %s: %s.", mach.Name, availList)
			}
			ref := domain.InvalidInput(
				apiv3.CodeInvalidField,
				why,
				whatToDo,
				apiv3.FieldProblem{Name: "tool", Problem: "not served by target machine"},
			)
			s.notifyLaunchRefusal(ctx, rc, sel, ref)
			return launchProjectResult{}, ref
		}
		sel.tool = matched.Tool
		id := matched.ID
		sel.targetInstID = &id
	}
	// Pre-resolve target repository/folder and ZDR requirement before
	// arbitration or new-thread creation so refusals leave no orphan threads.
	resolvedRepo := strings.TrimSpace(in.Repo)
	resolvedCWD := strings.TrimSpace(in.CWD)
	if resolvedCWD == "" && resolvedRepo != "" {
		resolvedRepo, resolvedCWD = resolveLaunchRepository(resolvedRepo, snap.installations, sel.targetInstID, snap.choices)
	}
	// The owner's data marks (#211): on a client project they decide alone.
	project, err := s.launchProjectMarks(ctx, actor.UserID, mach.ID, resolvedRepo, resolvedCWD, snap.installations)
	if err != nil {
		return launchProjectResult{}, err
	}
	usableInstallations := domain.InstallationsForProject(snap.unsuspended, snap.ownerAccounts, project)
	return launchProjectResult{
		sel:          sel,
		resolvedRepo: resolvedRepo,
		resolvedCWD:  resolvedCWD,
		project:      project,
		usable:       usableInstallations,
	}, nil
}

func (s *OrchestrationService) launchPickTargetInstallation(ctx context.Context, rc launchRefusalContext, ownerUserID int64, machineName string, project domain.ProjectMarks, snap launchMachineSnapshot, usableInstallations []domain.Installation, sel launchSelection) (launchSelection, error) {
	if sel.targetInstID == nil {
		for _, inst := range usableInstallations {
			if sel.tool != "" && strings.EqualFold(inst.Tool, sel.tool) {
				id := inst.ID
				sel.targetInstID = &id
				break
			}
		}
	}
	if sel.targetInstID == nil && len(usableInstallations) > 0 && sel.tool == "" {
		quotas, err := s.repo.ListQuotasByOwner(ctx, ownerUserID)
		if err != nil {
			return sel, err
		}
		keptOut := domain.UnknownFillings(snap.ownerAccounts, quotas, s.clock.Now().UTC())
		if project.NoProject {
			maps.Copy(keptOut, domain.SupervisedProviders(snap.ownerAccounts))
		}
		pickIdx := domain.FirstPickable(usableInstallations, snap.ownerAccounts, keptOut)
		if pickIdx < 0 {
			ref := domain.NothingPickable(machineName)
			s.notifyLaunchRefusal(ctx, rc, sel, ref)
			return sel, ref
		}
		id := usableInstallations[pickIdx].ID
		sel.targetInstID = &id
		sel.tool = usableInstallations[pickIdx].Tool
	}
	return sel, nil
}

func (s *OrchestrationService) launchValidateChosenTool(ctx context.Context, rc launchRefusalContext, machineName string, project domain.ProjectMarks, snap launchMachineSnapshot, sel launchSelection) error {
	// Final word on the resolved tool, whichever path chose it (explicit, by model,
	// arbitrated or picked): a suspended provider is never launched.
	if sel.tool != "" {
		if ref := domain.CheckToolNotSuspended(sel.tool, snap.available, snap.ownerAccounts); ref != nil {
			s.notifyLaunchRefusal(ctx, rc, sel, ref)
			return ref
		}
	}
	if sel.tool == "" && len(snap.available) > 0 && len(snap.unsuspended) == 0 {
		ref := domain.AllAccountsSuspendedRefusal(machineName)
		s.notifyLaunchRefusal(ctx, rc, sel, ref)
		return ref
	}
	if sel.tool == "" {
		ref := domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("No spawnable tool could be selected on machine %q.", machineName),
			fmt.Sprintf("Declare and confirm a tool on %s or specify 'tool' explicitly.", machineName),
			apiv3.FieldProblem{Name: "tool", Problem: "required"},
		)
		s.notifyLaunchRefusal(ctx, rc, sel, ref)
		return ref
	}
	if ref := domain.CheckProjectTool(project, sel.tool, snap.available, snap.ownerAccounts); ref != nil {
		s.notifyLaunchRefusal(ctx, rc, sel, ref)
		return ref
	}
	return nil
}

type launchFinalized struct {
	sel           launchSelection
	levelFallback *domain.LevelFallback
	approvedBy    int64
	warning       string
	resolvedRepo  string
	resolvedCWD   string
}

func (s *OrchestrationService) launchFinalizeSelection(ctx context.Context, actor domain.Actor, in LaunchSessionInput, rc launchRefusalContext, mach domain.Machine, snap launchMachineSnapshot, rank int, sel launchSelection, project domain.ProjectMarks, resolvedRepo, resolvedCWD string) (launchFinalized, error) {
	// Deterministic pre-flight quadruplet check: verify the chosen model is in
	// the target tool's declared catalog on this machine (listing available
	// models on refusal) and resolve the account from the installation's model
	// lists, never from the tool's default account.
	quad, err := s.resolveLaunchQuadruplet(
		ctx, actor.UserID, mach.Name, snap.available, sel.targetInstID,
		sel.tool, sel.model, sel.provider, snap.ownerAccounts,
	)
	if err != nil {
		return launchFinalized{}, err
	}
	if quad.Refusal != nil {
		s.notifyLaunchRefusal(ctx, rc, sel, quad.Refusal)
		return launchFinalized{}, quad.Refusal
	}
	sel.targetInstID = quad.InstID
	sel.targetAccountID = quad.AccountID
	sel.model = quad.Model
	sel.provider = quad.Provider
	// Explicit launch on an exhausted or quota-paused subscription (#912):
	// refused here, once the account and model are resolved, unless confirmed.
	if ref := s.checkLaunchNotExhausted(ctx, actor, in, rc, sel, snap); ref != nil {
		return launchFinalized{}, ref
	}
	if ref := domain.CheckProjectModel(project, sel.tool, sel.model, snap.available, snap.ownerAccounts); ref != nil {
		s.notifyLaunchRefusal(ctx, rc, sel, ref)
		return launchFinalized{}, ref
	}
	// Max-tier guardrail on the final model (explicit, arbitrated, or the
	// installation's declared default), ranked with the owner's level settings.
	choices, legacy := s.levelConfigOf(ctx, actor.UserID)
	var levelFallback *domain.LevelFallback
	if strings.TrimSpace(in.Level) != "" {
		levelFallback = domain.NewLevelFallback(rank, sel.tool, sel.model, sel.effort, choices, legacy, sel.levelReason)
	}
	finalModelRank, unknownModel := guardedModelRank(sel.tool, sel.model, sel.effort,
		findInstallationByIDOrTool(snap.available, sel.targetInstID, sel.tool), rank, choices, legacy)
	approvedBy, permErr := s.checkMaxLevelApproval(ctx, actor, in.ApprovedBy, unknownModel, rank, finalModelRank)
	if permErr != nil {
		var permRef *domain.Refusal
		if errors.As(permErr, &permRef) {
			s.notifyLaunchRefusal(ctx, rc, sel, permRef)
			return launchFinalized{}, permRef
		}
		return launchFinalized{}, permErr
	}
	if isoRef := domain.CheckIsolationSupported(sel.tool, in.Isolation); isoRef != nil {
		s.notifyLaunchRefusal(ctx, rc, sel, isoRef)
		return launchFinalized{}, isoRef
	}
	// Re-resolve repository with the finalized target installation, then
	// enforce repository approval guards before any write.
	if strings.TrimSpace(in.CWD) == "" && strings.TrimSpace(in.Repo) != "" {
		resolvedRepo, resolvedCWD = resolveLaunchRepository(strings.TrimSpace(in.Repo), snap.installations, sel.targetInstID, snap.choices)
	}
	warning, err := s.launchThreadWarning(ctx, actor.UserID, domain.ThreadSession{
		ThreadID: in.ThreadID, MachineID: mach.ID, Tool: sel.tool, Model: sel.model, ClientZDR: project.ClientZDR,
	})
	if err != nil {
		return launchFinalized{}, err
	}
	if errRef := checkRepositoryApproval(actor, mach.ID, mach.Name, sel.tool, resolvedRepo, resolvedCWD, snap.installations, snap.choices); errRef != nil {
		s.notifyLaunchRefusal(ctx, rc, sel, errRef)
		return launchFinalized{}, errRef
	}
	return launchFinalized{
		sel:           sel,
		levelFallback: levelFallback,
		approvedBy:    approvedBy,
		warning:       warning,
		resolvedRepo:  resolvedRepo,
		resolvedCWD:   resolvedCWD,
	}, nil
}

type launchThreadCreation struct {
	threadID     int64
	subject      string
	attachedDocs []domain.AttachedDocSummary
	docsAttached bool
}

func (s *OrchestrationService) launchCreateTargetThread(ctx context.Context, actor domain.Actor, in LaunchSessionInput, ownerUserID, initialThreadID int64) (launchThreadCreation, error) {
	creation := launchThreadCreation{threadID: initialThreadID}
	if initialThreadID == 0 && in.NewThread != nil {
		subject := strings.TrimSpace(in.NewThread.Subject)
		if subject == "" {
			subject = "Session launch"
		}
		creation.subject = subject
		var err error
		if len(in.NewThread.Participants) > 0 && s.messaging != nil {
			creation.threadID, creation.attachedDocs, err = s.launchCreateThreadWithParticipants(ctx, actor, in, subject)
		} else {
			creation.threadID, creation.attachedDocs, err = s.launchCreateThreadDirect(ctx, actor, in, ownerUserID, subject)
		}
		if err != nil {
			return launchThreadCreation{}, err
		}
		creation.docsAttached = true
	}
	if len(in.DocIDs) > 0 && creation.threadID <= 0 {
		return launchThreadCreation{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Attaching documents on launch requires a target thread or new_thread.",
			"Provide thread_id or new_thread alongside doc_ids.",
			apiv3.FieldProblem{Name: "doc_ids", Problem: "requires a target thread"},
		)
	}
	return creation, nil
}

func (s *OrchestrationService) launchCreateThreadWithParticipants(ctx context.Context, actor domain.Actor, in LaunchSessionInput, subject string) (int64, []domain.AttachedDocSummary, error) {
	created, err := s.messaging.CreateThread(ctx, actor, CreateThreadInput{
		Subject:      subject,
		Goal:         in.NewThread.Goal,
		Participants: in.NewThread.Participants,
		Access:       in.NewThread.Access,
		TeamID:       in.NewThread.TeamID,
		DocIDs:       in.DocIDs,
		DocReadOnly:  in.DocReadOnly,
	})
	if err != nil {
		return 0, nil, err
	}
	var attachedDocs []domain.AttachedDocSummary
	if len(in.DocIDs) > 0 && s.content != nil {
		if decks, dErr := s.content.ListDecks(ctx, actor, created.ID, false, len(in.DocIDs)+20); dErr == nil {
			for _, dk := range decks {
				attachedDocs = append(attachedDocs, domain.AttachedDocSummary{
					ID:         dk.ID,
					Title:      dk.Title,
					AccessMode: domain.EffectiveDeckAccessMode(dk.IsOrigin, dk.AccessMode, dk.OriginHasActiveGateway),
				})
			}
		}
	}
	return created.ID, attachedDocs, nil
}

func (s *OrchestrationService) launchCreateThreadDirect(ctx context.Context, actor domain.Actor, in LaunchSessionInput, ownerUserID int64, subject string) (int64, []domain.AttachedDocSummary, error) {
	sub, subRef := domain.ValidateThreadSubject(subject)
	if subRef != nil {
		return 0, nil, subRef
	}
	goal, goalRef := domain.ValidateThreadGoal(in.NewThread.Goal)
	if goalRef != nil {
		return 0, nil, goalRef
	}
	access, accRef := domain.ValidateThreadAccess(in.NewThread.Access)
	if accRef != nil {
		return 0, nil, accRef
	}
	var threadID int64
	var attachedDocs []domain.AttachedDocSummary
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		tid, docs, txErr := s.launchCreateThreadInTx(txCtx, actor, in, ownerUserID, sub, goal, access)
		threadID = tid
		attachedDocs = docs
		return txErr
	})
	if err != nil {
		return 0, nil, err
	}
	return threadID, attachedDocs, nil
}

func (s *OrchestrationService) launchCreateThreadInTx(txCtx context.Context, actor domain.Actor, in LaunchSessionInput, ownerUserID int64, sub, goal, access string) (int64, []domain.AttachedDocSummary, error) {
	tid, txErr := s.repo.CreateLaunchThread(txCtx, ownerUserID, actor, sub, goal, access, s.clock.Now().UTC())
	if txErr != nil {
		return 0, nil, txErr
	}
	docs, txErr := s.attachLaunchDocsInTx(txCtx, actor, in, tid)
	if txErr != nil {
		return 0, nil, txErr
	}
	return tid, docs, nil
}

type launchCreationInput struct {
	ownerUserID              int64
	actor                    domain.Actor
	in                       LaunchSessionInput
	mach                     domain.Machine
	threadID                 int64
	inTeamThread             bool
	docsAttachedDuringCreate bool
	attachedDocs             []domain.AttachedDocSummary
	sel                      launchSelection
	rank                     int
	levelFallback            *domain.LevelFallback
	warning                  string
	resolvedRepo             string
	resolvedCWD              string
	originThreadID           int64
	approvedBy               int64
	taskContract             *domain.TaskContract
	newThreadSubject         string
	ownerAccounts            []domain.ToolAccount
	now                      time.Time
}

func launchCreationInputFor(ownerUserID int64, actor domain.Actor, in LaunchSessionInput, mach domain.Machine, threadID int64, inTeamThread, docsAttachedDuringCreate bool, attachedDocs []domain.AttachedDocSummary, sel launchSelection, rank int, levelFallback *domain.LevelFallback, warning, resolvedRepo, resolvedCWD string, originThreadID, approvedBy int64, taskContract *domain.TaskContract, newThreadSubject string, ownerAccounts []domain.ToolAccount, now time.Time) launchCreationInput {
	return launchCreationInput{
		ownerUserID:              ownerUserID,
		actor:                    actor,
		in:                       in,
		mach:                     mach,
		threadID:                 threadID,
		inTeamThread:             inTeamThread,
		docsAttachedDuringCreate: docsAttachedDuringCreate,
		attachedDocs:             attachedDocs,
		sel:                      sel,
		rank:                     rank,
		levelFallback:            levelFallback,
		warning:                  warning,
		resolvedRepo:             resolvedRepo,
		resolvedCWD:              resolvedCWD,
		originThreadID:           originThreadID,
		approvedBy:               approvedBy,
		taskContract:             taskContract,
		newThreadSubject:         newThreadSubject,
		ownerAccounts:            ownerAccounts,
		now:                      now,
	}
}

type launchCreationResult struct {
	action        domain.Action
	briefMsgIDPtr *int64
	attachedDocs  []domain.AttachedDocSummary
}

func (s *OrchestrationService) persistLaunchAction(ctx context.Context, input launchCreationInput) (launchCreationResult, error) {
	var result launchCreationResult
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		res, txErr := s.createLaunchActionInTx(txCtx, input)
		result = res
		return txErr
	})
	if err != nil {
		return launchCreationResult{}, err
	}
	return result, nil
}

func (s *OrchestrationService) createLaunchActionInTx(txCtx context.Context, input launchCreationInput) (launchCreationResult, error) {
	attachedDocs := input.attachedDocs
	if !input.docsAttachedDuringCreate && input.threadID > 0 && len(input.in.DocIDs) > 0 {
		docs, err := s.attachLaunchDocsInTx(txCtx, input.actor, input.in, input.threadID)
		if err != nil {
			return launchCreationResult{}, err
		}
		attachedDocs = append(attachedDocs, docs...)
	}
	// In a team thread the brief goes to the session alone.
	briefText := strings.TrimSpace(input.in.Brief)
	instruction := briefText
	if input.inTeamThread {
		instruction = strings.TrimSpace(domain.TeamSessionNotice + "\n\n" + briefText)
	}
	var briefMsgIDPtr *int64
	if briefText != "" && input.threadID > 0 && !input.inTeamThread {
		summary := formatLaunchBriefSummary(strings.TrimSpace(input.in.Role), input.sel.tool, input.mach.Name)
		mid, err := s.repo.PostLaunchBriefMessage(txCtx, input.threadID, input.ownerUserID, input.actor, briefText, summary, input.now)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return launchCreationResult{}, err
		}
		if mid > 0 {
			briefMsgIDPtr = &mid
		}
	}
	paramsJSON, err := buildLaunchActionParams(input, briefText, instruction, briefMsgIDPtr, attachedDocs)
	if err != nil {
		return launchCreationResult{}, err
	}
	originThread, reqAgentID, reqSessionID, handle := launchActionRequesters(input)
	createdAction, err := s.repo.CreateAction(txCtx, domain.Action{
		Type:                 domain.ActionTypeSessionSpawn,
		TargetInstallationID: input.sel.targetInstID,
		TargetToolAccountID:  input.sel.targetAccountID,
		RequesterKind:        requesterKindOf(input.actor),
		RequesterAgentID:     reqAgentID,
		RequesterSessionID:   reqSessionID,
		RequesterHandle:      handle,
		OriginThreadID:       originThread,
		Depth:                1,
		State:                domain.ActionStateRequested,
		Parameters:           paramsJSON,
		RequestedAt:          input.now,
	})
	if err != nil {
		return launchCreationResult{}, err
	}
	if err := s.claimLaunchTrialInTx(txCtx, input); err != nil {
		return launchCreationResult{}, err
	}
	actionID := createdAction.ID
	if err := s.consumeMaxLevelApproval(txCtx, input.actor, input.approvedBy, "spawn", &actionID, nil); err != nil {
		return launchCreationResult{}, err
	}
	return launchCreationResult{action: createdAction, briefMsgIDPtr: briefMsgIDPtr, attachedDocs: attachedDocs}, nil
}

func buildLaunchActionParams(input launchCreationInput, briefText, instruction string, briefMsgIDPtr *int64, attachedDocs []domain.AttachedDocSummary) ([]byte, error) {
	spawnRole := strings.TrimSpace(input.in.Role)
	spawnName := spawnRole
	if spawnName == "" {
		label := input.resolvedRepo
		if label == "" && input.resolvedCWD != "" {
			label = path.Base(normalizeSlashPath(input.resolvedCWD))
		}
		if label != "" {
			spawnName = label + "-" + input.sel.tool
		} else {
			spawnName = input.sel.tool
		}
	}
	paramsMap := map[string]any{
		"machine_id":  input.mach.ID,
		"machine":     input.mach.Name,
		"tool":        input.sel.tool,
		"model":       input.sel.model,
		"level":       strings.TrimSpace(input.in.Level),
		"rank":        input.rank,
		"role":        spawnRole,
		"name":        spawnName,
		"brief":       briefText,
		"instruction": instruction,
		"repo":        input.resolvedRepo,
		"repository":  input.resolvedRepo,
		"cwd":         input.resolvedCWD,
		"folder":      input.resolvedCWD,
		// who chose the tool and model, written before the resolution: the
		// requester as soon as it imposed one, else Odea (#1007 chain)
		"choice": domain.LaunchChoice(input.in.Tool, input.in.Model, input.in.Reasoning, input.in.AvailabilityID != nil && *input.in.AvailabilityID > 0),
	}
	populateActionAccountParams(paramsMap, input.sel.targetAccountID, input.sel.provider, input.ownerAccounts)
	if input.in.Starter {
		paramsMap["starter"] = true
	}
	if input.newThreadSubject != "" {
		paramsMap["thread_subject"] = input.newThreadSubject
	}
	if briefMsgIDPtr != nil {
		paramsMap["brief_message_id"] = *briefMsgIDPtr
	}
	if input.sel.effort != "" {
		paramsMap["reasoning"] = input.sel.effort
	}
	if input.levelFallback != nil {
		paramsMap["level_fallback"] = input.levelFallback
	}
	if input.warning != "" {
		paramsMap["warning"] = input.warning
	}
	if iso := strings.TrimSpace(input.in.Isolation); iso != "" {
		paramsMap["isolation"] = iso
	}
	if input.threadID > 0 {
		paramsMap["thread_id"] = input.threadID
	}
	if input.inTeamThread {
		paramsMap[domain.ActionParamTeamThread] = true
	}
	if input.originThreadID > 0 {
		paramsMap["origin_thread_id"] = input.originThreadID
	}
	if input.in.AvailabilityID != nil && *input.in.AvailabilityID > 0 {
		paramsMap["availability_id"] = *input.in.AvailabilityID
	}
	if len(attachedDocs) > 0 {
		paramsMap["attached_docs"] = attachedDocs
	}
	if input.approvedBy > 0 {
		paramsMap["approved_by"] = input.approvedBy
	}
	if because := domain.OneLine(input.in.Because, domain.BecauseMaxRunes); because != "" && input.actor.Kind == domain.ActorSession {
		paramsMap["because"] = because
	}
	if input.taskContract != nil {
		paramsMap["task_contract"] = input.taskContract
	}
	paramsJSON, err := json.Marshal(paramsMap)
	if err != nil {
		return nil, fmt.Errorf("marshal launch parameters: %w", err)
	}
	return paramsJSON, nil
}
