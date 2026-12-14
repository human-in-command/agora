package domain

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"agora/shared/apiv3"
)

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

// DeckChoice defines one verdict option on a review deck.
type DeckChoice struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Resume bool   `json:"resume,omitempty"`
}

// UnmarshalJSON accepts canonical English objects ({key, label, resume}),
// legacy migrated objects ({cle, libelle, reprise}), and bare label strings
// (`"Yes"`).
func (c *DeckChoice) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if len(trimmed) > 0 && trimmed[0] == '"' {
		var label string
		if err := json.Unmarshal(data, &label); err != nil {
			return err
		}
		c.Label = strings.TrimSpace(label)
		c.Key = normalizeLegacyChoiceKey(slugifyChoiceKey(c.Label))
		c.Resume = false
		return nil
	}
	var raw struct {
		Key     string `json:"key"`
		Label   string `json:"label"`
		Resume  *bool  `json:"resume"`
		Cle     string `json:"cle"`
		Libelle string `json:"libelle"`
		Reprise *bool  `json:"reprise"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	c.Label = raw.Label
	if c.Label == "" {
		c.Label = raw.Libelle
	}
	c.Key = normalizeLegacyChoiceKey(raw.Key)
	if c.Key == "" {
		c.Key = normalizeLegacyChoiceKey(raw.Cle)
	}
	if c.Key == "" && c.Label != "" {
		c.Key = normalizeLegacyChoiceKey(slugifyChoiceKey(c.Label))
	}
	if raw.Resume != nil {
		c.Resume = *raw.Resume
	} else if raw.Reprise != nil {
		c.Resume = *raw.Reprise
	}
	return nil
}

func slugifyChoiceKey(label string) string {
	var b strings.Builder
	prevSep := false
	for _, r := range strings.ToLower(strings.TrimSpace(label)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevSep = false
		} else if !prevSep && b.Len() > 0 {
			b.WriteByte('_')
			prevSep = true
		}
	}
	return strings.Trim(b.String(), "_")
}

// NormalizeDeckChoiceKey maps legacy French verdict keys to canonical English keys.
func NormalizeDeckChoiceKey(key string) string {
	return normalizeLegacyChoiceKey(strings.TrimSpace(key))
}

func normalizeLegacyChoiceKey(key string) string {
	switch key {
	case "retenu":
		return "kept"
	case "a_refaire":
		return "to_redo"
	case "ecarte":
		return "discarded"
	case "a_voir":
		return "to_review"
	default:
		return key
	}
}

// DefaultDeckChoices returns the canonical verdict options for a review deck.
func DefaultDeckChoices() []DeckChoice {
	return []DeckChoice{
		{Key: "kept", Label: "Garder", Resume: false},
		{Key: "to_redo", Label: "Reprendre", Resume: true},
		{Key: "discarded", Label: "Écarter", Resume: false},
	}
}

// BlockAttachment carries the hydrated attachment metadata attached to a deck block.
type BlockAttachment struct {
	ID          int64
	Name        string
	ContentType string
	SizeBytes   int64
	Deleted     bool
}

// SplitSectionContent splits a section block's content into its heading title
// (first line) and optional description (remaining lines).
func SplitSectionContent(content string) (string, *string) {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return "", nil
	}
	title, rest, found := strings.Cut(trimmed, "\n")
	title = strings.TrimSpace(title)
	if !found {
		return title, nil
	}
	desc := strings.TrimSpace(rest)
	if desc == "" {
		return title, nil
	}
	return title, &desc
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

// SecretEnvelope holds an AES-256-GCM encrypted payload and its key identifier.
type SecretEnvelope struct {
	Ciphertext []byte
	Nonce      []byte
	KeyID      string
}

// SecretRecord holds durable metadata for an entrusted secret.
type SecretRecord struct {
	ID             int64
	MessageID      int64
	ThreadID       int64
	Note           *string
	EntrustedBy    int64
	EntrustedAt    time.Time
	ExpiresAt      time.Time
	RecipientCount int
	ReceivedCount  int
	ErasedAt       *time.Time
	ErasedReason   *string
	ForHuman       bool
	AuthorAgent    *int64
	AuthorSession  *int64
	ConsumedAt     *time.Time
	ConsumedBy     *int64
	DestroyedAt    *time.Time
	DestroyedBy    *int64
}

// HumanSecretMeta holds non-sensitive metadata for an Agent-to-Human secret.
type HumanSecretMeta struct {
	ID           int64
	ThreadID     int64
	Label        string
	AuthorHandle string
	AuthorRole   *string
	CreatedAt    time.Time
	ExpiresAt    time.Time
	Status       string
	ConsumedAt   *time.Time
	DestroyedAt  *time.Time
}

// HumanSecretStatus computes the lifecycle status of an Agent-to-Human secret.
func HumanSecretStatus(consumedAt, destroyedAt, erasedAt *time.Time, erasedReason *string, expiresAt, now time.Time) string {
	if destroyedAt != nil {
		return "destroyed"
	}
	if consumedAt != nil {
		return "consumed"
	}
	if !expiresAt.After(now) {
		return "expired"
	}
	if erasedAt != nil {
		if erasedReason != nil && *erasedReason == "timeout" {
			return "expired"
		}
		if erasedReason != nil && *erasedReason == "delivered" {
			return "consumed"
		}
		return "destroyed"
	}
	return "available"
}

// SecretKeyRing manages rotatable 256-bit AEAD keys for encrypting secrets at rest.
type SecretKeyRing struct {
	ActiveKeyID string
	Keys        map[string][]byte
}

// NewSecretKeyRing builds a SecretKeyRing from an active key ID and raw 32-byte key.
func NewSecretKeyRing(keyID string, key []byte) (SecretKeyRing, error) {
	keyID = strings.TrimSpace(keyID)
	if len(keyID) == 0 || len(keyID) > 64 {
		return SecretKeyRing{}, fmt.Errorf("secret key id must be 1..64 characters: %w", ErrInvalidInput)
	}
	if len(key) != SecretKeySizeBytes {
		return SecretKeyRing{}, fmt.Errorf("secret key must be %d bytes, got %d: %w", SecretKeySizeBytes, len(key), ErrInvalidInput)
	}
	cp := make([]byte, SecretKeySizeBytes)
	copy(cp, key)
	return SecretKeyRing{
		ActiveKeyID: keyID,
		Keys: map[string][]byte{
			keyID: cp,
		},
	}, nil
}

// NewSecretKeyRingFromHex parses a hex-encoded 32-byte key into a SecretKeyRing.
func NewSecretKeyRingFromHex(keyID, hexKey string) (SecretKeyRing, error) {
	raw, err := hex.DecodeString(strings.TrimSpace(hexKey))
	if err != nil {
		return SecretKeyRing{}, fmt.Errorf("decode hex secret key: %w", ErrInvalidInput)
	}
	return NewSecretKeyRing(keyID, raw)
}

// NewEphemeralSecretKeyRing generates a fresh random 256-bit key ring.
func NewEphemeralSecretKeyRing(keyID string) (SecretKeyRing, error) {
	if strings.TrimSpace(keyID) == "" {
		keyID = "ephemeral-v1"
	}
	key := make([]byte, SecretKeySizeBytes)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return SecretKeyRing{}, fmt.Errorf("generate ephemeral secret key: %w", err)
	}
	return NewSecretKeyRing(keyID, key)
}

// AddKey registers an additional key for decryption (supporting key rotation)
// and optionally promotes it as the active encryption key.
func (r *SecretKeyRing) AddKey(keyID string, key []byte, makeActive bool) error {
	keyID = strings.TrimSpace(keyID)
	if len(keyID) == 0 || len(keyID) > 64 {
		return fmt.Errorf("secret key id must be 1..64 characters: %w", ErrInvalidInput)
	}
	if len(key) != SecretKeySizeBytes {
		return fmt.Errorf("secret key must be %d bytes, got %d: %w", SecretKeySizeBytes, len(key), ErrInvalidInput)
	}
	if r.Keys == nil {
		r.Keys = make(map[string][]byte)
	}
	cp := make([]byte, SecretKeySizeBytes)
	copy(cp, key)
	r.Keys[keyID] = cp
	if makeActive || r.ActiveKeyID == "" {
		r.ActiveKeyID = keyID
	}
	return nil
}

// SealSecret encrypts plaintext with AES-256-GCM using the ring's active key
// and binds the ciphertext to the provided additional authenticated data (aad).
func SealSecret(ring SecretKeyRing, aad, plaintext []byte) (SecretEnvelope, error) {
	if len(plaintext) == 0 {
		return SecretEnvelope{}, InvalidInput(
			apiv3.CodeEmptySecret,
			"Secret payload cannot be empty.",
			"Provide a non-empty secret value.",
			apiv3.FieldProblem{Name: "secret", Problem: "must not be empty"},
		)
	}
	key, ok := ring.Keys[ring.ActiveKeyID]
	if !ok || len(key) != SecretKeySizeBytes {
		return SecretEnvelope{}, fmt.Errorf("active secret key %q is unavailable", ring.ActiveKeyID)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return SecretEnvelope{}, fmt.Errorf("init aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return SecretEnvelope{}, fmt.Errorf("init aes-gcm: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return SecretEnvelope{}, fmt.Errorf("generate gcm nonce: %w", err)
	}
	ciphertext := gcm.Seal(nil, nonce, plaintext, aad)
	return SecretEnvelope{
		Ciphertext: ciphertext,
		Nonce:      nonce,
		KeyID:      ring.ActiveKeyID,
	}, nil
}

// OpenSecret decrypts and authenticates an AES-256-GCM SecretEnvelope using the
// key identified by env.KeyID and the expected aad.
func OpenSecret(ring SecretKeyRing, aad []byte, env SecretEnvelope) ([]byte, error) {
	key, ok := ring.Keys[env.KeyID]
	if !ok || len(key) != SecretKeySizeBytes {
		return nil, fmt.Errorf("unknown secret key id %q", env.KeyID)
	}
	if len(env.Nonce) != SecretNonceSizeBytes {
		return nil, errors.New("invalid secret nonce length")
	}
	if len(env.Ciphertext) < 16 {
		return nil, errors.New("invalid secret ciphertext length")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("init aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("init aes-gcm: %w", err)
	}
	plain, err := gcm.Open(nil, env.Nonce, env.Ciphertext, aad)
	if err != nil {
		return nil, fmt.Errorf("decrypt secret envelope: %w", err)
	}
	return plain, nil
}

// ValidateDocumentTitle collapses whitespace and enforces title bounds.
func ValidateDocumentTitle(raw string) (string, *Refusal) {
	title := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	if len(title) < DocumentTitleMinLen || len(title) > DocumentTitleMaxLen {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Title must be between 1 and 200 characters.",
			"Provide a concise non-empty title up to 200 characters.",
			apiv3.FieldProblem{Name: "title", Problem: "must be between 1 and 200 characters"},
		)
	}
	return title, nil
}

// ValidateDocumentContent enforces Markdown document content bounds.
func ValidateDocumentContent(raw string) (string, *Refusal) {
	if strings.TrimSpace(raw) == "" {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Document content cannot be empty.",
			"Provide non-empty Markdown content.",
			apiv3.FieldProblem{Name: "content", Problem: "must not be empty"},
		)
	}
	if len(raw) > DocumentContentMaxLen {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Document content exceeds the 100,000-character limit.",
			"Split the document into smaller parts or trim the content.",
			apiv3.FieldProblem{Name: "content", Problem: "exceeds 100000 characters"},
		)
	}
	return raw, nil
}

const sectionTooLongMessage = "A section is a short chapter heading (optional intro up to 400 characters, no tables). Create the section heading alone, then add full content or tables as a separate text block."

var (
	reSectionTableRow = regexp.MustCompile(`^\s*\|.*\|\s*$`)
	reSectionTableSep = regexp.MustCompile(`^\s*\|[\s:-]+\|`)
)

func sectionContainsMarkdownTable(content string) bool {
	lines := strings.Split(content, "\n")
	for i := 0; i+1 < len(lines); i++ {
		if reSectionTableRow.MatchString(lines[i]) &&
			reSectionTableSep.MatchString(lines[i+1]) &&
			strings.Contains(lines[i+1], "-") {
			return true
		}
	}
	return false
}

// ValidateSectionContent enforces that a section block stays a short chapter
// heading with an optional brief intro and no Markdown tables.
func ValidateSectionContent(raw string) (string, *Refusal) {
	normalized := strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\r", "\n")
	trimmed := strings.TrimSpace(normalized)
	if trimmed == "" {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Section content cannot be empty.",
			"Provide a non-empty section heading.",
			apiv3.FieldProblem{Name: "content", Problem: "must not be empty"},
		)
	}
	title, desc := SplitSectionContent(trimmed)
	if strings.TrimSpace(strings.TrimLeft(title, "#")) == "" {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Section heading cannot be empty.",
			"Provide a non-empty section heading on the first line.",
			apiv3.FieldProblem{Name: "content", Problem: "missing section heading"},
		)
	}
	tooLong := utf8.RuneCountInString(trimmed) > SectionContentMaxLen ||
		(desc != nil && utf8.RuneCountInString(*desc) > SectionDescriptionMaxLen) ||
		sectionContainsMarkdownTable(trimmed)
	if tooLong {
		return "", InvalidInput(
			apiv3.CodeSectionTooLong,
			sectionTooLongMessage,
			sectionTooLongMessage,
			apiv3.FieldProblem{Name: "content", Problem: "section exceeds length or contains a table"},
		)
	}
	return raw, nil
}

// ValidateAttachmentName sanitizes a filename and enforces length bounds.
func ValidateAttachmentName(raw string) (string, *Refusal) {
	name := strings.TrimSpace(raw)
	name = strings.ReplaceAll(name, "\\", "/")
	name = path.Base(name)
	if name == "." || name == "/" || name == "" {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Attachment filename is required.",
			"Provide a valid filename via ?name= or multipart form metadata.",
			apiv3.FieldProblem{Name: "name", Problem: "must be between 1 and 120 characters"},
		)
	}
	if len(name) > AttachmentNameMaxLen {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Attachment filename exceeds 120 characters.",
			"Shorten the filename to at most 120 characters.",
			apiv3.FieldProblem{Name: "name", Problem: "must be at most 120 characters"},
		)
	}
	return name, nil
}

// NormalizeAttachmentContentType strips parameters and normalizes unknown MIME
// types to application/octet-stream so schema constraints always hold.
func NormalizeAttachmentContentType(raw string) string {
	ct := strings.ToLower(strings.TrimSpace(raw))
	if idx := strings.IndexByte(ct, ';'); idx >= 0 {
		ct = strings.TrimSpace(ct[:idx])
	}
	if _, ok := AllowedAttachmentContentTypes[ct]; ok {
		return ct
	}
	return "application/octet-stream"
}

const attachmentMagicHeaderBytes = 48

var (
	mp4FtypBrands = map[string]struct{}{
		"isom": {}, "iso2": {}, "iso4": {}, "iso5": {}, "iso6": {},
		"mp41": {}, "mp42": {}, "avc1": {}, "avc3": {}, "M4V ": {},
		"dash": {}, "MSNV": {}, "qt  ": {},
	}
	m4aFtypBrands = map[string]struct{}{
		"M4A ": {}, "M4B ": {},
	}
)

func isWebMHeader(b []byte) bool {
	if !bytes.HasPrefix(b, []byte{0x1a, 0x45, 0xdf, 0xa3}) {
		return false
	}
	limit := len(b) - 5
	for i := 4; i < limit; i++ {
		if b[i] != 0x42 || b[i+1] != 0x82 {
			continue
		}
		sizeByte := b[i+2]
		if sizeByte < 0x80 {
			return false
		}
		n := int(sizeByte & 0x7f)
		end := i + 3 + n
		if end > len(b) {
			return false
		}
		return string(b[i+3:end]) == "webm"
	}
	return false
}

func looksLikeUTF8Text(b []byte, truncated bool) bool {
	if len(b) == 0 {
		return false
	}
	sample := b
	if truncated {
		// Drop up to 3 trailing bytes if slicing at the header cap split a multi-byte UTF-8 rune.
		for trim := 0; trim < 3 && len(sample) > 0 && !utf8.Valid(sample); trim++ {
			sample = sample[:len(sample)-1]
		}
	}
	if len(sample) == 0 || !utf8.Valid(sample) {
		return false
	}
	for _, r := range string(sample) {
		if unicode.IsControl(r) && r != '\t' && r != '\n' && r != '\r' {
			return false
		}
	}
	return true
}

// DetectAttachmentContentType determines an attachment's canonical MIME type
// strictly from its leading magic bytes (or valid UTF-8 text), never from
// client-supplied Content-Type headers or filename extensions.
// Unrecognized binary payloads fall back to application/octet-stream.
func DetectAttachmentContentType(data []byte) string {
	truncated := len(data) > attachmentMagicHeaderBytes
	b := data
	if truncated {
		b = data[:attachmentMagicHeaderBytes]
	}
	if len(b) == 0 {
		return "application/octet-stream"
	}
	if bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")) {
		return "image/png"
	}
	if bytes.HasPrefix(b, []byte{0xff, 0xd8, 0xff}) {
		return "image/jpeg"
	}
	if bytes.HasPrefix(b, []byte("GIF87a")) || bytes.HasPrefix(b, []byte("GIF89a")) {
		return "image/gif"
	}
	if len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP" {
		return "image/webp"
	}
	if bytes.HasPrefix(b, []byte("%PDF-")) {
		return "application/pdf"
	}
	if bytes.HasPrefix(b, []byte("PK\x03\x04")) || bytes.HasPrefix(b, []byte("PK\x05\x06")) {
		return "application/zip"
	}
	if len(b) >= 12 && string(b[4:8]) == "ftyp" {
		brand := string(b[8:12])
		if _, ok := mp4FtypBrands[brand]; ok {
			return "video/mp4"
		}
		if _, ok := m4aFtypBrands[brand]; ok {
			return "audio/mp4"
		}
	}
	if isWebMHeader(b) {
		return "video/webm"
	}
	if bytes.HasPrefix(b, []byte("OggS")) {
		return "audio/ogg"
	}
	if bytes.HasPrefix(b, []byte("fLaC")) {
		return "audio/flac"
	}
	if len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WAVE" {
		return "audio/wav"
	}
	if bytes.HasPrefix(b, []byte("ID3")) {
		return "audio/mpeg"
	}
	if len(b) >= 2 && b[0] == 0xff && (b[1]&0xe0) == 0xe0 &&
		((b[1]&0x06) == 0x02 || (b[1]&0x06) == 0x04) &&
		(b[1]&0x18) != 0x08 {
		return "audio/mpeg"
	}
	if looksLikeUTF8Text(b, truncated) {
		return "text/plain"
	}
	return "application/octet-stream"
}

// AttachmentDownloadPolicy returns the safe Content-Type header value and
// Content-Disposition mode ("inline" or "attachment") for serving a stored
// attachment. Active or legacy unsafe MIME types (such as image/svg+xml or
// text/html) are neutralized and never served as executable inline content.
func AttachmentDownloadPolicy(storedCT string) (servedCT string, disposition string) {
	ct := strings.ToLower(strings.TrimSpace(storedCT))
	if idx := strings.IndexByte(ct, ';'); idx >= 0 {
		ct = strings.TrimSpace(ct[:idx])
	}
	switch ct {
	case "image/png", "image/jpeg", "image/gif", "image/webp",
		"video/mp4", "video/webm",
		"audio/mpeg", "audio/wav", "audio/mp4", "audio/ogg", "audio/flac":
		return ct, "inline"
	case "text/plain":
		return "text/plain; charset=utf-8", "inline"
	case "application/pdf", "application/zip", "application/octet-stream":
		return ct, "attachment"
	}
	if ct == "image/svg+xml" || ct == "text/html" || ct == "application/xhtml+xml" ||
		ct == "text/xml" || ct == "application/xml" ||
		ct == "text/javascript" || ct == "application/javascript" ||
		strings.HasPrefix(ct, "text/") ||
		strings.Contains(ct, "svg") || strings.Contains(ct, "html") || strings.Contains(ct, "script") {
		return "text/plain; charset=utf-8", "attachment"
	}
	return "application/octet-stream", "attachment"
}

// NormalizeBlockType maps wire block type aliases to canonical schema values.
func NormalizeBlockType(raw string) (string, *Refusal) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "text", "texte":
		return "text", nil
	case "attachment", "piece":
		return "attachment", nil
	case "section":
		return "section", nil
	default:
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Unsupported block type.",
			"Use one of: text, attachment, or section.",
			apiv3.FieldProblem{Name: "type", Problem: "must be text, attachment, or section"},
		)
	}
}

// NormalizeAudience validates and normalizes deck/document audience values.
func NormalizeAudience(raw string) (string, *Refusal) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "human":
		return "human", nil
	case "agents", "agent":
		return "agents", nil
	default:
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Unsupported audience value.",
			"Use 'human' or 'agents'.",
			apiv3.FieldProblem{Name: "audience", Problem: "must be human or agents"},
		)
	}
}

// DeckRoundSummary describes one review round in a deck's lifecycle.
type DeckRoundSummary struct {
	N          int
	ReadyAt    *time.Time
	ReviewedAt *time.Time
}

// DeckHiddenAsDraft reports whether a deck is a first draft its readers have never
// received: only such a deck is left out of their lists. A deck back in "draft" for a
// later round (its author revising it after a review) was delivered before: it stays
// listed where the reader left it, and its new round shows once marked ready (#130).
func DeckHiddenAsDraft(state string, round int) bool {
	return state == "draft" && round <= 1
}

// GlobalRemarkInRound reports whether a remark on the whole deck, written in round
// `remarkRound`, shows when reading round `target`: the remarks of that round, and the
// still open ones of earlier rounds, which concern the whole deck until resolved. Global
// remarks once recorded in round 1 by mistake come back this way, without a data
// migration (#134).
func GlobalRemarkInRound(remarkRound int, resolved bool, target int) bool {
	if remarkRound <= 0 {
		remarkRound = 1
	}
	if target <= 0 {
		target = 1
	}
	if remarkRound == target {
		return true
	}
	return remarkRound < target && !resolved
}

// ReviewOfRound returns the deck's last review date as the review of a round delivered
// at `readyAt`, or nil when that review is older than the delivery: it closed an earlier
// round, not this one (#136).
func ReviewOfRound(readyAt, reviewedAt *time.Time) *time.Time {
	if reviewedAt == nil {
		return nil
	}
	if readyAt != nil && reviewedAt.Before(*readyAt) {
		return nil
	}
	return reviewedAt
}

// DeckRoundForHuman returns the round a human reads when asking for `requested` (0: the
// current one) in a deck at `round` in `state`. While a later round is still a draft, the
// human reads the last delivered round (round-1), and a request for the draft round falls
// back to it; otherwise the request stands (#138).
func DeckRoundForHuman(state string, round, requested int) int {
	if state != "draft" || round <= 1 {
		return requested
	}
	if requested <= 0 || requested >= round {
		return round - 1
	}
	return requested
}

// NormalizeDeckState validates and normalizes the initial deck lifecycle state.
// Empty defaults to "ready" for backward compatibility; agent-audience decks
// are always created in the "ready" state.
func NormalizeDeckState(raw, audience string) (string, *Refusal) {
	st := strings.ToLower(strings.TrimSpace(raw))
	if st == "" {
		st = "ready"
	}
	if st != "draft" && st != "ready" {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Unsupported deck state.",
			"Use 'draft' or 'ready'.",
			apiv3.FieldProblem{Name: "state", Problem: "must be draft or ready"},
		)
	}
	if audience == "agents" {
		st = "ready"
	}
	return st, nil
}

var choiceKeyPattern = regexp.MustCompile(`^[a-z0-9_]{1,40}$`)

// ValidateDeckChoices enforces the canonical choice format (2..4 distinct entries,
// valid snake_case keys, 1..40 character labels, no reserved "to_review" key).
// An empty slice returns nil: no decision is asked.
func ValidateDeckChoices(raw []DeckChoice) ([]DeckChoice, *Refusal) {
	if len(raw) == 0 {
		return nil, nil
	}
	if len(raw) < 2 || len(raw) > 4 {
		return nil, InvalidInput(
			apiv3.CodeInvalidChoices,
			"A panel offers between 2 and 4 choices.",
			"Provide between 2 and 4 distinct choices, or none to ask no decision.",
			apiv3.FieldProblem{Name: "choices", Problem: "must contain between 2 and 4 entries"},
		)
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]DeckChoice, 0, len(raw))
	for i, c := range raw {
		label := strings.TrimSpace(c.Label)
		labelLen := utf8.RuneCountInString(label)
		if labelLen < 1 || labelLen > 40 {
			return nil, InvalidInput(
				apiv3.CodeInvalidChoices,
				fmt.Sprintf("Choice #%d label must be between 1 and 40 characters.", i+1),
				"Provide a concise non-empty label of at most 40 characters for every choice.",
				apiv3.FieldProblem{Name: "choices", Problem: "each label must be 1..40 characters"},
			)
		}
		key := NormalizeDeckChoiceKey(c.Key)
		if key == "" {
			key = NormalizeDeckChoiceKey(slugifyChoiceKey(label))
		}
		if !choiceKeyPattern.MatchString(key) {
			return nil, InvalidInput(
				apiv3.CodeInvalidChoices,
				fmt.Sprintf("Choice key %q is invalid.", key),
				"Choice keys must match ^[a-z0-9_]{1,40}$.",
				apiv3.FieldProblem{Name: "choices", Problem: "invalid choice key format"},
			)
		}
		if key == "to_review" {
			return nil, InvalidInput(
				apiv3.CodeInvalidChoices,
				"Choice key 'to_review' is reserved for undecided blocks.",
				"Choose a different key name for this option.",
				apiv3.FieldProblem{Name: "choices", Problem: "'to_review' is reserved"},
			)
		}
		if _, dup := seen[key]; dup {
			return nil, InvalidInput(
				apiv3.CodeInvalidChoices,
				fmt.Sprintf("Duplicate choice key %q.", key),
				"Ensure every choice has a unique key.",
				apiv3.FieldProblem{Name: "choices", Problem: "duplicate choice key"},
			)
		}
		seen[key] = struct{}{}
		out = append(out, DeckChoice{
			Key:    key,
			Label:  label,
			Resume: c.Resume,
		})
	}
	return out, nil
}

// IsBlockDecided reports whether a block status represents a recorded verdict
// (anything other than empty, "to_review", or legacy "a_voir").
func IsBlockDecided(status *string) bool {
	if status == nil {
		return false
	}
	st := strings.ToLower(strings.TrimSpace(*status))
	return st != "" && st != "to_review" && st != "a_voir"
}

// ValidateGatewayName checks gateway display name bounds.
func ValidateGatewayName(raw string) (string, *Refusal) {
	name := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	if len(name) < GatewayNameMinLen || len(name) > GatewayNameMaxLen {
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Gateway guest name must be between 2 and 40 characters.",
			"Provide a guest name between 2 and 40 characters.",
			apiv3.FieldProblem{Name: "name", Problem: "must be between 2 and 40 characters"},
		)
	}
	return name, nil
}

// NormalizeGatewayCode strips whitespace and dashes and uppercases an activation code.
func NormalizeGatewayCode(raw string) string {
	cleaned := strings.ReplaceAll(strings.TrimSpace(raw), "-", "")
	cleaned = strings.ReplaceAll(cleaned, " ", "")
	return strings.ToUpper(cleaned)
}

// ValidateGatewayPermissions validates and normalizes a gateway permission mode.
// Empty defaults to read_write for backward compatibility.
func ValidateGatewayPermissions(raw string) (string, *Refusal) {
	mode := strings.ToLower(strings.TrimSpace(raw))
	if mode == "" {
		return GatewayPermissionReadWrite, nil
	}
	switch mode {
	case GatewayPermissionReadWrite, GatewayPermissionReadOnly, GatewayPermissionWriteOnly, GatewayPermissionReadAsk:
		return mode, nil
	default:
		return "", InvalidInput(
			apiv3.CodeInvalidField,
			"Unsupported gateway permissions mode.",
			"Use one of: read_write, read_only, write_only, or read_ask.",
			apiv3.FieldProblem{Name: "permissions", Problem: "must be read_write, read_only, write_only, or read_ask"},
		)
	}
}

// Gateway proposal action values persisted in gateway_proposals.action.
const (
	GatewayProposalActionCreate = "create"
	GatewayProposalActionRearm  = "rearm"
	GatewayProposalActionExtend = "extend"
	GatewayProposalActionRevoke = "revoke"
)

// GatewayProposal is a guest gateway requested by an agent session that waits
// for an operator decision. It carries no code and opens no access.
type GatewayProposal struct {
	ID               int64
	ThreadID         int64
	Action           string // create, rearm, extend, revoke
	TargetGatewayID  *int64
	Name             string
	DurationHours    int
	IncludeHistory   bool
	Permissions      string
	RequesterAgentID *int64
	RequesterSession *int64
	RequesterHandle  string
	State            string // pending, approved, rejected
	Reason           string
	GatewayID        *int64
	CreatedAt        time.Time
	DecidedAt        *time.Time
}

// NormalizedPermissions returns the canonical permission mode, defaulting to read_write.
func (p GatewayProposal) NormalizedPermissions() string {
	return GatewayRecord{Permissions: p.Permissions}.NormalizedPermissions()
}

// NormalizedAction returns "create" when Action is empty or unrecognized.
func (p GatewayProposal) NormalizedAction() string {
	switch p.Action {
	case GatewayProposalActionRearm, GatewayProposalActionExtend, GatewayProposalActionRevoke:
		return p.Action
	default:
		return GatewayProposalActionCreate
	}
}

// HistoryScope mirrors GatewayRecord.HistoryScope for a proposal.
func (p GatewayProposal) HistoryScope() string {
	return GatewayRecord{IncludeHistory: p.IncludeHistory}.HistoryScope()
}

// ---------------------------------------------------------------------------
// Targeted agent breadcrumbs (deck mutations)
// ---------------------------------------------------------------------------

// BreadcrumbLineMax is the maximum length of a breadcrumb line.
const BreadcrumbLineMax = 200

// SessionChainLink is one link of a completed handoff chain: a session and
// whether it is still open.
type SessionChainLink struct {
	SessionID int64
	AgentID   int64
	Alive     bool
}

// WakeTarget names the agent (and optionally the session) a breadcrumb goes to.
// A nil SessionID addresses the whole agent.
type WakeTarget struct {
	AgentID   int64
	SessionID *int64
}

// LastLiveSuccessor returns the session to wake along a completed handoff
// chain: the latest link that is still open, even if intermediate links are
// closed. It returns nil when the chain is empty or fully dead.
func LastLiveSuccessor(chain []SessionChainLink) *int64 {
	var last *int64
	for _, link := range chain {
		if link.Alive {
			id := link.SessionID
			last = &id
		}
	}
	return last
}

// SessionToTell names the session that carries on the work of the chain's first one: its
// last live link, of whatever agent. Nobody when they are all over.
func SessionToTell(chain []SessionChainLink) (WakeTarget, bool) {
	for i := len(chain) - 1; i >= 0; i-- {
		if link := chain[i]; link.Alive {
			return WakeTarget{AgentID: link.AgentID, SessionID: &link.SessionID}, true
		}
	}
	return WakeTarget{}, false
}

// WhomToWake decides who is notified of a remark, verdict or end-of-review:
// the block (or deck) author alone, through their participation in the thread.
// lines lists the author's participations (nil entry = the whole agent, else a
// session). Nobody is woken when the author performs the action or has left
// the thread.
func WhomToWake(author int64, sessionAuthor *int64, caller int64, lines []*int64, chain []SessionChainLink) (WakeTarget, bool) {
	if author == caller || len(lines) == 0 {
		return WakeTarget{}, false
	}
	hasWhole := false
	for _, l := range lines {
		if l == nil {
			hasWhole = true
			break
		}
	}
	containsSession := func(id int64) bool {
		for _, l := range lines {
			if l != nil && *l == id {
				return true
			}
		}
		return false
	}
	last := LastLiveSuccessor(chain)
	if last != nil && containsSession(*last) {
		return WakeTarget{AgentID: author, SessionID: last}, true
	}
	if hasWhole {
		// The whole agent participates: wake the last live successor if any.
		return WakeTarget{AgentID: author, SessionID: last}, true
	}
	if sessionAuthor != nil && containsSession(*sessionAuthor) {
		id := *sessionAuthor
		return WakeTarget{AgentID: author, SessionID: &id}, true
	}
	var min *int64
	for _, l := range lines {
		if l != nil && (min == nil || *l < *min) {
			id := *l
			min = &id
		}
	}
	return WakeTarget{AgentID: author, SessionID: min}, true
}

// DeckWarnRecipient is one candidate of an end-of-review notification.
type DeckWarnRecipient struct {
	AgentID   int64
	SessionID *int64
}

// ToWarnOfEnd lists whom to notify when the human finishes a deck: the deck
// owner first, then the author of each live block, once per agent.
func ToWarnOfEnd(ownerAgent int64, ownerSession *int64, blocks []Block) []DeckWarnRecipient {
	var out []DeckWarnRecipient
	seen := map[int64]struct{}{}
	add := func(agent int64, session *int64) {
		if agent <= 0 {
			return
		}
		if _, ok := seen[agent]; ok {
			return
		}
		seen[agent] = struct{}{}
		out = append(out, DeckWarnRecipient{AgentID: agent, SessionID: session})
	}
	add(ownerAgent, ownerSession)
	for _, b := range blocks {
		if b.ArchivedAt != nil {
			continue
		}
		add(b.CreatedBy, b.CreatedSession)
	}
	return out
}

func collapseSpaces(s string) string { return strings.Join(strings.Fields(s), " ") }

func shortenRunes(s string, limit int) string {
	s = collapseSpaces(s)
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	if limit < 1 {
		limit = 1
	}
	return string(r[:limit-1]) + "…"
}

// BreadcrumbLine composes "<before> #<thread> "<subject>"<after>: GET /v2/threads/<id>"
// within BreadcrumbLineMax bytes; only the subject is shortened.
func BreadcrumbLine(before string, threadID int64, subject, after string) string {
	head := fmt.Sprintf("%s #%d \"", before, threadID)
	tail := fmt.Sprintf("\"%s : GET /v2/threads/%d", after, threadID)
	room := BreadcrumbLineMax - len(head) - len(tail)
	subject = collapseSpaces(subject)
	if len(subject) > room {
		if room < 1 {
			room = 1
		}
		cut := room - len("…")
		if cut < 0 {
			cut = 0
		}
		for cut > 0 && !utf8.RuneStart(subject[cut]) {
			cut--
		}
		subject = subject[:cut] + "…"
	}
	line := head + subject + tail
	if len(line) > BreadcrumbLineMax {
		line = line[:BreadcrumbLineMax]
		for len(line) > 0 && !utf8.ValidString(line) {
			line = line[:len(line)-1]
		}
	}
	return line
}

func blockReadHint(threadID, blockID int64) string {
	return fmt.Sprintf(" — agora block read %d %d", threadID, blockID)
}

func deckReadHint(threadID, deckID int64) string {
	return fmt.Sprintf(" — agora deck read %d %d", threadID, deckID)
}

// LineBlockRemark is the breadcrumb line for a remark on the author's block.
func LineBlockRemark(who string, blockID, threadID int64, subject string) string {
	return BreadcrumbLine(fmt.Sprintf("Remark from %s on your block #%d, thread", who, blockID), threadID, subject, blockReadHint(threadID, blockID))
}

// LineDeckRemark is the breadcrumb line for a global remark on the author's deck.
func LineDeckRemark(who string, deckID, threadID int64, subject string) string {
	return BreadcrumbLine(fmt.Sprintf("Remark from %s on your deck #%d, thread", who, deckID), threadID, subject, deckReadHint(threadID, deckID))
}

// LineBlockStatus is the breadcrumb line for a verdict on the author's block.
func LineBlockStatus(who string, blockID int64, statusLabel string, threadID int64, subject string) string {
	return BreadcrumbLine(fmt.Sprintf("%s marked your block #%d \"%s\", thread", who, blockID, statusLabel), threadID, subject, blockReadHint(threadID, blockID))
}

// LineBlockCorrection is the breadcrumb line for a human correction of the author's block.
func LineBlockCorrection(who string, blockID, threadID int64, subject string) string {
	return BreadcrumbLine(fmt.Sprintf("%s corrected your block #%d, thread", who, blockID), threadID, subject, blockReadHint(threadID, blockID))
}

// LineDeckReclassified is the breadcrumb line for an audience change.
func LineDeckReclassified(who, title string, toAgents bool, deckID, threadID int64, subject string) string {
	to := "for human"
	if toAgents {
		to = "as note"
	}
	return BreadcrumbLine(fmt.Sprintf("%s classified \"%s\" %s, thread", who, shortenRunes(title, 60), to), threadID, subject, deckReadHint(threadID, deckID))
}

// LineProposalDecision is the breadcrumb line for an accepted or rejected proposal.
func LineProposalDecision(who string, proposalID, blockID int64, accepted bool, threadID int64, subject string) string {
	verb := "rejected"
	if accepted {
		verb = "accepted"
	}
	return BreadcrumbLine(fmt.Sprintf("%s %s your proposal #%d on block #%d, thread", who, verb, proposalID, blockID), threadID, subject, blockReadHint(threadID, blockID))
}

// LineDeckFeedback is the breadcrumb line for feedback sent from a deck.
func LineDeckFeedback(who string, deckID, threadID int64, subject string) string {
	return BreadcrumbLine(fmt.Sprintf("%s sent feedback on your deck #%d, thread", who, deckID), threadID, subject, deckReadHint(threadID, deckID))
}

// DoneTallyMax bounds the tally embedded in an end-of-review line.
const (
	DoneTallyMax    = 80
	doneTitleMin    = 12
	doneSubjectKept = 16
)

// LineDeckDone is the breadcrumb line for the human finishing a deck. tally is
// nil for a deck read without remarks.
func LineDeckDone(who string, deckID int64, title string, threadID int64, subject string, tally *string) string {
	after := deckReadHint(threadID, deckID)
	var dec *string
	if tally != nil {
		t := shortenRunes(*tally, DoneTallyMax)
		dec = &t
	}
	before := func(t string) string {
		if dec == nil {
			return fmt.Sprintf("%s finished reading \"%s\", thread", who, t)
		}
		return fmt.Sprintf("%s finished with \"%s\": %s, thread", who, t, *dec)
	}
	fixed := len(fmt.Sprintf("%s #%d \"", before(""), threadID)) + len(fmt.Sprintf("\"%s : GET /v2/threads/%d", after, threadID))
	guard := len(collapseSpaces(subject))
	if guard > doneSubjectKept {
		guard = doneSubjectKept
	}
	spot := BreadcrumbLineMax - fixed - guard
	if spot < doneTitleMin {
		spot = doneTitleMin
	}
	return BreadcrumbLine(before(shortenRunes(title, spot)), threadID, subject, after)
}

var (
	headerHeadingPattern = regexp.MustCompile(`^\s{0,3}#{1,6}\s+\S`)
	headerTablePattern   = regexp.MustCompile(`^\s*\|`)
	headerCodePattern    = regexp.MustCompile(`^\s{0,3}(` + "```" + `|~~~)`)
)

const blockHeaderMaxUTF16 = 400

// IsBlockHeader reports whether a block is a short heading-only text block
// that does not need a verdict.
func IsBlockHeader(blockType string, content *string) bool {
	if blockType != "text" || content == nil {
		return false
	}
	normalized := strings.ReplaceAll(strings.ReplaceAll(*content, "\r\n", "\n"), "\r", "\n")
	raw := strings.Split(normalized, "\n")
	start := -1
	for i, line := range raw {
		if strings.TrimSpace(line) != "" {
			start = i
			break
		}
	}
	if start < 0 {
		return false
	}
	lines := raw[start:]
	if !headerHeadingPattern.MatchString(lines[0]) {
		return false
	}
	body := lines[1:]
	for _, line := range body {
		if headerTablePattern.MatchString(line) || headerCodePattern.MatchString(line) || headerHeadingPattern.MatchString(line) {
			return false
		}
	}
	trimmed := strings.TrimSpace(strings.Join(body, "\n"))
	n := 0
	for _, r := range trimmed {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n <= blockHeaderMaxUTF16
}

// BlockStatusLabel returns the label of a verdict key for breadcrumb lines.
func BlockStatusLabel(status string, choices []DeckChoice) string {
	switch status {
	case "to_review":
		return "to review"
	case "kept":
		return "kept"
	case "discarded":
		return "discarded"
	case "to_redo":
		return "redo"
	}
	for _, c := range choices {
		if c.Key == status {
			return c.Label
		}
	}
	return status
}

func lowercaseFirstIfWord(label string) string {
	r := []rune(label)
	if len(r) > 1 && unicode.IsLower(r[1]) {
		r[0] = unicode.ToLower(r[0])
		return string(r)
	}
	return label
}

// DecisionTally summarises a deck's verdicts, e.g. "1 kept, 6 to review". Only the
// blocks that offer choices count. Choices keep their order, other statuses follow, then
// the blocks answered by a remark alone; "to review" comes last.
func DecisionTally(blocks []Block) string {
	const commented, toReview = "commented", "to_review"
	choices := DeckChoicesOf(blocks)
	var order []string
	for _, c := range choices {
		order = append(order, c.Key)
	}
	answered := panelsCommentedByHuman(blocks)
	counts := map[string]int{}
	for _, b := range blocks {
		if !BlockAsksDecision(b) {
			continue
		}
		st := toReview
		switch {
		case IsBlockDecided(b.Status):
			st = *b.Status
			if !slices.Contains(order, st) {
				order = append(order, st)
			}
		case answered[b.ID]:
			st = commented
		}
		counts[st]++
	}
	if len(counts) == 0 {
		return "no decisions"
	}
	var parts []string
	for _, st := range append(order, commented, toReview) {
		if counts[st] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", counts[st], lowercaseFirstIfWord(BlockStatusLabel(st, choices))))
		}
	}
	return strings.Join(parts, ", ")
}

// LineBlockProposal is the breadcrumb line for a change proposed on the author's block.
func LineBlockProposal(who string, proposalID, blockID, threadID int64, subject string) string {
	return BreadcrumbLine(fmt.Sprintf("%s proposed a change #%d to your block #%d, thread", who, proposalID, blockID), threadID, subject, blockReadHint(threadID, blockID))
}
