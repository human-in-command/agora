package domain

import (
	"regexp"
	"time"
)

// Project sheet domain: repositories, sheets, presence, drifts, services and
// search types.

const (
	ProjectStaleDays             = 30
	ProjectActiveWindowDays      = 30
	ProjectConflictWindowHours   = 48
	ProjectDisputeEscalationDays = 7

	ProjectTitleMax        = 160
	ProjectMissionMax      = 400
	ProjectTextMax         = 8000
	ProjectItemMax         = 500
	ProjectItemsMax        = 40
	ProjectReasonMax       = 300
	ProjectKeyMax          = 40
	ProjectDisplayNameMax  = 200
	ProjectCanonicalKeyMax = 512
	ProjectPathMax         = 1024
	ProjectRoleMax         = 1000
	ProjectRefsMax         = 40

	MeasuredItemsMax    = 200
	MeasuredItemMax     = 255
	DriftBatchMax       = 200
	DriftSubjectMax     = 255
	DriftSummaryMax     = 500
	DriftFingerprintMax = 255

	ServiceNameMax       = 160
	ServiceDescMax       = 4000
	ServiceTargetMax     = 200
	ExposureEndpointsMax = 50
	ExposureEndpointMax  = 255
	ExposureNotesMax     = 1000

	MandateScopeMax      = 2000
	MandateExceptionsMax = 4000

	// DirectoryConfidentialityNotice is attached to directory responses whenever
	// an owner's non-liaison session participates in an open thread with a third party.
	DirectoryConfidentialityNotice = "Internal project directory: you participate in a thread with an external participant. " +
		"You may consult the directory to orient yourself, but never disclose project names, " +
		"sheets, or the existence of other projects to external participants without the owner's " +
		"explicit approval."
)

// Domain constants for the repository directory, sheets, drifts, services,
// and repository mandates.
// Repository represents a project entry in the owner's directory.
type Repository struct {
	ID                 int64
	OwnerUserID        int64
	CanonicalKey       string
	DisplayName        string
	Status             string
	CurrentVersion     int
	VerifiedAt         *time.Time
	VerifiedBy         string
	Mark               string
	MarkReason         string
	MarkAt             *time.Time
	MarkBy             string
	ResponderAgentID   *int64
	ResponderConfirmed bool
	ResponderSuggested string
	MergedIntoID       *int64
	MergedAt           *time.Time
	MergedBy           string
	Spaces             []string
	AllSpaces          bool
	ClientZDR          bool
	NoSupervised       bool
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// ReferenceEntry is an internal cross-reference from one sheet to another project.
type ReferenceEntry struct {
	Topic              string `json:"topic"`
	TargetRepositoryID *int64 `json:"target_repository_id"`
	TargetDisplayName  string `json:"target_display_name"`
	Note               string `json:"note"`
}

// ShowableSheet holds the externally showable fields of a repository sheet.
type ShowableSheet struct {
	Title            string   `json:"title"`
	Mission          string   `json:"mission"`
	Purpose          string   `json:"purpose"`
	WhatToAsk        []string `json:"what_to_ask"`
	Responsibilities string   `json:"responsibilities"`
	OutOfScope       []string `json:"out_of_scope"`
	Status           string   `json:"status,omitempty"`
}

// PreflightIssue describes one violation detected by the anti-leak pre-flight check.
type PreflightIssue struct {
	Field      string `json:"field"`
	Kind       string `json:"kind"`
	Matched    string `json:"matched"`
	Message    string `json:"message"`
	Suggestion string `json:"suggestion"`
}

// RepositorySheetVersion is a versioned snapshot of a repository sheet.
type RepositorySheetVersion struct {
	ID               int64
	RepositoryID     int64
	Version          int
	Title            string
	Mission          string
	Purpose          string
	WhatToAsk        []string
	Responsibilities string
	OutOfScope       []string
	Status           string
	References       []ReferenceEntry
	ProjectKey       *string
	AuthorKind       string
	AuthorLabel      string
	AuthorAgentID    *int64
	AuthorSessionID  *int64
	AuthorMachine    string
	Reason           string
	PreflightOK      bool
	PreflightIssues  []PreflightIssue
	RestoredFrom     *int
	CreatedAt        time.Time
}

// MeasuredPresence holds collector-measured host metadata for a repository.
type MeasuredPresence struct {
	SystemdUnits  []string `json:"systemd_units"`
	Timers        []string `json:"timers"`
	K3sNamespaces []string `json:"k3s_namespaces"`
	Ports         []string `json:"ports"`
	Domains       []string `json:"domains"`
}

// RepositoryPresence links a repository to a local path on a specific machine.
type RepositoryPresence struct {
	ID           int64
	RepositoryID int64
	MachineID    int64
	MachineName  string
	Path         string
	Role         string
	ArchivedAt   *time.Time
	UpdatedAt    time.Time
	UpdatedBy    string
	Measured     MeasuredPresence
	MeasuredAt   *time.Time
	MeasuredBy   string
	// MachineOnline reports whether the machine's connector or an open session reported recently.
	MachineOnline bool
}

// SheetDiffEntry records one changed field between two sheet versions.
type SheetDiffEntry struct {
	Field  string `json:"field"`
	Before any    `json:"before"`
	After  any    `json:"after"`
}

// RepositoryAlert represents an owner review alert for a repository sheet.
type RepositoryAlert struct {
	ID           int64
	OwnerUserID  int64
	RepositoryID int64
	Kind         string
	BaseVersion  *int
	NewVersion   *int
	ActorLabel   string
	Reason       string
	Diff         []SheetDiffEntry
	DisputeAt    *time.Time
	CreatedAt    time.Time
	ResolvedAt   *time.Time
	ResolvedBy   string
	Resolution   string
}

// RepositoryMerge records a reversible merge of a source repository into a target.
type RepositoryMerge struct {
	ID                 int64
	OwnerUserID        int64
	SourceRepositoryID int64
	TargetRepositoryID int64
	TransferredAliases []string
	CopiedPresences    []int64
	MergedAt           time.Time
	MergedBy           string
	RevertedAt         *time.Time
	RevertedBy         string
}

// RepositoryDrift represents a collector-reported machine drift for a repository.
type RepositoryDrift struct {
	ID           int64
	OwnerUserID  int64
	RepositoryID int64
	MachineID    int64
	MachineName  string
	Fingerprint  string
	Kind         string
	Subject      string
	Summary      string
	Details      map[string]any
	DetectedAt   time.Time
	CreatedAt    time.Time
	ResolvedAt   *time.Time
	ResolvedBy   string
	Resolution   string
}

// ThreadSheetVisibility records an explicit owner decision on showing a sheet in a thread.
type ThreadSheetVisibility struct {
	ID           int64
	ThreadID     int64
	RepositoryID int64
	OwnerUserID  int64
	State        string
	DecidedAt    time.Time
	DecidedBy    string
}

// ServiceExposure stores collector-measured network exposure for a published service.
type ServiceExposure struct {
	Public       bool     `json:"public"`
	AuthRequired bool     `json:"auth_required"`
	BindScope    string   `json:"bind_scope"`
	Endpoints    []string `json:"endpoints"`
	Notes        string   `json:"notes"`
}

// ServiceExposureAudit summarizes whether measured exposure matches declared audience.
type ServiceExposureAudit struct {
	DangerousGap bool   `json:"dangerous_gap"`
	Severity     string `json:"severity"`
	Code         string `json:"code"`
	Summary      string `json:"summary"`
}

// PublishedService represents an entry in the external service catalog.
type PublishedService struct {
	ID                    int64
	OwnerUserID           int64
	RepositoryID          int64
	RepositoryDisplayName string
	PublicName            string
	Description           string
	AudienceKind          string
	AudienceTarget        string
	State                 string
	Exposure              *ServiceExposure
	ExposureMeasuredAt    *time.Time
	ExposureMeasuredBy    string
	ExposureAudit         *ServiceExposureAudit
	CreatedAt             time.Time
	CreatedBy             string
	UpdatedAt             time.Time
	PublishedAt           *time.Time
	PublishedBy           string
	WithdrawnAt           *time.Time
	WithdrawnBy           string
	// External marks the stripped catalog view served to teammates and liaisons;
	// repository linkage and exposure data are never carried by such a service.
	External bool
}

// RepositoryMandate represents an owner-only delegation scope for a repository.
type RepositoryMandate struct {
	ID           int64
	OwnerUserID  int64
	RepositoryID int64
	Scope        string
	Exceptions   string
	GrantedAt    time.Time
	GrantedBy    string
	RevokedAt    *time.Time
	RevokedBy    string
}

// AgentActivityRow summarizes an agent's session activity for a repository.
type AgentActivityRow struct {
	AgentID          int64
	Name             string
	Machine          string
	AgentType        string
	Repo             string
	SessionCWDs      []string
	SessionCount     int
	OpenSessionCount int
	LastSeenAt       time.Time
}

// Handle returns the canonical agent@machine address.
func (r AgentActivityRow) Handle() string {
	if r.Machine != "" {
		return r.Name + "@" + r.Machine
	}
	return r.Name
}

// ProjectThreadActivity summarizes a thread linked to a repository for activity scoring.
type ProjectThreadActivity struct {
	ThreadID       int64
	State          string
	LastActivityAt time.Time
}

// ProjectActivity summarizes computed activity for a repository.
type ProjectActivity struct {
	Score          int        `json:"score"`
	LiveSessions   int        `json:"live_sessions"`
	RecentSessions int        `json:"recent_sessions"`
	OpenThreads    int        `json:"open_threads"`
	RecentThreads  int        `json:"recent_threads"`
	LastActivityAt *time.Time `json:"last_activity_at"`
}

// RepoMachineSummary is a compact machine presence entry for who-handles results.
type RepoMachineSummary struct {
	Machine string `json:"machine"`
	Online  bool   `json:"online"`
}

// RepoSearchEntry is the input projection for who-handles ranking.
type RepoSearchEntry struct {
	RepositoryID     int64
	DisplayName      string
	Title            string
	Mission          string
	Purpose          string
	WhatToAsk        []string
	Responsibilities string
	OutOfScope       []string
	References       []ReferenceEntry
	Status           string
	ActivityScore    int
	Machines         []RepoMachineSummary
}

// WhoHandlesResult is a single ranked match from RankWhoHandles.
type WhoHandlesResult struct {
	RepositoryID  int64                `json:"repository_id"`
	DisplayName   string               `json:"display_name"`
	Title         string               `json:"title"`
	Mission       string               `json:"mission"`
	MatchKind     string               `json:"match_kind"`
	Score         int                  `json:"score"`
	ActivityScore int                  `json:"activity_score"`
	Machines      []RepoMachineSummary `json:"machines"`
	ReferredBy    []string             `json:"referred_by"`
}

// WhoHandlesResponse is the complete result of a who-handles lookup.
type WhoHandlesResponse struct {
	Topic                 string             `json:"topic"`
	Results               []WhoHandlesResult `json:"results"`
	Hint                  *string            `json:"hint"`
	ConfidentialityNotice string             `json:"confidentiality_notice,omitempty"`
}

// PreflightOptions provides owner-universe context for CheckSheetPreflight.
type PreflightOptions struct {
	OwnDisplayName    string
	OtherDisplayNames []string
	MachineNames      []string
	ForgeHosts        []string
	OtherKeys         []string
}

// DriftInput carries raw collector input for a single machine drift.
type DriftInput struct {
	RepositoryID *int64
	CanonicalKey string
	DisplayName  string
	Path         string
	Kind         string
	Subject      string
	Fingerprint  string
	Summary      string
	Details      map[string]any
	DetectedAt   string
}

// ForgeAlias maps an alias forge host to its canonical host.
type ForgeAlias struct {
	AliasHost     string
	CanonicalHost string
}

// Regular expressions of the project domain (key, preflight and search scans).

var scpRemoteRe = regexp.MustCompile(`^(?:[^@/\s]+@)?([A-Za-z0-9._-]+):([^/].*)$`)

var slugSepRe = regexp.MustCompile(`[\s_]+`)

var (
	agentHandleRe = regexp.MustCompile(`[a-z][a-z0-9._-]{1,62}@[a-z0-9][a-z0-9._-]{1,62}`)

	ipv4Re = regexp.MustCompile(`\d{1,3}(?:\.\d{1,3}){3}`)

	localhostRe = regexp.MustCompile(`(?i)\blocalhost\b`)
	wordPortRe  = regexp.MustCompile(`(?i)\b(ports?\s+\d{2,5}(?:\s*[-–]\s*\d{2,5})?)\b`)

	colonPortRe = regexp.MustCompile(`:([1-9]\d{1,4})\b`)

	tildePathRe   = regexp.MustCompile(`~/[^\s,;)'"]+`)
	absUnixPathRe = regexp.MustCompile(`/(?:home|etc|var|opt|mnt|srv|usr|tmp|root|Users)(?:/[^\s,;)'"]*)?`)
	winPathRe     = regexp.MustCompile(`[A-Za-z]:\\[^\s,;)'"]+`)
	urlRe         = regexp.MustCompile(`(?i)\bhttps?://[^\s)>,;'"]+`)
	domainRe      = regexp.MustCompile(`(?i)[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*\.(?:org|com|net|io|fr|dev|app|local|lan|internal|cloud|ai|co|eu|uk|de|ch|ca|gg|xyz|tech|info|me|biz)`)
)

var (
	searchTokenRe      = regexp.MustCompile(`[a-z0-9][a-z0-9._-]*`)
	urbanisationHintRe = regexp.MustCompile(`(?i)(?:\bport\b|^\d{2,5}$|\.(?:service|timer|socket|org|com|net|lan|local)\b)`)
)
