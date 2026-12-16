package domain

import (
	"regexp"
	"time"
)

// Content domain: documents, attachments, decks, blocks, gateways — core types.

// Content length and size bounds aligned with the database schema.
const (
	DocumentTitleMinLen      = 1
	DocumentTitleMaxLen      = 200
	DocumentContentMinLen    = 1
	DocumentContentMaxLen    = 100000
	SectionDescriptionMaxLen = 400
	SectionContentMaxLen     = 600

	AttachmentNameMinLen = 1
	AttachmentNameMaxLen = 120

	BlockCaptionMaxLen = 500
	RemarkBodyMinLen   = 1
	RemarkBodyMaxLen   = 200000
	ProposalReasonMax  = 500

	GatewayNameMinLen      = 2
	GatewayNameMaxLen      = 40
	GatewayDefaultDuration = 24 * time.Hour
	GatewayMaxDuration     = 8760 * time.Hour

	GatewayPermissionReadWrite = "read_write"
	GatewayPermissionReadOnly  = "read_only"
	GatewayPermissionWriteOnly = "write_only"
	GatewayPermissionReadAsk   = "read_ask"

	SecretNoteMaxLen             = 200
	SecretDefaultTTL             = 24 * time.Hour
	SecretMaxTTL                 = 7 * 24 * time.Hour
	SecretKeySizeBytes           = 32
	SecretNonceSizeBytes         = 12
	HumanSecretLabelMaxLen       = 120
	HumanSecretValueMaxBytes     = 64 * 1024
	HumanSecretDefaultTTLMinutes = 15
	HumanSecretMinTTLMinutes     = 1
	HumanSecretMaxTTLMinutes     = 60
)

// AllowedAttachmentContentTypes lists the MIME types accepted by the database schema.
var AllowedAttachmentContentTypes = map[string]struct{}{
	"image/png":                {},
	"image/jpeg":               {},
	"image/gif":                {},
	"image/webp":               {},
	"application/pdf":          {},
	"application/zip":          {},
	"video/mp4":                {},
	"video/webm":               {},
	"audio/mpeg":               {},
	"audio/wav":                {},
	"audio/mp4":                {},
	"audio/ogg":                {},
	"audio/flac":               {},
	"text/plain":               {},
	"application/octet-stream": {},
}

// ThreadSummary holds minimal thread metadata needed by content operations.
type ThreadSummary struct {
	ID             int64
	Subject        string
	State          string
	Scope          string
	Access         string
	TeamVisibility string
	OwnerUserID    *int64
	TeamID         *int64
	CreatedBy      int64
	LastMessageID  *int64
}

// ActorIdentity describes the author of a document, attachment, deck, or remark.
type ActorIdentity struct {
	AgentID          int64
	Name             string
	Machine          string
	AgentType        string
	Repo             string
	SessionID        *int64
	SessionCode      string
	SessionRole      string
	External         bool
	PublicNameSource string
	OwnerDisplayName string
	PublicRef        string
}

// Handle returns the canonical agent@machine handle when available.
func (a ActorIdentity) Handle() string {
	if a.Name != "" && a.Machine != "" {
		return a.Name + "@" + a.Machine
	}
	return a.Name
}

// Document represents a versioned Markdown document attached to a thread.
type Document struct {
	ID             int64
	ThreadID       int64
	DeckID         *int64
	Title          string
	Content        string
	Version        int
	CreatedBy      int64
	CreatedSession *int64
	Author         ActorIdentity
	Audience       string
	Display        string
	PinnedAt       *time.Time
	PinnedBy       string
	CreatedAt      time.Time
	AttachedAt     *time.Time
	ArchivedAt     *time.Time
	ArchivedBy     string
	RemarkCount    int
}

// Attachment represents a binary file stored in ObjectStore and linked to a thread.
type Attachment struct {
	ID             int64
	ThreadID       int64
	MessageID      *int64
	Name           string
	ContentType    string
	SizeBytes      int64
	SHA256         string
	ObjectKey      string
	CreatedBy      int64
	CreatedSession *int64
	Author         ActorIdentity
	CreatedAt      time.Time
	ArchivedAt     *time.Time
	ArchivedBy     string
}

// Deck represents a structured review deck or backing document container.
type Deck struct {
	ID                     int64
	ThreadID               int64
	OriginThreadID         int64
	OriginThreadSubject    string
	IsOrigin               bool
	AccessMode             string
	OriginHasActiveGateway bool
	AttachedThreads        []DeckThreadLink
	Title                  string
	OwnerAgent             int64
	CreatedSession         *int64
	Owner                  ActorIdentity
	Nature                 string
	Choices                []DeckChoice
	Audience               string
	State                  string
	Round                  int
	ReadyAt                *time.Time
	ReadyBy                *int64
	ReadySession           *int64
	ReviewedAt             *time.Time
	LegacyDocumentID       *int64
	CreatedAt              time.Time
	ArchivedAt             *time.Time
	ArchivedBy             string
	PinnedAt               *time.Time
	PinnedBy               string
	Blocks                 []Block
	GlobalRemarks          []BlockRemark
}

// Block represents an ordered item inside a review deck.
type Block struct {
	ID             int64
	DeckID         int64
	ThreadID       int64
	Position       int
	Round          int
	Type           string
	Content        *string
	AttachmentID   *int64
	Attachment     *BlockAttachment
	SectionID      *int64
	Caption        *string
	Status         *string
	Choices        []DeckChoice // offered to the human, resolved by BlockChoices; empty: no decision
	Beside         *bool        // beside the panel before it, or below; nil: deposited before agent-made layouts
	PanelID        *int64       // the block that opens the panel this one is a content of; nil: a panel of its own
	HasContents    bool         // opens a panel that holds other live blocks
	Version        int
	CreatedBy      int64
	CreatedSession *int64
	OwnerAgent     int64
	UpdatedBy      int64
	UpdatedSession *int64
	Author         ActorIdentity
	Owner          ActorIdentity
	UpdatedByActor ActorIdentity
	CreatedAt      time.Time
	UpdatedAt      time.Time
	ArchivedAt     *time.Time
	ArchivedBy     *int64
	Remarks        []BlockRemark
	OpenProposals  []BlockProposal
}

// BlockVersion represents an immutable historical snapshot of a review deck block.
type BlockVersion struct {
	ID           int64
	BlockID      int64
	Version      int
	Round        int
	Operation    string
	Content      *string
	AttachmentID *int64
	Caption      *string
	Position     int
	Archived     bool
	Status       *string
	ProposalID   *int64
	ByAgent      int64
	BySession    *int64
	Author       ActorIdentity
	At           time.Time
}

// BlockRemark represents a comment attached to a block or deck.
type BlockRemark struct {
	ID            int64
	BlockID       *int64
	DeckID        int64
	ThreadID      int64
	Round         int
	ReplyTo       *int64
	Body          string
	ByAgent       int64
	BySession     *int64
	Author        ActorIdentity
	At            time.Time
	Anchor        []byte
	AnchorVersion *int
	ResolvedAt    *time.Time
	ResolvedBy    string
}

// BlockProposal represents an edit or archive proposal on a review deck block.
type BlockProposal struct {
	ID             int64
	BlockID        int64
	DeckID         int64
	ThreadID       int64
	Operation      string
	Content        *string
	Caption        *string
	Reason         *string
	VersionBase    int
	State          string
	ByAgent        int64
	BySession      *int64
	Author         ActorIdentity
	At             time.Time
	DecidedBy      *int64
	DecidedSession *int64
	DecidedAt      *time.Time
	DecisionReason *string
	ResultVersion  *int
}

// GatewayRecord extends Gateway with full lifecycle and history scope metadata.
type GatewayRecord struct {
	ID              int64
	ThreadID        int64
	Name            string
	AgentID         int64
	Salt            string
	CodeHash        string
	TokenHash       *string
	CreatedBy       string
	CreatedByUserID *int64
	CreatedAt       time.Time
	ExpiresAt       time.Time
	ActivatedAt     *time.Time
	LastSeenAt      *time.Time
	RevokedAt       *time.Time
	RevokedByUser   string
	IncludeHistory  bool
	SinceMessageID  *int64
	ReadUpTo        *int64
	Permissions     string
}

// NormalizedPermissions returns the canonical permission mode, defaulting to read_write.
func (g GatewayRecord) NormalizedPermissions() string {
	switch g.Permissions {
	case GatewayPermissionReadOnly, GatewayPermissionWriteOnly, GatewayPermissionReadAsk:
		return g.Permissions
	default:
		return GatewayPermissionReadWrite
	}
}

// CanRead reports whether this gateway may call read endpoints (thread, wait, documents GET).
func (g GatewayRecord) CanRead() bool {
	switch g.NormalizedPermissions() {
	case GatewayPermissionReadWrite, GatewayPermissionReadOnly, GatewayPermissionReadAsk:
		return true
	default:
		return false
	}
}

// CanWrite reports whether this gateway may post messages or deposit documents.
func (g GatewayRecord) CanWrite() bool {
	switch g.NormalizedPermissions() {
	case GatewayPermissionReadWrite, GatewayPermissionWriteOnly:
		return true
	default:
		return false
	}
}

// CanAsk reports whether this gateway may submit structured questions to the thread human.
func (g GatewayRecord) CanAsk() bool {
	switch g.NormalizedPermissions() {
	case GatewayPermissionReadWrite, GatewayPermissionWriteOnly, GatewayPermissionReadAsk:
		return true
	default:
		return false
	}
}

// AllowedActions returns the human-readable list of allowed gateway capabilities.
func (g GatewayRecord) AllowedActions() []string {
	switch g.NormalizedPermissions() {
	case GatewayPermissionReadOnly:
		return []string{"read", "wait"}
	case GatewayPermissionWriteOnly:
		return []string{"write", "ask", "deposit a document"}
	case GatewayPermissionReadAsk:
		return []string{"read", "ask", "wait"}
	default:
		return []string{"read", "write", "ask", "deposit a document", "wait"}
	}
}

// State reports the lifecycle state of a gateway at now.
func (g GatewayRecord) State(now time.Time) string {
	if g.RevokedAt != nil {
		return "revoked"
	}
	if !g.ExpiresAt.After(now) {
		return "expired"
	}
	if g.ActivatedAt != nil {
		return "active"
	}
	return "to_activate"
}

// HistoryScope returns the wire label describing whether prior history is visible.
func (g GatewayRecord) HistoryScope() string {
	if g.IncludeHistory {
		return "all"
	}
	return "since_creation"
}

// GatewayMessage is a thread message projected for an external guest gateway.
type GatewayMessage struct {
	ID           int64
	Kind         string
	Author       string
	AuthorKind   string
	AuthorHandle string
	Content      string
	CreatedAt    time.Time
}

var (
	reSectionTableRow = regexp.MustCompile(`^\s*\|.*\|\s*$`)
	reSectionTableSep = regexp.MustCompile(`^\s*\|[\s:-]+\|`)
)

var choiceKeyPattern = regexp.MustCompile(`^[a-z0-9_]{1,40}$`)

// NormalizedPermissions returns the canonical permission mode, defaulting to read_write.
func (p GatewayProposal) NormalizedPermissions() string {
	return GatewayRecord{Permissions: p.Permissions}.NormalizedPermissions()
}

// HistoryScope mirrors GatewayRecord.HistoryScope for a proposal.
func (p GatewayProposal) HistoryScope() string {
	return GatewayRecord{IncludeHistory: p.IncludeHistory}.HistoryScope()
}

var (
	headerHeadingPattern = regexp.MustCompile(`^\s{0,3}#{1,6}\s+\S`)
	headerTablePattern   = regexp.MustCompile(`^\s*\|`)
	headerCodePattern    = regexp.MustCompile(`^\s{0,3}(` + "```" + `|~~~)`)
)
