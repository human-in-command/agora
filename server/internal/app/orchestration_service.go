package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

// OrchestrationService implements use cases for session launches, connector
// event-driven action delivery, handoffs, installations, quotas, credit
// failover reporting, and model selection arbitration.
type OrchestrationService struct {
	tx         ports.TxManager
	repo       ports.OrchestrationRepository
	machines   ports.MachineRepository
	sessions   ports.SessionRepository
	messaging  *MessagingService
	bus        ports.EventBus
	ephemeral  ports.EphemeralStore
	clock      ports.Clock
	quotaSlots *quotaReadSlots

	autoMu           sync.Mutex
	autoRefusalUntil map[int64]time.Time
	autoGlobalLast   time.Time
}

// SetEphemeralStore attaches an optional EphemeralStore for live session presence updates.
func (s *OrchestrationService) SetEphemeralStore(ephemeral ports.EphemeralStore) {
	s.ephemeral = ephemeral
}

// GetSessionPresences returns live ephemeral presence snapshots for the given session IDs.
func (s *OrchestrationService) GetSessionPresences(ctx context.Context, sessionIDs []int64) map[int64]ports.SessionPresence {
	if s.ephemeral == nil || len(sessionIDs) == 0 {
		return nil
	}
	pm, err := s.ephemeral.GetPresences(ctx, sessionIDs)
	if err != nil {
		return nil
	}
	return pm
}

// NewOrchestrationService wires an OrchestrationService with its required ports.
func NewOrchestrationService(
	tx ports.TxManager,
	repo ports.OrchestrationRepository,
	machines ports.MachineRepository,
	sessions ports.SessionRepository,
	messaging *MessagingService,
	bus ports.EventBus,
	clk ports.Clock,
) *OrchestrationService {
	if clk == nil {
		clk = ports.RealClock{}
	}
	return &OrchestrationService{
		tx:         tx,
		repo:       repo,
		machines:   machines,
		sessions:   sessions,
		messaging:  messaging,
		bus:        bus,
		clock:      clk,
		quotaSlots: newQuotaReadSlots(),
	}
}

// NewThreadSpec carries optional new-thread fields for POST /api/v3/sessions/launch.
type NewThreadSpec struct {
	Subject      string
	Goal         string
	Participants []string
	Access       string
	TeamID       *int64
}

// LaunchSessionInput holds parameters for launching a new agent session.
type LaunchSessionInput struct {
	ThreadID  int64
	NewThread *NewThreadSpec
	Machine   string
	Tool      string
	Model     string
	Level     string
	Role      string
	Brief     string
	Repo      string
	CWD       string
	Reasoning      string
	Isolation      string
	Confirm        bool
	AvailabilityID *int64
}

// LaunchSessionResult holds the created launch action and optional newly opened thread.
type LaunchSessionResult struct {
	Action         domain.Action
	ThreadID       int64
	BriefMessageID *int64
	ChosenTool     string
	ChosenModel    string
	Rank           int
}

// ActionResultInput holds a connector's execution result for an action.
type ActionResultInput struct {
	State  string
	Result map[string]any
	Detail string
	Error  string
}

// ConnectorWaitResult holds the payload returned by POST /api/v3/connector/wait.
type ConnectorWaitResult struct {
	Actions    []domain.Action
	Woken      bool
	ServerTime time.Time
}

// RequestHandoffInput holds parameters for initiating a session handoff.
type RequestHandoffInput struct {
	Reason           string
	DelayMinutes     int
	Tool             string
	Model            string
	Reasoning        string
	Confirm          bool
	HandoffNote      string
	TriggerKind      string
	TriggerContext   *int
	TriggerThreshold *int
}

// InstallationItemInput describes a single installed tool reported by a connector.
type InstallationItemInput struct {
	Tool             string
	Version          string
	Provider         string
	AccountKey       string
	AccountLabel     string
	AccountType      string
	Capabilities     map[string]any
	TestedMinVersion string
	TestedMaxVersion string
	CompatStatus     string
}

// QuotaItemInput describes a single quota window reading reported by a connector.
type QuotaItemInput struct {
	Provider    string
	AccountKey  string
	AccountLabel string
	Scope       string
	WindowName  string
	Utilization *float64
	ResetsAt    *time.Time
	MeasuredAt  *time.Time
	Source      string
	Reliability string
}

// OutOfCreditInput holds a connector's out-of-credit / live 429 report.
type OutOfCreditInput struct {
	Provider  string
	Tool      string
	Scope     string
	Window    string
	SessionID *int64
	ResetsAt  *time.Time
	Detail    string
}

// OutOfCreditResult summarizes the server's handling of an out-of-credit report.
type OutOfCreditResult struct {
	Recorded          bool
	Provider          string
	Scope             string
	Window            string
	SessionID         *int64
	AutoSwitchEnabled bool
	FailoverEligible  bool
}

// ModelSelectionLevelView summarizes the arbiter's choice for one level.
type ModelSelectionLevelView struct {
	Rank     int
	Role     string
	Choice   *domain.ArbitrationChoice
	Fallback *domain.ArbitrationChoice
}

// ToolAccountView pairs a tool account with its quotas, installations, and pressure.
type ToolAccountView struct {
	Account       domain.ToolAccount
	Quotas        []domain.QuotaWindow
	Installations []domain.Installation
	Pressure      float64
	Saturated     bool
	State         domain.AccountCreditState
}

// ModelSelectionView is the response model for GET /api/v3/ui/model-selection.
type ModelSelectionView struct {
	AutoSwitchOnQuota bool
	Accounts          []ToolAccountView
	Levels            []ModelSelectionLevelView
	EvaluatedAt       time.Time
}

func actionChannel(machineID int64) string {
	return fmt.Sprintf("actions_machine_%d", machineID)
}

func connectorChannel(machineID int64) string {
	return fmt.Sprintf("connector_machine_%d", machineID)
}

func requesterKindOf(actor domain.Actor) string {
	switch actor.Kind {
	case domain.ActorOperator:
		return "human"
	case domain.ActorSession:
		return "agent"
	default:
		return "operator"
	}
}

func (s *OrchestrationService) publishMachineWake(ctx context.Context, machineID int64, eventType string, payload map[string]any) {
	if s.bus == nil || machineID <= 0 {
		return
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	ev := ports.Event{
		Type:       eventType,
		Payload:    raw,
		OccurredAt: s.clock.Now().UTC(),
	}
	_ = s.bus.Publish(ctx, actionChannel(machineID), ev)
	_ = s.bus.Publish(ctx, connectorChannel(machineID), ev)
}

// LaunchSession validates level permissions, optionally creates a new thread,
// arbitrates tool/model when omitted, persists a launch action, and notifies
// the target machine connector via EventBus.
func (s *OrchestrationService) LaunchSession(ctx context.Context, actor domain.Actor, in LaunchSessionInput) (LaunchSessionResult, error) {
	if !actor.IsAuthenticated() || actor.Kind == domain.ActorGateway {
		return LaunchSessionResult{}, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"External gateways cannot launch sessions.",
			"Authenticate as an agent session, machine, or human operator.",
		)
	}

	rank, ref := domain.ParseLevel(in.Level)
	if ref != nil {
		return LaunchSessionResult{}, ref
	}
	if permRef := domain.CheckLevelPermission(actor, rank); permRef != nil {
		return LaunchSessionResult{}, permRef
	}
	rawTool := strings.TrimSpace(in.Tool)
	normalizedTool := domain.NormalizeToolAlias(rawTool)
	if strings.TrimSpace(in.Model) != "" {
		if modelRank := domain.ModelRank(normalizedTool, in.Model); modelRank > 0 {
			if permRef := domain.CheckLevelPermission(actor, modelRank); permRef != nil {
				return LaunchSessionResult{}, permRef
			}
		}
	}

	machineName := strings.TrimSpace(in.Machine)
	if machineName == "" {
		machineName = actor.MachineName
	}
	if machineName == "" {
		return LaunchSessionResult{}, domain.InvalidInput(
			apiv3.CodeMachineRequired,
			"Target machine is required to launch a session.",
			"Specify 'machine' in the launch payload.",
			apiv3.FieldProblem{Name: "machine", Problem: "required"},
		)
	}

	ownerUserID := actor.UserID
	mach, err := s.machines.GetMachineByOwnerAndName(ctx, ownerUserID, machineName)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return LaunchSessionResult{}, domain.NotFound(
				apiv3.CodeNoMachine,
				fmt.Sprintf("Machine %q was not found.", machineName),
				"Verify the machine name and enrollment status.",
			)
		}
		return LaunchSessionResult{}, fmt.Errorf("lookup target machine %q: %w", machineName, err)
	}
	if mach.RetiredAt != nil {
		return LaunchSessionResult{}, domain.Conflict(
			apiv3.CodeMachineRetired,
			fmt.Sprintf("Machine %q is retired and cannot launch sessions.", mach.Name),
			"Choose an active machine.",
		)
	}

	installations, err := s.repo.ListInstallationsByMachine(ctx, mach.ID)
	if err != nil {
		return LaunchSessionResult{}, fmt.Errorf("list installations for machine %d: %w", mach.ID, err)
	}
	choices, _ := s.repo.ListInventoryChoicesByMachine(ctx, mach.ID)
	declaredInstallations, availableInstallations, availableTools := filterAvailableInstallations(installations, choices)

	chosenTool := normalizedTool
	chosenModel := strings.TrimSpace(in.Model)
	var targetInstID *int64
	var targetAccountID *int64

	if rawTool != "" && len(declaredInstallations) > 0 {
		matched := matchInstalledTool(rawTool, normalizedTool, availableInstallations)
		if matched == nil {
			why := fmt.Sprintf("Tool %q is not served by machine %q (no available tools).", chosenTool, mach.Name)
			whatToDo := fmt.Sprintf("Verify tool installations and exclusions on machine %q.", mach.Name)
			if len(availableTools) > 0 {
				availList := strings.Join(availableTools, ", ")
				why = fmt.Sprintf("Tool %q is not served by machine %q (available: %s).", chosenTool, mach.Name, availList)
				whatToDo = fmt.Sprintf("Choose one of the available tools on %s: %s.", mach.Name, availList)
			}
			return LaunchSessionResult{}, domain.InvalidInput(
				apiv3.CodeInvalidField,
				why,
				whatToDo,
				apiv3.FieldProblem{Name: "tool", Problem: "not served by target machine"},
			)
		}
		chosenTool = matched.Tool
		id := matched.ID
		targetInstID = &id
		targetAccountID = matched.ToolAccountID
	}

	threadID := in.ThreadID
	if threadID == 0 && in.NewThread != nil {
		subject := strings.TrimSpace(in.NewThread.Subject)
		if subject == "" {
			subject = "Session launch"
		}
		if len(in.NewThread.Participants) > 0 && s.messaging != nil {
			created, err := s.messaging.CreateThread(ctx, actor, CreateThreadInput{
				Subject:      subject,
				Goal:         in.NewThread.Goal,
				Participants: in.NewThread.Participants,
				Access:       in.NewThread.Access,
				TeamID:       in.NewThread.TeamID,
			})
			if err != nil {
				return LaunchSessionResult{}, fmt.Errorf("create thread for session launch: %w", err)
			}
			threadID = created.ID
		} else {
			sub, subRef := domain.ValidateThreadSubject(subject)
			if subRef != nil {
				return LaunchSessionResult{}, subRef
			}
			goal, goalRef := domain.ValidateThreadGoal(in.NewThread.Goal)
			if goalRef != nil {
				return LaunchSessionResult{}, goalRef
			}
			access, accRef := domain.ValidateThreadAccess(in.NewThread.Access)
			if accRef != nil {
				return LaunchSessionResult{}, accRef
			}
			var tid int64
			if err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
				var txErr error
				tid, txErr = s.repo.CreateLaunchThread(txCtx, ownerUserID, actor, sub, goal, access, s.clock.Now().UTC())
				return txErr
			}); err != nil {
				return LaunchSessionResult{}, fmt.Errorf("create launch thread: %w", err)
			}
			threadID = tid
		}
	}

	if rank == 0 && chosenTool == "" && chosenModel == "" {
		rank = domain.AgentRank
	}

	if chosenTool == "" && rank > 0 {
		arbInsts := availableInstallations
		if len(arbInsts) == 0 {
			arbInsts = installations
		}
		choice, err := s.arbitrateForRank(ctx, ownerUserID, rank, arbInsts)
		if err != nil {
			return LaunchSessionResult{}, err
		}
		if choice != nil {
			chosenTool = choice.Model.Tool
			if chosenModel == "" {
				chosenModel = choice.Model.ID
			}
		}
	}

	if targetInstID == nil {
		for _, inst := range availableInstallations {
			if chosenTool != "" && strings.EqualFold(inst.Tool, chosenTool) {
				id := inst.ID
				targetInstID = &id
				targetAccountID = inst.ToolAccountID
				break
			}
		}
	}
	if targetInstID == nil {
		for _, inst := range installations {
			if chosenTool != "" && strings.EqualFold(inst.Tool, chosenTool) {
				id := inst.ID
				targetInstID = &id
				targetAccountID = inst.ToolAccountID
				break
			}
		}
	}
	if targetInstID == nil && len(availableInstallations) > 0 {
		id := availableInstallations[0].ID
		targetInstID = &id
		targetAccountID = availableInstallations[0].ToolAccountID
		if chosenTool == "" {
			chosenTool = availableInstallations[0].Tool
		}
	}
	if targetInstID == nil && len(installations) > 0 {
		id := installations[0].ID
		targetInstID = &id
		if chosenTool == "" {
			chosenTool = installations[0].Tool
		}
	}

	resolvedRepo := strings.TrimSpace(in.Repo)
	resolvedCWD := strings.TrimSpace(in.CWD)
	if resolvedCWD == "" && resolvedRepo != "" {
		resolvedRepo, resolvedCWD = resolveLaunchRepository(resolvedRepo, installations, targetInstID, choices)
	}

	now := s.clock.Now().UTC()
	var (
		createdAction domain.Action
		briefMsgIDPtr *int64
	)
	briefText := strings.TrimSpace(in.Brief)

	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		// Ensure the action satisfies the schema's target non-null CHECK constraint.
		if targetInstID == nil && targetAccountID == nil {
			toolName := chosenTool
			if toolName == "" {
				toolName = "gemini"
			}
			inst, err := s.repo.UpsertInstallation(txCtx, domain.Installation{
				MachineID:    mach.ID,
				MachineName:  mach.Name,
				Tool:         toolName,
				Capabilities: []byte(`{"synthetic":true}`),
				CompatStatus: domain.CompatStatusUnknown,
				MeasuredAt:   &now,
			})
			if err != nil {
				return err
			}
			id := inst.ID
			targetInstID = &id
			if chosenTool == "" {
				chosenTool = inst.Tool
			}
		}

		if briefText != "" && threadID > 0 {
			summary := formatLaunchBriefSummary(strings.TrimSpace(in.Role), chosenTool, mach.Name)
			mid, err := s.repo.PostLaunchBriefMessage(txCtx, threadID, ownerUserID, actor, briefText, summary, now)
			if err != nil && !errors.Is(err, domain.ErrNotFound) {
				return err
			}
			if mid > 0 {
				briefMsgIDPtr = &mid
			}
		}

		spawnRole := strings.TrimSpace(in.Role)
		spawnName := spawnRole
		if spawnName == "" {
			label := resolvedRepo
			if label == "" && resolvedCWD != "" {
				label = path.Base(normalizeSlashPath(resolvedCWD))
			}
			if label != "" {
				spawnName = label + "-" + chosenTool
			} else {
				spawnName = chosenTool
			}
		}
		paramsMap := map[string]any{
			"machine_id":  mach.ID,
			"machine":     mach.Name,
			"tool":        chosenTool,
			"model":       chosenModel,
			"level":       strings.TrimSpace(in.Level),
			"rank":        rank,
			"role":        spawnRole,
			"name":        spawnName,
			"brief":       briefText,
			"instruction": briefText,
			"repo":        resolvedRepo,
			"repository":  resolvedRepo,
			"cwd":         resolvedCWD,
			"folder":      resolvedCWD,
		}
		if briefMsgIDPtr != nil {
			paramsMap["brief_message_id"] = *briefMsgIDPtr
		}
		if r := strings.TrimSpace(in.Reasoning); r != "" {
			paramsMap["reasoning"] = r
		}
		if iso := strings.TrimSpace(in.Isolation); iso != "" {
			paramsMap["isolation"] = iso
		}
		if threadID > 0 {
			paramsMap["thread_id"] = threadID
		}
		if in.AvailabilityID != nil && *in.AvailabilityID > 0 {
			paramsMap["availability_id"] = *in.AvailabilityID
		}
		paramsJSON, err := json.Marshal(paramsMap)
		if err != nil {
			return fmt.Errorf("marshal launch parameters: %w", err)
		}

		var originThread *int64
		if threadID > 0 {
			tid := threadID
			originThread = &tid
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
			handle = mach.Name
		}

		createdAction, err = s.repo.CreateAction(txCtx, domain.Action{
			Type:                 domain.ActionTypeSessionSpawn,
			TargetInstallationID: targetInstID,
			TargetToolAccountID:  targetAccountID,
			RequesterKind:        requesterKindOf(actor),
			RequesterAgentID:     reqAgentID,
			RequesterSessionID:   reqSessionID,
			RequesterHandle:      handle,
			OriginThreadID:       originThread,
			Depth:                1,
			State:                domain.ActionStateRequested,
			Parameters:           paramsJSON,
			RequestedAt:          now,
		})
		return err
	})
	if err != nil {
		return LaunchSessionResult{}, err
	}

	s.publishMachineWake(ctx, mach.ID, "action.requested", map[string]any{
		"action_id": createdAction.ID,
		"type":      createdAction.Type,
	})
	if briefMsgIDPtr != nil && threadID > 0 && s.bus != nil {
		if raw, mErr := json.Marshal(map[string]any{
			"thread_id":  threadID,
			"message_id": *briefMsgIDPtr,
			"action_id":  createdAction.ID,
		}); mErr == nil {
			ch := fmt.Sprintf("thread_%d", threadID)
			_ = s.bus.Publish(ctx, ch, ports.Event{
				Channel:    ch,
				Type:       "message.created",
				Payload:    raw,
				OccurredAt: now,
			})
		}
	}

	return LaunchSessionResult{
		Action:         createdAction,
		ThreadID:       threadID,
		BriefMessageID: briefMsgIDPtr,
		ChosenTool:     chosenTool,
		ChosenModel:    chosenModel,
		Rank:           rank,
	}, nil
}

// WaitConnectorActions implements event-driven long-polling for GET /api/v3/connector/actions.
func (s *OrchestrationService) WaitConnectorActions(ctx context.Context, actor domain.Actor, wait time.Duration) ([]domain.Action, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return nil, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may poll connector actions.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	if wait < 0 {
		wait = 0
	}
	if wait > 55*time.Second {
		wait = 55 * time.Second
	}

	actions, err := s.repo.ClaimPendingActionsForMachine(ctx, actor.MachineID, 20)
	if err != nil {
		return nil, err
	}
	if len(actions) > 0 || wait == 0 || s.bus == nil {
		return actions, nil
	}

	sub, err := s.bus.Subscribe(ctx, actionChannel(actor.MachineID))
	if err != nil {
		return nil, fmt.Errorf("subscribe to machine action channel: %w", err)
	}
	defer func() { _ = sub.Close() }()

	// Re-check after subscribing to close the race window between initial claim and subscribe.
	actions, err = s.repo.ClaimPendingActionsForMachine(ctx, actor.MachineID, 20)
	if err != nil || len(actions) > 0 {
		return actions, err
	}

	timer := time.NewTimer(wait)
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			return []domain.Action{}, nil
		case <-timer.C:
			return []domain.Action{}, nil
		case _, ok := <-sub.Events():
			if !ok {
				return []domain.Action{}, nil
			}
			actions, err = s.repo.ClaimPendingActionsForMachine(ctx, actor.MachineID, 20)
			if err != nil {
				return nil, err
			}
			if len(actions) > 0 {
				return actions, nil
			}
		}
	}
}

// WaitConnectorEvents implements event-driven long-polling for POST /api/v3/connector/wait.
func (s *OrchestrationService) WaitConnectorEvents(ctx context.Context, actor domain.Actor, wait time.Duration) (ConnectorWaitResult, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return ConnectorWaitResult{}, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may call /api/v3/connector/wait.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	if wait < 0 {
		wait = 0
	}
	if wait > 55*time.Second {
		wait = 55 * time.Second
	}

	actions, err := s.repo.ClaimPendingActionsForMachine(ctx, actor.MachineID, 20)
	if err != nil {
		return ConnectorWaitResult{}, err
	}
	if len(actions) > 0 || wait == 0 || s.bus == nil {
		return ConnectorWaitResult{
			Actions:    actions,
			Woken:      len(actions) > 0,
			ServerTime: s.clock.Now().UTC(),
		}, nil
	}

	sub, err := s.bus.Subscribe(ctx, actionChannel(actor.MachineID), connectorChannel(actor.MachineID))
	if err != nil {
		return ConnectorWaitResult{}, fmt.Errorf("subscribe to connector wait channels: %w", err)
	}
	defer func() { _ = sub.Close() }()

	actions, err = s.repo.ClaimPendingActionsForMachine(ctx, actor.MachineID, 20)
	if err != nil {
		return ConnectorWaitResult{}, err
	}
	if len(actions) > 0 {
		return ConnectorWaitResult{
			Actions:    actions,
			Woken:      true,
			ServerTime: s.clock.Now().UTC(),
		}, nil
	}

	timer := time.NewTimer(wait)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return ConnectorWaitResult{Actions: []domain.Action{}, ServerTime: s.clock.Now().UTC()}, nil
	case <-timer.C:
		return ConnectorWaitResult{Actions: []domain.Action{}, ServerTime: s.clock.Now().UTC()}, nil
	case _, ok := <-sub.Events():
		if !ok {
			return ConnectorWaitResult{Actions: []domain.Action{}, ServerTime: s.clock.Now().UTC()}, nil
		}
		actions, err = s.repo.ClaimPendingActionsForMachine(ctx, actor.MachineID, 20)
		if err != nil {
			return ConnectorWaitResult{}, err
		}
		return ConnectorWaitResult{
			Actions:    actions,
			Woken:      true,
			ServerTime: s.clock.Now().UTC(),
		}, nil
	}
}

// ReportActionResult records the outcome of a connector action.
func (s *OrchestrationService) ReportActionResult(ctx context.Context, actor domain.Actor, actionID int64, in ActionResultInput) (domain.Action, error) {
	if actor.Kind != domain.ActorMachine && !actor.CanAdmin() {
		return domain.Action{}, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only machine connectors or operators can report action results.",
			"Authenticate with a machine token.",
		)
	}
	state := strings.ToLower(strings.TrimSpace(in.State))
	if state == "unsupported" {
		state = domain.ActionStateRejected
	}
	switch state {
	case domain.ActionStateDone, domain.ActionStateFailed, domain.ActionStateRejected, domain.ActionStateCancelled:
	default:
		return domain.Action{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Action result state must be one of done, failed, rejected, or cancelled.",
			"Set 'state' to done, failed, rejected, or cancelled.",
			apiv3.FieldProblem{Name: "state", Problem: "invalid terminal state"},
		)
	}

	existing, err := s.repo.GetActionByID(ctx, actionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Action{}, domain.NotFound(
				domain.CodeActionNotFound,
				fmt.Sprintf("Action %d was not found.", actionID),
				"Verify the action identifier.",
			)
		}
		return domain.Action{}, err
	}
	if actor.Kind == domain.ActorMachine && !actor.CanAdmin() {
		machID, _, ownErr := s.repo.GetActionOwnership(ctx, actionID)
		if ownErr != nil {
			return domain.Action{}, ownErr
		}
		if machID != actor.MachineID {
			return domain.Action{}, domain.Forbidden(
				apiv3.CodeForeignSession,
				"You cannot report a result for an action targeting another machine.",
				"Authenticate with the target machine token.",
			)
		}
	}

	payload := make(map[string]any, len(in.Result)+2)
	for k, v := range in.Result {
		payload[k] = v
	}
	if detail := strings.TrimSpace(in.Detail); detail != "" {
		payload["detail"] = detail
	}
	if errText := strings.TrimSpace(in.Error); errText != "" {
		payload["error"] = errText
	}
	rawResult, err := json.Marshal(payload)
	if err != nil {
		return domain.Action{}, fmt.Errorf("marshal action result: %w", err)
	}

	now := s.clock.Now().UTC()
	var (
		updated      domain.Action
		failureMsgID int64
	)
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var txErr error
		updated, txErr = s.repo.CompleteAction(txCtx, existing.ID, state, rawResult, now)
		if errors.Is(txErr, domain.ErrConflict) {
			return domain.Conflict(
				domain.CodeActionAlreadyFinished,
				fmt.Sprintf("Action %d is already in terminal state %q.", existing.ID, existing.State),
				"Reload the action state; terminal actions cannot be completed twice.",
			)
		}
		if txErr != nil {
			return txErr
		}
		// Echo spawn failures/rejections into the origin thread on the first
		// transition into a terminal failure state so callers are not left waiting.
		if isSpawnActionType(updated.Type) &&
			(updated.State == domain.ActionStateFailed || updated.State == domain.ActionStateRejected) &&
			updated.OriginThreadID != nil && *updated.OriginThreadID > 0 {
			reason := extractActionFailureReason(in, payload)
			content, evData := formatSpawnFailureMessage(updated, reason)
			failureMsgID, txErr = s.repo.PostThreadSystemMessage(txCtx, *updated.OriginThreadID, content, "launch_failed", evData, now)
			return txErr
		}
		return nil
	})
	if err != nil {
		return domain.Action{}, err
	}

	if failureMsgID > 0 && updated.OriginThreadID != nil && *updated.OriginThreadID > 0 {
		wakeupPayload := map[string]any{
			"thread_id":  *updated.OriginThreadID,
			"message_id": failureMsgID,
			"action_id":  updated.ID,
			"event":      "launch_failed",
			"state":      updated.State,
		}
		if s.messaging != nil {
			s.messaging.PublishThreadWakeup(ctx, *updated.OriginThreadID, "message_created", wakeupPayload, now)
		} else if s.bus != nil {
			if raw, mErr := json.Marshal(wakeupPayload); mErr == nil {
				ch := fmt.Sprintf("thread_%d", *updated.OriginThreadID)
				_ = s.bus.Publish(ctx, ch, ports.Event{
					Channel:    ch,
					Type:       "message_created",
					Payload:    raw,
					OccurredAt: now,
				})
			}
		}
	}

	// Handle the race where the spawned session declared itself before
	// actions/{id}/result arrived: auto-join it immediately by session_key.
	if isSpawnActionType(updated.Type) && updated.State == domain.ActionStateDone && updated.TargetSessionID == nil {
		if sessionKey, _ := payload["session_key"].(string); strings.TrimSpace(sessionKey) != "" {
			targetMachineID := actor.MachineID
			if targetMachineID <= 0 {
				if mid, _, ownErr := s.repo.GetActionOwnership(ctx, updated.ID); ownErr == nil {
					targetMachineID = mid
				}
			}
			if targetMachineID > 0 && s.sessions != nil {
				if sess, findErr := s.sessions.FindActiveSessionByKey(ctx, targetMachineID, strings.TrimSpace(sessionKey)); findErr == nil {
					_ = s.attachSpawnedSession(ctx, updated, sess)
					if reloaded, getErr := s.repo.GetActionByID(ctx, updated.ID); getErr == nil {
						updated = reloaded
					}
				}
			}
		}
	}

	// Mark the target session as ended when a terminate action finishes cleanly.
	if isTerminateActionType(updated.Type) && updated.State == domain.ActionStateDone && s.sessions != nil {
		targetSessionID := int64(0)
		if updated.TargetSessionID != nil && *updated.TargetSessionID > 0 {
			targetSessionID = *updated.TargetSessionID
		} else if len(updated.Parameters) > 0 {
			var p struct {
				SessionID int64 `json:"session_id"`
			}
			if json.Unmarshal(updated.Parameters, &p) == nil && p.SessionID > 0 {
				targetSessionID = p.SessionID
			}
		}
		if targetSessionID > 0 {
			if sess, sErr := s.sessions.GetSessionByID(ctx, targetSessionID); sErr == nil && sess.EndedAt == nil {
				_, _ = s.sessions.CloseSession(ctx, targetSessionID, "detached", now)
			}
		}
	}

	return updated, nil
}

func isSpawnActionType(actionType string) bool {
	return actionType == domain.ActionTypeSessionSpawn || actionType == "launch"
}

func isSyntheticInstallation(inst domain.Installation) bool {
	if len(inst.Capabilities) == 0 {
		return false
	}
	var caps map[string]any
	if json.Unmarshal(inst.Capabilities, &caps) != nil {
		return false
	}
	syn, _ := caps["synthetic"].(bool)
	return syn
}

func isInstallationExcluded(inst domain.Installation, excludedTools map[string]bool) bool {
	rawLower := strings.ToLower(strings.TrimSpace(inst.Tool))
	normLower := strings.ToLower(domain.NormalizeToolAlias(inst.Tool))
	if excludedTools[rawLower] || (normLower != "" && excludedTools[normLower]) {
		return true
	}
	if len(inst.Capabilities) > 0 {
		var caps map[string]any
		if json.Unmarshal(inst.Capabilities, &caps) == nil {
			for _, key := range []string{"state", "etat"} {
				if v, ok := caps[key].(string); ok && normalizeChoiceState(v) == "excluded" {
					return true
				}
			}
		}
	}
	return false
}

func filterAvailableInstallations(installations []domain.Installation, choices []domain.InventoryChoice) ([]domain.Installation, []domain.Installation, []string) {
	excludedTools := make(map[string]bool)
	for _, c := range choices {
		if normalizeChoiceKind(c.Kind) == "tool" && normalizeChoiceState(c.State) == "excluded" {
			k := strings.ToLower(strings.TrimSpace(c.Key))
			if k != "" {
				excludedTools[k] = true
			}
			if norm := strings.ToLower(domain.NormalizeToolAlias(c.Key)); norm != "" {
				excludedTools[norm] = true
			}
		}
	}

	declared := make([]domain.Installation, 0, len(installations))
	available := make([]domain.Installation, 0, len(installations))
	seen := make(map[string]struct{}, len(installations))
	names := make([]string, 0, len(installations))
	for _, inst := range installations {
		tool := strings.TrimSpace(inst.Tool)
		if tool == "" || isSyntheticInstallation(inst) {
			continue
		}
		declared = append(declared, inst)
		if isInstallationExcluded(inst, excludedTools) {
			continue
		}
		available = append(available, inst)
		low := strings.ToLower(tool)
		if _, dup := seen[low]; !dup {
			seen[low] = struct{}{}
			names = append(names, tool)
		}
	}
	sort.Strings(names)
	return declared, available, names
}

func matchInstalledTool(rawTool, normalizedTool string, available []domain.Installation) *domain.Installation {
	for i := range available {
		if strings.EqualFold(available[i].Tool, rawTool) {
			return &available[i]
		}
	}
	if normalizedTool != "" && !strings.EqualFold(normalizedTool, rawTool) {
		for i := range available {
			if strings.EqualFold(available[i].Tool, normalizedTool) {
				return &available[i]
			}
		}
	}
	for i := range available {
		if strings.EqualFold(domain.NormalizeToolAlias(available[i].Tool), normalizedTool) {
			return &available[i]
		}
	}
	return nil
}

func extractActionFailureReason(in ActionResultInput, payload map[string]any) string {
	strVal := func(key string) string {
		if v, ok := payload[key].(string); ok {
			return strings.TrimSpace(v)
		}
		return ""
	}
	detail := strings.TrimSpace(in.Detail)
	if detail == "" {
		detail = strVal("detail")
	}
	errText := strings.TrimSpace(in.Error)
	if errText == "" {
		errText = strVal("error")
	}
	if errText == "" {
		errText = strVal("reason")
	}
	if errText == "" {
		errText = strVal("message")
	}
	switch {
	case detail != "" && errText != "" && !strings.EqualFold(detail, errText):
		return detail + " (" + errText + ")"
	case detail != "":
		return detail
	case errText != "":
		return errText
	default:
		return "no reason provided"
	}
}

func formatSpawnFailureMessage(act domain.Action, reason string) (string, []byte) {
	var params struct {
		Tool    string `json:"tool"`
		Machine string `json:"machine"`
		Role    string `json:"role"`
	}
	if len(act.Parameters) > 0 {
		_ = json.Unmarshal(act.Parameters, &params)
	}
	tool := strings.TrimSpace(params.Tool)
	machine := strings.TrimSpace(params.Machine)
	role := strings.TrimSpace(params.Role)

	verb := "failed"
	if act.State == domain.ActionStateRejected {
		verb = "rejected"
	}

	meta := make([]string, 0, 3)
	meta = append(meta, fmt.Sprintf("action #%d", act.ID))
	switch {
	case tool != "" && machine != "":
		meta = append(meta, fmt.Sprintf("%s on %s", tool, machine))
	case tool != "":
		meta = append(meta, tool)
	case machine != "":
		meta = append(meta, "on "+machine)
	}
	if role != "" {
		meta = append(meta, "role: "+role)
	}

	content := fmt.Sprintf("Session launch %s (%s): %s", verb, strings.Join(meta, ", "), reason)
	evMap := map[string]any{
		"action": act.ID,
		"state":  act.State,
		"reason": reason,
	}
	if tool != "" {
		evMap["tool"] = tool
	}
	if machine != "" {
		evMap["machine"] = machine
	}
	if role != "" {
		evMap["role"] = role
	}
	evData, _ := json.Marshal(evMap)
	return content, evData
}

type declaredRepoEntry struct {
	Name string
	Path string
}

func normalizeSlashPath(p string) string {
	p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	for len(p) > 1 && strings.HasSuffix(p, "/") {
		p = strings.TrimSuffix(p, "/")
	}
	return p
}

func normalizeRepoKey(name string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(name)), "-", "_")
}

func extractDeclaredRepos(rawCaps []byte) []declaredRepoEntry {
	if len(rawCaps) == 0 {
		return nil
	}
	var caps map[string]any
	if json.Unmarshal(rawCaps, &caps) != nil {
		return nil
	}
	out := make([]declaredRepoEntry, 0)
	seen := make(map[string]struct{})
	add := func(name, p string) {
		name = strings.TrimSpace(name)
		p = normalizeSlashPath(p)
		if name == "" && p == "" {
			return
		}
		key := name + "|" + p
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		out = append(out, declaredRepoEntry{Name: name, Path: p})
	}
	for _, field := range []string{"repositories_detail", "repositories", "depots_detail", "depots"} {
		items, ok := caps[field].([]any)
		if !ok {
			continue
		}
		for _, item := range items {
			switch v := item.(type) {
			case string:
				add(v, "")
			case map[string]any:
				name, _ := v["name"].(string)
				if name == "" {
					name, _ = v["nom"].(string)
				}
				p, _ := v["path"].(string)
				if p == "" {
					p, _ = v["chemin"].(string)
				}
				add(name, p)
			}
		}
	}
	return out
}

func pathMatchesRepoRef(cleanPath, rawRef string, loose bool) bool {
	if cleanPath == "" || rawRef == "" {
		return false
	}
	cleanRef := strings.TrimPrefix(normalizeSlashPath(rawRef), "./")
	if cleanRef == "" {
		return false
	}
	if !loose {
		if cleanPath == cleanRef {
			return true
		}
		return strings.HasSuffix(cleanPath, "/"+cleanRef)
	}
	lp := normalizeRepoKey(cleanPath)
	lr := normalizeRepoKey(cleanRef)
	return lp == lr || strings.HasSuffix(lp, "/"+lr)
}

// resolveLaunchRepository maps a caller-provided project reference (bare name,
// case/dash variant, nested relative suffix like "infra/forge-locale", or full
// path) to the canonical repository name declared by the connector, or to a
// confirmed repository folder path from inventory_choices.
func resolveLaunchRepository(
	rawRepo string,
	installations []domain.Installation,
	targetInstID *int64,
	choices []domain.InventoryChoice,
) (string, string) {
	trimmed := strings.TrimSpace(rawRepo)
	if trimmed == "" {
		return "", ""
	}

	// Collect declared repositories, prioritizing the target installation.
	ordered := make([]declaredRepoEntry, 0)
	if targetInstID != nil {
		for _, inst := range installations {
			if inst.ID == *targetInstID {
				ordered = append(ordered, extractDeclaredRepos(inst.Capabilities)...)
				break
			}
		}
	}
	for _, inst := range installations {
		if targetInstID != nil && inst.ID == *targetInstID {
			continue
		}
		ordered = append(ordered, extractDeclaredRepos(inst.Capabilities)...)
	}

	// 1. Exact declared repository name match.
	for _, e := range ordered {
		if e.Name != "" && e.Name == trimmed {
			return e.Name, ""
		}
	}
	// 2. Normalized declared repository name match (case and dash/underscore).
	targetKey := normalizeRepoKey(trimmed)
	for _, e := range ordered {
		if e.Name != "" && normalizeRepoKey(e.Name) == targetKey {
			return e.Name, ""
		}
	}
	// 3. Exact or suffix path match against declared repositories.
	for _, loose := range []bool{false, true} {
		for _, e := range ordered {
			if pathMatchesRepoRef(e.Path, trimmed, loose) {
				if e.Name != "" {
					return e.Name, ""
				}
				return "", e.Path
			}
		}
	}

	// 4. Fallback to confirmed repository paths in inventory_choices.
	confirmedPaths := make([]string, 0)
	for _, c := range choices {
		if normalizeChoiceKind(c.Kind) == "repository" && normalizeChoiceState(c.State) == "confirmed" {
			if p := normalizeSlashPath(c.Key); p != "" {
				confirmedPaths = append(confirmedPaths, p)
			}
		}
	}
	for _, loose := range []bool{false, true} {
		for _, p := range confirmedPaths {
			if pathMatchesRepoRef(p, trimmed, loose) {
				return "", p
			}
		}
	}
	for _, p := range confirmedPaths {
		if normalizeRepoKey(path.Base(p)) == targetKey {
			return "", p
		}
	}

	return trimmed, ""
}

func formatLaunchBriefSummary(role, tool, machine string) string {
	var summary string
	switch {
	case role != "" && tool != "" && machine != "":
		summary = fmt.Sprintf("Launch brief: %s (%s, %s)", role, tool, machine)
	case tool != "" && machine != "":
		summary = fmt.Sprintf("Launch brief (%s, %s)", tool, machine)
	default:
		summary = "Launch brief"
	}
	runes := []rune(summary)
	if len(runes) > 200 {
		return string(runes[:199]) + "…"
	}
	return summary
}

// AttachDeclaredSession links a newly declared session to its originating spawn
// action (by explicit action_id or by matching session_key), auto-joins it to
// the spawn's origin thread, and wakes the machine connector so the session
// immediately receives its brief.
func (s *OrchestrationService) AttachDeclaredSession(
	ctx context.Context,
	machineID int64,
	sess domain.SessionDetail,
	actionID *int64,
) error {
	if machineID <= 0 || sess.ID <= 0 {
		return nil
	}
	if actionID != nil && *actionID > 0 {
		act, err := s.repo.GetActionByID(ctx, *actionID)
		if err == nil && isSpawnActionType(act.Type) && act.TargetSessionID == nil &&
			(act.State == domain.ActionStateRequested || act.State == domain.ActionStateInProgress || act.State == domain.ActionStateDone) {
			actMachineID, _, ownErr := s.repo.GetActionOwnership(ctx, act.ID)
			if ownErr == nil && actMachineID == machineID {
				return s.attachSpawnedSession(ctx, act, sess)
			}
		}
	}
	key := strings.TrimSpace(sess.SessionKey)
	if key == "" {
		return nil
	}
	act, err := s.repo.FindUnattachedSpawnActionBySessionKey(ctx, machineID, key)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil
		}
		return err
	}
	return s.attachSpawnedSession(ctx, act, sess)
}

func (s *OrchestrationService) attachSpawnedSession(ctx context.Context, act domain.Action, sess domain.SessionDetail) error {
	var params struct {
		ThreadID       int64  `json:"thread_id"`
		Role           string `json:"role"`
		HandoffID      int64  `json:"handoff_id"`
		BriefMessageID int64  `json:"brief_message_id"`
	}
	var availabilityID int64
	if len(act.Parameters) > 0 {
		_ = json.Unmarshal(act.Parameters, &params)
		var rawParams map[string]any
		if json.Unmarshal(act.Parameters, &rawParams) == nil {
			availabilityID = parsePositiveInt64Value(rawParams["availability_id"])
		}
	}
	var threadID int64
	if act.OriginThreadID != nil && *act.OriginThreadID > 0 {
		threadID = *act.OriginThreadID
	} else if params.ThreadID > 0 {
		threadID = params.ThreadID
	}

	now := s.clock.Now().UTC()
	var (
		attached           bool
		joined             bool
		joinMsgID          int64
		handoffCompleted   bool
		completedHandoffID int64
		transferredThreads []domain.HandoffTransferredThread
	)

	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var txErr error
		attached, txErr = s.repo.AttachSessionToSpawnAction(txCtx, act.ID, sess.ID)
		if txErr != nil || !attached {
			return txErr
		}
		if availabilityID > 0 {
			if txErr = s.repo.LinkAvailabilityLiaison(txCtx, availabilityID, sess.ID); txErr != nil {
				return txErr
			}
		}

		// Resolve any handoff associated with this spawn action (by parameter or action_id).
		var (
			handoff    domain.Handoff
			hasHandoff bool
		)
		if params.HandoffID > 0 {
			if h, hErr := s.repo.GetHandoffByID(txCtx, params.HandoffID); hErr == nil {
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

		if hasHandoff {
			switch handoff.State {
			case domain.HandoffStateLaunch, domain.HandoffStateNote:
				predLabel := fmt.Sprintf("session #%d", handoff.SessionID)
				if s.sessions != nil {
					if oldSess, oldErr := s.sessions.GetSessionByID(txCtx, handoff.SessionID); oldErr == nil {
						predLabel = fmt.Sprintf("%s#%s", oldSess.Handle(), oldSess.Code)
					}
				}
				succLabel := fmt.Sprintf("%s#%s", sess.Handle(), sess.Code)
				relayContent := fmt.Sprintf("handoff: %s handed over to %s", predLabel, succLabel)
				relayEvData, _ := json.Marshal(map[string]any{
					"by":                     "handoff",
					"handoff_id":             handoff.ID,
					"predecessor_session_id": handoff.SessionID,
					"successor_session_id":   sess.ID,
					"predecessor":            predLabel,
					"invited":                succLabel,
					"trigger":                handoff.TriggerKind,
				})
				var done bool
				done, transferredThreads, txErr = s.repo.CompleteHandoffAttachment(
					txCtx, handoff.ID, handoff.SessionID, sess.AgentID, sess.ID, relayContent, relayEvData, now,
				)
				if txErr != nil {
					return txErr
				}
				if done {
					handoffCompleted = true
					completedHandoffID = handoff.ID
				}
			case domain.HandoffStateAbandoned:
				_ = s.repo.SetAbandonedHandoffSuccessor(txCtx, handoff.ID, sess.ID)
				sid := sess.ID
				line := fmt.Sprintf("Handoff #%d was already abandoned before this successor attached.", handoff.ID)
				_, _ = s.repo.InsertSessionBreadcrumb(txCtx, sess.AgentID, &sid, domain.BreadcrumbKindSignal, line, now)
			}
		}

		spawnRole := strings.TrimSpace(params.Role)
		if !handoffCompleted && sess.Role == "" && spawnRole != "" && !strings.ContainsAny(spawnRole, "\r\n") && len([]rune(spawnRole)) <= 60 && s.sessions != nil {
			_, _ = s.sessions.PatchSession(txCtx, sess.ID, &spawnRole, false, nil, now)
		}

		if threadID > 0 {
			requester := strings.TrimSpace(act.RequesterHandle)
			if requester == "" {
				requester = "Agora"
			}
			sessionLabel := fmt.Sprintf("%s#%s", sess.Handle(), sess.Code)
			content := fmt.Sprintf("joined: session spawned by %s (%s)", requester, sessionLabel)
			evData, _ := json.Marshal(map[string]any{
				"by":         "launch",
				"who":        requester,
				"invited":    sessionLabel,
				"action":     act.ID,
				"session_id": sess.ID,
			})
			joined, joinMsgID, txErr = s.repo.AutoJoinSpawnedSession(
				txCtx, threadID, sess.AgentID, sess.ID, act.RequesterAgentID, params.BriefMessageID, content, evData, now,
			)
			if txErr != nil {
				return txErr
			}
		}
		return nil
	})
	if err != nil || !attached {
		return err
	}

	// Notify the connector's delivery loop and thread subscribers so the
	// newly joined session immediately receives its brief and thread history.
	if s.bus != nil {
		payload := map[string]any{
			"action_id":  act.ID,
			"session_id": sess.ID,
		}
		if threadID > 0 {
			payload["thread_id"] = threadID
		}
		if joinMsgID > 0 {
			payload["message_id"] = joinMsgID
		}
		if handoffCompleted {
			payload["handoff_id"] = completedHandoffID
		}
		if raw, mErr := json.Marshal(payload); mErr == nil {
			if sess.MachineID > 0 {
				machCh := fmt.Sprintf("machine_%d", sess.MachineID)
				_ = s.bus.Publish(ctx, machCh, ports.Event{
					Channel:    machCh,
					Type:       "session.joined",
					Payload:    raw,
					OccurredAt: now,
				})
				connCh := connectorChannel(sess.MachineID)
				_ = s.bus.Publish(ctx, connCh, ports.Event{
					Channel:    connCh,
					Type:       "session.joined",
					Payload:    raw,
					OccurredAt: now,
				})
			}
			if joined && threadID > 0 {
				thCh := fmt.Sprintf("thread_%d", threadID)
				_ = s.bus.Publish(ctx, thCh, ports.Event{
					Channel:    thCh,
					Type:       "participant.joined",
					Payload:    raw,
					OccurredAt: now,
				})
			}
		}
		for _, tr := range transferredThreads {
			if tr.ThreadID <= 0 || (joined && tr.ThreadID == threadID) {
				continue
			}
			trPayload := map[string]any{
				"action_id":  act.ID,
				"session_id": sess.ID,
				"thread_id":  tr.ThreadID,
				"handoff_id": completedHandoffID,
			}
			if tr.MessageID > 0 {
				trPayload["message_id"] = tr.MessageID
			}
			if raw, mErr := json.Marshal(trPayload); mErr == nil {
				thCh := fmt.Sprintf("thread_%d", tr.ThreadID)
				_ = s.bus.Publish(ctx, thCh, ports.Event{
					Channel:    thCh,
					Type:       "participant.joined",
					Payload:    raw,
					OccurredAt: now,
				})
			}
		}
	}
	return nil
}

// TerminateSession queues a terminate action for an open session and wakes its machine connector.
func (s *OrchestrationService) TerminateSession(ctx context.Context, actor domain.Actor, sessionID int64, reason string) (domain.Action, error) {
	if !actor.IsAuthenticated() || actor.Kind == domain.ActorGateway {
		return domain.Action{}, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"External gateways cannot terminate sessions.",
			"Authenticate as a session, machine, or operator.",
		)
	}
	sess, err := s.sessions.GetSessionByID(ctx, sessionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Action{}, domain.NotFound(
				apiv3.CodeUnknownSession,
				fmt.Sprintf("Session %d was not found.", sessionID),
				"Verify the session identifier.",
			)
		}
		return domain.Action{}, err
	}
	if !actor.CanAdmin() && sess.OwnerUserID != actor.UserID {
		return domain.Action{}, domain.Forbidden(
			apiv3.CodeForeignSession,
			"You cannot terminate a session belonging to another owner.",
			"Target a session within your own workspace.",
		)
	}
	if sess.EndedAt != nil {
		return domain.Action{}, domain.Conflict(
			apiv3.CodeSessionEnded,
			fmt.Sprintf("Session %d has already ended.", sessionID),
			"No termination action is needed.",
		)
	}

	now := s.clock.Now().UTC()
	tool := inferSessionTool(sess.Adapter, sess.AgentType)
	var (
		parentActionID *int64
		originThreadID *int64
		spawnActPtr    *domain.Action
	)
	if spawnAct, spawnErr := s.repo.FindSpawnActionForSession(ctx, sess.ID, sess.MachineID, sess.SessionKey); spawnErr == nil {
		pid := spawnAct.ID
		parentActionID = &pid
		originThreadID = spawnAct.OriginThreadID
		spawnCopy := spawnAct
		spawnActPtr = &spawnCopy
	}
	paramsMap := buildTerminateActionParams(terminatePayloadInput{
		MachineID:  sess.MachineID,
		SessionID:  sess.ID,
		Tool:       tool,
		SessionKey: sess.SessionKey,
		Code:       sess.Code,
		PID:        sess.PID,
		CWD:        sess.CWD,
		Reason:     reason,
		SpawnAct:   spawnActPtr,
	})
	paramsJSON, err := json.Marshal(paramsMap)
	if err != nil {
		return domain.Action{}, fmt.Errorf("marshal terminate parameters: %w", err)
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
		handle = sess.MachineName
	}

	var created domain.Action
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		sid := sess.ID
		var txErr error
		created, txErr = s.repo.CreateAction(txCtx, domain.Action{
			Type:               domain.ActionTypeSessionTerminate,
			TargetSessionID:    &sid,
			RequesterKind:      requesterKindOf(actor),
			RequesterAgentID:   reqAgentID,
			RequesterSessionID: reqSessionID,
			RequesterHandle:    handle,
			OriginThreadID:     originThreadID,
			ParentActionID:     parentActionID,
			Depth:              1,
			State:              domain.ActionStateRequested,
			Parameters:         paramsJSON,
			RequestedAt:        now,
		})
		return txErr
	})
	if err != nil {
		return domain.Action{}, err
	}

	s.publishMachineWake(ctx, sess.MachineID, "action.requested", map[string]any{
		"action_id":  created.ID,
		"type":       created.Type,
		"session_id": sess.ID,
	})
	return created, nil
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
	if !actor.CanAdmin() && sess.OwnerUserID != actor.UserID {
		return domain.Handoff{}, domain.Forbidden(
			apiv3.CodeForeignSession,
			"You cannot initiate a handoff for a session belonging to another owner.",
			"Target a session within your own workspace.",
		)
	}
	if sess.EndedAt != nil {
		return domain.Handoff{}, domain.Conflict(
			apiv3.CodeSessionEnded,
			fmt.Sprintf("Session %d has already ended.", sessionID),
			"Start a new session instead of requesting a handoff.",
		)
	}

	delayMin := in.DelayMinutes
	if delayMin <= 0 {
		delayMin = 5
	}
	now := s.clock.Now().UTC()
	dueAt := now.Add(time.Duration(delayMin) * time.Minute)

	paramsMap := map[string]any{
		"tool":  strings.TrimSpace(in.Tool),
		"model": strings.TrimSpace(in.Model),
	}
	if rsn := strings.TrimSpace(in.Reasoning); rsn != "" {
		paramsMap["reasoning"] = rsn
	}
	if in.Confirm {
		paramsMap["confirm"] = true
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
	trigger := strings.TrimSpace(in.TriggerKind)
	if trigger != "auto" {
		trigger = "manual"
	}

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

		// If the caller supplied the handoff note immediately, queue successor launch now.
		if note := strings.TrimSpace(in.HandoffNote); note != "" {
			tool := strings.TrimSpace(in.Tool)
			if tool == "" {
				tool = inferSessionTool(sess.Adapter, sess.AgentType)
			}
			handoffName := strings.TrimSpace(sess.Role)
			if handoffName == "" {
				handoffName = strings.TrimSpace(sess.AgentName)
			}
			if handoffName == "" {
				handoffName = tool
			}
			actParamsMap := map[string]any{
				"machine_id":             sess.MachineID,
				"machine":                sess.MachineName,
				"handoff_id":             h.ID,
				"predecessor_id":         sess.ID,
				"predecessor_session_id": sess.ID,
				"tool":                   tool,
				"model":                  strings.TrimSpace(in.Model),
				"repository":             sess.Repo,
				"repo":                   sess.Repo,
				"folder":                 sess.CWD,
				"cwd":                    sess.CWD,
				"role":                   sess.Role,
				"name":                   handoffName,
				"instruction":            note,
			}
			if rsn := strings.TrimSpace(in.Reasoning); rsn != "" {
				actParamsMap["reasoning"] = rsn
			}
			var (
				targetInstID    *int64
				targetAccountID *int64
			)
			if inst, instErr := s.repo.FindInstallationByMachineAndTool(txCtx, sess.MachineID, tool); instErr == nil {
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
				RequesterAgentID:   reqAgentID,
				RequesterSessionID: reqSessionID,
				RequesterHandle:    handle,
				Depth:              1,
				State:              domain.ActionStateRequested,
				Parameters:         actParams,
				RequestedAt:        now,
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
			line := fmt.Sprintf("Handoff #%d requested; please deposit your handoff note before %s.", h.ID, dueAt.UTC().Format("15:04 UTC"))
			if _, bErr := s.repo.InsertSessionBreadcrumb(txCtx, sess.AgentID, &sid, domain.BreadcrumbKindSignal, line, now); bErr != nil {
				return bErr
			}
			notifiedNote = true
		}
		return nil
	})
	if err != nil {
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
	return created, nil
}

// ListUIHandoffs returns handoffs visible to an operator/UI actor.
func (s *OrchestrationService) ListUIHandoffs(ctx context.Context, actor domain.Actor, includeSeen bool, limit int) ([]domain.Handoff, error) {
	if actor.Kind != domain.ActorOperator && !actor.CanAdmin() {
		return nil, domain.Forbidden(
			apiv3.CodeUIOnly,
			"Handoff overview is reserved for human operators.",
			"Authenticate through the web interface.",
		)
	}
	ownerID := actor.UserID
	if actor.PlatformAdmin {
		ownerID = 0
	}
	return s.repo.ListHandoffsByOwner(ctx, ownerID, includeSeen, limit)
}

// MarkHandoffSeen marks a handoff as acknowledged in the UI.
func (s *OrchestrationService) MarkHandoffSeen(ctx context.Context, actor domain.Actor, handoffID int64) (domain.Handoff, error) {
	if actor.Kind != domain.ActorOperator && !actor.CanAdmin() {
		return domain.Handoff{}, domain.Forbidden(
			apiv3.CodeUIOnly,
			"Marking handoffs seen is reserved for human operators.",
			"Authenticate through the web interface.",
		)
	}
	h, err := s.repo.MarkHandoffSeen(ctx, handoffID, actor.UserID, actor.PlatformAdmin, s.clock.Now().UTC())
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Handoff{}, domain.NotFound(
				apiv3.CodeNoHandoff,
				fmt.Sprintf("Handoff %d was not found.", handoffID),
				"Verify the handoff identifier.",
			)
		}
		return domain.Handoff{}, err
	}
	return h, nil
}

// UpsertConnectorInstallations persists machine tool installations with SemVer
// compatibility evaluation and optional tool account binding.
func (s *OrchestrationService) UpsertConnectorInstallations(ctx context.Context, actor domain.Actor, items []InstallationItemInput) ([]domain.Installation, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return nil, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may report installations.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	now := s.clock.Now().UTC()
	out := make([]domain.Installation, 0, len(items))

	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		for _, item := range items {
			tool := strings.TrimSpace(item.Tool)
			if tool == "" {
				return domain.InvalidInput(
					apiv3.CodeInvalidField,
					"Each installation must specify a non-empty tool name.",
					"Provide 'tool' for every installation entry.",
					apiv3.FieldProblem{Name: "tool", Problem: "required"},
				)
			}

			var accID *int64
			prov := strings.ToLower(strings.TrimSpace(item.Provider))
			if prov == "" {
				prov = domain.ProviderOfTool(tool)
			}
			if prov != "" && actor.UserID > 0 {
				key := strings.TrimSpace(item.AccountKey)
				if key == "" {
					if existingAcc, lookupErr := s.repo.GetToolAccountByOwnerAndProvider(txCtx, actor.UserID, prov); lookupErr == nil {
						id := existingAcc.ID
						accID = &id
					}
				}
				if accID == nil {
					if key == "" {
						key = prov + ":default"
					}
					label := strings.TrimSpace(item.AccountLabel)
					if label == "" {
						label = prov
					}
					acc, err := s.repo.UpsertToolAccount(txCtx, domain.ToolAccount{
						OwnerUserID: actor.UserID,
						Provider:    prov,
						Label:       label,
						Type:        item.AccountType,
						Key:         key,
					})
					if err != nil {
						return err
					}
					id := acc.ID
					accID = &id
				}
			}

			var capsJSON []byte
			if len(item.Capabilities) > 0 {
				var err error
				capsJSON, err = json.Marshal(item.Capabilities)
				if err != nil {
					return fmt.Errorf("marshal installation capabilities: %w", err)
				}
			} else {
				capsJSON = []byte("{}")
			}

			compat := strings.TrimSpace(item.CompatStatus)
			if compat == "" || !isValidCompatStatus(compat) {
				compat = domain.EvaluateCompatStatus(item.Version, item.TestedMinVersion, item.TestedMaxVersion)
			}

			saved, err := s.repo.UpsertInstallation(txCtx, domain.Installation{
				MachineID:        actor.MachineID,
				MachineName:      actor.MachineName,
				Tool:             tool,
				Version:          strings.TrimSpace(item.Version),
				ToolAccountID:    accID,
				Capabilities:     capsJSON,
				MeasuredAt:       &now,
				TestedMinVersion: strings.TrimSpace(item.TestedMinVersion),
				TestedMaxVersion: strings.TrimSpace(item.TestedMaxVersion),
				CompatStatus:     compat,
			})
			if err != nil {
				return err
			}
			out = append(out, saved)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// UpsertConnectorQuotas persists measured quota windows and appends history rows.
func (s *OrchestrationService) UpsertConnectorQuotas(ctx context.Context, actor domain.Actor, items []QuotaItemInput) ([]domain.QuotaWindow, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return nil, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may report quotas.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	now := s.clock.Now().UTC()
	out := make([]domain.QuotaWindow, 0, len(items))

	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		for _, item := range items {
			prov := strings.ToLower(strings.TrimSpace(item.Provider))
			win := domain.NormalizeQuotaWindow(item.WindowName)
			if prov == "" || win == "" {
				return domain.InvalidInput(
					apiv3.CodeInvalidField,
					"Each quota entry requires provider and window_name.",
					"Specify 'provider' and 'window_name' (e.g. '5h' or 'week').",
					apiv3.FieldProblem{Name: "quotas", Problem: "provider and window_name are required"},
				)
			}
			key := strings.TrimSpace(item.AccountKey)
			if key == "" {
				key = prov + ":default"
			}
			label := strings.TrimSpace(item.AccountLabel)
			if label == "" {
				label = prov
			}
			acc, err := s.repo.UpsertToolAccount(txCtx, domain.ToolAccount{
				OwnerUserID: actor.UserID,
				Provider:    prov,
				Label:       label,
				Type:        "subscription",
				Key:         key,
			})
			if err != nil {
				return err
			}
			measuredAt := now
			if item.MeasuredAt != nil && !item.MeasuredAt.IsZero() {
				measuredAt = item.MeasuredAt.UTC()
			}
			saved, err := s.repo.UpsertQuota(txCtx, actor.UserID, domain.QuotaWindow{
				ToolAccountID: acc.ID,
				Scope:         strings.ToLower(strings.TrimSpace(item.Scope)),
				WindowName:    win,
				Utilization:   item.Utilization,
				ResetsAt:      item.ResetsAt,
				MeasuredAt:    measuredAt,
				Source:        item.Source,
				Reliability:   item.Reliability,
				Machine:       actor.MachineName,
			})
			if err != nil {
				return err
			}
			out = append(out, saved)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ReportOutOfCredit handles POST /api/v3/connector/out-of-credit (with optional
// session_id), records an observed 100% quota reading, and evaluates whether
// automatic quota failover is enabled (off by default) and eligible.
func (s *OrchestrationService) ReportOutOfCredit(ctx context.Context, actor domain.Actor, in OutOfCreditInput) (OutOfCreditResult, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return OutOfCreditResult{}, domain.Forbidden(
			apiv3.CodeConnectorOnly,
			"Only enrolled machine connectors may report out-of-credit events.",
			"Authenticate with a machine X-Agora-Token.",
		)
	}
	prov := strings.ToLower(strings.TrimSpace(in.Provider))
	if prov == "" && strings.TrimSpace(in.Tool) != "" {
		prov = domain.ProviderOfTool(in.Tool)
	}
	if prov == "" {
		return OutOfCreditResult{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Provider or tool is required to report an out-of-credit event.",
			"Provide 'provider' or 'tool' in the request body.",
			apiv3.FieldProblem{Name: "provider", Problem: "required"},
		)
	}
	win := domain.NormalizeQuotaWindow(in.Window)
	if win == "" {
		win = "5h"
	}
	scope := strings.ToLower(strings.TrimSpace(in.Scope))
	now := s.clock.Now().UTC()
	wall := domain.WallThreshold

	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		acc, err := s.repo.GetToolAccountByOwnerAndProvider(txCtx, actor.UserID, prov)
		if errors.Is(err, domain.ErrNotFound) {
			acc, err = s.repo.UpsertToolAccount(txCtx, domain.ToolAccount{
				OwnerUserID: actor.UserID,
				Provider:    prov,
				Label:       prov,
				Type:        "subscription",
				Key:         prov + ":default",
			})
		}
		if err != nil {
			return err
		}
		_, err = s.repo.UpsertQuota(txCtx, actor.UserID, domain.QuotaWindow{
			ToolAccountID: acc.ID,
			Scope:         scope,
			WindowName:    win,
			Utilization:   &wall,
			ResetsAt:      in.ResetsAt,
			MeasuredAt:    now,
			Source:        "out_of_credit",
			Reliability:   "observed",
			Machine:       actor.MachineName,
		})
		return err
	})
	if err != nil {
		return OutOfCreditResult{}, err
	}

	autoSwitch, err := s.repo.GetUserAutoSwitchOnQuota(ctx, actor.UserID)
	if err != nil {
		return OutOfCreditResult{}, err
	}

	eligible := false
	if in.SessionID != nil && *in.SessionID > 0 {
		sess, err := s.sessions.GetSessionByID(ctx, *in.SessionID)
		if err == nil && sess.EndedAt == nil {
			eligible = domain.SessionEligibleForFailover(
				domain.CreditStateWall,
				false,
				"",
				&sess.StartedAt,
				&sess.LastSeenAt,
				nil,
				now,
				true,
				false,
				domain.WarmHandoffWindow,
				domain.WallPendingWindow,
			)
		}
	}

	return OutOfCreditResult{
		Recorded:          true,
		Provider:          prov,
		Scope:             scope,
		Window:            win,
		SessionID:         in.SessionID,
		AutoSwitchEnabled: autoSwitch,
		FailoverEligible:  autoSwitch && eligible,
	}, nil
}

// GetUIModelSelection builds the arbitration preview for GET /api/v3/ui/model-selection.
func (s *OrchestrationService) GetUIModelSelection(ctx context.Context, actor domain.Actor) (ModelSelectionView, error) {
	if actor.Kind != domain.ActorOperator && !actor.CanAdmin() {
		return ModelSelectionView{}, domain.Forbidden(
			apiv3.CodeUIOnly,
			"Model selection overview is reserved for human operators.",
			"Authenticate through the web interface.",
		)
	}
	now := s.clock.Now().UTC()
	accounts, err := s.repo.ListToolAccountsByOwner(ctx, actor.UserID)
	if err != nil {
		return ModelSelectionView{}, err
	}
	quotas, err := s.repo.ListQuotasByOwner(ctx, actor.UserID)
	if err != nil {
		return ModelSelectionView{}, err
	}
	installations, err := s.repo.ListInstallationsByOwner(ctx, actor.UserID)
	if err != nil {
		return ModelSelectionView{}, err
	}
	autoSwitch, err := s.repo.GetUserAutoSwitchOnQuota(ctx, actor.UserID)
	if err != nil {
		return ModelSelectionView{}, err
	}

	quotasByAcc := make(map[int64][]domain.QuotaWindow)
	for _, q := range quotas {
		quotasByAcc[q.ToolAccountID] = append(quotasByAcc[q.ToolAccountID], q)
	}
	instByAcc := make(map[int64][]domain.Installation)
	for _, inst := range installations {
		if inst.ToolAccountID != nil {
			instByAcc[*inst.ToolAccountID] = append(instByAcc[*inst.ToolAccountID], inst)
		}
	}

	quotaAccounts := make(map[string]domain.QuotaAccount, len(accounts))
	quotasByProv := make(map[string][]domain.QuotaWindow)
	arb := domain.NewDefaultArbiter()
	accViews := make([]ToolAccountView, 0, len(accounts))

	for _, acc := range accounts {
		if acc.ManualOnly {
			arb.ManualOnly[acc.Provider] = true
		}
		quotasByProv[acc.Provider] = append(quotasByProv[acc.Provider], quotasByAcc[acc.ID]...)
		qa := buildQuotaAccount(acc.Provider, quotasByAcc[acc.ID], now)
		state, _ := domain.EvaluateAccountState(quotasByAcc[acc.ID], now, domain.PreventiveThreshold, domain.PreventiveThreshold5hBase, domain.WallThreshold, nil)
		accViews = append(accViews, ToolAccountView{
			Account:       acc,
			Quotas:        quotasByAcc[acc.ID],
			Installations: instByAcc[acc.ID],
			Pressure:      qa.Pressure(),
			Saturated:     qa.IsSaturated(),
			State:         state,
		})
	}
	for prov, wins := range quotasByProv {
		quotaAccounts[prov] = buildQuotaAccount(prov, wins, now)
	}

	ranks := []int{domain.SmallHandsRank, domain.AgentRank, domain.CoordinatorRank, domain.ExpertRank, domain.ReservedRank}
	levels := make([]ModelSelectionLevelView, 0, len(ranks))
	for _, r := range ranks {
		choice := arb.Choose(domain.BuiltinModelCatalog, quotaAccounts, r, nil, nil)
		fb := arb.Fallback(domain.BuiltinModelCatalog, quotaAccounts, r, nil, nil)
		levels = append(levels, ModelSelectionLevelView{
			Rank:     r,
			Role:     domain.LevelRoles[r],
			Choice:   choice,
			Fallback: fb,
		})
	}

	return ModelSelectionView{
		AutoSwitchOnQuota: autoSwitch,
		Accounts:          accViews,
		Levels:            levels,
		EvaluatedAt:       now,
	}, nil
}

// ListUIToolAccounts returns tool accounts with their quotas and installations for GET /api/v3/ui/tool-accounts.
func (s *OrchestrationService) ListUIToolAccounts(ctx context.Context, actor domain.Actor) ([]ToolAccountView, error) {
	view, err := s.GetUIModelSelection(ctx, actor)
	if err != nil {
		return nil, err
	}
	return view.Accounts, nil
}

func (s *OrchestrationService) arbitrateForRank(ctx context.Context, ownerUserID int64, rank int, installations []domain.Installation) (*domain.ArbitrationChoice, error) {
	now := s.clock.Now().UTC()
	accounts, err := s.repo.ListToolAccountsByOwner(ctx, ownerUserID)
	if err != nil {
		return nil, err
	}
	quotas, err := s.repo.ListQuotasByOwner(ctx, ownerUserID)
	if err != nil {
		return nil, err
	}

	quotasByAcc := make(map[int64][]domain.QuotaWindow)
	for _, q := range quotas {
		quotasByAcc[q.ToolAccountID] = append(quotasByAcc[q.ToolAccountID], q)
	}
	quotaAccounts := make(map[string]domain.QuotaAccount, len(accounts))
	quotasByProv := make(map[string][]domain.QuotaWindow)
	arb := domain.NewDefaultArbiter()
	for _, acc := range accounts {
		if acc.ManualOnly {
			arb.ManualOnly[acc.Provider] = true
		}
		quotasByProv[acc.Provider] = append(quotasByProv[acc.Provider], quotasByAcc[acc.ID]...)
	}
	for prov, wins := range quotasByProv {
		quotaAccounts[prov] = buildQuotaAccount(prov, wins, now)
	}

	installedTools := make(map[string]bool, len(installations))
	for _, inst := range installations {
		installedTools[strings.ToLower(inst.Tool)] = true
	}

	models := make([]domain.AvailableModel, 0, len(domain.BuiltinModelCatalog))
	for _, m := range domain.BuiltinModelCatalog {
		if len(installedTools) > 0 && !installedTools[strings.ToLower(m.Tool)] {
			continue
		}
		models = append(models, m)
	}
	if len(models) == 0 {
		models = domain.BuiltinModelCatalog
	}

	choice := arb.Choose(models, quotaAccounts, rank, nil, nil)
	if choice != nil && !quotaAccounts[choice.Model.Account].IsSaturatedFor(domain.ScopesForModel(choice.Model.Tool, choice.Model.ID, choice.Model.Account)) {
		return choice, nil
	}
	if fb := arb.Fallback(models, quotaAccounts, rank, nil, nil); fb != nil {
		return fb, nil
	}
	return choice, nil
}

func buildQuotaAccount(provider string, windows []domain.QuotaWindow, now time.Time) domain.QuotaAccount {
	byScope := make(map[string][]domain.QuotaWindow)
	for _, w := range windows {
		sc := strings.ToLower(strings.TrimSpace(w.Scope))
		byScope[sc] = append(byScope[sc], w)
	}
	if len(byScope) <= 1 {
		qMap := make(map[string]float64, len(windows))
		rMap := make(map[string]*time.Time, len(windows))
		for _, w := range windows {
			if w.Utilization != nil {
				qMap[w.WindowName] = *w.Utilization
				rMap[w.WindowName] = w.ResetsAt
			}
		}
		return domain.QuotaAccount{
			Provider: provider,
			Quotas:   qMap,
			Resets:   rMap,
			Now:      now,
		}
	}

	scopes := make(map[string]domain.QuotaAccount, len(byScope))
	for sc, list := range byScope {
		qMap := make(map[string]float64, len(list))
		rMap := make(map[string]*time.Time, len(list))
		for _, w := range list {
			if w.Utilization != nil {
				qMap[w.WindowName] = *w.Utilization
				rMap[w.WindowName] = w.ResetsAt
			}
		}
		scopes[sc] = domain.QuotaAccount{
			Provider: provider,
			Quotas:   qMap,
			Resets:   rMap,
			Now:      now,
		}
	}
	return domain.QuotaAccount{
		Provider: provider,
		Now:      now,
		Scopes:   scopes,
	}
}

func isValidCompatStatus(s string) bool {
	switch s {
	case domain.CompatStatusSupported, domain.CompatStatusUntestedNewer, domain.CompatStatusUnsupportedOlder, domain.CompatStatusUnknown:
		return true
	default:
		return false
	}
}
