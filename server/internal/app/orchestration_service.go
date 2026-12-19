package app

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"odea/server/internal/domain"
	"odea/server/internal/ports"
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
	// Starter asks the connector to work in its starter folder (a newcomer's first
	// thread, no project): exclusive with Repo and CWD, decided by domain.CheckStarterLaunch.
	Starter   bool
	Reasoning string
	Isolation string
	Confirm   bool
	// ConfirmExhausted approves an explicit launch (tool or model named) on a
	// subscription exhausted or paused for quota, refused with 409
	// account_exhausted otherwise (#912). Separate from Confirm, which approves
	// a long brief: confirming one never confirms the other.
	ConfirmExhausted bool
	// ConfirmRunning approves a launch while a chain of this requester is still
	// alive for the same thread and role, refused with 409 launch_chain_running
	// otherwise (#1007 C). Separate from Confirm, which approves a long brief:
	// confirming one never confirms the other.
	ConfirmRunning bool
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
	Capabilities     map[string]json.RawMessage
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
	// Choices are the owner's per-level model choices (#838).
	Choices     []domain.LevelModelChoice
	EvaluatedAt time.Time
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
			ref.Why = fmt.Sprintf("Model %s has no known level, so Odea treats it as 'max', which is reserved for an explicit request from the human.", unknownModel)
			ref.WhatToDo = "Launch again with --approved-by <id of the message where the human asks for it>, ask the human to give this model a level in the level settings, or choose a ranked model."
		}
		return 0, ref
	}
	approval := domain.LaunchApproval{MessageID: approvedBy}
	if actor.AgentID > 0 {
		var sid *int64
		if actor.SessionID > 0 {
			v := actor.SessionID
			sid = &v
		}
		loaded, err := s.repo.GetLaunchApproval(ctx, approvedBy, actor.AgentID, sid)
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
	var agentID, sessionID *int64
	if actor.AgentID > 0 {
		v := actor.AgentID
		agentID = &v
	}
	if actor.SessionID > 0 {
		v := actor.SessionID
		sessionID = &v
	}
	spent, err := s.repo.ConsumeLaunchApproval(ctx, approvedBy, purpose, actionID, handoffID, agentID, sessionID, s.clock.Now().UTC())
	if err != nil {
		return err
	}
	if !spent {
		return domain.ApprovalAlreadyUsed(approvedBy)
	}
	return nil
}

// levelConfigOf returns the owner's level settings — the per-level model
// choices (#838) and the legacy rank-0 rows still read — empty when
// unavailable.
func (s *OrchestrationService) levelConfigOf(ctx context.Context, ownerUserID int64) (choices []domain.LevelModelChoice, legacy []domain.UserLevelOverride) {
	if ownerUserID > 0 {
		if ovs, err := s.repo.ListUserLevelOverrides(ctx, ownerUserID); err == nil {
			legacy = ovs
		}
		if chs, err := s.repo.ListUserLevelModelChoices(ctx, ownerUserID); err == nil {
			choices = chs
		}
	}
	return choices, legacy
}

// guardedModelRank is the rank the max-tier guardrail gives the model that
// will really run at the requested level: the explicit or arbitrated model,
// else the default the installation declares for itself, ranked with the
// owner's level settings (per-level choices #838, legacy rank-0 rows).
// It also returns that model when nobody ranks it. An effort with its own
// level settings is ranked by them.
func guardedModelRank(tool, model, effort string, inst *domain.Installation, requestedRank int, choices []domain.LevelModelChoice, legacy []domain.UserLevelOverride) (int, string) {
	final := strings.TrimSpace(model)
	if final == "" && inst != nil {
		final = declaredDefaultModel(inst.Capabilities)
	}
	if r, ok := domain.EffortVariantRank(tool, final, effort, choices, legacy); ok {
		return r, ""
	}
	rank := domain.GuardModelRank(tool, final, effort, requestedRank, choices, legacy)
	if _, known := domain.EffectiveModelRank(tool, final, choices, legacy); !known && rank == domain.MaxRank {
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
