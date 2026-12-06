package app

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base32"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"sync"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
	"agora/shared/apiv3"
)

const gatewayCodeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// ContentService implements use cases for documents, attachments, review decks,
// guest gateways, and AEAD-encrypted secrets.
type ContentService struct {
	tx             ports.TxManager
	repo           ports.ContentRepository
	objects        ports.ObjectStore
	clock          ports.Clock
	secretKeys     domain.SecretKeyRing
	pendingCodesMu sync.RWMutex
	pendingCodes   map[int64]string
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
	Name               string
	ContentType        string
	Data               []byte
	SkipCarrierMessage bool
}

// CreateDeckInput carries parameters for creating a review deck.
type CreateDeckInput struct {
	Title    string
	Nature   string
	Audience string
	State    string
	Choices  []domain.DeckChoice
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
}

// CreateGatewayResult pairs the created gateway record with its one-time code.
type CreateGatewayResult struct {
	Gateway domain.GatewayRecord
	Code    string
}

// GuestView holds the isolated thread projection returned to a guest gateway.
type GuestView struct {
	Gateway   domain.GatewayRecord
	Thread    domain.ThreadSummary
	Messages  []domain.GatewayMessage
	Documents []domain.Document
	LastID    int64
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
		if err := s.CanEditDeck(txCtx, actor, cur.CreatedBy); err != nil {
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
	if len(in.Data) == 0 {
		return domain.Attachment{}, domain.InvalidInput(
			apiv3.CodeEmptyAttachment,
			"Attachment body cannot be empty.",
			"Provide non-empty file content.",
		)
	}
	if int64(len(in.Data)) > apiv3.AttachmentMaxBytes {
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
	contentType := domain.NormalizeAttachmentContentType(in.ContentType)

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
	meta, err := s.objects.Put(ctx, objectKey, contentType, int64(len(in.Data)), bytes.NewReader(in.Data))
	if err != nil {
		return domain.Attachment{}, fmt.Errorf("store attachment object: %w", err)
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

// DownloadAttachment returns the attachment metadata and an open stream from ObjectStore.
func (s *ContentService) DownloadAttachment(ctx context.Context, actor domain.Actor, threadID, attID int64) (domain.Attachment, io.ReadCloser, error) {
	if s.objects == nil {
		return domain.Attachment{}, nil, fmt.Errorf("object store is not configured")
	}
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return domain.Attachment{}, nil, err
	}
	att, err := s.repo.GetAttachment(ctx, threadID, attID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Attachment{}, nil, domain.NotFound(apiv3.CodeAttachmentMissing, "Attachment not found.", "Verify the attachment ID.")
		}
		return domain.Attachment{}, nil, err
	}
	rc, _, err := s.objects.Get(ctx, att.ObjectKey)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Attachment{}, nil, domain.NotFound(apiv3.CodeAttachmentMissing, "Attachment object is missing from storage.", "Re-upload the attachment.")
		}
		return domain.Attachment{}, nil, fmt.Errorf("read attachment object: %w", err)
	}
	return att, rc, nil
}

// DownloadAttachmentByToken streams an attachment after the HTTP layer has
// verified a short-lived HMAC token bound to (threadID, attID).
func (s *ContentService) DownloadAttachmentByToken(ctx context.Context, threadID, attID int64) (domain.Attachment, io.ReadCloser, error) {
	if s.objects == nil {
		return domain.Attachment{}, nil, fmt.Errorf("object store is not configured")
	}
	att, err := s.repo.GetAttachment(ctx, threadID, attID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Attachment{}, nil, domain.NotFound(apiv3.CodeAttachmentMissing, "Attachment not found.", "Verify the attachment ID.")
		}
		return domain.Attachment{}, nil, err
	}
	rc, _, err := s.objects.Get(ctx, att.ObjectKey)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Attachment{}, nil, domain.NotFound(apiv3.CodeAttachmentMissing, "Attachment object is missing from storage.", "Re-upload the attachment.")
		}
		return domain.Attachment{}, nil, fmt.Errorf("read attachment object: %w", err)
	}
	return att, rc, nil
}

// --- Review Decks, Blocks, Remarks & Proposals ---

// CreateDeck creates a new review deck inside threadID.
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
	nature := strings.ToLower(strings.TrimSpace(in.Nature))
	if nature == "" {
		nature = "decide"
	}
	if nature != "decide" && nature != "read" {
		return domain.Deck{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Unsupported deck nature.",
			"Use 'decide' or 'read'.",
			apiv3.FieldProblem{Name: "nature", Problem: "must be decide or read"},
		)
	}
	state, ref := domain.NormalizeDeckState(in.State, audience)
	if ref != nil {
		return domain.Deck{}, ref
	}
	choices, ref := domain.ValidateDeckChoices(in.Choices)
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
			Nature:         nature,
			Choices:        choices,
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

// ListDecks returns review decks belonging to threadID.
func (s *ContentService) ListDecks(ctx context.Context, actor domain.Actor, threadID int64, includeArchived bool, limit int) ([]domain.Deck, error) {
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return nil, err
	}
	return s.repo.ListDecks(ctx, threadID, includeArchived, clampLimit(limit))
}

// GetDeck returns a review deck with its ordered blocks, remarks, and proposals.
func (s *ContentService) GetDeck(ctx context.Context, actor domain.Actor, threadID, deckID int64, includeArchived bool) (domain.Deck, error) {
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return domain.Deck{}, err
	}
	deck, err := s.repo.GetDeck(ctx, threadID, deckID, includeArchived)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Deck{}, domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the deck ID.")
		}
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
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Deck{}, nil, domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the deck ID.")
		}
		return domain.Deck{}, nil, err
	}
	return deck, rounds, nil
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
		cur, err := s.repo.GetDeck(txCtx, threadID, deckID, true)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the deck ID.")
			}
			return err
		}
		if err := s.CanEditDeck(txCtx, actor, cur.OwnerAgent); err != nil {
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

	now := s.clock.Now().UTC()
	var created domain.Block
	err = s.tx.WithinTx(ctx, func(txCtx context.Context) error {
		deck, err := s.repo.GetDeck(txCtx, threadID, deckID, true)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				return domain.NotFound(apiv3.CodeNotFound, "Deck not found.", "Verify the deck ID.")
			}
			return err
		}
		if deck.ArchivedAt != nil {
			return domain.Conflict(apiv3.CodeDocumentArchived, "Cannot add a block to an archived deck.", "Restore the deck first.")
		}
		if err := s.CanEditDeck(txCtx, actor, deck.OwnerAgent); err != nil {
			return err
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
		if in.After != nil {
			if *in.After < 0 {
				return domain.InvalidInput(
					apiv3.CodeInvalidField,
					"Block 'after' reference must be 0 or a positive block ID.",
					"Pass 0 to insert at the top, or an existing block ID.",
					apiv3.FieldProblem{Name: "after", Problem: "must be >= 0"},
				)
			}
			if *in.After == 0 {
				targetPos = 1
			} else {
				anchor, err := s.repo.GetBlock(txCtx, threadID, *in.After)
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
				targetPos = anchor.Position + 1
			}
		}
		b, err := s.repo.CreateBlock(txCtx, domain.Block{
			DeckID:         deckID,
			ThreadID:       threadID,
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
		created = b
		return nil
	})
	if err != nil {
		return domain.Block{}, err
	}
	return created, nil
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
	if _, err := s.repo.GetThreadSummary(ctx, threadID); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Block{}, domain.NotFound(apiv3.CodeNotFound, "Thread not found.", "Verify the thread ID.")
		}
		return domain.Block{}, err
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
	err := s.tx.WithinTx(ctx, func(txCtx context.Context) error {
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
		if blk.ArchivedAt != nil {
			return domain.Conflict(apiv3.CodeBlockArchived, "Cannot set verdict on an archived block.", "Restore the block first.")
		}
		if statusPtr != nil {
			deck, err := s.repo.GetDeck(txCtx, threadID, blk.DeckID, true)
			if err != nil {
				return err
			}
			if len(deck.Choices) > 0 && *statusPtr != "to_review" {
				allowed := false
				for _, c := range deck.Choices {
					if c.Key == *statusPtr || domain.NormalizeDeckChoiceKey(c.Key) == *statusPtr {
						allowed = true
						break
					}
				}
				if !allowed {
					return domain.InvalidInput(
						apiv3.CodeInvalidField,
						fmt.Sprintf("Verdict %q is not among this deck's choices.", *statusPtr),
						"Pick one of the deck's configured choice keys.",
						apiv3.FieldProblem{Name: "status", Problem: "unknown choice key"},
					)
				}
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
	if len(body) < domain.RemarkBodyMinLen || len(body) > domain.RemarkBodyMaxLen {
		return domain.BlockRemark{}, domain.InvalidInput(
			apiv3.CodeInvalidField,
			"Remark body must be between 1 and 4,000 characters.",
			"Provide a non-empty remark up to 4,000 characters.",
			apiv3.FieldProblem{Name: "body", Problem: "must be between 1 and 4000 characters"},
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
			AnchorVersion: in.AnchorVersion,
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

// ListBlockProposals returns proposals attached to a block.
func (s *ContentService) ListBlockProposals(ctx context.Context, actor domain.Actor, threadID, blockID int64) ([]domain.BlockProposal, error) {
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return nil, err
	}
	return s.repo.ListBlockProposals(ctx, threadID, blockID)
}

// --- Guest Gateways ---

// CreateGateway issues a new code-based guest gateway scoped strictly to threadID.
func (s *ContentService) CreateGateway(ctx context.Context, actor domain.Actor, threadID int64, in CreateGatewayInput) (CreateGatewayResult, error) {
	if actor.Kind != domain.ActorOperator && !actor.CanAdmin() {
		return CreateGatewayResult{}, domain.Forbidden(
			apiv3.CodeNotOperator,
			"Only an operator can create a guest gateway.",
			"Authenticate as an operator to issue a guest gateway.",
		)
	}
	name, ref := domain.ValidateGatewayName(in.Name)
	if ref != nil {
		return CreateGatewayResult{}, ref
	}
	dur := domain.GatewayDefaultDuration
	if in.DurationHours > 0 {
		dur = time.Duration(in.DurationHours) * time.Hour
	}
	if dur > domain.GatewayMaxDuration {
		dur = domain.GatewayMaxDuration
	}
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

// ListGateways lists all gateways created on threadID.
func (s *ContentService) ListGateways(ctx context.Context, actor domain.Actor, threadID int64) ([]domain.GatewayRecord, error) {
	if actor.Kind != domain.ActorOperator && !actor.CanAdmin() {
		return nil, domain.Forbidden(
			apiv3.CodeNotOperator,
			"Only an operator can list guest gateways.",
			"Authenticate as an operator.",
		)
	}
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return nil, err
	}
	return s.repo.ListGateways(ctx, threadID)
}

// RevokeGateway immediately revokes a guest gateway.
func (s *ContentService) RevokeGateway(ctx context.Context, actor domain.Actor, threadID, gwID int64) (domain.GatewayRecord, error) {
	if actor.Kind != domain.ActorOperator && !actor.CanAdmin() {
		return domain.GatewayRecord{}, domain.Forbidden(
			apiv3.CodeNotOperator,
			"Only an operator can revoke a guest gateway.",
			"Authenticate as an operator.",
		)
	}
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return domain.GatewayRecord{}, err
	}
	now := s.clock.Now().UTC()
	gw, err := s.repo.RevokeGateway(ctx, threadID, gwID, actor.UserLogin, now)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.GatewayRecord{}, domain.NotFound(apiv3.CodeNotFound, "Gateway not found.", "Verify the gateway ID.")
		}
		return domain.GatewayRecord{}, err
	}
	s.pendingCodesMu.Lock()
	delete(s.pendingCodes, gw.ID)
	s.pendingCodesMu.Unlock()
	return gw, nil
}

// ExtendGateway extends the expiration of an active (non-revoked) guest gateway.
func (s *ContentService) ExtendGateway(ctx context.Context, actor domain.Actor, threadID, gwID int64, durationHours int) (domain.GatewayRecord, error) {
	if actor.Kind != domain.ActorOperator && !actor.CanAdmin() {
		return domain.GatewayRecord{}, domain.Forbidden(
			apiv3.CodeNotOperator,
			"Only an operator can extend a guest gateway.",
			"Authenticate as an operator.",
		)
	}
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return domain.GatewayRecord{}, err
	}
	dur := domain.GatewayDefaultDuration
	if durationHours > 0 {
		dur = time.Duration(durationHours) * time.Hour
	}
	if dur > domain.GatewayMaxDuration {
		dur = domain.GatewayMaxDuration
	}
	now := s.clock.Now().UTC()
	gw, err := s.repo.ExtendGateway(ctx, threadID, gwID, now.Add(dur))
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.GatewayRecord{}, domain.NotFound(apiv3.CodeNotFound, "Gateway not found or already revoked.", "Verify the gateway ID.")
		}
		return domain.GatewayRecord{}, err
	}
	return gw, nil
}

// RearmGateway issues a fresh one-time activation code for an existing guest gateway,
// invalidating any previous code or guest bearer token.
func (s *ContentService) RearmGateway(ctx context.Context, actor domain.Actor, threadID, gwID int64, durationHours int) (CreateGatewayResult, error) {
	if actor.Kind != domain.ActorOperator && !actor.CanAdmin() {
		return CreateGatewayResult{}, domain.Forbidden(
			apiv3.CodeNotOperator,
			"Only an operator can rearm a guest gateway.",
			"Authenticate as an operator.",
		)
	}
	if _, err := s.requireThreadReadable(ctx, actor, threadID); err != nil {
		return CreateGatewayResult{}, err
	}
	dur := domain.GatewayDefaultDuration
	if durationHours > 0 {
		dur = time.Duration(durationHours) * time.Hour
	}
	if dur > domain.GatewayMaxDuration {
		dur = domain.GatewayMaxDuration
	}
	rawCode, err := randomFromAlphabet(gatewayCodeAlphabet, 20)
	if err != nil {
		return CreateGatewayResult{}, err
	}
	formattedCode := "agp-" + strings.ToLower(rawCode)
	codeHash := SHA256Hex(formattedCode)
	now := s.clock.Now().UTC()

	gw, err := s.repo.RearmGateway(ctx, threadID, gwID, codeHash, now.Add(dur))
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
	}, nil
}

// ActivateGateway exchanges a one-time short code for an X-Agora-Passerelle bearer token.
func (s *ContentService) ActivateGateway(ctx context.Context, rawCode string) (ActivateGatewayResult, error) {
	trimmed := strings.TrimSpace(rawCode)
	normalized := domain.NormalizeGatewayCode(trimmed)
	if trimmed == "" || normalized == "" {
		return ActivateGatewayResult{}, domain.InvalidInput(
			apiv3.CodeMalformedCode,
			"Activation code is required.",
			"Provide the gateway activation code.",
			apiv3.FieldProblem{Name: "code", Problem: "must not be empty"},
		)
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
				return domain.Unauthorized(
					apiv3.CodeUnknownCode,
					"Gateway activation code is not recognized.",
					"Verify the code or ask the operator for a new invitation.",
				)
			}
			return err
		}
		if rec.RevokedAt != nil {
			return domain.Unauthorized(
				apiv3.CodeTokenRevoked,
				"This gateway invitation has been revoked.",
				"Request a new gateway invitation.",
			)
		}
		if !rec.ExpiresAt.After(now) {
			return domain.Unauthorized(
				apiv3.CodeCodeExpired,
				"This gateway invitation has expired.",
				"Request a new gateway invitation.",
			)
		}
		if rec.ActivatedAt != nil {
			return domain.Conflict(
				apiv3.CodeCodeUsed,
				"This gateway activation code has already been used.",
				"Request a new gateway invitation if you lost your token.",
			)
		}
		activated, err := s.repo.ActivateGateway(txCtx, rec.ID, tokenHash, now)
		if err != nil {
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

// GetGatewayThread returns the isolated thread view for an authenticated guest gateway.
func (s *ContentService) GetGatewayThread(ctx context.Context, actor domain.Actor, afterID int64) (GuestView, error) {
	gw, err := s.requireGatewayActor(ctx, actor)
	if err != nil {
		return GuestView{}, err
	}
	_ = s.repo.TouchGateway(ctx, gw.ID, s.clock.Now().UTC())
	return s.buildGuestView(ctx, gw, afterID)
}

// PostGatewayMessage posts a message into the gateway's single assigned thread.
func (s *ContentService) PostGatewayMessage(ctx context.Context, actor domain.Actor, content string) (int64, domain.GatewayRecord, error) {
	gw, err := s.requireGatewayActor(ctx, actor)
	if err != nil {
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
		id, err := s.repo.AppendThreadMessage(txCtx, thread, "message", &agentID, nil, nil, nil, body, nil, nil, now)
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
	doc, err := s.repo.GetDocument(ctx, gw.ThreadID, docID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Document{}, domain.NotFound(apiv3.CodeNotFound, "Document not found in this thread.", "Verify the document ID.")
		}
		return domain.Document{}, err
	}
	return doc, nil
}

// DepositGatewayDocument allows a guest to deposit a Markdown document in their assigned thread.
func (s *ContentService) DepositGatewayDocument(ctx context.Context, actor domain.Actor, titleRaw, contentRaw string) (domain.Document, error) {
	gw, err := s.requireGatewayActor(ctx, actor)
	if err != nil {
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

func (s *ContentService) buildGuestView(ctx context.Context, gw domain.GatewayRecord, afterID int64) (GuestView, error) {
	thread, err := s.repo.GetThreadSummary(ctx, gw.ThreadID)
	if err != nil {
		return GuestView{}, err
	}
	msgs, err := s.repo.ListGatewayMessages(ctx, gw.ThreadID, gw.SinceMessageID, afterID, apiv3.PageLimitDefault)
	if err != nil {
		return GuestView{}, err
	}
	docs, err := s.repo.ListDocuments(ctx, gw.ThreadID, false, apiv3.PageLimitDefault)
	if err != nil {
		return GuestView{}, err
	}
	var lastID int64
	if len(msgs) > 0 {
		lastID = msgs[len(msgs)-1].ID
	} else if thread.LastMessageID != nil {
		lastID = *thread.LastMessageID
	}
	return GuestView{
		Gateway:   gw,
		Thread:    thread,
		Messages:  msgs,
		Documents: docs,
		LastID:    lastID,
	}, nil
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
	if actor.PlatformAdmin && thread.Scope != domain.ThreadScopePersonal {
		return thread, nil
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
	if actor.Kind == domain.ActorOperator || (actor.Kind == domain.ActorMachine && actor.MachineIsOperator) {
		if actor.UserID <= 0 {
			return domain.ThreadSummary{}, domain.Forbidden(
				apiv3.CodeOutOfScope,
				"You do not have access to this thread.",
				"Verify that the thread belongs to your account or team.",
			)
		}
		ok, err := s.repo.IsUserThreadMember(ctx, threadID, actor.UserID)
		if err != nil {
			return domain.ThreadSummary{}, err
		}
		if !ok {
			return domain.ThreadSummary{}, domain.Forbidden(
				apiv3.CodeOutOfScope,
				"You do not have access to this thread.",
				"Verify that the thread belongs to your account or team.",
			)
		}
		return thread, nil
	}
	if actor.Kind == domain.ActorSession {
		ok, err := s.repo.IsThreadParticipant(ctx, threadID, actor.AgentID)
		if err != nil {
			return domain.ThreadSummary{}, err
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
