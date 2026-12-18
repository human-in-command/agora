package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

// launchSelection is the evolving tool and model choice of one launch.
type launchSelection struct {
	tool            string
	model           string
	provider        string
	effort          string
	levelReason     string
	targetInstID    *int64
	targetAccountID *int64
}

// launchRefusalContext carries the notify routing of a launch refusal.
type launchRefusalContext struct {
	notifyTarget   int64
	originThreadID int64
	role           string
	machineName    string
}

func launchNotifyTarget(writable bool, threadID int64) int64 {
	if writable && threadID > 0 {
		return threadID
	}
	return 0
}

func (s *OrchestrationService) notifyLaunchRefusal(ctx context.Context, rc launchRefusalContext, sel launchSelection, ref *domain.Refusal) {
	s.notifySpawnRefusal(ctx, rc.notifyTarget, rc.originThreadID, rc.role, rc.machineName, sel.tool, sel.model, ref.Why, refusalReasonCode(ref), ref.Details)
}

// LaunchSession validates level permissions, optionally creates a new thread,
// arbitrates tool/model when omitted, persists a launch action, and notifies
// the target machine connector via EventBus.
func (s *OrchestrationService) LaunchSession(ctx context.Context, actor domain.Actor, in LaunchSessionInput) (LaunchSessionResult, error) {
	prepared, err := s.launchPrepareActor(ctx, actor, in)
	if err != nil {
		return LaunchSessionResult{}, err
	}
	earlyRC := launchRefusalContext{
		originThreadID: prepared.originThreadID,
		role:           strings.TrimSpace(in.Role),
		machineName:    prepared.machineName,
	}
	// #1007 C: while a launch chain of this requester is alive for this thread
	// and role, a new ask for the same role is a 409, not a double launch. Its
	// own confirmation flag (confirm_running) passes, as for the other 409s.
	chainRef, chainErr := s.checkLaunchChainBusy(ctx, actor, in)
	if chainErr != nil {
		return LaunchSessionResult{}, chainErr
	}
	if chainRef != nil {
		return LaunchSessionResult{}, chainRef
	}
	if err := s.launchCheckLiaison(ctx, actor, earlyRC, prepared.sel); err != nil {
		return LaunchSessionResult{}, err
	}
	targetThreadWritable, inTeamThread, err := s.launchCheckTargetThread(ctx, actor, in, earlyRC, prepared.sel)
	if err != nil {
		return LaunchSessionResult{}, err
	}
	rc := launchRefusalContext{
		notifyTarget:   launchNotifyTarget(targetThreadWritable, in.ThreadID),
		originThreadID: prepared.originThreadID,
		role:           strings.TrimSpace(in.Role),
		machineName:    prepared.machineName,
	}
	plan, err := s.planLaunch(ctx, actor, in, prepared, rc, nil)
	if err != nil {
		return LaunchSessionResult{}, err
	}
	rank, mach, snap, sel, finalized := plan.rank, plan.mach, plan.snap, plan.finalized.sel, plan.finalized
	if in.Starter {
		// Before any thread exists: a connector that does not declare the starter folder
		// is refused here, in the interface's words, not by a late system line.
		if inst := findInstallationByIDOrTool(snap.installations, sel.targetInstID, sel.tool); inst == nil || !domain.InstallationOffersStarter(inst.Capabilities) {
			return LaunchSessionResult{}, domain.StarterUnavailableRefusal(mach.Name, sel.tool)
		}
	}
	creation, err := s.launchCreateTargetThread(ctx, actor, in, actor.UserID, in.ThreadID)
	if err != nil {
		return LaunchSessionResult{}, err
	}
	now := s.clock.Now().UTC()
	input := launchCreationInputFor(actor.UserID, actor, in, mach, creation.threadID, inTeamThread, creation.docsAttached, creation.attachedDocs, sel, rank, finalized.levelFallback, finalized.warning, finalized.resolvedRepo, finalized.resolvedCWD, prepared.originThreadID, finalized.approvedBy, prepared.taskContract, creation.subject, snap.ownerAccounts, now)
	result, err := s.persistLaunchAction(ctx, input)
	if err != nil {
		return LaunchSessionResult{}, err
	}
	s.publishMachineWake(ctx, mach.ID, "action.requested", map[string]any{
		"action_id": result.action.ID,
		"type":      result.action.Type,
	})
	if result.briefMsgIDPtr != nil && creation.threadID > 0 && s.bus != nil {
		if raw, mErr := json.Marshal(map[string]any{
			"thread_id":  creation.threadID,
			"message_id": *result.briefMsgIDPtr,
			"action_id":  result.action.ID,
		}); mErr == nil {
			ch := fmt.Sprintf("thread_%d", creation.threadID)
			_ = s.bus.Publish(ctx, ch, ports.Event{
				Channel:    ch,
				Type:       "message.created",
				Payload:    raw,
				OccurredAt: now,
			})
		}
	}
	return LaunchSessionResult{
		Action:         result.action,
		ThreadID:       creation.threadID,
		BriefMessageID: result.briefMsgIDPtr,
		ChosenTool:     sel.tool,
		ChosenModel:    sel.model,
		ChosenEffort:   sel.effort,
		Rank:           rank,
		LevelFallback:  finalized.levelFallback,
		Warning:        finalized.warning,
		AttachedDocs:   result.attachedDocs,
		TaskContract:   prepared.taskContract,
	}, nil
}

type launchPrepared struct {
	taskContract   *domain.TaskContract
	originThreadID int64
	machineName    string
	rawTool        string
	normalizedTool string
	sel            launchSelection
}

// launchPlan is a launch's final selection, before any write: the machine, the
// resolved tool/model/account and the project marks, all guards passed.
type launchPlan struct {
	rank        int
	mach        domain.Machine
	machineName string
	snap        launchMachineSnapshot
	sel         launchSelection
	finalized   launchFinalized
}

// planLaunch runs the launch's selection pipeline — machine, project marks,
// arbitration, quadruplet, all the guards — from the request to the final
// selection, without writing anything. exclude lists the (account, model)
// attempts already tried by a retry chain (#1007); an empty model excludes the
// whole account, a model_gone entry only that model. Read outside a transaction,
// written inside, as the launch does.
func (s *OrchestrationService) planLaunch(ctx context.Context, actor domain.Actor, in LaunchSessionInput, prepared launchPrepared, rc launchRefusalContext, exclude []domain.TriedAttempt) (*launchPlan, error) {
	sel := prepared.sel
	rank, mach, machineName, err := s.launchResolveLevelAndMachine(ctx, actor, in, prepared, rc)
	if err != nil {
		return nil, err
	}
	rc.machineName = machineName
	snap, err := s.loadLaunchMachineSnapshot(ctx, actor.UserID, mach.ID)
	if err != nil {
		return nil, err
	}
	if len(exclude) > 0 {
		// The tried subscriptions are out of the snapshot itself, so the board,
		// the project filtering and the quadruplet all see the same reduced world.
		snap.ownerAccounts = domain.FilterAccountsForTried(snap.ownerAccounts, exclude)
		snap.installations = domain.FilterInstallationsForTried(snap.installations, exclude)
		snap.declared = domain.FilterInstallationsForTried(snap.declared, exclude)
		snap.available = domain.FilterInstallationsForTried(snap.available, exclude)
		snap.unsuspended = domain.FilterInstallationsForTried(snap.unsuspended, exclude)
	}
	projRes, err := s.launchMatchExplicitToolAndProject(ctx, actor, in, rc, mach, snap, sel, prepared)
	if err != nil {
		return nil, err
	}
	sel = projRes.sel
	rank, sel, err = s.launchArbitrateUnsetToolModel(ctx, in, rc, mach.Name, actor.UserID, projRes.project, snap, projRes.usable, rank, sel, exclude)
	if err != nil {
		return nil, err
	}
	sel, err = s.launchPickTargetInstallation(ctx, rc, actor.UserID, mach.Name, projRes.project, snap, projRes.usable, sel)
	if err != nil {
		return nil, err
	}
	if err := s.launchValidateChosenTool(ctx, rc, mach.Name, projRes.project, snap, sel); err != nil {
		return nil, err
	}
	sel, err = s.launchPickModelForChosenTool(ctx, rc, actor.UserID, projRes.project, snap, projRes.usable, rank, sel)
	if err != nil {
		return nil, err
	}
	finalized, err := s.launchFinalizeSelection(ctx, actor, in, rc, mach, snap, rank, sel, projRes.project, projRes.resolvedRepo, projRes.resolvedCWD)
	if err != nil {
		return nil, err
	}
	return &launchPlan{
		rank:        rank,
		mach:        mach,
		machineName: machineName,
		snap:        snap,
		sel:         finalized.sel,
		finalized:   finalized,
	}, nil
}

func (s *OrchestrationService) launchPrepareActor(ctx context.Context, actor domain.Actor, in LaunchSessionInput) (launchPrepared, error) {
	if !actor.IsAuthenticated() || actor.Kind == domain.ActorGateway {
		return launchPrepared{}, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"External gateways cannot launch sessions.",
			"Authenticate as an agent session or human operator.",
		)
	}
	var taskContract *domain.TaskContract
	if domain.HasJSONValue(in.OutputSchema) {
		if actor.Kind != domain.ActorSession {
			return launchPrepared{}, domain.Forbidden(
				domain.CodeTaskContractAgentOnly,
				"Ephemeral task contracts (output_schema) can only be requested by an agent session.",
				"Authenticate as an active agent session (X-Agora-Session) on POST /api/v3/sessions/spawn.",
			)
		}
		tc, ref := domain.ParseTaskContractFromOutputSchema(in.OutputSchema)
		if ref != nil {
			return launchPrepared{}, ref
		}
		taskContract = &tc
	}
	originThreadID := in.OriginThreadID
	if originThreadID <= 0 && actor.Kind == domain.ActorSession && actor.SessionID > 0 && s.messaging != nil && s.messaging.repo != nil {
		if threads, _, listErr := s.messaging.repo.ListThreads(ctx, domain.ThreadFilter{
			OwnerUserID:          actor.UserID,
			AgentID:              actor.AgentID,
			ParticipantSessionID: actor.SessionID,
			ParticipantOnly:      true,
			State:                domain.ThreadStateOpen,
			Limit:                2,
		}); listErr == nil && len(threads) == 1 {
			originThreadID = threads[0].ID
		}
	}
	// A team thread is never where a launch made elsewhere comes from: the session would
	// join it, and its failures would be said there.
	if originThreadID > 0 {
		team, err := s.isTeamThread(ctx, originThreadID)
		if err != nil {
			return launchPrepared{}, err
		}
		if team {
			originThreadID = 0
		}
	}
	machineName := strings.TrimSpace(in.Machine)
	if machineName == "" {
		machineName = actor.MachineName
	}
	// Before anything is read about the target machine, or posted anywhere.
	if ref := domain.CheckLaunchScope(actor, machineName); ref != nil {
		return launchPrepared{}, ref
	}
	rawTool := strings.TrimSpace(in.Tool)
	if strings.EqualFold(rawTool, "auto") {
		rawTool = ""
	}
	normalizedTool := domain.NormalizeToolAlias(rawTool)
	sel := launchSelection{tool: normalizedTool, model: strings.TrimSpace(in.Model)}
	return launchPrepared{
		taskContract:   taskContract,
		originThreadID: originThreadID,
		machineName:    machineName,
		rawTool:        rawTool,
		normalizedTool: normalizedTool,
		sel:            sel,
	}, nil
}

// checkLaunchChainBusy returns the 409 when a chain started by this requester is
// still alive for the same thread and role (#1007 C), nil when there is none or
// when the request carries its own confirmation flag (ConfirmRunning). A read
// error goes up: it is not a reason to launch twice.
func (s *OrchestrationService) checkLaunchChainBusy(ctx context.Context, actor domain.Actor, in LaunchSessionInput) (*domain.Refusal, error) {
	if in.ConfirmRunning || in.ThreadID <= 0 {
		return nil, nil
	}
	var reqAgentID, reqSessionID *int64
	if actor.AgentID > 0 {
		v := actor.AgentID
		reqAgentID = &v
	}
	if actor.SessionID > 0 {
		v := actor.SessionID
		reqSessionID = &v
	}
	act, alive, err := s.repo.FindAliveChainLaunch(ctx, requesterKindOf(actor), reqAgentID, reqSessionID, in.ThreadID, strings.TrimSpace(in.Role), s.clock.Now().UTC())
	if err != nil {
		return nil, err
	}
	if !alive {
		return nil, nil
	}
	return domain.ChainBusyRefusal(act, in.Role), nil
}

func (s *OrchestrationService) launchCheckLiaison(ctx context.Context, actor domain.Actor, rc launchRefusalContext, sel launchSelection) error {
	// Liaison sessions holding a team availability cannot spawn new sessions.
	if actor.Kind != domain.ActorSession || actor.SessionID <= 0 {
		return nil
	}
	isLiaison, err := s.repo.IsLiaisonSession(ctx, actor.SessionID)
	if err != nil {
		return err
	}
	if !isLiaison {
		return nil
	}
	ref := domain.Forbidden(
		domain.CodeLiaisonCannotLaunch,
		"Liaison sessions cannot launch new sessions.",
		"Work within your team threads or ask the owner to launch a session.",
	)
	s.notifyLaunchRefusal(ctx, rc, sel, ref)
	return ref
}

func (s *OrchestrationService) launchCheckTargetThread(ctx context.Context, actor domain.Actor, in LaunchSessionInput, rc launchRefusalContext, sel launchSelection) (bool, bool, error) {
	// Enforce thread scope, archive state, and participant membership before
	// mutating any state or creating a new thread.
	if in.ThreadID > 0 && s.messaging != nil {
		th, err := s.messaging.repo.GetThread(ctx, in.ThreadID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				ref := domain.NotFound(
					apiv3.CodeNotFound,
					fmt.Sprintf("Thread %d was not found.", in.ThreadID),
					"Verify the thread identifier.",
				)
				s.notifyLaunchRefusal(ctx, rc, sel, ref)
				return false, false, ref
			}
			return false, false, err
		}
		if th.State == domain.ThreadStateArchived {
			ref := domain.Conflict(
				apiv3.CodeThreadArchived,
				"Cannot launch a session into an archived thread (read-only).",
				"Choose an open personal thread or create a new thread.",
			)
			s.notifyLaunchRefusal(ctx, rc, sel, ref)
			return false, false, ref
		}
		inTeamThread, err := s.launchCheckTeamThreadScope(ctx, actor, th, rc, sel)
		if err != nil {
			return false, false, err
		}
		if err := s.launchCheckThreadParticipant(ctx, actor, in, rc, sel); err != nil {
			return false, false, err
		}
		return !inTeamThread, inTeamThread, nil
	} else if in.ThreadID > 0 {
		return true, false, nil
	} else if in.ThreadID == 0 && in.NewThread != nil && in.NewThread.TeamID != nil && *in.NewThread.TeamID > 0 {
		ref := domain.Conflict(
			domain.CodeTeamThreadLaunch,
			"A session launch cannot create a team thread.",
			"Launch into a personal thread instead.",
		)
		s.notifyLaunchRefusal(ctx, rc, sel, ref)
		return false, false, ref
	}
	return false, false, nil
}

func (s *OrchestrationService) launchCheckTeamThreadScope(ctx context.Context, actor domain.Actor, th domain.Thread, rc launchRefusalContext, sel launchSelection) (bool, error) {
	if th.Scope != domain.ThreadScopeTeam && (th.TeamID == nil || *th.TeamID <= 0) {
		return false, nil
	}
	isMember := false
	var err error
	if th.TeamID != nil {
		if isMember, err = s.messaging.repo.IsTeamMember(ctx, *th.TeamID, actor.UserID); err != nil {
			return false, err
		}
	}
	if ref := domain.CheckTeamThreadLaunch(actor, th, isMember); ref != nil {
		s.notifyLaunchRefusal(ctx, rc, sel, ref)
		return false, ref
	}
	return true, nil
}

func (s *OrchestrationService) launchCheckThreadParticipant(ctx context.Context, actor domain.Actor, in LaunchSessionInput, rc launchRefusalContext, sel launchSelection) error {
	if actor.Kind != domain.ActorSession || actor.AgentID <= 0 {
		return nil
	}
	sid := actor.SessionID
	_, hasSess, err := s.messaging.repo.FindParticipant(ctx, in.ThreadID, actor.AgentID, &sid)
	if err != nil {
		return err
	}
	hasAgent := false
	if !hasSess {
		_, hasAgent, err = s.messaging.repo.FindParticipant(ctx, in.ThreadID, actor.AgentID, nil)
		if err != nil {
			return err
		}
	}
	if !hasSess && !hasAgent {
		ref := domain.Forbidden(
			apiv3.CodeNotParticipant,
			fmt.Sprintf("Only participants of thread %d can launch a session there.", in.ThreadID),
			"Ask a thread participant to launch the session.",
		)
		s.notifyLaunchRefusal(ctx, rc, sel, ref)
		return ref
	}
	return nil
}

func (s *OrchestrationService) launchResolveLevelAndMachine(ctx context.Context, actor domain.Actor, in LaunchSessionInput, prepared launchPrepared, rc launchRefusalContext) (int, domain.Machine, string, error) {
	machineName := prepared.machineName
	rank, ref := domain.ParseLevel(in.Level)
	if ref != nil {
		s.notifyLaunchRefusal(ctx, rc, prepared.sel, ref)
		return 0, domain.Machine{}, machineName, ref
	}
	if ref := domain.CheckLevelWithoutExplicitChoice(in.Level, prepared.rawTool, prepared.sel.model); ref != nil {
		s.notifyLaunchRefusal(ctx, rc, prepared.sel, ref)
		return 0, domain.Machine{}, machineName, ref
	}
	if ref := domain.CheckModelRequiresTool(prepared.rawTool, prepared.sel.model); ref != nil {
		s.notifyLaunchRefusal(ctx, rc, prepared.sel, ref)
		return 0, domain.Machine{}, machineName, ref
	}
	// An agent's pre-flight: a plain 409 before anything is created or posted.
	if ref := domain.CheckSpawnChoice(actor, in.AvailabilityID != nil && *in.AvailabilityID > 0,
		in.Level, prepared.rawTool, prepared.sel.model, in.Reasoning, in.Because, in.ApprovedBy); ref != nil {
		return 0, domain.Machine{}, machineName, ref
	}
	// An explicit max level is refused before any arbitration; the model
	// that will really run is judged once resolved, below.
	if _, permErr := s.checkMaxLevelApproval(ctx, actor, in.ApprovedBy, "", rank); permErr != nil {
		var permRef *domain.Refusal
		if errors.As(permErr, &permRef) {
			s.notifyLaunchRefusal(ctx, rc, prepared.sel, permRef)
			return 0, domain.Machine{}, machineName, permRef
		}
		return 0, domain.Machine{}, machineName, permErr
	}
	if machineName == "" {
		ref := domain.InvalidInput(
			apiv3.CodeMachineRequired,
			"Target machine is required to launch a session.",
			"Specify 'machine' in the launch payload.",
			apiv3.FieldProblem{Name: "machine", Problem: "required"},
		)
		s.notifyLaunchRefusal(ctx, rc, prepared.sel, ref)
		return 0, domain.Machine{}, machineName, ref
	}
	ownerUserID := actor.UserID
	mach, err := s.machines.GetMachineByOwnerAndName(ctx, ownerUserID, machineName)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			ref := domain.NotFound(
				apiv3.CodeNoMachine,
				fmt.Sprintf("Machine %q was not found.", machineName),
				"Verify the machine name and enrollment status.",
			)
			s.notifyLaunchRefusal(ctx, rc, prepared.sel, ref)
			return 0, domain.Machine{}, machineName, ref
		}
		return 0, domain.Machine{}, machineName, fmt.Errorf("lookup target machine %q: %w", machineName, err)
	}
	machineName = mach.Name
	rc.machineName = machineName
	if mach.RetiredAt != nil {
		ref := domain.Conflict(
			apiv3.CodeMachineRetired,
			fmt.Sprintf("Machine %q is retired and cannot launch sessions.", mach.Name),
			"Choose an active machine.",
		)
		s.notifyLaunchRefusal(ctx, rc, prepared.sel, ref)
		return 0, domain.Machine{}, machineName, ref
	}
	return rank, mach, machineName, nil
}

type launchMachineSnapshot struct {
	installations  []domain.Installation
	choices        []domain.InventoryChoice
	declared       []domain.Installation
	available      []domain.Installation
	availableTools []string
	ownerAccounts  []domain.ToolAccount
	unsuspended    []domain.Installation
}

func (s *OrchestrationService) loadLaunchMachineSnapshot(ctx context.Context, ownerUserID, machineID int64) (launchMachineSnapshot, error) {
	installations, err := s.repo.ListInstallationsByMachine(ctx, machineID)
	if err != nil {
		return launchMachineSnapshot{}, fmt.Errorf("list installations for machine %d: %w", machineID, err)
	}
	// A failed guard read refuses.
	choices, err := s.repo.ListInventoryChoicesByMachine(ctx, machineID)
	if err != nil {
		return launchMachineSnapshot{}, fmt.Errorf("list inventory choices for machine %d: %w", machineID, err)
	}
	declaredInstallations, availableInstallations, availableTools := filterAvailableInstallations(installations, choices)
	ownerAccounts, err := s.repo.ListToolAccountsByOwner(ctx, ownerUserID)
	if err != nil {
		return launchMachineSnapshot{}, fmt.Errorf("list tool accounts for owner %d: %w", ownerUserID, err)
	}
	// Automatic picks never see an installation of a suspended account; an explicit
	// tool or model aimed at one is refused below with a 409.
	unsuspendedInstallations := domain.WithoutSuspendedInstallations(availableInstallations, ownerAccounts)
	return launchMachineSnapshot{
		installations:  installations,
		choices:        choices,
		declared:       declaredInstallations,
		available:      availableInstallations,
		availableTools: availableTools,
		ownerAccounts:  ownerAccounts,
		unsuspended:    unsuspendedInstallations,
	}, nil
}

func launchActionRequesters(input launchCreationInput) (*int64, *int64, *int64, string) {
	var originThread *int64
	if input.threadID > 0 {
		tid := input.threadID
		originThread = &tid
	} else if input.originThreadID > 0 {
		oid := input.originThreadID
		originThread = &oid
	}
	var reqAgentID, reqSessionID *int64
	if input.actor.AgentID > 0 {
		aid := input.actor.AgentID
		reqAgentID = &aid
	}
	if input.actor.SessionID > 0 {
		sid := input.actor.SessionID
		reqSessionID = &sid
	}
	handle := input.actor.Handle()
	if handle == "" {
		handle = input.mach.Name
	}
	return originThread, reqAgentID, reqSessionID, handle
}
