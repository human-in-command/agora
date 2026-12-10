package domain

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"

	"agora/shared/apiv3"
	"agora/shared/toolcompat"
)

// Orchestration refusal codes aligned with the API v3 contract.
const (
	CodeHumanApprovalRequired  apiv3.RefusalCode = "human_approval_required"
	CodeApprovalNotFound       apiv3.RefusalCode = "approval_not_found"
	CodeApprovalNotHuman       apiv3.RefusalCode = "approval_not_human"
	CodeApprovalNotOwner       apiv3.RefusalCode = "approval_not_owner"
	CodeApprovalWithdrawn      apiv3.RefusalCode = "approval_withdrawn"
	CodeApprovalExpired        apiv3.RefusalCode = "approval_expired"
	CodeApprovalBeforeJoining  apiv3.RefusalCode = "approval_before_joining"
	CodeApprovalAlreadyUsed    apiv3.RefusalCode = "approval_already_used"
	CodeActionNotFound         apiv3.RefusalCode = "unknown_action"
	CodeActionAlreadyFinished  apiv3.RefusalCode = "action_already_finished"
	CodeLiaisonCannotLaunch    apiv3.RefusalCode = "liaison_cannot_launch"
	CodeTeamThreadLaunch       apiv3.RefusalCode = "team_thread"
	CodeNotLauncher            apiv3.RefusalCode = "not_launcher"
	CodeAccountSuspended       apiv3.RefusalCode = "account_suspended"
)

// Session termination mode identifiers.
const (
	TerminateModeProcess   = "process"
	TerminateModeAgoraOnly = "agora_seul"
	TerminateModeNone      = "none"

	// DeadSessionInactiveAfter is the silence threshold beyond which an
	// unblocked session without declared wakeup capability is treated as dead
	// and eligible for Agora-only closure.
	DeadSessionInactiveAfter = 15 * time.Minute
)

// Arbitration engine tuning constants.
const (
	Weight5h              = 1.0
	WeekDuration          = 7 * 24 * time.Hour
	WeekAheadWeight       = 1.0
	WeekWeightNoReset     = 0.25
	WeekOnlyWeight        = 0.85
	WeekOnlyPaceFloor     = 0.25
	WeekBrakeThreshold    = 70.0
	WeekBrakeRampPts      = 10.0
	WeekExhaustionStart   = 94.0
	WeekExhaustionFull    = 97.0
	WeekOverheatWeight    = 1.5
	SaturationThreshold   = 100.0
	ActiveSessionLoadPts  = 6.0
	IdleSessionLoadPts    = 2.0
	InFlightLoadMaxPts    = 30.0
	ActiveBirthWindow     = 3 * time.Minute
	WarmSessionWindow     = 15 * time.Minute
	AccountRestMax        = 5
	AnthropicCaution      = 1.3
	DefaultCaution        = 1.0
	SubLevelNotch         = 1
	FastRank              = 10
	StandardRank          = 20
	AdvancedRank          = 30
	ExpertRank            = 40
	MaxRank               = 50
	MaxArbitrableRank     = MaxRank
)

// Credit thresholds: those a subscription shows, and the failover switch (see credit_switch.go).
const (
	PreventiveThreshold         = 90.0
	PreventiveThreshold5hBase   = 90.0
	MarginPerExtraActiveSession = 4.0
	MarginPerIdleSession        = 1.5
	PreventiveThreshold5hFloor  = 68.0
	EarlyStopLaunchGap5h        = 5.0
	WallThreshold               = 100.0

	// DefaultAutoSwitchOnQuota keeps automatic credit failover disabled until
	// explicitly enabled by the operator.
	DefaultAutoSwitchOnQuota = false

	// DefaultAutoSuccessorThreshold is the default context token threshold for
	// automatic session handoff when users.auto_successor_threshold is NULL.
	DefaultAutoSuccessorThreshold = 300000
	MinAutoSuccessorThreshold     = 150000
	MaxAutoSuccessorThreshold     = 900000

	// EndWithoutThreadActiveWindow is the post-warning wake-up trail window
	// during which a session's reaction to the warning breadcrumb does not
	// reset the threadless grace timer.
	EndWithoutThreadActiveWindow = 10 * time.Minute
)

// AccountCreditState represents the credit pressure classification of an account scope.
type AccountCreditState string

const (
	CreditStateOK         AccountCreditState = "ok"
	CreditStatePreventive AccountCreditState = "preventive"
	CreditStateWall       AccountCreditState = "wall"
)

// ActionState enumerates durable connector action lifecycle states.
const (
	ActionStateRequested  = "requested"
	ActionStateRejected   = "rejected"
	ActionStateInProgress = "in_progress"
	ActionStateDone       = "done"
	ActionStateFailed     = "failed"
	ActionStateCancelled  = "cancelled"
)

// Canonical connector action type identifiers matching the connector capability vocabulary.
const (
	ActionTypeSessionSpawn      = "agora/host.session.spawn"
	ActionTypeSessionTerminate  = "agora/session.terminate"
	ActionTypeSessionEffortSet  = "agora/session.effort.set"
	ActionTypeHostFSBrowse      = "agora/host.fs.browse"
	ActionTypeSessionCompact    = "agora/session.compact"
	ActionTypeSessionPermission = "agora/session.permission"
)

// HandoffState enumerates durable handoff lifecycle states.
const (
	HandoffStateNote      = "handoff_note"
	HandoffStateLaunch    = "launch"
	HandoffStateDone      = "done"
	HandoffStateAbandoned = "abandoned"
)

// CompatStatus values matching the installations.compat_status schema constraint.
const (
	CompatStatusSupported        = "supported"
	CompatStatusUntestedNewer    = "untested_newer"
	CompatStatusUnsupportedOlder = "unsupported_older"
	CompatStatusUnknown          = "unknown"
)

var (
	// AllLevelRanks lists the five canonical cognitive tier ranks in ascending order.
	AllLevelRanks = []int{FastRank, StandardRank, AdvancedRank, ExpertRank, MaxRank}

	// LevelRoles maps canonical arbitration ranks to their cognitive tier slugs.
	LevelRoles = map[int]string{
		FastRank:     "fast",
		StandardRank: "standard",
		AdvancedRank: "advanced",
		ExpertRank:   "expert",
		MaxRank:      "max",
	}

	// DefaultBackupProviders are excluded from everyday arbitration outside the fast rank.
	DefaultBackupProviders = map[string]bool{
		"cursor":     true,
		"openrouter": true,
		"mistral":    true,
		"openai":     true,
	}

	// NonZDRProviders do not guarantee Zero Data Retention.
	NonZDRProviders = map[string]bool{
		"openrouter": true,
		"mistral":    true,
		"xai":        true,
		"openai":     true,
	}

	// DefaultToolOfProvider maps provider identifiers to their default CLI tool name.
	DefaultToolOfProvider = map[string]string{
		"anthropic":  "claude-code",
		"google":     "gemini",
		"zai":        "zcode",
		"cursor":     "cursor-agent",
		"openrouter": "opencode",
		"mistral":    "vibe",
		"xai":        "grok",
		"openai":     "codex",
	}

	providerOfTool = map[string]string{
		"claude-code":  "anthropic",
		"gemini":       "google",
		"zcode":        "zai",
		"cursor-agent": "cursor",
		"cursor-ide":   "cursor",
		"opencode":     "openrouter",
		"vibe":         "mistral",
		"grok":         "xai",
		"codex":        "openai",
	}

	toolAliases = map[string]string{
		"claude":       "claude-code",
		"claude_code":  "claude-code",
		"claudecode":   "claude-code",
		"gemini-cli":   "gemini",
		"gemini_cli":   "gemini",
		"cursor":       "cursor-agent",
		"cursor_agent": "cursor-agent",
		"codex-cli":    "codex",
		"codex_cli":    "codex",
		"open-code":    "opencode",
		"open_code":    "opencode",
	}

	levelAliases = map[string]int{
		"fast":     FastRank,
		"10":       FastRank,
		"standard": StandardRank,
		"20":       StandardRank,
		"advanced": AdvancedRank,
		"30":       AdvancedRank,
		"expert":   ExpertRank,
		"40":       ExpertRank,
		"max":      MaxRank,
		"50":       MaxRank,
	}

	descendingEfforts = []string{"xhigh", "high", "medium", "low"}
)

// BuiltinModelCatalog lists known arbitrable models and their canonical ranks.
var BuiltinModelCatalog = []AvailableModel{
	// Fast (rank 10)
	{ID: "claude-haiku-5-5", Rank: FastRank, Account: "anthropic", Tool: "claude-code"},
	{ID: "gemini-4-hydrogen-medium", Rank: FastRank, Account: "google", Tool: "gemini"},
	{ID: "gemini-4-hydrogen-low", Rank: FastRank, Account: "google", Tool: "gemini"},
	{ID: "gemini-4-hydrogen", Rank: FastRank, Account: "google", Tool: "gemini"},
	{ID: "glm-5.3", Rank: FastRank, Account: "zai", Tool: "zcode"},
	{ID: "glm-5.3-flash", Rank: FastRank, Account: "zai", Tool: "zcode"},
	{ID: "gpt-6-luna", Rank: FastRank, Account: "openai", Tool: "codex"},

	// Standard (rank 20)
	{ID: "gemini-4-neon-medium", Rank: StandardRank, Account: "google", Tool: "gemini"},
	{ID: "claude-sonnet-5-5", Rank: StandardRank, Account: "anthropic", Tool: "claude-code"},
	{ID: "claude-sonnet-5-5", Rank: StandardRank, Account: "google", Tool: "gemini", Scopes: []string{"", "claude-gpt"}},
	{ID: "gemini-4-hydrogen-xhigh", Rank: StandardRank, Account: "google", Tool: "gemini"},
	{ID: "gpt-6.1-terra", Rank: StandardRank, Account: "openai", Tool: "codex"},

	// Advanced (rank 30)
	{ID: "gemini-4-neon-high", Rank: AdvancedRank, Account: "google", Tool: "gemini"},
	{ID: "gemini-4-carbon-high", Rank: AdvancedRank, Account: "google", Tool: "gemini"},
	{ID: "claude-opus-5-5", Rank: AdvancedRank, Account: "anthropic", Tool: "claude-code", Effort: "medium"},
	{ID: "claude-opus-5-5", Rank: AdvancedRank, Account: "google", Tool: "gemini", Scopes: []string{"", "claude-gpt"}},
	{ID: "gpt-6.2-sol", Rank: AdvancedRank, Account: "openai", Tool: "codex"},

	// Expert (rank 40)
	{ID: "gemini-4-neon-xhigh", Rank: ExpertRank, Account: "google", Tool: "gemini"},
	{ID: "claude-opus-5-5", Rank: ExpertRank, Account: "anthropic", Tool: "claude-code", Effort: "high", SettingsID: "claude-opus-5-5-high"},
	{ID: "gpt-6.2-astra", Rank: ExpertRank, Account: "openai", Tool: "codex"},

	// Max (rank 50)
	{ID: "claude-fable-5-2", Rank: MaxRank, Account: "anthropic", Tool: "claude-code"},
}

// ToolAccount represents a durable subscription or API account owned by a user.
type ToolAccount struct {
	ID           int64
	OwnerUserID  int64
	Provider     string
	Label        string
	Type         string
	Capabilities []byte
	Key          string
	ManualOnly   bool
	// Suspended takes the account out of play until the human resumes it: never
	// chosen by arbitration nor by an explicit tool or model (#121).
	Suspended bool
	// SwitchesSessionsSince dates a suspension that switches open sessions to
	// another subscription (#176); nil when the account is not suspended, or was
	// before that rule.
	SwitchesSessionsSince *time.Time
	// ZDR and Supervised are the owner's marks on the account (data_marks.go).
	ZDR        ZDRMark
	Supervised bool
	CreatedAt  time.Time
}

// Installation represents a tool installed on a machine with SemVer compatibility metadata.
type Installation struct {
	ID               int64
	MachineID        int64
	MachineName      string
	Tool             string
	Version          string
	ToolAccountID    *int64
	Capabilities     []byte
	MeasuredAt       *time.Time
	TestedMinVersion string
	TestedMaxVersion string
	CompatStatus     string
}

// QuotaWindow represents a single measured quota window for a tool account and scope.
type QuotaWindow struct {
	ID            int64
	ToolAccountID int64
	Scope         string
	WindowName    string
	Utilization   *float64
	ResetsAt      *time.Time
	MeasuredAt    time.Time
	Source        string
	Reliability   string
	Machine       string
}

// NormalizeQuotaWindow maps legacy localized window names to canonical English names.
func NormalizeQuotaWindow(window string) string {
	trimmed := strings.TrimSpace(window)
	switch strings.ToLower(trimmed) {
	case "semaine":
		return "week"
	case "jour":
		return "day"
	case "mois":
		return "month"
	default:
		return trimmed
	}
}

// LegacyQuotaWindowAlias returns the legacy localized alias for a canonical window name, if any.
func LegacyQuotaWindowAlias(canonical string) string {
	switch strings.ToLower(strings.TrimSpace(canonical)) {
	case "week":
		return "semaine"
	case "day":
		return "jour"
	case "month":
		return "mois"
	default:
		return ""
	}
}

// Action represents a durable command dispatched to a machine connector.
type Action struct {
	ID                   int64
	Type                 string
	TargetSessionID      *int64
	TargetInstallationID *int64
	TargetToolAccountID  *int64
	RequesterKind        string
	RequesterAgentID     *int64
	RequesterSessionID   *int64
	RequesterHandle      string
	OriginThreadID       *int64
	ParentActionID       *int64
	Depth                int
	State                string
	Parameters           []byte
	Result               []byte
	RequestedAt          time.Time
	FinishedAt           *time.Time
}

// Handoff represents a session relay/handoff lifecycle record.
type Handoff struct {
	ID                 int64
	SessionID          int64
	AgentID            int64
	State              string
	RequesterKind      string
	RequesterAgentID   *int64
	RequesterSessionID *int64
	RequesterHandle    string
	RequesterName      string
	OwnerUserID        *int64
	Parameters         []byte
	HandoffNote        string
	ActionID           *int64
	SuccessorSessionID *int64
	EndMode            string
	EndActionID        *int64
	Reason             string
	RequestedAt        time.Time
	DueAt              *time.Time
	DepositedAt        *time.Time
	DoneAt             *time.Time
	AbandonedAt        *time.Time
	SeenAt             *time.Time
	TriggerKind        string
	TriggerContext     *int
	TriggerThreshold   *int
	WaitEndsAt         *time.Time
}

// HandoffTransferredThread records an open thread handed over to a successor session.
type HandoffTransferredThread struct {
	ThreadID  int64
	MessageID int64
}

// AutoHandoffGuard captures durable database state checked before triggering an
// automatic context-threshold handoff.
type AutoHandoffGuard struct {
	SessionEnded          bool
	AutoSuccessorExcluded bool
	LaunchedByAgora       bool
	HasActiveHandoff      bool
	AlreadyRelayed        bool
	HasPendingTerminate   bool
	AbandonedCount        int
	LastAbandonedAt       *time.Time
	LastGlobalAutoAt      *time.Time
}

// QuotaAccount is the pure view of a provider subscription consumed by the arbiter.
type QuotaAccount struct {
	Provider       string
	Quotas         map[string]float64
	Resets         map[string]*time.Time
	ActiveSessions int
	IdleSessions   int
	Now            time.Time
	Scopes         map[string]QuotaAccount
}

// ArbitrationSession holds minimal open-session state used to compute in-flight
// provider and scope load for model selection arbitration.
type ArbitrationSession struct {
	SessionID        int64
	Adapter          string
	AgentType        string
	Model            string
	StartedAt        time.Time
	LastOwnMessageAt *time.Time
}

// AvailableModel is a (tool, model) candidate served by a provider account.
type AvailableModel struct {
	ID           string
	Rank         int
	Account      string
	Capabilities map[string]bool
	Tool         string
	Scopes       []string
	// Effort is the reasoning effort the model is started with to serve Rank;
	// "" leaves the tool's default.
	Effort string
	// SettingsID names the entry in the level settings when one model serves
	// several levels by effort (see LevelID); "" when ID is enough.
	SettingsID string
}

// Arbiter holds configurable model arbitration policies.
type Arbiter struct {
	BackupProviders map[string]bool
	ManualOnly      map[string]bool
	// Suspended lists providers whose every account is suspended: they are
	// never candidates, whatever the rank.
	Suspended     map[string]bool
	RankTolerance int
}

// ArbitrationChoice is the selected candidate along with its computed pressure.
type ArbitrationChoice struct {
	Model    AvailableModel
	Pressure float64
	// Unavailable says why no model of the requested level was taken, when
	// Model is a fallback.
	Unavailable string
}

// NewDefaultArbiter returns an Arbiter configured with the standard backup providers.
func NewDefaultArbiter() Arbiter {
	backup := make(map[string]bool, len(DefaultBackupProviders))
	for k, v := range DefaultBackupProviders {
		backup[k] = v
	}
	return Arbiter{
		BackupProviders: backup,
		ManualOnly:      map[string]bool{},
		Suspended:       map[string]bool{},
		RankTolerance:   0,
	}
}

// ParseLevel converts a cognitive tier slug (fast, standard, advanced, expert,
// max, or numeric rank 10..50) into its canonical integer rank.
// Returns (0, nil) when raw is blank, or a 422 Refusal when unrecognized.
func ParseLevel(raw string) (int, *Refusal) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return 0, nil
	}
	if rank, ok := levelAliases[s]; ok {
		return rank, nil
	}
	return 0, InvalidInput(
		apiv3.CodeInvalidField,
		"Unknown launch level: expected fast, standard, advanced, expert, or max.",
		"Choose a level among fast, standard, advanced, expert, or max.",
		apiv3.FieldProblem{Name: "level", Problem: "invalid launch level"},
	)
}

// CheckLevelWithoutExplicitChoice refuses a launch or handoff that names a
// level together with an explicit model. The level only steers Agora's
// arbitration, which an explicit model bypasses: accepting both would run the
// named model while the caller believes it got the requested tier. A tool may
// come with a level: Agora then picks the model among those of that tool. A
// model that is the tool's own pick ("auto", "default") is no explicit model.
func CheckLevelWithoutExplicitChoice(level, tool, model string) *Refusal {
	if strings.TrimSpace(level) == "" {
		return nil
	}
	if !IsToolOwnPick(model) {
		return InvalidInput(
			apiv3.CodeInvalidField,
			"--level only applies when Agora picks the model: with an explicit --model, that model runs and the level is ignored.",
			"Drop --model to let Agora pick a model of that level, or drop --level to run the named model.",
			apiv3.FieldProblem{Name: "level", Problem: "not allowed with an explicit model"},
		)
	}
	return nil
}

// BecauseMaxRunes bounds the sentence an agent gives with `--because`.
const BecauseMaxRunes = 200

// OneLine folds every run of white space into one space and cuts the text to max runes.
func OneLine(text string, max int) string {
	t := strings.Join(strings.Fields(text), " ")
	if r := []rune(t); len(r) > max {
		return strings.TrimSpace(string(r[:max]))
	}
	return t
}

// CheckSpawnChoice is the pre-flight of a spawn asked by an agent (a 409, nothing starts): it
// must say the level it wants, or why it imposes a tool, a model or an effort. A human
// launching from the interface, a liaison and any session Agora opens itself are never asked.
// `--approved-by` (max level) answers the second question.
func CheckSpawnChoice(actor Actor, liaison bool, level, tool, model, effort, because string, approvedBy int64) *Refusal {
	if actor.Kind != ActorSession || liaison {
		return nil
	}
	t := strings.TrimSpace(tool)
	imposed := (t != "" && !strings.EqualFold(t, "auto")) || !IsToolOwnPick(model) || strings.TrimSpace(effort) != ""
	if imposed {
		if strings.TrimSpace(because) != "" || approvedBy > 0 {
			return nil
		}
		return Conflict(
			apiv3.CodeChoiceReasonRequired,
			"You impose a tool, a model or an effort. Did your human explicitly ask for it? If not, give only a level: Agora chooses.",
			"Run the spawn again with --because \"<one sentence, or the number of the message>\" if they asked, or drop --tool / --model / --effort and give --level <level>.",
		)
	}
	if strings.TrimSpace(level) != "" {
		return nil
	}
	return Conflict(
		apiv3.CodeLevelRequired,
		"No level given; by default it would be standard.",
		"Run the spawn again with --level <level>, standard included: that is the confirmation. Levels — "+apiv3.LevelGuide+".",
	)
}

// CheckIsolationSupported refuses a worktree isolation for a tool that cannot
// honor it: only claude-code isolates a spawned session in a worktree, the
// other tools would start on the project and write in it.
func CheckIsolationSupported(tool, isolation string) *Refusal {
	if !strings.EqualFold(strings.TrimSpace(isolation), "worktree") || ToolSupportsIsolation(tool) {
		return nil
	}
	return InvalidInput(
		apiv3.CodeInvalidField,
		fmt.Sprintf("--isolation worktree is only supported by claude-code; %s would start on the project and write in it.", strings.TrimSpace(tool)),
		"Add --tool claude-code to keep the worktree, or drop --isolation.",
		apiv3.FieldProblem{Name: "isolation", Problem: "not supported by the tool"},
	)
}

// MaxLevelApprovalWindow bounds how old the human message approving a max
// launch may be: an old remark cannot be replayed as a fresh approval.
const MaxLevelApprovalWindow = 24 * time.Hour

// LaunchApproval is the human message an agent cites (--approved-by) to
// launch the max tier, with the facts the approval check needs. Found is
// false when the message does not exist or is outside the launcher's scope.
type LaunchApproval struct {
	MessageID     int64
	ThreadID      int64
	Found         bool
	Kind          string
	AuthorIsHuman bool
	// AuthoredBySession is true when a session wrote the message: a human
	// author never writes through a session.
	AuthoredBySession     bool
	AuthorUserID          int64
	CreatedAt             time.Time
	Deleted               bool
	Withdrawn             bool
	LauncherIsParticipant bool
	// LauncherJoinedBefore is true when the launcher was already a
	// participant of the thread when the human wrote: the message was
	// addressed to it, not found afterwards.
	LauncherJoinedBefore bool
	// AlreadyUsed is true when the message already approved a launch or a
	// handoff: one message approves one max launch.
	AlreadyUsed bool
}

// RequiresMaxLevelApproval reports whether a launch at these ranks needs an
// explicit human approval: the max tier is never chosen on an agent's own
// initiative. Human operators and platform admins launch it directly.
func RequiresMaxLevelApproval(actor Actor, ranks ...int) bool {
	if actor.Kind == ActorOperator || actor.CanAdmin() {
		return false
	}
	for _, r := range ranks {
		if r == MaxRank {
			return true
		}
	}
	return false
}

// CheckLevelPermission is the pre-flight guardrail on the max tier (rank 50)
// for an actor that is not a human operator: without a cited approval it
// returns 409 human_approval_required; with one, it delegates to
// CheckMaxLevelApproval. Other ranks always pass.
func CheckLevelPermission(actor Actor, rank int, approval *LaunchApproval, now time.Time) *Refusal {
	if !RequiresMaxLevelApproval(actor, rank) {
		return nil
	}
	if approval == nil {
		return PreFlightRequired(
			CodeHumanApprovalRequired,
			"The 'max' level is reserved for an explicit request from the human: Agora never picks it on an agent's initiative.",
			"Launch again with --approved-by <id of the message where the human asks for max>, or choose another level (fast, standard, advanced, or expert).",
		)
	}
	return CheckMaxLevelApproval(actor, *approval, now)
}

// CheckMaxLevelApproval validates the human message an agent cites to launch
// the max tier: authored by a human who owns the launching session, in a
// thread where the launcher participated before the message was written,
// neither a system line nor written through a session, neither deleted nor
// withdrawn, younger than MaxLevelApprovalWindow, and not spent yet. A message
// outside the launcher's scope answers 404 so its existence is not leaked.
func CheckMaxLevelApproval(actor Actor, a LaunchApproval, now time.Time) *Refusal {
	if !a.Found || !a.LauncherIsParticipant {
		return NotFound(
			CodeApprovalNotFound,
			fmt.Sprintf("Approval message %d was not found in a thread you participate in.", a.MessageID),
			"Cite the id of the human's message in one of your threads (agora read <thread>).",
		)
	}
	if !a.AuthorIsHuman || a.AuthoredBySession || a.Kind == MessageKindSystem {
		return Forbidden(
			CodeApprovalNotHuman,
			fmt.Sprintf("Message %d was written by an agent: only the human can approve the 'max' level.", a.MessageID),
			"Cite the message where the human asks for max, or ask the human (agora ask).",
		)
	}
	if a.AuthorUserID <= 0 || a.AuthorUserID != actor.UserID {
		return Forbidden(
			CodeApprovalNotOwner,
			fmt.Sprintf("Message %d was written by a human who does not own your session.", a.MessageID),
			"Cite a message from your own human, or ask them (agora ask).",
		)
	}
	if a.Deleted || a.Withdrawn {
		return Conflict(
			CodeApprovalWithdrawn,
			fmt.Sprintf("Message %d was deleted or withdrawn: it no longer approves anything.", a.MessageID),
			"Ask the human again (agora ask) and cite their new message.",
		)
	}
	if !a.LauncherJoinedBefore {
		return Conflict(
			CodeApprovalBeforeJoining,
			fmt.Sprintf("Message %d was written before you joined its thread: it was not addressed to you.", a.MessageID),
			"Ask the human in a thread you are in (agora ask) and cite their new message.",
		)
	}
	if now.Sub(a.CreatedAt) > MaxLevelApprovalWindow {
		return Conflict(
			CodeApprovalExpired,
			fmt.Sprintf("Message %d is older than %s: the approval has expired.", a.MessageID, MaxLevelApprovalWindow),
			"Ask the human again (agora ask) and cite their new message.",
		)
	}
	if a.AlreadyUsed {
		return ApprovalAlreadyUsed(a.MessageID)
	}
	return nil
}

// ApprovalAlreadyUsed is the refusal for an approval message already spent
// on a max launch or handoff.
func ApprovalAlreadyUsed(messageID int64) *Refusal {
	return Conflict(
		CodeApprovalAlreadyUsed,
		fmt.Sprintf("Message %d already approved a max launch: one approval serves once.", messageID),
		"Ask the human again (agora ask) and cite their new message.",
	)
}

// CanonicalModelID strips what wraps a model family name so ranking sees the
// model itself: an account or provider path ("account:zai-plan/GLM-5.3"), a
// vendor prefix ("anthropic.claude-fable-5-2", "us.anthropic.claude-...") and
// a version suffix after ':' ("...-v1:0"). Lowercase; "" for a blank id.
func CanonicalModelID(modelID string) string {
	s := BareModelID(modelID)
	if i := strings.IndexByte(s, ':'); i >= 0 {
		s = s[:i]
	}
	for _, family := range []string{"claude-", "gemini-", "gpt-", "glm-"} {
		if i := strings.Index(s, family); i > 0 {
			s = s[i:]
			break
		}
	}
	return s
}

// EffectiveModelRank returns the rank of (tool, modelID) for its owner: the
// owner's level override when it gives a positive rank (an added model
// included, as ApplyUserLevelOverrides does), else the built-in catalog. A
// disabled override (rank 0) does not lower the model. known is false when
// neither ranks it.
func EffectiveModelRank(tool, modelID string, overrides []UserLevelOverride) (rank int, known bool) {
	if strings.TrimSpace(modelID) == "" {
		return 0, false
	}
	ids := []string{modelID, CanonicalModelID(modelID)}
	for _, id := range ids {
		if ov, ok := LookupUserLevelOverride(overrides, tool, id); ok && ov.Rank > 0 {
			return ov.Rank, true
		}
	}
	for _, id := range ids {
		if r := ModelRank(tool, id); r > 0 {
			return r, true
		}
	}
	return 0, false
}

// belowMaxClaudeFamilies are the Anthropic families with no max model, with
// Claude Code's aliases for them: an unlisted version of one of them (an
// older claude-opus-4-x) is below the max tier. Fable, the max family, is
// not listed.
var belowMaxClaudeFamilies = []string{"claude-opus", "claude-sonnet", "claude-haiku", "opus", "sonnet", "haiku"}

// GuardModelRank is the rank the max-tier guardrail assumes for a launch's
// final model: its effective rank when the owner's settings or the catalog
// rank it. A model nobody ranks counts as MaxRank only in the Anthropic
// family, the only one with a max model (Fable), so an unknown or prefixed
// Claude id never slips under the threshold; an unlisted Opus, Sonnet or
// Haiku stays below. Any other unranked model (cursor "auto", "grok-build",
// a Mistral or OpenCode model) and a blank model (the tool's own default,
// undeclared) rank 0.
func GuardModelRank(tool, modelID string, overrides []UserLevelOverride) int {
	if strings.TrimSpace(modelID) == "" {
		return 0
	}
	if r, ok := EffectiveModelRank(tool, modelID, overrides); ok {
		return r
	}
	raw := strings.ToLower(modelID)
	name := CanonicalModelID(modelID)
	if i := strings.LastIndex(name, "anthropic."); i >= 0 {
		name = name[i+len("anthropic."):]
	}
	anthropic := strings.HasPrefix(name, "claude-") || strings.HasPrefix(name, "fable") || strings.Contains(raw, "anthropic")
	if !anthropic {
		return 0
	}
	for _, family := range belowMaxClaudeFamilies {
		if strings.HasPrefix(name, family) {
			return 0
		}
	}
	return MaxRank
}

// ModelRank returns the canonical arbitration rank for a concrete model ID from
// the built-in catalog, or 0 when the model is not listed. Exact matches win
// over prefix matches, and longer prefixes win over shorter prefixes.
func ModelRank(tool, modelID string) int {
	m := bareModelID(modelID)
	if m == "" {
		return 0
	}
	norm := strings.ReplaceAll(m, ".", "-")
	wantTool := strings.ToLower(strings.TrimSpace(tool))
	if wantTool != "" {
		if rank := matchCatalogRank(norm, wantTool); rank > 0 {
			return rank
		}
	}
	if rank := matchCatalogRank(norm, ""); rank > 0 {
		return rank
	}
	if rank := matchCatalogRank(norm+"-medium", wantTool); rank > 0 {
		return rank
	}
	if rank := matchCatalogRank(norm+"-medium", ""); rank > 0 {
		return rank
	}
	if strings.HasPrefix(norm, "claude-fable") {
		return MaxRank
	}
	return 0
}

func matchCatalogRank(norm, wantTool string) int {
	bestPrefixLen := -1
	bestPrefixRank := 0
	for _, entry := range BuiltinModelCatalog {
		if entry.SettingsID != "" {
			continue // ranked by effort, see effortVariant
		}
		if wantTool != "" && !strings.EqualFold(entry.Tool, wantTool) {
			continue
		}
		entryN := strings.ReplaceAll(strings.ToLower(entry.ID), ".", "-")
		if entryN == norm {
			return entry.Rank
		}
		if strings.HasPrefix(norm, entryN+"-") && len(entryN) > bestPrefixLen {
			bestPrefixLen = len(entryN)
			bestPrefixRank = entry.Rank
		}
	}
	return bestPrefixRank
}

// LevelOfRank returns the arbitration level a catalog rank serves: itself for
// an exact level, the level right above it for a sub-level notch (rank+1), or
// 0 if the rank is outside automatic arbitration.
func LevelOfRank(rank int) int {
	if _, ok := LevelRoles[rank]; ok {
		return rank
	}
	if _, ok := LevelRoles[rank+SubLevelNotch]; ok {
		return rank + SubLevelNotch
	}
	return 0
}

// ResolveSessionLevel returns the canonical Agora cognitive tier slug
// ("fast", "standard", "advanced", "expert", "max") for a session's tool,
// concrete model ID, and optional reasoning effort, honoring per-user level
// overrides first and falling back to BuiltinModelCatalog. Returns "" when
// the model is unknown or explicitly disabled by a user override.
func ResolveSessionLevel(tool, modelID, effort string, overrides []UserLevelOverride) string {
	rank, _ := sessionRank(NormalizeToolAlias(tool), modelID, effort, overrides)
	return LevelRoles[LevelOfRank(rank)]
}

// sessionRank is the rank behind ResolveSessionLevel, 0 when unknown or disabled.
// A model served at several levels by effort follows the entry of its effort,
// with the settings of that entry only.
func sessionRank(normTool, modelID, effort string, overrides []UserLevelOverride) (rank int, disabled bool) {
	m := strings.TrimSpace(modelID)
	if m == "" {
		return 0, false
	}
	eff := strings.ToLower(strings.TrimSpace(effort))
	withEffort := ""
	if eff != "" && !strings.HasSuffix(strings.ToLower(m), "-"+eff) {
		withEffort = m + "-" + eff
	}
	if withEffort != "" {
		if ov, ok := LookupUserLevelOverride(overrides, normTool, withEffort); ok {
			return ov.Rank, ov.Rank == 0
		}
	}
	if entry, ok := effortVariant(normTool, m, eff); ok {
		if ov, has := LookupUserLevelOverride(overrides, entry.Tool, entry.LevelID()); has {
			return ov.Rank, ov.Rank == 0
		}
		return entry.Rank, false
	}
	if ov, ok := LookupUserLevelOverride(overrides, normTool, m); ok {
		return ov.Rank, ov.Rank == 0
	}
	// A tool the catalog does not list serves the models of others, at the same levels.
	if !hasBuiltinModels(normTool) {
		if entry, ok := effortVariant("", m, eff); ok {
			return entry.Rank, false
		}
	}
	if withEffort != "" {
		if rank := ModelRank(normTool, withEffort); rank > 0 {
			return rank, false
		}
	}
	return ModelRank(normTool, m), false
}

// NormalizeToolAlias maps common CLI tool aliases to their canonical Agora tool name.
func NormalizeToolAlias(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if canonical, ok := toolAliases[strings.ToLower(trimmed)]; ok {
		return canonical
	}
	return trimmed
}

// ProviderOfTool resolves the provider name for a known CLI tool.
func ProviderOfTool(tool string) string {
	return providerOfTool[strings.ToLower(NormalizeToolAlias(tool))]
}

// ProviderGuaranteesZDR reports whether provider guarantees Zero Data Retention.
func ProviderGuaranteesZDR(provider string) bool {
	return !NonZDRProviders[strings.ToLower(strings.TrimSpace(provider))]
}

// OfferModelAllowed reports whether a machine-offered model identifier may be
// selected for a provider whose catalog comes from the host offer.
func OfferModelAllowed(provider, modelID string) bool {
	m := strings.ToLower(strings.TrimSpace(modelID))
	if m == "" {
		return false
	}
	if strings.ToLower(strings.TrimSpace(provider)) == "openrouter" {
		return strings.HasSuffix(m, ":free")
	}
	return true
}

// CautionFactor returns the provider caution multiplier tied to quota polling cadence.
func CautionFactor(provider string) float64 {
	if strings.ToLower(strings.TrimSpace(provider)) == "anthropic" {
		return AnthropicCaution
	}
	return DefaultCaution
}

// BareModelID normalizes a model identifier to lowercase and strips any
// leading provider or account prefix before the last slash (e.g.
// "account:zai-plan/GLM-5.3" -> "glm-5.3").
func BareModelID(modelID string) string {
	s := strings.ToLower(strings.TrimSpace(modelID))
	if idx := strings.LastIndexByte(s, '/'); idx >= 0 {
		s = s[idx+1:]
	}
	return s
}

func bareModelID(modelID string) string {
	return BareModelID(modelID)
}

// ScopesForModel returns the quota scopes applicable to a (tool, model, provider)
// tuple, ordered from account-wide ("") to model-family scope.
func ScopesForModel(tool, modelID, provider string) []string {
	prov := strings.ToLower(strings.TrimSpace(provider))
	if prov == "" {
		prov = ProviderOfTool(tool)
	}
	m := bareModelID(modelID)
	switch prov {
	case "anthropic":
		switch {
		case strings.HasPrefix(m, "claude-fable"):
			return []string{"", "fable"}
		case strings.HasPrefix(m, "claude-opus"):
			return []string{"", "opus"}
		case strings.HasPrefix(m, "claude-sonnet"):
			return []string{"", "sonnet"}
		default:
			return []string{""}
		}
	case "google":
		if strings.HasPrefix(m, "claude-") || strings.HasPrefix(m, "gpt-") {
			return []string{"", "claude-gpt"}
		}
		return []string{"", "gemini"}
	default:
		return []string{""}
	}
}

// ClassifyInFlightSession classifies an open session as "active", "idle", or "dormant".
func ClassifyInFlightSession(inTurn bool, activityState string, startedAt, lastMessageAt *time.Time, now time.Time) string {
	if inTurn || strings.EqualFold(strings.TrimSpace(activityState), "working") || strings.EqualFold(strings.TrimSpace(activityState), "travaille") {
		return "active"
	}
	if now.IsZero() {
		return "dormant"
	}
	if startedAt != nil {
		age := now.Sub(*startedAt)
		if age >= 0 && age <= ActiveBirthWindow {
			return "active"
		}
	}
	for _, ts := range []*time.Time{lastMessageAt, startedAt} {
		if ts != nil {
			age := now.Sub(*ts)
			if age >= 0 && age <= WarmSessionWindow {
				return "idle"
			}
		}
	}
	return "dormant"
}

// weeklyPenalty returns the weekly window's additive contribution and its
// brake candidate. When the reset date is known, both follow the linear pace
// up to that date: an account behind its pace close to its reset still has
// quota to spend, so it must not look busier than one far ahead of its pace
// with days left. The brake ramps in over WeekBrakeRampPts of lead instead of
// jumping, so crossing the pace line never flips all routing at once. A
// nearly exhausted window keeps its full brake whatever its pace: between
// WeekExhaustionStart and WeekExhaustionFull the pace relief fades out, so an
// account about to be cut off before its reset is still avoided.
func weeklyPenalty(weekUsage float64, weekReset *time.Time, now time.Time, with5h bool) (float64, float64) {
	brake := 0.0
	if weekUsage > WeekBrakeThreshold {
		brake = WeekBrakeThreshold + (weekUsage-WeekBrakeThreshold)*WeekOverheatWeight
	}
	if !now.IsZero() && weekReset != nil {
		remaining := weekReset.Sub(now)
		if remaining > 0 && remaining <= WeekDuration {
			elapsedPct := 100.0 * (WeekDuration.Seconds() - remaining.Seconds()) / WeekDuration.Seconds()
			ahead := math.Max(0.0, weekUsage-elapsedPct)
			paceFactor := math.Min(1.0, ahead/WeekBrakeRampPts)
			exhaustFactor := math.Min(1.0, math.Max(0.0, (weekUsage-WeekExhaustionStart)/(WeekExhaustionFull-WeekExhaustionStart)))
			brake *= math.Max(paceFactor, exhaustFactor)
			if with5h {
				return ahead * WeekAheadWeight, brake
			}
			// Without a 5-hour window the usage floor keeps accounts that are
			// all behind their pace ordered by how much they have used.
			return ahead*WeekAheadWeight + weekUsage*WeekOnlyPaceFloor, brake
		}
	}
	if !with5h {
		return weekUsage * WeekOnlyWeight, brake
	}
	return weekUsage * WeekWeightNoReset, brake
}

// ValidQuotas filters out negative or expired quota windows.
func (a QuotaAccount) ValidQuotas() map[string]float64 {
	out := make(map[string]float64, len(a.Quotas))
	for win, util := range a.Quotas {
		if util < 0 || math.IsNaN(util) || math.IsInf(util, 0) {
			continue
		}
		if !a.Now.IsZero() && a.Resets != nil {
			if reset := a.Resets[win]; reset != nil && !reset.After(a.Now) {
				continue
			}
		}
		out[win] = util
	}
	return out
}

// InFlightLoad returns the extra pressure from active and warm resting sessions,
// weighted by provider caution and capped at InFlightLoadMaxPts.
func (a QuotaAccount) InFlightLoad() float64 {
	act := a.ActiveSessions
	if act < 0 {
		act = 0
	}
	idle := a.IdleSessions
	if idle < 0 {
		idle = 0
	}
	if idle > AccountRestMax {
		idle = AccountRestMax
	}
	if act == 0 && idle == 0 {
		return 0.0
	}
	raw := CautionFactor(a.Provider) * (float64(act)*ActiveSessionLoadPts + float64(idle)*IdleSessionLoadPts)
	if raw > InFlightLoadMaxPts {
		return InFlightLoadMaxPts
	}
	return raw
}

func (a QuotaAccount) matchedScopes(applicable []string) []QuotaAccount {
	if len(a.Scopes) == 0 {
		return nil
	}
	var matched []QuotaAccount
	for _, sc := range applicable {
		if sub, ok := a.Scopes[sc]; ok {
			matched = append(matched, sub)
		}
	}
	if len(matched) > 0 {
		return matched
	}
	if sub, ok := a.Scopes[""]; ok {
		return []QuotaAccount{sub}
	}
	out := make([]QuotaAccount, 0, len(a.Scopes))
	for _, sub := range a.Scopes {
		out = append(out, sub)
	}
	return out
}

// Pressure computes the overall pressure of the account (quota windows + in-flight load).
func (a QuotaAccount) Pressure() float64 {
	if len(a.Scopes) > 0 && len(a.Quotas) == 0 {
		maxP := 0.0
		for _, sub := range a.Scopes {
			if p := sub.Pressure(); p > maxP {
				maxP = p
			}
		}
		return maxP
	}
	valid := a.ValidQuotas()
	if len(valid) == 0 {
		return a.InFlightLoad()
	}

	fiveH, has5h := valid["5h"]
	week, hasWeek := valid["semaine"]
	if !hasWeek {
		week, hasWeek = valid["week"]
	}

	var candidates []float64
	if has5h {
		cur := fiveH * Weight5h
		if hasWeek {
			reset := a.Resets["semaine"]
			if reset == nil {
				reset = a.Resets["week"]
			}
			contrib, brake := weeklyPenalty(week, reset, a.Now, true)
			cur += contrib
			candidates = append(candidates, brake)
		}
		candidates = append(candidates, cur)
	} else if hasWeek {
		reset := a.Resets["semaine"]
		if reset == nil {
			reset = a.Resets["week"]
		}
		contrib, brake := weeklyPenalty(week, reset, a.Now, false)
		candidates = append(candidates, contrib, brake)
	}

	otherMax := -1.0
	for win, util := range valid {
		if win != "5h" && win != "semaine" && win != "week" && util > otherMax {
			otherMax = util
		}
	}
	if otherMax >= 0 {
		candidates = append(candidates, otherMax)
	}

	base := 0.0
	for _, c := range candidates {
		if c > base {
			base = c
		}
	}
	return base + a.InFlightLoad()
}

// PressureFor returns the maximum pressure across all applicable quota scopes.
func (a QuotaAccount) PressureFor(applicable []string) float64 {
	matched := a.matchedScopes(applicable)
	if len(matched) == 0 {
		return a.Pressure()
	}
	maxP := 0.0
	for i, sub := range matched {
		p := sub.Pressure()
		if i == 0 || p > maxP {
			maxP = p
		}
	}
	return maxP
}

// IsSaturated reports whether any active window has reached the 100% ceiling.
func (a QuotaAccount) IsSaturated() bool {
	if len(a.Scopes) > 0 && len(a.Quotas) == 0 {
		for _, sub := range a.Scopes {
			if sub.IsSaturated() {
				return true
			}
		}
		return false
	}
	for _, u := range a.ValidQuotas() {
		if u >= SaturationThreshold {
			return true
		}
	}
	return false
}

// IsSaturatedFor reports whether any applicable quota scope is saturated.
func (a QuotaAccount) IsSaturatedFor(applicable []string) bool {
	matched := a.matchedScopes(applicable)
	if len(matched) == 0 {
		return a.IsSaturated()
	}
	for _, sub := range matched {
		if sub.IsSaturated() {
			return true
		}
	}
	return false
}

// PreventiveThreshold5h computes the dynamic preventive threshold on the 5h window.
func PreventiveThreshold5h(provider string, activeSessions, idleSessions int, base, floor float64) float64 {
	if base <= 0 {
		base = PreventiveThreshold5hBase
	}
	if floor <= 0 {
		floor = PreventiveThreshold5hFloor
	}
	extraAct := activeSessions - 1
	if extraAct < 0 {
		extraAct = 0
	}
	idle := idleSessions
	if idle < 0 {
		idle = 0
	}
	if idle > AccountRestMax {
		idle = AccountRestMax
	}
	if extraAct == 0 && idle == 0 {
		return base
	}
	removal := CautionFactor(provider) * (float64(extraAct)*MarginPerExtraActiveSession + float64(idle)*MarginPerIdleSession)
	val := base - removal
	if val < floor {
		return floor
	}
	return val
}

// WindowEnabled reports whether a measured quota window is valid and not yet reset.
func WindowEnabled(w QuotaWindow, now time.Time) bool {
	if w.Utilization == nil || *w.Utilization < 0 || math.IsNaN(*w.Utilization) {
		return false
	}
	if w.ResetsAt != nil && !now.IsZero() && !w.ResetsAt.After(now) {
		return false
	}
	return true
}

func filterWindowsByScopes(windows []QuotaWindow, scopes []string) []QuotaWindow {
	if len(scopes) == 0 {
		return windows
	}
	allowed := make(map[string]bool, len(scopes))
	for _, s := range scopes {
		allowed[strings.ToLower(strings.TrimSpace(s))] = true
	}
	var matched []QuotaWindow
	for _, w := range windows {
		if allowed[strings.ToLower(strings.TrimSpace(w.Scope))] {
			matched = append(matched, w)
		}
	}
	if len(matched) > 0 {
		return matched
	}
	var general []QuotaWindow
	for _, w := range windows {
		if strings.TrimSpace(w.Scope) == "" {
			general = append(general, w)
		}
	}
	if len(general) > 0 {
		return general
	}
	return windows
}

func windowOrder(name string) int {
	switch name {
	case "5h":
		return 0
	case "semaine", "week":
		return 1
	case "cycle":
		return 2
	default:
		return 9
	}
}

// EvaluateAccountState classifies an account's active quota windows into ok, preventive, or wall.
func EvaluateAccountState(
	windows []QuotaWindow,
	now time.Time,
	preventiveThreshold float64,
	preventiveThreshold5h float64,
	wallThreshold float64,
	scopes []string,
) (AccountCreditState, *QuotaWindow) {
	if preventiveThreshold <= 0 {
		preventiveThreshold = PreventiveThreshold
	}
	if preventiveThreshold5h <= 0 {
		preventiveThreshold5h = preventiveThreshold
	}
	if wallThreshold <= 0 {
		wallThreshold = WallThreshold
	}

	scoped := filterWindowsByScopes(windows, scopes)
	var active []QuotaWindow
	for _, w := range scoped {
		if WindowEnabled(w, now) {
			active = append(active, w)
		}
	}
	if len(active) == 0 {
		return CreditStateOK, nil
	}

	pickCritical := func(list []QuotaWindow) *QuotaWindow {
		best := list[0]
		for _, w := range list[1:] {
			bu, wu := *best.Utilization, *w.Utilization
			if wu > bu || (wu == bu && windowOrder(w.WindowName) < windowOrder(best.WindowName)) {
				best = w
			}
		}
		return &best
	}

	var walls []QuotaWindow
	for _, w := range active {
		if *w.Utilization >= wallThreshold {
			walls = append(walls, w)
		}
	}
	if len(walls) > 0 {
		return CreditStateWall, pickCritical(walls)
	}

	var prevs []QuotaWindow
	for _, w := range active {
		thresh := preventiveThreshold
		if w.WindowName == "5h" {
			thresh = preventiveThreshold5h
		}
		if *w.Utilization >= thresh {
			prevs = append(prevs, w)
		}
	}
	if len(prevs) > 0 {
		return CreditStatePreventive, pickCritical(prevs)
	}
	return CreditStateOK, nil
}

func (a Arbiter) scopesOf(m AvailableModel) []string {
	if len(m.Scopes) > 0 {
		return m.Scopes
	}
	return ScopesForModel(m.Tool, m.ID, m.Account)
}

func (a Arbiter) pressureOfModel(m AvailableModel, accounts map[string]QuotaAccount) float64 {
	acc, ok := accounts[m.Account]
	if !ok {
		return 0.0
	}
	return acc.PressureFor(a.scopesOf(m))
}

func (a Arbiter) isSaturatedModel(m AvailableModel, accounts map[string]QuotaAccount) bool {
	acc, ok := accounts[m.Account]
	if !ok {
		return false
	}
	return acc.IsSaturatedFor(a.scopesOf(m))
}

func isNotchOf(m AvailableModel, rank int) bool {
	return m.Rank > 0 && m.Rank != rank && LevelOfRank(m.Rank) == rank
}

func hasAllCapabilities(have, req map[string]bool) bool {
	for capName, needed := range req {
		if needed && !have[capName] {
			return false
		}
	}
	return true
}

func modelKey(m AvailableModel) string {
	return m.Account + "|" + m.Tool + "|" + m.ID
}

// Category returns the candidate models serving the requested rank.
// Suspended and manual-only accounts are always excluded; backup accounts are excluded outside
// the fast rank.
func (a Arbiter) Category(models []AvailableModel, rank int, requiredCaps map[string]bool) []AvailableModel {
	bottom := rank - a.RankTolerance
	top := rank + a.RankTolerance
	var out []AvailableModel
	for _, m := range models {
		if a.Suspended[m.Account] || a.ManualOnly[m.Account] {
			continue
		}
		if rank != FastRank && a.BackupProviders[m.Account] {
			continue
		}
		if m.Rank <= 0 {
			continue
		}
		inRange := (m.Rank >= bottom && m.Rank <= top) || LevelOfRank(m.Rank) == rank
		if !inRange {
			continue
		}
		if !hasAllCapabilities(m.Capabilities, requiredCaps) {
			continue
		}
		if a.BackupProviders[m.Account] && m.Rank != FastRank {
			continue
		}
		out = append(out, m)
	}
	return out
}

// Choose selects the best candidate model for the requested rank, ordering by:
// unsaturated first, away from preventive threshold first, exact rank before
// sub-level notch, lowest pressure, closest rank.
func (a Arbiter) Choose(
	models []AvailableModel,
	accounts map[string]QuotaAccount,
	rank int,
	requiredCaps map[string]bool,
	preventiveKeys map[string]bool,
) *ArbitrationChoice {
	cat := a.Category(models, rank, requiredCaps)
	if len(cat) == 0 {
		return nil
	}
	sort.SliceStable(cat, func(i, j int) bool {
		mi, mj := cat[i], cat[j]
		si, sj := boolToInt(a.isSaturatedModel(mi, accounts)), boolToInt(a.isSaturatedModel(mj, accounts))
		if si != sj {
			return si < sj
		}
		pi, pj := boolToInt(preventiveKeys[modelKey(mi)]), boolToInt(preventiveKeys[modelKey(mj)])
		if pi != pj {
			return pi < pj
		}
		ni, nj := boolToInt(isNotchOf(mi, rank)), boolToInt(isNotchOf(mj, rank))
		if ni != nj {
			return ni < nj
		}
		pri, prj := a.pressureOfModel(mi, accounts), a.pressureOfModel(mj, accounts)
		if pri != prj {
			return pri < prj
		}
		return absInt(mi.Rank-rank) < absInt(mj.Rank-rank)
	})
	best := cat[0]
	return &ArbitrationChoice{
		Model:    best,
		Pressure: a.pressureOfModel(best, accounts),
	}
}

// Fallback selects the best candidate outside the requested level when the level
// is saturated. The reserved level (rank 50) never falls back and is never used
// as a fallback for another level.
func (a Arbiter) Fallback(
	models []AvailableModel,
	accounts map[string]QuotaAccount,
	rank int,
	requiredCaps map[string]bool,
	preventiveKeys map[string]bool,
) *ArbitrationChoice {
	if rank == MaxRank {
		return nil
	}
	var neighbors []AvailableModel
	for _, m := range models {
		if a.Suspended[m.Account] || a.ManualOnly[m.Account] || a.BackupProviders[m.Account] {
			continue
		}
		lvl := LevelOfRank(m.Rank)
		if lvl == 0 || lvl == MaxRank || lvl == rank {
			continue
		}
		if !hasAllCapabilities(m.Capabilities, requiredCaps) {
			continue
		}
		neighbors = append(neighbors, m)
	}
	if len(neighbors) == 0 {
		return nil
	}
	sort.SliceStable(neighbors, func(i, j int) bool {
		mi, mj := neighbors[i], neighbors[j]
		si, sj := boolToInt(a.isSaturatedModel(mi, accounts)), boolToInt(a.isSaturatedModel(mj, accounts))
		if si != sj {
			return si < sj
		}
		pi, pj := boolToInt(preventiveKeys[modelKey(mi)]), boolToInt(preventiveKeys[modelKey(mj)])
		if pi != pj {
			return pi < pj
		}
		di, dj := absInt(mi.Rank-rank), absInt(mj.Rank-rank)
		if di != dj {
			return di < dj
		}
		return a.pressureOfModel(mi, accounts) < a.pressureOfModel(mj, accounts)
	})
	best := neighbors[0]
	return &ArbitrationChoice{
		Model:    best,
		Pressure: a.pressureOfModel(best, accounts),
	}
}

// ResolveOfferModel maps a catalog key to a concrete model ID offered by a host,
// falling back by decreasing effort suffix when an exact match is absent.
func ResolveOfferModel(catalogKey string, offeredIDs []string) string {
	key := strings.ToLower(strings.TrimSpace(catalogKey))
	if key == "" || len(offeredIDs) == 0 {
		return ""
	}
	norm := func(s string) string {
		return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s)), ".", "-")
	}
	keyN := norm(key)
	for _, id := range offeredIDs {
		if norm(id) == keyN {
			return id
		}
	}
	for _, id := range offeredIDs {
		tail := id
		if idx := strings.LastIndexByte(tail, '/'); idx >= 0 {
			tail = tail[idx+1:]
		}
		if norm(tail) == keyN {
			return id
		}
	}
	// Try effort fallback on same base.
	for idx, eff := range descendingEfforts {
		suffix := "-" + eff
		if strings.HasSuffix(keyN, suffix) {
			baseN := strings.TrimSuffix(keyN, suffix)
			for _, tryEff := range descendingEfforts[idx:] {
				want := baseN + "-" + tryEff
				for _, id := range offeredIDs {
					tail := id
					if slash := strings.LastIndexByte(tail, '/'); slash >= 0 {
						tail = tail[slash+1:]
					}
					if norm(tail) == want {
						return id
					}
				}
			}
			for _, id := range offeredIDs {
				tail := id
				if slash := strings.LastIndexByte(tail, '/'); slash >= 0 {
					tail = tail[slash+1:]
				}
				if norm(tail) == baseN {
					return id
				}
			}
		}
	}
	targetMed := keyN + "-medium"
	for _, id := range offeredIDs {
		if norm(id) == targetMed {
			return id
		}
	}
	prefix := keyN + "-"
	for _, id := range offeredIDs {
		if strings.HasPrefix(norm(id), prefix) {
			return id
		}
	}
	return ""
}

// EvaluateCompatStatus evaluates an observed CLI tool version against its
// declared tested SemVer range and maps the result to the schema enum.
func EvaluateCompatStatus(version, testedMin, testedMax string) string {
	status := toolcompat.Evaluate(version, toolcompat.VersionRange{
		Min: testedMin,
		Max: testedMax,
	})
	switch status {
	case toolcompat.StatusSupported:
		return CompatStatusSupported
	case toolcompat.StatusAboveMax:
		return CompatStatusUntestedNewer
	case toolcompat.StatusBelowMin:
		return CompatStatusUnsupportedOlder
	default:
		return CompatStatusUnknown
	}
}

// IsSaturatedModel reports whether m's account is saturated across any of its applicable scopes.
func (a Arbiter) IsSaturatedModel(m AvailableModel, accounts map[string]QuotaAccount) bool {
	return a.isSaturatedModel(m, accounts)
}

// NoticeTrail reports whether recent activity on a threadless session falls
// within the post-warning wake-up window (or has no newer activity timestamp),
// meaning it should not reset the grace clock.
func NoticeTrail(lastActivity *time.Time, warnedAt time.Time, activeWindow time.Duration) bool {
	if activeWindow <= 0 {
		activeWindow = EndWithoutThreadActiveWindow
	}
	if lastActivity == nil {
		return true
	}
	return !lastActivity.After(warnedAt.Add(activeWindow))
}

var reSessionNameSlug = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

// FormatSpawnSessionName builds the slugified tool session name
// ("agora-<action_id>-<short-role>", without spaces).
func FormatSpawnSessionName(role string, actionID int64) string {
	slug := strings.ToLower(strings.Trim(reSessionNameSlug.ReplaceAllString(role, "-"), "-"))
	if len(slug) > 30 {
		slug = strings.TrimRight(slug[:30], "-")
	}
	if actionID <= 0 {
		if slug != "" {
			return "agora-" + slug
		}
		return "agora"
	}
	if slug != "" {
		return fmt.Sprintf("agora-%d-%s", actionID, slug)
	}
	return fmt.Sprintf("agora-%d", actionID)
}

// FormatSpawnInstruction wraps a spawn brief with requester and origin thread
// context. Never returns an empty string or a string starting with '-'.
func FormatSpawnInstruction(threadID int64, subject, requester, brief string, briefMsgID int64) string {
	req := strings.TrimSpace(requester)
	if req == "" {
		req = "Agora"
	}
	b := strings.TrimSpace(brief)
	subj := strings.TrimSpace(subject)
	if threadID <= 0 {
		if b != "" {
			return fmt.Sprintf("Brief from %s:\n\n%s", req, b)
		}
		return fmt.Sprintf("Spawned by %s, without a brief or source thread.", req)
	}
	if b == "" {
		return fmt.Sprintf("Spawned by %s from thread %d %q, without a brief: read the thread (`agora read %d`) and follow its instructions.", req, threadID, subj, threadID)
	}
	ref := ""
	if briefMsgID > 0 {
		ref = fmt.Sprintf(" (msg %d)", briefMsgID)
	}
	return fmt.Sprintf("Brief from %s, thread %d %q%s:\n\n%s", req, threadID, subj, ref, b)
}

// ToolRequiresRepoApproval reports whether the CLI tool grants host-side trust
// in a repository and therefore requires explicit repository approval or a
// trusted root before spawning.
func ToolRequiresRepoApproval(tool string) bool {
	switch strings.ToLower(NormalizeToolAlias(tool)) {
	case "claude-code", "cursor-agent":
		return true
	default:
		return false
	}
}

func cleanRepoPathKey(raw string) string {
	p := RepoPathKey(raw)
	if p == "/" {
		return ""
	}
	return p
}

// PathUnderRoot reports whether targetPath equals root or is a descendant of root
// by path components, compared through RepoPathKey. A bare "/" root matches nothing.
func PathUnderRoot(targetPath, root string) bool {
	t := cleanRepoPathKey(targetPath)
	r := cleanRepoPathKey(root)
	if t == "" || r == "" {
		return false
	}
	return UnderRootPath(t, r)
}

func normalizeInventoryKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "depot", "repository":
		return "repository"
	case "racine", "root":
		return "root"
	case "racine_confiance", "trusted_root":
		return "trusted_root"
	case "outil", "tool":
		return "tool"
	default:
		return strings.ToLower(strings.TrimSpace(kind))
	}
}

func normalizeInventoryState(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "confirme", "confirmed":
		return "confirmed"
	case "exclu", "excluded":
		return "excluded"
	case "detecte", "detected":
		return "detected"
	default:
		return strings.ToLower(strings.TrimSpace(state))
	}
}

// CheckRepositoryApproval checks whether repoKey (normalized absolute path) is
// approved on a machine given its inventory choices. An explicit repository
// choice ("confirmed" or "excluded") is authoritative; otherwise a confirmed
// root paired with a confirmed trusted_root approves all repositories under it.
func CheckRepositoryApproval(repoKey string, choices []InventoryChoice) (bool, string) {
	key := cleanRepoPathKey(repoKey)
	if key == "" {
		return false, ""
	}
	confirmedRoots := make(map[string]bool)
	trustedRoots := make(map[string]bool)
	for _, c := range CollapseChoiceSpellings(choices) {
		k := normalizeInventoryKind(c.Kind)
		st := normalizeInventoryState(c.State)
		ck := cleanRepoPathKey(c.Key)
		if ck == "" {
			continue
		}
		switch k {
		case "repository":
			if ck == key {
				if st == "confirmed" {
					return true, ""
				}
				if st == "excluded" {
					return false, ""
				}
			}
		case "root":
			if st == "confirmed" {
				confirmedRoots[ck] = true
			}
		case "trusted_root":
			if st == "confirmed" {
				trustedRoots[ck] = true
			}
		}
	}
	for root := range confirmedRoots {
		if trustedRoots[root] && PathUnderRoot(key, root) {
			return true, root
		}
	}
	return false, ""
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// SessionTerminationState captures durable session fields required to decide
// whether termination dispatches a host process kill or closes in Agora only.
type SessionTerminationState struct {
	DeliveryBlocked string
	Capabilities    []byte
	LastSeenAt      time.Time
	EndedAt         *time.Time
}

// CanTerminateSession reports whether actor is authorized to terminate
// targetSessionID (ownership is verified separately). Operators and owning
// machines are allowed; agent sessions may only terminate themselves (or a
// session in their handoff lineage) or sessions spawned by their lineage.
func CanTerminateSession(actor Actor, targetSessionID int64, lineage []int64, launchRequesterSessionID *int64) bool {
	if actor.Kind == ActorOperator || actor.Kind == ActorMachine || actor.CanAdmin() {
		return true
	}
	if actor.Kind != ActorSession || actor.SessionID <= 0 {
		return false
	}
	inLineage := make(map[int64]bool, len(lineage)+1)
	inLineage[actor.SessionID] = true
	for _, id := range lineage {
		if id > 0 {
			inLineage[id] = true
		}
	}
	if inLineage[targetSessionID] {
		return true
	}
	if launchRequesterSessionID != nil && *launchRequesterSessionID > 0 && inLineage[*launchRequesterSessionID] {
		return true
	}
	return false
}

// sessionDeclaredWakeup parses session capabilities JSON to determine whether
// the host connector declared wakeup present (true), explicitly absent (false),
// or undeclared (nil).
func sessionDeclaredWakeup(rawCaps []byte) *bool {
	if len(rawCaps) == 0 {
		return nil
	}
	var root map[string]any
	if json.Unmarshal(rawCaps, &root) != nil {
		return nil
	}
	for _, key := range []string{"present", "presentes"} {
		if m, ok := root[key].(map[string]any); ok {
			if _, exists := m["agora/session.wakeup"]; exists {
				v := true
				return &v
			}
		}
	}
	for _, key := range []string{"missing", "absentes"} {
		if m, ok := root[key].(map[string]any); ok {
			if _, exists := m["agora/session.wakeup"]; exists {
				v := false
				return &v
			}
		}
	}
	return nil
}

// IsSessionProcessDead reports whether a session's underlying process is dead
// or non-wakeable and should be closed in Agora only (agora_seul mode).
// A delivery-blocked session is unreachable rather than dead. A session whose
// connector declared wakeup present is never treated as dead.
func IsSessionProcessDead(
	st SessionTerminationState,
	presenceLastSeen *time.Time,
	pulseState string,
	now time.Time,
	inactiveAfter time.Duration,
) bool {
	if strings.TrimSpace(st.DeliveryBlocked) != "" {
		return false
	}
	wakeup := sessionDeclaredWakeup(st.Capabilities)
	if wakeup != nil && *wakeup {
		return false
	}
	ps := strings.ToLower(strings.TrimSpace(pulseState))
	if ps == "alive_idle" || ps == "alive_busy" {
		return false
	}
	if ps == "dead" || ps == "unreachable" || ps == "inactive" || ps == "injoignable" {
		return true
	}
	if inactiveAfter <= 0 {
		inactiveAfter = DeadSessionInactiveAfter
	}
	lastSeen := st.LastSeenAt
	if presenceLastSeen != nil && presenceLastSeen.After(lastSeen) {
		lastSeen = *presenceLastSeen
	}
	if lastSeen.IsZero() {
		return false
	}
	if now.Sub(lastSeen) >= inactiveAfter {
		return true
	}
	return false
}

// UserLevelOverride records an operator's explicit tier assignment for a
// (tool, model_id) pair. Rank 0 disables the model from automatic arbitration.
type UserLevelOverride struct {
	OwnerUserID int64
	Tool        string
	ModelID     string
	Rank        int
	UpdatedAt   time.Time
}

// ArbitrationAuditEntry captures one automatic model arbitration decision
// persisted to arbitration_audit_log.
type ArbitrationAuditEntry struct {
	OwnerUserID     int64
	Kind            string
	RequestedLevel  string
	ChosenTool      string
	ChosenModel     string
	AccountProvider string
	Reason          string
	QuotaSnapshot   []byte
}

// LevelCandidate describes a (tool, model) candidate evaluated for one
// cognitive tier in the model-selection overview.
type LevelCandidate struct {
	Tool        string
	ModelID     string
	Provider    string
	Rank        int
	DefaultRank int
	Pressure    float64
	Saturated   bool
	Selected    bool
	Eligible    bool
	Overridden  bool
	Reason      string
}

// IsValidOverrideRank reports whether rank is allowed in user_level_overrides
// (0 = disabled, or one of the 5 canonical cognitive tier ranks 10..50).
func IsValidOverrideRank(rank int) bool {
	if rank == 0 {
		return true
	}
	_, ok := LevelRoles[rank]
	return ok
}

func overrideMatchesModel(ov UserLevelOverride, tool, modelID string) bool {
	ovTool := strings.ToLower(NormalizeToolAlias(ov.Tool))
	mTool := strings.ToLower(NormalizeToolAlias(tool))
	if ovTool == "" || mTool == "" || ovTool != mTool {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(ov.ModelID), strings.TrimSpace(modelID)) {
		return true
	}
	ovBare := BareModelID(ov.ModelID)
	mBare := BareModelID(modelID)
	return ovBare != "" && ovBare == mBare
}

// LookupUserLevelOverride returns the matching override for (tool, modelID), if any.
func LookupUserLevelOverride(overrides []UserLevelOverride, tool, modelID string) (UserLevelOverride, bool) {
	for _, ov := range overrides {
		if overrideMatchesModel(ov, tool, modelID) {
			return ov, true
		}
	}
	return UserLevelOverride{}, false
}

// ApplyUserLevelOverrides applies per-user rank overrides to a slice of
// candidate models. Models overridden to rank 0 are excluded (disabled); models
// overridden to a positive rank are moved to that rank. When includeExtra is
// true, positive-rank overrides not already present in models are appended.
func ApplyUserLevelOverrides(models []AvailableModel, overrides []UserLevelOverride, includeExtra bool) []AvailableModel {
	if len(overrides) == 0 {
		out := make([]AvailableModel, len(models))
		copy(out, models)
		return out
	}
	matchedOverride := make([]bool, len(overrides))
	out := make([]AvailableModel, 0, len(models)+len(overrides))
	for _, m := range models {
		var matched *UserLevelOverride
		for i := range overrides {
			if overrideMatchesModel(overrides[i], m.Tool, m.LevelID()) {
				matched = &overrides[i]
				matchedOverride[i] = true
				break
			}
		}
		if matched != nil {
			if matched.Rank == 0 {
				continue
			}
			m.Rank = matched.Rank
		}
		out = append(out, m)
	}
	if includeExtra {
		for i, ov := range overrides {
			if matchedOverride[i] || ov.Rank <= 0 {
				continue
			}
			normTool := NormalizeToolAlias(ov.Tool)
			prov := ProviderOfTool(normTool)
			if normTool == "" || prov == "" {
				continue
			}
			out = append(out, AvailableModel{
				ID:      strings.TrimSpace(ov.ModelID),
				Rank:    ov.Rank,
				Account: prov,
				Tool:    normTool,
			})
		}
	}
	return out
}

// EvaluateLevelCandidates evaluates all catalog (and overridden) models for a
// given cognitive tier rank, annotating each candidate with its eligibility,
// winner status, and structured reason (best_quota, runner_up, saturated,
// backup_provider, suspended, manual_only, disabled, zdr_excluded, out_of_catalog).
func (a Arbiter) EvaluateLevelCandidates(
	catalog []AvailableModel,
	overrides []UserLevelOverride,
	accounts map[string]QuotaAccount,
	rank int,
	choice *ArbitrationChoice,
	zdrRequired bool,
	inCatalog func(tool, modelID string) bool,
) []LevelCandidate {
	type evalItem struct {
		model       AvailableModel
		defaultRank int
		overridden  bool
		disabled    bool
	}

	matchedOverride := make([]bool, len(overrides))
	var items []evalItem
	for _, m := range catalog {
		defRank := m.Rank
		effRank := m.Rank
		overridden := false
		disabled := false
		for i := range overrides {
			if overrideMatchesModel(overrides[i], m.Tool, m.LevelID()) {
				matchedOverride[i] = true
				overridden = true
				if overrides[i].Rank == 0 {
					disabled = true
				} else {
					effRank = overrides[i].Rank
				}
				break
			}
		}
		if disabled {
			if LevelOfRank(defRank) == rank {
				m.Rank = 0
				items = append(items, evalItem{model: m, defaultRank: defRank, overridden: true, disabled: true})
			}
			continue
		}
		if LevelOfRank(effRank) == rank {
			m.Rank = effRank
			items = append(items, evalItem{model: m, defaultRank: defRank, overridden: overridden})
		}
	}
	for i, ov := range overrides {
		if matchedOverride[i] || ov.Rank <= 0 || LevelOfRank(ov.Rank) != rank {
			continue
		}
		normTool := NormalizeToolAlias(ov.Tool)
		prov := ProviderOfTool(normTool)
		if normTool == "" || prov == "" {
			continue
		}
		items = append(items, evalItem{
			model: AvailableModel{
				ID:      strings.TrimSpace(ov.ModelID),
				Rank:    ov.Rank,
				Account: prov,
				Tool:    normTool,
			},
			defaultRank: 0,
			overridden:  true,
		})
	}

	out := make([]LevelCandidate, 0, len(items))
	for _, it := range items {
		m := it.model
		p := math.Round(a.pressureOfModel(m, accounts)*10) / 10
		sat := a.isSaturatedModel(m, accounts)
		cand := LevelCandidate{
			Tool:        m.Tool,
			ModelID:     m.LevelID(),
			Provider:    m.Account,
			Rank:        m.Rank,
			DefaultRank: it.defaultRank,
			Pressure:    p,
			Saturated:   sat,
			Overridden:  it.overridden,
		}
		switch {
		case it.disabled:
			cand.Reason = "disabled"
		case a.Suspended[m.Account]:
			cand.Reason = "suspended"
		case a.ManualOnly[m.Account]:
			cand.Reason = "manual_only"
		case rank != FastRank && a.BackupProviders[m.Account]:
			cand.Reason = "backup_provider"
		case zdrRequired && (!ProviderGuaranteesZDR(m.Account) || !ToolGuaranteesZDR(m.Tool)):
			cand.Reason = "zdr_excluded"
		case inCatalog != nil && !inCatalog(m.Tool, m.ID):
			cand.Reason = "out_of_catalog"
		default:
			cand.Eligible = true
			if choice != nil &&
				strings.EqualFold(choice.Model.Tool, m.Tool) &&
				strings.EqualFold(choice.Model.Account, m.Account) &&
				BareModelID(choice.Model.LevelID()) == BareModelID(m.LevelID()) {
				cand.Selected = true
				cand.Reason = "best_quota"
			} else if sat {
				cand.Reason = "saturated"
			} else {
				cand.Reason = "runner_up"
			}
		}
		out = append(out, cand)
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Selected != out[j].Selected {
			return out[i].Selected
		}
		if out[i].Eligible != out[j].Eligible {
			return out[i].Eligible
		}
		if out[i].Eligible && out[j].Eligible {
			if out[i].Saturated != out[j].Saturated {
				return !out[i].Saturated
			}
			if out[i].Pressure != out[j].Pressure {
				return out[i].Pressure < out[j].Pressure
			}
		}
		return out[i].ModelID < out[j].ModelID
	})
	return out
}
