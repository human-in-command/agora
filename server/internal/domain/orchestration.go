package domain

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Orchestration domain: tool accounts, installations, quota windows, actions,
// handoffs and the arbiter types, plus spawn naming and instructions.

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
	HandoffStateNote       = "handoff_note"
	HandoffStateLaunch     = "launch"
	HandoffStateHibernated = "hibernated"
	HandoffStateDone       = "done"
	HandoffStateAbandoned  = "abandoned"
)

// HandoffTrigger enumerates durable handoff trigger kinds.
const (
	HandoffTriggerManual    = "manual"
	HandoffTriggerAuto      = "auto"
	HandoffTriggerHibernate = "hibernate"
)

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
	// Weight holds for the whole provider; "" is WeightNormal.
	Weight LaunchWeight
	// BillingTier is the connector-detected cost family (local, free, paid); "" defaults to paid.
	BillingTier BillingTier
	// BillingTierOverride is the optional operator override (free, paid); "" means Auto.
	BillingTierOverride BillingTier
	// BillingTierOverrideAt records when BillingTierOverride was last updated by an operator.
	BillingTierOverrideAt *time.Time
	// PreferredTool is the optional tool assigned to this account by the operator.
	PreferredTool string
	// AutoPick enables automatic selection of an unmeasured free-tier account.
	AutoPick  bool
	CreatedAt time.Time
}

// Installation represents a tool installed on a machine with SemVer compatibility metadata.
type Installation struct {
	ID               int64
	MachineID        int64
	MachineName      string
	Tool             string
	Version          string
	ToolAccountID    *int64
	Accounts         []InstallationAccount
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
	// Handoff-note reminder tracking (#858): the initial signal breadcrumb
	// that asked for the note, when the connector cursor acknowledged it, and
	// when the single dedicated reminder was claimed.
	NoteSignalBCID    *int64
	NoteSignalAckedAt *time.Time
	NoteRemindedAt    *time.Time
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
	Provider string
	Quotas   map[string]float64
	Resets   map[string]*time.Time
	Now      time.Time
	Scopes   map[string]QuotaAccount
}

// ArbitrationSession holds the open-session state used to count the sessions at work on
// each subscription.
type ArbitrationSession struct {
	SessionID        int64
	Adapter          string
	AgentType        string
	Model            string
	MachineID        int64
	ToolAccountID    *int64
	StartedAt        time.Time
	LastOwnMessageAt *time.Time
}

// AvailableModel is a (tool, model) candidate served by a provider account.
type AvailableModel struct {
	ID string
	// Rank is the base cognitive tier rank the model serves.
	Rank int
	// UpToRank is the optional upper cognitive tier rank the model also serves
	// (strictly greater than Rank and strictly less than MaxRank); 0 means single-tier.
	UpToRank     int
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
	// LevelsServed is the set of ranks the model serves after the owner's
	// per-level choices (ApplyLevelChoices, #838): the catalog range plus the
	// chosen levels, minus the levels taken by another chosen model or emptied
	// ("no model"). Not computed (0) — ServesRank then falls back to
	// Rank/UpToRank; computed-but-empty — the model serves nothing, and Rank
	// still carries the catalog rank (the max guardrail reads it).
	LevelsServed LevelsServed
}

// ServesRank reports whether m serves the requested cognitive tier rank: from
// LevelsServed when the owner's level choices were applied (#838), else natively
// at its base level (including sub-level notches) or within its up_to range
// (which never reaches MaxRank).
func (m AvailableModel) ServesRank(rank int) bool {
	if m.LevelsServed.Computed() {
		return m.LevelsServed.Has(rank)
	}
	if m.Rank <= 0 || rank <= 0 {
		return false
	}
	base := LevelOfRank(m.Rank)
	if base == 0 {
		return false
	}
	if base == rank {
		return true
	}
	return m.UpToRank > base && m.UpToRank < MaxRank && rank > base && rank <= m.UpToRank
}

// Arbiter holds configurable model arbitration policies.
type Arbiter struct {
	ManualOnly map[string]bool
	// Suspended lists providers whose every account is suspended: they are
	// never candidates, whatever the rank.
	Suspended map[string]bool
	// Unknown lists providers whose filling is unknown (UnknownFillings): only a
	// named tool or model takes them.
	Unknown map[string]bool
	// Supervised lists providers a company supervises, when the work is for no known
	// project (ForProject): only a named tool or model takes them.
	Supervised map[string]bool
	// ZDROnly enables fail-closed ZDR allowlist filtering via ZDRAllowed when
	// the project requires ClientZDR (ForProject).
	ZDROnly    bool
	ZDRAllowed map[string]bool
	// Weights is how often the owner wants each provider picked (LaunchWeights).
	Weights map[string]LaunchWeight
	// PreferredTools is the tool its owner set on each subscription (PreferredToolsOf).
	PreferredTools map[string]string
	// LastLaunch is the date of the last launch on each provider, read from the
	// launches already recorded: free subscriptions without a quota reading take
	// turns by it (#970).
	LastLaunch map[string]time.Time
	// AccountTiers maps each provider to its billing tier (local, free, paid).
	// Absent defaults to paid.
	AccountTiers map[string]BillingTier
	// LocalUnavailable maps each unavailable local provider to its reason
	// (unknown_availability, local_unavailable, local_busy, local_full).
	LocalUnavailable map[string]string
	// QuotaPaused marks free-tier providers currently paused after a quota refusal.
	QuotaPaused   map[string]bool
	RankTolerance int
}

// ArbitrationChoice is the selected candidate, with its subscription's filling and pace
// (nil without a reading).
type ArbitrationChoice struct {
	Model   AvailableModel
	Filling *float64
	Pace    *float64
	// Unavailable says why no model of the requested level was taken, when
	// Model is a fallback.
	Unavailable string
}

// NewDefaultArbiter returns an Arbiter that keeps nothing out of the choice.
func NewDefaultArbiter() Arbiter {
	return Arbiter{
		ManualOnly:       map[string]bool{},
		Suspended:        map[string]bool{},
		Unknown:          map[string]bool{},
		ZDRAllowed:       map[string]bool{},
		Weights:          map[string]LaunchWeight{},
		PreferredTools:   map[string]string{},
		LastLaunch:       map[string]time.Time{},
		AccountTiers:     map[string]BillingTier{},
		LocalUnavailable: map[string]string{},
		QuotaPaused:      map[string]bool{},
	}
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
			return "odea-" + slug
		}
		return "odea"
	}
	if slug != "" {
		return fmt.Sprintf("odea-%d-%s", actionID, slug)
	}
	return fmt.Sprintf("odea-%d", actionID)
}

// FormatSpawnInstruction wraps a spawn brief with requester and origin thread
// context. Never returns an empty string or a string starting with '-'.
func FormatSpawnInstruction(threadID int64, subject, requester, brief string, briefMsgID int64) string {
	req := strings.TrimSpace(requester)
	if req == "" {
		req = "Odea"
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
		return fmt.Sprintf("Spawned by %s from thread %q (#%d), without a brief: read the thread (`odea read %d`) and follow its instructions.", req, subj, threadID, threadID)
	}
	ref := ""
	if briefMsgID > 0 {
		ref = fmt.Sprintf(" (msg %d)", briefMsgID)
	}
	return fmt.Sprintf("Brief from %s, thread %q (#%d)%s:\n\n%s", req, subj, threadID, ref, b)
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
