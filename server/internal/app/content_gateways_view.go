package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"agora/server/internal/domain"
	"agora/shared/apiv3"
)

// Guest gateway view building: documents, guest lines and author hygiene.

// GuestView holds the isolated thread projection returned to a guest gateway.
type GuestView struct {
	Gateway   domain.GatewayRecord
	Thread    domain.ThreadSummary
	Messages  []domain.GatewayMessage
	Documents []domain.Document
	// DocumentsCut is set when the thread holds more documents than the list reads.
	DocumentsCut  bool
	LastID        int64
	MoreRemaining bool
}

// GetGatewayDocument reads a single document belonging strictly to the gateway's thread.
func (s *ContentService) GetGatewayDocument(ctx context.Context, actor domain.Actor, number int64) (domain.Document, error) {
	gw, err := s.requireGatewayActor(ctx, actor)
	if err != nil {
		return domain.Document{}, err
	}
	if err := requireGatewayPermission(gw, gw.CanRead(), "reading documents"); err != nil {
		return domain.Document{}, err
	}
	return s.guestDocumentByNumber(ctx, gw, number)
}

// guestDocumentsListMax bounds the documents and the decks the guest list holds,
// oldest first, archived decks not counted; reading a document by number has no
// such bound.
const guestDocumentsListMax = 1000

var errGuestDocumentNotFound = domain.NotFound(apiv3.CodeNotFound, "Document not found in this thread.", "Verify the document ID.")

// guestDocumentByNumber opens what the guest's list shows under a number, with
// the same filters as the list. A plain number names a row of the documents table
// when a visible one carries it, otherwise a deck attached into the thread; a
// shifted number names a deck made in the thread. The two sequences are never
// mixed up, and a row the guest may not see does not hide a deck.
func (s *ContentService) guestDocumentByNumber(ctx context.Context, gw domain.GatewayRecord, number int64) (domain.Document, error) {
	id, shifted := domain.SplitGuestNumber(number)
	if !shifted {
		doc, rowVisible, err := s.visibleGatewayRow(ctx, gw, id)
		if err != nil || rowVisible {
			return doc, err
		}
	}
	return s.gatewayDeckAsDocument(ctx, gw, id, shifted)
}

// visibleGatewayRow reads a row of the documents table of the gateway's thread
// as the guest sees it; false when there is none or the guest must not see it.
func (s *ContentService) visibleGatewayRow(ctx context.Context, gw domain.GatewayRecord, id int64) (domain.Document, bool, error) {
	doc, err := s.repo.GetDocument(ctx, gw.ThreadID, id)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Document{}, false, nil
		}
		return domain.Document{}, false, err
	}
	deckState, ok, err := s.gatewayDocumentDeckState(ctx, gw, doc)
	if err != nil || !ok || !domain.GuestSeesDocument(gw, doc, deckState) {
		return domain.Document{}, false, err
	}
	doc.Author.Name = domain.GuestAuthorName(doc.Author, gw)
	return doc, true, nil
}

// gatewayDeckAsDocument projects a deck of the gateway thread without a backing
// documents row, made in the thread (fromThread) or attached into it, as a
// guest-visible document. Internal remarks and thread topology are never
// included in the projection.
func (s *ContentService) gatewayDeckAsDocument(ctx context.Context, gw domain.GatewayRecord, deckID int64, fromThread bool) (domain.Document, error) {
	deck, derr := s.repo.GetDeck(ctx, gw.ThreadID, deckID, false)
	if derr != nil {
		if errors.Is(derr, domain.ErrNotFound) {
			return domain.Document{}, errGuestDocumentNotFound
		}
		return domain.Document{}, derr
	}
	if deck.IsOrigin != fromThread || deck.ArchivedAt != nil || domain.DeckBackedByRow(deck) {
		return domain.Document{}, errGuestDocumentNotFound
	}
	projected := projectAttachedDeckForGateway(deck, gw.ThreadID)
	if !domain.GuestSeesDocument(gw, projected, deck.State) {
		return domain.Document{}, errGuestDocumentNotFound
	}
	projected.ID = domain.GuestDeckNumber(deck)
	projected.Author.Name = domain.GuestAuthorName(projected.Author, gw)
	return projected, nil
}

// gatewayDocumentDeckState returns the state of a document's backing deck, or
// "" when the document has none; false when the deck is gone or archived, which
// hides the document.
func (s *ContentService) gatewayDocumentDeckState(ctx context.Context, gw domain.GatewayRecord, doc domain.Document) (string, bool, error) {
	if doc.DeckID == nil {
		return "", true, nil
	}
	deck, err := s.repo.GetDeck(ctx, gw.ThreadID, *doc.DeckID, false)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return "", false, nil
		}
		return "", false, err
	}
	if deck.ArchivedAt != nil {
		return "", false, nil
	}
	return deck.State, true, nil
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

	// one more than the list holds tells whether the thread holds more
	docs, err := s.repo.ListDocumentHeads(ctx, gw.ThreadID, false, guestDocumentsListMax+1)
	if err != nil {
		return GuestView{}, err
	}
	// archived decks do not count against the bound; the few a visible row points to
	// are read once each by guestDocDeckState
	decks, err := s.repo.ListDecks(ctx, gw.ThreadID, false, guestDocumentsListMax+1)
	if err != nil {
		return GuestView{}, err
	}
	cut := len(docs) > guestDocumentsListMax || len(decks) > guestDocumentsListMax
	docs, decks = docs[:min(len(docs), guestDocumentsListMax)], decks[:min(len(decks), guestDocumentsListMax)]
	visibleDocs, err := s.guestVisibleDocuments(ctx, gw, docs, decks)
	if err != nil {
		return GuestView{}, err
	}
	return GuestView{
		Gateway:       gw,
		Thread:        thread,
		Messages:      msgs,
		Documents:     visibleDocs,
		DocumentsCut:  cut,
		LastID:        lastID,
		MoreRemaining: moreRemaining,
	}, nil
}

// guestVisibleDocuments filters the thread's documents for the guest and appends
// the decks without a documents row: those created in the thread and those
// attached into it by the human owner.
func (s *ContentService) guestVisibleDocuments(ctx context.Context, gw domain.GatewayRecord, docs []domain.Document, decks []domain.Deck) ([]domain.Document, error) {
	deckStateByID := make(map[int64]*string, len(decks))
	for _, dk := range decks {
		if dk.ArchivedAt != nil {
			deckStateByID[dk.ID] = nil
			continue
		}
		state := dk.State
		deckStateByID[dk.ID] = &state
	}
	seenDeckIDs := make(map[int64]struct{}, len(docs))
	visibleDocs := make([]domain.Document, 0, len(docs))
	for _, doc := range docs {
		deckState := ""
		if doc.DeckID != nil {
			seenDeckIDs[*doc.DeckID] = struct{}{}
			st, err := s.guestDocDeckState(ctx, gw, *doc.DeckID, deckStateByID)
			if err != nil {
				return nil, err
			}
			if st == nil {
				continue
			}
			deckState = *st
		}
		if domain.GuestSeesDocument(gw, doc, deckState) {
			doc.Author.Name = domain.GuestAuthorName(doc.Author, gw)
			visibleDocs = append(visibleDocs, doc)
		}
	}
	rowNumbers := make(map[int64]struct{}, len(visibleDocs))
	for _, doc := range visibleDocs {
		rowNumbers[doc.ID] = struct{}{}
	}
	for _, dk := range decks {
		if dk.ArchivedAt != nil || domain.DeckBackedByRow(dk) {
			continue
		}
		if _, taken := rowNumbers[domain.GuestDeckNumber(dk)]; taken {
			// a number is listed once, and a visible row of that number wins on reading
			continue
		}
		if _, exists := seenDeckIDs[dk.ID]; exists {
			continue
		}
		projected := projectAttachedDeckForGateway(dk, gw.ThreadID)
		if domain.GuestSeesDocument(gw, projected, dk.State) {
			projected.ID = domain.GuestDeckNumber(dk)
			projected.Author.Name = domain.GuestAuthorName(projected.Author, gw)
			visibleDocs = append(visibleDocs, projected)
		}
	}
	return visibleDocs, nil
}

// guestDocDeckState resolves a document's deck state for the guest view; nil
// means the document must be skipped (missing or archived deck). What it learns
// is kept in deckStateByID, a gone deck included, so each deck is read once.
func (s *ContentService) guestDocDeckState(ctx context.Context, gw domain.GatewayRecord, deckID int64, deckStateByID map[int64]*string) (*string, error) {
	if st, known := deckStateByID[deckID]; known {
		return st, nil
	}
	deck, err := s.repo.GetDeck(ctx, gw.ThreadID, deckID, false)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			deckStateByID[deckID] = nil
			return nil, nil
		}
		return nil, err
	}
	if deck.ArchivedAt != nil {
		deckStateByID[deckID] = nil
		return nil, nil
	}
	deckStateByID[deckID] = &deck.State
	return &deck.State, nil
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
