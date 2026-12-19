package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"agora/server/internal/domain"
	"agora/server/internal/ports"
)

const guestTestThread = 10

var (
	guestTestEntry  = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	guestTestBefore = guestTestEntry.Add(-time.Hour)
	guestTestAfter  = guestTestEntry.Add(time.Hour)
)

// guestDocsRepo serves the documents and decks of one thread, the way the
// repository does: a deck is reachable from a thread it is linked to.
type guestDocsRepo struct {
	ports.ContentRepository
	rows  map[int64]domain.Document
	decks map[int64]domain.Deck

	deckReads int
}

func (r *guestDocsRepo) GetDocument(_ context.Context, threadID, docID int64) (domain.Document, error) {
	if doc, ok := r.rows[docID]; ok {
		if doc.ThreadID == threadID {
			return doc, nil
		}
		if dk, attached := r.decks[derefID(doc.DeckID)]; attached && deckLinkedTo(dk, threadID) {
			return doc, nil
		}
	}
	return domain.Document{}, domain.ErrNotFound
}

func (r *guestDocsRepo) GetDeck(_ context.Context, threadID, deckID int64, _ bool) (domain.Deck, error) {
	r.deckReads++
	dk, ok := r.decks[deckID]
	if !ok || !deckLinkedTo(dk, threadID) {
		return domain.Deck{}, domain.ErrNotFound
	}
	return dk, nil
}

func derefID(id *int64) int64 {
	if id == nil {
		return 0
	}
	return *id
}

func deckLinkedTo(dk domain.Deck, threadID int64) bool {
	if dk.OriginThreadID == threadID {
		return true
	}
	for _, l := range dk.AttachedThreads {
		if l.ThreadID == threadID {
			return true
		}
	}
	return false
}

func guestTestGateway() domain.GatewayRecord {
	return domain.GatewayRecord{ID: 1, ThreadID: guestTestThread, AgentID: 50, Name: "Visitor", CreatedAt: guestTestEntry, Permissions: domain.GatewayPermissionReadWrite}
}

// guestTestDeck is a deck made in the guest's thread, ready, for humans, after the entry.
func guestTestDeck(id int64, text string) domain.Deck {
	body := text
	return domain.Deck{
		ID: id, ThreadID: guestTestThread, OriginThreadID: guestTestThread, IsOrigin: true,
		Title: "Deck " + text, State: "ready", Round: 1, Audience: "human", CreatedAt: guestTestAfter,
		Owner:  domain.ActorIdentity{AgentID: 7, Name: "secret-folder", Machine: "m1", AgentType: "claude", SessionRole: "reviewer"},
		Blocks: []domain.Block{{ID: id * 10, DeckID: id, Type: "text", Content: &body, Version: 1}},
	}
}

func guestTestService(repo *guestDocsRepo) *ContentService { return &ContentService{repo: repo} }

// guestTestList is what the guest's list shows, as numbers.
func guestTestList(t *testing.T, s *ContentService, gw domain.GatewayRecord, repo *guestDocsRepo) map[int64]domain.Document {
	t.Helper()
	var rows []domain.Document
	for _, doc := range repo.rows {
		if doc.ArchivedAt == nil {
			rows = append(rows, doc)
		}
	}
	var decks []domain.Deck
	for _, dk := range repo.decks {
		decks = append(decks, dk)
	}
	listed, err := s.guestVisibleDocuments(context.Background(), gw, rows, decks)
	if err != nil {
		t.Fatalf("guestVisibleDocuments: %v", err)
	}
	out := make(map[int64]domain.Document, len(listed))
	for _, doc := range listed {
		if _, dup := out[doc.ID]; dup {
			t.Fatalf("number %d listed twice", doc.ID)
		}
		out[doc.ID] = doc
	}
	return out
}

func guestTestRead(s *ContentService, gw domain.GatewayRecord, number int64) (domain.Document, error) {
	return s.guestDocumentByNumber(context.Background(), gw, number)
}

// TestGuestDocumentsCreatedInTheThread: a ready deck for humans made in the
// guest's thread after the entry is listed and readable, and the filters still
// apply one by one, for the list and for the read by number.
func TestGuestDocumentsCreatedInTheThread(t *testing.T) {
	archived := guestTestAfter
	row := int64(900)
	mk := func(id int64, edit func(*domain.Deck)) domain.Deck {
		dk := guestTestDeck(id, "text")
		if edit != nil {
			edit(&dk)
		}
		return dk
	}
	cases := []struct {
		name    string
		history bool
		deck    domain.Deck
		visible bool
	}{
		{"ready, for humans, after the entry", false, mk(21, nil), true},
		{"draft", false, mk(22, func(d *domain.Deck) { d.State = "draft" }), false},
		{"withdrawn back to draft, later round", false, mk(23, func(d *domain.Deck) { d.State = "draft"; d.Round = 3 }), false},
		{"for agents", false, mk(24, func(d *domain.Deck) { d.Audience = "agents" }), false},
		{"archived", false, mk(25, func(d *domain.Deck) { d.ArchivedAt = &archived }), false},
		{"before the entry, history not shared", false, mk(26, func(d *domain.Deck) { d.CreatedAt = guestTestBefore }), false},
		{"before the entry, history shared", true, mk(27, func(d *domain.Deck) { d.CreatedAt = guestTestBefore }), true},
		{"backed by a documents row of the thread", false, mk(28, func(d *domain.Deck) { d.LegacyDocumentID = &row }), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gw := guestTestGateway()
			gw.IncludeHistory = tc.history
			repo := &guestDocsRepo{rows: map[int64]domain.Document{}, decks: map[int64]domain.Deck{tc.deck.ID: tc.deck}}
			s := guestTestService(repo)

			number := domain.GuestDeckNumber(tc.deck)
			_, listed := guestTestList(t, s, gw, repo)[number]
			if listed != tc.visible {
				t.Fatalf("listed = %v, want %v", listed, tc.visible)
			}
			doc, err := guestTestRead(s, gw, number)
			if tc.visible {
				if err != nil || doc.ID != number || !strings.Contains(doc.Content, "text") {
					t.Fatalf("read = %+v, %v, want the deck", doc, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("read of a hidden document succeeded: %+v", doc)
			}
			var ref *domain.Refusal
			if !errors.As(err, &ref) {
				t.Fatalf("hidden document must be refused as not found, got %v", err)
			}
			if _, err := guestTestRead(s, gw, tc.deck.ID); err == nil {
				t.Fatalf("a deck made in the thread must not be readable under its plain number")
			}
		})
	}
}

func TestGuestNeverSeesInternalRemarksNorAgentNames(t *testing.T) {
	gw := guestTestGateway()
	dk := guestTestDeck(21, "public text")
	dk.Blocks[0].Remarks = []domain.BlockRemark{{Body: "INTERNAL-BLOCK-REMARK"}}
	dk.GlobalRemarks = []domain.BlockRemark{{Body: "INTERNAL-GLOBAL-REMARK"}}
	dk.OriginThreadSubject = "OTHER-THREAD-SUBJECT"
	dk.Owner.Name = "secret-folder"
	repo := &guestDocsRepo{rows: map[int64]domain.Document{}, decks: map[int64]domain.Deck{21: dk}}
	s := guestTestService(repo)

	number := domain.GuestDeckNumber(dk)
	doc, err := guestTestRead(s, gw, number)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Author.Name != "reviewer" {
		t.Fatalf("author = %q, want the role of the session", doc.Author.Name)
	}
	// the wire carries the id, title, content, version, author name and date only
	leaked := strings.Join([]string{doc.Content, doc.Title, doc.Author.Name}, "|")
	for _, secret := range []string{"INTERNAL-BLOCK-REMARK", "INTERNAL-GLOBAL-REMARK", "OTHER-THREAD-SUBJECT", "secret-folder"} {
		if strings.Contains(leaked, secret) {
			t.Fatalf("guest document leaks %q: %+v", secret, doc)
		}
	}
	if listed := guestTestList(t, s, gw, repo)[number]; listed.Author.Name != "reviewer" {
		t.Fatalf("listed author = %q, want the role of the session", listed.Author.Name)
	}
}

// TestGuestDeckOfAnotherThread: a deck that is not linked to the guest's thread
// is not found, whatever its number; one attached into it is read as before.
func TestGuestDeckOfAnotherThread(t *testing.T) {
	gw := guestTestGateway()
	foreign := guestTestDeck(31, "foreign")
	foreign.ThreadID, foreign.OriginThreadID = 99, 99
	attached := guestTestDeck(32, "attached")
	attached.ThreadID, attached.OriginThreadID, attached.IsOrigin = 99, 99, false
	attached.AttachedThreads = []domain.DeckThreadLink{
		{DeckID: 32, ThreadID: 99, IsOrigin: true, AttachedAt: guestTestBefore},
		{DeckID: 32, ThreadID: guestTestThread, AttachedAt: guestTestAfter},
	}
	repo := &guestDocsRepo{rows: map[int64]domain.Document{}, decks: map[int64]domain.Deck{31: foreign, 32: attached}}
	s := guestTestService(repo)

	if _, err := guestTestRead(s, gw, 31); err == nil {
		t.Fatal("a deck of another thread must not be readable")
	}
	if doc, err := guestTestRead(s, gw, 32); err != nil || doc.ThreadID != guestTestThread || !strings.Contains(doc.Content, "attached") {
		t.Fatalf("attached deck read = %+v, %v", doc, err)
	}
}

// TestGuestNumbersOfTwoSequences: a row of the documents table and a deck made in
// the thread with the same number are two documents under two numbers, and the
// number of the deck does not move when a row of that number appears later.
func TestGuestNumbersOfTwoSequences(t *testing.T) {
	gw := guestTestGateway()
	repo := &guestDocsRepo{
		rows:  map[int64]domain.Document{},
		decks: map[int64]domain.Deck{21: guestTestDeck(21, "deck content"), 22: guestTestDeck(22, "deck 22")},
	}
	s := guestTestService(repo)
	deckNumber := domain.GuestDeckNumber(repo.decks[21])

	before := guestTestList(t, s, gw, repo)
	if len(before) != 2 || !strings.Contains(before[deckNumber].Title, "deck content") {
		t.Fatalf("list before = %+v, want the two decks under shifted numbers", before)
	}

	// a visible row of the same number appears later (restored, or deposited)
	repo.rows[21] = domain.Document{ID: 21, ThreadID: guestTestThread, Title: "Row 21", Content: "row content", Audience: "human", CreatedAt: guestTestAfter, Version: 1}
	after := guestTestList(t, s, gw, repo)
	if len(after) != 3 || after[21].Title != "Row 21" || !strings.Contains(after[deckNumber].Title, "deck content") {
		t.Fatalf("list after = %+v, want row 21 and the deck still under %d", after, deckNumber)
	}
	for number, doc := range after {
		got, err := guestTestRead(s, gw, number)
		if err != nil || got.ID != number || got.Title != doc.Title {
			t.Fatalf("number %d opens %+v, %v, want what the list shows: %q", number, got, err, doc.Title)
		}
	}
	if _, err := guestTestRead(s, gw, domain.GuestDeckNumber(guestTestDeck(404, ""))); err == nil {
		t.Fatal("the shifted number of nothing must not open anything")
	}
}

// TestGuestHiddenRowDoesNotShadowADeck: a row that the guest must not see does
// not hide the deck of the same number.
func TestGuestHiddenRowDoesNotShadowADeck(t *testing.T) {
	gw := guestTestGateway()
	hidden := domain.Document{ID: 21, ThreadID: guestTestThread, Title: "Row for agents", Audience: "agents", CreatedAt: guestTestAfter}
	repo := &guestDocsRepo{
		rows:  map[int64]domain.Document{21: hidden},
		decks: map[int64]domain.Deck{21: guestTestDeck(21, "deck content")},
	}
	s := guestTestService(repo)
	number := domain.GuestDeckNumber(repo.decks[21])

	listed := guestTestList(t, s, gw, repo)
	if len(listed) != 1 || !strings.Contains(listed[number].Title, "deck content") {
		t.Fatalf("list = %+v, want only the deck", listed)
	}
	got, err := guestTestRead(s, gw, number)
	if err != nil || strings.Contains(got.Title, "agents") || !strings.Contains(got.Content, "deck content") {
		t.Fatalf("read = %+v, %v, want the deck, never the hidden row", got, err)
	}
	if _, err := guestTestRead(s, gw, 21); err == nil {
		t.Fatal("number 21 names the hidden row, not the deck made in the thread")
	}
}

// TestGuestDraftRowOfADeckStaysHidden: a documents row whose deck went back to draft
// is hidden, and its deck does not appear on its own.
func TestGuestDraftRowOfADeckStaysHidden(t *testing.T) {
	gw := guestTestGateway()
	deckID, rowID := int64(40), int64(41)
	dk := guestTestDeck(deckID, "withdrawn")
	dk.State = "draft"
	dk.LegacyDocumentID = &rowID
	row := domain.Document{ID: rowID, ThreadID: guestTestThread, DeckID: &deckID, Title: "Withdrawn", Audience: "human", CreatedAt: guestTestAfter}
	repo := &guestDocsRepo{rows: map[int64]domain.Document{rowID: row}, decks: map[int64]domain.Deck{deckID: dk}}
	s := guestTestService(repo)

	if listed := guestTestList(t, s, gw, repo); len(listed) != 0 {
		t.Fatalf("list = %+v, want nothing", listed)
	}
	for _, n := range []int64{rowID, deckID, domain.GuestDeckNumber(dk)} {
		if _, err := guestTestRead(s, gw, n); err == nil {
			t.Fatalf("number %d opened a document withdrawn to draft", n)
		}
	}
}

// TestGuestArchivedRowOfAnAttachedDeck: a document the owner archived is gone for
// the guest, even though only its documents row is archived and its deck, attached
// into the thread, is not.
func TestGuestArchivedRowOfAnAttachedDeck(t *testing.T) {
	gw := guestTestGateway()
	archivedAt := guestTestAfter
	deckID, rowID := int64(32), int64(320)
	attached := func(archived bool) *guestDocsRepo {
		dk := guestTestDeck(deckID, "attached")
		dk.ThreadID, dk.OriginThreadID, dk.IsOrigin = 99, 99, false
		dk.LegacyDocumentID = &rowID
		dk.AttachedThreads = []domain.DeckThreadLink{
			{DeckID: deckID, ThreadID: 99, IsOrigin: true, AttachedAt: guestTestBefore},
			{DeckID: deckID, ThreadID: guestTestThread, AttachedAt: guestTestAfter},
		}
		row := domain.Document{ID: rowID, ThreadID: 99, DeckID: &deckID, Title: "Attached row", Content: "attached", Audience: "human", CreatedAt: guestTestAfter}
		if archived {
			row.ArchivedAt = &archivedAt
		}
		return &guestDocsRepo{rows: map[int64]domain.Document{rowID: row}, decks: map[int64]domain.Deck{deckID: dk}}
	}

	repo := attached(false)
	s := guestTestService(repo)
	if listed := guestTestList(t, s, gw, repo); len(listed) != 1 || listed[rowID].Title != "Attached row" {
		t.Fatalf("list = %+v, want the attached document under its row number", listed)
	}
	if got, err := guestTestRead(s, gw, rowID); err != nil || got.Title != "Attached row" {
		t.Fatalf("read of the row number = %+v, %v", got, err)
	}
	if _, err := guestTestRead(s, gw, deckID); err == nil {
		t.Fatal("the deck number of a document the list shows under its row number must not open it a second time")
	}

	repo = attached(true)
	s = guestTestService(repo)
	if listed := guestTestList(t, s, gw, repo); len(listed) != 0 {
		t.Fatalf("list = %+v, want nothing once the owner archived the document", listed)
	}
	for _, n := range []int64{rowID, deckID} {
		if _, err := guestTestRead(s, gw, n); err == nil {
			t.Fatalf("number %d opened a document the owner archived", n)
		}
	}
}

// TestGuestListReadsEachMissingDeckOnce: rows whose deck is not in the list of
// decks cost one read per deck, not one per row, and a deck the list already
// holds, archived or not, costs none.
func TestGuestListReadsEachMissingDeckOnce(t *testing.T) {
	gw := guestTestGateway()
	archivedAt := guestTestAfter
	deckID := int64(60)
	missing := guestTestDeck(deckID, "missing from the list")
	missing.ArchivedAt = &archivedAt
	var rows []domain.Document
	for id := int64(1); id <= 5; id++ {
		rows = append(rows, domain.Document{ID: id, ThreadID: guestTestThread, DeckID: &deckID, Title: "Row", Audience: "human", CreatedAt: guestTestAfter})
	}

	repo := &guestDocsRepo{rows: map[int64]domain.Document{}, decks: map[int64]domain.Deck{deckID: missing}}
	listed, err := guestTestService(repo).guestVisibleDocuments(context.Background(), gw, rows, nil)
	if err != nil || len(listed) != 0 {
		t.Fatalf("rows of an archived deck: listed %d, err %v, want none", len(listed), err)
	}
	if repo.deckReads != 1 {
		t.Fatalf("deck reads = %d, want 1 for five rows of one deck", repo.deckReads)
	}

	repo = &guestDocsRepo{rows: map[int64]domain.Document{}, decks: map[int64]domain.Deck{deckID: missing}}
	listed, err = guestTestService(repo).guestVisibleDocuments(context.Background(), gw, rows, []domain.Deck{missing})
	if err != nil || len(listed) != 0 || repo.deckReads != 0 {
		t.Fatalf("archived deck already in the list: listed %d, reads %d, err %v, want none, 0", len(listed), repo.deckReads, err)
	}
}

// TestGuestAttachedDeckAndRowOfTheSameNumber: a number is listed once. A visible row
// wins and the attached deck of that number is left out; when the row is not
// readable, the deck is listed and read under that number.
func TestGuestAttachedDeckAndRowOfTheSameNumber(t *testing.T) {
	gw := guestTestGateway()
	attached := guestTestDeck(21, "attached deck")
	attached.ThreadID, attached.OriginThreadID, attached.IsOrigin = 99, 99, false
	attached.AttachedThreads = []domain.DeckThreadLink{{DeckID: 21, ThreadID: guestTestThread, AttachedAt: guestTestAfter}}
	row := domain.Document{ID: 21, ThreadID: guestTestThread, Title: "Row 21", Audience: "human", CreatedAt: guestTestAfter}

	repo := &guestDocsRepo{rows: map[int64]domain.Document{21: row}, decks: map[int64]domain.Deck{21: attached}}
	s := guestTestService(repo)
	if listed := guestTestList(t, s, gw, repo); len(listed) != 1 || listed[21].Title != "Row 21" {
		t.Fatalf("list = %+v, want the row alone under 21", listed)
	}
	if got, err := guestTestRead(s, gw, 21); err != nil || got.Title != "Row 21" {
		t.Fatalf("read 21 = %+v, %v, want the row", got, err)
	}

	hidden := row
	hidden.Audience = "agents"
	repo = &guestDocsRepo{rows: map[int64]domain.Document{21: hidden}, decks: map[int64]domain.Deck{21: attached}}
	s = guestTestService(repo)
	if listed := guestTestList(t, s, gw, repo); len(listed) != 1 || !strings.Contains(listed[21].Title, "attached deck") {
		t.Fatalf("list = %+v, want the attached deck under 21 once the row is hidden", listed)
	}
	if got, err := guestTestRead(s, gw, 21); err != nil || !strings.Contains(got.Title, "attached deck") {
		t.Fatalf("read 21 = %+v, %v, want the attached deck", got, err)
	}
}

// guestBoundRepo serves a thread with many documents and decks, honoring the limit
// and the archived filter the way the repository does.
type guestBoundRepo struct {
	ports.ContentRepository
	rows          int
	decks         []domain.Deck
	deckLimit     int
	deckArchived  bool
	documentLimit int
}

func (r *guestBoundRepo) GetThreadSummary(_ context.Context, threadID int64) (domain.ThreadSummary, error) {
	return domain.ThreadSummary{ID: threadID, State: "open"}, nil
}

func (r *guestBoundRepo) ListGatewayMessages(context.Context, int64, *int64, int64, int) ([]ports.GatewayMessageRow, error) {
	return nil, nil
}

func (r *guestBoundRepo) ListDocumentHeads(_ context.Context, threadID int64, _ bool, limit int) ([]domain.Document, error) {
	r.documentLimit = limit
	var out []domain.Document
	for id := int64(1); id <= int64(r.rows) && len(out) < limit; id++ {
		out = append(out, domain.Document{ID: id, ThreadID: threadID, Title: "Row", Audience: "human", CreatedAt: guestTestAfter})
	}
	return out, nil
}

func (r *guestBoundRepo) ListDecks(_ context.Context, _ int64, includeArchived bool, limit int) ([]domain.Deck, error) {
	r.deckLimit, r.deckArchived = limit, includeArchived
	var out []domain.Deck
	for _, dk := range r.decks {
		if (includeArchived || dk.ArchivedAt == nil) && len(out) < limit {
			out = append(out, dk)
		}
	}
	return out, nil
}

func TestGuestListIsCutOnlyPastItsBound(t *testing.T) {
	gw := guestTestGateway()
	for _, tc := range []struct {
		rows    int
		wantCut bool
		wantLen int
	}{
		{guestDocumentsListMax - 1, false, guestDocumentsListMax - 1},
		{guestDocumentsListMax, false, guestDocumentsListMax},
		{guestDocumentsListMax + 1, true, guestDocumentsListMax},
	} {
		repo := &guestBoundRepo{rows: tc.rows}
		view, err := (&ContentService{repo: repo}).buildGuestView(context.Background(), gw, 0)
		if err != nil {
			t.Fatal(err)
		}
		if view.DocumentsCut != tc.wantCut || len(view.Documents) != tc.wantLen {
			t.Fatalf("%d documents: cut = %v, listed %d, want cut = %v, listed %d", tc.rows, view.DocumentsCut, len(view.Documents), tc.wantCut, tc.wantLen)
		}
	}
}

// TestGuestArchivedDecksDoNotPushVisibleOnesOut: archived decks are not counted
// in the bound the list reads decks with.
func TestGuestArchivedDecksDoNotPushVisibleOnesOut(t *testing.T) {
	gw := guestTestGateway()
	archivedAt := guestTestAfter
	repo := &guestBoundRepo{}
	for id := int64(1); id <= guestDocumentsListMax+5; id++ {
		dk := guestTestDeck(id, "archived")
		dk.ArchivedAt = &archivedAt
		repo.decks = append(repo.decks, dk)
	}
	visible := guestTestDeck(guestDocumentsListMax+10, "visible")
	repo.decks = append(repo.decks, visible)

	view, err := (&ContentService{repo: repo}).buildGuestView(context.Background(), gw, 0)
	if err != nil {
		t.Fatal(err)
	}
	if repo.deckArchived {
		t.Fatal("the list of decks must not ask for archived ones")
	}
	if view.DocumentsCut || len(view.Documents) != 1 || view.Documents[0].ID != domain.GuestDeckNumber(visible) {
		t.Fatalf("view = cut %v, %+v, want the visible deck alone", view.DocumentsCut, view.Documents)
	}
}
