package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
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
	tx          ports.TxManager
	repo        ports.OrchestrationRepository
	machines    ports.MachineRepository
	sessions    ports.SessionRepository
	messaging   *MessagingService
	content     *ContentService
	bus         ports.EventBus
	ephemeral   ports.EphemeralStore
	clock       ports.Clock
	quotaSlots  *quotaReadSlots
	secretKeys  *domain.SecretKeyRing
	conductRepo ports.ConductRepository
	incidents   *IncidentService
	logger      *slog.Logger

	permissionWaitThreshold *time.Duration

	autoMu           sync.Mutex
	autoRefusalUntil map[int64]time.Time
	autoGlobalLast   time.Time

	reconnectCodeMu sync.Mutex
	reconnectCodes  map[string]string
}

// SetContentService attaches an optional ContentService so LaunchSession can
// attach existing documents (--doc) to the target or newly created thread.
func (s *OrchestrationService) SetContentService(c *ContentService) {
	s.content = c
}

// SetEphemeralStore attaches an optional EphemeralStore for live session presence updates.
func (s *OrchestrationService) SetEphemeralStore(ephemeral ports.EphemeralStore) {
	s.ephemeral = ephemeral
}

// SetSecretKeys attaches the AEAD key ring used to decrypt human-to-agent
// secrets at delivery time. Without it, secrets are served masked.
func (s *OrchestrationService) SetSecretKeys(ring domain.SecretKeyRing) {
	s.secretKeys = &ring
}

// SetConductRepository attaches the optional persistence adapter used to
// record handoff conduct reminders, follow-ups, and guardrail refusals.
func (s *OrchestrationService) SetConductRepository(repo ports.ConductRepository) {
	s.conductRepo = repo
}

// SetIncidentService attaches an optional IncidentService so session metrics
// can record launch config drift incidents.
func (s *OrchestrationService) SetIncidentService(incidents *IncidentService) {
	s.incidents = incidents
}

// SetLogger attaches an optional structured logger for best-effort telemetry warnings.
func (s *OrchestrationService) SetLogger(logger *slog.Logger) {
	s.logger = logger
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
	ThreadID       int64
	OriginThreadID int64
	NewThread      *NewThreadSpec
	Machine        string
	Tool           string
	Model          string
	Level          string
	Role           string
	Brief          string
	Repo           string
	CWD            string
	Reasoning      string
	Isolation      string
	Confirm        bool
	AvailabilityID *int64
	DocIDs         []int64
	DocReadOnly    bool
	// ApprovedBy is the id of the human message approving a max-tier launch
	// requested by an agent (--approved-by); 0 when none is cited.
	ApprovedBy int64
	// Because is the agent's sentence saying why it imposes a tool, a model or an effort
	// (--because); not verified, shown on the line announcing the session.
	Because string
	// OutputSchema activates ephemeral task worker mode when non-empty (agents only).
	OutputSchema json.RawMessage
}

// LaunchSessionResult holds the created launch action and optional newly opened thread.
type LaunchSessionResult struct {
	Action         domain.Action
	ThreadID       int64
	BriefMessageID *int64
	ChosenTool     string
	ChosenModel    string
	ChosenEffort   string
	Rank           int
	// LevelFallback is set when the requested level could not be served.
	LevelFallback *domain.LevelFallback
	// Warning is what the data marks say of the thread the session joins, "" for nothing.
	Warning      string
	AttachedDocs []domain.AttachedDocSummary
	TaskContract *domain.TaskContract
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

// InstallationAccountInput describes one account bound to an installation
// in PUT /api/v3/connector/installations (accounts[]).
type InstallationAccountInput struct {
	Provider       string
	AccountKey     string
	AccountLabel   string
	AccountType    string
	BillingTier    string
	Models         []any
	MaxSlots       *int
	AvailableSlots *int
	Available      *bool
	Status         string
	Warm           *bool
}

// InstallationItemInput describes a single installed tool reported by a connector.
type InstallationItemInput struct {
	Tool             string
	Version          string
	Provider         string
	AccountKey       string
	AccountLabel     string
	AccountType      string
	Accounts         []InstallationAccountInput
	Capabilities     map[string]any
	TestedMinVersion string
	TestedMaxVersion string
	CompatStatus     string
}

// QuotaItemInput describes a single quota window reading reported by a connector.
type QuotaItemInput struct {
	Provider     string
	AccountKey   string
	AccountLabel string
	Scope        string
	WindowName   string
	Utilization  *float64
	ResetsAt     *time.Time
	MeasuredAt   *time.Time
	Source       string
	Reliability  string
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

// ScopeFillingView says how full a single quota scope is (nil without a reading).
type ScopeFillingView struct {
	Filling   *float64
	Saturated bool
}

// ModelSelectionLevelView summarizes the arbiter's choice for one level.
type ModelSelectionLevelView struct {
	Rank        int
	Slug        string
	Role        string
	Choice      *domain.ArbitrationChoice
	Fallback    *domain.ArbitrationChoice
	Saturated   bool
	Explanation string
	Candidates  []domain.LevelCandidate
}

// LevelOverrideInput carries one operator override item for
// PUT /api/v3/ui/model-selection/levels. When Rank is nil, any existing
// override for (Tool, Provider, ModelID) is removed (reset to catalog default).
type LevelOverrideInput struct {
	Tool     string
	Provider string
	ModelID  string
	Rank     *int
}

// ToolAccountView pairs a tool account with its quotas, installations, and how full it is
// (nil without a reading).
type ToolAccountView struct {
	Account        domain.ToolAccount
	Quotas         []domain.QuotaWindow
	Installations  []domain.Installation
	Filling        *float64
	Saturated      bool
	ActiveSessions int
	IdleSessions   int
	Scopes         map[string]ScopeFillingView
	State          domain.AccountCreditState
}

// ModelSelectionView is the response model for GET /api/v3/ui/model-selection.
type ModelSelectionView struct {
	AutoSwitchOnUnavailable bool
	Accounts                []ToolAccountView
	Levels                  []ModelSelectionLevelView
	Overrides               []domain.UserLevelOverride
	EvaluatedAt             time.Time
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

// checkMaxLevelApproval applies the max-tier guardrail to a launch or a
// handoff whose ranks are given (requested level, final model; 0 when
// absent). It returns the cited approval message id, to record and consume
// with the action, when the guardrail applied and passed; 0 when it did not
// apply. unknownModel names a final model nobody ranks, for the refusal.
func (s *OrchestrationService) checkMaxLevelApproval(ctx context.Context, actor domain.Actor, approvedBy int64, unknownModel string, ranks ...int) (int64, error) {
	if !domain.RequiresMaxLevelApproval(actor, ranks...) {
		return 0, nil
	}
	now := s.clock.Now().UTC()
	if approvedBy <= 0 {
		ref := domain.CheckLevelPermission(actor, domain.MaxRank, nil, now)
		if ref != nil && unknownModel != "" {
			ref.Why = fmt.Sprintf("Model %s has no known level, so Agora treats it as 'max', which is reserved for an explicit request from the human.", unknownModel)
			ref.WhatToDo = "Launch again with --approved-by <id of the message where the human asks for it>, ask the human to give this model a level in the level settings, or choose a ranked model."
		}
		return 0, ref
	}
	approval := domain.LaunchApproval{MessageID: approvedBy}
	if repo, ok := s.repo.(ports.LaunchApprovalRepository); ok && actor.AgentID > 0 {
		var sid *int64
		if actor.SessionID > 0 {
			v := actor.SessionID
			sid = &v
		}
		loaded, err := repo.GetLaunchApproval(ctx, approvedBy, actor.AgentID, sid)
		if err != nil {
			return 0, err
		}
		approval = loaded
	}
	if ref := domain.CheckLevelPermission(actor, domain.MaxRank, &approval, now); ref != nil {
		return 0, ref
	}
	return approvedBy, nil
}

// consumeMaxLevelApproval spends the approval message inside the transaction
// that records the launch or the handoff: a second use of the same message
// is refused with 409 approval_already_used and rolls the write back.
func (s *OrchestrationService) consumeMaxLevelApproval(ctx context.Context, actor domain.Actor, approvedBy int64, purpose string, actionID, handoffID *int64) error {
	if approvedBy <= 0 {
		return nil
	}
	repo, ok := s.repo.(ports.LaunchApprovalRepository)
	if !ok {
		return nil
	}
	var agentID, sessionID *int64
	if actor.AgentID > 0 {
		v := actor.AgentID
		agentID = &v
	}
	if actor.SessionID > 0 {
		v := actor.SessionID
		sessionID = &v
	}
	spent, err := repo.ConsumeLaunchApproval(ctx, approvedBy, purpose, actionID, handoffID, agentID, sessionID, s.clock.Now().UTC())
	if err != nil {
		return err
	}
	if !spent {
		return domain.ApprovalAlreadyUsed(approvedBy)
	}
	return nil
}

// levelOverridesOf returns the owner's per-model level settings, empty when
// unavailable.
func (s *OrchestrationService) levelOverridesOf(ctx context.Context, ownerUserID int64) []domain.UserLevelOverride {
	if levelRepo, ok := s.repo.(ports.OrchestrationLevelRepository); ok && ownerUserID > 0 {
		if ovs, err := levelRepo.ListUserLevelOverrides(ctx, ownerUserID); err == nil {
			return ovs
		}
	}
	return nil
}

// guardedModelRank is the rank the max-tier guardrail gives the model that
// will really run: the explicit or arbitrated model, else the default the
// installation declares for itself, ranked with the owner's level settings.
// It also returns that model when nobody ranks it. An effort with its own level
// settings is ranked by them.
func guardedModelRank(tool, model, effort string, inst *domain.Installation, overrides []domain.UserLevelOverride) (int, string) {
	final := strings.TrimSpace(model)
	if final == "" && inst != nil {
		final = declaredDefaultModel(inst.Capabilities)
	}
	if r, ok := domain.EffortVariantRank(tool, final, effort, overrides); ok {
		return r, ""
	}
	rank := domain.GuardModelRank(tool, final, overrides)
	if _, known := domain.EffectiveModelRank(tool, final, overrides); !known && rank == domain.MaxRank {
		return rank, final
	}
	return rank, ""
}

// declaredDefaultModel returns the model an installation marks as its own
// default in its declared catalog ({"id": ..., "default": true}), or "".
func declaredDefaultModel(rawCaps []byte) string {
	if len(rawCaps) == 0 {
		return ""
	}
	var capDoc struct {
		Models []json.RawMessage `json:"models"`
	}
	if json.Unmarshal(rawCaps, &capDoc) != nil {
		return ""
	}
	for _, raw := range capDoc.Models {
		var obj struct {
			ID      string `json:"id"`
			Default bool   `json:"default"`
		}
		if json.Unmarshal(raw, &obj) == nil && obj.Default {
			return strings.TrimSpace(obj.ID)
		}
	}
	return ""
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
			"Authenticate as an agent session or human operator.",
		)
	}

	var taskContract *domain.TaskContract
	if domain.HasJSONValue(in.OutputSchema) {
		if actor.Kind != domain.ActorSession {
			return LaunchSessionResult{}, domain.Forbidden(
				domain.CodeTaskContractAgentOnly,
				"Ephemeral task contracts (output_schema) can only be requested by an agent session.",
				"Authenticate as an active agent session (X-Agora-Session) on POST /api/v3/sessions/spawn.",
			)
		}
		tc, ref := domain.ParseTaskContractFromOutputSchema(in.OutputSchema)
		if ref != nil {
			return LaunchSessionResult{}, ref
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
			return LaunchSessionResult{}, err
		}
		if team {
			originThreadID = 0
		}
	}

	targetThreadWritable := false
	inTeamThread := false
	machineName := strings.TrimSpace(in.Machine)
	if machineName == "" {
		machineName = actor.MachineName
	}
	// Before anything is read about the target machine, or posted anywhere.
	if ref := domain.CheckLaunchScope(actor, machineName); ref != nil {
		return LaunchSessionResult{}, ref
	}
	rawTool := strings.TrimSpace(in.Tool)
	normalizedTool := domain.NormalizeToolAlias(rawTool)
	chosenTool := normalizedTool
	chosenModel := strings.TrimSpace(in.Model)

	refuse := func(ref *domain.Refusal) (LaunchSessionResult, error) {
		var notifyTarget int64
		if targetThreadWritable && in.ThreadID > 0 {
			notifyTarget = in.ThreadID
		}
		s.notifySpawnRefusal(ctx, notifyTarget, originThreadID, strings.TrimSpace(in.Role), machineName, chosenTool, chosenModel, ref.Why)
		return LaunchSessionResult{}, ref
	}

	// Liaison sessions holding a team availability cannot spawn new sessions.
	if actor.Kind == domain.ActorSession && actor.SessionID > 0 {
		if authzRepo, ok := s.repo.(ports.OrchestrationAuthzRepository); ok {
			isLiaison, err := authzRepo.IsLiaisonSession(ctx, actor.SessionID)
			if err != nil {
				return LaunchSessionResult{}, err
			}
			if isLiaison {
				return refuse(domain.Forbidden(
					domain.CodeLiaisonCannotLaunch,
					"Liaison sessions cannot launch new sessions.",
					"Work within your team threads or ask the owner to launch a session.",
				))
			}
		}
	}

	// Enforce thread scope, archive state, and participant membership before
	// mutating any state or creating a new thread.
	if in.ThreadID > 0 && s.messaging != nil {
		th, err := s.messaging.repo.GetThread(ctx, in.ThreadID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return refuse(domain.NotFound(
					apiv3.CodeNotFound,
					fmt.Sprintf("Thread %d was not found.", in.ThreadID),
					"Verify the thread identifier.",
				))
			}
			return LaunchSessionResult{}, err
		}
		if th.State == domain.ThreadStateArchived {
			return refuse(domain.Conflict(
				apiv3.CodeThreadArchived,
				"Cannot launch a session into an archived thread (read-only).",
				"Choose an open personal thread or create a new thread.",
			))
		}
		if th.Scope == domain.ThreadScopeTeam || (th.TeamID != nil && *th.TeamID > 0) {
			inTeamThread = true
			isMember := false
			if th.TeamID != nil {
				if isMember, err = s.messaging.repo.IsTeamMember(ctx, *th.TeamID, actor.UserID); err != nil {
					return LaunchSessionResult{}, err
				}
			}
			if ref := domain.CheckTeamThreadLaunch(actor, th, isMember); ref != nil {
				return refuse(ref)
			}
		}
		if actor.Kind == domain.ActorSession && actor.AgentID > 0 {
			sid := actor.SessionID
			_, hasSess, err := s.messaging.repo.FindParticipant(ctx, in.ThreadID, actor.AgentID, &sid)
			if err != nil {
				return LaunchSessionResult{}, err
			}
			hasAgent := false
			if !hasSess {
				_, hasAgent, err = s.messaging.repo.FindParticipant(ctx, in.ThreadID, actor.AgentID, nil)
				if err != nil {
					return LaunchSessionResult{}, err
				}
			}
			if !hasSess && !hasAgent {
				return refuse(domain.Forbidden(
					apiv3.CodeNotParticipant,
					fmt.Sprintf("Only participants of thread %d can launch a session there.", in.ThreadID),
					"Ask a thread participant to launch the session.",
				))
			}
		}
		targetThreadWritable = !inTeamThread
	} else if in.ThreadID > 0 {
		targetThreadWritable = true
	} else if in.ThreadID == 0 && in.NewThread != nil && in.NewThread.TeamID != nil && *in.NewThread.TeamID > 0 {
		return refuse(domain.Conflict(
			domain.CodeTeamThreadLaunch,
			"A session launch cannot create a team thread.",
			"Launch into a personal thread instead.",
		))
	}

	rank, ref := domain.ParseLevel(in.Level)
	if ref != nil {
		return refuse(ref)
	}
	if ref := domain.CheckLevelWithoutExplicitChoice(in.Level, rawTool, chosenModel); ref != nil {
		return refuse(ref)
	}
	// An agent's pre-flight: a plain 409 before anything is created or posted.
	if ref := domain.CheckSpawnChoice(actor, in.AvailabilityID != nil && *in.AvailabilityID > 0,
		in.Level, rawTool, chosenModel, in.Reasoning, in.Because, in.ApprovedBy); ref != nil {
		return LaunchSessionResult{}, ref
	}
	// An explicit max level is refused before any arbitration; the model
	// that will really run is judged once resolved, below.
	if _, permErr := s.checkMaxLevelApproval(ctx, actor, in.ApprovedBy, "", rank); permErr != nil {
		var permRef *domain.Refusal
		if errors.As(permErr, &permRef) {
			return refuse(permRef)
		}
		return LaunchSessionResult{}, permErr
	}

	if machineName == "" {
		return refuse(domain.InvalidInput(
			apiv3.CodeMachineRequired,
			"Target machine is required to launch a session.",
			"Specify 'machine' in the launch payload.",
			apiv3.FieldProblem{Name: "machine", Problem: "required"},
		))
	}

	ownerUserID := actor.UserID
	mach, err := s.machines.GetMachineByOwnerAndName(ctx, ownerUserID, machineName)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return refuse(domain.NotFound(
				apiv3.CodeNoMachine,
				fmt.Sprintf("Machine %q was not found.", machineName),
				"Verify the machine name and enrollment status.",
			))
		}
		return LaunchSessionResult{}, fmt.Errorf("lookup target machine %q: %w", machineName, err)
	}
	machineName = mach.Name
	if mach.RetiredAt != nil {
		return refuse(domain.Conflict(
			apiv3.CodeMachineRetired,
			fmt.Sprintf("Machine %q is retired and cannot launch sessions.", mach.Name),
			"Choose an active machine.",
		))
	}

	installations, err := s.repo.ListInstallationsByMachine(ctx, mach.ID)
	if err != nil {
		return LaunchSessionResult{}, fmt.Errorf("list installations for machine %d: %w", mach.ID, err)
	}
	// A failed guard read refuses.
	choices, err := s.repo.ListInventoryChoicesByMachine(ctx, mach.ID)
	if err != nil {
		return LaunchSessionResult{}, fmt.Errorf("list inventory choices for machine %d: %w", mach.ID, err)
	}
	declaredInstallations, availableInstallations, availableTools := filterAvailableInstallations(installations, choices)
	ownerAccounts, err := s.repo.ListToolAccountsByOwner(ctx, ownerUserID)
	if err != nil {
		return LaunchSessionResult{}, fmt.Errorf("list tool accounts for owner %d: %w", ownerUserID, err)
	}
	// Automatic picks never see an installation of a suspended account; an explicit
	// tool or model aimed at one is refused below with a 409.
	unsuspendedInstallations := domain.WithoutSuspendedInstallations(availableInstallations, ownerAccounts)

	var targetInstID *int64
	var targetAccountID *int64
	var chosenProvider string

	if rawTool != "" && len(declaredInstallations) > 0 {
		matched := matchInstalledTool(rawTool, normalizedTool, unsuspendedInstallations)
		if matched == nil {
			// The tool is only served here by a suspended account.
			if inst := matchInstalledTool(rawTool, normalizedTool, availableInstallations); inst != nil {
				if ref := domain.CheckInstallationNotSuspended(*inst, ownerAccounts); ref != nil {
					return refuse(ref)
				}
			}
			why := fmt.Sprintf("Tool %q is not served by machine %q (no available tools).", chosenTool, mach.Name)
			whatToDo := fmt.Sprintf("Verify tool installations and exclusions on machine %q.", mach.Name)
			if len(availableTools) > 0 {
				availList := strings.Join(availableTools, ", ")
				why = fmt.Sprintf("Tool %q is not served by machine %q (available: %s).", chosenTool, mach.Name, availList)
				whatToDo = fmt.Sprintf("Choose one of the available tools on %s: %s.", mach.Name, availList)
			}
			return refuse(domain.InvalidInput(
				apiv3.CodeInvalidField,
				why,
				whatToDo,
				apiv3.FieldProblem{Name: "tool", Problem: "not served by target machine"},
			))
		}
		chosenTool = matched.Tool
		id := matched.ID
		targetInstID = &id
		targetAccountID = matched.ToolAccountID
	}

	// Pre-resolve target repository/folder and ZDR requirement before
	// arbitration or new-thread creation so refusals leave no orphan threads.
	resolvedRepo := strings.TrimSpace(in.Repo)
	resolvedCWD := strings.TrimSpace(in.CWD)
	if resolvedCWD == "" && resolvedRepo != "" {
		resolvedRepo, resolvedCWD = resolveLaunchRepository(resolvedRepo, installations, targetInstID, choices)
	}
	// The owner's data marks (#211): on a client project they decide alone, in place of
	// the ZDR requirement of the repository.
	project, err := s.launchProjectMarks(ctx, ownerUserID, mach.ID, resolvedRepo, resolvedCWD, installations)
	if err != nil {
		return LaunchSessionResult{}, err
	}
	zdrRequired := !project.ClientZDR && domain.LaunchRequiresZDR(resolvedRepo, resolvedCWD, installations, choices)
	usableInstallations := domain.InstallationsForProject(unsuspendedInstallations, ownerAccounts, project)

	if rank == 0 && chosenTool == "" && chosenModel == "" {
		rank = domain.StandardRank
	}

	if len(declaredInstallations) > 0 && len(availableInstallations) == 0 {
		return refuse(domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("No confirmed spawnable tools are available on machine %q.", mach.Name),
			fmt.Sprintf("Confirm at least one installed tool on %s in the Machines view.", mach.Name),
			apiv3.FieldProblem{Name: "tool", Problem: "no confirmed tool available on target machine"},
		))
	}

	// When a model is specified without a tool, match it against declared
	// installation catalogs first (and then the tool the grid lists it under) so we
	// never pair a model with an unrelated tool.
	if chosenTool == "" && chosenModel != "" && len(availableInstallations) > 0 {
		matchedInst, resolvedID := matchInstallationByModel(chosenModel, usableInstallations, ownerAccounts, zdrRequired)
		if matchedInst == nil {
			// The model is only served by a subscription this project may not run on.
			if inst, _ := matchInstallationByModel(chosenModel, unsuspendedInstallations, ownerAccounts, zdrRequired); inst != nil {
				if ref := domain.CheckProjectTool(project, inst.Tool, unsuspendedInstallations, ownerAccounts); ref != nil {
					return refuse(ref)
				}
				if ref := domain.CheckProjectModel(project, inst.Tool, chosenModel, unsuspendedInstallations, ownerAccounts); ref != nil {
					return refuse(ref)
				}
			}
			// The model is only served by a suspended account: refuse rather than
			// report it as unknown.
			if inst, _ := matchInstallationByModel(chosenModel, availableInstallations, ownerAccounts, zdrRequired); inst != nil {
				if ref := domain.CheckInstallationNotSuspended(*inst, ownerAccounts); ref != nil {
					return refuse(ref)
				}
			}
		}
		if matchedInst != nil {
			chosenTool = matchedInst.Tool
			id := matchedInst.ID
			targetInstID = &id
			targetAccountID = matchedInst.ToolAccountID
			if resolvedID != "" {
				chosenModel = resolvedID
			}
		} else if anyInstallationDeclaresModels(availableInstallations) {
			return refuse(domain.InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("model %s is not in any available tool catalog on machine %s", chosenModel, mach.Name),
				fmt.Sprintf("Choose a model declared by an available tool on %s, or omit 'model' for automatic selection.", mach.Name),
				apiv3.FieldProblem{Name: "model", Problem: "not in any tool catalog"},
			))
		}
	}

	// An explicit effort wins over the one the arbitrated model asks for.
	chosenEffort := strings.TrimSpace(in.Reasoning)
	levelReason := ""
	if chosenEffort != "" {
		levelReason = "effort " + chosenEffort + " was asked"
	}
	if chosenTool == "" && len(unsuspendedInstallations) > 0 && len(usableInstallations) == 0 {
		return refuse(domain.NoToolForProject(project, mach.Name))
	}
	if chosenTool == "" && chosenModel == "" && rank > 0 && len(availableInstallations) > 0 {
		var choice *domain.ArbitrationChoice
		var err error
		if project.ClientZDR {
			choice, err = s.pickForClient(ctx, clientPick{
				OwnerUserID: ownerUserID, Rank: rank, Installations: usableInstallations, Kind: "spawn", Project: project,
			})
		} else {
			choice, err = s.arbitrateForRank(ctx, ownerUserID, rank, usableInstallations, project, zdrRequired, "spawn")
		}
		if ref := asRefusal(err); ref != nil {
			return refuse(ref)
		}
		if err != nil {
			return LaunchSessionResult{}, err
		}
		if choice != nil {
			chosenTool = choice.Model.Tool
			chosenModel = choice.Model.ID
			chosenProvider = strings.ToLower(strings.TrimSpace(choice.Model.Account))
			if chosenEffort == "" {
				chosenEffort = choice.Model.Effort
			}
			if choice.Unavailable != "" {
				levelReason = choice.Unavailable
			}
		}
	}

	if targetInstID == nil {
		for _, inst := range usableInstallations {
			if chosenTool != "" && strings.EqualFold(inst.Tool, chosenTool) {
				id := inst.ID
				targetInstID = &id
				targetAccountID = resolveTargetAccountID(inst, chosenProvider, ownerAccounts)
				break
			}
		}
	} else if chosenProvider != "" {
		if targetInst := findInstallationByIDOrTool(availableInstallations, targetInstID, chosenTool); targetInst != nil {
			targetAccountID = resolveTargetAccountID(*targetInst, chosenProvider, ownerAccounts)
		}
	}
	if targetInstID == nil && len(usableInstallations) > 0 && chosenTool == "" {
		quotas, err := s.repo.ListQuotasByOwner(ctx, ownerUserID)
		if err != nil {
			return LaunchSessionResult{}, err
		}
		keptOut := domain.UnknownFillings(ownerAccounts, quotas, s.clock.Now().UTC())
		if project.NoProject {
			maps.Copy(keptOut, domain.SupervisedProviders(ownerAccounts))
		}
		pickIdx := domain.FirstPickable(usableInstallations, ownerAccounts, keptOut, zdrRequired)
		if pickIdx < 0 {
			return refuse(domain.NothingPickable(mach.Name))
		}
		id := usableInstallations[pickIdx].ID
		targetInstID = &id
		targetAccountID = usableInstallations[pickIdx].ToolAccountID
		chosenTool = usableInstallations[pickIdx].Tool
	}
	// Final word on the resolved tool, whichever path chose it (explicit, by model,
	// arbitrated or picked): a suspended provider is never launched.
	if chosenTool != "" {
		if ref := domain.CheckToolNotSuspended(chosenTool, availableInstallations, ownerAccounts); ref != nil {
			return refuse(ref)
		}
	}
	if chosenTool == "" && len(availableInstallations) > 0 && len(unsuspendedInstallations) == 0 {
		return refuse(domain.AllAccountsSuspendedRefusal(mach.Name))
	}
	if chosenTool == "" {
		return refuse(domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("No spawnable tool could be selected on machine %q.", mach.Name),
			fmt.Sprintf("Declare and confirm a tool on %s or specify 'tool' explicitly.", mach.Name),
			apiv3.FieldProblem{Name: "tool", Problem: "required"},
		))
	}

	if ref := domain.CheckProjectTool(project, chosenTool, availableInstallations, ownerAccounts); ref != nil {
		return refuse(ref)
	}
	if !project.ClientZDR && domain.IsToolOwnPick(chosenModel) {
		// "auto" and "default" leave the pick to the tool: Agora picks instead (a client
		// project refuses them below, as it always did).
		chosenModel = ""
	}
	if chosenModel == "" && domain.NeedsZDRModel(project, chosenTool, chosenModel, availableInstallations, ownerAccounts) {
		pickRank := rank
		if pickRank == 0 {
			pickRank = domain.StandardRank
		}
		choice, err := s.pickForClient(ctx, clientPick{
			OwnerUserID: ownerUserID, Rank: pickRank, Installations: installationsOfTool(availableInstallations, chosenTool),
			Kind: "spawn", Project: project, ToolNamed: true,
		})
		if ref := asRefusal(err); ref != nil {
			return refuse(ref)
		}
		if err != nil {
			return LaunchSessionResult{}, err
		}
		chosenModel = choice.Model.ID
		if p := strings.ToLower(strings.TrimSpace(choice.Model.Account)); p != "" {
			chosenProvider = p
			if targetInst := findInstallationByIDOrTool(availableInstallations, targetInstID, chosenTool); targetInst != nil {
				targetAccountID = resolveTargetAccountID(*targetInst, chosenProvider, ownerAccounts)
			}
		}
		if choice.Unavailable != "" {
			levelReason = choice.Unavailable
		}
	} else if toolInsts := installationsOfTool(usableInstallations, chosenTool); chosenModel == "" && toolDeclaresModels(toolInsts) {
		// A tool named without a model never runs on its own default, which may be a max
		// model: Agora picks among the models of that tool, at the level asked or standard.
		pickRank := rank
		if pickRank == 0 {
			pickRank = domain.StandardRank
		}
		choice, err := s.arbitrateForTool(ctx, ownerUserID, pickRank, toolInsts, project, zdrRequired, "spawn")
		if err != nil {
			return LaunchSessionResult{}, err
		}
		// No model Agora may pick (none, or only a max one nobody asked for): the tool keeps
		// its own choice, and the max-tier guardrail below judges it as before.
		if choice != nil && (choice.Model.Rank < domain.MaxRank || pickRank >= domain.MaxRank) {
			chosenModel = choice.Model.ID
			if p := strings.ToLower(strings.TrimSpace(choice.Model.Account)); p != "" {
				chosenProvider = p
				if targetInst := findInstallationByIDOrTool(availableInstallations, targetInstID, chosenTool); targetInst != nil {
					targetAccountID = resolveTargetAccountID(*targetInst, chosenProvider, ownerAccounts)
				}
			}
			if chosenEffort == "" {
				chosenEffort = choice.Model.Effort
			}
			if choice.Unavailable != "" {
				levelReason = choice.Unavailable
			}
		}
	}

	// Deterministic pre-flight catalog check: when the target installation
	// declared a non-empty model catalog, refuse any model outside it before
	// queuing the spawn action.
	if chosenModel != "" {
		if targetInst := findInstallationByIDOrTool(availableInstallations, targetInstID, chosenTool); targetInst != nil {
			if declared := buildDeclaredModelMap(targetInst.Capabilities); len(declared) > 0 {
				resolvedID, ok := matchDeclaredModel(declared, chosenModel)
				if !ok {
					return refuse(domain.InvalidInput(
						apiv3.CodeInvalidField,
						fmt.Sprintf("model %s is not in tool %s catalog on machine %s", chosenModel, chosenTool, mach.Name),
						fmt.Sprintf("Choose a model declared by %s on %s, or omit 'model' for automatic selection.", chosenTool, mach.Name),
						apiv3.FieldProblem{Name: "model", Problem: "not in tool catalog"},
					))
				}
				chosenModel = resolvedID
			}
		}
	}

	if ref := domain.CheckProjectModel(project, chosenTool, chosenModel, availableInstallations, ownerAccounts); ref != nil {
		return refuse(ref)
	}

	// Max-tier guardrail on the final model (explicit, arbitrated, or the
	// installation's declared default), ranked with the owner's settings.
	levelOverrides := s.levelOverridesOf(ctx, ownerUserID)
	var levelFallback *domain.LevelFallback
	if strings.TrimSpace(in.Level) != "" {
		levelFallback = domain.NewLevelFallback(rank, chosenTool, chosenModel, chosenEffort, levelOverrides, levelReason)
	}
	finalModelRank, unknownModel := guardedModelRank(chosenTool, chosenModel, chosenEffort,
		findInstallationByIDOrTool(availableInstallations, targetInstID, chosenTool), levelOverrides)
	approvedBy, permErr := s.checkMaxLevelApproval(ctx, actor, in.ApprovedBy, unknownModel, rank, finalModelRank)
	if permErr != nil {
		var permRef *domain.Refusal
		if errors.As(permErr, &permRef) {
			return refuse(permRef)
		}
		return LaunchSessionResult{}, permErr
	}

	if isoRef := domain.CheckIsolationSupported(chosenTool, in.Isolation); isoRef != nil {
		return refuse(isoRef)
	}

	// Re-resolve repository with the finalized target installation, then
	// enforce ZDR and repository approval guards before any write.
	if strings.TrimSpace(in.CWD) == "" && strings.TrimSpace(in.Repo) != "" {
		resolvedRepo, resolvedCWD = resolveLaunchRepository(strings.TrimSpace(in.Repo), installations, targetInstID, choices)
	}
	if !project.ClientZDR {
		if zdrRef := domain.CheckToolZDRAllowed(chosenTool, resolvedRepo, resolvedCWD, installations, ownerAccounts, choices); zdrRef != nil {
			return refuse(zdrRef)
		}
	}
	warning, err := s.launchThreadWarning(ctx, ownerUserID, domain.ThreadSession{
		ThreadID: in.ThreadID, MachineID: mach.ID, Tool: chosenTool, Model: chosenModel, ClientZDR: project.ClientZDR,
	})
	if err != nil {
		return LaunchSessionResult{}, err
	}
	if errRef := checkRepositoryApproval(actor, mach.ID, mach.Name, chosenTool, resolvedRepo, resolvedCWD, installations, choices); errRef != nil {
		return refuse(errRef)
	}
	threadID := in.ThreadID
	newThreadSubject := ""
	var attachedDocs []domain.AttachedDocSummary
	attachDocsInTx := func(txCtx context.Context, tid int64) error {
		if len(in.DocIDs) == 0 {
			return nil
		}
		if s.content == nil {
			return fmt.Errorf("content service is required to attach documents during spawn")
		}
		accessMode := domain.DeckAccessModeEdit
		if in.DocReadOnly {
			accessMode = domain.DeckAccessModeRead
		}
		seen := make(map[int64]struct{}, len(in.DocIDs))
		for _, docID := range in.DocIDs {
			if docID <= 0 {
				return domain.InvalidInput(
					apiv3.CodeInvalidField,
					"Document IDs must be positive integers.",
					"Provide valid document IDs in doc_ids.",
					apiv3.FieldProblem{Name: "doc_ids", Problem: "must contain positive integers"},
				)
			}
			if _, dup := seen[docID]; dup {
				continue
			}
			seen[docID] = struct{}{}
			res, err := s.content.AttachDeckInTx(txCtx, actor, tid, docID, AttachDeckOptions{AccessMode: accessMode})
			if err != nil {
				return err
			}
			attachedDocs = append(attachedDocs, domain.AttachedDocSummary{
				ID:         res.DeckID,
				Title:      res.Title,
				AccessMode: res.EffectiveAccessMode,
			})
		}
		return nil
	}
	docsAttachedDuringCreate := false
	if threadID == 0 && in.NewThread != nil {
		subject := strings.TrimSpace(in.NewThread.Subject)
		if subject == "" {
			subject = "Session launch"
		}
		newThreadSubject = subject
		if len(in.NewThread.Participants) > 0 && s.messaging != nil {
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
				return LaunchSessionResult{}, err
			}
			threadID = created.ID
			docsAttachedDuringCreate = true
			if len(in.DocIDs) > 0 && s.content != nil {
				if decks, dErr := s.content.ListDecks(ctx, actor, threadID, false, len(in.DocIDs)+20); dErr == nil {
					for _, dk := range decks {
						attachedDocs = append(attachedDocs, domain.AttachedDocSummary{
							ID:         dk.ID,
							Title:      dk.Title,
							AccessMode: domain.EffectiveDeckAccessMode(dk.IsOrigin, dk.AccessMode, dk.OriginHasActiveGateway),
						})
					}
				}
			}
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
				if txErr != nil {
					return txErr
				}
				return attachDocsInTx(txCtx, tid)
			}); err != nil {
				return LaunchSessionResult{}, err
			}
			threadID = tid
			docsAttachedDuringCreate = true
		}
	}
	if len(in.DocIDs) > 0 && threadID <= 0 {
		return LaunchSessionResult{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Attaching documents on launch requires a target thread or new_thread.",
			"Provide thread_id or new_thread alongside doc_ids.",
			apiv3.FieldProblem{Name: "doc_ids", Problem: "requires a target thread"},
		)
	}

	now := s.clock.Now().UTC()
	var (
		createdAction domain.Action
		briefMsgIDPtr *int64
	)
	briefText := strings.TrimSpace(in.Brief)
	instruction := briefText
	if inTeamThread {
		instruction = strings.TrimSpace(domain.TeamSessionNotice + "\n\n" + briefText)
	}

	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		if !docsAttachedDuringCreate && threadID > 0 && len(in.DocIDs) > 0 {
			if err := attachDocsInTx(txCtx, threadID); err != nil {
				return err
			}
		}
		// In a team thread the brief goes to the session alone.
		if briefText != "" && threadID > 0 && !inTeamThread {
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
			"instruction": instruction,
			"repo":        resolvedRepo,
			"repository":  resolvedRepo,
			"cwd":         resolvedCWD,
			"folder":      resolvedCWD,
		}
		var resolvedAccount *domain.ToolAccount
		if targetAccountID != nil && *targetAccountID > 0 {
			for i := range ownerAccounts {
				if ownerAccounts[i].ID == *targetAccountID {
					resolvedAccount = &ownerAccounts[i]
					break
				}
			}
		}
		if chosenProvider == "" && resolvedAccount != nil {
			chosenProvider = strings.ToLower(strings.TrimSpace(resolvedAccount.Provider))
		}
		if chosenProvider != "" {
			paramsMap["provider"] = chosenProvider
		}
		if targetAccountID != nil && *targetAccountID > 0 {
			paramsMap["tool_account_id"] = *targetAccountID
		}
		if resolvedAccount != nil {
			if k := strings.TrimSpace(resolvedAccount.Key); k != "" {
				paramsMap["account_key"] = k
			}
			if t := strings.TrimSpace(resolvedAccount.Type); t != "" {
				paramsMap["account_type"] = t
			}
		}
		if newThreadSubject != "" {
			paramsMap["thread_subject"] = newThreadSubject
		}
		if briefMsgIDPtr != nil {
			paramsMap["brief_message_id"] = *briefMsgIDPtr
		}
		if chosenEffort != "" {
			paramsMap["reasoning"] = chosenEffort
		}
		if levelFallback != nil {
			paramsMap["level_fallback"] = levelFallback
		}
		if warning != "" {
			paramsMap["warning"] = warning
		}
		if iso := strings.TrimSpace(in.Isolation); iso != "" {
			paramsMap["isolation"] = iso
		}
		if threadID > 0 {
			paramsMap["thread_id"] = threadID
		}
		if inTeamThread {
			paramsMap[domain.ActionParamTeamThread] = true
		}
		if originThreadID > 0 {
			paramsMap["origin_thread_id"] = originThreadID
		}
		if in.AvailabilityID != nil && *in.AvailabilityID > 0 {
			paramsMap["availability_id"] = *in.AvailabilityID
		}
		if len(attachedDocs) > 0 {
			paramsMap["attached_docs"] = attachedDocs
		}
		if approvedBy > 0 {
			paramsMap["approved_by"] = approvedBy
		}
		if because := domain.OneLine(in.Because, domain.BecauseMaxRunes); because != "" && actor.Kind == domain.ActorSession {
			paramsMap["because"] = because
		}
		if taskContract != nil {
			paramsMap["task_contract"] = taskContract
		}
		paramsJSON, err := json.Marshal(paramsMap)
		if err != nil {
			return fmt.Errorf("marshal launch parameters: %w", err)
		}

		var originThread *int64
		if threadID > 0 {
			tid := threadID
			originThread = &tid
		} else if originThreadID > 0 {
			oid := originThreadID
			originThread = &oid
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
		if err != nil {
			return err
		}
		actionID := createdAction.ID
		return s.consumeMaxLevelApproval(txCtx, actor, approvedBy, "spawn", &actionID, nil)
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
		ChosenEffort:   chosenEffort,
		Rank:           rank,
		LevelFallback:  levelFallback,
		Warning:        warning,
		AttachedDocs:   attachedDocs,
		TaskContract:   taskContract,
	}, nil
}

// ConnectorActionsResult is the outcome of one GET /api/v3/connector/actions poll.
type ConnectorActionsResult struct {
	Actions []domain.Action
	// ConfigVersion is the version of the polling machine's own configuration
	// (see ConnectorConfigView.Version); empty when it could not be read.
	ConfigVersion string
}

// WaitConnectorActions implements event-driven long-polling for GET
// /api/v3/connector/actions. knownConfig is the configuration version the
// connector last read: the poll ends as soon as the machine's version differs
// from it, without waiting for an action.
func (s *OrchestrationService) WaitConnectorActions(ctx context.Context, actor domain.Actor, knownConfig string, wait time.Duration) (ConnectorActionsResult, error) {
	if actor.Kind != domain.ActorMachine || actor.MachineID <= 0 {
		return ConnectorActionsResult{}, domain.Forbidden(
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

	res, err := s.pollMachineActions(ctx, actor)
	if err != nil {
		return ConnectorActionsResult{}, err
	}
	if knownConfig == "" {
		// The connector holds no version to compare with: only a change made
		// during this poll wakes it, otherwise it would never wait.
		knownConfig = res.ConfigVersion
	}
	ready := func(r ConnectorActionsResult) bool {
		return len(r.Actions) > 0 || (r.ConfigVersion != "" && r.ConfigVersion != knownConfig)
	}
	if ready(res) || wait == 0 || s.bus == nil {
		return res, nil
	}

	sub, err := s.bus.Subscribe(ctx, actionChannel(actor.MachineID))
	if err != nil {
		return ConnectorActionsResult{}, fmt.Errorf("subscribe to machine action channel: %w", err)
	}
	defer func() { _ = sub.Close() }()

	// Re-check after subscribing to close the race window between initial claim and subscribe.
	res, err = s.pollMachineActions(ctx, actor)
	if err != nil || ready(res) {
		return res, err
	}

	timer := time.NewTimer(wait)
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			return res, nil
		case <-timer.C:
			return res, nil
		case _, ok := <-sub.Events():
			if !ok {
				return res, nil
			}
			res, err = s.pollMachineActions(ctx, actor)
			if err != nil || ready(res) {
				return res, err
			}
		}
	}
}

// pollMachineActions claims the machine's actions and reads its configuration
// version. Claimed actions are never lost to a failed version read: the version
// is then left empty and the next poll carries it.
func (s *OrchestrationService) pollMachineActions(ctx context.Context, actor domain.Actor) (ConnectorActionsResult, error) {
	actions, err := s.claimMachineActions(ctx, actor, 20)
	if err != nil {
		return ConnectorActionsResult{}, err
	}
	res := ConnectorActionsResult{Actions: actions}
	if choices, err := s.repo.ListInventoryChoicesByMachine(ctx, actor.MachineID); err == nil {
		res.ConfigVersion = connectorConfigVersion(choices)
	}
	return res, nil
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

	actions, err := s.claimMachineActions(ctx, actor, 20)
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

	actions, err = s.claimMachineActions(ctx, actor, 20)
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
		actions, err = s.claimMachineActions(ctx, actor, 20)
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
	type postedFailure struct {
		threadID int64
		msgID    int64
	}
	var (
		updated        domain.Action
		postedFailures []postedFailure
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
		// The machine confirmed the new effort: only now is it the session's.
		if updated.Type == domain.ActionTypeSessionEffortSet && updated.State == domain.ActionStateDone &&
			updated.TargetSessionID != nil && s.sessions != nil {
			var p struct {
				Reasoning string `json:"reasoning"`
			}
			if json.Unmarshal(updated.Parameters, &p) == nil && p.Reasoning != "" {
				if txErr = s.sessions.UpdateSessionReasoning(txCtx, *updated.TargetSessionID, p.Reasoning, now); txErr != nil {
					return txErr
				}
			}
		}
		// Echo spawn failures/rejections into the target and origin threads on
		// the first transition into a terminal failure state so callers and
		// humans see the failure live in context.
		if isSpawnActionType(updated.Type) &&
			(updated.State == domain.ActionStateFailed || updated.State == domain.ActionStateRejected) {
			targetTID, originTID := extractSpawnActionThreads(updated)
			notifyThreads := uniquePositiveThreadIDs(targetTID, originTID)
			if len(notifyThreads) > 0 {
				reason := extractActionFailureReason(in, payload)
				content, evData := formatSpawnFailureMessage(updated, reason)
				for _, tid := range notifyThreads {
					mid, pErr := s.repo.PostThreadSystemMessage(txCtx, tid, content, "launch_failed", evData, now)
					if pErr != nil {
						return pErr
					}
					if mid > 0 {
						postedFailures = append(postedFailures, postedFailure{threadID: tid, msgID: mid})
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return domain.Action{}, err
	}

	for _, pf := range postedFailures {
		wakeupPayload := map[string]any{
			"thread_id":  pf.threadID,
			"message_id": pf.msgID,
			"action_id":  updated.ID,
			"event":      "launch_failed",
			"state":      updated.State,
		}
		if s.messaging != nil {
			s.messaging.PublishThreadWakeup(ctx, pf.threadID, "message_created", wakeupPayload, now)
		} else if s.bus != nil {
			if raw, mErr := json.Marshal(wakeupPayload); mErr == nil {
				ch := fmt.Sprintf("thread_%d", pf.threadID)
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

func isInstallationNotSpawnable(inst domain.Installation, toolChoices map[string]string) bool {
	rawLower := strings.ToLower(strings.TrimSpace(inst.Tool))
	normLower := strings.ToLower(domain.NormalizeToolAlias(inst.Tool))
	if toolChoices != nil {
		if st, ok := toolChoices[rawLower]; ok {
			return st == "excluded" || st == "detected"
		}
		if normLower != "" {
			if st, ok := toolChoices[normLower]; ok {
				return st == "excluded" || st == "detected"
			}
		}
	}
	if len(inst.Capabilities) > 0 {
		var caps map[string]any
		if json.Unmarshal(inst.Capabilities, &caps) == nil {
			for _, key := range []string{"state", "etat"} {
				if v, ok := caps[key].(string); ok {
					norm := normalizeChoiceState(v)
					if norm == "excluded" || norm == "detected" {
						return true
					}
				}
			}
		}
	}
	return false
}

func filterAvailableInstallations(installations []domain.Installation, choices []domain.InventoryChoice) ([]domain.Installation, []domain.Installation, []string) {
	toolChoices := make(map[string]string)
	for _, c := range choices {
		if normalizeChoiceKind(c.Kind) == "tool" {
			st := normalizeChoiceState(c.State)
			k := strings.ToLower(strings.TrimSpace(c.Key))
			if k != "" {
				toolChoices[k] = st
			}
			if norm := strings.ToLower(domain.NormalizeToolAlias(c.Key)); norm != "" {
				toolChoices[norm] = st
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
		if isInstallationNotSpawnable(inst, toolChoices) {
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

// SpawnableInstallationsByOwner returns, per active (non-retired) machine owned by
// ownerUserID, the installations that are spawnable according to `filterAvailableInstallations`
// (excluding synthetic installations, `excluded`/`detected` inventory choices across tool
// aliases, and capability-level `excluded`/`detected` states).
func (s *OrchestrationService) SpawnableInstallationsByOwner(ctx context.Context, ownerUserID int64) (map[int64][]domain.Installation, error) {
	if s == nil || s.repo == nil || ownerUserID <= 0 {
		return map[int64][]domain.Installation{}, nil
	}
	all, err := s.repo.ListInstallationsByOwner(ctx, ownerUserID)
	if err != nil {
		return nil, fmt.Errorf("list installations by owner %d: %w", ownerUserID, err)
	}
	byMachine := make(map[int64][]domain.Installation)
	for _, inst := range all {
		byMachine[inst.MachineID] = append(byMachine[inst.MachineID], inst)
	}
	out := make(map[int64][]domain.Installation, len(byMachine))
	for machID, insts := range byMachine {
		choices, err := s.repo.ListInventoryChoicesByMachine(ctx, machID)
		if err != nil {
			return nil, fmt.Errorf("list inventory choices for machine %d: %w", machID, err)
		}
		_, available, _ := filterAvailableInstallations(insts, choices)
		if len(available) > 0 {
			out[machID] = available
		}
	}
	return out, nil
}

// CanSpawnToolOnMachine reports whether `tool` (matching raw name or canonical alias via
// `domain.NormalizeToolAlias`) matches any spawnable installation in `available`.
func CanSpawnToolOnMachine(tool string, available []domain.Installation) bool {
	raw := strings.TrimSpace(tool)
	if raw == "" || len(available) == 0 {
		return false
	}
	return matchInstalledTool(raw, domain.NormalizeToolAlias(raw), available) != nil
}

// checkRepositoryApproval refuses a launch or a handoff in a project the owner
// has not approved on the machine: one rule for every tool.
func checkRepositoryApproval(
	actor domain.Actor,
	machineID int64,
	machineName, tool, repo, folder string,
	installations []domain.Installation,
	choices []domain.InventoryChoice,
) *domain.Refusal {
	aimed := domain.RepositoryToApprove(tool, installations, repo, folder, choices)
	if aimed == nil {
		return nil
	}
	ctx := map[string]any{
		"machine_id": machineID,
		"machine":    machineName,
		"tool":       tool,
		"repository": aimed.Repo,
		"key":        aimed.Key,
		"path":       aimed.Path,
	}
	if actor.Kind == domain.ActorSession {
		ref := domain.Forbidden(
			apiv3.CodeRepositoryNotApproved,
			fmt.Sprintf("Spawn refused: project %s is not approved on %s for %s.", aimed.Path, machineName, tool),
			"Only the human owner can approve this repository in the Machines view.",
		)
		ref.Details = ctx
		return ref
	}
	ref := domain.Conflict(
		apiv3.CodeRepositoryNeedsApproval,
		fmt.Sprintf("Project %s is not yet approved on %s: %s requires approval before spawning.", aimed.Path, machineName, tool),
		"Approve this repository in the Machines view (POST /api/v3/ui/machines/choices), then spawn again.",
	)
	ref.Details = ctx
	return ref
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

func extractSpawnActionThreads(act domain.Action) (targetThreadID, originThreadID int64) {
	var params struct {
		ThreadID       int64 `json:"thread_id"`
		OriginThreadID int64 `json:"origin_thread_id"`
	}
	if len(act.Parameters) > 0 {
		_ = json.Unmarshal(act.Parameters, &params)
	}
	targetThreadID = params.ThreadID
	if targetThreadID <= 0 && act.OriginThreadID != nil && *act.OriginThreadID > 0 {
		targetThreadID = *act.OriginThreadID
	}
	originThreadID = params.OriginThreadID
	if originThreadID <= 0 && targetThreadID <= 0 && act.OriginThreadID != nil && *act.OriginThreadID > 0 {
		originThreadID = *act.OriginThreadID
	}
	return targetThreadID, originThreadID
}

func uniquePositiveThreadIDs(ids ...int64) []int64 {
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		dup := false
		for _, prev := range out {
			if prev == id {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, id)
		}
	}
	return out
}

func formatSpawnRefusalMessage(role, machine, tool, model, reason string, targetThreadID, originThreadID int64) (string, []byte) {
	role = strings.TrimSpace(role)
	machine = strings.TrimSpace(machine)
	tool = strings.TrimSpace(tool)
	model = strings.TrimSpace(model)
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "spawn refused"
	}

	meta := make([]string, 0, 3)
	toolSpec := tool
	if model != "" {
		if toolSpec != "" {
			toolSpec += "/" + model
		} else {
			toolSpec = model
		}
	}
	switch {
	case toolSpec != "" && machine != "":
		meta = append(meta, fmt.Sprintf("%s on %s", toolSpec, machine))
	case toolSpec != "":
		meta = append(meta, toolSpec)
	case machine != "":
		meta = append(meta, "on "+machine)
	}
	if role != "" {
		meta = append(meta, "role: "+role)
	}

	var content string
	if len(meta) > 0 {
		content = fmt.Sprintf("Session launch refused (%s): %s", strings.Join(meta, ", "), reason)
	} else {
		content = fmt.Sprintf("Session launch refused: %s", reason)
	}

	evMap := map[string]any{
		"kind":             "spawn_refused",
		"role":             role,
		"machine":          machine,
		"tool":             tool,
		"model":            model,
		"reason":           reason,
		"raison":           reason,
		"target_thread_id": targetThreadID,
		"origin_thread_id": originThreadID,
	}
	evData, _ := json.Marshal(evMap)
	return content, evData
}

func (s *OrchestrationService) notifySpawnRefusal(
	ctx context.Context,
	targetThreadID, originThreadID int64,
	role, machine, tool, model, reason string,
) {
	if s.repo == nil {
		return
	}
	notifyThreads := uniquePositiveThreadIDs(targetThreadID, originThreadID)
	if len(notifyThreads) == 0 {
		return
	}
	now := s.clock.Now().UTC()
	content, evData := formatSpawnRefusalMessage(role, machine, tool, model, reason, targetThreadID, originThreadID)

	type posted struct {
		threadID int64
		msgID    int64
	}
	postedList := make([]posted, 0, len(notifyThreads))
	postAll := func(postCtx context.Context) error {
		for _, tid := range notifyThreads {
			mid, err := s.repo.PostThreadSystemMessage(postCtx, tid, content, "launch_failed", evData, now)
			if err != nil {
				continue
			}
			if mid > 0 {
				postedList = append(postedList, posted{threadID: tid, msgID: mid})
			}
		}
		return nil
	}
	if s.tx != nil {
		_ = s.tx.WithinTx(ctx, postAll)
	} else {
		_ = postAll(ctx)
	}

	for _, p := range postedList {
		wakeupPayload := map[string]any{
			"thread_id":  p.threadID,
			"message_id": p.msgID,
			"event":      "launch_failed",
			"kind":       "spawn_refused",
		}
		if s.messaging != nil {
			s.messaging.PublishThreadWakeup(ctx, p.threadID, "message_created", wakeupPayload, now)
		} else if s.bus != nil {
			if raw, mErr := json.Marshal(wakeupPayload); mErr == nil {
				ch := fmt.Sprintf("thread_%d", p.threadID)
				_ = s.bus.Publish(ctx, ch, ports.Event{
					Channel:    ch,
					Type:       "message_created",
					Payload:    raw,
					OccurredAt: now,
				})
			}
		}
	}
}

func formatSpawnFailureMessage(act domain.Action, reason string) (string, []byte) {
	var params struct {
		Tool           string `json:"tool"`
		Model          string `json:"model"`
		Machine        string `json:"machine"`
		Role           string `json:"role"`
		ThreadID       int64  `json:"thread_id"`
		OriginThreadID int64  `json:"origin_thread_id"`
	}
	if len(act.Parameters) > 0 {
		_ = json.Unmarshal(act.Parameters, &params)
	}
	tool := strings.TrimSpace(params.Tool)
	model := strings.TrimSpace(params.Model)
	machine := strings.TrimSpace(params.Machine)
	role := strings.TrimSpace(params.Role)
	targetThreadID, originThreadID := extractSpawnActionThreads(act)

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
		"kind":             "spawn_refused",
		"action":           act.ID,
		"state":            act.State,
		"reason":           reason,
		"raison":           reason,
		"role":             role,
		"machine":          machine,
		"tool":             tool,
		"model":            model,
		"target_thread_id": targetThreadID,
		"origin_thread_id": originThreadID,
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
		ThreadID       int64           `json:"thread_id"`
		Role           string          `json:"role"`
		HandoffID      int64           `json:"handoff_id"`
		BriefMessageID int64           `json:"brief_message_id"`
		ApprovedBy     int64           `json:"approved_by"`
		Because        string          `json:"because"`
		TeamThread     bool            `json:"team_thread"`
		TaskContract   json.RawMessage `json:"task_contract"`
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
		handoffCompleted, completedHandoffID, transferredThreads, txErr = s.completeHandoffInAttachTx(
			txCtx, act, sess, params.HandoffID, now,
		)
		if txErr != nil {
			return txErr
		}

		spawnRole := strings.TrimSpace(params.Role)
		if !handoffCompleted && sess.Role == "" && spawnRole != "" && !strings.ContainsAny(spawnRole, "\r\n") && len([]rune(spawnRole)) <= 60 && s.sessions != nil {
			_, _ = s.sessions.PatchSession(txCtx, sess.ID, &spawnRole, false, now)
		}
		if domain.HasJSONValue(params.TaskContract) && s.sessions != nil {
			if txErr = s.sessions.SetSessionTaskContract(txCtx, sess.ID, params.TaskContract); txErr != nil {
				return txErr
			}
		}

		// Only a session launched into a team thread, or its liaison, joins it here: a
		// handoff has moved the threads of the predecessor above.
		if threadID > 0 && !params.TeamThread && availabilityID == 0 {
			team, teamErr := s.isTeamThread(txCtx, threadID)
			if teamErr != nil {
				return teamErr
			}
			if team {
				threadID = 0
			}
		}
		if threadID > 0 && params.TeamThread {
			if txErr = s.admitTeamSession(txCtx, threadID, sess, now); txErr != nil {
				return txErr
			}
		}
		if threadID > 0 {
			requester := strings.TrimSpace(act.RequesterHandle)
			if requester == "" {
				requester = "Agora"
			}
			sessionLabel := fmt.Sprintf("%s#%s", sess.Handle(), sess.Code)
			content := fmt.Sprintf("joined: session spawned by %s (%s)", requester, sessionLabel)
			joinData := map[string]any{
				"by":         "launch",
				"who":        requester,
				"invited":    sessionLabel,
				"action":     act.ID,
				"session_id": sess.ID,
			}
			if params.ApprovedBy > 0 {
				// Trace of the human approval behind a max-tier launch.
				content += fmt.Sprintf(", max level approved by the human in msg %d", params.ApprovedBy)
				joinData["approved_by"] = params.ApprovedBy
			}
			if because := strings.TrimSpace(params.Because); because != "" {
				// Not verified: the agent's own words on why it imposed its choice.
				content += ", choice imposed because: " + because
				joinData["because"] = because
			}
			evData, _ := json.Marshal(joinData)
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
	if handoffCompleted {
		s.afterHandoffAttached(ctx, completedHandoffID, sess, now)
	}
	return nil
}

// isTeamThread says whether threadID is a thread of a team.
func (s *OrchestrationService) isTeamThread(ctx context.Context, threadID int64) (bool, error) {
	if s.messaging == nil || s.messaging.repo == nil {
		return false, nil
	}
	th, err := s.messaging.repo.GetThread(ctx, threadID)
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return th.Scope == domain.ThreadScopeTeam || (th.TeamID != nil && *th.TeamID > 0), nil
}

// admitTeamSession admits a session its owner launched into a team thread, as when they add
// one of their own there.
func (s *OrchestrationService) admitTeamSession(ctx context.Context, threadID int64, sess domain.SessionDetail, now time.Time) error {
	if s.messaging == nil || s.messaging.repo == nil {
		return nil
	}
	th, err := s.messaging.repo.GetThread(ctx, threadID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if th.TeamID == nil {
		return nil
	}
	// The owner may have left the team since: the session then stays out, unable to read.
	isMember, err := s.messaging.repo.IsTeamMember(ctx, *th.TeamID, sess.OwnerUserID)
	if err != nil || !isMember {
		return err
	}
	return s.messaging.repo.GrantThreadAgent(ctx, threadID, sess.AgentID, sess.OwnerUserID, now)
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

	// Enforce termination authorization (kinds_end / not_launcher):
	// operators and the session's machine are allowed; agent sessions may only
	// terminate themselves (or their lineage) or sessions whose handoff lineage
	// was spawned by their lineage.
	var actorLineage []int64
	var launchRequesterSessionIDs []int64
	if spawnActPtr != nil && spawnActPtr.RequesterSessionID != nil && *spawnActPtr.RequesterSessionID > 0 {
		launchRequesterSessionIDs = append(launchRequesterSessionIDs, *spawnActPtr.RequesterSessionID)
	}
	if actor.Kind == domain.ActorSession && actor.SessionID > 0 {
		if authzRepo, ok := s.repo.(ports.OrchestrationAuthzRepository); ok {
			if lin, linErr := authzRepo.GetSessionLineage(ctx, actor.SessionID); linErr == nil {
				actorLineage = lin
			}
			if targetLineage, tLinErr := authzRepo.GetSessionLineage(ctx, sess.ID); tLinErr == nil {
				for _, linSID := range targetLineage {
					if linSID <= 0 || linSID == sess.ID {
						continue
					}
					var linMachID int64
					var linKey string
					if s.sessions != nil {
						if ancSess, ancErr := s.sessions.GetSessionByID(ctx, linSID); ancErr == nil {
							linMachID = ancSess.MachineID
							linKey = ancSess.SessionKey
						}
					}
					if ancSpawn, ancErr := s.repo.FindSpawnActionForSession(ctx, linSID, linMachID, linKey); ancErr == nil {
						if ancSpawn.RequesterSessionID != nil && *ancSpawn.RequesterSessionID > 0 {
							launchRequesterSessionIDs = append(launchRequesterSessionIDs, *ancSpawn.RequesterSessionID)
						}
					}
				}
			}
		}
	}
	if !domain.CanTerminateSession(actor, sess.ID, sess.MachineID, actorLineage, launchRequesterSessionIDs) {
		return domain.Action{}, domain.Forbidden(
			domain.CodeNotLauncher,
			fmt.Sprintf("Session %d can only be terminated by its owner/operator, by the session that spawned it, or by itself.", sess.ID),
			"Ask the spawning session in the thread, or the human operator.",
		)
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

	// Dead-session termination mode (agora_seul): if the underlying process is
	// dead and non-wakeable, close immediately in Agora without dispatching a
	// host action.
	termState := domain.SessionTerminationState{
		LastSeenAt: sess.LastSeenAt,
		EndedAt:    sess.EndedAt,
	}
	if authzRepo, ok := s.repo.(ports.OrchestrationAuthzRepository); ok {
		if dbState, stErr := authzRepo.GetSessionTerminationState(ctx, sess.ID); stErr == nil {
			termState = dbState
		}
	}
	var presenceLastSeen *time.Time
	pulseState := ""
	if s.ephemeral != nil {
		if p, pErr := s.ephemeral.GetPresence(ctx, sess.ID); pErr == nil && p != nil {
			if p.LastPulseAt != nil {
				t := *p.LastPulseAt
				presenceLastSeen = &t
			} else if !p.LastSeenAt.IsZero() {
				t := p.LastSeenAt
				presenceLastSeen = &t
			}
			pulseState = p.PulseState
		}
	}
	if domain.IsSessionProcessDead(termState, presenceLastSeen, pulseState, now, domain.DeadSessionInactiveAfter) {
		deadReason := "dead or non-wakeable process: closed in Agora only"
		agoraParams := map[string]any{
			"mode":       domain.TerminateModeAgoraOnly,
			"reason":     deadReason,
			"session_id": sess.ID,
		}
		if trimmed := strings.TrimSpace(reason); trimmed != "" {
			agoraParams["comment"] = trimmed
		}
		agoraParamsJSON, err := json.Marshal(agoraParams)
		if err != nil {
			return domain.Action{}, fmt.Errorf("marshal agora_seul terminate parameters: %w", err)
		}
		agoraResultJSON, err := json.Marshal(map[string]any{
			"status": "done",
			"mode":   domain.TerminateModeAgoraOnly,
			"detail": deadReason,
		})
		if err != nil {
			return domain.Action{}, fmt.Errorf("marshal agora_seul terminate result: %w", err)
		}
		finishedAt := now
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
				State:              domain.ActionStateDone,
				Parameters:         agoraParamsJSON,
				Result:             agoraResultJSON,
				RequestedAt:        now,
				FinishedAt:         &finishedAt,
			})
			if txErr != nil {
				return txErr
			}
			if _, txErr = s.sessions.CloseSession(txCtx, sess.ID, "detached", now); txErr != nil {
				return txErr
			}
			if authzRepo, ok := s.repo.(ports.OrchestrationAuthzRepository); ok {
				if txErr = authzRepo.RemoveSessionFromOpenThreads(txCtx, sess.ID); txErr != nil {
					return txErr
				}
			}
			return nil
		})
		if err != nil {
			return domain.Action{}, err
		}
		return created, nil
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
		if txErr != nil {
			return txErr
		}
		// Silently cancel any pending non-hibernated handoff_note handoffs so
		// the sweeper never emits a "remains in place" alert while the host
		// connector is terminating the session. Hibernated handoffs are left
		// untouched.
		if hr := s.handoffRepo(); hr != nil {
			if _, txErr = hr.SilentlyCancelPendingHandoffNotes(txCtx, sess.ID, "session terminated", now); txErr != nil {
				return txErr
			}
		}
		return nil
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

// ListUIHandoffs returns the handoffs of the actor, platform administrator included.
func (s *OrchestrationService) ListUIHandoffs(ctx context.Context, actor domain.Actor, includeSeen bool, limit int) ([]domain.Handoff, error) {
	if actor.Kind != domain.ActorOperator && !actor.CanAdmin() {
		return nil, domain.Forbidden(
			apiv3.CodeUIOnly,
			"Handoff overview is reserved for human operators.",
			"Authenticate through the web interface.",
		)
	}
	return s.repo.ListHandoffsByOwner(ctx, actor.UserID, includeSeen, limit)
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
	h, err := s.repo.MarkHandoffSeen(ctx, handoffID, actor.UserID, s.clock.Now().UTC())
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

	iaRepo, hasIARepo := s.repo.(ports.InstallationAccountsRepository)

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
			var instAccounts []domain.InstallationAccount

			if len(item.Accounts) > 0 && actor.UserID > 0 {
				var resolvedAccounts []domain.ToolAccount
				for idx, ai := range item.Accounts {
					prov := strings.ToLower(strings.TrimSpace(ai.Provider))
					if prov == "" {
						prov = domain.ProviderOfTool(tool)
					}
					if prov == "" {
						return domain.InvalidInput(
							apiv3.CodeInvalidField,
							fmt.Sprintf("accounts[%d].provider is required for tool %q.", idx, tool),
							"Provide a non-empty provider for each entry in accounts[].",
							apiv3.FieldProblem{Name: "accounts", Problem: "provider is required"},
						)
					}
					accType := strings.ToLower(strings.TrimSpace(ai.AccountType))
					if accType == "" {
						accType = domain.AccountTypeSubscription
					}
					if !domain.IsValidAccountType(accType) {
						return domain.InvalidInput(
							apiv3.CodeInvalidField,
							fmt.Sprintf("accounts[%d].account_type %q is invalid.", idx, ai.AccountType),
							"Use subscription, api, or local.",
							apiv3.FieldProblem{Name: "accounts", Problem: "invalid account_type"},
						)
					}
					if strings.TrimSpace(ai.BillingTier) != "" && !domain.IsValidBillingTier(ai.BillingTier) {
						return domain.InvalidInput(
							apiv3.CodeInvalidField,
							fmt.Sprintf("accounts[%d].billing_tier %q is invalid.", idx, ai.BillingTier),
							"Use local, free, or paid.",
							apiv3.FieldProblem{Name: "accounts", Problem: "invalid billing_tier"},
						)
					}
					if ai.MaxSlots != nil && *ai.MaxSlots <= 0 {
						return domain.InvalidInput(
							apiv3.CodeInvalidField,
							fmt.Sprintf("accounts[%d].max_slots must be positive.", idx),
							"Provide a positive integer for max_slots or omit it.",
							apiv3.FieldProblem{Name: "accounts", Problem: "max_slots must be positive"},
						)
					}
					if ai.AvailableSlots != nil && *ai.AvailableSlots < 0 {
						return domain.InvalidInput(
							apiv3.CodeInvalidField,
							fmt.Sprintf("accounts[%d].available_slots must be non-negative.", idx),
							"Provide a non-negative integer for available_slots or omit it.",
							apiv3.FieldProblem{Name: "accounts", Problem: "available_slots must be non-negative"},
						)
					}
					if !domain.IsValidInstallationAccountStatus(ai.Status) {
						return domain.InvalidInput(
							apiv3.CodeInvalidField,
							fmt.Sprintf("accounts[%d].status %q is invalid.", idx, ai.Status),
							"Use ready, busy, or offline.",
							apiv3.FieldProblem{Name: "accounts", Problem: "invalid status"},
						)
					}

					key := strings.TrimSpace(ai.AccountKey)
					var acc domain.ToolAccount
					if key == "" {
						if existingAcc, lookupErr := s.repo.GetToolAccountByOwnerAndProvider(txCtx, actor.UserID, prov); lookupErr == nil {
							acc = existingAcc
						}
					}
					if acc.ID == 0 {
						if key == "" {
							key = prov + ":default"
						}
						label := strings.TrimSpace(ai.AccountLabel)
						if label == "" {
							label = prov
						}
						var err error
						acc, err = s.repo.UpsertToolAccount(txCtx, domain.ToolAccount{
							OwnerUserID: actor.UserID,
							Provider:    prov,
							Label:       label,
							Type:        accType,
							BillingTier: domain.BillingTier(strings.TrimSpace(ai.BillingTier)),
							Key:         key,
						})
						if err != nil {
							return err
						}
					}
					if ref := domain.CheckParallelAccountAssignment(tool, resolvedAccounts, acc); ref != nil {
						return ref
					}
					resolvedAccounts = append(resolvedAccounts, acc)
					if accID == nil {
						id := acc.ID
						accID = &id
					}
					var modelsJSON []byte
					if len(ai.Models) > 0 {
						var mErr error
						modelsJSON, mErr = json.Marshal(ai.Models)
						if mErr != nil {
							return fmt.Errorf("marshal installation account models: %w", mErr)
						}
					}
					status := strings.ToLower(strings.TrimSpace(ai.Status))
					instAccounts = append(instAccounts, domain.InstallationAccount{
						ToolAccountID:  acc.ID,
						Models:         modelsJSON,
						MaxSlots:       ai.MaxSlots,
						AvailableSlots: ai.AvailableSlots,
						Available:      ai.Available,
						Status:         status,
						Warm:           ai.Warm,
						MeasuredAt:     &now,
					})
				}
			} else {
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
			if hasIARepo {
				if len(instAccounts) > 0 {
					for i := range instAccounts {
						instAccounts[i].InstallationID = saved.ID
					}
					if err := iaRepo.SyncInstallationAccounts(txCtx, saved.ID, instAccounts); err != nil {
						return err
					}
					saved.Accounts = instAccounts
				} else if accID != nil {
					var legacyModels []byte
					if rawModels, ok := item.Capabilities["models"]; ok && rawModels != nil {
						if b, mErr := json.Marshal(rawModels); mErr == nil {
							legacyModels = b
						}
					}
					ia := domain.InstallationAccount{
						InstallationID: saved.ID,
						ToolAccountID:  *accID,
						Models:         legacyModels,
						MeasuredAt:     &now,
					}
					if err := iaRepo.UpsertInstallationAccount(txCtx, ia); err != nil {
						return err
					}
					saved.Accounts = []domain.InstallationAccount{ia}
				}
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
	existingQuotas, _ := s.repo.ListQuotasByOwner(ctx, actor.UserID)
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
	s.maybeWakeCreditResumed(ctx, actor.UserID, existingQuotas, out, now)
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
		// A tool served by another provider's account reports against that
		// account: the machine's installations of the tool say which, when
		// they all draw on the same provider.
		if insts, instErr := s.repo.ListInstallationsByMachine(ctx, actor.MachineID); instErr == nil {
			if accounts, accErr := s.repo.ListToolAccountsByOwner(ctx, actor.UserID); accErr == nil {
				if p := domain.ToolInstallationsProvider(in.Tool, insts, accounts); p != "" {
					prov = p
				}
			}
		}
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
	resetsAt := domain.OutOfCreditResetsAt(in.ResetsAt, now)

	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		acc, err := s.resolveOutOfCreditToolAccount(txCtx, actor, prov, in.Tool)
		if err != nil {
			return err
		}
		_, err = s.repo.UpsertQuota(txCtx, actor.UserID, domain.QuotaWindow{
			ToolAccountID: acc.ID,
			Scope:         scope,
			WindowName:    win,
			Utilization:   &wall,
			ResetsAt:      &resetsAt,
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

	autoSwitch, err := s.repo.GetUserAutoSwitchOnUnavailable(ctx, actor.UserID)
	if err != nil {
		return OutOfCreditResult{}, err
	}

	eligible := false
	if in.SessionID != nil && *in.SessionID > 0 {
		sess, err := s.sessions.GetSessionByID(ctx, *in.SessionID)
		if err == nil && sess.EndedAt == nil {
			eligible = true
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

// resolveOutOfCreditToolAccount resolves the target tool account for an
// out-of-credit event with strict precedence:
//  1. An account bound to the reporting active (non-retired) machine's
//     installations (preferring an installation matching tool, if supplied);
//  2. Otherwise, an account for the same provider bound to at least one active
//     machine (via GetToolAccountByOwnerAndProvider);
//  3. Otherwise, an unbound legacy/orphan account for that provider, or a newly
//     created default account when none exists.
func (s *OrchestrationService) resolveOutOfCreditToolAccount(ctx context.Context, actor domain.Actor, prov, tool string) (domain.ToolAccount, error) {
	if _, retired, err := s.repo.GetMachineOwnership(ctx, actor.MachineID); err == nil && !retired {
		if insts, instErr := s.repo.ListInstallationsByMachine(ctx, actor.MachineID); instErr == nil && len(insts) > 0 {
			if accounts, accErr := s.repo.ListToolAccountsByOwner(ctx, actor.UserID); accErr == nil && len(accounts) > 0 {
				if acc, ok := pickMachineBoundToolAccount(insts, accounts, prov, tool); ok {
					return acc, nil
				}
			}
		}
	}
	acc, err := s.repo.GetToolAccountByOwnerAndProvider(ctx, actor.UserID, prov)
	if errors.Is(err, domain.ErrNotFound) {
		return s.repo.UpsertToolAccount(ctx, domain.ToolAccount{
			OwnerUserID: actor.UserID,
			Provider:    prov,
			Label:       prov,
			Type:        "subscription",
			Key:         prov + ":default",
		})
	}
	return acc, err
}

func pickMachineBoundToolAccount(insts []domain.Installation, accounts []domain.ToolAccount, prov, tool string) (domain.ToolAccount, bool) {
	byID := make(map[int64]domain.ToolAccount, len(accounts))
	for _, a := range accounts {
		if strings.EqualFold(strings.TrimSpace(a.Provider), prov) {
			byID[a.ID] = a
		}
	}
	if len(byID) == 0 {
		return domain.ToolAccount{}, false
	}

	matchInstallation := func(inst domain.Installation) (domain.ToolAccount, bool) {
		if inst.ToolAccountID != nil && *inst.ToolAccountID > 0 {
			if acc, ok := byID[*inst.ToolAccountID]; ok {
				return acc, true
			}
		}
		for _, ia := range inst.Accounts {
			if ia.ToolAccountID > 0 {
				if acc, ok := byID[ia.ToolAccountID]; ok {
					return acc, true
				}
			}
		}
		return domain.ToolAccount{}, false
	}

	normTool := domain.NormalizeToolAlias(strings.TrimSpace(tool))
	if normTool != "" {
		for _, inst := range insts {
			if !strings.EqualFold(domain.NormalizeToolAlias(inst.Tool), normTool) {
				continue
			}
			if acc, ok := matchInstallation(inst); ok {
				return acc, true
			}
		}
	}
	for _, inst := range insts {
		if acc, ok := matchInstallation(inst); ok {
			return acc, true
		}
	}
	return domain.ToolAccount{}, false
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
	autoSwitch, err := s.repo.GetUserAutoSwitchOnUnavailable(ctx, actor.UserID)
	if err != nil {
		return ModelSelectionView{}, err
	}

	// Active and warm-idle sessions per provider.
	activeByProv := make(map[string]int)
	idleByProv := make(map[string]int)
	if openSessions, sessErr := s.repo.ListOpenSessionsForArbitration(ctx, actor.UserID); sessErr == nil && len(openSessions) > 0 {
		ids := make([]int64, 0, len(openSessions))
		for _, os := range openSessions {
			ids = append(ids, os.SessionID)
		}
		presences := s.GetSessionPresences(ctx, ids)
		for _, os := range openSessions {
			tool := inferSessionTool(os.Adapter, os.AgentType)
			prov := domain.ToolInstallationsProviderOnMachine(tool, os.MachineID, installations, accounts)
			if prov == "" {
				prov = domain.ProviderOfTool(tool)
			}
			if prov == "" {
				continue
			}
			p := presences[os.SessionID]
			inTurn := p.InTurn != nil && *p.InTurn
			startedAt := os.StartedAt
			cls := domain.ClassifyInFlightSession(inTurn, p.ActivityState, &startedAt, os.LastOwnMessageAt, now)
			switch cls {
			case "active":
				activeByProv[prov]++
			case "idle":
				idleByProv[prov]++
			}
		}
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
		scopesView := make(map[string]ScopeFillingView, len(qa.Scopes))
		for sc, sub := range qa.Scopes {
			scopesView[sc] = ScopeFillingView{Filling: shownFilling(sub.Filling()), Saturated: sub.IsSaturated()}
		}
		thresh5h := domain.PreventiveThreshold5h(acc.Provider, activeByProv[acc.Provider], idleByProv[acc.Provider], domain.PreventiveThreshold5hBase, domain.PreventiveThreshold5hFloor)
		state, _ := domain.EvaluateAccountState(quotasByAcc[acc.ID], now, domain.PreventiveThreshold, thresh5h, domain.WallThreshold, nil)
		accViews = append(accViews, ToolAccountView{
			Account:        acc,
			Quotas:         quotasByAcc[acc.ID],
			Installations:  instByAcc[acc.ID],
			Filling:        shownFilling(qa.Filling()),
			Saturated:      qa.IsSaturated(),
			ActiveSessions: activeByProv[acc.Provider],
			IdleSessions:   idleByProv[acc.Provider],
			Scopes:         scopesView,
			State:          state,
		})
	}
	arb.Suspended = domain.SuspendedProviders(accounts)
	arb.Unknown = domain.UnknownFillings(accounts, quotas, now)
	arb.Weights = domain.LaunchWeights(accounts)
	for prov, wins := range quotasByProv {
		quotaAccounts[prov] = buildQuotaAccount(prov, wins, now)
	}

	var overrides []domain.UserLevelOverride
	if levelRepo, ok := s.repo.(ports.OrchestrationLevelRepository); ok {
		if ovs, ovErr := levelRepo.ListUserLevelOverrides(ctx, actor.UserID); ovErr == nil {
			overrides = ovs
		}
	}

	catalog := domain.ExpandLocalGridModels(domain.ModelsFor(installations), accounts)
	effectiveCatalog := domain.ApplyUserLevelOverrides(catalog, overrides, true)

	// Build declared catalog lookup from owner installations for out_of_catalog reason reporting.
	declaredByTool := make(map[string]map[string]string)
	for _, inst := range installations {
		tl := strings.ToLower(strings.TrimSpace(inst.Tool))
		if tl == "" {
			continue
		}
		if declared := buildDeclaredModelMap(inst.Capabilities); len(declared) > 0 {
			for _, key := range []string{tl, strings.ToLower(domain.NormalizeToolAlias(inst.Tool))} {
				if key == "" {
					continue
				}
				if declaredByTool[key] == nil {
					declaredByTool[key] = make(map[string]string, len(declared))
				}
				for k, v := range declared {
					if _, exists := declaredByTool[key][k]; !exists {
						declaredByTool[key][k] = v
					}
				}
			}
		}
	}
	var inCatalog func(tool, modelID string) bool
	if len(declaredByTool) > 0 {
		inCatalog = func(tool, modelID string) bool {
			tl := strings.ToLower(domain.NormalizeToolAlias(tool))
			declared := declaredByTool[tl]
			if len(declared) == 0 {
				return false
			}
			_, ok := matchDeclaredModel(declared, modelID)
			return ok
		}
	}

	ranks := domain.AllLevelRanks
	levels := make([]ModelSelectionLevelView, 0, len(ranks))
	// As a launch tied to no project would get, unless that gives nothing.
	anyProject, noProject := arb, arb.ForProject(domain.ProjectMarks{NoProject: true}, accounts)
	for _, r := range ranks {
		arb := noProject
		choice := arb.Choose(effectiveCatalog, quotaAccounts, r, nil)
		if choice == nil {
			arb = anyProject
			choice = arb.Choose(effectiveCatalog, quotaAccounts, r, nil)
		}
		fb := arb.Fallback(effectiveCatalog, quotaAccounts, r, nil)
		saturated := choice != nil && arb.IsSaturatedModel(choice.Model, quotaAccounts)
		explanation := ""
		if choice != nil {
			explanation = fmt.Sprintf("%s on %s", choice.Model.LevelID(), choice.Model.Account)
			if choice.Filling != nil {
				explanation += fmt.Sprintf(" (%.0f%% full)", *choice.Filling)
			}
			if saturated {
				explanation += " — saturated"
			}
		}
		slug := domain.LevelRoles[r]
		candidates := arb.EvaluateLevelCandidates(catalog, overrides, quotaAccounts, r, choice, false, inCatalog)
		levels = append(levels, ModelSelectionLevelView{
			Rank:        r,
			Slug:        slug,
			Role:        slug,
			Choice:      choice,
			Fallback:    fb,
			Saturated:   saturated,
			Explanation: explanation,
			Candidates:  candidates,
		})
	}

	return ModelSelectionView{
		AutoSwitchOnUnavailable: autoSwitch,
		Accounts:                accViews,
		Levels:                  levels,
		Overrides:               overrides,
		EvaluatedAt:             now,
	}, nil
}

// ListUserLevelOverridesByOwners loads per-owner cognitive tier overrides in a
// single batch query through OrchestrationLevelRepository.
func (s *OrchestrationService) ListUserLevelOverridesByOwners(ctx context.Context, ownerUserIDs []int64) (map[int64][]domain.UserLevelOverride, error) {
	if s == nil || s.repo == nil || len(ownerUserIDs) == 0 {
		return nil, nil
	}
	levelRepo, ok := s.repo.(ports.OrchestrationLevelRepository)
	if !ok {
		return nil, nil
	}
	return levelRepo.ListUserLevelOverridesByOwners(ctx, ownerUserIDs)
}

// SetUIModelSelectionLevels persists per-user cognitive tier overrides for
// PUT /api/v3/ui/model-selection/levels and returns the refreshed view.
func (s *OrchestrationService) SetUIModelSelectionLevels(ctx context.Context, actor domain.Actor, inputs []LevelOverrideInput) (ModelSelectionView, error) {
	if actor.Kind != domain.ActorOperator && !actor.CanAdmin() {
		return ModelSelectionView{}, domain.Forbidden(
			apiv3.CodeUIOnly,
			"Model selection configuration is reserved for human operators.",
			"Authenticate through the web interface.",
		)
	}
	levelRepo, ok := s.repo.(ports.OrchestrationLevelRepository)
	if !ok {
		return ModelSelectionView{}, fmt.Errorf("orchestration repository does not support user level overrides")
	}

	now := s.clock.Now().UTC()
	var upserts []domain.UserLevelOverride
	var resets [][3]string
	for i, in := range inputs {
		tool := domain.NormalizeToolAlias(in.Tool)
		prov := strings.ToLower(strings.TrimSpace(in.Provider))
		modelID := strings.TrimSpace(in.ModelID)
		if tool == "" {
			return ModelSelectionView{}, domain.InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("overrides[%d].tool is required.", i),
				"Specify a valid CLI tool name for each level override.",
				apiv3.FieldProblem{Name: "overrides", Problem: "tool is required"},
			)
		}
		if modelID == "" {
			return ModelSelectionView{}, domain.InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("overrides[%d].model_id is required.", i),
				"Specify a valid model identifier for each level override.",
				apiv3.FieldProblem{Name: "overrides", Problem: "model_id is required"},
			)
		}
		if in.Rank == nil {
			resets = append(resets, [3]string{tool, prov, modelID})
			continue
		}
		if !domain.IsValidOverrideRank(*in.Rank) {
			return ModelSelectionView{}, domain.InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("overrides[%d].rank (%d) must be 0 (disabled) or one of 10, 20, 30, 40, 50.", i, *in.Rank),
				"Use 0 to disable a model, or 10 (basic), 20 (standard), 30 (advanced), 40 (expert), 50 (max).",
				apiv3.FieldProblem{Name: "overrides", Problem: "invalid rank"},
			)
		}
		upserts = append(upserts, domain.UserLevelOverride{
			OwnerUserID: actor.UserID,
			Tool:        tool,
			Provider:    prov,
			ModelID:     modelID,
			Rank:        *in.Rank,
			UpdatedAt:   now,
		})
	}

	persist := func(txCtx context.Context) error {
		stored, err := levelRepo.ListUserLevelOverrides(txCtx, actor.UserID)
		if err != nil {
			return err
		}
		resetKeys := append([][3]string(nil), resets...)
		seenReset := make(map[[3]string]bool, len(resetKeys))
		for _, key := range resetKeys {
			seenReset[key] = true
		}
		for _, reset := range resets {
			for _, ov := range stored {
				if domain.OverrideMatchesModelForProvider(ov, reset[0], reset[1], reset[2]) {
					key := [3]string{ov.Tool, ov.Provider, ov.ModelID}
					if !seenReset[key] {
						resetKeys = append(resetKeys, key)
						seenReset[key] = true
					}
				}
			}
		}
		return levelRepo.UpsertUserLevelOverrides(txCtx, actor.UserID, upserts, resetKeys, now)
	}
	if s.tx != nil {
		if err := s.tx.WithinTx(ctx, persist); err != nil {
			return ModelSelectionView{}, err
		}
	} else if err := persist(ctx); err != nil {
		return ModelSelectionView{}, err
	}

	return s.GetUIModelSelection(ctx, actor)
}

// ListUIToolAccounts returns tool accounts with their quotas and installations for GET /api/v3/ui/tool-accounts.
func (s *OrchestrationService) ListUIToolAccounts(ctx context.Context, actor domain.Actor) ([]ToolAccountView, error) {
	view, err := s.GetUIModelSelection(ctx, actor)
	if err != nil {
		return nil, err
	}
	return view.Accounts, nil
}

// arbitrationBoard holds all that decides which model serves a level at one
// moment: a launch picks from it, and the levels panel shows it.
type arbitrationBoard struct {
	now          time.Time
	zdrRequired  bool
	toolAccounts []domain.ToolAccount
	overrides    []domain.UserLevelOverride
	quotasByProv map[string][]domain.QuotaWindow
	accounts     map[string]domain.QuotaAccount
	arb          domain.Arbiter
	// catalog is every model the grid ranks here, models those a launch may take.
	catalog []domain.AvailableModel
	models  []domain.AvailableModel
}

func (s *OrchestrationService) loadArbitrationBoard(ctx context.Context, ownerUserID int64, installations []domain.Installation, zdrRequired bool) (*arbitrationBoard, error) {
	b := &arbitrationBoard{now: s.clock.Now().UTC(), zdrRequired: zdrRequired, arb: domain.NewDefaultArbiter()}
	accounts, err := s.repo.ListToolAccountsByOwner(ctx, ownerUserID)
	if err != nil {
		return nil, err
	}
	b.toolAccounts = accounts
	quotas, err := s.repo.ListQuotasByOwner(ctx, ownerUserID)
	if err != nil {
		return nil, err
	}
	if levelRepo, ok := s.repo.(ports.OrchestrationLevelRepository); ok {
		if ovs, ovErr := levelRepo.ListUserLevelOverrides(ctx, ownerUserID); ovErr == nil {
			b.overrides = ovs
		}
	}

	quotasByAcc := make(map[int64][]domain.QuotaWindow)
	for _, q := range quotas {
		quotasByAcc[q.ToolAccountID] = append(quotasByAcc[q.ToolAccountID], q)
	}
	b.accounts = make(map[string]domain.QuotaAccount, len(accounts))
	b.quotasByProv = make(map[string][]domain.QuotaWindow)
	for _, acc := range accounts {
		if acc.ManualOnly {
			b.arb.ManualOnly[acc.Provider] = true
		}
		b.quotasByProv[acc.Provider] = append(b.quotasByProv[acc.Provider], quotasByAcc[acc.ID]...)
	}
	for prov, wins := range b.quotasByProv {
		b.accounts[prov] = buildQuotaAccount(prov, wins, b.now)
	}
	b.arb.Suspended = domain.SuspendedProviders(accounts)
	b.arb.Unknown = domain.UnknownFillings(accounts, quotas, b.now)
	b.arb.Weights = domain.LaunchWeights(accounts)
	b.arb.AccountTiers = domain.BillingTiersOf(accounts)
	b.arb.QuotaPaused = domain.QuotaPausedProviders(accounts, b.now)
	var activeByAccount map[int64]int
	hasLocal := false
	for _, acc := range accounts {
		if domain.EffectiveAccountBillingTier(acc) == domain.BillingTierLocal {
			hasLocal = true
			break
		}
	}
	if hasLocal {
		if openSessions, sessErr := s.repo.ListOpenSessionsForArbitration(ctx, ownerUserID); sessErr == nil {
			activeByAccount = domain.CountActiveSessionsByAccount(openSessions)
		}
	}
	b.arb.LocalUnavailable = domain.LocalUnavailableOf(installations, accounts, activeByAccount)
	b.catalog = domain.ExpandLocalGridModels(domain.ModelsFor(installations), accounts)
	installations = domain.WithoutSuspendedInstallations(installations, accounts)
	if zdrRequired {
		filtered := domain.ZDRInstallations(installations, accounts)
		if len(filtered) == 0 && len(installations) > 0 {
			return b, nil
		}
		installations = filtered
	}
	b.models = resolveArbitrableModelsForAccounts(installations, accounts, zdrRequired, b.overrides)
	return b, nil
}

// pick returns the model that serves a level, and why: "best_quota",
// "fallback" (a model of another level) or "saturated_best_quota".
func (b *arbitrationBoard) pick(rank int) (*domain.ArbitrationChoice, string) {
	choice := b.arb.Choose(b.models, b.accounts, rank, nil)
	saturated := func(m domain.AvailableModel) bool {
		return b.accounts[m.Account].IsSaturatedFor(domain.ScopesForModel(m.Tool, m.ID, m.Account))
	}
	if choice != nil && !saturated(choice.Model) {
		return choice, "best_quota"
	}
	if fb := b.arb.Fallback(b.models, b.accounts, rank, nil); fb != nil && (choice == nil || !saturated(fb.Model)) {
		// A saturated model of another level would be no better than the saturated
		// one of the level asked for.
		fb.Unavailable = domain.LevelUnavailableReason(b.candidates(rank, nil))
		return fb, "fallback"
	}
	if choice != nil {
		return choice, "saturated_best_quota"
	}
	return nil, "best_quota"
}

// candidates evaluates every model of a level; choice is the one it gives, nil
// when none of them does.
func (b *arbitrationBoard) candidates(rank int, choice *domain.ArbitrationChoice) []domain.LevelCandidate {
	return b.arb.EvaluateLevelCandidates(
		b.catalog, b.overrides, b.accounts, rank, choice, b.zdrRequired,
		func(tool, modelID string) bool { return offersModel(b.models, tool, modelID) },
	)
}

func (s *OrchestrationService) arbitrateForRank(ctx context.Context, ownerUserID int64, rank int, installations []domain.Installation, project domain.ProjectMarks, zdrRequired bool, kind string) (*domain.ArbitrationChoice, error) {
	board, err := s.loadArbitrationBoard(ctx, ownerUserID, installations, zdrRequired)
	if err != nil {
		return nil, err
	}
	if project.ClientZDR || project.NoSupervised {
		usable := domain.WithoutSuspendedInstallations(installations, board.toolAccounts)
		usable = domain.InstallationsForProject(usable, board.toolAccounts, project)
		board.models = domain.ModelsOffered(board.models, usable, board.toolAccounts, project, zdrRequired || project.ClientZDR)
	}
	board.arb = board.arb.ForProject(project, board.toolAccounts)
	selected, reason := board.pick(rank)
	s.recordArbitration(ctx, ownerUserID, rank, selected, reason, zdrRequired, kind)
	return selected, nil
}

// arbitrateForTool picks the model of a tool that was named without one: among the models of
// that tool the machine offers, at the level asked, by the usual rule (fallback stated). A max model is never taken unless max was asked.
func (s *OrchestrationService) arbitrateForTool(ctx context.Context, ownerUserID int64, rank int, toolInsts []domain.Installation, project domain.ProjectMarks, zdrRequired bool, kind string) (*domain.ArbitrationChoice, error) {
	board, err := s.loadArbitrationBoard(ctx, ownerUserID, toolInsts, zdrRequired)
	if err != nil {
		return nil, err
	}
	usable := domain.WithoutSuspendedInstallations(toolInsts, board.toolAccounts)
	usable = domain.InstallationsForProject(usable, board.toolAccounts, project)
	// The tool was named: whatever keeps its subscription out of the automatic choice no
	// longer counts.
	board.arb = board.arb.ToolNamed()
	board.models = domain.ModelsOffered(board.models, usable, board.toolAccounts, project, zdrRequired || project.ClientZDR)
	if rank < domain.MaxRank {
		kept := board.models[:0:0]
		for _, m := range board.models {
			if m.Rank < domain.MaxRank {
				kept = append(kept, m)
			}
		}
		board.models = kept
	}
	selected, reason := board.pick(rank)
	s.recordArbitration(ctx, ownerUserID, rank, selected, reason, zdrRequired, kind)
	return selected, nil
}

func (s *OrchestrationService) recordArbitration(ctx context.Context, ownerUserID int64, rank int, selected *domain.ArbitrationChoice, reason string, zdrRequired bool, kind string) {
	if selected != nil && ownerUserID > 0 {
		if levelRepo, ok := s.repo.(ports.OrchestrationLevelRepository); ok {
			auditKind := strings.TrimSpace(kind)
			if auditKind == "" {
				auditKind = "spawn"
			}
			snapBytes, _ := json.Marshal(map[string]any{
				"filling":      roundedFilling(selected.Filling),
				"pace":         roundedPace(selected.Pace),
				"provider":     selected.Model.Account,
				"rank":         rank,
				"chosen_rank":  selected.Model.Rank,
				"zdr_required": zdrRequired,
				"effort":       selected.Model.Effort,
			})
			_ = levelRepo.RecordArbitrationDecision(ctx, domain.ArbitrationAuditEntry{
				OwnerUserID:     ownerUserID,
				Kind:            auditKind,
				RequestedLevel:  domain.LevelRoles[rank],
				ChosenTool:      selected.Model.Tool,
				ChosenModel:     selected.Model.ID,
				AccountProvider: selected.Model.Account,
				Reason:          reason,
				QuotaSnapshot:   snapBytes,
			})
		}
	}
}

// offersModel reports whether models holds modelID for tool, whatever the
// effort suffix the machine declares it with.
func offersModel(models []domain.AvailableModel, tool, modelID string) bool {
	want := strings.ReplaceAll(domain.BareModelID(modelID), ".", "-")
	for _, m := range models {
		have := strings.ReplaceAll(domain.BareModelID(m.ID), ".", "-")
		if strings.EqualFold(m.Tool, tool) && (have == want || strings.HasPrefix(have, want+"-")) {
			return true
		}
	}
	return false
}

// levelFallbackOf reads the level fallback recorded in launch or handoff
// parameters, nil when there is none.
func levelFallbackOf(params map[string]any) *domain.LevelFallback {
	raw, ok := params["level_fallback"].(map[string]any)
	if !ok {
		return nil
	}
	f := &domain.LevelFallback{
		Requested: jsonString(raw, "requested"),
		Obtained:  jsonString(raw, "obtained"),
		Reason:    jsonString(raw, "reason"),
	}
	if f.Requested == "" {
		return nil
	}
	return f
}

// HandoffLevelFallback returns the level fallback of a handoff, nil when its
// successor gets the level asked for.
func HandoffLevelFallback(h domain.Handoff) *domain.LevelFallback {
	var params map[string]any
	if len(h.Parameters) == 0 || json.Unmarshal(h.Parameters, &params) != nil {
		return nil
	}
	return levelFallbackOf(params)
}

// extractDeclaredModelIDs parses declared model identifiers from an
// installation's JSON capabilities payload, supporting both
// {"models": [{"id": "..."}]} and {"models": ["..."]}.
func extractDeclaredModelIDs(rawCaps []byte) []string {
	if len(rawCaps) == 0 {
		return nil
	}
	var capDoc struct {
		Models []json.RawMessage `json:"models"`
	}
	if json.Unmarshal(rawCaps, &capDoc) != nil || len(capDoc.Models) == 0 {
		return nil
	}
	out := make([]string, 0, len(capDoc.Models))
	for _, raw := range capDoc.Models {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			if id := strings.TrimSpace(s); id != "" {
				out = append(out, id)
			}
			continue
		}
		var obj struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(raw, &obj) == nil {
			if id := strings.TrimSpace(obj.ID); id != "" {
				out = append(out, id)
			}
		}
	}
	return out
}

// toolDeclaresModels reports whether one of the installations declares a model catalog.
func toolDeclaresModels(insts []domain.Installation) bool {
	for _, inst := range insts {
		if len(extractDeclaredModelIDs(inst.Capabilities)) > 0 {
			return true
		}
	}
	return false
}

// buildDeclaredModelMap indexes an installation's declared model IDs by
// lowercase full ID and BareModelID -> canonical declared ID.
func buildDeclaredModelMap(rawCaps []byte) map[string]string {
	ids := extractDeclaredModelIDs(rawCaps)
	if len(ids) == 0 {
		return nil
	}
	declared := make(map[string]string, len(ids))
	for _, id := range ids {
		low := strings.ToLower(id)
		if _, exists := declared[low]; !exists {
			declared[low] = id
		}
		if bare := domain.BareModelID(id); bare != "" && bare != low {
			if _, exists := declared[bare]; !exists {
				declared[bare] = id
			}
		}
	}
	return declared
}

// matchDeclaredModel checks whether modelID is present in declared (built by
// buildDeclaredModelMap), checking exact match, BareModelID, and
// -medium/-high/-low suffix resolution.
func matchDeclaredModel(declared map[string]string, modelID string) (string, bool) {
	if len(declared) == 0 {
		return "", false
	}
	low := strings.ToLower(strings.TrimSpace(modelID))
	if low == "" {
		return "", false
	}
	if exact, ok := declared[low]; ok {
		return exact, true
	}
	bare := domain.BareModelID(modelID)
	if bare != "" && bare != low {
		if exact, ok := declared[bare]; ok {
			return exact, true
		}
	}
	for _, suffix := range []string{"-medium", "-high", "-low"} {
		if exact, ok := declared[low+suffix]; ok {
			return exact, true
		}
		if bare != "" && bare != low {
			if exact, ok := declared[bare+suffix]; ok {
				return exact, true
			}
		}
	}
	return "", false
}

func anyInstallationDeclaresModels(installations []domain.Installation) bool {
	for _, inst := range installations {
		if len(extractDeclaredModelIDs(inst.Capabilities)) > 0 {
			return true
		}
	}
	return false
}

func findInstallationByIDOrTool(installations []domain.Installation, targetInstID *int64, tool string) *domain.Installation {
	if targetInstID != nil {
		for i := range installations {
			if installations[i].ID == *targetInstID {
				return &installations[i]
			}
		}
	}
	if tool != "" {
		norm := domain.NormalizeToolAlias(tool)
		for i := range installations {
			if strings.EqualFold(installations[i].Tool, tool) ||
				(norm != "" && strings.EqualFold(domain.NormalizeToolAlias(installations[i].Tool), norm)) {
				return &installations[i]
			}
		}
	}
	return nil
}

// matchInstallationByModel finds the installation in available that offers
// modelID, checking declared installation catalogs first and falling back to
// the grid when no declared catalog matched.
func matchInstallationByModel(modelID string, available []domain.Installation, accounts []domain.ToolAccount, zdrRequired bool) (*domain.Installation, string) {
	if strings.TrimSpace(modelID) == "" || len(available) == 0 {
		return nil, ""
	}
	// 1. Declared installation catalogs (prefer ZDR-guaranteed tools when zdrRequired).
	passes := []bool{false}
	if zdrRequired {
		passes = []bool{true, false}
	}
	for _, onlyZDR := range passes {
		for i := range available {
			if onlyZDR && !domain.InstallationGuaranteesZDR(available[i], accounts) {
				continue
			}
			declared := buildDeclaredModelMap(available[i].Capabilities)
			if resolved, ok := matchDeclaredModel(declared, modelID); ok {
				return &available[i], resolved
			}
		}
	}

	// 2. The tool the grid lists the model under, when no declared catalog matched.
	if tool := domain.ToolOfModel(modelID); tool != "" {
		if matched := matchInstalledTool(tool, tool, available); matched != nil {
			return matched, modelID
		}
	}
	return nil, ""
}

func extractDeclaredModelIDsFromArray(rawArray []byte) []string {
	if len(rawArray) == 0 {
		return nil
	}
	var list []json.RawMessage
	if json.Unmarshal(rawArray, &list) != nil || len(list) == 0 {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, raw := range list {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			if id := strings.TrimSpace(s); id != "" {
				out = append(out, id)
			}
			continue
		}
		var obj struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(raw, &obj) == nil {
			if id := strings.TrimSpace(obj.ID); id != "" {
				out = append(out, id)
			}
		}
	}
	return out
}

func resolveTargetAccountID(inst domain.Installation, provider string, accounts []domain.ToolAccount) *int64 {
	prov := strings.ToLower(strings.TrimSpace(provider))
	if prov != "" {
		accByID := make(map[int64]domain.ToolAccount, len(accounts))
		for _, a := range accounts {
			accByID[a.ID] = a
		}
		for _, ia := range inst.Accounts {
			if a, ok := accByID[ia.ToolAccountID]; ok && strings.EqualFold(strings.TrimSpace(a.Provider), prov) {
				id := a.ID
				return &id
			}
		}
		for _, a := range accounts {
			if strings.EqualFold(strings.TrimSpace(a.Provider), prov) {
				id := a.ID
				return &id
			}
		}
	}
	return inst.ToolAccountID
}

func resolveArbitrableModels(installations []domain.Installation, zdrRequired bool) []domain.AvailableModel {
	return resolveArbitrableModelsWithOverrides(installations, zdrRequired, nil)
}

func resolveArbitrableModelsWithOverrides(installations []domain.Installation, zdrRequired bool, overrides []domain.UserLevelOverride) []domain.AvailableModel {
	return resolveArbitrableModelsForAccounts(installations, nil, zdrRequired, overrides)
}

func resolveArbitrableModelsForAccounts(installations []domain.Installation, accounts []domain.ToolAccount, zdrRequired bool, overrides []domain.UserLevelOverride) []domain.AvailableModel {
	accProvByID := make(map[int64]string, len(accounts))
	for _, a := range accounts {
		accProvByID[a.ID] = strings.ToLower(strings.TrimSpace(a.Provider))
	}
	installedTools := make(map[string]bool, len(installations))
	declaredByTool := make(map[string]map[string]string, len(installations))
	declaredByToolProv := make(map[string]map[string]string)
	addDeclaredMap := func(dst map[string]map[string]string, key string, ids []string) {
		if len(ids) == 0 {
			return
		}
		if dst[key] == nil {
			dst[key] = make(map[string]string, len(ids))
		}
		for _, id := range ids {
			low := strings.ToLower(id)
			if _, exists := dst[key][low]; !exists {
				dst[key][low] = id
			}
			if bare := domain.BareModelID(id); bare != "" && bare != low {
				if _, exists := dst[key][bare]; !exists {
					dst[key][bare] = id
				}
			}
		}
	}
	for _, inst := range installations {
		tl := strings.ToLower(strings.TrimSpace(inst.Tool))
		if tl == "" {
			continue
		}
		installedTools[tl] = true
		norm := strings.ToLower(domain.NormalizeToolAlias(inst.Tool))
		if norm != "" {
			installedTools[norm] = true
		}
		if capIDs := extractDeclaredModelIDs(inst.Capabilities); len(capIDs) > 0 {
			addDeclaredMap(declaredByTool, tl, capIDs)
			if norm != "" && norm != tl {
				addDeclaredMap(declaredByTool, norm, capIDs)
			}
		}
		for _, ia := range inst.Accounts {
			iaIDs := extractDeclaredModelIDsFromArray(ia.Models)
			if len(iaIDs) == 0 {
				continue
			}
			addDeclaredMap(declaredByTool, tl, iaIDs)
			if norm != "" && norm != tl {
				addDeclaredMap(declaredByTool, norm, iaIDs)
			}
			if prov := accProvByID[ia.ToolAccountID]; prov != "" {
				addDeclaredMap(declaredByToolProv, tl+"|"+prov, iaIDs)
				if norm != "" && norm != tl {
					addDeclaredMap(declaredByToolProv, norm+"|"+prov, iaIDs)
				}
			}
		}
	}

	// Once at least one installation on the machine declares a model catalog,
	// installations without a declared catalog must not be eligible for
	// speculative IDs of the grid that the host connector will reject.
	hasAnyDeclaredCatalog := len(declaredByTool) > 0

	resolveDeclaredModel := func(toolLower, provLower, modelID string) (string, bool) {
		if provLower != "" {
			if declared := declaredByToolProv[toolLower+"|"+provLower]; len(declared) > 0 {
				return matchDeclaredModel(declared, modelID)
			}
		}
		declared := declaredByTool[toolLower]
		if len(declared) == 0 {
			if hasAnyDeclaredCatalog {
				return "", false
			}
			return modelID, true
		}
		return matchDeclaredModel(declared, modelID)
	}

	localProvs := map[string]bool{"local": true}
	for _, acc := range accounts {
		if domain.EffectiveAccountBillingTier(acc) == domain.BillingTierLocal {
			if prov := strings.ToLower(strings.TrimSpace(acc.Provider)); prov != "" {
				localProvs[prov] = true
			}
		}
	}
	offerAllowed := func(provider, modelID string) bool {
		provLower := strings.ToLower(strings.TrimSpace(provider))
		if localProvs[provLower] {
			return domain.OfferModelAllowed("local", modelID) &&
				strings.HasPrefix(strings.ToLower(strings.TrimSpace(modelID)), provLower+"/")
		}
		return domain.OfferModelAllowed(provider, modelID)
	}

	catalog := domain.ApplyUserLevelOverrides(domain.ExpandLocalGridModels(domain.ModelsFor(installations), accounts), overrides, true)

	models := make([]domain.AvailableModel, 0, len(catalog))
	for _, m := range catalog {
		if zdrRequired && !domain.ModelGuaranteesZDR(m) {
			continue
		}
		tl := strings.ToLower(m.Tool)
		if len(installedTools) > 0 && !installedTools[tl] {
			continue
		}
		resolvedID, ok := resolveDeclaredModel(tl, strings.ToLower(strings.TrimSpace(m.Account)), m.ID)
		if !ok {
			continue
		}
		// A launch sends this identifier: the provider's own rule must allow it, the
		// connector refuses the rest. The bare "free" of the grid — OpenRouter's
		// router, completed by what the machine declares — is held out that way.
		if !offerAllowed(m.Account, resolvedID) {
			continue
		}
		m.ID = resolvedID
		models = append(models, m)
	}
	if len(models) == 0 && len(installedTools) == 0 && len(declaredByTool) == 0 {
		for _, m := range catalog {
			if zdrRequired && !domain.ModelGuaranteesZDR(m) {
				continue
			}
			if !offerAllowed(m.Account, m.ID) {
				continue
			}
			models = append(models, m)
		}
	}
	return models
}

// buildQuotaAccount gathers the quota windows of a provider by scope, leaving out those
// reset since they were read.
func buildQuotaAccount(provider string, windows []domain.QuotaWindow, now time.Time) domain.QuotaAccount {
	scopes := make(map[string]domain.QuotaAccount)
	for _, w := range windows {
		name := strings.ToLower(strings.TrimSpace(w.Scope))
		scope, ok := scopes[name]
		if !ok {
			scope = domain.QuotaAccount{
				Provider: provider,
				Quotas:   make(map[string]float64),
				Resets:   make(map[string]*time.Time),
				Now:      now,
			}
			scopes[name] = scope
		}
		if !domain.WindowEnabled(w, now) {
			continue
		}
		scope.Quotas[w.WindowName] = *w.Utilization
		scope.Resets[w.WindowName] = w.ResetsAt
	}
	return domain.QuotaAccount{Provider: provider, Now: now, Scopes: scopes}
}

// shownFilling is a filling as the interface shows it, nil without a reading.
func shownFilling(filling float64, known bool) *float64 {
	if !known {
		return nil
	}
	return roundedFilling(&filling)
}

func roundedFilling(filling *float64) *float64 {
	if filling == nil {
		return nil
	}
	rounded := round1(*filling)
	return &rounded
}

// shownPace is a pace as the interface shows it, nil without a reading.
func shownPace(pace float64, known bool) *float64 {
	if !known {
		return nil
	}
	return roundedPace(&pace)
}

func roundedPace(pace *float64) *float64 {
	if pace == nil {
		return nil
	}
	rounded := round2(*pace)
	return &rounded
}

func isValidCompatStatus(s string) bool {
	switch s {
	case domain.CompatStatusSupported, domain.CompatStatusUntestedNewer, domain.CompatStatusUnsupportedOlder, domain.CompatStatusUnknown:
		return true
	default:
		return false
	}
}
