package app

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

const gatewayCodeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// ContentService implements use cases for documents, attachments, review decks,
// guest gateways, and AEAD-encrypted secrets.
type ContentService struct {
	tx                ports.TxManager
	repo              ports.ContentRepository
	objects           ports.ObjectStore
	bus               ports.EventBus
	clock             ports.Clock
	secretKeys        domain.SecretKeyRing
	threadReadChecker func(ctx context.Context, actor domain.Actor, threadID int64) (bool, error)
	pendingCodesMu    sync.RWMutex
	pendingCodes      map[int64]string
}

// SetEventBus attaches a real-time EventBus so targeted deck breadcrumbs wake
// the recipient's connector immediately on machine_<id>.
func (s *ContentService) SetEventBus(bus ports.EventBus) {
	s.bus = bus
}

// SetThreadReadChecker attaches the canonical thread-read authorization check
// (MessagingService.CanReadThread) so cross-thread attachment, remark, and
// proposal visibility strictly follows the messaging authorization rules.
func (s *ContentService) SetThreadReadChecker(fn func(ctx context.Context, actor domain.Actor, threadID int64) (bool, error)) {
	s.threadReadChecker = fn
}

type agentMachineResolver interface {
	GetAgentMachineID(ctx context.Context, agentID int64) (int64, error)
}

// NewContentService wires a ContentService with its required ports and key ring.
func NewContentService(
	tx ports.TxManager,
	repo ports.ContentRepository,
	objects ports.ObjectStore,
	clk ports.Clock,
	secretKeys domain.SecretKeyRing,
) *ContentService {
	return &ContentService{
		tx:           tx,
		repo:         repo,
		objects:      objects,
		clock:        clk,
		secretKeys:   secretKeys,
		pendingCodes: make(map[int64]string),
	}
}

// AttachmentTokenSecret derives a stable 32-byte HMAC key for attachment
// download tokens from the active AEAD secret key when configured.
func (s *ContentService) AttachmentTokenSecret() []byte {
	key, ok := s.secretKeys.Keys[s.secretKeys.ActiveKeyID]
	if !ok || len(key) == 0 {
		return nil
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte("agora:attachment-token"))
	return mac.Sum(nil)
}

// DeriveGatewayCode deterministically derives a single-use agp- activation code
// from salt using the active secret key so operators can retrieve it while pending.
func (s *ContentService) DeriveGatewayCode(salt string) (string, bool) {
	key, ok := s.secretKeys.Keys[s.secretKeys.ActiveKeyID]
	if !ok || len(key) == 0 || strings.TrimSpace(salt) == "" {
		return "", false
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte("gateway/" + salt))
	encoded := strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(mac.Sum(nil)))
	if len(encoded) > 26 {
		encoded = encoded[:26]
	}
	return "agp-" + encoded, true
}

// RecomputeGatewayCode returns the clear-text activation code for a pending
// gateway when it can be verified against gw.CodeHash.
func (s *ContentService) RecomputeGatewayCode(gw domain.GatewayRecord, now time.Time) (string, bool) {
	if gw.State(now) != "to_activate" {
		return "", false
	}
	if code, ok := s.DeriveGatewayCode(gw.Salt); ok && SHA256Hex(code) == gw.CodeHash {
		return code, true
	}
	s.pendingCodesMu.RLock()
	cached, ok := s.pendingCodes[gw.ID]
	s.pendingCodesMu.RUnlock()
	if ok && SHA256Hex(cached) == gw.CodeHash {
		return cached, true
	}
	return "", false
}

// --- Input / Result DTOs ---

// DepositDocumentInput carries parameters for creating a Markdown document.
type DepositDocumentInput struct {
	Title    string
	Content  string
	Audience string
	Display  string
	Pinned   bool
}

// ReplaceDocumentInput carries parameters for depositing a new document version.
type ReplaceDocumentInput struct {
	Title   *string
	Content string
	Pinned  *bool
}

// ReplaceDocumentResult returns the updated document and whether it changed.
type ReplaceDocumentResult struct {
	Document  domain.Document
	Unchanged bool
	MessageID *int64
}

// UploadAttachmentInput carries parameters for uploading a binary attachment.
type UploadAttachmentInput struct {
	Name        string
	ContentType string
	// Data holds a fully buffered payload. Prefer Body for large uploads.
	Data []byte
	// Body streams the payload to the object store without buffering it in
	// memory. Size is the declared length, or -1 when unknown. Release, when set,
	// frees the underlying source (for example a spooled multipart part).
	Body               io.Reader
	Size               int64
	Release            func()
	SkipCarrierMessage bool
}

// Close frees the streaming source of the upload, if any.
func (in UploadAttachmentInput) Close() {
	if in.Release != nil {
		in.Release()
	}
}

// CreateDeckInput carries parameters for creating a review deck.
type CreateDeckInput struct {
	Title    string
	Audience string
	State    string
	Pinned   bool
}

// SetDeckReadyResult returns the updated deck and block/file counts after a
// ready or withdraw transition.
type SetDeckReadyResult struct {
	Deck   domain.Deck
	Round  int
	Blocks int
	Files  int
}

// AddBlockInput carries parameters for adding a block to a review deck.
type AddBlockInput struct {
	Type         string
	Content      string
	AttachmentID *int64
	Caption      string
	Choices      []domain.DeckChoice
	Beside       bool   // beside the panel before it, below otherwise
	Panel        *int64 // the block that opens the panel this one joins; nil: a panel of its own
	After        *int64
	Confirm      bool
}

// SetBlockStatusInput carries parameters for setting an operator verdict on a block.
type SetBlockStatusInput struct {
	Status  *string
	Version int
}

// AddBlockRemarkInput carries parameters for posting a remark on a block.
type AddBlockRemarkInput struct {
	Body          string
	Anchor        []byte
	AnchorVersion *int
	ReplyTo       *int64
}

// CreateBlockProposalInput carries parameters for opening a proposal on a block.
type CreateBlockProposalInput struct {
	Operation   string
	Content     *string
	Caption     *string
	Reason      *string
	VersionBase int
}

// CreateGatewayInput carries parameters for issuing a guest gateway invitation.
type CreateGatewayInput struct {
	Name           string
	DurationHours  int
	IncludeHistory *bool
	Permissions    string
}

// GatewayAskInput carries parameters for a structured question from a guest gateway
// to the thread's human participant(s).
type GatewayAskInput struct {
	Content     string
	Summary     string
	Options     []string
	Recommended *int
}

// CreateGatewayResult pairs the created gateway record with its one-time code.
type CreateGatewayResult struct {
	Gateway domain.GatewayRecord
	Code    string
	Action  string
	// Proposal is set instead of Gateway when an agent session asked and an
	// operator still has to approve.
	Proposal *domain.GatewayProposal
}

// GuestView holds the isolated thread projection returned to a guest gateway.
type GuestView struct {
	Gateway       domain.GatewayRecord
	Thread        domain.ThreadSummary
	Messages      []domain.GatewayMessage
	Documents     []domain.Document
	LastID        int64
	MoreRemaining bool
}

// ActivateGatewayResult returns the bearer gateway token and initial thread view.
type ActivateGatewayResult struct {
	Token string
	View  GuestView
}

// EntrustSecretInput carries parameters for storing an AEAD-encrypted secret.
type EntrustSecretInput struct {
	Secret              string
	Note                string
	Label               string
	ForHuman            bool
	RecipientSessionIDs []int64
	TTLSeconds          int
	TTLMinutes          int
}

// EntrustSecretResult returns non-sensitive metadata for a newly stored secret.
type EntrustSecretResult struct {
	Record       domain.SecretRecord
	KeyID        string
	Label        string
	TTLMinutes   int
	AuthorHandle string
	OwnerUserID  int64
}

// ClaimSecretResult returns the decrypted secret payload to an authorized session.
type ClaimSecretResult struct {
	ID     int64
	Secret string
	Note   *string
	Erased bool
}

// RevealHumanSecretResult returns the one-time decrypted secret payload for a human operator.
type RevealHumanSecretResult struct {
	ID          int64
	ThreadID    int64
	Label       string
	Value       string
	RevealedAt  time.Time
	Consumed    bool
	OwnerUserID int64
}

// DestroyHumanSecretResult confirms destruction of an Agent-to-Human secret.
type DestroyHumanSecretResult struct {
	ID          int64
	ThreadID    int64
	Destroyed   bool
	DestroyedAt time.Time
	OwnerUserID int64
}

// --- Documents ---

// DepositDocument creates a new Markdown document (v1) in threadID.
func (s *ContentService) DepositDocument(ctx context.Context, actor domain.Actor, threadID int64, in DepositDocumentInput) (domain.Document, error) {
	thread, err := s.requireThreadWritableSession(ctx, actor, threadID)
	if err != nil {
		return domain.Document{}, err
	}
	title, ref := domain.ValidateDocumentTitle(in.Title)
	if ref != nil {
		return domain.Document{}, ref
	}
	content, ref := domain.ValidateDocumentContent(in.Content)
	if ref != nil {
		return domain.Document{}, ref
	}
	audience, ref := domain.NormalizeAudience(in.Audience)
	if ref != nil {
		return domain.Document{}, ref
	}

	now := s.clock.Now().UTC()
	sessID := actor.SessionID
	agentID := actor.AgentID

	var doc domain.Document
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		created, err := s.repo.CreateDocument(txCtx, domain.Document{
			ThreadID:       threadID,
			Title:          title,
			Content:        content,
			CreatedBy:      agentID,
			CreatedSession: &sessID,
			Audience:       audience,
		}, in.Pinned, actor.Handle(), now)
		if err != nil {
			return err
		}
		ev := "document"
		docID := created.ID
		msgText := fmt.Sprintf("Document %q deposited by %s", title, actor.Handle())
		if _, err := s.repo.AppendThreadMessage(
			txCtx, thread, "system", nil, nil, &agentID, &sessID, msgText, &docID, &ev, now,
		); err != nil {
			return err
		}
		doc = created
		return nil
	})
	if err != nil {
		return domain.Document{}, err
	}
	return doc, nil
}

// ReplaceDocumentVersion creates the next version of an existing document.
func (s *ContentService) ReplaceDocumentVersion(ctx context.Context, actor domain.Actor, threadID, docID int64, in ReplaceDocumentInput) (ReplaceDocumentResult, error) {
	thread, err := s.requireThreadWritableSession(ctx, actor, threadID)
	if err != nil {
		return ReplaceDocumentResult{}, err
	}
	content, ref := domain.ValidateDocumentContent(in.Content)
	if ref != nil {
		return ReplaceDocumentResult{}, ref
	}
	var nextTitle string
	if in.Title != nil {
		t, ref := domain.ValidateDocumentTitle(*in.Title)
		if ref != nil {
			return ReplaceDocumentResult{}, ref
		}
		nextTitle = t
	}

	now := s.clock.Now().UTC()
	sessID := actor.SessionID
	agentID := actor.AgentID

	var res ReplaceDocumentResult
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		cur, err := s.repo.GetDocument(txCtx, threadID, docID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(apiv3.CodeNotFound, "Document not found.", "Verify the document ID and thread ID.")
			}
			return err
		}
		if cur.DeckID != nil {
			if err := s.checkDeckEditableInThreadTx(txCtx, actor, threadID, *cur.DeckID, in.Pinned != nil); err != nil {
				return err
			}
		} else if err := s.CanEditDeck(txCtx, actor, cur.CreatedBy); err != nil {
			return err
		}
		if cur.ArchivedAt != nil {
			return domain.Conflict(
				apiv3.CodeDocumentArchived,
				"Cannot version an archived document.",
				"Restore the document before publishing a new version.",
			)
		}
		title := cur.Title
		if nextTitle != "" {
			title = nextTitle
		}
		if title == cur.Title && content == cur.Content && in.Pinned == nil {
			res = ReplaceDocumentResult{Document: cur, Unchanged: true}
			return nil
		}

		updated, err := s.repo.UpdateDocumentVersion(txCtx, threadID, docID, title, content, in.Pinned, agentID, &sessID, actor.Handle(), now)
		if err != nil {
			return err
		}
		ev := "document"
		dID := updated.ID
		msgText := fmt.Sprintf("%s updated %q (v%d)", actor.Handle(), updated.Title, updated.Version)
		msgID, err := s.repo.AppendThreadMessage(
			txCtx, thread, "system", nil, nil, &agentID, &sessID, msgText, &dID, &ev, now,
		)
		if err != nil {
			return err
		}
		res = ReplaceDocumentResult{
			Document:  updated,
			Unchanged: false,
			MessageID: &msgID,
		}
		return nil
	})
	if err != nil {
		return ReplaceDocumentResult{}, err
	}
	return res, nil
}

// ListDocuments returns all visible documents in threadID.
func (s *ContentService) ListDocuments(ctx context.Context, actor domain.Actor, threadID int64, includeArchived bool, limit int) ([]domain.Document, error) {
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return nil, err
	}
	return s.repo.ListDocuments(ctx, threadID, includeArchived, clampLimit(limit))
}

// GetDocument returns a single document with its full Markdown content.
func (s *ContentService) GetDocument(ctx context.Context, actor domain.Actor, threadID, docID int64) (domain.Document, error) {
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return domain.Document{}, err
	}
	doc, err := s.repo.GetDocument(ctx, threadID, docID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Document{}, domain.NotFound(apiv3.CodeNotFound, "Document not found.", "Verify the document ID.")
		}
		return domain.Document{}, err
	}
	return doc, nil
}

// --- Attachments ---

// UploadAttachment stores binary content in ObjectStore outside any DB
// transaction, then persists metadata in PostgreSQL.
func (s *ContentService) UploadAttachment(ctx context.Context, actor domain.Actor, threadID int64, in UploadAttachmentInput) (domain.Attachment, error) {
	if s.objects == nil {
		return domain.Attachment{}, fmt.Errorf("object store is not configured")
	}
	thread, agentID, sessionID, err := s.requireThreadWriter(ctx, actor, threadID)
	if err != nil {
		return domain.Attachment{}, err
	}
	tooLarge := func() error {
		return domain.NewRefusal(
			413,
			apiv3.CodeAttachmentTooLarge,
			"Attachment exceeds the 100 MiB size limit.",
			"Reduce the file size below 100 MiB and retry.",
		)
	}
	var (
		header   []byte
		body     io.Reader
		declared int64
	)
	if in.Body != nil {
		if in.Size > apiv3.AttachmentMaxBytes {
			return domain.Attachment{}, tooLarge()
		}
		peek := make([]byte, attachmentSniffBytes)
		n, rerr := io.ReadFull(in.Body, peek)
		if rerr != nil && !errors.Is(rerr, io.EOF) && !errors.Is(rerr, io.ErrUnexpectedEOF) {
			return domain.Attachment{}, fmt.Errorf("read attachment header: %w", rerr)
		}
		header = peek[:n]
		declared = in.Size
		body = io.MultiReader(bytes.NewReader(header), in.Body)
	} else {
		header = in.Data
		declared = int64(len(in.Data))
		body = bytes.NewReader(in.Data)
	}
	if len(header) == 0 {
		return domain.Attachment{}, domain.InvalidInput(
			apiv3.CodeEmptyAttachment,
			"Attachment body cannot be empty.",
			"Provide non-empty file content.",
		)
	}
	if declared > apiv3.AttachmentMaxBytes {
		return domain.Attachment{}, domain.NewRefusal(
			413,
			apiv3.CodeAttachmentTooLarge,
			"Attachment exceeds the 100 MiB size limit.",
			"Reduce the file size below 100 MiB and retry.",
		)
	}
	name, ref := domain.ValidateAttachmentName(in.Name)
	if ref != nil {
		return domain.Attachment{}, ref
	}
	// Never trust client-supplied Content-Type: detect strictly from magic bytes / UTF-8 text.
	contentType := domain.DetectAttachmentContentType(header)

	keyRand, err := randomHex(16)
	if err != nil {
		return domain.Attachment{}, err
	}
	ext := strings.ToLower(path.Ext(name))
	if len(ext) > 12 {
		ext = ""
	}
	objectKey := fmt.Sprintf("threads/%d/%s%s", threadID, keyRand, ext)

	// Upload binary payload to S3/MinIO outside the database transaction.
	if in.Body != nil {
		// Never store more than the ceiling, even when the declared size lies.
		body = &ceilingReader{r: body, remaining: apiv3.AttachmentMaxBytes + 1}
	}
	meta, err := s.objects.Put(ctx, objectKey, contentType, declared, body)
	if err != nil {
		_ = s.objects.Delete(ctx, objectKey)
		return domain.Attachment{}, fmt.Errorf("store attachment object: %w", err)
	}
	if meta.SizeBytes > apiv3.AttachmentMaxBytes {
		_ = s.objects.Delete(ctx, objectKey)
		return domain.Attachment{}, tooLarge()
	}

	now := s.clock.Now().UTC()
	var att domain.Attachment
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var msgIDPtr *int64
		if !in.SkipCarrierMessage {
			carrierText := fmt.Sprintf("1 attachment: %s (%d B, %s)", name, meta.SizeBytes, contentType)
			msgID, err := s.repo.AppendThreadMessage(
				txCtx, thread, domain.MessageKindMessage, &agentID, sessionID, nil, nil, carrierText, nil, nil, now,
			)
			if err != nil {
				return err
			}
			msgIDPtr = &msgID
		}
		created, err := s.repo.CreateAttachment(txCtx, domain.Attachment{
			ThreadID:       threadID,
			MessageID:      msgIDPtr,
			Name:           name,
			ContentType:    contentType,
			SizeBytes:      meta.SizeBytes,
			SHA256:         meta.SHA256,
			ObjectKey:      meta.Key,
			CreatedBy:      agentID,
			CreatedSession: sessionID,
		}, now)
		if err != nil {
			return err
		}
		att = created
		return nil
	})
	if err != nil {
		// Best-effort cleanup of orphaned S3 object on DB failure.
		_ = s.objects.Delete(ctx, objectKey)
		return domain.Attachment{}, err
	}
	return att, nil
}

// ListAttachments returns metadata for attachments in threadID.
func (s *ContentService) ListAttachments(ctx context.Context, actor domain.Actor, threadID int64, includeArchived bool, limit int) ([]domain.Attachment, error) {
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return nil, err
	}
	return s.repo.ListAttachments(ctx, threadID, includeArchived, clampLimit(limit))
}

// GetAttachmentMetadata verifies thread readability and returns attachment
// metadata without opening the underlying object stream.
func (s *ContentService) GetAttachmentMetadata(ctx context.Context, actor domain.Actor, threadID, attID int64) (domain.Attachment, error) {
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return domain.Attachment{}, err
	}
	att, err := s.repo.GetAttachment(ctx, threadID, attID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Attachment{}, domain.NotFound(apiv3.CodeAttachmentMissing, "Attachment not found.", "Verify the attachment ID.")
		}
		return domain.Attachment{}, err
	}
	return att, nil
}

// GetAttachmentMetadataByToken returns attachment metadata after the HTTP
// layer has verified a short-lived HMAC token bound to (threadID, attID).
func (s *ContentService) GetAttachmentMetadataByToken(ctx context.Context, threadID, attID int64) (domain.Attachment, error) {
	att, err := s.repo.GetAttachment(ctx, threadID, attID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Attachment{}, domain.NotFound(apiv3.CodeAttachmentMissing, "Attachment not found.", "Verify the attachment ID.")
		}
		return domain.Attachment{}, err
	}
	return att, nil
}

// OpenAttachmentObject opens the object stream for a previously resolved attachment.
func (s *ContentService) OpenAttachmentObject(ctx context.Context, att domain.Attachment) (io.ReadCloser, error) {
	if s.objects == nil {
		return nil, fmt.Errorf("object store is not configured")
	}
	rc, _, err := s.objects.Get(ctx, att.ObjectKey)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, domain.NotFound(apiv3.CodeAttachmentMissing, "Attachment object is missing from storage.", "Re-upload the attachment.")
		}
		return nil, fmt.Errorf("read attachment object: %w", err)
	}
	return rc, nil
}

// DownloadAttachment returns the attachment metadata and an open stream from ObjectStore.
func (s *ContentService) DownloadAttachment(ctx context.Context, actor domain.Actor, threadID, attID int64) (domain.Attachment, io.ReadCloser, error) {
	if s.objects == nil {
		return domain.Attachment{}, nil, fmt.Errorf("object store is not configured")
	}
	att, err := s.GetAttachmentMetadata(ctx, actor, threadID, attID)
	if err != nil {
		return domain.Attachment{}, nil, err
	}
	rc, err := s.OpenAttachmentObject(ctx, att)
	if err != nil {
		return domain.Attachment{}, nil, err
	}
	return att, rc, nil
}

// DownloadAttachmentByToken streams an attachment after the HTTP layer has
// verified a short-lived HMAC token bound to (threadID, attID).
func (s *ContentService) DownloadAttachmentByToken(ctx context.Context, threadID, attID int64) (domain.Attachment, io.ReadCloser, error) {
	if s.objects == nil {
		return domain.Attachment{}, nil, fmt.Errorf("object store is not configured")
	}
	att, err := s.GetAttachmentMetadataByToken(ctx, threadID, attID)
	if err != nil {
		return domain.Attachment{}, nil, err
	}
	rc, err := s.OpenAttachmentObject(ctx, att)
	if err != nil {
		return domain.Attachment{}, nil, err
	}
	return att, rc, nil
}

// --- Review Decks, Blocks, Remarks & Proposals ---

// CreateDeck creates a new review deck inside threadID. It opens to read; it becomes to
// decide with its first block that offers choices.
func (s *ContentService) CreateDeck(ctx context.Context, actor domain.Actor, threadID int64, in CreateDeckInput) (domain.Deck, error) {
	_, agentID, sessionID, err := s.requireThreadWriter(ctx, actor, threadID)
	if err != nil {
		return domain.Deck{}, err
	}
	title, ref := domain.ValidateDocumentTitle(in.Title)
	if ref != nil {
		return domain.Deck{}, ref
	}
	audience, ref := domain.NormalizeAudience(in.Audience)
	if ref != nil {
		return domain.Deck{}, ref
	}
	state, ref := domain.NormalizeDeckState(in.State, audience)
	if ref != nil {
		return domain.Deck{}, ref
	}

	now := s.clock.Now().UTC()
	var deck domain.Deck
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		created, err := s.repo.CreateDeck(txCtx, domain.Deck{
			ThreadID:       threadID,
			Title:          title,
			OwnerAgent:     agentID,
			CreatedSession: sessionID,
			Nature:         "read",
			Audience:       audience,
			State:          state,
			Round:          1,
		}, in.Pinned, actor.Handle(), now)
		if err != nil {
			return err
		}
		deck = created
		return nil
	})
	if err != nil {
		return domain.Deck{}, err
	}
	return deck, nil
}

// ListDecks returns review decks attached to threadID.
func (s *ContentService) ListDecks(ctx context.Context, actor domain.Actor, threadID int64, includeArchived bool, limit int) ([]domain.Deck, error) {
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return nil, err
	}
	decks, err := s.repo.ListDecks(ctx, threadID, includeArchived, clampLimit(limit))
	if err != nil {
		return nil, err
	}
	now := s.clock.Now().UTC()
	gwCache := make(map[int64]bool, len(decks))
	var candidateTIDs []int64
	for i := range decks {
		for _, l := range decks[i].AttachedThreads {
			candidateTIDs = append(candidateTIDs, l.ThreadID)
		}
	}
	readable, err := s.FilterReadableThreadIDs(ctx, actor, threadID, candidateTIDs)
	if err != nil {
		return nil, err
	}
	for i := range decks {
		originID := decks[i].OriginThreadID
		if originID <= 0 {
			originID = decks[i].ThreadID
			decks[i].OriginThreadID = originID
		}
		hasGW, ok := gwCache[originID]
		if !ok {
			if pol, pErr := s.repo.GetThreadDeckPolicy(ctx, originID, now); pErr == nil {
				hasGW = pol.HasActiveGateway
			}
			gwCache[originID] = hasGW
		}
		decks[i].OriginHasActiveGateway = hasGW
		decks[i].AttachedThreads = filterDeckThreadsForActor(actor, threadID, decks[i].IsOrigin, decks[i].AttachedThreads, readable)
	}
	return decks, nil
}

// GetDeck returns a review deck with its ordered blocks, remarks, and proposals.
func (s *ContentService) GetDeck(ctx context.Context, actor domain.Actor, threadID, deckID int64, includeArchived bool) (domain.Deck, error) {
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return domain.Deck{}, err
	}
	deck, err := s.getDeckResolvingLegacy(ctx, threadID, deckID, includeArchived)
	if err != nil {
		return domain.Deck{}, err
	}
	if err := s.enrichDeckForActor(ctx, actor, threadID, &deck); err != nil {
		return domain.Deck{}, err
	}
	return deck, nil
}

// GetDeckForRound returns a review deck projected to a specific round (or the
// current round when round <= 0) along with the summary of all rounds.
func (s *ContentService) GetDeckForRound(ctx context.Context, actor domain.Actor, threadID, deckID int64, includeArchived bool, round int) (domain.Deck, []domain.DeckRoundSummary, error) {
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return domain.Deck{}, nil, err
	}
	deck, rounds, err := s.repo.GetDeckForRound(ctx, threadID, deckID, includeArchived, round)
	if errors.Is(err, domain.ErrNotFound) {
		if resolved, rErr := s.repo.ResolveLegacyDocumentDeckID(ctx, deckID); rErr == nil && resolved != deckID {
			deck, rounds, err = s.repo.GetDeckForRound(ctx, threadID, resolved, includeArchived, round)
		}
	}
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Deck{}, nil, domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the deck ID.")
		}
		return domain.Deck{}, nil, err
	}
	if err := s.enrichDeckForActor(ctx, actor, threadID, &deck); err != nil {
		return domain.Deck{}, nil, err
	}
	return deck, rounds, nil
}

func (s *ContentService) getDeckResolvingLegacy(ctx context.Context, threadID, deckID int64, includeArchived bool) (domain.Deck, error) {
	deck, err := s.repo.GetDeck(ctx, threadID, deckID, includeArchived)
	if errors.Is(err, domain.ErrNotFound) {
		if resolved, rErr := s.repo.ResolveLegacyDocumentDeckID(ctx, deckID); rErr == nil && resolved != deckID {
			deck, err = s.repo.GetDeck(ctx, threadID, resolved, includeArchived)
		}
	}
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Deck{}, domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the deck ID.")
		}
		return domain.Deck{}, err
	}
	return deck, nil
}

func (s *ContentService) enrichDeckForActor(ctx context.Context, actor domain.Actor, threadID int64, deck *domain.Deck) error {
	if deck == nil {
		return nil
	}
	if deck.OriginThreadID <= 0 {
		deck.OriginThreadID = deck.ThreadID
	}
	if pol, err := s.repo.GetThreadDeckPolicy(ctx, deck.OriginThreadID, s.clock.Now().UTC()); err == nil {
		deck.OriginHasActiveGateway = pol.HasActiveGateway
	}
	candidateTIDs := make([]int64, 0, len(deck.AttachedThreads)+len(deck.GlobalRemarks))
	for _, l := range deck.AttachedThreads {
		candidateTIDs = append(candidateTIDs, l.ThreadID)
	}
	for _, rm := range deck.GlobalRemarks {
		candidateTIDs = append(candidateTIDs, rm.ThreadID)
	}
	for i := range deck.Blocks {
		for _, rm := range deck.Blocks[i].Remarks {
			candidateTIDs = append(candidateTIDs, rm.ThreadID)
		}
		for _, p := range deck.Blocks[i].OpenProposals {
			candidateTIDs = append(candidateTIDs, p.ThreadID)
		}
	}
	readable, err := s.FilterReadableThreadIDs(ctx, actor, threadID, candidateTIDs)
	if err != nil {
		return err
	}
	deck.AttachedThreads = filterDeckThreadsForActor(actor, threadID, deck.IsOrigin, deck.AttachedThreads, readable)
	deck.GlobalRemarks = domain.FilterDeckRemarksByReadableThreads(deck.GlobalRemarks, readable)
	for i := range deck.Blocks {
		deck.Blocks[i].Remarks = domain.FilterDeckRemarksByReadableThreads(deck.Blocks[i].Remarks, readable)
		deck.Blocks[i].OpenProposals = domain.FilterBlockProposalsByReadableThreads(deck.Blocks[i].OpenProposals, readable)
	}
	return nil
}

func filterDeckThreadsForActor(actor domain.Actor, threadID int64, isOrigin bool, links []domain.DeckThreadLink, readable map[int64]bool) []domain.DeckThreadLink {
	if len(links) == 0 || len(readable) == 0 {
		return nil
	}
	out := make([]domain.DeckThreadLink, 0, len(links))
	for _, l := range links {
		if !readable[l.ThreadID] {
			continue
		}
		if actor.Kind != domain.ActorOperator && !isOrigin && !l.IsOrigin && l.ThreadID != threadID {
			continue
		}
		out = append(out, l)
	}
	return out
}

// SetDeckReady transitions a document between draft and ready states.
// Marking ready requires at least one active block in the current round and
// emits one system pill without waking agents. Withdrawing back to draft is
// refused with 409 review_started once review activity has occurred.
func (s *ContentService) SetDeckReady(ctx context.Context, actor domain.Actor, threadID, deckID int64, withdraw bool) (SetDeckReadyResult, error) {
	thread, agentID, sessionID, err := s.requireThreadWriter(ctx, actor, threadID)
	if err != nil {
		return SetDeckReadyResult{}, err
	}
	whoName := actor.Handle()
	par := "agent"
	if actor.Kind == domain.ActorOperator {
		par = "humain"
		if actor.UserLogin != "" {
			whoName = actor.UserLogin
		}
	}
	now := s.clock.Now().UTC()
	var res SetDeckReadyResult
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		cur, err := s.getDeckResolvingLegacy(txCtx, threadID, deckID, true)
		if err != nil {
			return err
		}
		deckID = cur.ID
		if err := s.checkDeckEditableInThreadTx(txCtx, actor, threadID, deckID, false); err != nil {
			return err
		}
		if withdraw {
			updated, blocks, files, err := s.repo.WithdrawDeckReady(txCtx, threadID, deckID)
			if err != nil {
				if errors.Is(err, domain.ErrNotFound) {
					return domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the deck ID.")
				}
				return err
			}
			res = SetDeckReadyResult{
				Deck:   updated,
				Round:  updated.Round,
				Blocks: blocks,
				Files:  files,
			}
			return nil
		}

		updated, blocks, files, err := s.repo.MarkDeckReady(txCtx, threadID, deckID, agentID, sessionID, now)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the deck ID.")
			}
			return err
		}
		eventData := map[string]any{
			"action":   "ready",
			"document": updated.ID,
			"titre":    updated.Title,
			"round":    updated.Round,
			"blocs":    blocks,
			"fichiers": files,
			"nature":   updated.Nature,
			"qui":      whoName,
			"par":      par,
		}
		content := fmt.Sprintf("%s marked %q ready for review", whoName, updated.Title)
		if updated.Round > 1 {
			content = fmt.Sprintf("%s marked %q ready for review (round %d)", whoName, updated.Title, updated.Round)
		}
		if _, err := s.repo.AppendThreadSystemMessage(
			txCtx, thread, &agentID, sessionID, content, "document", eventData, now,
		); err != nil {
			return err
		}
		res = SetDeckReadyResult{
			Deck:   updated,
			Round:  updated.Round,
			Blocks: blocks,
			Files:  files,
		}
		return nil
	})
	if err != nil {
		return SetDeckReadyResult{}, err
	}
	return res, nil
}

// GetBlockDetail returns a block with author, section, remarks and open
// proposals filtered to threads readable by actor. Callers must have authorised
// thread access beforehand.
func (s *ContentService) GetBlockDetail(ctx context.Context, actor domain.Actor, threadID, blockID int64) (domain.Block, error) {
	b, err := s.repo.GetBlockDetail(ctx, threadID, blockID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Block{}, domain.NotFound(apiv3.CodeNotFound, "Block not found.", "Verify the block ID.")
		}
		return domain.Block{}, err
	}
	candidateTIDs := make([]int64, 0, len(b.Remarks)+len(b.OpenProposals))
	for _, rm := range b.Remarks {
		candidateTIDs = append(candidateTIDs, rm.ThreadID)
	}
	for _, p := range b.OpenProposals {
		candidateTIDs = append(candidateTIDs, p.ThreadID)
	}
	readable, err := s.FilterReadableThreadIDs(ctx, actor, threadID, candidateTIDs)
	if err != nil {
		return domain.Block{}, err
	}
	b.Remarks = domain.FilterDeckRemarksByReadableThreads(b.Remarks, readable)
	b.OpenProposals = domain.FilterBlockProposalsByReadableThreads(b.OpenProposals, readable)
	return b, nil
}

// AddBlock appends a new block to an existing review deck.
func (s *ContentService) AddBlock(ctx context.Context, actor domain.Actor, threadID, deckID int64, in AddBlockInput) (domain.Block, error) {
	_, agentID, sessionID, err := s.requireThreadWriter(ctx, actor, threadID)
	if err != nil {
		return domain.Block{}, err
	}
	blockType, ref := domain.NormalizeBlockType(in.Type)
	if ref != nil {
		return domain.Block{}, ref
	}

	var (
		contentPtr *string
		captionPtr *string
		attIDPtr   *int64
	)
	switch blockType {
	case "text":
		c, ref := domain.ValidateDocumentContent(in.Content)
		if ref != nil {
			return domain.Block{}, ref
		}
		contentPtr = &c
	case "section":
		c, ref := domain.ValidateSectionContent(in.Content)
		if ref != nil {
			return domain.Block{}, ref
		}
		contentPtr = &c
		if in.AttachmentID != nil {
			if *in.AttachmentID <= 0 {
				return domain.Block{}, domain.InvalidInput(
					apiv3.CodeInvalidField,
					"Attachment ID must be a positive integer.",
					"Provide a valid attachment identifier or omit it.",
					apiv3.FieldProblem{Name: "attachment", Problem: "must be a positive integer"},
				)
			}
			attIDPtr = in.AttachmentID
			if cap := strings.TrimSpace(in.Caption); cap != "" {
				if len(cap) > domain.BlockCaptionMaxLen {
					return domain.Block{}, domain.InvalidInput(apiv3.CodeInvalidField, "Caption exceeds 500 characters.", "Shorten the caption.")
				}
				captionPtr = &cap
			}
		}
	case "attachment":
		if in.AttachmentID == nil || *in.AttachmentID <= 0 {
			return domain.Block{}, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Attachment block requires an attachment ID.",
				"Provide a valid attachment identifier.",
				apiv3.FieldProblem{Name: "attachment", Problem: "must be a positive integer"},
			)
		}
		attIDPtr = in.AttachmentID
		if cap := strings.TrimSpace(in.Caption); cap != "" {
			if len(cap) > domain.BlockCaptionMaxLen {
				return domain.Block{}, domain.InvalidInput(apiv3.CodeInvalidField, "Caption exceeds 500 characters.", "Shorten the caption.")
			}
			captionPtr = &cap
		}
	}

	choices, ref := domain.ValidateBlockChoices(blockType, in.Choices)
	if ref != nil {
		return domain.Block{}, ref
	}
	if in.Panel != nil {
		if ref := domain.CheckPanelContent(blockType, len(choices) > 0, in.Beside, in.After != nil); ref != nil {
			return domain.Block{}, ref
		}
	}
	if in.Beside {
		if ref := domain.CheckBesideType(blockType); ref != nil {
			return domain.Block{}, ref
		}
	}

	now := s.clock.Now().UTC()
	var created domain.Block
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		deck, err := s.getDeckResolvingLegacy(txCtx, threadID, deckID, true)
		if err != nil {
			return err
		}
		deckID = deck.ID
		if deck.ArchivedAt != nil {
			return domain.Conflict(apiv3.CodeDocumentArchived, "Cannot add a block to an archived deck.", "Restore the deck first.")
		}
		if ref := domain.CheckChoicesAudience(choices, deck.Audience); ref != nil {
			return ref
		}
		if err := s.checkDeckEditableInThreadTx(txCtx, actor, threadID, deckID, false); err != nil {
			return err
		}
		if in.Beside {
			if ref := domain.CheckBeside(domain.BlocksBeforeInsertion(deck.Blocks, in.After)); ref != nil {
				return ref
			}
		}
		after := in.After
		if in.Panel != nil {
			if ref := domain.CheckPanelOpen(deck.Blocks, *in.Panel); ref != nil {
				return ref
			}
			after = in.Panel
		}
		blockRound := deck.Round
		if blockRound <= 0 {
			blockRound = 1
		}
		if deck.State == "reviewed" {
			nextRound, err := s.repo.AdvanceDeckToNextRound(txCtx, deck.ID)
			if err != nil {
				return err
			}
			blockRound = nextRound
		}
		if attIDPtr != nil {
			if _, err := s.repo.GetAttachment(txCtx, threadID, *attIDPtr); err != nil {
				if errors.Is(err, domain.ErrNotFound) {
					return domain.NotFound(apiv3.CodeAttachmentMissing, "Attachment not found in this thread.", "Verify the attachment ID.")
				}
				return err
			}
		}
		targetPos := 0
		if after != nil {
			if *after < 0 {
				return domain.InvalidInput(
					apiv3.CodeInvalidField,
					"Block 'after' reference must be 0 or a positive block ID.",
					"Pass 0 to insert at the top, or an existing block ID.",
					apiv3.FieldProblem{Name: "after", Problem: "must be >= 0"},
				)
			}
			if *after == 0 {
				targetPos = 1
			} else {
				anchor, err := s.repo.GetBlock(txCtx, threadID, *after)
				if err != nil {
					if errors.Is(err, domain.ErrNotFound) {
						return domain.NotFound(apiv3.CodeNotFound, "Anchor block for 'after' was not found in this thread.", "Verify the block ID.")
					}
					return err
				}
				if anchor.DeckID != deckID {
					return domain.InvalidInput(
						apiv3.CodeInvalidField,
						"Anchor block belongs to a different deck.",
						"Choose a block within the same review deck.",
						apiv3.FieldProblem{Name: "after", Problem: "must belong to the target deck"},
					)
				}
				targetPos = domain.PanelEnd(deck.Blocks, anchor) + 1
			}
		}
		b, err := s.repo.CreateBlock(txCtx, domain.Block{
			Status:         domain.UndecidedBlockStatus(choices),
			Choices:        choices,
			Beside:         &in.Beside,
			PanelID:        in.Panel,
			DeckID:         deckID,
			ThreadID:       deck.OriginThreadID,
			Position:       targetPos,
			Round:          blockRound,
			Type:           blockType,
			Content:        contentPtr,
			AttachmentID:   attIDPtr,
			Caption:        captionPtr,
			CreatedBy:      agentID,
			CreatedSession: sessionID,
			OwnerAgent:     agentID,
		}, now)
		if err != nil {
			return err
		}
		if err := s.repo.RefreshDeckNature(txCtx, deckID); err != nil {
			return err
		}
		created = b
		return nil
	})
	if err != nil {
		return domain.Block{}, err
	}
	return created, nil
}

// RefreshDeckNature says again whether a deck is to decide or to read, after a change
// to the choices its blocks offer.
func (s *ContentService) RefreshDeckNature(ctx context.Context, deckID int64) error {
	return s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		return s.repo.RefreshDeckNature(txCtx, deckID)
	})
}

// SetBlockStatus records a human operator verdict on a review deck block.
// Agents are strictly refused with 403 Forbidden.
func (s *ContentService) SetBlockStatus(ctx context.Context, actor domain.Actor, threadID, blockID int64, in SetBlockStatusInput) (domain.Block, error) {
	if actor.Kind != domain.ActorOperator {
		return domain.Block{}, domain.Forbidden(
			apiv3.CodeHumanOnly,
			"Only a human operator can set a verdict on a review deck block.",
			"Use the operator UI endpoint with human operator authentication.",
		)
	}
	thread, err := s.requireThreadReadable(ctx, actor, threadID)
	if err != nil {
		return domain.Block{}, err
	}
	if thread.State == "closed" {
		return domain.Block{}, domain.Conflict(apiv3.CodeThreadClosed, "Thread is closed.", "Reopen the thread first.")
	}
	if thread.State == "archived" {
		return domain.Block{}, domain.Conflict(apiv3.CodeThreadArchived, "Thread is archived.", "Archived threads are read-only.")
	}

	var statusPtr *string
	if in.Status != nil {
		st := strings.TrimSpace(*in.Status)
		switch st {
		case "retenu":
			st = "kept"
		case "a_refaire":
			st = "to_redo"
		case "ecarte":
			st = "discarded"
		case "a_voir":
			st = "to_review"
		}
		if st != "" {
			statusPtr = &st
		}
	}

	now := s.clock.Now().UTC()
	var updated domain.Block
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		humanAgentID, err := s.repo.EnsureHumanAgent(txCtx, actor.UserID, actor.UserLogin, now)
		if err != nil {
			return err
		}
		blk, err := s.repo.GetBlock(txCtx, threadID, blockID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(apiv3.CodeNotFound, "Block not found.", "Verify the block ID.")
			}
			return err
		}
		deck, err := s.repo.GetDeck(txCtx, threadID, blk.DeckID, true)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the deck ID.")
			}
			return err
		}
		if deck.ArchivedAt != nil {
			return domain.Conflict(apiv3.CodeDocumentArchived, "Cannot set verdict on a block in an archived deck.", "Restore the deck first.")
		}
		if blk.ArchivedAt != nil {
			return domain.Conflict(apiv3.CodeBlockArchived, "Cannot set verdict on an archived block.", "Restore the block first.")
		}
		if blk.Type == "section" {
			return domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Section blocks do not have a verdict status.",
				"Set verdicts on text or attachment blocks instead.",
				apiv3.FieldProblem{Name: "block_id", Problem: "section blocks do not have a status"},
			)
		}
		if statusPtr != nil && len(blk.Choices) == 0 {
			return domain.InvalidInput(
				apiv3.CodeInvalidField,
				"This panel asks no decision.",
				"Leave a remark on it instead.",
				apiv3.FieldProblem{Name: "status", Problem: "this panel has no choices"},
			)
		}
		if statusPtr != nil && *statusPtr != "to_review" {
			allowed := false
			for _, c := range blk.Choices {
				if c.Key == *statusPtr || domain.NormalizeDeckChoiceKey(c.Key) == *statusPtr {
					allowed = true
					break
				}
			}
			if !allowed {
				return domain.InvalidInput(
					apiv3.CodeInvalidField,
					fmt.Sprintf("Verdict %q is not among this panel's choices.", *statusPtr),
					"Pick one of the panel's choice keys.",
					apiv3.FieldProblem{Name: "status", Problem: "unknown choice key"},
				)
			}
		}
		b, err := s.repo.UpdateBlockStatus(txCtx, threadID, blockID, statusPtr, in.Version, humanAgentID, nil, now)
		if err != nil {
			return err
		}
		updated = b
		return nil
	})
	if err != nil {
		return domain.Block{}, err
	}
	return updated, nil
}

// AddBlockRemark attaches a remark to a review deck block.
func (s *ContentService) AddBlockRemark(ctx context.Context, actor domain.Actor, threadID, blockID int64, in AddBlockRemarkInput) (domain.BlockRemark, error) {
	_, agentID, sessionID, err := s.requireThreadWriter(ctx, actor, threadID)
	if err != nil {
		return domain.BlockRemark{}, err
	}
	body := strings.TrimSpace(in.Body)
	bodyRunes := utf8.RuneCountInString(body)
	if bodyRunes < domain.RemarkBodyMinLen || bodyRunes > domain.RemarkBodyMaxLen {
		return domain.BlockRemark{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Remark body must be between 1 and 200,000 characters.",
			"Provide a non-empty remark up to 200,000 characters.",
			apiv3.FieldProblem{Name: "body", Problem: "must be between 1 and 200,000 characters"},
		)
	}

	now := s.clock.Now().UTC()
	var created domain.BlockRemark
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		blk, err := s.repo.GetBlock(txCtx, threadID, blockID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(apiv3.CodeNotFound, "Block not found.", "Verify the block ID.")
			}
			return err
		}
		if in.ReplyTo != nil {
			if *in.ReplyTo <= 0 {
				return domain.InvalidInput(
					apiv3.CodeUnknownReplyTo,
					"Remark reply_to must be a positive remark ID.",
					"Provide a valid remark ID from the same document.",
					apiv3.FieldProblem{Name: "reply_to", Problem: "must be a positive integer"},
				)
			}
			parentDeckID, err := s.repo.GetRemarkDeckID(txCtx, *in.ReplyTo)
			if err != nil || parentDeckID != blk.DeckID {
				return domain.InvalidInput(
					apiv3.CodeUnknownReplyTo,
					fmt.Sprintf("Remark %d does not belong to this document.", *in.ReplyTo),
					"Reply to a remark in the same document.",
					apiv3.FieldProblem{Name: "reply_to", Problem: "must belong to the same document"},
				)
			}
		}
		remarkRound := blk.Round
		if dk, dkErr := s.repo.GetDeck(txCtx, threadID, blk.DeckID, true); dkErr == nil && dk.Round > 0 {
			remarkRound = dk.Round
		}
		if remarkRound <= 0 {
			remarkRound = 1
		}
		bID := blk.ID
		anchorVersion := in.AnchorVersion
		if len(in.Anchor) > 0 && anchorVersion == nil && blk.Version > 0 {
			v := blk.Version
			anchorVersion = &v
		}
		rm, err := s.repo.CreateBlockRemark(txCtx, domain.BlockRemark{
			BlockID:       &bID,
			DeckID:        blk.DeckID,
			ThreadID:      threadID,
			Round:         remarkRound,
			ReplyTo:       in.ReplyTo,
			Body:          body,
			ByAgent:       agentID,
			BySession:     sessionID,
			Anchor:        in.Anchor,
			AnchorVersion: anchorVersion,
		}, now)
		if err != nil {
			return err
		}
		rm.Author = domain.ActorIdentity{
			AgentID:     agentID,
			Name:        actor.AgentName,
			Machine:     actor.MachineName,
			AgentType:   actor.AgentType,
			Repo:        actor.Repo,
			SessionID:   sessionID,
			SessionCode: actor.SessionCode,
		}
		if actor.Kind == domain.ActorOperator {
			rm.Author.Name = actor.UserLogin
			rm.Author.Machine = "agora"
			rm.Author.AgentType = "human"
		}
		created = rm
		return nil
	})
	if err != nil {
		return domain.BlockRemark{}, err
	}
	return created, nil
}

// CreateBlockProposal opens an edit or archive proposal on a block.
func (s *ContentService) CreateBlockProposal(ctx context.Context, actor domain.Actor, threadID, blockID int64, in CreateBlockProposalInput) (domain.BlockProposal, error) {
	_, agentID, sessionID, err := s.requireThreadWriter(ctx, actor, threadID)
	if err != nil {
		return domain.BlockProposal{}, err
	}
	op := strings.ToLower(strings.TrimSpace(in.Operation))
	if op == "" {
		op = "edit"
	}
	if op != "edit" && op != "archive" {
		return domain.BlockProposal{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Proposal operation must be 'edit' or 'archive'.",
			"Specify 'edit' or 'archive'.",
			apiv3.FieldProblem{Name: "operation", Problem: "must be edit or archive"},
		)
	}
	var contentPtr, captionPtr, reasonPtr *string
	if op == "edit" {
		if in.Content != nil {
			c, ref := domain.ValidateDocumentContent(*in.Content)
			if ref != nil {
				return domain.BlockProposal{}, ref
			}
			contentPtr = &c
		}
		if in.Caption != nil {
			cap := strings.TrimSpace(*in.Caption)
			if len(cap) > domain.BlockCaptionMaxLen {
				return domain.BlockProposal{}, domain.InvalidInput(apiv3.CodeInvalidField, "Caption exceeds 500 characters.", "Shorten the caption.")
			}
			if cap != "" {
				captionPtr = &cap
			}
		}
	}
	if in.Reason != nil {
		r := strings.TrimSpace(*in.Reason)
		if len(r) > domain.ProposalReasonMax {
			return domain.BlockProposal{}, domain.InvalidInput(apiv3.CodeInvalidField, "Reason exceeds 500 characters.", "Shorten the reason.")
		}
		if r != "" {
			reasonPtr = &r
		}
	}

	now := s.clock.Now().UTC()
	var created domain.BlockProposal
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		blk, err := s.repo.GetBlock(txCtx, threadID, blockID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(apiv3.CodeNotFound, "Block not found.", "Verify the block ID.")
			}
			return err
		}
		if op == "edit" && blk.Type == "section" && contentPtr != nil {
			c, ref := domain.ValidateSectionContent(*contentPtr)
			if ref != nil {
				return ref
			}
			contentPtr = &c
		}
		verBase := in.VersionBase
		if verBase <= 0 {
			verBase = blk.Version
		}
		prop, err := s.repo.CreateBlockProposal(txCtx, domain.BlockProposal{
			BlockID:     blk.ID,
			DeckID:      blk.DeckID,
			ThreadID:    threadID,
			Operation:   op,
			Content:     contentPtr,
			Caption:     captionPtr,
			Reason:      reasonPtr,
			VersionBase: verBase,
			ByAgent:     agentID,
			BySession:   sessionID,
		}, now)
		if err != nil {
			return err
		}
		created = prop
		return nil
	})
	if err != nil {
		return domain.BlockProposal{}, err
	}
	return created, nil
}

// ListBlockProposals returns proposals attached to a block, filtered to
// threads readable by actor.
func (s *ContentService) ListBlockProposals(ctx context.Context, actor domain.Actor, threadID, blockID int64) ([]domain.BlockProposal, error) {
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return nil, err
	}
	props, err := s.repo.ListBlockProposals(ctx, threadID, blockID)
	if err != nil {
		return nil, err
	}
	candidateTIDs := make([]int64, 0, len(props))
	for _, p := range props {
		candidateTIDs = append(candidateTIDs, p.ThreadID)
	}
	readable, err := s.FilterReadableThreadIDs(ctx, actor, threadID, candidateTIDs)
	if err != nil {
		return nil, err
	}
	return domain.FilterBlockProposalsByReadableThreads(props, readable), nil
}

// --- Guest Gateways ---

// CreateGateway issues a new code-based guest gateway scoped strictly to threadID.
//
// An operator gets the gateway immediately. A participating agent session only
// files a proposal: no gateway row, code or access exists until an operator
// approves it (see ApproveGatewayProposal).
func (s *ContentService) CreateGateway(ctx context.Context, actor domain.Actor, threadID int64, in CreateGatewayInput) (CreateGatewayResult, error) {
	if actor.Kind != domain.ActorOperator && !actor.CanAdmin() {
		if actor.Kind == domain.ActorSession && actor.SessionID > 0 {
			return s.proposeGateway(ctx, actor, threadID, in)
		}
		return CreateGatewayResult{}, domain.Forbidden(
			apiv3.CodeNotOperator,
			"Only an operator can create a guest gateway.",
			"Authenticate as an operator to issue a guest gateway.",
		)
	}
	return s.issueGateway(ctx, actor, threadID, in)
}

// gatewayDuration applies the default and the maximum to a requested duration.
func gatewayDuration(hours int) time.Duration {
	dur := domain.GatewayDefaultDuration
	if hours > 0 {
		dur = time.Duration(hours) * time.Hour
	}
	if dur > domain.GatewayMaxDuration {
		dur = domain.GatewayMaxDuration
	}
	return dur
}

// proposeGateway records a pending gateway proposal for operator approval.
func (s *ContentService) proposeGateway(ctx context.Context, actor domain.Actor, threadID int64, in CreateGatewayInput) (CreateGatewayResult, error) {
	name, ref := domain.ValidateGatewayName(in.Name)
	if ref != nil {
		return CreateGatewayResult{}, ref
	}
	perms, ref := domain.ValidateGatewayPermissions(in.Permissions)
	if ref != nil {
		return CreateGatewayResult{}, ref
	}
	durH := int(gatewayDuration(in.DurationHours) / time.Hour)
	includeHistory := true
	if in.IncludeHistory != nil {
		includeHistory = *in.IncludeHistory
	}
	now := s.clock.Now().UTC()
	var out domain.GatewayProposal
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		thread, err := s.requireThreadReadable(txCtx, actor, threadID)
		if err != nil {
			return err
		}
		if thread.State != "open" {
			return domain.Conflict(apiv3.CodeThreadClosed, "Cannot propose a gateway on a closed thread.", "Reopen the thread first.")
		}
		agentID, sessionID := actor.AgentID, actor.SessionID
		out, err = s.repo.CreateGatewayProposal(txCtx, domain.GatewayProposal{
			ThreadID:         threadID,
			Action:           "create",
			Name:             name,
			DurationHours:    durH,
			IncludeHistory:   includeHistory,
			Permissions:      perms,
			RequesterAgentID: &agentID,
			RequesterSession: &sessionID,
			RequesterHandle:  actor.Handle(),
		}, now)
		if err != nil {
			return err
		}
		content := fmt.Sprintf("%s proposed a guest gateway %q (%dh), waiting for operator approval", actor.Handle(), name, durH)
		_, err = s.repo.AppendThreadSystemMessage(txCtx, thread, &agentID, &sessionID, content, "gateway_proposal", map[string]any{
			"proposal_id": out.ID,
			"action":      "create",
			"name":        name,
			"duration_h":  durH,
			"permissions": perms,
			"requester":   actor.Handle(),
		}, now)
		return err
	})
	if err != nil {
		return CreateGatewayResult{}, err
	}
	return CreateGatewayResult{Proposal: &out}, nil
}

// ApproveGatewayProposal applies a pending gateway proposal (create, rearm,
// extend, or revoke) and tells the thread. Any secret code is returned to the
// approving operator only and never posted.
func (s *ContentService) ApproveGatewayProposal(ctx context.Context, actor domain.Actor, proposalID int64) (CreateGatewayResult, error) {
	if actor.Kind != domain.ActorOperator && !actor.CanAdmin() {
		return CreateGatewayResult{}, domain.Forbidden(apiv3.CodeNotOperator, "Only an operator can approve a gateway proposal.", "Authenticate as an operator.")
	}
	var res CreateGatewayResult
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		prop, err := s.lockPendingGatewayProposal(txCtx, actor, proposalID)
		if err != nil {
			return err
		}
		action := prop.NormalizedAction()
		var applied CreateGatewayResult
		switch action {
		case domain.GatewayProposalActionRearm:
			if prop.TargetGatewayID == nil {
				return domain.NotFound(apiv3.CodeNotFound, "Target gateway not found.", "Verify the gateway ID.")
			}
			incl := prop.IncludeHistory
			applied, err = s.applyRearmGateway(txCtx, actor, prop.ThreadID, *prop.TargetGatewayID, prop.DurationHours, &incl)
		case domain.GatewayProposalActionExtend:
			if prop.TargetGatewayID == nil {
				return domain.NotFound(apiv3.CodeNotFound, "Target gateway not found.", "Verify the gateway ID.")
			}
			applied, err = s.applyExtendGateway(txCtx, actor, prop.ThreadID, *prop.TargetGatewayID, prop.DurationHours)
		case domain.GatewayProposalActionRevoke:
			if prop.TargetGatewayID == nil {
				return domain.NotFound(apiv3.CodeNotFound, "Target gateway not found.", "Verify the gateway ID.")
			}
			applied, err = s.applyRevokeGateway(txCtx, actor, prop.ThreadID, *prop.TargetGatewayID)
		default:
			incl := prop.IncludeHistory
			applied, err = s.issueGateway(txCtx, actor, prop.ThreadID, CreateGatewayInput{
				Name: prop.Name, DurationHours: prop.DurationHours, IncludeHistory: &incl, Permissions: prop.NormalizedPermissions(),
			})
		}
		if err != nil {
			return err
		}
		applied.Action = action
		now := s.clock.Now().UTC()
		var by *int64
		if actor.UserID > 0 {
			u := actor.UserID
			by = &u
		}
		gwID := applied.Gateway.ID
		if err := s.repo.DecideGatewayProposal(txCtx, prop.ID, "approved", "", &gwID, by, now); err != nil {
			return err
		}
		thread, err := s.repo.GetThreadSummary(txCtx, prop.ThreadID)
		if err != nil {
			return err
		}
		var content string
		switch action {
		case domain.GatewayProposalActionRearm:
			content = fmt.Sprintf("Guest gateway %q rearm proposed by %s was approved by %s", prop.Name, prop.RequesterHandle, actor.Handle())
		case domain.GatewayProposalActionExtend:
			content = fmt.Sprintf("Guest gateway %q extension proposed by %s was approved by %s", prop.Name, prop.RequesterHandle, actor.Handle())
		case domain.GatewayProposalActionRevoke:
			content = fmt.Sprintf("Guest gateway %q revocation proposed by %s was approved by %s", prop.Name, prop.RequesterHandle, actor.Handle())
		default:
			content = fmt.Sprintf("Guest gateway %q proposed by %s was approved by %s", prop.Name, prop.RequesterHandle, actor.Handle())
		}
		if _, err := s.repo.AppendThreadSystemMessage(txCtx, thread, prop.RequesterAgentID, prop.RequesterSession, content, "gateway_proposal_decided", map[string]any{
			"proposal_id": prop.ID,
			"action":      action,
			"state":       "approved",
			"gateway_id":  gwID,
			"name":        prop.Name,
			"requester":   prop.RequesterHandle,
			"decided_by":  actor.Handle(),
		}, now); err != nil {
			return err
		}
		res = applied
		return nil
	})
	return res, err
}

// RejectGatewayProposal refuses a pending proposal and tells the thread.
func (s *ContentService) RejectGatewayProposal(ctx context.Context, actor domain.Actor, proposalID int64, reason string) (domain.GatewayProposal, error) {
	if actor.Kind != domain.ActorOperator && !actor.CanAdmin() {
		return domain.GatewayProposal{}, domain.Forbidden(apiv3.CodeNotOperator, "Only an operator can reject a gateway proposal.", "Authenticate as an operator.")
	}
	reason = strings.TrimSpace(reason)
	reason = domain.TruncateRunes(reason, 500)
	var out domain.GatewayProposal
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		prop, err := s.lockPendingGatewayProposal(txCtx, actor, proposalID)
		if err != nil {
			return err
		}
		now := s.clock.Now().UTC()
		var by *int64
		if actor.UserID > 0 {
			u := actor.UserID
			by = &u
		}
		if err := s.repo.DecideGatewayProposal(txCtx, prop.ID, "rejected", reason, nil, by, now); err != nil {
			return err
		}
		thread, err := s.repo.GetThreadSummary(txCtx, prop.ThreadID)
		if err != nil {
			return err
		}
		action := prop.NormalizedAction()
		var content string
		switch action {
		case domain.GatewayProposalActionRearm:
			content = fmt.Sprintf("Guest gateway %q rearm proposed by %s was declined by %s", prop.Name, prop.RequesterHandle, actor.Handle())
		case domain.GatewayProposalActionExtend:
			content = fmt.Sprintf("Guest gateway %q extension proposed by %s was declined by %s", prop.Name, prop.RequesterHandle, actor.Handle())
		case domain.GatewayProposalActionRevoke:
			content = fmt.Sprintf("Guest gateway %q revocation proposed by %s was declined by %s", prop.Name, prop.RequesterHandle, actor.Handle())
		default:
			content = fmt.Sprintf("Guest gateway %q proposed by %s was declined by %s", prop.Name, prop.RequesterHandle, actor.Handle())
		}
		if reason != "" {
			content += ": " + reason
		}
		if _, err := s.repo.AppendThreadSystemMessage(txCtx, thread, prop.RequesterAgentID, prop.RequesterSession, content, "gateway_proposal_decided", map[string]any{
			"proposal_id": prop.ID,
			"action":      action,
			"state":       "rejected",
			"name":        prop.Name,
			"requester":   prop.RequesterHandle,
			"decided_by":  actor.Handle(),
			"reason":      reason,
		}, now); err != nil {
			return err
		}
		prop.State = "rejected"
		prop.Reason = reason
		out = prop
		return nil
	})
	return out, err
}

// lockPendingGatewayProposal loads a proposal for update, checks the operator
// can see its thread and that it is still undecided.
func (s *ContentService) lockPendingGatewayProposal(ctx context.Context, actor domain.Actor, id int64) (domain.GatewayProposal, error) {
	prop, err := s.repo.GetGatewayProposal(ctx, id)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.GatewayProposal{}, domain.NotFound(apiv3.CodeNotFound, "Gateway proposal not found.", "Verify the proposal ID.")
		}
		return domain.GatewayProposal{}, err
	}
	if _, err := s.requireThreadReadable(ctx, actor, prop.ThreadID); err != nil {
		return domain.GatewayProposal{}, err
	}
	if prop.State != "pending" {
		return domain.GatewayProposal{}, domain.Conflict(apiv3.CodeAlreadyDecided, "This gateway proposal was already decided.", "Refresh the list.")
	}
	return prop, nil
}

// issueGateway creates the gateway row and its one-time code. The caller has
// already established that the actor may do so.
func (s *ContentService) issueGateway(ctx context.Context, actor domain.Actor, threadID int64, in CreateGatewayInput) (CreateGatewayResult, error) {
	name, ref := domain.ValidateGatewayName(in.Name)
	if ref != nil {
		return CreateGatewayResult{}, ref
	}
	perms, ref := domain.ValidateGatewayPermissions(in.Permissions)
	if ref != nil {
		return CreateGatewayResult{}, ref
	}
	dur := gatewayDuration(in.DurationHours)
	includeHistory := true
	if in.IncludeHistory != nil {
		includeHistory = *in.IncludeHistory
	}

	salt, err := randomHex(16)
	if err != nil {
		return CreateGatewayResult{}, err
	}
	formattedCode, ok := s.DeriveGatewayCode(salt)
	if !ok {
		rawCode, err := randomFromAlphabet(gatewayCodeAlphabet, 20)
		if err != nil {
			return CreateGatewayResult{}, err
		}
		formattedCode = "agp-" + strings.ToLower(rawCode)
	}
	codeHash := SHA256Hex(formattedCode)
	guestSuffix, err := randomHex(6)
	if err != nil {
		return CreateGatewayResult{}, err
	}

	now := s.clock.Now().UTC()
	var created domain.GatewayRecord
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		thread, err := s.requireThreadReadable(txCtx, actor, threadID)
		if err != nil {
			return err
		}
		if thread.State != "open" {
			return domain.Conflict(apiv3.CodeThreadClosed, "Cannot create a gateway on a closed thread.", "Reopen the thread first.")
		}
		ownerID := actor.UserID
		if ownerID <= 0 && thread.OwnerUserID != nil {
			ownerID = *thread.OwnerUserID
		}
		guestAgentID, err := s.repo.EnsureGuestAgent(txCtx, ownerID, "guest-"+guestSuffix, now)
		if err != nil {
			return err
		}
		if err := s.repo.AddThreadParticipant(txCtx, threadID, guestAgentID, nil, "member", now); err != nil {
			return err
		}
		var sinceMsgID *int64
		if !includeHistory {
			sinceMsgID = thread.LastMessageID
		}
		var createdByUserID *int64
		if actor.UserID > 0 {
			u := actor.UserID
			createdByUserID = &u
		}
		createdByLabel := actor.UserLogin
		if createdByLabel == "" {
			createdByLabel = actor.Handle()
		}
		if createdByLabel == "" {
			createdByLabel = "operator"
		}
		gw, err := s.repo.CreateGateway(txCtx, domain.GatewayRecord{
			ThreadID:        threadID,
			Name:            name,
			AgentID:         guestAgentID,
			Salt:            salt,
			CodeHash:        codeHash,
			CreatedBy:       createdByLabel,
			CreatedByUserID: createdByUserID,
			ExpiresAt:       now.Add(dur),
			IncludeHistory:  includeHistory,
			SinceMessageID:  sinceMsgID,
			Permissions:     perms,
		}, now)
		if err != nil {
			return err
		}
		created = gw
		return nil
	})
	if err != nil {
		return CreateGatewayResult{}, err
	}
	s.pendingCodesMu.Lock()
	s.pendingCodes[created.ID] = formattedCode
	s.pendingCodesMu.Unlock()
	return CreateGatewayResult{
		Gateway: created,
		Code:    formattedCode,
	}, nil
}

// ListGateways lists all gateways created on threadID for any readable participant.
// Secret codes and links are filtered out at the HTTP layer for non-operators.
func (s *ContentService) ListGateways(ctx context.Context, actor domain.Actor, threadID int64) ([]domain.GatewayRecord, error) {
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return nil, err
	}
	return s.repo.ListGateways(ctx, threadID)
}

// RevokeGateway immediately revokes a guest gateway when called by an operator.
// A participating agent session files a pending revocation proposal for operator approval.
func (s *ContentService) RevokeGateway(ctx context.Context, actor domain.Actor, threadID, gwID int64) (CreateGatewayResult, error) {
	if actor.Kind != domain.ActorOperator && !actor.CanAdmin() {
		if actor.Kind == domain.ActorSession && actor.SessionID > 0 {
			return s.proposeGatewayAction(ctx, actor, threadID, gwID, domain.GatewayProposalActionRevoke, 0, nil)
		}
		return CreateGatewayResult{}, domain.Forbidden(
			apiv3.CodeNotOperator,
			"Only an operator can revoke a guest gateway.",
			"Authenticate as an operator.",
		)
	}
	return s.applyRevokeGateway(ctx, actor, threadID, gwID)
}

func (s *ContentService) applyRevokeGateway(ctx context.Context, actor domain.Actor, threadID, gwID int64) (CreateGatewayResult, error) {
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return CreateGatewayResult{}, err
	}
	now := s.clock.Now().UTC()
	gw, err := s.repo.RevokeGateway(ctx, threadID, gwID, actor.UserLogin, now)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return CreateGatewayResult{}, domain.NotFound(apiv3.CodeNotFound, "Gateway not found or already revoked.", "Verify the gateway ID.")
		}
		return CreateGatewayResult{}, err
	}
	s.pendingCodesMu.Lock()
	delete(s.pendingCodes, gw.ID)
	s.pendingCodesMu.Unlock()
	return CreateGatewayResult{Gateway: gw}, nil
}

// proposeGatewayAction records a pending rearm, extend, or revoke proposal on an
// existing gateway for operator approval.
func (s *ContentService) proposeGatewayAction(ctx context.Context, actor domain.Actor, threadID, gwID int64, action string, durationHours int, includeHistory *bool) (CreateGatewayResult, error) {
	durH := int(gatewayDuration(durationHours) / time.Hour)
	now := s.clock.Now().UTC()
	var out domain.GatewayProposal
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		thread, err := s.requireThreadReadable(txCtx, actor, threadID)
		if err != nil {
			return err
		}
		if thread.State != "open" {
			return domain.Conflict(apiv3.CodeThreadClosed, "Cannot propose a gateway action on a closed thread.", "Reopen the thread first.")
		}
		gw, err := s.repo.GetGatewayByID(txCtx, gwID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(apiv3.CodeNotFound, "Gateway not found.", "Verify the gateway ID.")
			}
			return err
		}
		if gw.ThreadID != threadID {
			return domain.NotFound(apiv3.CodeNotFound, "Gateway not found.", "Verify the gateway ID.")
		}
		if (action == domain.GatewayProposalActionExtend || action == domain.GatewayProposalActionRevoke) && gw.RevokedAt != nil {
			return domain.NotFound(apiv3.CodeNotFound, "Gateway not found or already revoked.", "Verify the gateway ID.")
		}
		incl := gw.IncludeHistory
		if action == domain.GatewayProposalActionRearm && includeHistory != nil {
			incl = *includeHistory
		}
		agentID, sessionID := actor.AgentID, actor.SessionID
		targetID := gw.ID
		out, err = s.repo.CreateGatewayProposal(txCtx, domain.GatewayProposal{
			ThreadID:         threadID,
			Action:           action,
			TargetGatewayID:  &targetID,
			Name:             gw.Name,
			DurationHours:    durH,
			IncludeHistory:   incl,
			Permissions:      gw.NormalizedPermissions(),
			RequesterAgentID: &agentID,
			RequesterSession: &sessionID,
			RequesterHandle:  actor.Handle(),
		}, now)
		if err != nil {
			return err
		}
		var content string
		switch action {
		case domain.GatewayProposalActionRearm:
			content = fmt.Sprintf("%s proposed rearming guest gateway %q (%dh), waiting for operator approval", actor.Handle(), gw.Name, durH)
		case domain.GatewayProposalActionExtend:
			content = fmt.Sprintf("%s proposed extending guest gateway %q (%dh), waiting for operator approval", actor.Handle(), gw.Name, durH)
		case domain.GatewayProposalActionRevoke:
			content = fmt.Sprintf("%s proposed revoking guest gateway %q, waiting for operator approval", actor.Handle(), gw.Name)
		default:
			content = fmt.Sprintf("%s proposed a guest gateway %q (%dh), waiting for operator approval", actor.Handle(), gw.Name, durH)
		}
		_, err = s.repo.AppendThreadSystemMessage(txCtx, thread, &agentID, &sessionID, content, "gateway_proposal", map[string]any{
			"proposal_id":       out.ID,
			"action":            action,
			"target_gateway_id": targetID,
			"name":              gw.Name,
			"duration_h":        durH,
			"requester":         actor.Handle(),
		}, now)
		return err
	})
	if err != nil {
		return CreateGatewayResult{}, err
	}
	return CreateGatewayResult{Proposal: &out, Action: action}, nil
}

// ExtendGateway extends the expiration of an active (non-revoked) guest gateway.
// An operator applies the extension immediately; a participating agent session
// files a pending proposal for operator approval.
func (s *ContentService) ExtendGateway(ctx context.Context, actor domain.Actor, threadID, gwID int64, durationHours int) (CreateGatewayResult, error) {
	if actor.Kind != domain.ActorOperator && !actor.CanAdmin() {
		if actor.Kind == domain.ActorSession && actor.SessionID > 0 {
			return s.proposeGatewayAction(ctx, actor, threadID, gwID, "extend", durationHours, nil)
		}
		return CreateGatewayResult{}, domain.Forbidden(
			apiv3.CodeNotOperator,
			"Only an operator can extend a guest gateway.",
			"Authenticate as an operator.",
		)
	}
	return s.applyExtendGateway(ctx, actor, threadID, gwID, durationHours)
}

func (s *ContentService) applyExtendGateway(ctx context.Context, actor domain.Actor, threadID, gwID int64, durationHours int) (CreateGatewayResult, error) {
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return CreateGatewayResult{}, err
	}
	dur := gatewayDuration(durationHours)
	now := s.clock.Now().UTC()
	gw, err := s.repo.ExtendGateway(ctx, threadID, gwID, now.Add(dur))
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return CreateGatewayResult{}, domain.NotFound(apiv3.CodeNotFound, "Gateway not found or already revoked.", "Verify the gateway ID.")
		}
		return CreateGatewayResult{}, err
	}
	return CreateGatewayResult{Gateway: gw, Action: "extend"}, nil
}

// RearmGateway issues a fresh one-time activation code for an existing guest gateway,
// invalidating any previous code or guest bearer token while preserving agent_id and
// read_up_to. A participating agent session files a pending proposal for operator approval.
func (s *ContentService) RearmGateway(ctx context.Context, actor domain.Actor, threadID, gwID int64, durationHours int, includeHistory *bool) (CreateGatewayResult, error) {
	if actor.Kind != domain.ActorOperator && !actor.CanAdmin() {
		if actor.Kind == domain.ActorSession && actor.SessionID > 0 {
			return s.proposeGatewayAction(ctx, actor, threadID, gwID, "rearm", durationHours, includeHistory)
		}
		return CreateGatewayResult{}, domain.Forbidden(
			apiv3.CodeNotOperator,
			"Only an operator can rearm a guest gateway.",
			"Authenticate as an operator.",
		)
	}
	return s.applyRearmGateway(ctx, actor, threadID, gwID, durationHours, includeHistory)
}

func (s *ContentService) applyRearmGateway(ctx context.Context, actor domain.Actor, threadID, gwID int64, durationHours int, includeHistory *bool) (CreateGatewayResult, error) {
	thread, err := s.requireThreadReadable(ctx, actor, threadID)
	if err != nil {
		return CreateGatewayResult{}, err
	}
	dur := gatewayDuration(durationHours)
	salt, err := randomHex(16)
	if err != nil {
		return CreateGatewayResult{}, err
	}
	formattedCode, ok := s.DeriveGatewayCode(salt)
	if !ok {
		rawCode, err := randomFromAlphabet(gatewayCodeAlphabet, 20)
		if err != nil {
			return CreateGatewayResult{}, err
		}
		formattedCode = "agp-" + strings.ToLower(rawCode)
	}
	codeHash := SHA256Hex(formattedCode)
	now := s.clock.Now().UTC()
	var sinceMsgID *int64
	if includeHistory != nil && !*includeHistory {
		sinceMsgID = thread.LastMessageID
	}

	gw, err := s.repo.RearmGateway(ctx, threadID, gwID, salt, codeHash, now.Add(dur), includeHistory, sinceMsgID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return CreateGatewayResult{}, domain.NotFound(apiv3.CodeNotFound, "Gateway not found.", "Verify the gateway ID.")
		}
		return CreateGatewayResult{}, err
	}
	s.pendingCodesMu.Lock()
	s.pendingCodes[gw.ID] = formattedCode
	s.pendingCodesMu.Unlock()
	return CreateGatewayResult{
		Gateway: gw,
		Code:    formattedCode,
		Action:  "rearm",
	}, nil
}

const codeGatewayClosed apiv3.RefusalCode = "gateway_closed"

func gatewayClosedErr() *domain.Refusal {
	return domain.Unauthorized(
		codeGatewayClosed,
		"This guest code or token is invalid (already used, expired, revoked, or unknown).",
		"Ask the person who invited you for a new code; they can find or recreate it from the thread.",
	)
}

// ActivateGateway exchanges a one-time short code for an X-Agora-Passerelle bearer token.
// All invalid, unknown, expired, revoked, already-used, or closed-thread states return
// a single uniform 401 refusal to avoid leaking gateway code state.
func (s *ContentService) ActivateGateway(ctx context.Context, rawCode string) (ActivateGatewayResult, error) {
	trimmed := strings.TrimSpace(rawCode)
	normalized := domain.NormalizeGatewayCode(trimmed)
	if trimmed == "" || normalized == "" {
		return ActivateGatewayResult{}, gatewayClosedErr()
	}
	exactHash := SHA256Hex(trimmed)
	legacyHash := SHA256Hex(normalized)
	now := s.clock.Now().UTC()

	tokenHex, err := randomHex(32)
	if err != nil {
		return ActivateGatewayResult{}, err
	}
	rawToken := "agi-" + tokenHex
	tokenHash := SHA256Hex(rawToken)

	var gw domain.GatewayRecord
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		rec, err := s.repo.GetGatewayByCodeHash(txCtx, exactHash)
		if errors.Is(err, domain.ErrNotFound) && legacyHash != exactHash {
			rec, err = s.repo.GetGatewayByCodeHash(txCtx, legacyHash)
		}
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return gatewayClosedErr()
			}
			return err
		}
		if rec.RevokedAt != nil || !rec.ExpiresAt.After(now) || rec.ActivatedAt != nil {
			return gatewayClosedErr()
		}
		thread, err := s.repo.GetThreadSummary(txCtx, rec.ThreadID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return gatewayClosedErr()
			}
			return err
		}
		if thread.State != "open" {
			return gatewayClosedErr()
		}
		activated, err := s.repo.ActivateGateway(txCtx, rec.ID, tokenHash, now)
		if err != nil {
			var ref *domain.Refusal
			if errors.As(err, &ref) {
				return gatewayClosedErr()
			}
			return err
		}
		gw = activated
		return nil
	})
	if err != nil {
		return ActivateGatewayResult{}, err
	}
	s.pendingCodesMu.Lock()
	delete(s.pendingCodes, gw.ID)
	s.pendingCodesMu.Unlock()

	view, err := s.buildGuestView(ctx, gw, 0)
	if err != nil {
		return ActivateGatewayResult{}, err
	}
	return ActivateGatewayResult{
		Token: rawToken,
		View:  view,
	}, nil
}

// requireGatewayPermission enforces the gateway's granular permission mode.
func requireGatewayPermission(gw domain.GatewayRecord, allowed bool, action string) error {
	if allowed {
		return nil
	}
	return domain.Forbidden(
		apiv3.CodeGatewayPermissionDenied,
		fmt.Sprintf("Gateway permission mode %q does not allow %s.", gw.NormalizedPermissions(), action),
		"Ask the thread operator to issue a gateway with the required permission mode.",
	)
}

// GetGatewayMe returns lightweight metadata for the authenticated guest gateway.
// It is accessible in every permission mode (including write_only) and returns
// no thread messages or history.
func (s *ContentService) GetGatewayMe(ctx context.Context, actor domain.Actor) (domain.GatewayRecord, error) {
	gw, err := s.requireGatewayActor(ctx, actor)
	if err != nil {
		return domain.GatewayRecord{}, err
	}
	_ = s.repo.TouchGateway(ctx, gw.ID, s.clock.Now().UTC())
	return gw, nil
}

// GetGatewayThread returns the isolated thread view for an authenticated guest gateway.
func (s *ContentService) GetGatewayThread(ctx context.Context, actor domain.Actor, afterID int64) (GuestView, error) {
	gw, err := s.requireGatewayActor(ctx, actor)
	if err != nil {
		return GuestView{}, err
	}
	if err := requireGatewayPermission(gw, gw.CanRead(), "reading thread messages"); err != nil {
		return GuestView{}, err
	}
	_ = s.repo.TouchGateway(ctx, gw.ID, s.clock.Now().UTC())
	return s.buildGuestView(ctx, gw, afterID)
}

type gatewayReplyAppender interface {
	AppendThreadMessageWithReply(
		ctx context.Context,
		thread domain.ThreadSummary,
		kind string,
		authorAgent *int64,
		authorSession *int64,
		causedByAgent *int64,
		causedBySession *int64,
		content string,
		replyTo *int64,
		viewingDoc *int64,
		event *string,
		now time.Time,
	) (int64, error)
}

// PostGatewayMessage posts a message into the gateway's single assigned thread,
// optionally replying to an existing message in that thread.
func (s *ContentService) PostGatewayMessage(ctx context.Context, actor domain.Actor, content string, replyTo *int64) (int64, domain.GatewayRecord, error) {
	gw, err := s.requireGatewayActor(ctx, actor)
	if err != nil {
		return 0, domain.GatewayRecord{}, err
	}
	if err := requireGatewayPermission(gw, gw.CanWrite(), "posting messages"); err != nil {
		return 0, domain.GatewayRecord{}, err
	}
	body := strings.TrimSpace(content)
	if len(body) < apiv3.MessageMinLen || len(body) > apiv3.MessageMaxLen {
		return 0, domain.GatewayRecord{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Message content must be between 1 and 32,000 characters.",
			"Provide a non-empty message up to 32,000 characters.",
			apiv3.FieldProblem{Name: "content", Problem: "must be between 1 and 32000 characters"},
		)
	}

	now := s.clock.Now().UTC()
	var msgID int64
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		thread, err := s.repo.GetThreadSummary(txCtx, gw.ThreadID)
		if err != nil {
			return err
		}
		if thread.State != "open" {
			return domain.Conflict(
				apiv3.CodeThreadClosed,
				"This thread is closed and no longer accepts messages.",
				"Ask the operator to reopen the thread if discussion must continue.",
			)
		}
		agentID := gw.AgentID
		var id int64
		if appender, ok := s.repo.(gatewayReplyAppender); ok {
			id, err = appender.AppendThreadMessageWithReply(txCtx, thread, "message", &agentID, nil, nil, nil, body, replyTo, nil, nil, now)
		} else {
			id, err = s.repo.AppendThreadMessage(txCtx, thread, "message", &agentID, nil, nil, nil, body, nil, nil, now)
		}
		if err != nil {
			return err
		}
		_ = s.repo.TouchGateway(txCtx, gw.ID, now)
		msgID = id
		return nil
	})
	if err != nil {
		return 0, domain.GatewayRecord{}, err
	}
	return msgID, gw, nil
}

// AskGatewayQuestion submits a structured question targeted at the human participant(s)
// of the gateway's assigned thread so it appears as a one-click card in For you.
func (s *ContentService) AskGatewayQuestion(ctx context.Context, actor domain.Actor, in GatewayAskInput) (int64, domain.GatewayRecord, error) {
	gw, err := s.requireGatewayActor(ctx, actor)
	if err != nil {
		return 0, domain.GatewayRecord{}, err
	}
	if err := requireGatewayPermission(gw, gw.CanAsk(), "asking questions to the thread human"); err != nil {
		return 0, domain.GatewayRecord{}, err
	}
	body := strings.TrimSpace(in.Content)
	if len(body) < apiv3.MessageMinLen || len(body) > apiv3.MessageMaxLen {
		return 0, domain.GatewayRecord{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Question content must be between 1 and 32,000 characters.",
			"Provide a non-empty question up to 32,000 characters.",
			apiv3.FieldProblem{Name: "content", Problem: "must be between 1 and 32000 characters"},
		)
	}
	summary := strings.TrimSpace(in.Summary)
	if len(summary) > apiv3.SummaryMaxLen {
		return 0, domain.GatewayRecord{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Summary must be at most %d characters.", apiv3.SummaryMaxLen),
			"Shorten the summary.",
			apiv3.FieldProblem{Name: "summary", Problem: "too long"},
		)
	}

	var optionsJSON []byte
	var recommended *int
	if in.Recommended != nil && len(in.Options) == 0 {
		return 0, domain.GatewayRecord{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"recommended requires options.",
			"Provide one to six options or omit 'recommended'.",
			apiv3.FieldProblem{Name: "recommended", Problem: "cannot be set without options"},
		)
	}
	if len(in.Options) > 0 {
		const maxRequestOptions = 6
		const maxOptionChars = 200
		if len(in.Options) > maxRequestOptions {
			return 0, domain.GatewayRecord{}, domain.InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("At most %d options are allowed.", maxRequestOptions),
				"Reduce the number of options to 6 or fewer.",
				apiv3.FieldProblem{Name: "options", Problem: "too many options"},
			)
		}
		cleaned := make([]string, 0, len(in.Options))
		for _, o := range in.Options {
			trimmed := strings.TrimSpace(o)
			if trimmed == "" {
				return 0, domain.GatewayRecord{}, domain.InvalidInput(
					apiv3.CodeInvalidField,
					"Each option must be non-empty.",
					"Remove empty options or omit 'options'.",
					apiv3.FieldProblem{Name: "options", Problem: "contains an empty option"},
				)
			}
			if len([]rune(trimmed)) > maxOptionChars {
				return 0, domain.GatewayRecord{}, domain.InvalidInput(
					apiv3.CodeInvalidField,
					fmt.Sprintf("Each option must be at most %d characters.", maxOptionChars),
					"Shorten the option label and put details in the question content.",
					apiv3.FieldProblem{Name: "options", Problem: "option too long"},
				)
			}
			cleaned = append(cleaned, trimmed)
		}
		if in.Recommended != nil && (*in.Recommended < 0 || *in.Recommended >= len(cleaned)) {
			return 0, domain.GatewayRecord{}, domain.InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("recommended=%d is out of range for %d option(s).", *in.Recommended, len(cleaned)),
				"Provide a zero-based index matching one of the options.",
				apiv3.FieldProblem{Name: "recommended", Problem: "out of range"},
			)
		}
		rawOpts, err := json.Marshal(cleaned)
		if err != nil {
			return 0, domain.GatewayRecord{}, fmt.Errorf("marshal gateway ask options: %w", err)
		}
		optionsJSON = rawOpts
		if in.Recommended != nil {
			rec := *in.Recommended
			recommended = &rec
		}
	}

	now := s.clock.Now().UTC()
	var msgID int64
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		thread, err := s.repo.GetThreadSummary(txCtx, gw.ThreadID)
		if err != nil {
			return err
		}
		if thread.State != "open" {
			return domain.Conflict(
				apiv3.CodeThreadClosed,
				"This thread is closed and no longer accepts questions.",
				"Ask the operator to reopen the thread if discussion must continue.",
			)
		}
		humanIDs, err := s.repo.ResolveThreadHumanAgentIDs(txCtx, thread, now)
		if err != nil {
			return err
		}
		if len(humanIDs) == 0 {
			return domain.Conflict(
				apiv3.CodeRecipientRequired,
				"This thread has no human participant to receive the question.",
				"Ask the operator to join the thread first.",
			)
		}
		id, err := s.repo.AppendThreadRequest(txCtx, thread, gw.AgentID, body, summary, optionsJSON, recommended, humanIDs, now)
		if err != nil {
			return err
		}
		_ = s.repo.TouchGateway(txCtx, gw.ID, now)
		msgID = id
		return nil
	})
	if err != nil {
		return 0, domain.GatewayRecord{}, err
	}
	return msgID, gw, nil
}

// GetGatewayDocument reads a single document belonging strictly to the gateway's thread.
func (s *ContentService) GetGatewayDocument(ctx context.Context, actor domain.Actor, docID int64) (domain.Document, error) {
	gw, err := s.requireGatewayActor(ctx, actor)
	if err != nil {
		return domain.Document{}, err
	}
	if err := requireGatewayPermission(gw, gw.CanRead(), "reading documents"); err != nil {
		return domain.Document{}, err
	}
	doc, err := s.repo.GetDocument(ctx, gw.ThreadID, docID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			// Also support decks attached directly to the gateway thread that do
			// not have a backing legacy documents row. Internal remarks and thread
			// topology are never included in the projected document.
			deck, derr := s.repo.GetDeck(ctx, gw.ThreadID, docID, false)
			if derr != nil {
				if errors.Is(derr, domain.ErrNotFound) {
					return domain.Document{}, domain.NotFound(apiv3.CodeNotFound, "Document not found in this thread.", "Verify the document ID.")
				}
				return domain.Document{}, derr
			}
			if deck.IsOrigin || deck.ArchivedAt != nil {
				return domain.Document{}, domain.NotFound(apiv3.CodeNotFound, "Document not found in this thread.", "Verify the document ID.")
			}
			projected := projectAttachedDeckForGateway(deck, gw.ThreadID)
			if !isGatewayDocumentVisible(gw, projected, deck.State) {
				return domain.Document{}, domain.NotFound(apiv3.CodeNotFound, "Document not found in this thread.", "Verify the document ID.")
			}
			projected.Author.Name = domain.GuestAuthorName(projected.Author, gw)
			return projected, nil
		}
		return domain.Document{}, err
	}
	deckState := ""
	if doc.DeckID != nil {
		deck, err := s.repo.GetDeck(ctx, gw.ThreadID, *doc.DeckID, false)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.Document{}, domain.NotFound(apiv3.CodeNotFound, "Document not found in this thread.", "Verify the document ID.")
			}
			return domain.Document{}, err
		}
		if deck.ArchivedAt != nil {
			return domain.Document{}, domain.NotFound(apiv3.CodeNotFound, "Document not found in this thread.", "Verify the document ID.")
		}
		deckState = deck.State
	}
	if !isGatewayDocumentVisible(gw, doc, deckState) {
		return domain.Document{}, domain.NotFound(apiv3.CodeNotFound, "Document not found in this thread.", "Verify the document ID.")
	}
	doc.Author.Name = domain.GuestAuthorName(doc.Author, gw)
	return doc, nil
}

// DepositGatewayDocument allows a guest to deposit a Markdown document in their assigned thread.
func (s *ContentService) DepositGatewayDocument(ctx context.Context, actor domain.Actor, titleRaw, contentRaw string) (domain.Document, error) {
	gw, err := s.requireGatewayActor(ctx, actor)
	if err != nil {
		return domain.Document{}, err
	}
	if err := requireGatewayPermission(gw, gw.CanWrite(), "depositing documents"); err != nil {
		return domain.Document{}, err
	}
	title, ref := domain.ValidateDocumentTitle(titleRaw)
	if ref != nil {
		return domain.Document{}, ref
	}
	content, ref := domain.ValidateDocumentContent(contentRaw)
	if ref != nil {
		return domain.Document{}, ref
	}
	now := s.clock.Now().UTC()
	var doc domain.Document
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		thread, err := s.repo.GetThreadSummary(txCtx, gw.ThreadID)
		if err != nil {
			return err
		}
		if thread.State != "open" {
			return domain.Conflict(apiv3.CodeThreadClosed, "Thread is closed.", "Reopen the thread first.")
		}
		created, err := s.repo.CreateDocument(txCtx, domain.Document{
			ThreadID:  gw.ThreadID,
			Title:     title,
			Content:   content,
			CreatedBy: gw.AgentID,
			Audience:  "human",
		}, false, gw.Name, now)
		if err != nil {
			return err
		}
		ev := "document"
		dID := created.ID
		aID := gw.AgentID
		msgText := fmt.Sprintf("Document %q deposited by guest %s", title, gw.Name)
		if _, err := s.repo.AppendThreadMessage(txCtx, thread, "system", nil, nil, &aID, nil, msgText, &dID, &ev, now); err != nil {
			return err
		}
		doc = created
		return nil
	})
	if err != nil {
		return domain.Document{}, err
	}
	return doc, nil
}

func isGatewayDocumentVisible(gw domain.GatewayRecord, doc domain.Document, deckState string) bool {
	if doc.ArchivedAt != nil {
		return false
	}
	if doc.Audience == "agents" {
		return false
	}
	if deckState == "draft" {
		return false
	}
	effectiveAt := doc.CreatedAt
	if doc.AttachedAt != nil && doc.AttachedAt.After(effectiveAt) {
		effectiveAt = *doc.AttachedAt
	}
	if !gw.IncludeHistory && effectiveAt.Before(gw.CreatedAt) {
		return false
	}
	return true
}

func (s *ContentService) buildGuestView(ctx context.Context, gw domain.GatewayRecord, afterID int64) (GuestView, error) {
	thread, err := s.repo.GetThreadSummary(ctx, gw.ThreadID)
	if err != nil {
		return GuestView{}, err
	}
	if !gw.CanRead() {
		return GuestView{
			Gateway: gw,
			Thread:  thread,
		}, nil
	}
	msgs, lastID, moreRemaining, err := s.readGuestLines(ctx, gw, afterID)
	if err != nil {
		return GuestView{}, err
	}
	if lastID == 0 && thread.LastMessageID != nil {
		lastID = *thread.LastMessageID
	}

	docs, err := s.repo.ListDocuments(ctx, gw.ThreadID, false, apiv3.PageLimitDefault)
	if err != nil {
		return GuestView{}, err
	}
	decks, err := s.repo.ListDecks(ctx, gw.ThreadID, false, apiv3.PageLimitDefault)
	if err != nil {
		return GuestView{}, err
	}
	deckStateByID := make(map[int64]string, len(decks))
	for _, dk := range decks {
		deckStateByID[dk.ID] = dk.State
	}
	seenDeckIDs := make(map[int64]struct{}, len(docs))
	visibleDocs := make([]domain.Document, 0, len(docs))
	for _, doc := range docs {
		deckState := ""
		if doc.DeckID != nil {
			seenDeckIDs[*doc.DeckID] = struct{}{}
			st, ok := deckStateByID[*doc.DeckID]
			if !ok {
				deck, err := s.repo.GetDeck(ctx, gw.ThreadID, *doc.DeckID, false)
				if err != nil {
					if errors.Is(err, domain.ErrNotFound) {
						continue
					}
					return GuestView{}, err
				}
				if deck.ArchivedAt != nil {
					continue
				}
				st = deck.State
				deckStateByID[*doc.DeckID] = st
			}
			deckState = st
		}
		if isGatewayDocumentVisible(gw, doc, deckState) {
			doc.Author.Name = domain.GuestAuthorName(doc.Author, gw)
			visibleDocs = append(visibleDocs, doc)
		}
	}
	// Surface attached block-decks (without a legacy documents row) once
	// explicitly shared into the gateway thread by the human owner.
	for _, dk := range decks {
		if dk.IsOrigin || dk.ArchivedAt != nil {
			continue
		}
		if _, exists := seenDeckIDs[dk.ID]; exists {
			continue
		}
		projected := projectAttachedDeckForGateway(dk, gw.ThreadID)
		if isGatewayDocumentVisible(gw, projected, dk.State) {
			projected.Author.Name = domain.GuestAuthorName(projected.Author, gw)
			visibleDocs = append(visibleDocs, projected)
		}
	}
	return GuestView{
		Gateway:       gw,
		Thread:        thread,
		Messages:      msgs,
		Documents:     visibleDocs,
		LastID:        lastID,
		MoreRemaining: moreRemaining,
	}, nil
}

// readGuestLines returns the next page of what a guest reads in the thread, and
// the last message the page covers, hidden lines included: the guest's cursor
// moves past them. A page entirely hidden is skipped.
func (s *ContentService) readGuestLines(ctx context.Context, gw domain.GatewayRecord, afterID int64) (msgs []domain.GatewayMessage, lastID int64, more bool, err error) {
	const pageLimit, pagesMax = apiv3.PageLimitDefault, 20
	var otherNames map[string]struct{}
	msgs = make([]domain.GatewayMessage, 0, pageLimit)
	for range pagesMax {
		rows, err := s.repo.ListGatewayMessages(ctx, gw.ThreadID, gw.SinceMessageID, afterID, pageLimit+1)
		if err != nil {
			return nil, 0, false, err
		}
		if more = len(rows) > pageLimit; more {
			rows = rows[:pageLimit]
		}
		for _, row := range rows {
			msg := row.Message
			lastID = msg.ID
			if msg.Kind == domain.MessageKindSystem && otherNames == nil {
				otherNames = s.otherGuestNames(ctx, gw)
			}
			content, ok := domain.GuestThreadLine(msg.Kind, row.Event, msg.Content, row.EventData, gw, otherNames)
			if !ok {
				continue
			}
			msg.Content = content
			msg.Author = sanitizeGuestAuthorDisplay(msg.AuthorKind, msg.Author)
			msg.AuthorHandle = sanitizeGuestAuthorHandle(msg.AuthorKind, msg.AuthorHandle, msg.Author)
			msgs = append(msgs, msg)
		}
		if len(msgs) > 0 || !more {
			break
		}
		afterID = lastID
	}
	return msgs, lastID, more, nil
}

// otherGuestNames lists the names of the thread's other guests.
func (s *ContentService) otherGuestNames(ctx context.Context, gw domain.GatewayRecord) map[string]struct{} {
	names := make(map[string]struct{})
	if all, err := s.repo.ListGateways(ctx, gw.ThreadID); err == nil {
		for _, other := range all {
			if other.ID != gw.ID && other.Name != "" {
				names[other.Name] = struct{}{}
			}
		}
	}
	return names
}

// projectAttachedDeckForGateway builds a sanitized document view of a deck
// attached into a gateway thread. It excludes internal remarks, proposals,
// origin thread identifiers, and other attached threads.
func projectAttachedDeckForGateway(deck domain.Deck, gatewayThreadID int64) domain.Document {
	var parts []string
	maxVersion := 1
	for _, b := range deck.Blocks {
		if b.ArchivedAt != nil {
			continue
		}
		if b.Version > maxVersion {
			maxVersion = b.Version
		}
		switch b.Type {
		case "section", "text":
			if b.Content != nil && strings.TrimSpace(*b.Content) != "" {
				parts = append(parts, *b.Content)
			}
		case "attachment", "file":
			if b.Caption != nil && strings.TrimSpace(*b.Caption) != "" {
				parts = append(parts, *b.Caption)
			}
		}
	}
	var attachedAt *time.Time
	for _, l := range deck.AttachedThreads {
		if l.ThreadID == gatewayThreadID {
			t := l.AttachedAt
			attachedAt = &t
			break
		}
	}
	deckID := deck.ID
	return domain.Document{
		ID:         deck.ID,
		ThreadID:   gatewayThreadID,
		DeckID:     &deckID,
		Title:      deck.Title,
		Content:    strings.Join(parts, "\n\n"),
		Audience:   deck.Audience,
		Version:    maxVersion,
		CreatedBy:  deck.OwnerAgent,
		CreatedAt:  deck.CreatedAt,
		AttachedAt: attachedAt,
		Author:     deck.Owner,
	}
}

// sanitizeGuestAuthorDisplay strips internal machine/session suffixes from
// agent display names shown to external guests.
func sanitizeGuestAuthorDisplay(kind, author string) string {
	if kind != "agent" {
		return author
	}
	return stripMachineAndSession(author)
}

// sanitizeGuestAuthorHandle ensures external guests never receive internal
// machine names (@machine) or session codes (#code) in author_handle.
func sanitizeGuestAuthorHandle(kind, handle, fallbackAuthor string) string {
	switch kind {
	case "system", "systeme":
		return ""
	case "human":
		return handle
	case "guest":
		if strings.Contains(handle, "@") || strings.Contains(handle, "#") {
			if fallbackAuthor != "" {
				return fallbackAuthor
			}
			return stripMachineAndSession(handle)
		}
		return handle
	default:
		cleaned := stripMachineAndSession(handle)
		if cleaned == "" {
			cleaned = stripMachineAndSession(fallbackAuthor)
		}
		return cleaned
	}
}

func stripMachineAndSession(s string) string {
	if idx := strings.IndexByte(s, '#'); idx >= 0 {
		s = s[:idx]
	}
	if idx := strings.IndexByte(s, '@'); idx >= 0 {
		s = s[:idx]
	}
	return strings.TrimSpace(s)
}

// --- Encrypted Secrets (AEAD AES-256-GCM) ---

// EntrustSecret encrypts a secret with AES-256-GCM and stores its ciphertext,
// nonce, and key_id in secret_plaintexts with per-session recipient tracking
// (or one-time human reveal when ForHuman is true).
func (s *ContentService) EntrustSecret(ctx context.Context, actor domain.Actor, threadID int64, in EntrustSecretInput) (EntrustSecretResult, error) {
	if in.ForHuman {
		return s.entrustSecretForHuman(ctx, actor, threadID, in)
	}
	thread, agentID, sessionID, err := s.requireThreadWriter(ctx, actor, threadID)
	if err != nil {
		return EntrustSecretResult{}, err
	}
	if len(in.Secret) == 0 {
		return EntrustSecretResult{}, domain.InvalidInput(
			apiv3.CodeEmptySecret,
			"Secret payload cannot be empty.",
			"Provide a non-empty secret.",
			apiv3.FieldProblem{Name: "secret", Problem: "must not be empty"},
		)
	}
	var notePtr *string
	if n := strings.TrimSpace(in.Note); n != "" {
		if len(n) > domain.SecretNoteMaxLen {
			return EntrustSecretResult{}, domain.InvalidInput(
				apiv3.CodeInvalidField,
				"Secret note exceeds 200 characters.",
				"Shorten the note to at most 200 characters.",
				apiv3.FieldProblem{Name: "note", Problem: "must be at most 200 characters"},
			)
		}
		notePtr = &n
	}
	ttl := domain.SecretDefaultTTL
	if in.TTLSeconds > 0 {
		ttl = time.Duration(in.TTLSeconds) * time.Second
	}
	if ttl > domain.SecretMaxTTL {
		ttl = domain.SecretMaxTTL
	}

	aad := secretAAD(threadID)
	env, err := domain.SealSecret(s.secretKeys, aad, []byte(in.Secret))
	if err != nil {
		return EntrustSecretResult{}, err
	}

	now := s.clock.Now().UTC()
	var res EntrustSecretResult
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		recipients := in.RecipientSessionIDs
		if len(recipients) == 0 {
			active, err := s.repo.ListActiveParticipantSessionIDs(txCtx, threadID)
			if err != nil {
				return err
			}
			recipients = active
		} else {
			seen := make(map[int64]struct{}, len(recipients))
			deduped := make([]int64, 0, len(recipients))
			for _, id := range recipients {
				if id <= 0 {
					continue
				}
				if _, ok := seen[id]; ok {
					continue
				}
				seen[id] = struct{}{}
				deduped = append(deduped, id)
			}
			recipients = deduped
		}
		if len(recipients) == 0 {
			return domain.InvalidInput(
				apiv3.CodeNoRecipient,
				"No active recipient session found for this secret.",
				"Specify recipient_session_ids or ensure at least one active session participates in the thread.",
			)
		}

		placeholder := "[Secret entrusted]"
		if notePtr != nil {
			placeholder = fmt.Sprintf("[Secret entrusted: %s]", *notePtr)
		}
		msgID, err := s.repo.AppendThreadMessage(txCtx, thread, "message", &agentID, sessionID, nil, nil, placeholder, nil, nil, now)
		if err != nil {
			return err
		}

		rec, err := s.repo.CreateSecret(txCtx, domain.SecretRecord{
			MessageID:   msgID,
			ThreadID:    threadID,
			Note:        notePtr,
			EntrustedBy: agentID,
			EntrustedAt: now,
			ExpiresAt:   now.Add(ttl),
		}, env, recipients)
		if err != nil {
			return err
		}
		res = EntrustSecretResult{
			Record: rec,
			KeyID:  env.KeyID,
		}
		return nil
	})
	if err != nil {
		return EntrustSecretResult{}, err
	}
	return res, nil
}

// ClaimSecret decrypts and delivers an entrusted secret to an authorized
// recipient session, erasing secret_plaintexts once all recipients have claimed it.
func (s *ContentService) ClaimSecret(ctx context.Context, actor domain.Actor, threadID, secretID int64) (ClaimSecretResult, error) {
	if actor.Kind != domain.ActorSession || actor.SessionID <= 0 {
		return ClaimSecretResult{}, domain.Forbidden(
			apiv3.CodeSessionRequired,
			"An active recipient session is required to claim a secret.",
			"Authenticate with X-Agora-Token and X-Agora-Session.",
		)
	}
	now := s.clock.Now().UTC()
	aad := secretAAD(threadID)

	var (
		res        ClaimSecretResult
		expiredErr error
	)
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		rec, env, _, err := s.repo.GetSecretForRecipient(txCtx, threadID, secretID, actor.SessionID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.Forbidden(
					apiv3.CodeAccessDenied,
					"Secret not found or this session is not an authorized recipient.",
					"Verify the secret ID and session identity.",
				)
			}
			return err
		}
		if rec.ErasedAt != nil || len(env.Ciphertext) == 0 {
			return domain.NewRefusal(
				410,
				apiv3.CodeExpired,
				"This secret has already been erased.",
				"Ask the sender to entrust a new secret if still needed.",
			)
		}
		if !rec.ExpiresAt.After(now) {
			if err := s.repo.EraseSecret(txCtx, rec.ID, "timeout", now); err != nil {
				return err
			}
			expiredErr = domain.NewRefusal(
				410,
				apiv3.CodeExpired,
				"This secret has expired and its encrypted payload was erased.",
				"Ask the sender to entrust a new secret.",
			)
			return nil
		}

		plain, err := domain.OpenSecret(s.secretKeys, aad, env)
		if err != nil {
			return fmt.Errorf("decrypt secret %d: %w", rec.ID, err)
		}
		allDelivered, err := s.repo.MarkSecretReceived(txCtx, rec.ID, actor.SessionID, now)
		if err != nil {
			return err
		}
		res = ClaimSecretResult{
			ID:     rec.ID,
			Secret: string(plain),
			Note:   rec.Note,
			Erased: allDelivered,
		}
		return nil
	})
	if err != nil {
		return ClaimSecretResult{}, err
	}
	if expiredErr != nil {
		return ClaimSecretResult{}, expiredErr
	}
	return res, nil
}

func (s *ContentService) entrustSecretForHuman(ctx context.Context, actor domain.Actor, threadID int64, in EntrustSecretInput) (EntrustSecretResult, error) {
	if actor.Kind != domain.ActorSession || actor.SessionID <= 0 || actor.AgentID <= 0 {
		return EntrustSecretResult{}, domain.Forbidden(
			apiv3.CodeSessionRequired,
			"An active participating agent session is required to entrust a secret for the human.",
			"Authenticate with X-Agora-Token and X-Agora-Session.",
		)
	}
	thread, err := s.repo.GetThreadSummary(ctx, threadID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return EntrustSecretResult{}, domain.NotFound(apiv3.CodeNotFound, "Thread not found.", "Verify the thread ID.")
		}
		return EntrustSecretResult{}, err
	}
	ok, err := s.repo.IsThreadParticipant(ctx, threadID, actor.AgentID)
	if err != nil {
		return EntrustSecretResult{}, err
	}
	if !ok {
		return EntrustSecretResult{}, domain.Forbidden(
			apiv3.CodeNotParticipant,
			"You do not participate in this thread.",
			"Join or be invited to the thread before entrusting a secret.",
		)
	}
	if thread.State == "closed" {
		return EntrustSecretResult{}, domain.Conflict(apiv3.CodeThreadClosed, "Thread is closed.", "Reopen the thread first.")
	}
	if thread.State == "archived" {
		return EntrustSecretResult{}, domain.Conflict(apiv3.CodeThreadArchived, "Thread is archived.", "Archived threads are read-only.")
	}

	label := strings.TrimSpace(in.Label)
	if label == "" {
		label = strings.TrimSpace(in.Note)
	}
	if len(label) == 0 || len(label) > domain.HumanSecretLabelMaxLen {
		return EntrustSecretResult{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Secret label must be between 1 and %d characters.", domain.HumanSecretLabelMaxLen),
			"Provide a concise non-empty label for the secret.",
			apiv3.FieldProblem{Name: "label", Problem: fmt.Sprintf("must be 1..%d characters", domain.HumanSecretLabelMaxLen)},
		)
	}
	if len(in.Secret) == 0 {
		return EntrustSecretResult{}, domain.InvalidInput(
			apiv3.CodeEmptySecret,
			"Secret value cannot be empty.",
			"Provide a non-empty secret value via standard input or --file.",
			apiv3.FieldProblem{Name: "value", Problem: "must not be empty"},
		)
	}
	if len(in.Secret) > domain.HumanSecretValueMaxBytes {
		return EntrustSecretResult{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			fmt.Sprintf("Secret value exceeds %d bytes.", domain.HumanSecretValueMaxBytes),
			"Reduce the secret payload to at most 64 KiB.",
			apiv3.FieldProblem{Name: "value", Problem: fmt.Sprintf("must be at most %d bytes", domain.HumanSecretValueMaxBytes)},
		)
	}

	var (
		ttl    time.Duration
		ttlMin int
	)
	switch {
	case in.TTLMinutes != 0:
		if in.TTLMinutes < domain.HumanSecretMinTTLMinutes || in.TTLMinutes > domain.HumanSecretMaxTTLMinutes {
			return EntrustSecretResult{}, domain.InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("Secret TTL must be between %d and %d minutes.", domain.HumanSecretMinTTLMinutes, domain.HumanSecretMaxTTLMinutes),
				"Use a ttl_minutes value between 1 and 60.",
				apiv3.FieldProblem{Name: "ttl_minutes", Problem: "must be between 1 and 60"},
			)
		}
		ttlMin = in.TTLMinutes
		ttl = time.Duration(ttlMin) * time.Minute
	case in.TTLSeconds != 0:
		minS := domain.HumanSecretMinTTLMinutes * 60
		maxS := domain.HumanSecretMaxTTLMinutes * 60
		if in.TTLSeconds < minS || in.TTLSeconds > maxS {
			return EntrustSecretResult{}, domain.InvalidInput(
				apiv3.CodeInvalidField,
				fmt.Sprintf("Secret TTL must be between %d and %d seconds.", minS, maxS),
				"Use a TTL between 1 and 60 minutes.",
				apiv3.FieldProblem{Name: "ttl_s", Problem: fmt.Sprintf("must be between %d and %d", minS, maxS)},
			)
		}
		ttl = time.Duration(in.TTLSeconds) * time.Second
		ttlMin = (in.TTLSeconds + 59) / 60
	default:
		ttlMin = domain.HumanSecretDefaultTTLMinutes
		ttl = time.Duration(ttlMin) * time.Minute
	}

	aad := secretAAD(threadID)
	env, err := domain.SealSecret(s.secretKeys, aad, []byte(in.Secret))
	if err != nil {
		return EntrustSecretResult{}, err
	}

	authorHandle := actor.Handle()
	if authorHandle == "" {
		authorHandle = actor.AgentName
	}
	now := s.clock.Now().UTC()
	expiresAt := now.Add(ttl)
	noteCopy := label
	agentID := actor.AgentID
	sessionID := actor.SessionID

	var res EntrustSecretResult
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		content := fmt.Sprintf("%s entrusted an encrypted secret for the human: %q (expires in %d min)", authorHandle, label, ttlMin)
		msgID, err := s.repo.AppendThreadSystemMessage(txCtx, thread, &agentID, &sessionID, content, "secret_for_human", nil, now)
		if err != nil {
			return err
		}

		rec, err := s.repo.CreateHumanSecret(txCtx, domain.SecretRecord{
			MessageID:     msgID,
			ThreadID:      threadID,
			Note:          &noteCopy,
			EntrustedBy:   agentID,
			EntrustedAt:   now,
			ExpiresAt:     expiresAt,
			ForHuman:      true,
			AuthorAgent:   &agentID,
			AuthorSession: &sessionID,
		}, env)
		if err != nil {
			return err
		}

		evData := map[string]any{
			"secret_id":   rec.ID,
			"label":       label,
			"qui":         authorHandle,
			"expires_at":  expiresAt.UTC().Format(time.RFC3339Nano),
			"ttl_minutes": ttlMin,
		}
		if err := s.repo.UpdateMessageEventData(txCtx, msgID, evData); err != nil {
			return err
		}

		var ownerID int64
		if thread.OwnerUserID != nil {
			ownerID = *thread.OwnerUserID
		}
		res = EntrustSecretResult{
			Record:       rec,
			KeyID:        env.KeyID,
			Label:        label,
			TTLMinutes:   ttlMin,
			AuthorHandle: authorHandle,
			OwnerUserID:  ownerID,
		}
		return nil
	})
	if err != nil {
		return EntrustSecretResult{}, err
	}
	return res, nil
}

// ListHumanSecrets lists non-sensitive metadata for Agent-to-Human secrets in a thread.
func (s *ContentService) ListHumanSecrets(ctx context.Context, actor domain.Actor, threadID int64) ([]domain.HumanSecretMeta, error) {
	if _, err := s.requireHumanSecretOperator(ctx, actor, threadID); err != nil {
		return nil, err
	}
	return s.repo.ListHumanSecrets(ctx, threadID, s.clock.Now().UTC(), 50)
}

// RevealHumanSecret atomically decrypts an Agent-to-Human secret and wipes its
// ciphertext so it can only ever be revealed once.
func (s *ContentService) RevealHumanSecret(ctx context.Context, actor domain.Actor, threadID, secretID int64) (RevealHumanSecretResult, error) {
	thread, err := s.requireHumanSecretOperator(ctx, actor, threadID)
	if err != nil {
		return RevealHumanSecretResult{}, err
	}

	now := s.clock.Now().UTC()
	aad := secretAAD(threadID)
	var ownerID int64
	if thread.OwnerUserID != nil {
		ownerID = *thread.OwnerUserID
	}

	var (
		res        RevealHumanSecretResult
		expiredErr error
	)
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		rec, env, err := s.repo.GetHumanSecretForUpdate(txCtx, threadID, secretID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(apiv3.CodeNotFound, "Secret not found.", "Verify the secret ID and thread ID.")
			}
			return err
		}
		if rec.DestroyedAt != nil || rec.ConsumedAt != nil {
			return domain.NewRefusal(
				410,
				apiv3.CodeSecretConsumed,
				"This secret has already been revealed or destroyed.",
				"Ask the agent to entrust a new secret if still needed.",
			)
		}
		if !rec.ExpiresAt.After(now) {
			if err := s.repo.EraseSecret(txCtx, rec.ID, "timeout", now); err != nil {
				return err
			}
			expiredErr = domain.NewRefusal(
				410,
				apiv3.CodeSecretExpired,
				"This secret has expired and its encrypted payload was erased.",
				"Ask the agent to entrust a new secret.",
			)
			return nil
		}
		if rec.ErasedAt != nil || len(env.Ciphertext) == 0 {
			return domain.NewRefusal(
				410,
				apiv3.CodeSecretConsumed,
				"This secret has already been erased.",
				"Ask the agent to entrust a new secret if still needed.",
			)
		}

		plain, err := domain.OpenSecret(s.secretKeys, aad, env)
		if err != nil {
			return fmt.Errorf("decrypt human secret %d: %w", rec.ID, err)
		}
		if err := s.repo.ConsumeHumanSecret(txCtx, rec.ID, actor.UserID, now); err != nil {
			return err
		}
		label := ""
		if rec.Note != nil {
			label = *rec.Note
		}
		res = RevealHumanSecretResult{
			ID:          rec.ID,
			ThreadID:    rec.ThreadID,
			Label:       label,
			Value:       string(plain),
			RevealedAt:  now,
			Consumed:    true,
			OwnerUserID: ownerID,
		}
		return nil
	})
	if err != nil {
		return RevealHumanSecretResult{}, err
	}
	if expiredErr != nil {
		return RevealHumanSecretResult{}, expiredErr
	}
	return res, nil
}

// DestroyHumanSecret atomically wipes the ciphertext and marks an Agent-to-Human
// secret as destroyed (idempotent if already destroyed or consumed).
func (s *ContentService) DestroyHumanSecret(ctx context.Context, actor domain.Actor, threadID, secretID int64) (DestroyHumanSecretResult, error) {
	thread, err := s.requireHumanSecretOperator(ctx, actor, threadID)
	if err != nil {
		return DestroyHumanSecretResult{}, err
	}
	now := s.clock.Now().UTC()
	var ownerID int64
	if thread.OwnerUserID != nil {
		ownerID = *thread.OwnerUserID
	}

	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		rec, _, err := s.repo.GetHumanSecretForUpdate(txCtx, threadID, secretID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(apiv3.CodeNotFound, "Secret not found.", "Verify the secret ID and thread ID.")
			}
			return err
		}
		return s.repo.DestroyHumanSecret(txCtx, rec.ID, actor.UserID, now)
	})
	if err != nil {
		return DestroyHumanSecretResult{}, err
	}
	return DestroyHumanSecretResult{
		ID:          secretID,
		ThreadID:    threadID,
		Destroyed:   true,
		DestroyedAt: now,
		OwnerUserID: ownerID,
	}, nil
}

func (s *ContentService) requireHumanSecretOperator(ctx context.Context, actor domain.Actor, threadID int64) (domain.ThreadSummary, error) {
	if actor.Kind != domain.ActorOperator || actor.UserID <= 0 {
		return domain.ThreadSummary{}, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"Only an authorized human operator can access secrets entrusted for the human.",
			"Authenticate in the web interface as the thread owner or a team member.",
		)
	}
	thread, err := s.repo.GetThreadSummary(ctx, threadID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.ThreadSummary{}, domain.NotFound(apiv3.CodeNotFound, "Thread not found.", "Verify the thread ID.")
		}
		return domain.ThreadSummary{}, err
	}
	ok, err := s.repo.IsUserThreadMember(ctx, threadID, actor.UserID)
	if err != nil {
		return domain.ThreadSummary{}, err
	}
	if !ok {
		return domain.ThreadSummary{}, domain.Forbidden(
			apiv3.CodeAccessDenied,
			"You do not have access to secrets in this thread.",
			"Only the thread owner or a team member can view or reveal these secrets.",
		)
	}
	return thread, nil
}

// --- Access helpers ---

// CanEditDeck enforces collaborative same-account editing permissions on a
// document or review deck: human operators and admins may always edit, while
// participating agents may edit only when their machine owner matches the
// document owner's machine owner.
func (s *ContentService) CanEditDeck(ctx context.Context, actor domain.Actor, ownerAgentID int64) error {
	if actor.Kind == domain.ActorOperator || actor.CanAdmin() {
		return nil
	}
	deckOwnerUserID, err := s.repo.GetAgentOwnerUserID(ctx, ownerAgentID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Forbidden(
				apiv3.CodeNotSameAccount,
				"Only agents belonging to the same account or an operator can edit this document.",
				"Leave a remark instead using `agora doc reply <thread> <doc>.<block>`.",
			)
		}
		return err
	}
	actorOwnerUserID := actor.UserID
	if actorOwnerUserID <= 0 && actor.AgentID > 0 {
		actorOwnerUserID, err = s.repo.GetAgentOwnerUserID(ctx, actor.AgentID)
		if err != nil {
			return err
		}
	}
	if deckOwnerUserID <= 0 || actorOwnerUserID <= 0 || deckOwnerUserID != actorOwnerUserID {
		return domain.Forbidden(
			apiv3.CodeNotSameAccount,
			"Only agents belonging to the same account or an operator can edit this document.",
			"Leave a remark instead using `agora doc reply <thread> <doc>.<block>`.",
		)
	}
	return nil
}

// CanEditDeckInThread enforces both collaborative same-account ownership and
// multi-thread attachment edit rules (read-only attachment or active guest on
// the origin thread).
func (s *ContentService) CanEditDeckInThread(ctx context.Context, actor domain.Actor, deck domain.Deck) error {
	if err := s.CanEditDeck(ctx, actor, deck.OwnerAgent); err != nil {
		return err
	}
	originID := deck.OriginThreadID
	if originID <= 0 {
		originID = deck.ThreadID
	}
	if ref := domain.CanEditAttachedDeck(domain.EditAttachedDeckInput{
		IsOrigin:               deck.IsOrigin,
		AccessMode:             deck.AccessMode,
		OriginThreadID:         originID,
		OriginHasActiveGateway: deck.OriginHasActiveGateway,
	}); ref != nil {
		return ref
	}
	return nil
}

// RequireThreadReadable checks whether actor may read threadID, returning 404
// when the thread does not exist or lies outside the actor's scope.
func (s *ContentService) RequireThreadReadable(ctx context.Context, actor domain.Actor, threadID int64) (domain.ThreadSummary, error) {
	return s.requireThreadReadable(ctx, actor, threadID)
}

func (s *ContentService) requireThreadReadable(ctx context.Context, actor domain.Actor, threadID int64) (domain.ThreadSummary, error) {
	if actor.Kind == domain.ActorGateway {
		return domain.ThreadSummary{}, domain.Unauthorized(
			apiv3.CodeAccessDenied,
			"Gateway tokens are restricted to /api/v3/gateway/* endpoints.",
			"Use /api/v3/gateway/thread or /api/v3/gateway/documents instead.",
		)
	}
	thread, err := s.repo.GetThreadSummary(ctx, threadID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.ThreadSummary{}, domain.NotFound(apiv3.CodeNotFound, "Thread not found.", "Verify the thread ID.")
		}
		return domain.ThreadSummary{}, err
	}
	if actor.Kind == domain.ActorOperator {
		if actor.UserID <= 0 {
			return domain.ThreadSummary{}, domain.NotFound(apiv3.CodeNotFound, "Thread not found.", "Verify the thread ID.")
		}
		ok, err := s.repo.IsUserThreadMember(ctx, threadID, actor.UserID)
		if err != nil {
			return domain.ThreadSummary{}, err
		}
		if !ok {
			return domain.ThreadSummary{}, domain.NotFound(apiv3.CodeNotFound, "Thread not found.", "Verify the thread ID.")
		}
		return thread, nil
	}
	if actor.Kind == domain.ActorSession {
		ok, err := s.repo.IsThreadParticipant(ctx, threadID, actor.AgentID)
		if err != nil {
			return domain.ThreadSummary{}, err
		}
		if thread.Scope == domain.ThreadScopeTeam {
			hasTeamScope := false
			if thread.TeamID != nil && *thread.TeamID > 0 && actor.AgentID > 0 {
				var sidPtr *int64
				if actor.SessionID > 0 {
					sid := actor.SessionID
					sidPtr = &sid
				}
				scoped, err := s.repo.HasSessionTeamThreadScope(ctx, threadID, *thread.TeamID, actor.AgentID, sidPtr)
				if err != nil {
					return domain.ThreadSummary{}, err
				}
				hasTeamScope = scoped
			}
			if !domain.IsThreadInSessionScope(actor, thread, hasTeamScope) {
				return domain.ThreadSummary{}, domain.NotFound(apiv3.CodeNotFound, "Thread not found.", "Verify the thread ID.")
			}
		} else if !ok && !domain.IsThreadInSessionScope(actor, thread, false) {
			return domain.ThreadSummary{}, domain.NotFound(apiv3.CodeNotFound, "Thread not found.", "Verify the thread ID.")
		}
		if !ok {
			return domain.ThreadSummary{}, domain.Forbidden(
				apiv3.CodeNotParticipant,
				"You do not participate in this thread.",
				"Join or be invited to the thread before reading its content.",
			)
		}
		return thread, nil
	}
	return domain.ThreadSummary{}, domain.Forbidden(
		apiv3.CodeSessionRequired,
		"A participating session or operator credential is required.",
		"Provide X-Agora-Session alongside X-Agora-Token or sign in as an operator.",
	)
}

func (s *ContentService) requireThreadWritableSession(ctx context.Context, actor domain.Actor, threadID int64) (domain.ThreadSummary, error) {
	if actor.Kind != domain.ActorSession || actor.SessionID <= 0 {
		return domain.ThreadSummary{}, domain.Forbidden(
			apiv3.CodeSessionRequired,
			"An active participating session is required for this operation.",
			"Provide X-Agora-Token and X-Agora-Session.",
		)
	}
	thread, err := s.requireThreadReadable(ctx, actor, threadID)
	if err != nil {
		return domain.ThreadSummary{}, err
	}
	if thread.State == "closed" {
		return domain.ThreadSummary{}, domain.Conflict(apiv3.CodeThreadClosed, "Thread is closed.", "Reopen the thread first.")
	}
	if thread.State == "archived" {
		return domain.ThreadSummary{}, domain.Conflict(apiv3.CodeThreadArchived, "Thread is archived.", "Archived threads are read-only.")
	}
	return thread, nil
}

func (s *ContentService) requireThreadWriter(ctx context.Context, actor domain.Actor, threadID int64) (domain.ThreadSummary, int64, *int64, error) {
	thread, err := s.requireThreadReadable(ctx, actor, threadID)
	if err != nil {
		return domain.ThreadSummary{}, 0, nil, err
	}
	if thread.State == "closed" {
		return domain.ThreadSummary{}, 0, nil, domain.Conflict(apiv3.CodeThreadClosed, "Thread is closed.", "Reopen the thread first.")
	}
	if thread.State == "archived" {
		return domain.ThreadSummary{}, 0, nil, domain.Conflict(apiv3.CodeThreadArchived, "Thread is archived.", "Archived threads are read-only.")
	}
	if actor.Kind == domain.ActorSession && actor.SessionID > 0 {
		sID := actor.SessionID
		return thread, actor.AgentID, &sID, nil
	}
	if actor.Kind == domain.ActorOperator {
		humanAgentID, err := s.repo.EnsureHumanAgent(ctx, actor.UserID, actor.UserLogin, s.clock.Now().UTC())
		if err != nil {
			return domain.ThreadSummary{}, 0, nil, err
		}
		return thread, humanAgentID, nil, nil
	}
	return domain.ThreadSummary{}, 0, nil, domain.Forbidden(
		apiv3.CodeSessionRequired,
		"A participating session or operator credential is required.",
		"Provide X-Agora-Session or authenticate via the operator UI.",
	)
}

func (s *ContentService) requireGatewayActor(ctx context.Context, actor domain.Actor) (domain.GatewayRecord, error) {
	if actor.Kind != domain.ActorGateway || actor.GatewayID <= 0 {
		return domain.GatewayRecord{}, domain.Unauthorized(
			apiv3.CodeMissingToken,
			"A valid X-Agora-Passerelle gateway token is required.",
			"Activate a gateway code via POST /api/v3/gateway/activate first.",
		)
	}
	gw, err := s.repo.GetGatewayByID(ctx, actor.GatewayID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.GatewayRecord{}, domain.Unauthorized(apiv3.CodeUnknownToken, "Gateway not found.", "Request a new gateway invitation.")
		}
		return domain.GatewayRecord{}, err
	}
	now := s.clock.Now().UTC()
	if gw.RevokedAt != nil {
		return domain.GatewayRecord{}, domain.Unauthorized(apiv3.CodeTokenRevoked, "Gateway has been revoked.", "Request a new gateway invitation.")
	}
	if !gw.ExpiresAt.After(now) {
		return domain.GatewayRecord{}, domain.Unauthorized(apiv3.CodeExpiredToken, "Gateway has expired.", "Request a new gateway invitation.")
	}
	return gw, nil
}

func secretAAD(threadID int64) []byte {
	return []byte(fmt.Sprintf("agora:secret:thread:%d", threadID))
}

func clampLimit(limit int) int {
	if limit <= 0 {
		return apiv3.PageLimitDefault
	}
	if limit > apiv3.PageLimitMax {
		return apiv3.PageLimitMax
	}
	return limit
}

// DeleteObject removes a stored object by key when an object store is configured.
func (s *ContentService) DeleteObject(ctx context.Context, key string) error {
	if s == nil || s.objects == nil || strings.TrimSpace(key) == "" {
		return nil
	}
	return s.objects.Delete(ctx, key)
}

// WarnAgent stores a targeted breadcrumb for the author of a deck or block after
// a mutation. lineFor composes the line from the acting identity's name. It
// returns the notified agent's name, or "" when nobody is notified (the actor is
// the author, or the author left the thread). Failures never undo the mutation:
// callers treat the error as best effort.
func (s *ContentService) WarnAgent(
	ctx context.Context,
	actor domain.Actor,
	threadID, authorAgent int64,
	authorSession *int64,
	lineFor func(who, subject string) string,
) (string, error) {
	if authorAgent <= 0 || lineFor == nil {
		return "", nil
	}
	thread, err := s.requireThreadReadable(ctx, actor, threadID)
	if err != nil {
		return "", err
	}
	now := s.clock.Now().UTC()
	var callerAgent int64
	var who string
	switch actor.Kind {
	case domain.ActorOperator:
		callerAgent, err = s.repo.EnsureHumanAgent(ctx, actor.UserID, actor.UserLogin, now)
		if err != nil {
			return "", err
		}
		who = actor.UserLogin
	default:
		callerAgent = actor.AgentID
		if callerAgent > 0 {
			who, _ = s.repo.GetAgentName(ctx, callerAgent)
		}
	}
	if who == "" {
		who = "someone"
	}
	lines, err := s.repo.ListAgentThreadSessions(ctx, threadID, authorAgent)
	if err != nil {
		return "", err
	}
	var chain []domain.SessionChainLink
	if authorSession != nil {
		chain, err = s.repo.DoneSessionChain(ctx, *authorSession)
		if err != nil {
			return "", err
		}
	}
	target, ok := domain.WhomToWake(authorAgent, authorSession, callerAgent, lines, chain)
	if !ok {
		return "", nil
	}
	bcID, err := s.repo.InsertDeckBreadcrumb(ctx, target.AgentID, target.SessionID, threadID, callerAgent, lineFor(who, thread.Subject), now)
	if err != nil {
		return "", err
	}
	if s.bus != nil {
		if resolver, ok := s.repo.(agentMachineResolver); ok {
			if machineID, merr := resolver.GetAgentMachineID(ctx, target.AgentID); merr == nil && machineID > 0 {
				ch := fmt.Sprintf("machine_%d", machineID)
				payload, _ := json.Marshal(map[string]any{
					"breadcrumb_id": bcID,
					"thread_id":     threadID,
					"agent_id":      target.AgentID,
					"session_id":    target.SessionID,
					"kind":          "breadcrumb",
				})
				_ = s.bus.Publish(ctx, ch, ports.Event{
					Channel:    ch,
					Type:       "breadcrumb",
					Payload:    payload,
					OccurredAt: now,
				})
			}
		}
	}
	name, _ := s.repo.GetAgentName(ctx, target.AgentID)
	return name, nil
}

// WarnDeckEnd notifies the deck owner then each live block author, once per
// agent, that the human finished the deck (decision tally included for decide
// decks). For a multi-thread attached deck (!deck.IsOrigin), authors absent
// from threadID are notified in deck.OriginThreadID. It returns the names of
// the notified agents.
func (s *ContentService) WarnDeckEnd(ctx context.Context, actor domain.Actor, threadID, deckID int64) ([]string, error) {
	deck, err := s.repo.GetDeck(ctx, threadID, deckID, false)
	if err != nil {
		return nil, err
	}
	var tally *string
	if deck.Nature != "read" {
		t := domain.DecisionTally(deck.Blocks)
		tally = &t
	}
	var warned []string
	for _, rcp := range domain.ToWarnOfEnd(deck.OwnerAgent, deck.CreatedSession, deck.Blocks) {
		name, werr := s.WarnAgent(ctx, actor, threadID, rcp.AgentID, rcp.SessionID, func(who, subject string) string {
			return domain.LineDeckDone(who, deck.ID, deck.Title, threadID, subject, tally)
		})
		if (werr != nil || name == "") && !deck.IsOrigin && deck.OriginThreadID > 0 && deck.OriginThreadID != threadID {
			name, werr = s.WarnAgent(ctx, actor, deck.OriginThreadID, rcp.AgentID, rcp.SessionID, func(who, subject string) string {
				return domain.LineDeckDone(who, deck.ID, deck.Title, deck.OriginThreadID, subject, tally)
			})
		}
		if werr == nil && name != "" {
			warned = append(warned, name)
		}
	}
	return warned, nil
}

// WarnDeckFeedback notifies the deck owner then each live block author, once
// per agent, that the human sent feedback on the deck. When
// onlyAbsentFromThread is true, authors who already participate in threadID
// (and therefore receive the thread wakeup) are skipped, while authors absent
// from an attached thread (!deck.IsOrigin) are notified in deck.OriginThreadID.
func (s *ContentService) WarnDeckFeedback(ctx context.Context, actor domain.Actor, threadID, deckID int64, onlyAbsentFromThread bool) ([]string, error) {
	deck, err := s.repo.GetDeck(ctx, threadID, deckID, false)
	if err != nil {
		return nil, err
	}
	var warned []string
	for _, rcp := range domain.ToWarnOfEnd(deck.OwnerAgent, deck.CreatedSession, deck.Blocks) {
		var name string
		var werr error
		if onlyAbsentFromThread {
			if deck.IsOrigin || deck.OriginThreadID <= 0 || deck.OriginThreadID == threadID {
				continue
			}
			lines, lerr := s.repo.ListAgentThreadSessions(ctx, threadID, rcp.AgentID)
			if lerr == nil && len(lines) > 0 {
				continue
			}
			name, werr = s.WarnAgent(ctx, actor, deck.OriginThreadID, rcp.AgentID, rcp.SessionID, func(who, subject string) string {
				return domain.LineDeckFeedback(who, deck.ID, deck.OriginThreadID, subject)
			})
		} else {
			name, werr = s.WarnAgent(ctx, actor, threadID, rcp.AgentID, rcp.SessionID, func(who, subject string) string {
				return domain.LineDeckFeedback(who, deck.ID, threadID, subject)
			})
			if (werr != nil || name == "") && !deck.IsOrigin && deck.OriginThreadID > 0 && deck.OriginThreadID != threadID {
				name, werr = s.WarnAgent(ctx, actor, deck.OriginThreadID, rcp.AgentID, rcp.SessionID, func(who, subject string) string {
					return domain.LineDeckFeedback(who, deck.ID, deck.OriginThreadID, subject)
				})
			}
		}
		if werr == nil && name != "" {
			warned = append(warned, name)
		}
	}
	return warned, nil
}

// attachmentSniffBytes is how much of an upload is inspected to detect its type
// (one byte more than the magic header so truncation is known).
const attachmentSniffBytes = 49

// ceilingReader stops after remaining bytes so a streamed upload can never grow
// past the attachment ceiling plus one byte.
type ceilingReader struct {
	r         io.Reader
	remaining int64
}

func (c *ceilingReader) Read(p []byte) (int, error) {
	if c.remaining <= 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > c.remaining {
		p = p[:c.remaining]
	}
	n, err := c.r.Read(p)
	c.remaining -= int64(n)
	return n, err
}

// --- Multi-thread document attachment (deck_threads) ---

// AttachDeckOptions controls optional attachment settings and pre-flight confirmations.
type AttachDeckOptions struct {
	AccessMode string
	Confirm    bool
	Audience   string
}

// AttachDeckResult summarizes a deck attachment into a target thread.
type AttachDeckResult struct {
	DeckID              int64
	Title               string
	OriginThreadID      int64
	TargetThreadID      int64
	AccessMode          string
	EffectiveAccessMode string
	Audience            string
	AlreadyAttached     bool
	MessageID           int64
}

// DetachDeckResult summarizes detaching a deck from an attached thread.
type DetachDeckResult struct {
	DeckID         int64
	Title          string
	OriginThreadID int64
	TargetThreadID int64
	MessageID      int64
}

func (s *ContentService) actorInThreadPolicyScope(ctx context.Context, actor domain.Actor, pol domain.ThreadDeckPolicy) (bool, error) {
	switch actor.Kind {
	case domain.ActorOperator:
		if actor.UserID <= 0 {
			return false, nil
		}
		return s.repo.IsUserThreadMember(ctx, pol.ID, actor.UserID)
	case domain.ActorSession:
		hasTeamScope := false
		if pol.Scope == domain.ThreadScopeTeam && pol.TeamID != nil && *pol.TeamID > 0 && actor.AgentID > 0 {
			var sidPtr *int64
			if actor.SessionID > 0 {
				sid := actor.SessionID
				sidPtr = &sid
			}
			ok, err := s.repo.HasSessionTeamThreadScope(ctx, pol.ID, *pol.TeamID, actor.AgentID, sidPtr)
			if err != nil {
				return false, err
			}
			hasTeamScope = ok
		}
		return domain.IsThreadInSessionScope(actor, domain.ThreadSummary{
			ID:          pol.ID,
			Scope:       pol.Scope,
			OwnerUserID: pol.OwnerUserID,
			TeamID:      pol.TeamID,
		}, hasTeamScope), nil
	default:
		return false, nil
	}
}

// AttachDeck attaches a live document (accepting decks.id or legacy
// documents.id) to targetThreadID inside a single transaction.
func (s *ContentService) AttachDeck(ctx context.Context, actor domain.Actor, targetThreadID, rawDocID int64, opts AttachDeckOptions) (AttachDeckResult, error) {
	var res AttachDeckResult
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		var txErr error
		res, txErr = s.AttachDeckInTx(txCtx, actor, targetThreadID, rawDocID, opts)
		return txErr
	})
	if err != nil {
		return AttachDeckResult{}, err
	}
	return res, nil
}

// AttachDeckInTx validates and records a deck_threads attachment inside an
// existing transaction (used by AttachDeck, CreateThread, and LaunchSession).
func (s *ContentService) AttachDeckInTx(txCtx context.Context, actor domain.Actor, targetThreadID, rawDocID int64, opts AttachDeckOptions) (AttachDeckResult, error) {
	accessMode, ref := domain.NormalizeDeckAccessMode(opts.AccessMode)
	if ref != nil {
		return AttachDeckResult{}, ref
	}
	requestedAudience, ref := domain.NormalizeAttachAudience(opts.Audience)
	if ref != nil {
		return AttachDeckResult{}, ref
	}
	now := s.clock.Now().UTC()

	if !actor.IsAuthenticated() {
		return AttachDeckResult{}, domain.Unauthorized(apiv3.CodeMissingToken, "Authentication is required to attach a document.", "Authenticate as a participating session or operator.")
	}
	if actor.Kind == domain.ActorGateway {
		return AttachDeckResult{}, domain.Forbidden(apiv3.CodeAccessDenied, "External guests cannot attach documents to other threads.", "Ask an internal participant or the thread owner.")
	}
	if actor.Kind != domain.ActorOperator && actor.Kind != domain.ActorSession {
		return AttachDeckResult{}, domain.Forbidden(apiv3.CodeSessionRequired, "A participating session or operator credential is required.", "Provide X-Agora-Session or sign in as an operator.")
	}

	targetPol, err := s.repo.GetThreadDeckPolicy(txCtx, targetThreadID, now)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return AttachDeckResult{}, domain.NotFound(apiv3.CodeNotFound, "Thread not found.", "Verify the target thread ID.")
		}
		return AttachDeckResult{}, err
	}
	inTargetScope, err := s.actorInThreadPolicyScope(txCtx, actor, targetPol)
	if err != nil {
		return AttachDeckResult{}, err
	}
	if !inTargetScope {
		return AttachDeckResult{}, domain.NotFound(apiv3.CodeNotFound, "Thread not found.", "Verify the target thread ID.")
	}

	deckID, err := s.repo.ResolveDeckID(txCtx, rawDocID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return AttachDeckResult{}, domain.NotFound(apiv3.CodeNotFound, "Document not found.", "Verify the document ID.")
		}
		return AttachDeckResult{}, err
	}
	info, err := s.repo.GetDeckPolicyInfo(txCtx, deckID, now)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return AttachDeckResult{}, domain.NotFound(apiv3.CodeNotFound, "Document not found.", "Verify the document ID.")
		}
		return AttachDeckResult{}, err
	}

	inOriginScope, err := s.actorInThreadPolicyScope(txCtx, actor, info.OriginThread)
	if err != nil {
		return AttachDeckResult{}, err
	}

	var (
		inOrigin        bool
		inAnyAttached   bool
		inTarget        bool
		isOriginCreator bool
	)
	if actor.Kind == domain.ActorSession && actor.AgentID > 0 {
		inTarget, err = s.repo.IsThreadParticipant(txCtx, targetThreadID, actor.AgentID)
		if err != nil {
			return AttachDeckResult{}, err
		}
		inOrigin, err = s.repo.IsThreadParticipant(txCtx, info.OriginThread.ID, actor.AgentID)
		if err != nil {
			return AttachDeckResult{}, err
		}
		inAnyAttached, err = s.repo.IsAgentParticipantInAnyThread(txCtx, actor.AgentID, info.AttachedThreadIDs)
		if err != nil {
			return AttachDeckResult{}, err
		}
		isOriginCreator = info.OriginThread.CreatedBy == actor.AgentID
	}

	if ref := domain.CanAttachDeck(domain.AttachDeckInput{
		Actor:                      actor,
		OriginThread:               info.OriginThread,
		TargetThread:               targetPol,
		DeckArchived:               info.ArchivedAt != nil,
		DeckAudience:               info.Audience,
		ConfirmAgentsInHumanThread: opts.Confirm,
		PromoteAudience:            requestedAudience,
		ActorInOriginScope:         inOriginScope,
		ActorInTargetScope:         inTargetScope,
		ActorInOrigin:              inOrigin,
		ActorInAnyAttached:         inAnyAttached,
		ActorInTarget:              inTarget,
		ActorIsOriginCreator:       isOriginCreator,
	}); ref != nil {
		return AttachDeckResult{}, ref
	}

	effectiveAudience := info.Audience
	if effectiveAudience == "" {
		effectiveAudience = "human"
	}
	if requestedAudience == "human" && effectiveAudience != "human" {
		if _, err := s.repo.UpdateDeckAudience(txCtx, deckID, "human"); err != nil {
			return AttachDeckResult{}, err
		}
		effectiveAudience = "human"
	}

	var (
		actorAgentID   *int64
		actorSessionID *int64
		whoName        = actor.Handle()
		par            = "agent"
	)
	if actor.Kind == domain.ActorOperator {
		par = "humain"
		if actor.UserLogin != "" {
			whoName = actor.UserLogin
		}
		aid, err := s.repo.EnsureHumanAgent(txCtx, actor.UserID, actor.UserLogin, now)
		if err != nil {
			return AttachDeckResult{}, err
		}
		actorAgentID = &aid
	} else if actor.Kind == domain.ActorSession && actor.AgentID > 0 {
		aid := actor.AgentID
		actorAgentID = &aid
		if actor.SessionID > 0 {
			sid := actor.SessionID
			actorSessionID = &sid
		}
	}

	effectiveMode := domain.EffectiveDeckAccessMode(false, accessMode, info.OriginThread.HasActiveGateway)
	inserted, err := s.repo.AttachDeckToThread(txCtx, domain.DeckThreadLink{
		DeckID:            deckID,
		ThreadID:          targetThreadID,
		IsOrigin:          false,
		AccessMode:        accessMode,
		AttachedAt:        now,
		AttachedByAgent:   actorAgentID,
		AttachedBySession: actorSessionID,
	})
	if err != nil {
		return AttachDeckResult{}, err
	}

	var msgID int64
	if inserted {
		targetSummary, err := s.repo.GetThreadSummary(txCtx, targetThreadID)
		if err != nil {
			return AttachDeckResult{}, err
		}
		eventData := map[string]any{
			"action":                "attach",
			"document":              deckID,
			"titre":                 info.Title,
			"fil":                   targetThreadID,
			"origin_thread_id":      info.OriginThread.ID,
			"access_mode":           accessMode,
			"effective_access_mode": effectiveMode,
			"qui":                   whoName,
			"par":                   par,
			"travail":               true,
		}
		content := fmt.Sprintf("%s attached document #%d %q (origin: thread #%d)", whoName, deckID, info.Title, info.OriginThread.ID)
		if effectiveMode == domain.DeckAccessModeRead {
			content += " [read-only]"
		}
		msgID, err = s.repo.AppendThreadSystemMessage(
			txCtx, targetSummary, actorAgentID, actorSessionID, content, "document", eventData, now,
		)
		if err != nil {
			return AttachDeckResult{}, err
		}
	} else if existing, gErr := s.repo.GetDeckThreadLink(txCtx, deckID, targetThreadID); gErr == nil {
		accessMode = existing.AccessMode
		effectiveMode = domain.EffectiveDeckAccessMode(existing.IsOrigin, existing.AccessMode, info.OriginThread.HasActiveGateway)
	}

	return AttachDeckResult{
		DeckID:              deckID,
		Title:               info.Title,
		OriginThreadID:      info.OriginThread.ID,
		TargetThreadID:      targetThreadID,
		AccessMode:          accessMode,
		EffectiveAccessMode: effectiveMode,
		Audience:            effectiveAudience,
		AlreadyAttached:     !inserted,
		MessageID:           msgID,
	}, nil
}

// DetachDeck detaches a document from targetThreadID. The origin thread can
// never be detached (archive instead).
func (s *ContentService) DetachDeck(ctx context.Context, actor domain.Actor, targetThreadID, rawDocID int64) (DetachDeckResult, error) {
	now := s.clock.Now().UTC()
	var res DetachDeckResult
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		targetPol, err := s.repo.GetThreadDeckPolicy(txCtx, targetThreadID, now)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(apiv3.CodeNotFound, "Thread not found.", "Verify the thread ID.")
			}
			return err
		}
		deckID, err := s.resolveDeckIDForThread(txCtx, targetThreadID, rawDocID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(apiv3.CodeNotFound, "Document is not attached to this thread.", "Verify the thread and document IDs.")
			}
			return err
		}
		info, err := s.repo.GetDeckPolicyInfo(txCtx, deckID, now)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(apiv3.CodeNotFound, "Document not found.", "Verify the document ID.")
			}
			return err
		}

		inTargetScope, err := s.actorInThreadPolicyScope(txCtx, actor, targetPol)
		if err != nil {
			return err
		}
		inOriginScope, err := s.actorInThreadPolicyScope(txCtx, actor, info.OriginThread)
		if err != nil {
			return err
		}

		link, err := s.repo.GetDeckThreadLink(txCtx, deckID, targetThreadID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(apiv3.CodeNotFound, "Document is not attached to this thread.", "Verify the thread and document IDs.")
			}
			return err
		}

		var (
			inOrigin        bool
			inTarget        bool
			isOriginCreator bool
		)
		if actor.Kind == domain.ActorSession && actor.AgentID > 0 {
			inTarget, err = s.repo.IsThreadParticipant(txCtx, targetThreadID, actor.AgentID)
			if err != nil {
				return err
			}
			inOrigin, err = s.repo.IsThreadParticipant(txCtx, info.OriginThread.ID, actor.AgentID)
			if err != nil {
				return err
			}
			isOriginCreator = info.OriginThread.CreatedBy == actor.AgentID
		}

		if ref := domain.CanDetachDeck(domain.DetachDeckInput{
			Actor:                actor,
			OriginThread:         info.OriginThread,
			TargetThread:         targetPol,
			TargetIsOrigin:       link.IsOrigin,
			ActorInOriginScope:   inOriginScope,
			ActorInTargetScope:   inTargetScope,
			ActorInOrigin:        inOrigin,
			ActorInTarget:        inTarget,
			ActorIsOriginCreator: isOriginCreator,
		}); ref != nil {
			return ref
		}

		removed, err := s.repo.DetachDeckFromThread(txCtx, deckID, targetThreadID)
		if err != nil {
			return err
		}
		if !removed {
			return domain.NotFound(apiv3.CodeNotFound, "Document is not attached to this thread.", "Verify the thread and document IDs.")
		}

		var (
			actorAgentID   *int64
			actorSessionID *int64
			whoName        = actor.Handle()
			par            = "agent"
		)
		if actor.Kind == domain.ActorOperator {
			par = "humain"
			if actor.UserLogin != "" {
				whoName = actor.UserLogin
			}
			aid, err := s.repo.EnsureHumanAgent(txCtx, actor.UserID, actor.UserLogin, now)
			if err != nil {
				return err
			}
			actorAgentID = &aid
		} else if actor.Kind == domain.ActorSession && actor.AgentID > 0 {
			aid := actor.AgentID
			actorAgentID = &aid
			if actor.SessionID > 0 {
				sid := actor.SessionID
				actorSessionID = &sid
			}
		}

		targetSummary, err := s.repo.GetThreadSummary(txCtx, targetThreadID)
		if err != nil {
			return err
		}
		eventData := map[string]any{
			"action":           "detach",
			"document":         deckID,
			"titre":            info.Title,
			"fil":              targetThreadID,
			"origin_thread_id": info.OriginThread.ID,
			"qui":              whoName,
			"par":              par,
			"travail":          true,
		}
		content := fmt.Sprintf("%s detached document #%d %q from this thread", whoName, deckID, info.Title)
		msgID, err := s.repo.AppendThreadSystemMessage(
			txCtx, targetSummary, actorAgentID, actorSessionID, content, "document", eventData, now,
		)
		if err != nil {
			return err
		}

		res = DetachDeckResult{
			DeckID:         deckID,
			Title:          info.Title,
			OriginThreadID: info.OriginThread.ID,
			TargetThreadID: targetThreadID,
			MessageID:      msgID,
		}
		return nil
	})
	if err != nil {
		return DetachDeckResult{}, err
	}
	return res, nil
}

// ResolveDeckIDInThread resolves rawDocID (decks.id or legacy documents.id)
// within the context of threadID, preferring a deck actually attached to threadID.
func (s *ContentService) ResolveDeckIDInThread(ctx context.Context, actor domain.Actor, threadID, rawDocID int64) (int64, error) {
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return 0, err
	}
	deckID, err := s.resolveDeckIDForThread(ctx, threadID, rawDocID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return 0, domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the deck ID.")
		}
		return 0, err
	}
	return deckID, nil
}

func (s *ContentService) resolveDeckIDForThread(ctx context.Context, threadID, rawDocID int64) (int64, error) {
	if _, err := s.repo.GetDeckThreadLink(ctx, rawDocID, threadID); err == nil {
		return rawDocID, nil
	} else if !errors.Is(err, domain.ErrNotFound) {
		return 0, err
	}
	resolved, err := s.repo.ResolveLegacyDocumentDeckID(ctx, rawDocID)
	if err != nil {
		return 0, err
	}
	if _, err := s.repo.GetDeckThreadLink(ctx, resolved, threadID); err != nil {
		return 0, err
	}
	return resolved, nil
}

// ListDeckThreads lists the threads attached to a deck, filtered according to
// the caller's role (origin thread participants and operators see all links;
// attached-thread sessions see only the origin and their own thread).
func (s *ContentService) ListDeckThreads(ctx context.Context, actor domain.Actor, threadID, rawDocID int64) ([]domain.DeckThreadLink, error) {
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return nil, err
	}
	deckID, err := s.resolveDeckIDForThread(ctx, threadID, rawDocID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the deck ID.")
		}
		return nil, err
	}
	curLink, err := s.repo.GetDeckThreadLink(ctx, deckID, threadID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the deck ID.")
		}
		return nil, err
	}
	links, err := s.repo.ListDeckThreads(ctx, deckID)
	if err != nil {
		return nil, err
	}
	candidateTIDs := make([]int64, 0, len(links))
	for _, l := range links {
		candidateTIDs = append(candidateTIDs, l.ThreadID)
	}
	readable, err := s.FilterReadableThreadIDs(ctx, actor, threadID, candidateTIDs)
	if err != nil {
		return nil, err
	}
	return filterDeckThreadsForActor(actor, threadID, curLink.IsOrigin, links, readable), nil
}

// SetDeckAccessModeResult summarizes changing an attached thread's access mode.
type SetDeckAccessModeResult struct {
	DeckID              int64
	Title               string
	OriginThreadID      int64
	TargetThreadID      int64
	AccessMode          string
	EffectiveAccessMode string
	Changed             bool
	MessageID           int64
}

// SetDeckAttachmentAccessMode changes the access_mode ("edit" or "read") of an
// existing non-origin attachment. Only actors allowed to edit from the origin
// thread (or human operators in scope) may perform this action.
func (s *ContentService) SetDeckAttachmentAccessMode(ctx context.Context, actor domain.Actor, pathThreadID, rawDocID, targetThreadID int64, accessModeRaw string) (SetDeckAccessModeResult, error) {
	accessMode, ref := domain.NormalizeDeckAccessMode(accessModeRaw)
	if ref != nil {
		return SetDeckAccessModeResult{}, ref
	}
	if _, err := s.requireThreadReadable(ctx, actor, pathThreadID); err != nil {
		return SetDeckAccessModeResult{}, err
	}
	now := s.clock.Now().UTC()
	var res SetDeckAccessModeResult
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		deckID, err := s.resolveDeckIDForThread(txCtx, pathThreadID, rawDocID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(apiv3.CodeNotFound, "Document not found.", "Verify the document ID.")
			}
			return err
		}
		info, err := s.repo.GetDeckPolicyInfo(txCtx, deckID, now)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(apiv3.CodeNotFound, "Document not found.", "Verify the document ID.")
			}
			return err
		}
		link, err := s.repo.GetDeckThreadLinkForUpdate(txCtx, deckID, targetThreadID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(apiv3.CodeNotFound, "Document is not attached to this thread.", "Verify the target thread and document IDs.")
			}
			return err
		}
		targetPol, err := s.repo.GetThreadDeckPolicy(txCtx, targetThreadID, now)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(apiv3.CodeNotFound, "Thread not found.", "Verify the target thread ID.")
			}
			return err
		}
		inOriginScope, err := s.actorInThreadPolicyScope(txCtx, actor, info.OriginThread)
		if err != nil {
			return err
		}
		var (
			inOrigin        bool
			isOriginCreator bool
			canEditDeck     bool
		)
		if actor.Kind == domain.ActorOperator {
			canEditDeck = true
		} else if actor.Kind == domain.ActorSession && actor.AgentID > 0 {
			inOrigin, err = s.repo.IsThreadParticipant(txCtx, info.OriginThread.ID, actor.AgentID)
			if err != nil {
				return err
			}
			isOriginCreator = info.OriginThread.CreatedBy == actor.AgentID
			canEditDeck = s.CanEditDeck(txCtx, actor, info.OwnerAgent) == nil
		}
		if ref := domain.CanChangeDeckAttachmentAccessMode(domain.ChangeDeckAccessModeInput{
			Actor:                        actor,
			OriginThread:                 info.OriginThread,
			TargetIsOrigin:               link.IsOrigin,
			TargetThreadHasActiveGateway: targetPol.HasActiveGateway,
			NewAccessMode:                accessMode,
			DeckArchived:                 info.ArchivedAt != nil,
			ActorInOriginScope:           inOriginScope,
			ActorInOrigin:                inOrigin,
			ActorIsOriginCreator:         isOriginCreator,
			ActorCanEditDeck:             canEditDeck,
		}); ref != nil {
			return ref
		}

		changed, err := s.repo.UpdateDeckThreadAccessMode(txCtx, deckID, targetThreadID, accessMode)
		if err != nil {
			return err
		}
		effectiveMode := domain.EffectiveDeckAccessMode(false, accessMode, info.OriginThread.HasActiveGateway)

		var msgID int64
		if changed {
			var (
				actorAgentID   *int64
				actorSessionID *int64
				whoName        = actor.Handle()
				par            = "agent"
			)
			if actor.Kind == domain.ActorOperator {
				par = "humain"
				if actor.UserLogin != "" {
					whoName = actor.UserLogin
				}
				aid, err := s.repo.EnsureHumanAgent(txCtx, actor.UserID, actor.UserLogin, now)
				if err != nil {
					return err
				}
				actorAgentID = &aid
			} else if actor.Kind == domain.ActorSession && actor.AgentID > 0 {
				aid := actor.AgentID
				actorAgentID = &aid
				if actor.SessionID > 0 {
					sid := actor.SessionID
					actorSessionID = &sid
				}
			}
			targetSummary, err := s.repo.GetThreadSummary(txCtx, targetThreadID)
			if err != nil {
				return err
			}
			eventData := map[string]any{
				"action":                "access_mode",
				"document":              deckID,
				"titre":                 info.Title,
				"fil":                   targetThreadID,
				"origin_thread_id":      info.OriginThread.ID,
				"access_mode":           accessMode,
				"effective_access_mode": effectiveMode,
				"qui":                   whoName,
				"par":                   par,
				"travail":               true,
			}
			content := fmt.Sprintf("%s changed access mode on document #%d %q to %s", whoName, deckID, info.Title, accessMode)
			msgID, err = s.repo.AppendThreadSystemMessage(
				txCtx, targetSummary, actorAgentID, actorSessionID, content, "document", eventData, now,
			)
			if err != nil {
				return err
			}
		}

		res = SetDeckAccessModeResult{
			DeckID:              deckID,
			Title:               info.Title,
			OriginThreadID:      info.OriginThread.ID,
			TargetThreadID:      targetThreadID,
			AccessMode:          accessMode,
			EffectiveAccessMode: effectiveMode,
			Changed:             changed,
			MessageID:           msgID,
		}
		return nil
	})
	if err != nil {
		return SetDeckAccessModeResult{}, err
	}
	return res, nil
}

// CheckDeckEditableInThread checks write permissions for a deck in threadID
// without loading blocks or remarks.
func (s *ContentService) CheckDeckEditableInThread(ctx context.Context, actor domain.Actor, threadID, rawDocID int64) error {
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return err
	}
	return s.checkDeckEditableInThreadTx(ctx, actor, threadID, rawDocID, false)
}

func (s *ContentService) checkDeckEditableInThreadTx(ctx context.Context, actor domain.Actor, threadID, rawDocID int64, forUpdate bool) error {
	deckID, err := s.resolveDeckIDForThread(ctx, threadID, rawDocID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the deck ID.")
		}
		return err
	}
	var link domain.DeckThreadLink
	if forUpdate {
		link, err = s.repo.GetDeckThreadLinkForUpdate(ctx, deckID, threadID)
	} else {
		link, err = s.repo.GetDeckThreadLinkForShare(ctx, deckID, threadID)
	}
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the deck ID.")
		}
		return err
	}
	info, err := s.repo.GetDeckPolicyInfo(ctx, deckID, s.clock.Now().UTC())
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the deck ID.")
		}
		return err
	}
	if err := s.CanEditDeck(ctx, actor, info.OwnerAgent); err != nil {
		return err
	}
	if ref := domain.CanEditAttachedDeck(domain.EditAttachedDeckInput{
		IsOrigin:               link.IsOrigin,
		AccessMode:             link.AccessMode,
		OriginHasActiveGateway: info.OriginThread.HasActiveGateway,
		OriginThreadID:         info.OriginThread.ID,
	}); ref != nil {
		return ref
	}
	return nil
}

// ThreadHasActiveGateway reports whether threadID currently has an active guest gateway.
func (s *ContentService) ThreadHasActiveGateway(ctx context.Context, threadID int64) (bool, error) {
	pol, err := s.repo.GetThreadDeckPolicy(ctx, threadID, s.clock.Now().UTC())
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	return pol.HasActiveGateway, nil
}

// ListVisibleDeckThreadsBulk returns visible thread attachments for each deck ID.
func (s *ContentService) ListVisibleDeckThreadsBulk(ctx context.Context, userID int64, deckIDs []int64) (map[int64][]domain.DeckThreadLink, error) {
	return s.repo.ListVisibleDeckThreadsBulk(ctx, userID, deckIDs)
}

// FilterReadableThreadIDs returns the subset of threadIDs (always including
// currentThreadID when positive) that actor is allowed to view.
func (s *ContentService) FilterReadableThreadIDs(ctx context.Context, actor domain.Actor, currentThreadID int64, threadIDs []int64) (map[int64]bool, error) {
	out := make(map[int64]bool, len(threadIDs)+1)
	if currentThreadID > 0 {
		out[currentThreadID] = true
	}
	seen := make(map[int64]bool, len(threadIDs)+1)
	if currentThreadID > 0 {
		seen[currentThreadID] = true
	}
	for _, tid := range threadIDs {
		if tid <= 0 || seen[tid] {
			continue
		}
		seen[tid] = true
		ok, err := s.isThreadVisibleToActor(ctx, actor, tid)
		if err != nil {
			return nil, err
		}
		if ok {
			out[tid] = true
		}
	}
	return out, nil
}

func (s *ContentService) isThreadVisibleToActor(ctx context.Context, actor domain.Actor, targetThreadID int64) (bool, error) {
	if s.threadReadChecker != nil {
		return s.threadReadChecker(ctx, actor, targetThreadID)
	}
	if actor.Kind == domain.ActorOperator {
		if actor.UserID <= 0 {
			return false, nil
		}
		return s.repo.IsUserThreadMember(ctx, targetThreadID, actor.UserID)
	}
	if actor.Kind == domain.ActorSession {
		th, err := s.repo.GetThreadSummary(ctx, targetThreadID)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return false, nil
			}
			return false, err
		}
		var admitted bool
		switch th.Scope {
		case domain.ThreadScopePersonal:
			admitted = th.OwnerUserID != nil && actor.UserID > 0 && *th.OwnerUserID == actor.UserID
		case domain.ThreadScopeTeam:
			if th.TeamID != nil && *th.TeamID > 0 && actor.AgentID > 0 {
				var sidPtr *int64
				if actor.SessionID > 0 {
					sid := actor.SessionID
					sidPtr = &sid
				}
				scoped, err := s.repo.HasSessionTeamThreadScope(ctx, th.ID, *th.TeamID, actor.AgentID, sidPtr)
				if err != nil {
					return false, err
				}
				admitted = scoped
			}
		}
		if !admitted {
			return false, nil
		}
		isPart, err := s.repo.IsThreadParticipant(ctx, th.ID, actor.AgentID)
		if err != nil {
			return false, err
		}
		if isPart {
			return true, nil
		}
		if th.Scope == domain.ThreadScopeTeam && th.TeamVisibility == "participants" {
			return false, nil
		}
		return th.Access == domain.ThreadAccessFree, nil
	}
	return false, nil
}
