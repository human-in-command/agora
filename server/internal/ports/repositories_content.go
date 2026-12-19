package ports

import (
	"context"
	"encoding/json"
	"time"

	"odea/server/internal/domain"
)

// GatewayMessageRow pairs a projected guest gateway message with its system
// event metadata so the service layer can filter other guests' lifecycle lines
// while still advancing the pagination cursor.
type GatewayMessageRow struct {
	Message   domain.GatewayMessage
	Event     string
	EventData map[string]any
}

// DeckReadState is what one human has done with one deck: when they opened it,
// when they filed it, and the comment stored with the filing.
type DeckReadState struct {
	OpenedAt *time.Time
	FiledAt  *time.Time
	Comment  *string
}

// DeckBlockStats aggregates the blocks of one deck for its list row. The awaited
// decisions are not part of it: the handler derives them from the blocks it reads.
type DeckBlockStats struct {
	BlockCount int
	VersionMax int
	MaxUpdated *time.Time
}

// DeckPolicyInfo holds the deck and origin-thread metadata required to evaluate
// multi-thread attachment and detachment rules.
type DeckPolicyInfo struct {
	DeckID            int64
	Title             string
	Audience          string
	ArchivedAt        *time.Time
	OwnerAgent        int64
	OriginThread      domain.ThreadDeckPolicy
	AttachedThreadIDs []int64
}

// ContentRepository manages durable documents, attachments, review decks,
// blocks, remarks, proposals, guest gateways, and encrypted secrets.
type ContentRepository interface {
	// Thread and actor resolution helpers.
	GetThreadSummary(ctx context.Context, threadID int64) (domain.ThreadSummary, error)
	IsThreadParticipant(ctx context.Context, threadID, agentID int64) (bool, error)
	HasSessionTeamThreadScope(ctx context.Context, threadID, teamID, agentID int64, sessionID *int64) (bool, error)
	IsUserThreadMember(ctx context.Context, threadID, userID int64) (bool, error)
	IsAgentParticipantInAnyThread(ctx context.Context, agentID int64, threadIDs []int64) (bool, error)
	GetAgentOwnerUserID(ctx context.Context, agentID int64) (int64, error)
	EnsureHumanAgent(ctx context.Context, userID int64, login string, now time.Time) (int64, error)
	EnsureGuestAgent(ctx context.Context, ownerUserID int64, uniqueName string, now time.Time) (int64, error)
	AddThreadParticipant(ctx context.Context, threadID, agentID int64, sessionID *int64, role string, now time.Time) error
	ListActiveParticipantSessionIDs(ctx context.Context, threadID int64) ([]int64, error)
	AppendThreadMessage(
		ctx context.Context,
		thread domain.ThreadSummary,
		kind string,
		authorAgent *int64,
		authorSession *int64,
		causedByAgent *int64,
		causedBySession *int64,
		content string,
		viewingDoc *int64,
		event *string,
		now time.Time,
	) (int64, error)
	AppendThreadSystemMessage(
		ctx context.Context,
		thread domain.ThreadSummary,
		causedByAgent *int64,
		causedBySession *int64,
		content string,
		event string,
		eventData json.RawMessage,
		now time.Time,
	) (int64, error)
	UpdateMessageEventData(ctx context.Context, messageID int64, eventData json.RawMessage) error

	// Documents.
	CreateDocument(ctx context.Context, doc domain.Document, pinned bool, actorLabel string, now time.Time) (domain.Document, error)
	GetDocument(ctx context.Context, threadID, docID int64) (domain.Document, error)
	ListDocuments(ctx context.Context, threadID int64, includeArchived bool, limit int) ([]domain.Document, error)
	// ListDocumentHeads is ListDocuments without the text of the documents.
	ListDocumentHeads(ctx context.Context, threadID int64, includeArchived bool, limit int) ([]domain.Document, error)
	UpdateDocumentVersion(
		ctx context.Context,
		threadID, docID int64,
		title, content string,
		pinned *bool,
		actorAgentID int64,
		actorSessionID *int64,
		actorLabel string,
		now time.Time,
	) (domain.Document, error)
	// SetDocumentArchived writes the archive markers of one document; a nil
	// timestamp and author restore it.
	SetDocumentArchived(ctx context.Context, threadID, docID int64, archivedAt *time.Time, archivedBy *string) error

	// Deck reading state and the aggregates the deck screens show.
	GetDeckReadState(ctx context.Context, userID, deckID int64) (DeckReadState, bool, error)
	ListDeckReadStates(ctx context.Context, userID int64, deckIDs []int64) (map[int64]DeckReadState, error)
	// RecordDeckVisit marks a deck as seen and opened by one human; it reports
	// whether the deck belongs to that thread at all.
	RecordDeckVisit(ctx context.Context, userID, deckID, threadID int64, now time.Time) (bool, error)
	LoadDeckBlockStats(ctx context.Context, deckIDs []int64) (map[int64]DeckBlockStats, error)
	CountDeckRemarks(ctx context.Context, deckIDs []int64) (map[int64]int, error)
	// SetDeckArchived writes the archive markers of one deck; a nil timestamp and
	// author restore it.
	SetDeckArchived(ctx context.Context, deckID int64, archivedAt *time.Time, archivedBy *string) error

	// Attachments.
	CreateAttachment(ctx context.Context, att domain.Attachment, now time.Time) (domain.Attachment, error)
	GetAttachment(ctx context.Context, threadID, attID int64) (domain.Attachment, error)
	ListAttachments(ctx context.Context, threadID int64, includeArchived bool, limit int) ([]domain.Attachment, error)

	// Review decks, blocks, remarks, and proposals.
	CreateDeck(ctx context.Context, deck domain.Deck, pinned bool, actorLabel string, now time.Time) (domain.Deck, error)
	GetDeck(ctx context.Context, threadID, deckID int64, includeArchived bool) (domain.Deck, error)
	GetDeckForRound(ctx context.Context, threadID, deckID int64, includeArchived bool, round int) (domain.Deck, []domain.DeckRoundSummary, error)
	ListDecks(ctx context.Context, threadID int64, includeArchived bool, limit int) ([]domain.Deck, error)
	AdvanceDeckToNextRound(ctx context.Context, deckID int64) (int, error)
	MarkDeckReady(ctx context.Context, threadID, deckID int64, byAgent int64, bySession *int64, now time.Time) (domain.Deck, int, int, error)
	WithdrawDeckReady(ctx context.Context, threadID, deckID int64) (domain.Deck, int, int, error)
	CreateBlock(ctx context.Context, block domain.Block, now time.Time) (domain.Block, error)
	// RefreshDeckNature sets a deck to decide or to read after the choices its blocks offer.
	RefreshDeckNature(ctx context.Context, deckID int64) error
	GetBlock(ctx context.Context, threadID, blockID int64) (domain.Block, error)
	// GetBlockDetail returns a block with author, enclosing section, remarks and open proposals.
	GetBlockDetail(ctx context.Context, threadID, blockID int64) (domain.Block, error)
	GetRemarkDeckID(ctx context.Context, remarkID int64) (int64, error)
	UpdateBlockStatus(
		ctx context.Context,
		threadID, blockID int64,
		status *string,
		expectedVersion int,
		byAgent int64,
		bySession *int64,
		now time.Time,
	) (domain.Block, error)
	CreateBlockRemark(ctx context.Context, remark domain.BlockRemark, now time.Time) (domain.BlockRemark, error)
	CreateBlockProposal(ctx context.Context, prop domain.BlockProposal, now time.Time) (domain.BlockProposal, error)
	ListBlockProposals(ctx context.Context, threadID, blockID int64) ([]domain.BlockProposal, error)

	// Multi-thread document attachments (deck_threads).
	// SetDeckPinnedForThread writes the pin markers on the deck and on its link to
	// one thread, so a document and the deck backing it never disagree.
	SetDeckPinnedForThread(ctx context.Context, deckID, threadID int64, pinnedAt *time.Time, pinnedBy *string) error
	ResolveDeckID(ctx context.Context, rawID int64) (int64, error)
	ResolveLegacyDocumentDeckID(ctx context.Context, legacyDocID int64) (int64, error)
	GetThreadDeckPolicy(ctx context.Context, threadID int64, now time.Time) (domain.ThreadDeckPolicy, error)
	GetDeckPolicyInfo(ctx context.Context, deckID int64, now time.Time) (DeckPolicyInfo, error)
	AttachDeckToThread(ctx context.Context, link domain.DeckThreadLink) (bool, error)
	UpdateDeckAudience(ctx context.Context, deckID int64, audience string) (bool, error)
	UpdateDeckThreadAccessMode(ctx context.Context, deckID, threadID int64, accessMode string) (bool, error)
	DetachDeckFromThread(ctx context.Context, deckID, threadID int64) (bool, error)
	ListDeckThreads(ctx context.Context, deckID int64) ([]domain.DeckThreadLink, error)
	ListVisibleDeckThreadsBulk(ctx context.Context, userID int64, deckIDs []int64) (map[int64][]domain.DeckThreadLink, error)
	GetDeckThreadLink(ctx context.Context, deckID, threadID int64) (domain.DeckThreadLink, error)
	GetDeckThreadLinkForShare(ctx context.Context, deckID, threadID int64) (domain.DeckThreadLink, error)
	GetDeckThreadLinkForUpdate(ctx context.Context, deckID, threadID int64) (domain.DeckThreadLink, error)

	// Targeted agent breadcrumbs for deck mutations.
	ListAgentThreadSessions(ctx context.Context, threadID, agentID int64) ([]*int64, error)
	DoneSessionChain(ctx context.Context, sessionID int64) ([]domain.SessionChainLink, error)
	InsertDeckBreadcrumb(ctx context.Context, toAgent int64, toSession *int64, threadID int64, fromAgent int64, line string, now time.Time) (int64, error)
	GetAgentName(ctx context.Context, agentID int64) (string, error)

	// Guest gateways.
	CreateGateway(ctx context.Context, gw domain.GatewayRecord, now time.Time) (domain.GatewayRecord, error)
	ListGateways(ctx context.Context, threadID int64) ([]domain.GatewayRecord, error)
	GetGatewayByCodeHash(ctx context.Context, codeHash string) (domain.GatewayRecord, error)
	GetGatewayByID(ctx context.Context, gwID int64) (domain.GatewayRecord, error)
	ActivateGateway(ctx context.Context, gwID int64, tokenHash string, now time.Time) (domain.GatewayRecord, error)
	TouchGateway(ctx context.Context, gwID int64, now time.Time) error
	RevokeGateway(ctx context.Context, threadID, gwID int64, revokedBy string, now time.Time) (domain.GatewayRecord, error)
	ExtendGateway(ctx context.Context, threadID, gwID int64, newExpiresAt time.Time) (domain.GatewayRecord, error)
	RearmGateway(ctx context.Context, threadID, gwID int64, newSalt, newCodeHash string, newExpiresAt time.Time, includeHistory *bool, sinceMessageID *int64) (domain.GatewayRecord, error)

	// Gateway proposals (agent-requested, operator-approved).
	CreateGatewayProposal(ctx context.Context, p domain.GatewayProposal, now time.Time) (domain.GatewayProposal, error)
	// GetGatewayProposal locks the row for the surrounding transaction.
	GetGatewayProposal(ctx context.Context, id int64) (domain.GatewayProposal, error)
	DecideGatewayProposal(ctx context.Context, id int64, state, reason string, gatewayID *int64, decidedBy *int64, now time.Time) error
	ListGatewayMessages(ctx context.Context, threadID int64, sinceMsgID *int64, afterID int64, limit int) ([]GatewayMessageRow, error)
	// ResolveThreadHumanAgentIDs returns the human agent IDs that should receive a gateway ask request on threadID.
	ResolveThreadHumanAgentIDs(ctx context.Context, thread domain.ThreadSummary, now time.Time) ([]int64, error)
	// AppendThreadRequest inserts a structured request message and its recipient statuses.
	AppendThreadRequest(
		ctx context.Context,
		thread domain.ThreadSummary,
		authorAgentID int64,
		content string,
		summary string,
		optionsJSON []byte,
		recommended *int,
		recipientAgentIDs []int64,
		now time.Time,
	) (int64, error)

	// Encrypted secrets.
	CreateSecret(ctx context.Context, rec domain.SecretRecord, env domain.SecretEnvelope, recipientSessionIDs []int64) (domain.SecretRecord, error)
	CreateHumanSecret(ctx context.Context, rec domain.SecretRecord, env domain.SecretEnvelope) (domain.SecretRecord, error)
	GetSecretForRecipient(ctx context.Context, threadID, secretID, sessionID int64) (domain.SecretRecord, domain.SecretEnvelope, *time.Time, error)
	ListHumanSecrets(ctx context.Context, threadID int64, now time.Time, limit int) ([]domain.HumanSecretMeta, error)
	GetHumanSecretForUpdate(ctx context.Context, threadID, secretID int64) (domain.SecretRecord, domain.SecretEnvelope, error)
	ConsumeHumanSecret(ctx context.Context, secretID, userID int64, now time.Time) error
	DestroyHumanSecret(ctx context.Context, secretID, userID int64, now time.Time) error
	MarkSecretReceived(ctx context.Context, secretID, sessionID int64, now time.Time) (bool, error)
	EraseSecret(ctx context.Context, secretID int64, reason string, now time.Time) error

	UIDocumentActionsRepository
	UIDocumentsReadRepository
}
