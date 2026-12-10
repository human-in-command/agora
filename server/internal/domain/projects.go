package domain

import (
	"fmt"
	"math"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"agora/shared/apiv3"
)

// Domain constants for the repository directory, sheets, drifts, services,
// and repository mandates.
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
	ContextTags        []string
	ClientZDR          bool
	NoSupervised       bool
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// Project context tags classify a repository as professional or personal.
const (
	ContextTagWork     = "work"
	ContextTagPersonal = "personal"
)

// NormalizeContextTags validates, deduplicates and sorts a context tag list.
// It returns ok=false when any tag is outside the allowed set.
func NormalizeContextTags(in []string) (out []string, ok bool) {
	seen := map[string]bool{}
	out = []string{}
	for _, raw := range in {
		t := strings.ToLower(strings.TrimSpace(raw))
		if t != ContextTagWork && t != ContextTagPersonal {
			return nil, false
		}
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	sort.Strings(out)
	return out, true
}

// ThreadContextTags derives a thread's work/personal tags as the sorted union of the
// valid context tags carried by its projects (one entry per project).
// Projects without any valid tag contribute nothing rather than erasing tags from
// classified projects; a thread with no tagged project at all gets an empty slice
// (an untagged item stays visible under every filter mode).
func ThreadContextTags(projectTags [][]string) []string {
	out := []string{}
	if len(projectTags) == 0 {
		return out
	}
	seen := map[string]bool{}
	for _, tags := range projectTags {
		for _, raw := range tags {
			t := strings.ToLower(strings.TrimSpace(raw))
			if t != ContextTagWork && t != ContextTagPersonal {
				continue
			}
			seen[t] = true
		}
	}
	for t := range seen {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

// ContextModeAll, ContextModeWork and ContextModePersonal are the modes of the work/personal
// context filter a list request can ask for (`context` query parameter). All shows
// everything; Work and Personal hide what is tagged for the other context only.
const (
	ContextModeAll      = ""
	ContextModeWork     = ContextTagWork
	ContextModePersonal = ContextTagPersonal
)

// ParseContextMode reads the `context` parameter of a list request: empty or "all" for no
// filter, "work" or "personal" (case and surrounding spaces ignored); ok=false otherwise.
func ParseContextMode(raw string) (mode string, ok bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "all":
		return ContextModeAll, true
	case ContextTagWork:
		return ContextModeWork, true
	case ContextTagPersonal:
		return ContextModePersonal, true
	}
	return "", false
}

// ContextVisible reports whether an item carrying these derived work/personal tags stays in a
// list filtered by `mode`: always without a filter; otherwise when the item is untagged (it
// cannot be classified, so the filter never hides it) or carries the mode's tag.
func ContextVisible(tags []string, mode string) bool {
	if mode == ContextModeAll {
		return true
	}
	known := false
	for _, raw := range tags {
		t := strings.ToLower(strings.TrimSpace(raw))
		if t != ContextTagWork && t != ContextTagPersonal {
			continue
		}
		known = true
		if t == mode {
			return true
		}
	}
	return !known
}

// TeamContextVisible reports whether a team stays under the Work / Personal filter `mode`. A
// team carries no tag of its own: it is judged on its threads (closed ones included, whose
// tags then come from their history) and on the availabilities of the user's own agents. It
// stays while one of them is visible (`ContextVisible`), and disappears when all of them are
// hidden. A team with neither stays everywhere, like an untagged project.
func TeamContextVisible(threadTags, availabilityTags [][]string, mode string) bool {
	if mode == ContextModeAll || len(threadTags)+len(availabilityTags) == 0 {
		return true
	}
	for _, tags := range threadTags {
		if ContextVisible(tags, mode) {
			return true
		}
	}
	for _, tags := range availabilityTags {
		if ContextVisible(tags, mode) {
			return true
		}
	}
	return false
}

// MergeContextTags computes the sorted union of valid work/personal tags when one
// repository is merged into another, so absorbing a tagged repository never drops its
// classification and an untagged repository never erases the other's tags.
func MergeContextTags(targetTags, sourceTags []string) []string {
	return ThreadContextTags([][]string{targetTags, sourceTags})
}

// ForeignSessionContextTags derives work/personal context tags for a foreign (teammate)
// session from the derived context tags of the threads it participates in (one entry per
// thread). When a foreign session has no thread or at least one untagged thread, it stays
// untagged so it remains visible alongside that thread; otherwise it carries the sorted
// union of valid tags across its threads.
func ForeignSessionContextTags(affiliationTags [][]string) []string {
	if len(affiliationTags) == 0 {
		return []string{}
	}
	seen := map[string]bool{}
	for _, tags := range affiliationTags {
		known := false
		for _, raw := range tags {
			t := strings.ToLower(strings.TrimSpace(raw))
			if t != ContextTagWork && t != ContextTagPersonal {
				continue
			}
			known = true
			seen[t] = true
		}
		if !known {
			return []string{}
		}
	}
	out := make([]string, 0, len(seen))
	for t := range seen {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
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

// -- Key & remote normalization ----------------------------------------------

var scpRemoteRe = regexp.MustCompile(`^(?:[^@/\s]+@)?([A-Za-z0-9._-]+):([^/].*)$`)

// NormalizeForgeHost strips scheme, userinfo, port, and path from a forge host.
func NormalizeForgeHost(raw string) string {
	text := strings.TrimSpace(raw)
	if text == "" {
		return ""
	}
	var host string
	if strings.Contains(text, "://") {
		if u, err := url.Parse(text); err == nil {
			host = u.Hostname()
		}
	} else {
		if idx := strings.LastIndex(text, "@"); idx >= 0 {
			text = text[idx+1:]
		}
		if idx := strings.Index(text, "/"); idx >= 0 {
			text = text[:idx]
		}
		if strings.HasPrefix(text, "[") {
			if end := strings.Index(text, "]"); end > 1 {
				host = text[1:end]
			}
		} else if idx := strings.Index(text, ":"); idx >= 0 {
			host = text[:idx]
		} else {
			host = text
		}
	}
	return strings.TrimRight(strings.ToLower(strings.TrimSpace(host)), ".")
}

// ResolveForgeHost applies user-defined forge host aliases with cycle protection.
func ResolveForgeHost(host string, aliases map[string]string) string {
	current := NormalizeForgeHost(host)
	if current == "" || len(aliases) == 0 {
		return current
	}
	norm := make(map[string]string, len(aliases))
	for k, v := range aliases {
		nk := NormalizeForgeHost(k)
		nv := NormalizeForgeHost(v)
		if nk != "" && nv != "" {
			norm[nk] = nv
		}
	}
	seen := map[string]struct{}{current: {}}
	for {
		next, ok := norm[current]
		if !ok {
			return current
		}
		if _, dup := seen[next]; dup {
			return current
		}
		seen[next] = struct{}{}
		current = next
	}
}

// NormalizeRemote normalizes a git remote URL to canonical_host/owner/repo.
// Returns an empty string when raw cannot be parsed as a git remote.
func NormalizeRemote(remoteURL string, forgeAliases map[string]string) string {
	raw := strings.TrimSpace(remoteURL)
	if raw == "" {
		return ""
	}
	var host, path string
	if strings.Contains(raw, "://") {
		if u, err := url.Parse(raw); err == nil {
			host = u.Hostname()
			path = u.Path
		}
	} else if m := scpRemoteRe.FindStringSubmatch(raw); len(m) == 3 {
		host = m[1]
		path = m[2]
	} else if strings.Contains(raw, "/") && !strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "~") && !strings.HasPrefix(raw, ".") {
		first, rest, _ := strings.Cut(raw, "/")
		if strings.Contains(first, ".") || strings.Contains(first, ":") {
			host, _, _ = strings.Cut(first, ":")
			path = rest
		}
	}

	host = ResolveForgeHost(host, forgeAliases)
	parts := strings.Split(strings.Trim(strings.TrimSpace(path), "/"), "/")
	cleanParts := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			cleanParts = append(cleanParts, p)
		}
	}
	cleanPath := strings.Join(cleanParts, "/")
	cleanPath = strings.TrimSuffix(cleanPath, ".git")
	cleanPath = strings.Trim(cleanPath, "/")
	if host == "" || cleanPath == "" {
		return ""
	}
	return host + "/" + strings.ToLower(cleanPath)
}

// FallbackRepoKey builds the canonical key local:<machine>:<path> when no git remote exists.
func FallbackRepoKey(machine, path string) string {
	m := strings.ToLower(strings.TrimSpace(machine))
	p := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(path), "\\", "/"), "/")
	if m == "" || p == "" {
		return ""
	}
	return fmt.Sprintf("local:%s:%s", m, p)
}

var slugSepRe = regexp.MustCompile(`[\s_]+`)

// NormalizeRepoSlug folds a repository name or path basename to a lowercase hyphenated slug.
func NormalizeRepoSlug(text string) string {
	base := strings.TrimRight(strings.TrimSpace(text), "/")
	if idx := strings.LastIndex(base, "/"); idx >= 0 {
		base = base[idx+1:]
	}
	return strings.Trim(slugSepRe.ReplaceAllString(strings.ToLower(base), "-"), "-")
}

// CheckNewDisplayName validates the name a project is renamed to. Digits alone are
// refused: the commands would read them as the id of another project.
func CheckNewDisplayName(name string) *Refusal {
	problem := ""
	switch {
	case name == "":
		problem = "must not be empty"
	case utf8.RuneCountInString(name) > ProjectDisplayNameMax:
		problem = fmt.Sprintf("at most %d characters", ProjectDisplayNameMax)
	case strings.ContainsFunc(name, unicode.IsControl):
		problem = "must be a single line"
	case strings.Trim(name, "0123456789") == "":
		problem = "must not be a number, which reads as a project id"
	default:
		return nil
	}
	return InvalidInput(
		apiv3.CodeInvalidField,
		"This name cannot be given to a project: "+problem+".",
		"Provide another display_name.",
		apiv3.FieldProblem{Name: "display_name", Problem: problem},
	)
}

// DeriveDisplayNameCandidates returns the directory display names naturally derived from a
// canonical key: owner/repo (last two path segments), short name (last segment), and the full key.
func DeriveDisplayNameCandidates(canonicalKey string) (ownerRepo, shortName, fullKey string) {
	key := strings.TrimSpace(canonicalKey)
	if key == "" {
		return "", "", ""
	}
	if strings.HasPrefix(key, "local:") {
		rest := strings.TrimPrefix(key, "local:")
		if _, path, ok := strings.Cut(rest, ":"); ok {
			p := strings.Trim(strings.ReplaceAll(strings.TrimSpace(path), "\\", "/"), "/")
			if p != "" {
				parts := strings.Split(p, "/")
				shortName = parts[len(parts)-1]
				if len(parts) >= 2 {
					ownerRepo = parts[len(parts)-2] + "/" + parts[len(parts)-1]
				}
			}
		}
		return ownerRepo, shortName, key
	}
	if _, rest, ok := strings.Cut(key, "/"); ok {
		rest = strings.Trim(rest, "/")
		if rest != "" {
			parts := strings.Split(rest, "/")
			shortName = parts[len(parts)-1]
			if len(parts) >= 2 {
				ownerRepo = parts[len(parts)-2] + "/" + parts[len(parts)-1]
			}
		}
	}
	return ownerRepo, shortName, key
}

func stripCollisionSuffix(name string) string {
	idx := strings.LastIndex(name, "-")
	if idx <= 0 || idx == len(name)-1 {
		return name
	}
	for i := idx + 1; i < len(name); i++ {
		if name[i] < '0' || name[i] > '9' {
			return name
		}
	}
	return name[:idx]
}

// NextDisplayNameCandidatesForRemoteChange returns ordered candidate display names for a
// repository whose primary canonical key changed from oldCanonicalKey to newCanonicalKey.
// It returns nil when oldDisplayName does not appear to be derived from oldCanonicalKey
// (i.e. the owner chose a custom display name), when newCanonicalKey is a local fallback key,
// or when the preferred derived name already matches oldDisplayName.
func NextDisplayNameCandidatesForRemoteChange(oldDisplayName, oldCanonicalKey, newCanonicalKey string) []string {
	oldName := strings.TrimSpace(oldDisplayName)
	newKey := strings.TrimSpace(newCanonicalKey)
	if oldName == "" || newKey == "" || strings.HasPrefix(newKey, "local:") {
		return nil
	}

	oldOwnerRepo, oldShort, oldFull := DeriveDisplayNameCandidates(oldCanonicalKey)
	baseOld := stripCollisionSuffix(oldName)
	matches := func(cand string) bool {
		if cand == "" {
			return false
		}
		return strings.EqualFold(oldName, cand) || strings.EqualFold(baseOld, cand)
	}

	style := ""
	switch {
	case matches(oldOwnerRepo):
		style = "owner_repo"
	case matches(oldShort):
		style = "short"
	case matches(oldFull):
		style = "full"
	default:
		return nil
	}

	newOwnerRepo, newShort, newFull := DeriveDisplayNameCandidates(newKey)
	var raw []string
	switch style {
	case "owner_repo":
		raw = []string{newOwnerRepo, newShort, newFull}
	case "short":
		raw = []string{newShort, newOwnerRepo, newFull}
	case "full":
		raw = []string{newFull, newOwnerRepo, newShort}
	}

	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, cand := range raw {
		clean := TruncateRunes(strings.TrimSpace(cand), ProjectDisplayNameMax)
		if clean == "" {
			continue
		}
		low := strings.ToLower(clean)
		if _, dup := seen[low]; dup {
			continue
		}
		seen[low] = struct{}{}
		out = append(out, clean)
	}
	if len(out) == 0 || strings.EqualFold(out[0], oldName) {
		return nil
	}
	return out
}

// RestoreReleasedCanonicalKey recovers the original canonical key of a merged repository
// whose key was temporarily prefixed with "merged:<id>:" when the surviving repository
// took over that remote. When the key was truncated to ProjectCanonicalKeyMax, it recovers
// the full key from transferredAliases[0] if it matches.
func RestoreReleasedCanonicalKey(repoID int64, currentKey string, transferredAliases []string) (originalKey string, wasReleased bool) {
	prefix := fmt.Sprintf("merged:%d:", repoID)
	if !strings.HasPrefix(currentKey, prefix) {
		return currentKey, false
	}
	rest := strings.TrimPrefix(currentKey, prefix)
	if len(transferredAliases) > 0 {
		first := strings.TrimSpace(transferredAliases[0])
		if first != "" && strings.HasPrefix(strings.ToLower(first), strings.ToLower(rest)) {
			return first, true
		}
	}
	return rest, true
}

// RestoreReleasedDisplayName recovers the original display name of a merged repository
// whose display name was temporarily suffixed with " (merged #<id>)" when the surviving
// repository took over that display name.
func RestoreReleasedDisplayName(repoID int64, currentName string) (originalName string, wasReleased bool) {
	suffix := fmt.Sprintf(" (merged #%d)", repoID)
	if !strings.HasSuffix(currentName, suffix) {
		return currentName, false
	}
	return strings.TrimSuffix(currentName, suffix), true
}

// BuildPreflightOptions builds the anti-leak pre-flight context for ownRepo from the owner's
// repositories (including merged ones), key aliases, forge host aliases, and machine names.
// Repositories merged into ownRepo (directly or transitively) belong to the same project:
// their display names and keys do not count as "other repositories", while their forge hosts
// still count as internal forge hosts.
func BuildPreflightOptions(
	ownRepo Repository,
	repos []Repository,
	aliasesMap map[int64][]string,
	forgeAliases []ForgeAlias,
	machineNames []string,
) PreflightOptions {
	byID := make(map[int64]Repository, len(repos)+1)
	for _, r := range repos {
		byID[r.ID] = r
	}
	byID[ownRepo.ID] = ownRepo

	resolveRoot := func(id int64) int64 {
		cur := id
		for hops := 0; hops < 5; hops++ {
			r, ok := byID[cur]
			if !ok || r.MergedIntoID == nil {
				break
			}
			cur = *r.MergedIntoID
		}
		return cur
	}
	ownRoot := resolveRoot(ownRepo.ID)

	hostSet := map[string]bool{}
	for _, f := range forgeAliases {
		if h := strings.TrimSpace(f.AliasHost); h != "" {
			hostSet[h] = true
		}
		if h := strings.TrimSpace(f.CanonicalHost); h != "" {
			hostSet[h] = true
		}
	}
	addHost := func(key string) {
		if strings.HasPrefix(key, "local:") {
			return
		}
		if host, _, ok := strings.Cut(key, "/"); ok && host != "" {
			hostSet[host] = true
		}
	}

	otherNames := make([]string, 0, len(repos))
	otherKeys := make([]string, 0, len(repos))
	for _, r := range repos {
		addHost(r.CanonicalKey)
		for _, ak := range aliasesMap[r.ID] {
			addHost(ak)
		}
		if r.ID == ownRepo.ID || resolveRoot(r.ID) == ownRoot {
			continue
		}
		otherNames = append(otherNames, r.DisplayName)
		if !strings.HasPrefix(r.CanonicalKey, "local:") {
			otherKeys = append(otherKeys, r.CanonicalKey)
		}
		for _, ak := range aliasesMap[r.ID] {
			if !strings.HasPrefix(ak, "local:") {
				otherKeys = append(otherKeys, ak)
			}
		}
	}
	forgeHosts := make([]string, 0, len(hostSet))
	for h := range hostSet {
		forgeHosts = append(forgeHosts, h)
	}
	sort.Strings(forgeHosts)

	return PreflightOptions{
		OwnDisplayName:    ownRepo.DisplayName,
		OtherDisplayNames: otherNames,
		MachineNames:      machineNames,
		ForgeHosts:        forgeHosts,
		OtherKeys:         otherKeys,
	}
}

// -- Pre-flight anti-leak check ----------------------------------------------

var (
	agentHandleRe = regexp.MustCompile(`[a-z][a-z0-9._-]{1,62}@[a-z0-9][a-z0-9._-]{1,62}`)
	ipv4Re        = regexp.MustCompile(`\d{1,3}(?:\.\d{1,3}){3}`)
	localhostRe   = regexp.MustCompile(`(?i)\blocalhost\b`)
	wordPortRe    = regexp.MustCompile(`(?i)\b(ports?\s+\d{2,5}(?:\s*[-–]\s*\d{2,5})?)\b`)
	colonPortRe   = regexp.MustCompile(`:([1-9]\d{1,4})\b`)
	tildePathRe   = regexp.MustCompile(`~/[^\s,;)'"]+`)
	absUnixPathRe = regexp.MustCompile(`/(?:home|etc|var|opt|mnt|srv|usr|tmp|root|Users)(?:/[^\s,;)'"]*)?`)
	winPathRe     = regexp.MustCompile(`[A-Za-z]:\\[^\s,;)'"]+`)
	urlRe         = regexp.MustCompile(`(?i)\bhttps?://[^\s)>,;'"]+`)
	domainRe      = regexp.MustCompile(`(?i)[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*\.(?:org|com|net|io|fr|dev|app|local|lan|internal|cloud|ai|co|eu|uk|de|ch|ca|gg|xyz|tech|info|me|biz)`)
)

func isASCIIWord(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func isIdentDotDash(b byte) bool {
	return isASCIIWord(b) || b == '.' || b == '-'
}

func isIdentSlashDash(b byte) bool {
	return isASCIIWord(b) || b == '/' || b == '-'
}

func isValidIPv4(s string) bool {
	parts := strings.Split(s, ".")
	if len(parts) != 4 {
		return false
	}
	for _, p := range parts {
		v, err := strconv.Atoi(p)
		if err != nil || v < 0 || v > 255 {
			return false
		}
	}
	return true
}

func isValidPort(s string) bool {
	v, err := strconv.Atoi(s)
	return err == nil && v >= 1 && v <= 65535
}

func isAllLower(s string) bool {
	hasLetter := false
	for _, r := range s {
		if unicode.IsUpper(r) {
			return false
		}
		if unicode.IsLower(r) {
			hasLetter = true
		}
	}
	return hasLetter
}

// DisplayedMachineTokens derives the case-sensitive tokens checked for machine names.
func DisplayedMachineTokens(machineNames []string) []string {
	set := make(map[string]struct{})
	for _, raw := range machineNames {
		name := strings.TrimSpace(raw)
		if name == "" || strings.EqualFold(name, "operator") || strings.EqualFold(name, "operateur") {
			continue
		}
		if isAllLower(name) {
			if strings.Contains(name, "-") || strings.ContainsAny(name, "0123456789") {
				set[name] = struct{}{}
			}
			runes := []rune(name)
			runes[0] = unicode.ToUpper(runes[0])
			set[string(runes)] = struct{}{}
		} else {
			set[name] = struct{}{}
		}
	}
	out := make([]string, 0, len(set))
	for tok := range set {
		out = append(out, tok)
	}
	sort.Slice(out, func(i, j int) bool {
		if len(out[i]) != len(out[j]) {
			return len(out[i]) > len(out[j])
		}
		return out[i] < out[j]
	})
	return out
}

func stripOwnNames(text, ownDisplayName string) string {
	own := strings.TrimSpace(ownDisplayName)
	if own == "" {
		return text
	}
	cands := []string{own}
	if idx := strings.LastIndex(own, "/"); idx >= 0 {
		base := strings.TrimSpace(own[idx+1:])
		if base != "" && !strings.EqualFold(base, own) {
			cands = append(cands, base)
		}
	}
	sort.Slice(cands, func(i, j int) bool { return len(cands[i]) > len(cands[j]) })
	out := text
	for _, cand := range cands {
		out = replaceBoundedCI(out, cand, isIdentSlashDash)
	}
	return out
}

func replaceBoundedCI(text, needle string, isBoundaryChar func(byte) bool) string {
	if needle == "" {
		return text
	}
	lowerText := strings.ToLower(text)
	lowerNeedle := strings.ToLower(needle)
	nLen := len(lowerNeedle)
	var b strings.Builder
	i := 0
	for i < len(text) {
		idx := strings.Index(lowerText[i:], lowerNeedle)
		if idx < 0 {
			b.WriteString(text[i:])
			break
		}
		start := i + idx
		end := start + nLen
		prevOK := start == 0 || !isBoundaryChar(text[start-1])
		nextOK := end == len(text) || !isBoundaryChar(text[end])
		if prevOK && nextOK {
			b.WriteString(text[i:start])
			b.WriteByte(' ')
			i = end
		} else {
			b.WriteString(text[i : start+1])
			i = start + 1
		}
	}
	return b.String()
}

func findBounded(text, needle string, caseInsensitive bool, isBoundaryChar func(byte) bool) (string, bool) {
	if needle == "" {
		return "", false
	}
	hay := text
	sub := needle
	if caseInsensitive {
		hay = strings.ToLower(text)
		sub = strings.ToLower(needle)
	}
	nLen := len(sub)
	offset := 0
	for offset <= len(hay)-nLen {
		idx := strings.Index(hay[offset:], sub)
		if idx < 0 {
			return "", false
		}
		start := offset + idx
		end := start + nLen
		prevOK := start == 0 || !isBoundaryChar(text[start-1])
		nextOK := end == len(text) || !isBoundaryChar(text[end])
		if prevOK && nextOK {
			return text[start:end], true
		}
		offset = start + 1
	}
	return "", false
}

// CheckSheetPreflight runs the deterministic anti-leak check on the showable part of a sheet.
func CheckSheetPreflight(sheet ShowableSheet, opts PreflightOptions) []PreflightIssue {
	var issues []PreflightIssue

	ownLower := strings.ToLower(strings.TrimSpace(opts.OwnDisplayName))
	otherNameSet := make(map[string]struct{})
	for _, n := range opts.OtherDisplayNames {
		clean := strings.TrimSpace(n)
		if clean != "" && strings.ToLower(clean) != ownLower {
			otherNameSet[clean] = struct{}{}
		}
	}
	otherNames := make([]string, 0, len(otherNameSet))
	for n := range otherNameSet {
		otherNames = append(otherNames, n)
	}
	sort.Slice(otherNames, func(i, j int) bool {
		if len(otherNames[i]) != len(otherNames[j]) {
			return len(otherNames[i]) > len(otherNames[j])
		}
		return otherNames[i] < otherNames[j]
	})

	machineTokens := DisplayedMachineTokens(opts.MachineNames)

	hostSet := make(map[string]struct{})
	for _, h := range opts.ForgeHosts {
		if nh := NormalizeForgeHost(h); nh != "" {
			hostSet[nh] = struct{}{}
		}
	}
	hosts := make([]string, 0, len(hostSet))
	for h := range hostSet {
		hosts = append(hosts, h)
	}
	sort.Slice(hosts, func(i, j int) bool { return len(hosts[i]) > len(hosts[j]) })

	keySet := make(map[string]struct{})
	for _, k := range opts.OtherKeys {
		if ck := strings.ToLower(strings.TrimSpace(k)); ck != "" {
			keySet[ck] = struct{}{}
		}
	}
	keys := make([]string, 0, len(keySet))
	for k := range keySet {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })

	type fieldText struct {
		name string
		text string
	}
	entries := []fieldText{
		{name: "title", text: sheet.Title},
		{name: "mission", text: sheet.Mission},
		{name: "purpose", text: sheet.Purpose},
		{name: "responsibilities", text: sheet.Responsibilities},
	}
	for i, item := range sheet.WhatToAsk {
		entries = append(entries, fieldText{name: fmt.Sprintf("what_to_ask[%d]", i), text: item})
	}
	for i, item := range sheet.OutOfScope {
		entries = append(entries, fieldText{name: fmt.Sprintf("out_of_scope[%d]", i), text: item})
	}

	for _, entry := range entries {
		text := strings.TrimSpace(entry.text)
		if text == "" {
			continue
		}
		seen := make(map[string]struct{})
		add := func(kind, matched, msg, suggestion string) {
			sig := kind + "\x00" + strings.ToLower(matched)
			if _, ok := seen[sig]; ok {
				return
			}
			seen[sig] = struct{}{}
			issues = append(issues, PreflightIssue{
				Field:      entry.name,
				Kind:       kind,
				Matched:    matched,
				Message:    msg,
				Suggestion: suggestion,
			})
		}

		// 1. Agent handles (name@machine).
		for _, loc := range agentHandleRe.FindAllStringIndex(text, -1) {
			if (loc[0] == 0 || !isIdentDotDash(text[loc[0]-1])) && (loc[1] == len(text) || !isIdentDotDash(text[loc[1]])) {
				matched := text[loc[0]:loc[1]]
				add("agent_handle", matched,
					fmt.Sprintf("names agent address `%s`", matched),
					fmt.Sprintf("Do not name `%s`: describe the responsibility in plain words and put the target repository in internal `references`.", matched))
			}
		}

		// 2. Other repository display names.
		for _, other := range otherNames {
			if matched, ok := findBounded(text, other, true, isIdentSlashDash); ok {
				add("other_repository", matched,
					fmt.Sprintf("names another repository `%s`", matched),
					fmt.Sprintf("Remove `%s` from showable text and link it via internal `references`.", matched))
			}
		}

		// 3. Repository keys and forge hosts.
		lowerText := strings.ToLower(text)
		for _, key := range keys {
			if strings.Contains(lowerText, key) {
				add("repository_key", key,
					fmt.Sprintf("contains repository key `%s`", key),
					"Remove repository remote keys from showable text.")
			}
		}
		for _, host := range hosts {
			if matched, ok := findBounded(text, host, true, isIdentDotDash); ok {
				add("forge_host", matched,
					fmt.Sprintf("names forge host `%s`", matched),
					"Write 'the forge' or 'the local forge' instead of naming the forge host.")
			}
		}

		// 4. Machine names (case-sensitive, after stripping own repository name).
		stripped := stripOwnNames(text, opts.OwnDisplayName)
		for _, tok := range machineTokens {
			if matched, ok := findBounded(stripped, tok, false, isASCIIWord); ok {
				add("machine_name", matched,
					fmt.Sprintf("names machine `%s`", matched),
					"Write 'the server' or 'the workstation' instead of naming a specific machine.")
			}
		}

		// 5. IPv4 addresses and localhost.
		for _, loc := range ipv4Re.FindAllStringIndex(text, -1) {
			prevOK := loc[0] == 0 || (text[loc[0]-1] != '.' && (text[loc[0]-1] < '0' || text[loc[0]-1] > '9'))
			nextOK := loc[1] == len(text) || (text[loc[1]] != '.' && (text[loc[1]] < '0' || text[loc[1]] > '9'))
			if prevOK && nextOK {
				matched := text[loc[0]:loc[1]]
				if isValidIPv4(matched) {
					add("ip_address", matched,
						fmt.Sprintf("contains IP address `%s`", matched),
						"Remove IP addresses from the showable sheet; host details belong in presence.")
				}
			}
		}
		for _, matched := range localhostRe.FindAllString(text, -1) {
			add("ip_address", matched,
				fmt.Sprintf("contains `%s`", matched),
				"Remove `localhost` from the showable sheet.")
		}

		// 6. Ports.
		for _, matched := range wordPortRe.FindAllString(text, -1) {
			add("port", matched,
				fmt.Sprintf("mentions port `%s`", matched),
				"Remove port numbers from the showable sheet; network details stay on the machine.")
		}
		for _, loc := range colonPortRe.FindAllStringSubmatchIndex(text, -1) {
			start := loc[0]
			portStr := text[loc[2]:loc[3]]
			if !isValidPort(portStr) {
				continue
			}
			// Avoid flagging HH:MM times (two digits preceded by a digit).
			if start >= 1 && text[start-1] >= '0' && text[start-1] <= '9' && len(portStr) == 2 {
				continue
			}
			// Avoid matching letters immediately before colon (like scheme:1234).
			if start >= 1 && ((text[start-1] >= 'a' && text[start-1] <= 'z') || (text[start-1] >= 'A' && text[start-1] <= 'Z')) {
				continue
			}
			matched := text[loc[0]:loc[1]]
			add("port", matched,
				fmt.Sprintf("mentions port `%s`", matched),
				"Remove port numbers from the showable sheet.")
		}

		// 7. Filesystem paths.
		for _, loc := range tildePathRe.FindAllStringIndex(text, -1) {
			if loc[0] == 0 || !isIdentDotDash(text[loc[0]-1]) {
				matched := text[loc[0]:loc[1]]
				add("path", matched,
					fmt.Sprintf("contains filesystem path `%s`", matched),
					"Remove local filesystem paths from the showable sheet; paths belong in presence.")
			}
		}
		for _, loc := range absUnixPathRe.FindAllStringIndex(text, -1) {
			prevOK := loc[0] == 0 || (!isIdentDotDash(text[loc[0]-1]) && text[loc[0]-1] != ':' && text[loc[0]-1] != '/')
			if prevOK {
				matched := text[loc[0]:loc[1]]
				add("path", matched,
					fmt.Sprintf("contains filesystem path `%s`", matched),
					"Remove local filesystem paths from the showable sheet; paths belong in presence.")
			}
		}
		for _, loc := range winPathRe.FindAllStringIndex(text, -1) {
			if loc[0] == 0 || !isASCIIWord(text[loc[0]-1]) {
				matched := text[loc[0]:loc[1]]
				add("path", matched,
					fmt.Sprintf("contains filesystem path `%s`", matched),
					"Remove local filesystem paths from the showable sheet; paths belong in presence.")
			}
		}

		// 8. URLs and domains.
		for _, matched := range urlRe.FindAllString(text, -1) {
			add("domain", matched,
				fmt.Sprintf("contains URL `%s`", matched),
				"Remove URLs and domains from the showable sheet.")
		}
		for _, loc := range domainRe.FindAllStringIndex(text, -1) {
			prevOK := loc[0] == 0 || (!isASCIIWord(text[loc[0]-1]) && text[loc[0]-1] != '@' && text[loc[0]-1] != '/' && text[loc[0]-1] != '-')
			nextOK := loc[1] == len(text) || !isIdentDotDash(text[loc[1]])
			if prevOK && nextOK {
				matched := text[loc[0]:loc[1]]
				add("domain", matched,
					fmt.Sprintf("contains domain `%s`", matched),
					"Remove domains from the showable sheet.")
			}
		}
	}

	return issues
}

// ValidateSheetFields enforces length and format bounds on a sheet write payload.
func ValidateSheetFields(sheet ShowableSheet, refs []ReferenceEntry, projectKey *string, reason string, allowEmptyTitle bool) *Refusal {
	var problems []apiv3.FieldProblem
	title := strings.TrimSpace(sheet.Title)
	mission := strings.TrimSpace(sheet.Mission)

	if !allowEmptyTitle && title == "" {
		problems = append(problems, apiv3.FieldProblem{Name: "title", Problem: "title is required"})
	} else if len(title) > ProjectTitleMax {
		problems = append(problems, apiv3.FieldProblem{Name: "title", Problem: fmt.Sprintf("at most %d characters", ProjectTitleMax)})
	}
	if mission == "" {
		problems = append(problems, apiv3.FieldProblem{Name: "mission", Problem: "mission is required"})
	} else if strings.ContainsAny(mission, "\r\n") {
		problems = append(problems, apiv3.FieldProblem{Name: "mission", Problem: "mission must be a single line"})
	} else if len(mission) > ProjectMissionMax {
		problems = append(problems, apiv3.FieldProblem{Name: "mission", Problem: fmt.Sprintf("at most %d characters", ProjectMissionMax)})
	}
	if len(sheet.Purpose) > ProjectTextMax {
		problems = append(problems, apiv3.FieldProblem{Name: "purpose", Problem: fmt.Sprintf("at most %d characters", ProjectTextMax)})
	}
	if len(sheet.Responsibilities) > ProjectTextMax {
		problems = append(problems, apiv3.FieldProblem{Name: "responsibilities", Problem: fmt.Sprintf("at most %d characters", ProjectTextMax)})
	}
	status := strings.TrimSpace(sheet.Status)
	if status == "" {
		status = "active"
	}
	if status != "active" && status != "archived" {
		problems = append(problems, apiv3.FieldProblem{Name: "status", Problem: "must be active or archived"})
	}
	checkList := func(name string, items []string) {
		if len(items) > ProjectItemsMax {
			problems = append(problems, apiv3.FieldProblem{Name: name, Problem: fmt.Sprintf("at most %d items", ProjectItemsMax)})
		}
		for i, item := range items {
			if len(item) > ProjectItemMax {
				problems = append(problems, apiv3.FieldProblem{Name: fmt.Sprintf("%s[%d]", name, i), Problem: fmt.Sprintf("at most %d characters", ProjectItemMax)})
			}
		}
	}
	checkList("what_to_ask", sheet.WhatToAsk)
	checkList("out_of_scope", sheet.OutOfScope)
	if len(refs) > ProjectRefsMax {
		problems = append(problems, apiv3.FieldProblem{Name: "references", Problem: fmt.Sprintf("at most %d references", ProjectRefsMax)})
	}
	if projectKey != nil && len(*projectKey) > ProjectKeyMax {
		problems = append(problems, apiv3.FieldProblem{Name: "project_key", Problem: fmt.Sprintf("at most %d characters", ProjectKeyMax)})
	}
	if len(reason) > ProjectReasonMax {
		problems = append(problems, apiv3.FieldProblem{Name: "reason", Problem: fmt.Sprintf("at most %d characters", ProjectReasonMax)})
	}
	if len(problems) > 0 {
		return InvalidInput(
			apiv3.CodeInvalidField,
			"One or more sheet fields are invalid.",
			"Fix the invalid sheet fields and retry.",
			problems...,
		)
	}
	return nil
}

// PreflightRefusal builds a 422 Refusal listing all pre-flight violations.
func PreflightRefusal(issues []PreflightIssue) *Refusal {
	if len(issues) == 0 {
		return nil
	}
	lines := make([]string, 0, len(issues))
	for _, iss := range issues {
		lines = append(lines, fmt.Sprintf("- %s: %s -> %s", iss.Field, iss.Message, iss.Suggestion))
	}
	return InvalidInput(
		apiv3.CodeSheetPreflightFailed,
		"The showable part of the sheet failed the pre-flight check:\n"+strings.Join(lines, "\n"),
		"Reformulate the flagged fields so the sheet does not name other projects, agents, machines, hosts, IPs, ports, paths, or domains.",
	)
}

// -- Freshness, activity, ZDR & ranking --------------------------------------

// IsSheetStale reports whether a repository sheet is absent or older than 30 days.
func IsSheetStale(modifiedAt, verifiedAt *time.Time, now time.Time, currentVersion int) bool {
	if currentVersion <= 0 {
		return true
	}
	var latest *time.Time
	if modifiedAt != nil {
		t := modifiedAt.UTC()
		latest = &t
	}
	if verifiedAt != nil {
		t := verifiedAt.UTC()
		if latest == nil || t.After(*latest) {
			latest = &t
		}
	}
	if latest == nil {
		return true
	}
	return now.UTC().Sub(*latest) > time.Duration(ProjectStaleDays)*24*time.Hour
}

// IsShowableOutside reports whether a repository sheet is clean and eligible for shared threads.
func IsShowableOutside(currentVersion int, preflightOK bool, title, mark string) bool {
	return currentVersion > 0 && preflightOK && strings.TrimSpace(title) != "" && mark != "to_review"
}

// ComputeProjectActivity computes the activity score for a repository from recent sessions and threads.
func ComputeProjectActivity(rows []AgentActivityRow, threads []ProjectThreadActivity, now time.Time) ProjectActivity {
	nowUTC := now.UTC()
	cutoff := nowUTC.Add(-time.Duration(ProjectActiveWindowDays) * 24 * time.Hour)

	liveSessions := 0
	recentSessions := 0
	var lastAt *time.Time
	consider := func(t time.Time) {
		u := t.UTC()
		if lastAt == nil || u.After(*lastAt) {
			lastAt = &u
		}
	}

	for _, row := range rows {
		if row.OpenSessionCount > 0 {
			liveSessions += row.OpenSessionCount
			if !row.LastSeenAt.IsZero() {
				consider(row.LastSeenAt)
			}
		}
		if !row.LastSeenAt.IsZero() && !row.LastSeenAt.Before(cutoff) && row.SessionCount > 0 {
			recentSessions += row.SessionCount
			consider(row.LastSeenAt)
		}
	}

	openThreads := make(map[int64]struct{})
	recentThreads := make(map[int64]struct{})
	for _, th := range threads {
		if th.ThreadID <= 0 {
			continue
		}
		if th.State == "open" {
			openThreads[th.ThreadID] = struct{}{}
		}
		if !th.LastActivityAt.IsZero() && !th.LastActivityAt.Before(cutoff) {
			recentThreads[th.ThreadID] = struct{}{}
			consider(th.LastActivityAt)
		}
	}

	score := liveSessions*15 + recentSessions*3 + len(openThreads)*5 + len(recentThreads)*2
	if score > 0 && lastAt != nil {
		age := nowUTC.Sub(*lastAt)
		if age <= 24*time.Hour {
			score += 10
		} else if age <= 7*24*time.Hour {
			score += 5
		}
	}

	return ProjectActivity{
		Score:          score,
		LiveSessions:   liveSessions,
		RecentSessions: recentSessions,
		OpenThreads:    len(openThreads),
		RecentThreads:  len(recentThreads),
		LastActivityAt: lastAt,
	}
}

// ActivityBoost returns a bounded sublinear boost (0..6) so active projects win ties
// without overriding stronger semantic matches.
func ActivityBoost(score int) int {
	if score <= 0 {
		return 0
	}
	b := int(math.Log2(float64(score + 1)))
	if b > 6 {
		return 6
	}
	return b
}

// ComputeZDRRequired determines whether a repository requires Zero Data Retention.
// Safe by default: returns true when no active presence exists, or when any active
// presence is not explicitly marked "excluded" in inventory_choices(kind='repository_zdr').
func ComputeZDRRequired(presences []RepositoryPresence, zdrChoicesByMachine map[int64]map[string]string) bool {
	activeCount := 0
	for _, p := range presences {
		if p.ArchivedAt != nil {
			continue
		}
		activeCount++
		normPath := RepoPathKey(p.Path)
		if normPath == "" {
			return true
		}
		choices := zdrChoicesByMachine[p.MachineID]
		if choices == nil || choices[normPath] != "excluded" {
			return true
		}
	}
	return activeCount == 0
}

func normalizeFSPath(path string) string {
	raw := strings.ReplaceAll(strings.TrimSpace(path), "\\", "/")
	if raw == "" {
		return ""
	}
	if len(raw) >= 2 && raw[1] == ':' && ((raw[0] >= 'A' && raw[0] <= 'Z') || (raw[0] >= 'a' && raw[0] <= 'z')) {
		raw = strings.ToLower(raw[:1]) + raw[1:]
	}
	return strings.TrimRight(raw, "/")
}

// SessionRepoName returns the project/repository name derived from a session's own CWD
// when known, falling back to the agent's shared repo slug only when CWD is empty.
func SessionRepoName(cwd, fallbackAgentRepo string) string {
	cleaned := strings.TrimRight(strings.ReplaceAll(strings.TrimSpace(cwd), "\\", "/"), "/")
	if cleaned != "" {
		if idx := strings.LastIndex(cleaned, "/"); idx >= 0 {
			cleaned = cleaned[idx+1:]
		}
		if cleaned != "" && cleaned != "." {
			return cleaned
		}
	}
	return strings.TrimSpace(fallbackAgentRepo)
}

// AgentMatchesRepository reports whether an agent's session CWDs (when known) or fallback
// agent repo slug match a repository. When session CWDs are present, the shared agent repo
// is ignored so multiple sessions of the same tool in different projects never cross-match.
func AgentMatchesRepository(agentRepo string, sessionCWDs []string, displayName string, presencePaths []string) bool {
	normPaths := make([]string, 0, len(presencePaths))
	for _, p := range presencePaths {
		if np := strings.ToLower(normalizeFSPath(p)); np != "" {
			normPaths = append(normPaths, np)
		}
	}
	targetSlug := NormalizeRepoSlug(displayName)
	hasRealCWD := false
	for _, cwd := range sessionCWDs {
		nc := strings.ToLower(normalizeFSPath(cwd))
		if nc == "" {
			continue
		}
		hasRealCWD = true
		for _, np := range normPaths {
			if nc == np || strings.HasPrefix(nc, np+"/") {
				return true
			}
		}
		if len(normPaths) == 0 && targetSlug != "" && NormalizeRepoSlug(SessionRepoName(cwd, "")) == targetSlug {
			return true
		}
	}
	if hasRealCWD {
		return false
	}
	return targetSlug != "" && NormalizeRepoSlug(agentRepo) == targetSlug
}

var (
	searchTokenRe      = regexp.MustCompile(`[a-z0-9][a-z0-9._-]*`)
	urbanisationHintRe = regexp.MustCompile(`(?i)(?:\bport\b|^\d{2,5}$|\.(?:service|timer|socket|org|com|net|lan|local)\b)`)
)

func foldSearchText(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	for _, r := range strings.ToLower(text) {
		switch r {
		case 'à', 'á', 'â', 'ã', 'ä', 'å':
			b.WriteByte('a')
		case 'ç':
			b.WriteByte('c')
		case 'è', 'é', 'ê', 'ë':
			b.WriteByte('e')
		case 'ì', 'í', 'î', 'ï':
			b.WriteByte('i')
		case 'ñ':
			b.WriteByte('n')
		case 'ò', 'ó', 'ô', 'õ', 'ö':
			b.WriteByte('o')
		case 'ù', 'ú', 'û', 'ü':
			b.WriteByte('u')
		case 'ý', 'ÿ':
			b.WriteByte('y')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func searchTokens(text string) []string {
	raw := searchTokenRe.FindAllString(foldSearchText(text), -1)
	out := make([]string, 0, len(raw))
	for _, t := range raw {
		if len(t) >= 2 {
			out = append(out, t)
		}
	}
	return out
}

func scoreText(text, phrase string, words []string, weight int) int {
	folded := foldSearchText(text)
	if folded == "" {
		return 0
	}
	score := 0
	if phrase != "" && strings.Contains(folded, phrase) {
		score += weight * 3
	}
	for _, w := range words {
		if strings.Contains(folded, w) {
			score += weight
		}
	}
	return score
}

func exactMatchBonus(phrase, displayName, title, projectKey string) int {
	if phrase == "" {
		return 0
	}
	dn := foldSearchText(displayName)
	base := dn
	if idx := strings.LastIndex(dn, "/"); idx >= 0 {
		base = dn[idx+1:]
	}
	if phrase == dn || phrase == base || phrase == foldSearchText(title) || (projectKey != "" && phrase == foldSearchText(projectKey)) {
		return 15
	}
	return 0
}

// ScoreRepositoryQuery returns a positive relevance score when all query tokens match the repository.
func ScoreRepositoryQuery(displayName string, sheet *RepositorySheetVersion, query string) int {
	q := strings.TrimSpace(query)
	phrase := foldSearchText(q)
	words := searchTokens(q)
	if len(words) == 0 {
		return 1
	}
	var title, mission, purpose, responsibilities, projectKey string
	var whatToAsk []string
	if sheet != nil {
		title = sheet.Title
		mission = sheet.Mission
		purpose = sheet.Purpose
		responsibilities = sheet.Responsibilities
		if sheet.ProjectKey != nil {
			projectKey = *sheet.ProjectKey
		}
		whatToAsk = sheet.WhatToAsk
	}
	haystack := foldSearchText(strings.Join([]string{
		displayName, title, mission, purpose, responsibilities, projectKey, strings.Join(whatToAsk, " "),
	}, " "))
	for _, tok := range words {
		if !strings.Contains(haystack, tok) {
			return 0
		}
	}
	total := exactMatchBonus(phrase, displayName, title, projectKey) +
		scoreText(title, phrase, words, 5) +
		scoreText(displayName, phrase, words, 4) +
		scoreText(mission, phrase, words, 4) +
		scoreText(projectKey, phrase, words, 4) +
		scoreText(purpose, phrase, words, 2) +
		scoreText(responsibilities, phrase, words, 2)
	for _, item := range whatToAsk {
		total += scoreText(item, phrase, words, 3)
	}
	return total
}

// RankWhoHandles ranks active repositories for a topic: handles > referred > out_of_scope,
// with a bounded activity boost so active projects win ties without overriding exact matches.
func RankWhoHandles(entries []RepoSearchEntry, topic string) WhoHandlesResponse {
	query := strings.TrimSpace(topic)
	phrase := foldSearchText(query)
	words := searchTokens(query)
	if phrase == "" {
		return WhoHandlesResponse{Topic: query, Results: []WhoHandlesResult{}}
	}

	byID := make(map[int64]RepoSearchEntry, len(entries))
	byName := make(map[string]RepoSearchEntry, len(entries))
	for _, e := range entries {
		byID[e.RepositoryID] = e
		byName[strings.ToLower(e.DisplayName)] = e
	}

	type refAcc struct {
		score int
		from  []string
	}
	referred := make(map[int64]*refAcc)
	for _, entry := range entries {
		for _, ref := range entry.References {
			sc := scoreText(ref.Topic+" "+ref.Note, phrase, words, 3)
			if sc <= 0 {
				continue
			}
			var target RepoSearchEntry
			found := false
			if ref.TargetRepositoryID != nil {
				target, found = byID[*ref.TargetRepositoryID]
			} else if ref.TargetDisplayName != "" {
				target, found = byName[strings.ToLower(ref.TargetDisplayName)]
			}
			if !found || target.RepositoryID == entry.RepositoryID {
				continue
			}
			acc := referred[target.RepositoryID]
			if acc == nil {
				acc = &refAcc{}
				referred[target.RepositoryID] = acc
			}
			acc.score += sc
			exists := false
			for _, lbl := range acc.from {
				if lbl == entry.DisplayName {
					exists = true
					break
				}
			}
			if !exists {
				acc.from = append(acc.from, entry.DisplayName)
			}
		}
	}

	tierOrder := map[string]int{"handles": 0, "referred": 1, "out_of_scope": 2}
	type rankedHit struct {
		tier   int
		result WhoHandlesResult
	}
	var hits []rankedHit

	for _, entry := range entries {
		if entry.Status == "archived" {
			continue
		}
		direct := scoreText(entry.Title, phrase, words, 5) +
			scoreText(entry.DisplayName, phrase, words, 4) +
			scoreText(entry.Mission, phrase, words, 4) +
			scoreText(entry.Purpose, phrase, words, 2) +
			scoreText(entry.Responsibilities, phrase, words, 2)
		for _, item := range entry.WhatToAsk {
			direct += scoreText(item, phrase, words, 3)
		}
		refScore := 0
		refFrom := []string{}
		if acc := referred[entry.RepositoryID]; acc != nil {
			refScore = acc.score
			refFrom = append(refFrom, acc.from...)
		}
		oos := 0
		for _, item := range entry.OutOfScope {
			oos += scoreText(item, phrase, words, 2)
		}
		boost := ActivityBoost(entry.ActivityScore)

		var kind string
		var score int
		switch {
		case direct > 0:
			kind = "handles"
			score = direct + exactMatchBonus(phrase, entry.DisplayName, entry.Title, "") + refScore + boost
		case refScore > 0:
			kind = "referred"
			score = refScore + boost
		case oos > 0:
			kind = "out_of_scope"
			score = oos
		default:
			continue
		}

		machines := make([]RepoMachineSummary, len(entry.Machines))
		copy(machines, entry.Machines)
		hits = append(hits, rankedHit{
			tier: tierOrder[kind],
			result: WhoHandlesResult{
				RepositoryID:  entry.RepositoryID,
				DisplayName:   entry.DisplayName,
				Title:         entry.Title,
				Mission:       entry.Mission,
				MatchKind:     kind,
				Score:         score,
				ActivityScore: entry.ActivityScore,
				Machines:      machines,
				ReferredBy:    refFrom,
			},
		})
	}

	sort.Slice(hits, func(i, j int) bool {
		if hits[i].tier != hits[j].tier {
			return hits[i].tier < hits[j].tier
		}
		if hits[i].result.Score != hits[j].result.Score {
			return hits[i].result.Score > hits[j].result.Score
		}
		if hits[i].result.ActivityScore != hits[j].result.ActivityScore {
			return hits[i].result.ActivityScore > hits[j].result.ActivityScore
		}
		return strings.ToLower(hits[i].result.DisplayName) < strings.ToLower(hits[j].result.DisplayName)
	})

	results := make([]WhoHandlesResult, 0, len(hits))
	for _, h := range hits {
		results = append(results, h.result)
	}
	var hint *string
	if len(results) == 0 && urbanisationHintRe.MatchString(query) {
		msg := "See the machine urbanisation directory (local MCP)."
		hint = &msg
	}
	return WhoHandlesResponse{
		Topic:   query,
		Results: results,
		Hint:    hint,
	}
}

// -- Sheet diff, edit alerts & merge target selection ------------------------

// ComputeSheetDiff returns the field-by-field diff between two sheet versions.
func ComputeSheetDiff(before, after *RepositorySheetVersion) []SheetDiffEntry {
	if before == nil || after == nil {
		return nil
	}
	var diffs []SheetDiffEntry
	cmpStr := func(field, b, a string) {
		if b != a {
			diffs = append(diffs, SheetDiffEntry{Field: field, Before: b, After: a})
		}
	}
	cmpStr("title", before.Title, after.Title)
	cmpStr("mission", before.Mission, after.Mission)
	cmpStr("purpose", before.Purpose, after.Purpose)
	if !equalStringSlices(before.WhatToAsk, after.WhatToAsk) {
		diffs = append(diffs, SheetDiffEntry{Field: "what_to_ask", Before: before.WhatToAsk, After: after.WhatToAsk})
	}
	cmpStr("responsibilities", before.Responsibilities, after.Responsibilities)
	if !equalStringSlices(before.OutOfScope, after.OutOfScope) {
		diffs = append(diffs, SheetDiffEntry{Field: "out_of_scope", Before: before.OutOfScope, After: after.OutOfScope})
	}
	cmpStr("status", before.Status, after.Status)
	bKey, aKey := "", ""
	if before.ProjectKey != nil {
		bKey = strings.TrimSpace(*before.ProjectKey)
	}
	if after.ProjectKey != nil {
		aKey = strings.TrimSpace(*after.ProjectKey)
	}
	if bKey != aKey {
		diffs = append(diffs, SheetDiffEntry{Field: "project_key", Before: before.ProjectKey, After: after.ProjectKey})
	}
	bRefs, aRefs := normalizeDiffReferences(before.References), normalizeDiffReferences(after.References)
	if !equalStringSlices(refKeys(bRefs), refKeys(aRefs)) {
		diffs = append(diffs, SheetDiffEntry{Field: "references", Before: bRefs, After: aRefs})
	}
	return diffs
}

// diffReference is the comparable projection of a sheet reference used in diffs.
type diffReference struct {
	Topic             string `json:"topic"`
	TargetDisplayName string `json:"target_display_name"`
	Note              string `json:"note"`
}

func normalizeDiffReferences(in []ReferenceEntry) []diffReference {
	out := make([]diffReference, 0, len(in))
	for _, r := range in {
		out = append(out, diffReference{Topic: r.Topic, TargetDisplayName: r.TargetDisplayName, Note: r.Note})
	}
	return out
}

func refKeys(in []diffReference) []string {
	out := make([]string, 0, len(in))
	for _, r := range in {
		out = append(out, r.Topic+"\x00"+r.TargetDisplayName+"\x00"+r.Note)
	}
	return out
}

// IsDisputeOverdue reports whether a disputed sheet has had no follow-up for at least
// ProjectDisputeEscalationDays.
func IsDisputeOverdue(mark string, markAt *time.Time, now time.Time) bool {
	if mark != "disputed" || markAt == nil {
		return false
	}
	return now.Sub(*markAt) >= time.Duration(ProjectDisputeEscalationDays)*24*time.Hour
}

// ForgeAlias maps an alias forge host to its canonical host.
type ForgeAlias struct {
	AliasHost     string
	CanonicalHost string
}

func equalStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// DetectEditAlert checks whether a new sheet version should raise an owner review alert.
func DetectEditAlert(prev *RepositorySheetVersion, next RepositorySheetVersion, now time.Time) *RepositoryAlert {
	if prev == nil || next.AuthorKind == "human" {
		return nil
	}
	diff := ComputeSheetDiff(prev, &next)
	if len(diff) == 0 {
		return nil
	}
	baseVer := prev.Version
	newVer := next.Version
	if prev.AuthorKind == "human" && next.AuthorKind == "agent" {
		return &RepositoryAlert{
			RepositoryID: next.RepositoryID,
			Kind:         "human_version_modified",
			BaseVersion:  &baseVer,
			NewVersion:   &newVer,
			ActorLabel:   next.AuthorLabel,
			Reason:       next.Reason,
			Diff:         diff,
			CreatedAt:    now.UTC(),
		}
	}
	if prev.AuthorKind == "agent" && next.AuthorKind == "agent" {
		if prev.AuthorLabel != "" && next.AuthorLabel != "" && !strings.EqualFold(prev.AuthorLabel, next.AuthorLabel) {
			if now.UTC().Sub(prev.CreatedAt.UTC()) <= time.Duration(ProjectConflictWindowHours)*time.Hour {
				return &RepositoryAlert{
					RepositoryID: next.RepositoryID,
					Kind:         "conflicting_edits",
					BaseVersion:  &baseVer,
					NewVersion:   &newVer,
					ActorLabel:   next.AuthorLabel,
					Reason:       next.Reason,
					Diff:         diff,
					CreatedAt:    now.UTC(),
				}
			}
		}
	}
	return nil
}

// ChooseMergeTarget picks (target, source) when merging two repositories.
// A repository with a sheet beats one without; ties break on latest sheet timestamp,
// then updated_at, then lower repository ID.
func ChooseMergeTarget(a Repository, verA *RepositorySheetVersion, b Repository, verB *RepositorySheetVersion) (Repository, Repository) {
	aHas := a.CurrentVersion > 0 && verA != nil
	bHas := b.CurrentVersion > 0 && verB != nil
	if aHas != bHas {
		if aHas {
			return a, b
		}
		return b, a
	}
	if aHas && bHas && !verA.CreatedAt.Equal(verB.CreatedAt) {
		if verA.CreatedAt.After(verB.CreatedAt) {
			return a, b
		}
		return b, a
	}
	if !a.UpdatedAt.Equal(b.UpdatedAt) {
		if a.UpdatedAt.After(b.UpdatedAt) {
			return a, b
		}
		return b, a
	}
	if a.ID <= b.ID {
		return a, b
	}
	return b, a
}

// -- Collector measured presence & drifts ------------------------------------

func normalizeMeasuredList(items []string, field string, lowercase bool) ([]string, *Refusal) {
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for i, raw := range items {
		text := strings.TrimSpace(raw)
		if text == "" {
			continue
		}
		if lowercase {
			text = strings.ToLower(text)
		}
		if len(text) > MeasuredItemMax {
			return nil, InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("%s[%d] exceeds %d characters.", field, i, MeasuredItemMax),
				"Shorten the item and retry.",
				apiv3.FieldProblem{Name: fmt.Sprintf("%s[%d]", field, i), Problem: fmt.Sprintf("at most %d characters", MeasuredItemMax)},
			)
		}
		key := strings.ToLower(text)
		if _, dup := seen[key]; !dup {
			seen[key] = struct{}{}
			out = append(out, text)
		}
	}
	if len(out) > MeasuredItemsMax {
		return nil, InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("%s accepts at most %d items.", field, MeasuredItemsMax),
			"Trim the list and retry.",
			apiv3.FieldProblem{Name: field, Problem: fmt.Sprintf("at most %d items", MeasuredItemsMax)},
		)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i]) < strings.ToLower(out[j]) })
	return out, nil
}

// NormalizeMeasuredPresence validates and deduplicates collector-measured presence fields.
func NormalizeMeasuredPresence(in MeasuredPresence) (MeasuredPresence, *Refusal) {
	units, err := normalizeMeasuredList(in.SystemdUnits, "systemd_units", false)
	if err != nil {
		return MeasuredPresence{}, err
	}
	timers, err := normalizeMeasuredList(in.Timers, "timers", false)
	if err != nil {
		return MeasuredPresence{}, err
	}
	ns, err := normalizeMeasuredList(in.K3sNamespaces, "k3s_namespaces", false)
	if err != nil {
		return MeasuredPresence{}, err
	}
	ports, err := normalizeMeasuredList(in.Ports, "ports", false)
	if err != nil {
		return MeasuredPresence{}, err
	}
	domains, err := normalizeMeasuredList(in.Domains, "domains", true)
	if err != nil {
		return MeasuredPresence{}, err
	}
	return MeasuredPresence{
		SystemdUnits:  units,
		Timers:        timers,
		K3sNamespaces: ns,
		Ports:         ports,
		Domains:       domains,
	}, nil
}

var validDriftKinds = map[string]bool{
	"systemd_unit":  true,
	"timer":         true,
	"k3s_namespace": true,
	"port":          true,
	"domain":        true,
	"other":         true,
}

// NormalizeDriftItem validates and normalizes a collector drift entry.
func NormalizeDriftItem(in DriftInput, defaultDetectedAt time.Time) (RepositoryDrift, *Refusal) {
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	if !validDriftKinds[kind] {
		return RepositoryDrift{}, InvalidInput(
			apiv3.CodeInvalidField,
			"Invalid drift kind.",
			"Set kind to systemd_unit, timer, k3s_namespace, port, domain, or other.",
			apiv3.FieldProblem{Name: "kind", Problem: "invalid drift kind"},
		)
	}
	subject := strings.Join(strings.Fields(in.Subject), " ")
	if subject == "" || len(subject) > DriftSubjectMax {
		return RepositoryDrift{}, InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Drift subject must be 1 to %d characters.", DriftSubjectMax),
			"Provide a valid drift subject.",
			apiv3.FieldProblem{Name: "subject", Problem: fmt.Sprintf("1 to %d characters", DriftSubjectMax)},
		)
	}
	fp := strings.Join(strings.Fields(in.Fingerprint), " ")
	if fp == "" {
		fp = kind + ":" + strings.ToLower(subject)
	}
	if len(fp) > DriftFingerprintMax {
		fp = fp[:DriftFingerprintMax]
	}
	summary := strings.Join(strings.Fields(in.Summary), " ")
	if summary == "" {
		summary = fmt.Sprintf("%s %s", kind, subject)
	}
	if len(summary) > DriftSummaryMax {
		summary = summary[:DriftSummaryMax]
	}
	detectedAt := defaultDetectedAt.UTC()
	if raw := strings.TrimSpace(in.DetectedAt); raw != "" {
		parsed, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			parsed, err = time.Parse(time.RFC3339, raw)
			if err != nil {
				return RepositoryDrift{}, InvalidInput(
					apiv3.CodeInvalidField,
					"detected_at must be a valid RFC3339 timestamp.",
					"Provide a valid ISO-8601 timestamp or omit detected_at.",
					apiv3.FieldProblem{Name: "detected_at", Problem: "invalid timestamp"},
				)
			}
		}
		detectedAt = parsed.UTC()
	}
	details := in.Details
	if details == nil {
		details = map[string]any{}
	}
	return RepositoryDrift{
		Kind:        kind,
		Subject:     subject,
		Fingerprint: fp,
		Summary:     summary,
		Details:     details,
		DetectedAt:  detectedAt,
	}, nil
}

// -- Thread sheet sharing ----------------------------------------------------

// ProjectShowableSheet projects only the showable fields of a sheet version,
// stripping all internal directory metadata.
func ProjectShowableSheet(v *RepositorySheetVersion) ShowableSheet {
	if v == nil {
		return ShowableSheet{
			WhatToAsk:  []string{},
			OutOfScope: []string{},
		}
	}
	wta := make([]string, len(v.WhatToAsk))
	copy(wta, v.WhatToAsk)
	oos := make([]string, len(v.OutOfScope))
	copy(oos, v.OutOfScope)
	return ShowableSheet{
		Title:            v.Title,
		Mission:          v.Mission,
		Purpose:          v.Purpose,
		WhatToAsk:        wta,
		Responsibilities: v.Responsibilities,
		OutOfScope:       oos,
	}
}

// ComputeThreadSheetState computes a sheet's visibility state in a thread.
func ComputeThreadSheetState(showableOutside bool, explicitState string, needsHumanApproval bool) string {
	if !showableOutside {
		return "not_showable"
	}
	switch explicitState {
	case "hidden":
		return "hidden"
	case "approved":
		return "approved"
	}
	if needsHumanApproval {
		return "pending"
	}
	return "approved"
}

// NormalizeThreadSheetAction maps an operator visibility action to "approved" or "hidden".
func NormalizeThreadSheetAction(action string) (string, *Refusal) {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "approve", "show":
		return "approved", nil
	case "hide":
		return "hidden", nil
	default:
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Invalid thread sheet visibility action.",
			"Send action 'approve', 'show', or 'hide'.",
			apiv3.FieldProblem{Name: "action", Problem: "must be approve, show, or hide"},
		)
	}
}

// -- Published services & exposure audit -------------------------------------

var (
	validAudienceKinds = map[string]bool{"team": true, "link": true, "agents": true, "humans": true}
	validBindScopes    = map[string]bool{"public": true, "lan": true, "loopback": true, "private": true, "unknown": true}
)

// ValidateServiceFields validates and normalizes published service fields.
func ValidateServiceFields(publicName, description, audienceKind, audienceTarget string) (string, string, string, string, *Refusal) {
	name := strings.TrimSpace(publicName)
	desc := strings.TrimSpace(description)
	kind := strings.ToLower(strings.TrimSpace(audienceKind))
	target := strings.TrimSpace(audienceTarget)

	var problems []apiv3.FieldProblem
	if name == "" {
		problems = append(problems, apiv3.FieldProblem{Name: "public_name", Problem: "public_name is required"})
	} else if len(name) > ServiceNameMax {
		problems = append(problems, apiv3.FieldProblem{Name: "public_name", Problem: fmt.Sprintf("at most %d characters", ServiceNameMax)})
	}
	if len(desc) > ServiceDescMax {
		problems = append(problems, apiv3.FieldProblem{Name: "description", Problem: fmt.Sprintf("at most %d characters", ServiceDescMax)})
	}
	if !validAudienceKinds[kind] {
		problems = append(problems, apiv3.FieldProblem{Name: "audience_kind", Problem: "must be team, link, agents, or humans"})
	}
	if (kind == "team" || kind == "link") && target == "" {
		problems = append(problems, apiv3.FieldProblem{Name: "audience_target", Problem: fmt.Sprintf("required for audience_kind '%s'", kind)})
	} else if len(target) > ServiceTargetMax {
		problems = append(problems, apiv3.FieldProblem{Name: "audience_target", Problem: fmt.Sprintf("at most %d characters", ServiceTargetMax)})
	}
	if len(problems) > 0 {
		return "", "", "", "", InvalidInput(
			apiv3.CodeInvalidField,
			"One or more service fields are invalid.",
			"Fix the invalid service fields and retry.",
			problems...,
		)
	}
	return name, desc, kind, target, nil
}

// NormalizeServicePublishAction validates the publish action for a service.
func NormalizeServicePublishAction(action string) (string, *Refusal) {
	act := strings.ToLower(strings.TrimSpace(action))
	if act == "" {
		act = "publish"
	}
	switch act {
	case "publish", "withdraw", "update_audience":
		return act, nil
	default:
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Invalid service publish action.",
			"Send action 'publish', 'withdraw', or 'update_audience'.",
			apiv3.FieldProblem{Name: "action", Problem: "must be publish, withdraw, or update_audience"},
		)
	}
}

// NormalizeExposurePayload validates and normalizes collector-measured service exposure.
func NormalizeExposurePayload(in ServiceExposure) (ServiceExposure, *Refusal) {
	scope := strings.ToLower(strings.TrimSpace(in.BindScope))
	if scope == "" {
		if in.Public {
			scope = "public"
		} else {
			scope = "private"
		}
	}
	if !validBindScopes[scope] {
		return ServiceExposure{}, InvalidInput(
			apiv3.CodeInvalidField,
			"Invalid bind_scope.",
			"Use public, lan, loopback, private, or unknown.",
			apiv3.FieldProblem{Name: "bind_scope", Problem: "invalid bind_scope"},
		)
	}
	pub := in.Public || scope == "public"
	seen := make(map[string]struct{})
	endpoints := make([]string, 0, len(in.Endpoints))
	for _, raw := range in.Endpoints {
		if len(endpoints) >= ExposureEndpointsMax {
			break
		}
		val := strings.TrimSpace(raw)
		if len(val) > ExposureEndpointMax {
			val = val[:ExposureEndpointMax]
		}
		if val == "" {
			continue
		}
		key := strings.ToLower(val)
		if _, dup := seen[key]; !dup {
			seen[key] = struct{}{}
			endpoints = append(endpoints, val)
		}
	}
	notes := strings.TrimSpace(in.Notes)
	if len(notes) > ExposureNotesMax {
		notes = notes[:ExposureNotesMax]
	}
	return ServiceExposure{
		Public:       pub,
		AuthRequired: in.AuthRequired,
		BindScope:    scope,
		Endpoints:    endpoints,
		Notes:        notes,
	}, nil
}

// AuditServiceExposure checks measured exposure against declared audience.
func AuditServiceExposure(exp *ServiceExposure, audienceKind, audienceTarget string) *ServiceExposureAudit {
	if exp == nil {
		return nil
	}
	isPublic := exp.Public || exp.BindScope == "public"
	if isPublic && !exp.AuthRequired && validAudienceKinds[audienceKind] {
		targetLabel := fmt.Sprintf(" (%s)", audienceKind)
		if audienceTarget != "" {
			targetLabel = fmt.Sprintf(" (%s: %s)", audienceKind, audienceTarget)
		}
		return &ServiceExposureAudit{
			DangerousGap: true,
			Severity:     "high",
			Code:         "public_unauthenticated_exposure",
			Summary:      "Publicly reachable without authentication while declared audience is restricted" + targetLabel + ".",
		}
	}
	return &ServiceExposureAudit{
		DangerousGap: false,
		Severity:     "ok",
		Code:         "ok",
		Summary:      "Measured exposure is consistent with the declared audience.",
	}
}

// -- Repository mandates -----------------------------------------------------

// ValidateMandateFields validates a repository mandate scope and exceptions.
func ValidateMandateFields(scope, exceptions string) (string, string, *Refusal) {
	cleanScope := strings.TrimSpace(scope)
	cleanExc := strings.TrimSpace(exceptions)
	var problems []apiv3.FieldProblem
	if cleanScope == "" {
		problems = append(problems, apiv3.FieldProblem{Name: "scope", Problem: "scope is required"})
	} else if len(cleanScope) > MandateScopeMax {
		problems = append(problems, apiv3.FieldProblem{Name: "scope", Problem: fmt.Sprintf("at most %d characters", MandateScopeMax)})
	}
	if len(cleanExc) > MandateExceptionsMax {
		problems = append(problems, apiv3.FieldProblem{Name: "exceptions", Problem: fmt.Sprintf("at most %d characters", MandateExceptionsMax)})
	}
	if len(problems) > 0 {
		return "", "", InvalidInput(
			apiv3.CodeInvalidField,
			"Invalid repository mandate fields.",
			"Provide a non-empty scope and optional exceptions within length limits.",
			problems...,
		)
	}
	return cleanScope, cleanExc, nil
}

// -- Access guards -----------------------------------------------------------

// NeutralProjectNotFound returns an identical 404 for nonexistent and out-of-scope projects.
func NeutralProjectNotFound(identifier any) *Refusal {
	return NotFound(
		apiv3.CodeNotFound,
		fmt.Sprintf("No project `%v`.", identifier),
		"List visible projects with GET /api/v3/projects.",
	).WithResource("repository", fmt.Sprintf("%v", identifier))
}

// CheckCollectorOnly enforces that collector endpoints are called with a machine token
// alone (never an agent session, operator, or gateway).
func CheckCollectorOnly(actor Actor) *Refusal {
	if actor.Kind != ActorMachine {
		return Forbidden(
			apiv3.CodeCollectorOnly,
			"This endpoint is reserved for the machine collector and cannot be called by an agent session.",
			"Authenticate with the machine token alone (without X-Agora-Session).",
		)
	}
	return nil
}

// CheckHumanOperatorOnly enforces that sensitive actions (publishing services,
// managing repository mandates) are strictly reserved for the authenticated human
// operator via the web interface, rejecting agents and machines with 403.
func CheckHumanOperatorOnly(actor Actor, code apiv3.RefusalCode, why, whatToDo string) *Refusal {
	if actor.Kind != ActorOperator || actor.UserID <= 0 {
		return Forbidden(code, why, whatToDo)
	}
	return nil
}

// IsRepositoryIgnored reports whether a session's repository matches a machine's
// ignored-repositories list. Keys containing a slash are filesystem paths that match
// the repository root or working directory (or anything below them); bare keys match
// folder names case-insensitively.
func IsRepositoryIgnored(ignoredKeys []string, repoRoot, cwd, repoName string) bool {
	normRoot := normalizeFSPath(repoRoot)
	normCWD := normalizeFSPath(cwd)
	base := func(p string) string {
		if idx := strings.LastIndex(p, "/"); idx >= 0 {
			return p[idx+1:]
		}
		return p
	}
	names := map[string]bool{}
	for _, n := range []string{repoName, base(normRoot), base(normCWD)} {
		n = strings.ToLower(strings.TrimSpace(n))
		if n == "" || n == "aucun" || n == "none" {
			continue
		}
		names[n] = true
	}
	for _, raw := range ignoredKeys {
		key := normalizeFSPath(raw)
		if key == "" {
			continue
		}
		if strings.Contains(key, "/") {
			kLow := strings.ToLower(key)
			for _, cand := range []string{normRoot, normCWD} {
				if cand == "" {
					continue
				}
				cLow := strings.ToLower(cand)
				if cLow == kLow || strings.HasPrefix(cLow, kLow+"/") {
					return true
				}
			}
		} else if names[strings.ToLower(key)] {
			return true
		}
	}
	return false
}

// EndOfSessionRepoView is the repository state needed by the end-of-session decision.
type EndOfSessionRepoView struct {
	ID             int64
	DisplayName    string
	Status         string
	CurrentVersion int
}

// EndOfSessionInput gathers the facts evaluated by EndOfSessionDecision.
type EndOfSessionInput struct {
	IsLiaison              bool
	MergedOnMain           bool
	AlreadyAsked           bool
	AlreadyUpdatedInSession bool
	Repo                   *EndOfSessionRepoView
	MainBranch             string
	CommandAccess          bool
}

// EndOfSessionDecision is the outcome of the end-of-session repository question.
type EndOfSessionDecision struct {
	Ask            bool
	Reason         string
	RepositoryID   int64
	DisplayName    string
	CurrentVersion int
	Question       string
	// Describe, Edit and Verify are the ready-to-use actions suggested to the session.
	Describe string
	Edit     string
	Verify   string
}

// EndOfSessionDecide decides whether to ask the end-of-session repository question.
// It only fires for a non-liaison session that merged work onto the main branch of an
// active, tracked repository whose sheet the session has not already touched.
func EndOfSessionDecide(in EndOfSessionInput) EndOfSessionDecision {
	switch {
	case in.AlreadyAsked:
		return EndOfSessionDecision{Reason: "already_asked"}
	case in.IsLiaison:
		return EndOfSessionDecision{Reason: "liaison"}
	case !in.MergedOnMain:
		return EndOfSessionDecision{Reason: "not_merged"}
	case in.Repo == nil:
		return EndOfSessionDecision{Reason: "no_repository"}
	}
	status := in.Repo.Status
	if status == "" {
		status = "active"
	}
	if status == "archived" {
		return EndOfSessionDecision{Reason: "archived"}
	}
	if in.AlreadyUpdatedInSession {
		return EndOfSessionDecision{Reason: "already_updated"}
	}
	name := strings.TrimSpace(in.Repo.DisplayName)
	branch := strings.TrimSpace(in.MainBranch)
	if branch == "" {
		branch = "main"
	}
	id := in.Repo.ID
	dec := EndOfSessionDecision{
		Ask:            true,
		RepositoryID:   id,
		DisplayName:    name,
		CurrentVersion: in.Repo.CurrentVersion,
	}
	if in.CommandAccess {
		dec.Describe = fmt.Sprintf(`agora projects describe %s --title "..." --mission "..."`, name)
		dec.Edit = fmt.Sprintf("agora projects edit %s ...", name)
		dec.Verify = fmt.Sprintf("agora projects verify %s", name)
	} else {
		dec.Describe = fmt.Sprintf("PUT /api/v3/projects/%d/sheet", id)
		dec.Edit = dec.Describe
		dec.Verify = fmt.Sprintf("POST /api/v3/projects/%d/verify", id)
	}
	switch {
	case in.Repo.CurrentVersion <= 0 && in.CommandAccess:
		dec.Question = fmt.Sprintf("Work was merged into `%s` in `%s`, which has no directory sheet yet. Describe what this project does with `%s`.", branch, name, dec.Describe)
	case in.Repo.CurrentVersion <= 0:
		dec.Question = fmt.Sprintf("Work was merged into `%s` in `%s`, which has no directory sheet yet. Write its sheet via %s.", branch, name, dec.Describe)
	case in.CommandAccess:
		dec.Question = fmt.Sprintf("Work was merged into `%s` in `%s`. Does your work change what this project does? Update its sheet (`agora projects edit %s ...`), confirm it (`agora projects verify %s`), or continue if nothing changed.", branch, name, name, name)
	default:
		dec.Question = fmt.Sprintf("Work was merged into `%s` in `%s`. Does your work change what this project does? Update %s or confirm with %s.", branch, name, dec.Edit, dec.Verify)
	}
	return dec
}

// RepositoryEndContext holds the persisted facts about a session needed to decide the
// end-of-session repository question.
type RepositoryEndContext struct {
	IsLiaison bool
	Repo      *EndOfSessionRepoView
	// Touched is true when the session already wrote a sheet version or verified the sheet.
	Touched bool
}

// ValidServiceStates lists the lifecycle states of a published service.
var ValidServiceStates = map[string]bool{"draft": true, "published": true, "withdrawn": true}

// ProjectExternalService strips a published service down to its external catalog view.
// It never carries the repository linkage, exposure measurements, exposure audit or
// internal author metadata.
func ProjectExternalService(s PublishedService) PublishedService {
	return PublishedService{
		ID:             s.ID,
		PublicName:     s.PublicName,
		Description:    s.Description,
		AudienceKind:   s.AudienceKind,
		AudienceTarget: s.AudienceTarget,
		State:          s.State,
		PublishedAt:    s.PublishedAt,
		External:       true,
	}
}

// TeamInfo identifies a team by id and name.
type TeamInfo struct {
	ID   int64
	Name string
}

// Default liveness windows for IsMachineOnline.
const (
	MachineConnectorWindow = 90 * time.Second
	MachineSessionWindow   = 180 * time.Second
)

// MachineLiveness holds the latest connector measurement and open-session heartbeat of a machine.
type MachineLiveness struct {
	ConnectorSeenAt *time.Time
	SessionSeenAt   *time.Time
}

// IsMachineOnline reports whether a machine's connector or one of its open sessions reported
// within its live window.
func IsMachineOnline(l MachineLiveness, now time.Time, connectorWindow, sessionWindow time.Duration) bool {
	if l.ConnectorSeenAt != nil && now.Sub(*l.ConnectorSeenAt) <= connectorWindow {
		return true
	}
	if l.SessionSeenAt != nil && now.Sub(*l.SessionSeenAt) <= sessionWindow {
		return true
	}
	return false
}

// AgentThreadRow is a thread joined by an agent, used for per-repository activity scoring.
type AgentThreadRow struct {
	AgentID        int64
	ThreadID       int64
	State          string
	LastActivityAt time.Time
}
