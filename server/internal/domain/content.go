package domain

import (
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
	"strings"
	"time"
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
	RemarkBodyMaxLen   = 4000
	ProposalReasonMax  = 500

	GatewayNameMinLen      = 2
	GatewayNameMaxLen      = 40
	GatewayDefaultDuration = 24 * time.Hour
	GatewayMaxDuration     = 168 * time.Hour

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
	ID            int64
	Subject       string
	State         string
	Scope         string
	OwnerUserID   *int64
	TeamID        *int64
	LastMessageID *int64
}

// ActorIdentity describes the author of a document, attachment, deck, or remark.
type ActorIdentity struct {
	AgentID     int64
	Name        string
	Machine     string
	AgentType   string
	Repo        string
	SessionID   *int64
	SessionCode string
	SessionRole string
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
// sent by `agora deck open --choice "Yes|No"`.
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
	ID             int64
	ThreadID       int64
	Title          string
	OwnerAgent     int64
	CreatedSession *int64
	Owner          ActorIdentity
	Nature         string
	Choices        []DeckChoice
	Audience       string
	State            string
	Round            int
	ReadyAt          *time.Time
	ReadyBy          *int64
	ReadySession     *int64
	ReviewedAt       *time.Time
	LegacyDocumentID *int64
	CreatedAt        time.Time
	ArchivedAt     *time.Time
	ArchivedBy     string
	PinnedAt       *time.Time
	PinnedBy       string
	Blocks         []Block
	GlobalRemarks  []BlockRemark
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
	ID         int64
	Kind       string
	Author     string
	AuthorKind string
	Content    string
	CreatedAt  time.Time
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
	case "", "human", "humain":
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
// An empty slice returns nil, meaning the deck uses the default choice set.
func ValidateDeckChoices(raw []DeckChoice) ([]DeckChoice, *Refusal) {
	if len(raw) == 0 {
		return nil, nil
	}
	if len(raw) < 2 || len(raw) > 4 {
		return nil, InvalidInput(
			apiv3.CodeInvalidChoices,
			"A deck must define between 2 and 4 choices.",
			"Provide between 2 and 4 distinct choices, or omit choices to use the default set.",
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
